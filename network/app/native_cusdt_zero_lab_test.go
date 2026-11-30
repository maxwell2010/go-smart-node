//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"encoding/json"
	"github.com/ethereum/go-ethereum/common"
	"math/big"
	"testing"
)

func TestCUSDTZeroModeExplicitOnly(t *testing.T) {
	base := cusdtMigrationConfig{Mode: zeroSupplyMode, OldOwner: common.HexToAddress("0x1234"), SupplyAtoms: "5000000000000000000000", Manifest: common.HexToHash("0x1"), Epoch: common.HexToHash("0x2")}
	check := func(m cusdtMigrationConfig, valid bool) {
		t.Helper()
		b, _ := json.Marshal(m)
		_, e := parseCUSDTMigration(b)
		if (e == nil) != valid {
			t.Fatalf("mode parse outcome mode=%s err=%v", m.Mode, e)
		}
	}
	check(base, true)
	bad := base
	bad.Mode = "ZERO_SUPPLY_V2"
	check(bad, false)
	bad = base
	bad.Mode = ""
	check(bad, false)
	bad = base
	bad.FundingID = common.HexToHash("0x3")
	check(bad, false)
	bad = base
	bad.SupplyAtoms = "0"
	check(bad, false)
	bad = base
	bad.OldOwner = common.Address{}
	check(bad, false)
	bad = base
	bad.Manifest = common.Hash{}
	check(bad, false)
	bad = base
	bad.Epoch = common.Hash{}
	check(bad, false)
	legacy := base
	legacy.Mode = ""
	legacy.FundingID = common.HexToHash("0x3")
	check(legacy, true)
}

func TestCUSDTZeroPendingStorageFailClosed(t *testing.T) {
	config := map[common.Hash]common.Hash{common.Hash{}: common.HexToHash("0x1234")}
	if !zeroStorageValueAllowed(config, common.Hash{}, common.HexToHash("0x1234")) {
		t.Fatal("known config rejected")
	}
	if zeroStorageValueAllowed(config, common.Hash{}, common.HexToHash("0x9999")) {
		t.Fatal("mismatched config accepted")
	}
	for _, slot := range []common.Hash{common.BigToHash(big.NewInt(5)), common.BigToHash(big.NewInt(6)), common.BigToHash(big.NewInt(9)), common.HexToHash("0x99abc")} {
		if zeroStorageValueAllowed(config, slot, common.BigToHash(big.NewInt(1))) {
			t.Fatal("nonzero pending/unknown storage accepted")
		}
		if !zeroStorageValueAllowed(config, slot, common.Hash{}) {
			t.Fatal("zero tombstone rejected")
		}
	}
	token := zeroCUSDTStaticSlots(common.HexToAddress("0x101"), common.HexToAddress("0x102"))
	for _, slot := range []common.Hash{common.HexToHash("0xbaba"), common.HexToHash("0xcaca"), common.HexToHash("0xdada")} {
		if zeroStorageValueAllowed(token, slot, common.BigToHash(big.NewInt(1))) {
			t.Fatal("hidden balance/allowance/permit nonce accepted")
		}
	}
}
