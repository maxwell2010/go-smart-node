//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	storetypes "cosmossdk.io/store/types"
	"encoding/hex"
	"encoding/json"
	"errors"
	tmproto "github.com/cometbft/cometbft/proto/tendermint/types"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	evmtypes "github.com/cosmos/evm/x/vm/types"
)

const migrationAuditModule = "__cusdt_migration_audit_only__"

func migrationAuditRequested(modules []string) (bool, error) {
	requested := false
	for _, m := range modules {
		if m == migrationAuditModule {
			requested = true
		}
	}
	if requested && (len(modules) != 1 || modules[0] != migrationAuditModule) {
		return true, errors.New("audit sentinel must be the only module")
	}
	return requested, nil
}

type migrationAuditEntry struct {
	Key   string `json:"key_hex"`
	Value string `json:"value_hex"`
}

func migrationAuditEntries(store storetypes.KVStore) []migrationAuditEntry {
	entries := []migrationAuditEntry{}
	iterator := store.Iterator(nil, nil)
	defer iterator.Close()
	for ; iterator.Valid(); iterator.Next() {
		entries = append(entries, migrationAuditEntry{hex.EncodeToString(iterator.Key()), hex.EncodeToString(iterator.Value())})
	}
	return entries
}

// This is a non-genesis public audit dump. It grants NO import capability.
// The ordinary financial-genesis export guard remains unchanged.
func (app *App) exportCUSDTMigrationLabAudit(ctx sdk.Context, zero bool, jail, modules []string) (servertypes.ExportedApp, bool, error) {
	requested, e := migrationAuditRequested(modules)
	if !requested {
		return servertypes.ExportedApp{}, false, nil
	}
	fail := func(e error) (servertypes.ExportedApp, bool, error) { return servertypes.ExportedApp{}, true, e }
	if e != nil {
		return fail(e)
	}
	if zero || len(jail) != 0 || ctx.ChainID() != bridgeLabChain || app.chainID != bridgeLabChain || app.withdrawals == nil || ctx.BlockHeight() <= 0 || ctx.BlockHeight() != app.LastBlockHeight() {
		return fail(errors.New("audit requires committed exact isolated height, no zero-height or jail transformations"))
	}
	c := app.withdrawals
	if _, on, e := c.cusdtMigrationAt(ctx); e != nil {
		return fail(e)
	} else if !on {
		return fail(errors.New("migration audit requires exact migration config"))
	}
	if e := c.verifyNativeBridgeLabRestored(ctx); e != nil {
		return fail(e)
	}
	pool, e := c.nativeLiquidityPoolAt(ctx)
	if e != nil {
		return fail(e)
	}
	if pool == nil {
		return fail(errors.New("audit pool missing"))
	}
	if e = pool.verifySnapshot(ctx, false); e != nil {
		return fail(e)
	}
	evmExport, e := app.ModuleManager.ExportGenesisForModules(ctx, app.appCodec, []string{evmtypes.ModuleName, "bank", "auth"})
	if e != nil {
		return fail(e)
	}
	envelope := struct {
		Kind                string                     `json:"kind"`
		NotGenesis          bool                       `json:"not_genesis"`
		ChainID             string                     `json:"chain_id"`
		Height              int64                      `json:"height"`
		StateAppHash        string                     `json:"state_app_hash"`
		StateRootBinding    string                     `json:"state_root_binding"`
		PublicModuleExports map[string]json.RawMessage `json:"public_module_exports"`
		EVMExport           json.RawMessage            `json:"evm_export"`
		EVMStore            []migrationAuditEntry      `json:"evm_store_entries"`
		NativeStore         []migrationAuditEntry      `json:"native_store_entries"`
	}{"CUSDT_MIGRATION_AUDIT_SNAPSHOT_NOT_GENESIS", true, ctx.ChainID(), ctx.BlockHeight(), hex.EncodeToString(app.CommitMultiStore().LastCommitID().Hash), "state_height_H_root_requires_signed_header_H_plus_1", evmExport, evmExport[evmtypes.ModuleName], migrationAuditEntries(ctx.KVStore(app.keys[evmtypes.StoreKey])), migrationAuditEntries(ctx.KVStore(c.customCollateral.store))}
	raw, e := json.MarshalIndent(envelope, "", "  ")
	if e != nil {
		return fail(e)
	}
	snapshot, err := migrationAuditPackage(raw, ctx.BlockHeight(), app.GetConsensusParams(ctx))
	if err != nil {
		return fail(err)
	}
	return snapshot, true, nil
}

func migrationAuditPackage(raw []byte, height int64, params tmproto.ConsensusParams) (servertypes.ExportedApp, error) {
	if height <= 0 || params.Block == nil || params.Evidence == nil || params.Validator == nil {
		return servertypes.ExportedApp{}, errors.New("audit packaging requires committed consensus metadata")
	}
	return servertypes.ExportedApp{AppState: raw, Height: height, ConsensusParams: params}, nil
}
