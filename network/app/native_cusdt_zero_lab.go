//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"bytes"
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

const zeroSupplyMode = "ZERO_SUPPLY_V1"
const zeroSupplyAppliedKey byte = 0xeb

type zeroSupplyRecord struct {
	Kind                    string                     `json:"kind"`
	Version                 uint32                     `json:"version"`
	Config                  cusdtMigrationConfig       `json:"config"`
	Profile                 bridgeLabConfig            `json:"profile"`
	LegacyPin               NativeLiquidityPoolProfile `json:"legacy_pin"`
	Actor                   common.Address             `json:"actor"`
	ActivationID            common.Hash                `json:"activation_id"`
	FinancialStorageDigests []common.Hash              `json:"financial_storage_digests"`
	Height                  int64                      `json:"height"`
}

func (c *withdrawalController) migrationApplied(ctx sdk.Context, m cusdtMigrationConfig) bool {
	if c.customCollateral == nil {
		return false
	}
	if isZeroMode(m.Mode) {
		return ctx.KVStore(c.customCollateral.store).Has([]byte{zeroSupplyAppliedKey})
	}
	return ctx.KVStore(c.customCollateral.store).Has([]byte{cusdtMigrationAppliedKey})
}

func zeroActivationID(p bridgeLabConfig, m cusdtMigrationConfig) common.Hash {
	if m.Mode == zeroProfileMode {
		return crypto.Keccak256Hash([]byte(zeroProfileMode), []byte(bridgeLabChain), p.Domain.Bytes(), m.Manifest.Bytes(), m.Epoch.Bytes(), m.OldOwner.Bytes(), p.Token.Bytes(), p.Controller.Bytes(), crypto.Keccak256([]byte(m.ProfileWitness)))
	}
	return crypto.Keccak256Hash([]byte("CUSDT_ZERO_SUPPLY_V1"), []byte(bridgeLabChain), p.Domain.Bytes(), m.Manifest.Bytes(), m.Epoch.Bytes(), m.OldOwner.Bytes(), p.Token.Bytes(), p.Controller.Bytes())
}

