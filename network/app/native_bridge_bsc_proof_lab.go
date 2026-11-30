//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"strings"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	inclusion "mintcandy/bridge/inclusion"
	bsc "mintcandy/bsc-core"
)

const bscProofGenesisKey = "native_bridge_bsc_proof_lab"
const bscProofPolicyKey byte = 0xf5
const bscProofStateKey byte = 0xf6
const bscProofReplayPrefix byte = 0xf7
const bscProofRootPrefix byte = 0xf8
const maxBSCProofBundle = 128 << 10

// BSCProofLabPolicy is trusted genesis configuration, never proof input.
type BSCProofLabPolicy struct {
	Bootstrap            json.RawMessage `json:"bootstrap"`
	BootstrapSHA256      common.Hash     `json:"bootstrap_sha256"`
	ChainID              uint64          `json:"chain_id"`
	GenesisHash          common.Hash     `json:"genesis_hash"`
	VaultCodeHash        common.Hash     `json:"vault_code_hash"`
	TokenCodeHash        common.Hash     `json:"token_code_hash"`
	TrustPeriodMillis    uint64          `json:"trust_period_millis"`
	MaxFutureDriftMillis uint64          `json:"max_future_drift_millis"`
	AcceptedMappingSlot  uint64          `json:"accepted_mapping_slot"`
}

// No State, Roots or accepted boolean may appear in this relayer message.
type BSCProofLabBundle struct {
	Kind              string               `json:"kind"`
	Headers           [][]byte             `json:"headers"`
	Ancestors         [][]byte             `json:"ancestors"`
	AnchorHeight      uint64               `json:"anchor_height"`
	Height            uint64               `json:"height"`
	Event             inclusion.EventProof `json:"event"`
	VaultAccountNodes [][]byte             `json:"vault_account_nodes"`
	TokenAccountNodes [][]byte             `json:"token_account_nodes"`
}
type BSCProofLabAcceptance struct {
	Kind                         string `json:"kind"`
	LegacyData                   []byte `json:"legacy_data,omitempty"`
	ClaimID, ClaimHash, ReplayID common.Hash
	Recipient                    common.Address
	Amount                       *big.Int
	SourceBlock                  common.Hash
	SourceHeight                 uint64
	SetterAddress                common.Address
	SetterSlot, SetterValue      common.Hash
}

