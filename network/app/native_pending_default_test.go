//go:build mintcandy_bridge_lab && mintcandy_testnet && !mintcandy_pending_lab

package app

import "testing"

func TestNativePendingRouteAbsentWithoutTag(t *testing.T) {
	if nativePendingControllerName("ZeroSupplyController") != "ZeroSupplyController" {
		t.Fatal("legacy runtime changed without pending tag")
	}
	if _, ok := nativePendingArtifact("PendingCUSDTController"); ok {
		t.Fatal("pending artifact enabled without tag")
	}
	if _, _, err := bridgeLabContract("PendingCUSDTController"); err == nil {
		t.Fatal("pending contract available without tag")
	}
}
