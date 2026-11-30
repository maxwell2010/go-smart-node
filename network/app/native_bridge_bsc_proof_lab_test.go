//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethdb/memorydb"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
	"github.com/ethereum/go-ethereum/triedb"
	inclusion "mintcandy/bridge/inclusion"
	bsc "mintcandy/bsc-core"
)

const proofTestNow uint64 = 1795800000000

func bscTestTrie(t *testing.T, values map[string][]byte) (common.Hash, map[string][][]byte) {
	t.Helper()
	tree := trie.NewEmpty(triedb.NewDatabase(rawdb.NewMemoryDatabase(), nil))
	for k, v := range values {
		if err := tree.Update([]byte(k), v); err != nil {
			t.Fatal(err)
		}
	}
	root := tree.Hash()
	out := map[string][][]byte{}
	for k := range values {
		db := memorydb.New()
		if err := tree.Prove([]byte(k), db); err != nil {
			t.Fatal(err)
		}
		it := db.NewIterator(nil, nil)
		for it.Next() {
			out[k] = append(out[k], append([]byte(nil), it.Value()...))
		}
		it.Release()
		db.Close()
	}
	return root, out
}
func bscTestFixture(t *testing.T, kind string) (bridgeLabConfig, BSCProofLabPolicy, bsc.State, BSCProofLabBundle) {
	p, policy, state, bundle, _ := bscTestFixtureWithProducer(t, kind)
	return p, policy, state, bundle
}
func bscTestFixtureWithProducer(t *testing.T, kind string) (bridgeLabConfig, BSCProofLabPolicy, bsc.State, BSCProofLabBundle, *bsc.FixtureProducer) {
	t.Helper()
	p := labValidConfig()
	producer, err := bsc.NewFixture(proofTestNow)
	if err != nil {
		t.Fatal(err)
	}
	bootstrap, _ := json.Marshal(producer.State)
	policy := BSCProofLabPolicy{Bootstrap: bootstrap, BootstrapSHA256: sha256.Sum256(bootstrap), ChainID: 31337, GenesisHash: producer.State.GenesisHash, VaultCodeHash: crypto.Keccak256Hash([]byte("vault-code")), TokenCodeHash: crypto.Keccak256Hash([]byte("token-code")), TrustPeriodMillis: 86400000, AcceptedMappingSlot: 1}
	recipient := common.HexToAddress("0x1007")
	id := common.HexToHash("0x2345")
	amount := common.BigToHash(big.NewInt(100))
	var topics []common.Hash
	data := amount.Bytes()
	switch kind {
	case "legacy_backing":
		topics = []common.Hash{crypto.Keccak256Hash([]byte("LegacyBackingFunded(bytes32,address,uint256,bytes32,bytes32,bytes32,address,address,uint256)")), id, customAddressWord(recipient)}
		for _, word := range []common.Hash{p.Domain, common.HexToHash("0x11"), common.HexToHash("0x22"), customAddressWord(p.Token), customAddressWord(p.Controller), amount} {
			data = append(data, word.Bytes()...)
		}
	case "deposit":
		topics = []common.Hash{crypto.Keccak256Hash([]byte("Deposit(bytes32,address,address,uint256,bytes32)")), id, common.BytesToHash(common.HexToAddress("0x1008").Bytes()), common.BytesToHash(recipient.Bytes())}
		data = append(data, p.Domain.Bytes()...)
	case "paid":
		topics = []common.Hash{crypto.Keccak256Hash([]byte("Paid(bytes32,address,uint256)")), id, common.BytesToHash(recipient.Bytes())}
	case "cancelled":
		topics = []common.Hash{crypto.Keccak256Hash([]byte("Cancelled(bytes32,address,uint256)")), id, common.BytesToHash(recipient.Bytes())}
	}
	txkey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	tx := ethtypes.NewTx(&ethtypes.DynamicFeeTx{ChainID: big.NewInt(31337), Gas: 100000, GasFeeCap: big.NewInt(2), GasTipCap: big.NewInt(1), To: &p.Vault})
	tx, err = ethtypes.SignTx(tx, ethtypes.LatestSignerForChainID(big.NewInt(31337)), txkey)
	if err != nil {
		t.Fatal(err)
	}
	rawtx, _ := tx.MarshalBinary()
	receipt := &ethtypes.Receipt{Type: tx.Type(), Status: 1, CumulativeGasUsed: 21000, Logs: []*ethtypes.Log{{Address: p.Vault, Topics: topics, Data: data}}}
	rawreceipt, err := receipt.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	idx, _ := rlp.EncodeToBytes(uint64(0))
	txroot, txproof := bscTestTrie(t, map[string][]byte{string(idx): rawtx})
	receiptroot, receiptproof := bscTestTrie(t, map[string][]byte{string(idx): rawreceipt})
	accounts := map[string][]byte{}
	for address, code := range map[common.Address]common.Hash{p.Vault: policy.VaultCodeHash, p.ExternalToken: policy.TokenCodeHash} {
		a := ethtypes.NewEmptyStateAccount()
		a.CodeHash = code.Bytes()
		encoded, _ := rlp.EncodeToBytes(a)
		accounts[string(crypto.Keccak256(address.Bytes()))] = encoded
	}
	stateRoot, accountproof := bscTestTrie(t, accounts)
	proof, err := producer.Produce(bsc.ExecutionRoots{StateRoot: stateRoot, TxRoot: txroot, ReceiptRoot: receiptroot}, proofTestNow)
	if err != nil {
		t.Fatal(err)
	}
	bundle := BSCProofLabBundle{Kind: kind, Headers: proof.Headers, Height: proof.Wanted, Event: inclusion.EventProof{RawTransaction: rawtx, RawReceipt: rawreceipt, TransactionNodes: txproof[string(idx)], ReceiptNodes: receiptproof[string(idx)]}, VaultAccountNodes: accountproof[string(crypto.Keccak256(p.Vault.Bytes()))], TokenAccountNodes: accountproof[string(crypto.Keccak256(p.ExternalToken.Bytes()))]}
	return p, policy, proof.Before, bundle, producer
}
func cloneBSCBundle(t *testing.T, b BSCProofLabBundle) BSCProofLabBundle {
	t.Helper()
	raw, _ := json.Marshal(b)
	var out BSCProofLabBundle
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func TestBSCProofRealQCMPTAllClaimKinds(t *testing.T) {
	for _, kind := range []string{"deposit", "paid", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			p, policy, state, b := bscTestFixture(t, kind)
			next, out, err := bscProofAuthenticate(p, policy, state, b, int64(proofTestNow))
			if err != nil {
				t.Fatal(err)
			}
			if out.Amount.Cmp(big.NewInt(100)) != 0 || out.Recipient != common.HexToAddress("0x1007") || next.Head.Number != b.Height || out.SourceHeight != b.Height || out.SetterAddress != p.Verifier || out.SetterValue != common.BigToHash(big.NewInt(1)) {
				t.Fatal("incorrect authenticated claim")
			}
			b.Headers = nil
			if _, same, err := bscProofAuthenticate(p, policy, next, b, int64(proofTestNow)); err != nil || same.ClaimHash != out.ClaimHash {
				t.Fatal("retained finalized root failed", err)
			}
			if _, _, err := bscProofAuthenticate(p, policy, state, b, int64(proofTestNow)); err == nil {
				t.Fatal("bootstrap/justified claimed finalized")
			}
		})
	}
}
func TestBSCProofRejectsTamperingWithoutStateMutation(t *testing.T) {
	p, policy, state, b := bscTestFixture(t, "deposit")
	before, _ := json.Marshal(state)
	for name, mutate := range map[string]func(*bridgeLabConfig, *BSCProofLabPolicy, *BSCProofLabBundle){
		"bad_finality_signature": func(_ *bridgeLabConfig, _ *BSCProofLabPolicy, b *BSCProofLabBundle) {
			b.Headers[len(b.Headers)-1][len(b.Headers[len(b.Headers)-1])-1] ^= 1
		},
		"wrong_source_event_index": func(_ *bridgeLabConfig, _ *BSCProofLabPolicy, b *BSCProofLabBundle) { b.Event.ReceiptLogIndex = 1 },
		"wrong_transaction_index":  func(_ *bridgeLabConfig, _ *BSCProofLabPolicy, b *BSCProofLabBundle) { b.Event.TransactionIndex = 1 },
		"wrong_receipt": func(_ *bridgeLabConfig, _ *BSCProofLabPolicy, b *BSCProofLabBundle) {
			b.Event.RawReceipt[len(b.Event.RawReceipt)-1] ^= 1
		},
		"wrong_tx": func(_ *bridgeLabConfig, _ *BSCProofLabPolicy, b *BSCProofLabBundle) {
			b.Event.RawTransaction[len(b.Event.RawTransaction)-1] ^= 1
		},
		"wrong_vault_code": func(_ *bridgeLabConfig, p *BSCProofLabPolicy, _ *BSCProofLabBundle) {
			p.VaultCodeHash = common.HexToHash("0x9999")
		},
		"wrong_token_code": func(_ *bridgeLabConfig, p *BSCProofLabPolicy, _ *BSCProofLabBundle) {
			p.TokenCodeHash = common.HexToHash("0x9999")
		},
		"wrong_domain": func(p *bridgeLabConfig, _ *BSCProofLabPolicy, _ *BSCProofLabBundle) {
			p.Domain = common.HexToHash("0x9999")
		},
		"wrong_vault": func(p *bridgeLabConfig, _ *BSCProofLabPolicy, _ *BSCProofLabBundle) {
			p.Vault = common.HexToAddress("0x9999")
		},
		"missing_account_proof": func(_ *bridgeLabConfig, _ *BSCProofLabPolicy, b *BSCProofLabBundle) { b.TokenAccountNodes = nil },
		"unfinalized_height":    func(_ *bridgeLabConfig, _ *BSCProofLabPolicy, b *BSCProofLabBundle) { b.Height += 2 },
	} {
		t.Run(name, func(t *testing.T) {
			bp, pp, bb := p, policy, cloneBSCBundle(t, b)
			mutate(&bp, &pp, &bb)
			if _, _, err := bscProofAuthenticate(bp, pp, state, bb, int64(proofTestNow)); err == nil {
				t.Fatal("tamper accepted")
			}
			after, _ := json.Marshal(state)
			if !bytes.Equal(before, after) {
				t.Fatal("failure mutated trusted state")
			}
		})
	}
	if _, _, err := bscProofAuthenticate(p, policy, state, b, int64(proofTestNow+policy.TrustPeriodMillis+10000)); err == nil {
		t.Fatal("expired checkpoint accepted")
	}
}
func TestBSCProofPolicyAndStrictEnvelope(t *testing.T) {
	_, policy, _, _ := bscTestFixture(t, "deposit")
	raw, _ := json.Marshal(policy)
	if _, _, err := bscProofPolicy(raw); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*BSCProofLabPolicy){"production56": func(p *BSCProofLabPolicy) { p.ChainID = 56 }, "unpinned_snapshot": func(p *BSCProofLabPolicy) { p.BootstrapSHA256[0] ^= 1 }, "empty_codehash": func(p *BSCProofLabPolicy) { p.TokenCodeHash = crypto.Keccak256Hash(nil) }, "wrong_slot": func(p *BSCProofLabPolicy) { p.AcceptedMappingSlot = 2 }, "unbounded_clock": func(p *BSCProofLabPolicy) { p.MaxFutureDriftMillis = 1001 }} {
		t.Run(name, func(t *testing.T) {
			p := policy
			mutate(&p)
			raw, _ := json.Marshal(p)
			if _, _, err := bscProofPolicy(raw); err == nil {
				t.Fatal("bad policy accepted")
			}
		})
	}
	for _, raw := range []string{`{"kind":"deposit","Kind":"paid"}`, `{"state":{}}`, `{"roots":{}}`, `{"accepted":true}`, `{"kind":"deposit"} {}`, `{"height":1,"event":{"RawReceipt":"","rawreceipt":""}}`, strings.Repeat("[", 26) + strings.Repeat("]", 26), strings.Repeat(" ", maxBSCProofBundle+1)} {
		var b BSCProofLabBundle
		if err := bscProofJSON([]byte(raw), &b, maxBSCProofBundle); err == nil {
			t.Fatal("unsafe JSON accepted")
		}
	}
}

