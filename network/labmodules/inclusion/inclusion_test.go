package inclusion

import (
	ics23 "github.com/cosmos/ics23/go"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethdb/memorydb"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
	"github.com/ethereum/go-ethereum/triedb"
	"math/big"
	"testing"
)

func proof(t *testing.T, key, value []byte) (common.Hash, [][]byte) {
	t.Helper()
	tree := trie.NewEmpty(triedb.NewDatabase(rawdb.NewMemoryDatabase(), nil))
	if err := tree.Update(key, value); err != nil {
		t.Fatal(err)
	}
	root := tree.Hash()
	db := memorydb.New()
	defer db.Close()
	if err := tree.Prove(key, db); err != nil {
		t.Fatal(err)
	}
	it := db.NewIterator(nil, nil)
	defer it.Release()
	var nodes [][]byte
	for it.Next() {
		nodes = append(nodes, append([]byte(nil), it.Value()...))
	}
	return root, nodes
}
func eventFixture(t *testing.T) (RootSet, EventProof, ExpectedLog) {
	t.Helper()
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	dest := common.HexToAddress("0x123456")
	tx := types.NewTx(&types.DynamicFeeTx{ChainID: big.NewInt(31337), Nonce: 1, Gas: 100000, GasFeeCap: big.NewInt(2), GasTipCap: big.NewInt(1), To: &dest})
	tx, err = types.SignTx(tx, types.LatestSignerForChainID(big.NewInt(31337)), key)
	if err != nil {
		t.Fatal(err)
	}
	rawTx, _ := tx.MarshalBinary()
	want := ExpectedLog{Address: dest, Topics: []common.Hash{crypto.Keccak256Hash([]byte("Deposit(bytes32,address,address,uint256)")), common.HexToHash("0x42")}, Data: common.BigToHash(big.NewInt(100)).Bytes()}
	receipt := &types.Receipt{Type: tx.Type(), Status: 1, CumulativeGasUsed: 21000, Logs: []*types.Log{{Address: want.Address, Topics: want.Topics, Data: want.Data}}}
	rawReceipt, err := receipt.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	index, _ := rlp.EncodeToBytes(uint64(0))
	txRoot, tp := proof(t, index, rawTx)
	receiptRoot, rp := proof(t, index, rawReceipt)
	roots := RootSet{ChainID: 31337, Height: 10, GenesisHash: crypto.Keccak256Hash([]byte("fresh-genesis")), BlockHash: crypto.Keccak256Hash([]byte("finalized-header-fixture")), TxRoot: txRoot, ReceiptRoot: receiptRoot}
	return roots, EventProof{TransactionIndex: 0, ReceiptLogIndex: 0, RawTransaction: rawTx, RawReceipt: rawReceipt, TransactionNodes: tp, ReceiptNodes: rp}, want
}
func TestEventInclusion(t *testing.T) {
	roots, p, want := eventFixture(t)
	out, err := VerifyEvent(roots, p, want)
	if err != nil {
		t.Fatal(err)
	}
	if out.ID == (common.Hash{}) || out.TransactionHash == (common.Hash{}) {
		t.Fatal("missing proven identity")
	}
	for name, mutate := range map[string]func(*RootSet, *EventProof, *ExpectedLog){
		"wrong chain":         func(r *RootSet, _ *EventProof, _ *ExpectedLog) { r.ChainID = 56 },
		"wrong tx root":       func(r *RootSet, _ *EventProof, _ *ExpectedLog) { r.TxRoot = common.HexToHash("0xdead") },
		"wrong receipts root": func(r *RootSet, _ *EventProof, _ *ExpectedLog) { r.ReceiptRoot = common.HexToHash("0xdead") },
		"wrong index":         func(_ *RootSet, p *EventProof, _ *ExpectedLog) { p.TransactionIndex = 1 },
		"wrong log index":     func(_ *RootSet, p *EventProof, _ *ExpectedLog) { p.ReceiptLogIndex = 1 },
		"wrong vault":         func(_ *RootSet, _ *EventProof, w *ExpectedLog) { w.Address = common.HexToAddress("0xbad") },
		"wrong amount":        func(_ *RootSet, _ *EventProof, w *ExpectedLog) { w.Data = common.HexToHash("0xbad").Bytes() },
		"wrong topic":         func(_ *RootSet, _ *EventProof, w *ExpectedLog) { w.Topics = []common.Hash{common.HexToHash("0xbad")} },
		"altered receipt": func(_ *RootSet, p *EventProof, _ *ExpectedLog) {
			p.RawReceipt = append(append([]byte(nil), p.RawReceipt...), 0)
		},
		"altered transaction": func(_ *RootSet, p *EventProof, _ *ExpectedLog) {
			p.RawTransaction = append(append([]byte(nil), p.RawTransaction...), 0)
		},
		"missing proof": func(_ *RootSet, p *EventProof, _ *ExpectedLog) { p.ReceiptNodes = nil },
		"duplicate node": func(_ *RootSet, p *EventProof, _ *ExpectedLog) {
			p.ReceiptNodes = append(append([][]byte(nil), p.ReceiptNodes...), p.ReceiptNodes[0])
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, p2, w := roots, p, want
			mutate(&r, &p2, &w)
			if _, err := VerifyEvent(r, p2, w); err == nil {
				t.Fatal("forged event accepted")
			}
		})
	}
	changed := roots
	changed.GenesisHash = crypto.Keccak256Hash([]byte("another-genesis"))
	other, err := VerifyEvent(changed, p, want)
	if err != nil {
		t.Fatal(err)
	}
	if other.ID == out.ID {
		t.Fatal("replay domain did not bind genesis")
	}
}
func TestFailedReceiptAndType(t *testing.T) {
	roots, p, want := eventFixture(t)
	for _, status := range []uint64{0} {
		var receipt types.Receipt
		receipt.UnmarshalBinary(p.RawReceipt)
		receipt.Status = status
		p.RawReceipt, _ = receipt.MarshalBinary()
		key, _ := rlp.EncodeToBytes(uint64(0))
		roots.ReceiptRoot, p.ReceiptNodes = proof(t, key, p.RawReceipt)
		if _, err := VerifyEvent(roots, p, want); err == nil {
			t.Fatal("failed transaction authorized event")
		}
	}
}
func TestStorageInclusion(t *testing.T) {
	address := common.HexToAddress("0x1234")
	slot := common.HexToHash("0xa5")
	want := common.BigToHash(big.NewInt(77))
	storageValue, _ := rlp.EncodeToBytes([]byte{77})
	storageRoot, sp := proof(t, crypto.Keccak256(slot.Bytes()), storageValue)
	account := types.NewEmptyStateAccount()
	account.Root = storageRoot
	account.CodeHash = crypto.Keccak256([]byte("pinned-vault-code"))
	raw, _ := rlp.EncodeToBytes(account)
	root, ap := proof(t, crypto.Keccak256(address.Bytes()), raw)
	p := AccountProof{Address: address, ExpectedCodeHash: common.BytesToHash(account.CodeHash), Nodes: ap}
	if err := VerifyStorage(root, p, slot, want, sp); err != nil {
		t.Fatal(err)
	}
	t.Run("wrong storage value", func(t *testing.T) {
		if VerifyStorage(root, p, slot, common.HexToHash("0x78"), sp) == nil {
			t.Fatal("wrong value accepted")
		}
	})
	t.Run("wrong storage slot", func(t *testing.T) {
		if VerifyStorage(root, p, common.Hash{}, want, sp) == nil {
			t.Fatal("wrong slot accepted")
		}
	})
	t.Run("wrong code pin", func(t *testing.T) {
		p.ExpectedCodeHash = common.HexToHash("0xbeef")
		if VerifyStorage(root, p, slot, want, sp) == nil {
			t.Fatal("wrong contract implementation accepted")
		}
	})
}
func TestCosmosIAVLMultistore(t *testing.T) {
	key, value, store := []byte("bridge/redeem/42"), []byte("paid:77:recipient"), []byte("bridge")
	leaf := *ics23.IavlSpec.LeafSpec
	leaf.Prefix = []byte{0, 2, 2}
	inner := &ics23.CommitmentProof{Proof: &ics23.CommitmentProof_Exist{Exist: &ics23.ExistenceProof{Key: key, Value: value, Leaf: &leaf}}}
	root, err := inner.GetExist().Calculate()
	if err != nil {
		t.Fatal(err)
	}
	outerLeaf := *ics23.TendermintSpec.LeafSpec
	outer := &ics23.CommitmentProof{Proof: &ics23.CommitmentProof_Exist{Exist: &ics23.ExistenceProof{Key: store, Value: root, Leaf: &outerLeaf}}}
	appHash, err := outer.GetExist().Calculate()
	if err != nil {
		t.Fatal(err)
	}
	if err = VerifyCosmosStore(appHash, store, key, value, inner, outer); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][][]byte{"wrong value": {appHash, store, key, []byte("paid:88:recipient")}, "wrong key": {appHash, store, []byte("another"), value}, "wrong store": {appHash, []byte("bank"), key, value}, "wrong apphash": {make([]byte, 32), store, key, value}} {
		t.Run(name, func(t *testing.T) {
			if VerifyCosmosStore(args[0], args[1], args[2], args[3], inner, outer) == nil {
				t.Fatal("invalid chained proof accepted")
			}
		})
	}
}
