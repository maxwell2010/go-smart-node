//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"bytes"
	storetypes "cosmossdk.io/store/types"
	"encoding/json"
	"errors"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"math/big"
	"sort"
)

const zeroProfileMode = "ZERO_SUPPLY_PROFILE_V2"
const profileCUSDTIdentity = "ipfs://bafkreigbd2kco5owutryrzswppeem35jumzzljsbkxvotkwchce6mkjbpa"

var profileNoncesSlot = common.HexToHash("0x5ab42ced628888259c08ac98db1eb0cf702fc1501344311d8b100cd1bfe4bb00")

type profileAllowance struct {
	Owner   common.Address `json:"owner"`
	Spender common.Address `json:"spender"`
}
type profileWitness struct {
	Allowances []profileAllowance `json:"allowances"`
	Nonces     []common.Address   `json:"nonces"`
}

func isZeroMode(mode string) bool { return mode == zeroSupplyMode || mode == zeroProfileMode }
func zeroRecordVersion(mode string) uint32 {
	if mode == zeroProfileMode {
		return 2
	}
	return 1
}
func profileAllowanceSlot(a profileAllowance) common.Hash {
	base := crypto.Keccak256Hash(customAddressWord(a.Owner).Bytes(), customSlotOffset(customERC20Slot, 1).Bytes())
	return crypto.Keccak256Hash(customAddressWord(a.Spender).Bytes(), base.Bytes())
}
func profileNonceSlot(owner common.Address) common.Hash {
	return crypto.Keccak256Hash(customAddressWord(owner).Bytes(), profileNoncesSlot.Bytes())
}
func parseProfileWitness(raw string) (profileWitness, error) {
	var w profileWitness
	if err := bscProofJSON([]byte(raw), &w, 20000); err != nil {
		return w, err
	}
	b, _ := json.Marshal(w)
	if !bytes.Equal(b, []byte(raw)) || w.Allowances == nil || w.Nonces == nil || len(w.Allowances) > 64 || len(w.Nonces) > 64 {
		return w, errors.New("profile witness canonical encoding/bounds")
	}
	seen := map[common.Hash]bool{}
	var last common.Hash
	for i, a := range w.Allowances {
		k := profileAllowanceSlot(a)
		if a.Owner == (common.Address{}) || a.Spender == (common.Address{}) || seen[k] || (i > 0 && bytes.Compare(last[:], k[:]) >= 0) {
			return w, errors.New("profile allowance witness addresses/order")
		}
		seen[k] = true
		last = k
	}
	last = common.Hash{}
	for i, a := range w.Nonces {
		k := profileNonceSlot(a)
		if a == (common.Address{}) || seen[k] || (i > 0 && bytes.Compare(last[:], k[:]) >= 0) {
			return w, errors.New("profile nonce witness addresses/order")
		}
		seen[k] = true
		last = k
	}
	return w, nil
}
func profileStringSlots(out map[common.Hash]common.Hash, slot common.Hash, s string) {
	b := []byte(s)
	if len(b) < 32 {
		var word common.Hash
		copy(word[:], b)
		word[31] = byte(len(b) * 2)
		out[slot] = word
		return
	}
	out[slot] = common.BigToHash(big.NewInt(int64(len(b)*2 + 1)))
	start := crypto.Keccak256Hash(slot.Bytes())
	for i := 0; i < len(b); i += 32 {
		var word common.Hash
		end := i + 32
		if end > len(b) {
			end = len(b)
		}
		copy(word[:], b[i:end])
		out[customSlotOffset(start, int64(i/32))] = word
	}
}
func profileStaticSlots(beacon, owner common.Address) map[common.Hash]common.Hash {
	out := zeroCUSDTStaticSlots(beacon, owner)
	profileStringSlots(out, customSlotOffset(reservelessFlagsSlot, 1), profileCUSDTIdentity)
	return out
}
func profileExpectedSlots(r *customCollateralRegistry, ctx sdk.Context, token, beacon, owner common.Address, raw string) (map[common.Hash]common.Hash, error) {
	w, err := parseProfileWitness(raw)
	if err != nil {
		return nil, err
	}
	out := profileStaticSlots(beacon, owner)
	add := func(k common.Hash) error {
		if _, exists := out[k]; exists {
			return errors.New("profile witness static collision")
		}
		out[k] = r.evm.GetState(ctx, token, k)
		return nil
	}
	for _, a := range w.Allowances {
		if err = add(profileAllowanceSlot(a)); err != nil {
			return nil, err
		}
	}
	for _, a := range w.Nonces {
		if err = add(profileNonceSlot(a)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Permissionless relayer differs from permit owner; pinned Solidity verifies
// owner signature. Native failure rolls back the entire EVM nonce/allowance.
func (c *withdrawalController) admitProfilePermit(ctx sdk.Context, sender common.Address, msg core.Message, receipt *ethtypes.Receipt) (bool, error) {
	if c.customCollateral == nil || msg.To == nil || len(msg.Data) < 4 || !bytes.Equal(msg.Data[:4], crypto.Keccak256([]byte("permit(address,address,uint256,uint256,uint8,bytes32,bytes32)"))[:4]) {
		return false, nil
	}
	m, on, err := c.cusdtMigrationAt(ctx)
	if err != nil {
		return true, err
	}
	if !on || m.Mode != zeroProfileMode {
		return false, nil
	}
	p, err := bridgeLabParse(ctx.KVStore(c.customCollateral.store).Get([]byte{bridgeLabKey}))
	if err != nil {
		return true, err
	}
	if *msg.To != p.Token {
		return false, nil
	}
	if ctx.ChainID() != bridgeLabChain || sender == (common.Address{}) || sender != msg.From || msg.Value == nil || msg.Value.Sign() != 0 || len(msg.SetCodeAuthorizations) != 0 || receipt == nil || receipt.Status != 1 || len(msg.Data) != 228 {
		return true, errors.New("profile permit bounded direct call")
	}
	if err = c.bridgeLabAuthenticate(ctx, p, false); err != nil {
		return true, err
	}
	if c.customCollateral.evm.GetState(ctx, c.profile.TokenCenter, reservelessPauseSlot) != (common.Hash{}) {
		return true, errors.New("profile permit center paused")
	}
	a, err := reservelessABIs()
	if err != nil {
		return true, err
	}
	method, err := a.MethodById(msg.Data[:4])
	if err != nil {
		return true, err
	}
	args, err := canonicalReservelessArgs(*method, msg.Data)
	if err != nil {
		return true, err
	}
	owner, spender := args[0].(common.Address), args[1].(common.Address)
	amount := args[2].(*big.Int)
	if owner == (common.Address{}) || spender == (common.Address{}) || !equalReservelessLogs(receipt.Logs, []*ethtypes.Log{reservelessLog(p.Token, "Approval", owner, spender, amount)}) {
		return true, errors.New("profile permit exact approval")
	}
	return true, nil
}

func profileStorageExact(r *customCollateralRegistry, ctx sdk.Context, a common.Address, expected map[common.Hash]common.Hash) error {
	count := 0
	valid := true
	r.evm.ForEachStorage(ctx, a, func(k, v common.Hash) bool {
		count++
		ctx.GasMeter().ConsumeGas(2000, "profile storage coverage")
		if count > 1024 || !zeroStorageValueAllowed(expected, k, v) {
			valid = false
			return false
		}
		return true
	})
	if !valid {
		return errors.New("profile unexpected or oversized token storage")
	}
	for _, k := range profileSortedKeys(expected) {
		if r.evm.GetState(ctx, a, k) != expected[k] {
			return errors.New("profile required slot mismatch")
		}
	}
	return nil
}

func profileSortedKeys(values map[common.Hash]common.Hash) []common.Hash {
	keys := make([]common.Hash, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
	return keys
}

// Shared by the actual zero activation handler. Any historical native financial
// record rejects pristine zero cutover; terminal records are not erased.
func zeroPendingFinancialHistory(store storetypes.KVStore) error {
	for _, prefix := range []byte{nativeBridgeEscrowPrefix, bscProofReplayPrefix} {
		it := store.Iterator([]byte{prefix}, []byte{prefix + 1})
		exists := it.Valid()
		it.Close()
		if exists {
			return errors.New("zero migration has financial proof or escrow history")
		}
	}
	return nil
}
