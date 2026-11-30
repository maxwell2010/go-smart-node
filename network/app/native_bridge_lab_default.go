//go:build !mintcandy_bridge_lab

package app

import (
	"encoding/json"
	"errors"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
)

func validateNativeBridgeLabEnvelope(_ string, state GenesisState) error {
	if state["kind"] != nil || state["not_genesis"] != nil {
		return errors.New("audit envelopes are not runnable genesis")
	}

	if state["native_bridge_lab"] != nil || state["native_cusdt_migration_lab"] != nil || state["native_bridge_bsc_proof_lab"] != nil {
		return errors.New("native bridge lab requires explicit test-only binary")
	}
	return nil
}
func initNativeBridgeLab(_ sdk.Context, _ *withdrawalController, _ GenesisState) error { return nil }
func (c *withdrawalController) admitNativeBridgeLab(_ sdk.Context, _ common.Address, _ core.Message, _ *ethtypes.Receipt) (bool, error) {
	return false, nil
}

func (c *withdrawalController) verifyNativeBridgeLabRestored(ctx sdk.Context) error {
	if c.customCollateral != nil && defaultZeroMigrationForbidden(ctx.KVStore(c.customCollateral.store).Get([]byte{0xe9}), ctx.KVStore(c.customCollateral.store).Has([]byte{0xeb})) {
		return errors.New("zero-supply lab provenance forbidden in default binary")
	}
	return nil
}

func (c *withdrawalController) migrationEffectivePool(ctx sdk.Context, p *nativeLiquidityPool) (*nativeLiquidityPool, error) {
	if err := c.verifyNativeBridgeLabRestored(ctx); err != nil {
		return nil, err
	}
	return p, nil
}

func (app *App) exportCUSDTMigrationLabAudit(_ sdk.Context, _ bool, _ []string, modules []string) (servertypes.ExportedApp, bool, error) {
	for _, m := range modules {
		if m == "__cusdt_migration_audit_only__" {
			return servertypes.ExportedApp{}, true, errors.New("migration audit requires isolated lab binary")
		}
	}
	return servertypes.ExportedApp{}, false, nil
}

func defaultZeroMigrationForbidden(raw []byte, applied bool) bool {
	if applied {
		return true
	}
	if raw == nil {
		return false
	}
	var config struct {
		Mode string `json:"mode"`
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		return true
	}
	return config.Mode == "ZERO_SUPPLY_V1" || config.Mode == "ZERO_SUPPLY_PROFILE_V2"
}
