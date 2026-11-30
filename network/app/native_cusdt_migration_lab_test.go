//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"bytes"
	"encoding/json"
	"github.com/ethereum/go-ethereum/common"
	"testing"
)

func TestCUSDTMigrationConfigFailClosed(t *testing.T) {
	m := cusdtMigrationConfig{OldOwner: common.HexToAddress("0x1004"), SupplyAtoms: "5000000000000000000000", Manifest: common.HexToHash("0x1"), Epoch: common.HexToHash("0x2"), FundingID: common.HexToHash("0x3")}
	raw, _ := json.Marshal(m)
	if _, e := parseCUSDTMigration(raw); e != nil {
		t.Fatal(e)
	}
	for _, v := range []string{"0", "-1", "01", "1.0", "115792089237316195423570985008687907853269984665640564039457584007913129639936"} {
		bad := m
		bad.SupplyAtoms = v
		b, _ := json.Marshal(bad)
		if _, e := parseCUSDTMigration(b); e == nil {
			t.Fatal("invalid supply accepted", v)
		}
	}
	for _, v := range [][]byte{append(raw, []byte(" {}")...), bytes.Replace(raw, []byte("{厶"), []byte(""), 1), []byte(`{"unknown":1}`)} {
		if bytes.Equal(v, raw) {
			continue
		}
		if _, e := parseCUSDTMigration(v); e == nil {
			t.Fatal("malformed accepted")
		}
	}
	if e := validateNativeBridgeLabEnvelope(bridgeLabChain, GenesisState{cusdtMigrationGenesisKey: raw}); e == nil {
		t.Fatal("migration alone accepted")
	}
}
func TestCUSDTMigrationLegacyProofIsNotMint(t *testing.T) {
	p, policy, state, bundle := bscTestFixture(t, "legacy_backing")
	_, out, e := bscProofAuthenticate(p, policy, state, bundle, int64(proofTestNow+10000))
	if e != nil {
		t.Fatal(e)
	}
	if out.Kind != "legacy_backing" || len(out.LegacyData) != 224 || out.SetterAddress != (common.Address{}) || out.SetterSlot != (common.Hash{}) || out.SetterValue != (common.Hash{}) {
		t.Fatal("legacy backing became mint acceptance", out)
	}
	bundle.Kind = "deposit"
	if _, _, e := bscProofAuthenticate(p, policy, state, bundle, int64(proofTestNow+10000)); e == nil {
		t.Fatal("legacy event accepted as Deposit")
	}
}