type bscTestRootStore map[string][]byte

func (s bscTestRootStore) Get(key []byte) []byte { return s[string(key)] }
func (s bscTestRootStore) Set(key, value []byte) { s[string(key)] = append([]byte{}, value...) }
func TestBSCProofMaintenanceNeverSetsFinancialAuthority(t *testing.T) {
	p, policy, state, financial := bscTestFixture(t, "deposit")
	update := BSCProofLabBundle{Kind: "update", Headers: financial.Headers}
	next, out, roots, err := bscProofAuthenticateCached(p, policy, state, update, int64(proofTestNow), nil)
	if err != nil {
		t.Fatal(err)
	}
	if next.Head.Number != financial.Height || out.Kind != "update" || out.SetterAddress != (common.Address{}) || out.SetterSlot != (common.Hash{}) || out.SetterValue != (common.Hash{}) || out.ClaimHash != (common.Hash{}) || out.ReplayID != (common.Hash{}) || out.Amount != nil {
		t.Fatal("update created financial authority")
	}
	if roots.Height != next.Head.Number {
		t.Fatal("missing update anchor")
	}
	for _, bad := range []BSCProofLabBundle{{Kind: "update", Headers: financial.Headers, Height: 1}, {Kind: "update", Headers: financial.Headers, Event: financial.Event}, {Kind: "backfill", Headers: financial.Headers, Height: 1, AnchorHeight: 1}, {Kind: "update"}} {
		if _, _, _, err := bscProofAuthenticateCached(p, policy, state, bad, int64(proofTestNow), nil); err == nil {
			t.Fatal("mixed maintenance accepted")
		}
	}
	if _, _, _, err = bscProofAuthenticateCached(p, policy, state, update, int64(proofTestNow+policy.TrustPeriodMillis+10000), nil); err == nil {
		t.Fatal("expired maintenance accepted")
	}
}
func TestBSCProofPersistentHistoricalCacheBeyondRetention(t *testing.T) {
	p, policy, state, deposit, producer := bscTestFixtureWithProducer(t, "deposit")
	history := map[uint64][]byte{}
	record := func(headers [][]byte) {
		for _, raw := range headers {
			var f [][]byte
			if err := rlp.DecodeBytes(raw, &f); err != nil {
				t.Fatal(err)
			}
			n := new(big.Int).SetBytes(f[8]).Uint64()
			history[n] = raw
		}
	}
	record(deposit.Headers)
	store := bscTestRootStore{}
	historicalReads := 0
	resolver := func(h uint64) (bsc.Roots, error) { historicalReads++; return bscProofCachedRoot(store, p, policy, h) }
	er := bsc.ExecutionRoots{StateRoot: common.HexToHash("0x123"), TxRoot: common.HexToHash("0x456"), ReceiptRoot: common.HexToHash("0x789")}
	now := proofTestNow + 3000
	second, err := producer.Produce(er, now)
	if err != nil {
		t.Fatal(err)
	}
	record(second.Headers)
	headers := append([][]byte{history[1]}, second.Headers...)
	state, out, roots, err := bscProofAuthenticateCached(p, policy, state, BSCProofLabBundle{Kind: "update", Headers: headers}, int64(now), resolver)
	if err != nil {
		t.Fatal(err)
	}
	if out.SetterAddress != (common.Address{}) {
		t.Fatal("maintenance setter")
	}
	if err = bscProofCacheRoot(store, p, policy, roots); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		now += 3000
		proof, e := producer.Produce(er, now)
		if e != nil {
			t.Fatal(e)
		}
		record(proof.Headers)
		state, out, roots, err = bscProofAuthenticateCached(p, policy, state, BSCProofLabBundle{Kind: "update", Headers: proof.Headers}, int64(now), resolver)
		if err != nil {
			t.Fatal(err)
		}
		if out.SetterAddress != (common.Address{}) {
			t.Fatal("maintenance setter")
		}
		if err = bscProofCacheRoot(store, p, policy, roots); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = bsc.RootsAt(state, 1); err == nil {
		t.Fatal("test root was not pruned")
	}
	if _, err = resolver(1); err == nil {
		t.Fatal("old deposit unexpectedly cached")
	}
	anchor := state.Head.Number
	for anchor > 1 {
		wanted := uint64(1)
		if anchor > 127 {
			wanted = anchor - 127
		}
		ancestors := [][]byte{}
		for n := wanted; n <= anchor; n++ {
			ancestors = append(ancestors, history[n])
		}
		bundle := BSCProofLabBundle{Kind: "backfill", AnchorHeight: anchor, Height: wanted, Ancestors: ancestors}
		next, maintenance, r, e := bscProofAuthenticateCached(p, policy, state, bundle, int64(now), resolver)
		if e != nil {
			t.Fatal(e)
		}
		if next.Head.Hash != state.Head.Hash || maintenance.SetterAddress != (common.Address{}) || maintenance.ClaimHash != (common.Hash{}) || maintenance.ReplayID != (common.Hash{}) {
			t.Fatal("backfill changed finality/financial authority")
		}
		if e = bscProofCacheRoot(store, p, policy, r); e != nil {
			t.Fatal(e)
		}
		anchor = wanted
	}
	if historicalReads < 3 {
		t.Fatal("intermediate cached anchors were not used")
	}
	deposit.Headers = nil
	_, claim, _, err := bscProofAuthenticateCached(p, policy, state, deposit, int64(now), resolver)
	if err != nil || claim.SetterAddress != p.Verifier {
		t.Fatal("old deposit could not recover", err)
	}
	wrong := policy
	wrong.GenesisHash[0] ^= 1
	if _, err = bscProofCachedRoot(store, p, wrong, 1); err == nil {
		t.Fatal("foreign genesis cached root")
	}
	wrongDomain := p
	wrongDomain.Domain[0] ^= 1
	if _, err = bscProofCachedRoot(store, wrongDomain, policy, 1); err == nil {
		t.Fatal("foreign domain cached root")
	}
	r, _ := resolver(1)
	r.BlockHash[0] ^= 1
	if err = bscProofCacheRoot(store, p, policy, r); err == nil {
		t.Fatal("cached root overwrite")
	}
}