// Reject duplicate keys case-insensitively because encoding/json struct field
// matching is case-insensitive. This runs before allocation-heavy decoding.
func bscProofJSON(raw []byte, out any, limit int) error {
	if len(raw) == 0 || len(raw) > limit {
		return errors.New("BSC proof JSON size")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value func(int) error
	value = func(depth int) error {
		if depth > 24 {
			return errors.New("JSON nesting")
		}
		t, err := d.Token()
		if err != nil {
			return err
		}
		delimiter, ok := t.(json.Delim)
		if !ok {
			return nil
		}
		switch delimiter {
		case '{':
			seen := map[string]bool{}
			n := 0
			for d.More() {
				k, e := d.Token()
				if e != nil {
					return e
				}
				key, ok := k.(string)
				if !ok {
					return errors.New("JSON key")
				}
				key = strings.ToLower(key)
				if seen[key] {
					return errors.New("duplicate JSON key")
				}
				seen[key] = true
				n++
				if n > 4096 {
					return errors.New("JSON map bounds")
				}
				if e = value(depth + 1); e != nil {
					return e
				}
			}
		case '[':
			n := 0
			for d.More() {
				n++
				if n > 4096 {
					return errors.New("JSON array bounds")
				}
				if e := value(depth + 1); e != nil {
					return e
				}
			}
		default:
			return errors.New("JSON delimiter")
		}
		_, err = d.Token()
		return err
	}
	if err := value(0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("trailing JSON")
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	if d.Decode(new(json.RawMessage)) != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}
func bscProofPolicy(raw []byte) (BSCProofLabPolicy, bsc.State, error) {
	var p BSCProofLabPolicy
	var state bsc.State
	if err := bscProofJSON(raw, &p, 3<<20); err != nil {
		return p, state, err
	}
	if p.ChainID != 31337 || p.GenesisHash == (common.Hash{}) || p.VaultCodeHash == (common.Hash{}) || p.TokenCodeHash == (common.Hash{}) || p.VaultCodeHash == crypto.Keccak256Hash(nil) || p.TokenCodeHash == crypto.Keccak256Hash(nil) || p.TrustPeriodMillis == 0 || p.MaxFutureDriftMillis > 1000 || p.AcceptedMappingSlot != 1 {
		return p, state, errors.New("invalid trusted BSC policy")
	}
	state, err := bsc.NewFromSnapshot(p.Bootstrap, [32]byte(p.BootstrapSHA256))
	if err != nil {
		return p, state, err
	}
	if state.ChainID != p.ChainID || state.GenesisHash != p.GenesisHash {
		return p, state, errors.New("BSC bootstrap domain mismatch")
	}
	return p, state, nil
}

func (c *withdrawalController) initBSCProofLab(ctx sdk.Context, genesis GenesisState) error {
	raw := genesis[bscProofGenesisKey]
	if raw == nil {
		return nil
	}
	if ctx.ChainID() != bridgeLabChain || c.customCollateral == nil {
		return errors.New("BSC proof keeper requires isolated native profile")
	}
	_, state, err := bscProofPolicy(raw)
	if err != nil {
		return err
	}
	store := ctx.KVStore(c.customCollateral.store)
	if store.Has([]byte{bscProofPolicyKey}) || store.Has([]byte{bscProofStateKey}) {
		return errors.New("BSC proof keeper already initialized")
	}
	stateRaw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	store.Set([]byte{bscProofPolicyKey}, append([]byte(nil), raw...))
	store.Set([]byte{bscProofStateKey}, stateRaw)
	return nil
}

func bscProofAccount(root common.Hash, address common.Address, code common.Hash, nodes [][]byte) error {
	raw, err := inclusion.VerifyMPT(root, crypto.Keccak256(address.Bytes()), nodes)
	if err != nil {
		return err
	}
	var account ethtypes.StateAccount
	if err = rlp.DecodeBytes(raw, &account); err != nil {
		return err
	}
	if !bytes.Equal(account.CodeHash, code.Bytes()) {
		return errors.New("source code hash mismatch")
	}
	return nil
}
func bscProofAddress(word common.Hash) (common.Address, error) {
	if !bytes.Equal(word[:12], make([]byte, 12)) {
		return common.Address{}, errors.New("noncanonical address topic")
	}
	a := common.BytesToAddress(word[12:])
	if a == (common.Address{}) {
		return a, errors.New("zero recipient")
	}
	return a, nil
}
func bscProofClaim(p bridgeLabConfig, policy BSCProofLabPolicy, bundle BSCProofLabBundle, roots bsc.Roots) (BSCProofLabAcceptance, error) {
	var out BSCProofLabAcceptance
	if len(bundle.Event.RawReceipt) == 0 || len(bundle.Event.RawReceipt) > inclusion.MaxPayloadBytes {
		return out, errors.New("receipt bounds")
	}
	var receipt ethtypes.Receipt
	if err := receipt.UnmarshalBinary(bundle.Event.RawReceipt); err != nil {
		return out, err
	}
	if bundle.Event.ReceiptLogIndex >= uint64(len(receipt.Logs)) {
		return out, errors.New("receipt log index")
	}
	log := receipt.Logs[bundle.Event.ReceiptLogIndex]
	if log == nil || log.Address != p.Vault {
		return out, errors.New("wrong source vault")
	}
	var signature, claimTag string
	var recipientTopic int
	switch bundle.Kind {
	case "legacy_backing":
		signature = "LegacyBackingFunded(bytes32,address,uint256,bytes32,bytes32,bytes32,address,address,uint256)"
		claimTag = "LEGACY_BACKING_V1"
		recipientTopic = 2
		if len(log.Topics) != 3 || len(log.Data) != 224 || !bytes.Equal(log.Data[32:64], p.Domain.Bytes()) {
			return out, errors.New("legacy backing layout/domain")
		}
	case "deposit":
		signature = "Deposit(bytes32,address,address,uint256,bytes32)"
		claimTag = "DEPOSIT_V1"
		recipientTopic = 3
		if len(log.Topics) != 4 || len(log.Data) != 64 || !bytes.Equal(log.Data[32:], p.Domain.Bytes()) {
			return out, errors.New("deposit event/domain layout")
		}
		if _, err := bscProofAddress(log.Topics[2]); err != nil {
			return out, err
		}
	case "paid":
		signature = "Paid(bytes32,address,uint256)"
		claimTag = "PAID_V1"
		recipientTopic = 2
		if len(log.Topics) != 3 || len(log.Data) != 32 {
			return out, errors.New("payout event layout")
		}
	case "cancelled":
		signature = "Cancelled(bytes32,address,uint256)"
		claimTag = "CANCELLED_V1"
		recipientTopic = 2
		if len(log.Topics) != 3 || len(log.Data) != 32 {
			return out, errors.New("cancel event layout")
		}
	default:
		return out, errors.New("unsupported BSC proof kind")
	}
	if log.Topics[0] != crypto.Keccak256Hash([]byte(signature)) || log.Topics[1] == (common.Hash{}) {
		return out, errors.New("source event selector/id")
	}
	recipient, err := bscProofAddress(log.Topics[recipientTopic])
	if err != nil {
		return out, err
	}
	amount := new(big.Int).SetBytes(log.Data[:32])
	if amount.Sign() <= 0 {
		return out, errors.New("source event amount")
	}
	if bundle.Kind == "deposit" && (recipient == p.Token || recipient == p.Controller || recipient == p.Verifier) {
		return out, errors.New("invalid native mint recipient")
	}
	iroots := inclusion.RootSet{ChainID: roots.ChainID, GenesisHash: roots.GenesisHash, BlockHash: roots.BlockHash, Height: roots.Height, TxRoot: roots.TxRoot, ReceiptRoot: roots.ReceiptRoot, StateRoot: roots.StateRoot}
	if _, err = inclusion.VerifyEvent(iroots, bundle.Event, inclusion.ExpectedLog{Address: p.Vault, Topics: log.Topics, Data: log.Data}); err != nil {
		return out, err
	}
	if err = bscProofAccount(roots.StateRoot, p.Vault, policy.VaultCodeHash, bundle.VaultAccountNodes); err != nil {
		return out, err
	}
	if err = bscProofAccount(roots.StateRoot, p.ExternalToken, policy.TokenCodeHash, bundle.TokenAccountNodes); err != nil {
		return out, err
	}
	stringsType, _ := abi.NewType("string", "", nil)
	hashType, _ := abi.NewType("bytes32", "", nil)
	addressType, _ := abi.NewType("address", "", nil)
	uintType, _ := abi.NewType("uint256", "", nil)
	encoded, err := (abi.Arguments{{Type: stringsType}, {Type: hashType}, {Type: addressType}, {Type: addressType}, {Type: hashType}, {Type: addressType}, {Type: uintType}}).Pack(claimTag, p.Domain, p.Vault, p.ExternalToken, log.Topics[1], recipient, amount)
	if err != nil {
		return out, err
	}
	claimHash := crypto.Keccak256Hash(encoded)
	namespace := byte(1)
	if bundle.Kind == "legacy_backing" {
		namespace = 3
	} else if bundle.Kind != "deposit" {
		namespace = 2
	}
	var chain [8]byte
	binary.BigEndian.PutUint64(chain[:], policy.ChainID)
	replay := crypto.Keccak256Hash([]byte("BSC_BRIDGE_REPLAY_V1"), chain[:], policy.GenesisHash.Bytes(), p.Vault.Bytes(), p.ExternalToken.Bytes(), []byte{namespace}, log.Topics[1].Bytes())
	setter := crypto.Keccak256Hash(claimHash.Bytes(), common.BigToHash(new(big.Int).SetUint64(policy.AcceptedMappingSlot)).Bytes())
	out = BSCProofLabAcceptance{Kind: bundle.Kind, ClaimID: log.Topics[1], ClaimHash: claimHash, ReplayID: replay, Recipient: recipient, Amount: amount, SourceBlock: roots.BlockHash, SourceHeight: roots.Height, SetterAddress: p.Verifier, SetterSlot: setter, SetterValue: common.BigToHash(big.NewInt(1))}
	if bundle.Kind == "legacy_backing" {
		out.LegacyData = append([]byte(nil), log.Data...)
		out.SetterAddress = common.Address{}
		out.SetterSlot = common.Hash{}
		out.SetterValue = common.Hash{}
	}
	return out, nil
}

// VerifyAndAcceptBSCProofLab is called ONLY after root-sender, code pins and
// exact submitProof marker/log authentication by the native EVM hook. It loads
// trusted client state exclusively from consensus KV, never relayer JSON.
func (c *withdrawalController) VerifyAndAcceptBSCProofLab(ctx sdk.Context, p bridgeLabConfig, payload []byte) (BSCProofLabAcceptance, error) {
	var out BSCProofLabAcceptance
	if ctx.ChainID() != bridgeLabChain || c.customCollateral == nil {
		return out, errors.New("isolated BSC keeper unavailable")
	}
	var bundle BSCProofLabBundle
	if err := bscProofJSON(payload, &bundle, maxBSCProofBundle); err != nil {
		return out, err
	}
	if len(bundle.Headers) > 32 || len(bundle.Ancestors) > 128 || (bundle.Height == 0 && bundle.Kind != "update") || (len(bundle.Ancestors) > 0 && (len(bundle.Headers) > 0 || bundle.AnchorHeight == 0)) {
		return out, errors.New("BSC proof header bounds")
	}
	// Charge before all expensive signature/trie checks, including invalid ones.
	gas := uint64(200000 + len(payload)*4 + len(bundle.Headers)*750000 + len(bundle.Ancestors)*20000)
	ctx.GasMeter().ConsumeGas(gas, "BSC finality and membership proof budget")
	child, write := ctx.CacheContext()
	store := child.KVStore(c.customCollateral.store)
	policyRaw := store.Get([]byte{bscProofPolicyKey})
	if policyRaw == nil {
		return out, errors.New("genuine BSC policy not initialized")
	}
	policy, _, err := bscProofPolicy(policyRaw)
	if err != nil {
		return out, err
	}
	stored := store.Get([]byte{bscProofStateKey})
	if len(stored) == 0 || len(stored) > 4<<20 {
		return out, errors.New("trusted BSC state missing/bounds")
	}
	// The digest here validates decoding integrity; trust comes from consensus KV,
	// not from this computed digest or any relayer-provided snapshot.
	state, err := bsc.NewFromSnapshot(stored, sha256.Sum256(stored))
	if err != nil {
		return out, err
	}
	if state.ChainID != policy.ChainID || state.GenesisHash != policy.GenesisHash {
		return out, errors.New("persisted BSC domain mismatch")
	}

	next, out, roots, err := bscProofAuthenticateCached(p, policy, state, bundle, child.BlockTime().UnixMilli(), func(height uint64) (bsc.Roots, error) { return bscProofCachedRoot(store, p, policy, height) })
	if err != nil {
		return out, err
	}
	stateRaw, err := json.Marshal(next)
	if err != nil || len(stateRaw) > 4<<20 {
		return out, errors.New("BSC state serialization/bounds")
	}
	if out.Kind == "update" || out.Kind == "backfill" {
		// Maintenance must never create a financial acceptance or replay record.
		if out.SetterAddress != (common.Address{}) || out.SetterSlot != (common.Hash{}) || out.SetterValue != (common.Hash{}) || out.ClaimHash != (common.Hash{}) || out.ReplayID != (common.Hash{}) {
			return out, errors.New("maintenance produced financial authority")
		}
	} else {
		replayKey := append([]byte{bscProofReplayPrefix}, out.ReplayID.Bytes()...)
		if store.Has(replayKey) {
			return out, errors.New("BSC operation already accepted")
		}
		if migration, on, e := c.cusdtMigrationAt(child); e != nil {
			return out, e
		} else if on && isZeroMode(migration.Mode) && out.Kind == "legacy_backing" {
			return out, errors.New("legacy funding forbidden in zero mode")
		} else if on && !c.migrationApplied(child, migration) && out.Kind != "legacy_backing" {
			return out, errors.New("user bridge ingress closed during legacy migration")
		}
		if out.Kind == "legacy_backing" {
			store.Set(replayKey, out.ClaimHash.Bytes())
			if err = c.applyCUSDTLegacyBacking(child, p, out); err != nil {
				return out, err
			}
		} else {
			if err = c.authenticateNativePendingTerminal(child, p, out); err != nil {
				return out, err
			}
			c.customCollateral.evm.SetState(child, out.SetterAddress, out.SetterSlot, out.SetterValue.Bytes())
		}
		store.Set(replayKey, out.ClaimHash.Bytes())
	}
	if err = bscProofCacheRoot(store, p, policy, roots); err != nil {
		return out, err
	}
	store.Set([]byte{bscProofStateKey}, stateRaw)
	write()
	return out, nil
}

// Pure verification returns no writes and accepts state only from its keeper caller.
type bscProofRootStore interface {
	Get([]byte) []byte
	Set([]byte, []byte)
}

func bscProofRootKey(p bridgeLabConfig, policy BSCProofLabPolicy, height uint64) []byte {
	key := []byte{bscProofRootPrefix}
	var word [8]byte
	binary.BigEndian.PutUint64(word[:], policy.ChainID)
	key = append(key, word[:]...)
	key = append(key, policy.GenesisHash.Bytes()...)
	key = append(key, p.Domain.Bytes()...)
	binary.BigEndian.PutUint64(word[:], height)
	return append(key, word[:]...)
}
func bscProofCachedRoot(store bscProofRootStore, p bridgeLabConfig, policy BSCProofLabPolicy, height uint64) (bsc.Roots, error) {
	var roots bsc.Roots
	raw := store.Get(bscProofRootKey(p, policy, height))
	if len(raw) == 0 || len(raw) > 2048 {
		return roots, errors.New("authenticated historical root missing/bounds")
	}
	if err := bscProofJSON(raw, &roots, 2048); err != nil {
		return roots, err
	}
	if roots.ChainID != policy.ChainID || roots.GenesisHash != policy.GenesisHash || roots.Height != height || roots.BlockHash == (common.Hash{}) {
		return roots, errors.New("historical root domain mismatch")
	}
	return roots, nil
}
func bscProofCacheRoot(store bscProofRootStore, p bridgeLabConfig, policy BSCProofLabPolicy, roots bsc.Roots) error {
	if roots.ChainID != policy.ChainID || roots.GenesisHash != policy.GenesisHash || roots.BlockHash == (common.Hash{}) {
		return errors.New("cache root domain mismatch")
	}
	key := bscProofRootKey(p, policy, roots.Height)
	raw, _ := json.Marshal(roots)
	if old := store.Get(key); old != nil && !bytes.Equal(old, raw) {
		return errors.New("authenticated root collision")
	}
	store.Set(key, raw)
	return nil
}
func bscProofNoFinancialPayload(bundle BSCProofLabBundle) bool {
	raw, _ := json.Marshal(bundle.Event)
	empty, _ := json.Marshal(inclusion.EventProof{})
	return bytes.Equal(raw, empty) && len(bundle.VaultAccountNodes) == 0 && len(bundle.TokenAccountNodes) == 0
}
func bscProofAuthenticate(p bridgeLabConfig, policy BSCProofLabPolicy, state bsc.State, bundle BSCProofLabBundle, now int64) (bsc.State, BSCProofLabAcceptance, error) {
	next, out, _, err := bscProofAuthenticateCached(p, policy, state, bundle, now, nil)
	return next, out, err
}

// cached roots come exclusively from the keeper's consensus KV resolver.
func bscProofAuthenticateCached(p bridgeLabConfig, policy BSCProofLabPolicy, state bsc.State, bundle BSCProofLabBundle, now int64, cached func(uint64) (bsc.Roots, error)) (bsc.State, BSCProofLabAcceptance, bsc.Roots, error) {
	var out BSCProofLabAcceptance
	var roots bsc.Roots
	fail := func(err error) (bsc.State, BSCProofLabAcceptance, bsc.Roots, error) {
		return state, BSCProofLabAcceptance{}, bsc.Roots{}, err
	}
	if now <= 0 {
		return fail(errors.New("invalid trusted chain clock"))
	}
	n := uint64(now)
	if n > ^uint64(0)-policy.MaxFutureDriftMillis || state.Head.Millis > n+policy.MaxFutureDriftMillis || n > state.Head.Millis && n-state.Head.Millis > policy.TrustPeriodMillis {
		return fail(errors.New("trusted BSC checkpoint expired/future"))
	}
	next := state
	var err error
	resolve := func(height uint64) (bsc.Roots, error) {
		r, e := bsc.RootsAt(state, height)
		if e == nil {
			return r, nil
		}
		if cached != nil {
			return cached(height)
		}
		return r, e
	}
	if bundle.Kind == "update" {
		if len(bundle.Headers) == 0 || bundle.Height != 0 || bundle.AnchorHeight != 0 || len(bundle.Ancestors) != 0 || !bscProofNoFinancialPayload(bundle) {
			return fail(errors.New("update requires only headers"))
		}
		next, _, err = bsc.AdvanceStableAt(state, bundle.Headers, state.Head.Number, n, policy.TrustPeriodMillis, policy.MaxFutureDriftMillis)
		if err == nil {
			roots, err = bsc.RootsAt(next, next.Head.Number)
		}
	} else {
		if bundle.Height == 0 {
			return fail(errors.New("missing source height"))
		}
		if bundle.Kind == "backfill" && (len(bundle.Headers) != 0 || len(bundle.Ancestors) == 0 || bundle.AnchorHeight == 0 || !bscProofNoFinancialPayload(bundle)) {
			return fail(errors.New("backfill requires only ancestry and anchor/target heights"))
		}
		if len(bundle.Headers) == 0 {
			if len(bundle.Ancestors) > 0 {
				var anchor bsc.Roots
				anchor, err = resolve(bundle.AnchorHeight)
				if err == nil {
					roots, err = bsc.Backfill(anchor, bundle.Ancestors, bundle.Height)
				}
			} else {
				roots, err = resolve(bundle.Height)
			}
		} else {
			if len(bundle.Ancestors) > 0 || bundle.AnchorHeight != 0 {
				return fail(errors.New("mixed proof paths"))
			}
			next, roots, err = bsc.AdvanceStableAt(state, bundle.Headers, bundle.Height, n, policy.TrustPeriodMillis, policy.MaxFutureDriftMillis)
		}
	}
	if err != nil {
		return fail(err)
	}
	if bundle.Kind == "update" || bundle.Kind == "backfill" {
		return next, BSCProofLabAcceptance{Kind: bundle.Kind, SourceBlock: roots.BlockHash, SourceHeight: roots.Height}, roots, nil
	}
	out, err = bscProofClaim(p, policy, bundle, roots)
	if err != nil {
		return fail(err)
	}
	return next, out, roots, nil
}

// Restore checks require the policy and state together, and never install a new
// trust root. Old snapshots may expire; expiry is checked on proof execution.
func (c *withdrawalController) verifyBSCProofLabRestored(ctx sdk.Context) error {
	if ctx.ChainID() != bridgeLabChain || c.customCollateral == nil {
		return errors.New("isolated BSC keeper unavailable")
	}
	store := ctx.KVStore(c.customCollateral.store)
	policy, _, err := bscProofPolicy(store.Get([]byte{bscProofPolicyKey}))
	if err != nil {
		return err
	}
	raw := store.Get([]byte{bscProofStateKey})
	if len(raw) == 0 || len(raw) > 4<<20 {
		return errors.New("restored BSC state bounds")
	}
	state, err := bsc.NewFromSnapshot(raw, sha256.Sum256(raw))
	if err != nil {
		return err
	}
	if state.ChainID != policy.ChainID || state.GenesisHash != policy.GenesisHash {
		return errors.New("restored BSC state domain")
	}

	rawConfig := store.Get([]byte{bridgeLabKey})
	config, err := bridgeLabParse(rawConfig)
	if err != nil {
		return err
	}
	iterator := store.Iterator([]byte{bscProofRootPrefix}, []byte{bscProofRootPrefix + 1})
	defer iterator.Close()
	for ; iterator.Valid(); iterator.Next() {
		key := iterator.Key()
		if len(key) != 81 {
			return errors.New("restored cached root key bounds")
		}
		height := binary.BigEndian.Uint64(key[len(key)-8:])
		if height > state.Head.Number {
			return errors.New("restored cached root exceeds finalized anchor")
		}
		if !bytes.Equal(key, bscProofRootKey(config, policy, height)) {
			return errors.New("restored cached root key domain")
		}
		if _, err = bscProofCachedRoot(store, config, policy, height); err != nil {
			return err
		}
	}
	return nil
}
