//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"bytes"
	"encoding/json"
	"errors"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"math/big"
	"sort"
)

const cusdtMigrationGenesisKey = "native_cusdt_migration_lab"
const cusdtMigrationConfigKey byte = 0xe9
const cusdtMigrationAppliedKey byte = 0xea

// Consent is immutable isolated-genesis configuration. No transaction may set it.
type cusdtMigrationConfig struct {
	Mode           string         `json:"mode,omitempty"`
	ProfileWitness string         `json:"profile_witness,omitempty"`
	OldOwner       common.Address `json:"old_owner"`
	SupplyAtoms    string         `json:"supply_atoms"`
	Manifest       common.Hash    `json:"manifest"`
	Epoch          common.Hash    `json:"epoch"`
	FundingID      common.Hash    `json:"funding_id"`
}
type cusdtMigrationRecord struct {
	ReplayID                common.Hash                `json:"replay_id"`
	FinancialStorageDigests []common.Hash              `json:"financial_storage_digests"`
	Version                 uint32                     `json:"version"`
	Config                  cusdtMigrationConfig       `json:"config"`
	Profile                 bridgeLabConfig            `json:"profile"`
	LegacyPin               NativeLiquidityPoolProfile `json:"legacy_pin"`
	SourceBlock             common.Hash                `json:"source_block"`
	SourceHeight            uint64                     `json:"source_height"`
	FundingAmount           string                     `json:"funding_amount"`
	ClaimHash               common.Hash                `json:"claim_hash"`
	Height                  int64                      `json:"height"`
}