func zeroStorageExact(r *customCollateralRegistry, ctx sdk.Context, address common.Address, expected map[common.Hash]common.Hash) error {
	valid := true
	r.evm.ForEachStorage(ctx, address, func(k, v common.Hash) bool {
		if !zeroStorageValueAllowed(expected, k, v) {
			valid = false
			return false
		}
		return true
	})
	if !valid {
		return errors.New("zero mode has unexpected financial storage")
	}
	keys := make([]common.Hash, 0, len(expected))
	for k := range expected {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
	for _, k := range keys {
		if r.evm.GetState(ctx, address, k) != expected[k] {
			return errors.New("zero mode configured storage differs")
		}
	}
	return nil
}

func zeroStorageValueAllowed(expected map[common.Hash]common.Hash, k, v common.Hash) bool {
	return v == (common.Hash{}) || expected[k] == v
}
func zeroCUSDTStaticSlots(beacon, owner common.Address) map[common.Hash]common.Hash {
	short := func(text string) common.Hash {
		var w common.Hash
		copy(w[:], []byte(text))
		w[31] = byte(len(text) * 2)
		return w
	}
	var flags common.Hash
	flags[30], flags[31] = 1, 1
	eip := common.HexToHash("0xa16a46d94261c7517cc8ff89f61c0ce93598e3c849801011dee649a6a557d100")
	return map[common.Hash]common.Hash{
		customBeaconSlot: customAddressWord(beacon), customOwnableSlot: customAddressWord(owner), reservelessFlagsSlot: flags, reservelessCapSlot: common.BigToHash(new(big.Int).Exp(big.NewInt(10), big.NewInt(25), nil)),
		customSlotOffset(customERC20Slot, 3): short("CUSDT"), customSlotOffset(customERC20Slot, 4): short("cusdt"), customSlotOffset(eip, 2): short("CUSDT"), customSlotOffset(eip, 3): short("1"),
		common.HexToHash("0xf0c57e16840df040f15088dc2f81fe391c3923bec73e23a9662efc9c229c6a00"): common.BigToHash(big.NewInt(1)), customSlotOffset(reservelessFlagsSlot, 1): short("bridge-lab"),
	}
}

func (c *withdrawalController) applyZeroCUSDTMigration(ctx sdk.Context, sender common.Address, msg core.Message, receipt *ethtypes.Receipt, p bridgeLabConfig, m cusdtMigrationConfig) error {
	r := c.customCollateral
	if ctx.ChainID() != bridgeLabChain || r == nil || !isZeroMode(m.Mode) || m.FundingID != (common.Hash{}) || sender != m.OldOwner || msg.From != sender || msg.To == nil || *msg.To != p.Controller || msg.Value == nil || msg.Value.Sign() != 0 || len(msg.Data) != 68 || receipt == nil || receipt.Status != 1 {
		return errors.New("zero migration requires authenticated legacy owner")
	}
	raw, on, err := c.cusdtMigrationAt(ctx)
	if err != nil {
		return err
	}
	if !on || raw != m {
		return errors.New("zero migration consent differs")
	}
	if !bytes.Equal(msg.Data[:4], crypto.Keccak256([]byte("activateZeroSupply(bytes32,bytes32)"))[:4]) || !bytes.Equal(msg.Data[4:36], m.Manifest.Bytes()) || !bytes.Equal(msg.Data[36:68], m.Epoch.Bytes()) {
		return errors.New("zero migration calldata pins")
	}
	expected := []*ethtypes.Log{{Address: p.Controller, Topics: []common.Hash{crypto.Keccak256Hash([]byte("ZeroSupplyActivated(bytes32,bytes32)")), m.Manifest, m.Epoch}}}
	if !equalReservelessLogs(receipt.Logs, expected) {
		return errors.New("zero migration marker mismatch")
	}
	store := ctx.KVStore(r.store)
	if store.Has([]byte{zeroSupplyAppliedKey}) || store.Has([]byte{cusdtMigrationAppliedKey}) {
		return errors.New("zero migration already applied or mixed provenance")
	}
	if r.evm.GetState(ctx, p.Token, customOwnableSlot) != customAddressWord(m.OldOwner) || r.evm.GetState(ctx, p.Token, customSlotOffset(customERC20Slot, 2)) != (common.Hash{}) {
		return errors.New("zero migration requires old owner and zero supply")
	}
	beacon, err := r.authenticateReservelessFamily(ctx)
	if err != nil {
		return err
	}
	// V1 rejects every nonzero mapping. V2 preserves only derived, declared
	// allowance and nonce slots; both modes reject hidden balances and unknowns.
	// Neither mode clears storage or imports unauthenticated history.
	slots := zeroCUSDTStaticSlots(beacon, m.OldOwner)
	if m.Mode == zeroProfileMode {
		ctx.GasMeter().ConsumeGas(400000, "profile full storage witness")
		slots, err = profileExpectedSlots(r, ctx, p.Token, beacon, m.OldOwner, m.ProfileWitness)
		if err != nil {
			return err
		}
	}
	if m.Mode == zeroProfileMode {
		err = profileStorageExact(r, ctx, p.Token, slots)
	} else {
		err = zeroStorageExact(r, ctx, p.Token, slots)
	}
	if err != nil {
		return err
	}

	if err = zeroPendingFinancialHistory(store); err != nil {
		return err
	}
	controllerSlots := map[common.Hash]common.Hash{}
	for i, v := range []common.Hash{customAddressWord(p.Token), customAddressWord(p.Verifier), p.Domain, customAddressWord(p.Vault), customAddressWord(p.ExternalToken)} {
		controllerSlots[common.BigToHash(big.NewInt(int64(i)))] = v
	}
	if err = zeroStorageExact(r, ctx, p.Controller, controllerSlots); err != nil {
		return err
	}
	if err = zeroStorageExact(r, ctx, p.Verifier, map[common.Hash]common.Hash{{}: customAddressWord(p.Admin)}); err != nil {
		return err
	}
	pool, err := c.nativeLiquidityPoolAt(ctx)
	if err != nil {
		return err
	}
	if pool == nil || pool.pin.Initializer != m.OldOwner || pool.pin.CUSDTOwner != m.OldOwner || pool.pin.CUSDT != p.Token {
		return errors.New("zero migration requires original pool")
	}
	if err = pool.verifySnapshot(ctx, false); err != nil {
		return err
	}
	first, second, err := pool.pair(ctx)
	if err != nil {
		return err
	}
	if first != pool.wrapper || second != p.Token {
		return errors.New("zero migration requires initialized existing pair")
	}
	if reservelessBalance(r, ctx, p.Token, pool.pin.Address).Sign() != 0 || reservelessBalance(r, ctx, pool.wrapper, pool.pin.Address).Sign() != 0 {
		return errors.New("zero migration pool has custody")
	}
	var token0 common.Hash
	copy(token0[11:31], first.Bytes())
	if err = zeroStorageExact(r, ctx, pool.pin.Address, map[common.Hash]common.Hash{common.BigToHash(big.NewInt(3)): token0, common.BigToHash(big.NewInt(4)): customAddressWord(second)}); err != nil {
		return err
	}
	before := []common.Hash{migrationStorageDigest(r, ctx, p.Token, true), migrationStorageDigest(r, ctx, pool.pin.Address, false), migrationStorageDigest(r, ctx, pool.wrapper, false)}
	child, write := ctx.CacheContext()
	r.evm.SetState(child, p.Token, customOwnableSlot, customAddressWord(p.Controller).Bytes())
	record := zeroSupplyRecord{Kind: m.Mode, Version: zeroRecordVersion(m.Mode), Config: m, Profile: p, LegacyPin: pool.pin, Actor: sender, ActivationID: zeroActivationID(p, m), FinancialStorageDigests: before, Height: ctx.BlockHeight()}
	encoded, _ := json.Marshal(record)
	child.KVStore(r.store).Set([]byte{zeroSupplyAppliedKey}, encoded)
	effective, err := c.nativeLiquidityPoolAt(child)
	if err != nil {
		return err
	}
	if effective == nil {
		return errors.New("zero effective pool missing")
	}
	if err = effective.verifySnapshot(child, false); err != nil {
		return err
	}
	after := []common.Hash{migrationStorageDigest(r, child, p.Token, true), migrationStorageDigest(r, child, pool.pin.Address, false), migrationStorageDigest(r, child, pool.wrapper, false)}
	for i := range before {
		if before[i] != after[i] {
			return errors.New("zero migration changed financial storage")
		}
	}
	child.EventManager().EmitEvent(sdk.NewEvent("mintcandy_cusdt_zero_authority_migrated", sdk.NewAttribute("manifest", m.Manifest.Hex()), sdk.NewAttribute("epoch", m.Epoch.Hex()), sdk.NewAttribute("old_owner", m.OldOwner.Hex()), sdk.NewAttribute("new_owner", p.Controller.Hex())))
	write()
	return nil
}

func (c *withdrawalController) zeroEffectivePool(ctx sdk.Context, legacy *nativeLiquidityPool) (*nativeLiquidityPool, error) {
	if c.customCollateral == nil || ctx.ChainID() != bridgeLabChain {
		return nil, errors.New("zero migration outside isolated chain")
	}
	store := ctx.KVStore(c.customCollateral.store)
	if store.Has([]byte{cusdtMigrationAppliedKey}) {
		return nil, errors.New("mixed positive and zero migration records")
	}
	var rec zeroSupplyRecord
	raw := store.Get([]byte{zeroSupplyAppliedKey})
	if err := bscProofJSON(raw, &rec, 32000); err != nil {
		return nil, err
	}
	canonical, _ := json.Marshal(rec)
	if !bytes.Equal(raw, canonical) {
		return nil, errors.New("noncanonical zero migration record")
	}
	m, on, err := c.cusdtMigrationAt(ctx)
	if err != nil {
		return nil, err
	}
	if !on || !isZeroMode(m.Mode) || rec.Config != m || rec.Kind != m.Mode || rec.Version != zeroRecordVersion(m.Mode) || rec.Height <= 0 || rec.Height > ctx.BlockHeight() || rec.Actor != m.OldOwner || rec.ActivationID != (zeroActivationID(rec.Profile, m)) || len(rec.FinancialStorageDigests) != 3 || legacy == nil || rec.LegacyPin != legacy.pin || legacy.pin.Initializer != m.OldOwner || legacy.pin.CUSDTOwner != m.OldOwner {
		return nil, errors.New("invalid zero migration provenance")
	}
	p, err := bridgeLabParse(store.Get([]byte{bridgeLabKey}))
	if err != nil {
		return nil, err
	}
	if p != rec.Profile || p.Token != legacy.pin.CUSDT || c.customCollateral.evm.GetState(ctx, p.Token, customOwnableSlot) != customAddressWord(p.Controller) {
		return nil, errors.New("zero migration effective role mismatch")
	}
	profile := c.profile
	profile.NativePool = legacy.pin
	profile.NativePool.CUSDTOwner = p.Controller
	return newNativeLiquidityPool(profile, c.customCollateral)
}
