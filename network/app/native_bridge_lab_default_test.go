//go:build !mintcandy_bridge_lab

package app

import (
	"encoding/json"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"testing"
)

func TestBridgeLabDefaultRejectsEnvelope(t *testing.T) {
	if err := validateNativeBridgeLabEnvelope("mintcandy_990098-1", GenesisState{"native_bridge_lab": json.RawMessage(`{}`)}); err == nil {
		t.Fatal("default binary accepted bridge envelope")
	}
	if err := validateNativeBridgeLabEnvelope("mintcandy_990098-1", GenesisState{}); err != nil {
		t.Fatal(err)
	}
}

func TestBridgeLabDefaultRejectsMigrationOnly(t *testing.T) {
	if err := validateNativeBridgeLabEnvelope("mintcandy_990098-1", GenesisState{"native_cusdt_migration_lab": json.RawMessage(`{}`)}); err == nil {
		t.Fatal("default accepted migration-only genesis")
	}
	app := new(App)
	if _, handled, err := app.exportCUSDTMigrationLabAudit(sdk.Context{}, false, nil, []string{"__cusdt_migration_audit_only__"}); !handled || err == nil {
		t.Fatal("default accepted audit sentinel")
	}
}

func TestBridgeLabDefaultAuditNotGenesis(t *testing.T) {
	if err := validateNativeBridgeLabEnvelope("mintcandy_990098-1", GenesisState{"kind": json.RawMessage(`"CUSDT_MIGRATION_AUDIT_SNAPSHOT_NOT_GENESIS"`)}); err == nil {
		t.Fatal("audit imported as genesis")
	}
}