func parseCUSDTMigration(raw []byte) (cusdtMigrationConfig, error) {
	var m cusdtMigrationConfig
	if err := bscProofJSON(raw, &m, 24000); err != nil {
		return m, err
	}
	supply, ok := new(big.Int).SetString(m.SupplyAtoms, 10)
	if !ok || supply.Sign() <= 0 || supply.BitLen() > 256 || supply.String() != m.SupplyAtoms || m.OldOwner == (common.Address{}) || m.Manifest == (common.Hash{}) || m.Epoch == (common.Hash{}) || (m.FundingID == (common.Hash{}) && !isZeroMode(m.Mode)) || (m.Mode != "" && !isZeroMode(m.Mode)) || (isZeroMode(m.Mode) && m.FundingID != (common.Hash{})) {
		return m, errors.New("invalid migration manifest pins")
	}
	if m.Mode == zeroProfileMode {
		if _, e := parseProfileWitness(m.ProfileWitness); e != nil {
			return m, e
		}
	} else if m.ProfileWitness != "" {
		return m, errors.New("profile witness requires V2 mode")
	}
	return m, nil
}
func (c *withdrawalController) cusdtMigrationAt(ctx sdk.Context) (cusdtMigrationConfig, bool, error) {
	if c.customCollateral == nil {
		return cusdtMigrationConfig{}, false, nil
	}
	raw := ctx.KVStore(c.customCollateral.store).Get([]byte{cusdtMigrationConfigKey})
	if raw == nil {
		return cusdtMigrationConfig{}, false, nil
	}
	if ctx.ChainID() != bridgeLabChain {
		return cusdtMigrationConfig{}, true, errors.New("migration outside isolated chain")
	}
	m, e := parseCUSDTMigration(raw)
	return m, true, e
}
func (c *withdrawalController) initCUSDTMigration(ctx sdk.Context, state GenesisState, p bridgeLabConfig) error {
	raw := state[cusdtMigrationGenesisKey]
	if raw == nil {
		return nil
	}
	m, e := parseCUSDTMigration(raw)
	if e != nil {
		return e
	}
	if ctx.ChainID() != bridgeLabChain || m.OldOwner == p.Controller || m.OldOwner == p.Verifier || m.OldOwner == p.Token || m.OldOwner == p.Vault || m.OldOwner == p.ExternalToken || m.OldOwner != p.Admin {
		return errors.New("migration old owner must be exact isolated founder")
	}
	if c.profile.NativePool.Initializer != m.OldOwner || c.profile.NativePool.CUSDTOwner != m.OldOwner || c.profile.NativePool.CUSDT != p.Token {
		return errors.New("migration requires legacy pool pins")
	}
	canonical, _ := json.Marshal(m)
	ctx.KVStore(c.customCollateral.store).Set([]byte{cusdtMigrationConfigKey}, canonical)
	return nil
}
func (c *withdrawalController) migrationExpectedOwner(ctx sdk.Context, p bridgeLabConfig) (common.Address, error) {
	m, on, e := c.cusdtMigrationAt(ctx)
	if e != nil {
		return common.Address{}, e
	}
	if !on {
		return p.Controller, nil
	}
	if c.migrationApplied(ctx, m) {
		return p.Controller, nil
	}
	return m.OldOwner, nil
}
func migrationStorageDigest(r *customCollateralRegistry, ctx sdk.Context, a common.Address, excludeOwner bool) common.Hash {
	values := map[common.Hash]common.Hash{}
	keys := []common.Hash{}
	r.evm.ForEachStorage(ctx, a, func(k, v common.Hash) bool {
		if excludeOwner && k == customOwnableSlot {
			return true
		}
		if v != (common.Hash{}) {
			keys = append(keys, k)
			values[k] = v
		}
		return true
	})
	sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
	var raw []byte
	for _, k := range keys {
		raw = append(raw, k.Bytes()...)
		raw = append(raw, values[k].Bytes()...)
	}
	return crypto.Keccak256Hash(raw)
}
func (c *withdrawalController) applyCUSDTLegacyBacking(ctx sdk.Context, p bridgeLabConfig, a BSCProofLabAcceptance) error {
	m, on, e := c.cusdtMigrationAt(ctx)
	if e != nil {
		return e
	}
	if !on || isZeroMode(m.Mode) {
		return errors.New("legacy backing without positive-supply migration consent")
	}
	r := c.customCollateral
	store := ctx.KVStore(r.store)
	if store.Has([]byte{cusdtMigrationAppliedKey}) {
		return errors.New("CUSDT migration already applied")
	}
	if a.Kind != "legacy_backing" || a.ClaimID != m.FundingID || len(a.LegacyData) != 224 {
		return errors.New("legacy funding id/layout mismatch")
	}
	word := func(i int) common.Hash { return common.BytesToHash(a.LegacyData[i*32 : (i+1)*32]) }
	S, _ := new(big.Int).SetString(m.SupplyAtoms, 10)
	if word(1) != p.Domain || word(2) != m.Epoch || word(3) != m.Manifest || word(4) != customAddressWord(p.Token) || word(5) != customAddressWord(p.Controller) || word(6) != common.BigToHash(S) || a.Amount.Cmp(S) < 0 {
		return errors.New("legacy funding binding or shortfall")
	}
	if r.evm.GetState(ctx, p.Token, customOwnableSlot) != customAddressWord(m.OldOwner) || r.evm.GetState(ctx, p.Token, customSlotOffset(customERC20Slot, 2)) != common.BigToHash(S) {
		return errors.New("migration authority or supply fence mismatch")
	}
	// Baseline cutover has no previously accepted user bridge liabilities.
	if r.evm.GetState(ctx, p.Controller, common.BigToHash(big.NewInt(5))) != (common.Hash{}) || r.evm.GetState(ctx, p.Controller, common.BigToHash(big.NewInt(6))) != (common.Hash{}) || reservelessBalance(r, ctx, p.Token, p.Controller).Sign() != 0 {
		return errors.New("migration pending escrow or claims")
	}
	pool, e := c.nativeLiquidityPoolAt(ctx)
	if e != nil {
		return e
	}
	if pool == nil || pool.pin.Initializer != m.OldOwner || pool.pin.CUSDTOwner != m.OldOwner || pool.pin.CUSDT != p.Token {
		return errors.New("legacy pool missing")
	}
	if e = pool.verifySnapshot(ctx, false); e != nil {
		return e
	}
	first, second, e := pool.pair(ctx)
	if e != nil || first == (common.Address{}) || second != p.Token || r.evm.GetState(ctx, pool.pin.Address, common.BigToHash(big.NewInt(1))) == (common.Hash{}) {
		return errors.New("migration requires existing nonempty pool")
	}
	before := []common.Hash{migrationStorageDigest(r, ctx, p.Token, true), migrationStorageDigest(r, ctx, pool.pin.Address, false), migrationStorageDigest(r, ctx, pool.wrapper, false)}
	child, write := ctx.CacheContext()
	r.evm.SetState(child, p.Token, customOwnableSlot, customAddressWord(p.Controller).Bytes())
	record := cusdtMigrationRecord{ReplayID: a.ReplayID, FinancialStorageDigests: before, Version: 1, Config: m, Profile: p, LegacyPin: pool.pin, SourceBlock: a.SourceBlock, SourceHeight: a.SourceHeight, FundingAmount: a.Amount.String(), ClaimHash: a.ClaimHash, Height: ctx.BlockHeight()}
	raw, _ := json.Marshal(record)
	child.KVStore(r.store).Set([]byte{cusdtMigrationAppliedKey}, raw)
	migrated, e := c.nativeLiquidityPoolAt(child)
	if e != nil {
		return e
	}
	if e = migrated.verifySnapshot(child, false); e != nil {
		return e
	}
	after := []common.Hash{migrationStorageDigest(r, child, p.Token, true), migrationStorageDigest(r, child, pool.pin.Address, false), migrationStorageDigest(r, child, pool.wrapper, false)}
	for i := range before {
		if before[i] != after[i] {
			return errors.New("migration changed financial storage")
		}
	}
	child.EventManager().EmitEvent(sdk.NewEvent("mintcandy_cusdt_authority_migrated", sdk.NewAttribute("manifest", m.Manifest.Hex()), sdk.NewAttribute("funding_id", m.FundingID.Hex()), sdk.NewAttribute("old_owner", m.OldOwner.Hex()), sdk.NewAttribute("new_owner", p.Controller.Hex())))
	write()
	return nil
}
func (c *withdrawalController) migrationEffectivePool(ctx sdk.Context, legacy *nativeLiquidityPool) (*nativeLiquidityPool, error) {
	if c.customCollateral == nil {
		return legacy, nil
	}
	store := ctx.KVStore(c.customCollateral.store)
	if store.Has([]byte{zeroSupplyAppliedKey}) {
		return c.zeroEffectivePool(ctx, legacy)
	}
	raw := store.Get([]byte{cusdtMigrationAppliedKey})
	if raw == nil {
		return legacy, nil
	}
	var rec cusdtMigrationRecord
	if e := bscProofJSON(raw, &rec, 4096); e != nil {
		return nil, e
	}
	canon, _ := json.Marshal(rec)
	if !bytes.Equal(raw, canon) {
		return nil, errors.New("noncanonical migration provenance")
	}
	m, on, e := c.cusdtMigrationAt(ctx)
	if e != nil {
		return nil, e
	}
	if !on || rec.Version != 1 || rec.Config != m || rec.Height <= 0 || rec.SourceHeight == 0 || rec.SourceBlock == (common.Hash{}) || rec.ClaimHash == (common.Hash{}) || legacy == nil || legacy.pin != rec.LegacyPin || rec.LegacyPin.Initializer != m.OldOwner || rec.LegacyPin.CUSDTOwner != m.OldOwner {
		return nil, errors.New("invalid migration provenance")
	}
	p, e := bridgeLabParse(store.Get([]byte{bridgeLabKey}))
	if e != nil || rec.Profile != p {
		return nil, errors.New("migration bridge pins changed")
	}
	if rec.ReplayID == (common.Hash{}) || !bytes.Equal(store.Get(append([]byte{bscProofReplayPrefix}, rec.ReplayID.Bytes()...)), rec.ClaimHash.Bytes()) || len(rec.FinancialStorageDigests) != 3 {
		return nil, errors.New("migration backing proof provenance missing")
	}
	amount, ok := new(big.Int).SetString(rec.FundingAmount, 10)
	S, _ := new(big.Int).SetString(m.SupplyAtoms, 10)
	if !ok || amount.Sign() < 0 || amount.BitLen() > 256 || amount.Cmp(S) < 0 {
		return nil, errors.New("migration funding provenance")
	}
	if c.customCollateral.evm.GetState(ctx, p.Token, customOwnableSlot) != customAddressWord(p.Controller) {
		return nil, errors.New("migrated owner mismatch")
	}
	profile := c.profile
	profile.NativePool = legacy.pin
	profile.NativePool.CUSDTOwner = p.Controller
	return newNativeLiquidityPool(profile, c.customCollateral)
}
