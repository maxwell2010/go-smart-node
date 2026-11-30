//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"encoding/json"
	tmproto "github.com/cometbft/cometbft/proto/tendermint/types"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
	"testing"
)

func TestCUSDTMigrationAuditExplicitOnly(t *testing.T) {
	for _, modules := range [][]string{nil, {"evm"}, {"validator"}} {
		on, e := migrationAuditRequested(modules)
		if on || e != nil {
			t.Fatal("ordinary export became audit")
		}
	}
	on, e := migrationAuditRequested([]string{migrationAuditModule})
	if !on || e != nil {
		t.Fatal("explicit audit rejected")
	}
	for _, modules := range [][]string{{"evm", migrationAuditModule}, {migrationAuditModule, "evm"}, {migrationAuditModule, migrationAuditModule}} {
		on, e := migrationAuditRequested(modules)
		if !on || e == nil {
			t.Fatal("mixed sentinel accepted")
		}
	}
}

func TestCUSDTMigrationAuditCannotImport(t *testing.T) {
	for _, g := range []GenesisState{{"kind": json.RawMessage(`"CUSDT_MIGRATION_AUDIT_SNAPSHOT_NOT_GENESIS"`)}, {"not_genesis": json.RawMessage(`true`)}} {
		if err := validateNativeBridgeLabEnvelope(bridgeLabChain, g); err == nil {
			t.Fatal("audit accepted as genesis")
		}
	}
}

func TestCUSDTMigrationAuditCLIPackageConsensus(t *testing.T) {
	if _, err := migrationAuditPackage([]byte(`{}`), 1, tmproto.ConsensusParams{}); err == nil {
		t.Fatal("nil consensus metadata accepted")
	}
	params := tmproto.ConsensusParams{Block: &tmproto.BlockParams{MaxBytes: 1000000, MaxGas: -1}, Evidence: &tmproto.EvidenceParams{}, Validator: &tmproto.ValidatorParams{PubKeyTypes: []string{"ed25519"}}}
	out, err := migrationAuditPackage([]byte(`{"not_genesis":true}`), 3, params)
	if err != nil {
		t.Fatal(err)
	}
	// Reproduce the actual SDK CLI wrapper which panicked before this fix.
	outer := genutiltypes.NewConsensusGenesis(out.ConsensusParams, out.Validators)
	if outer == nil || outer.Params.Block.MaxBytes != 1000000 || out.Height != 3 {
		t.Fatal("audit consensus metadata lost")
	}
}
