//go:build mintcandy_bridge_lab && !mintcandy_testnet

package app

// Intentionally fail compilation: this lab must never be built without testnet.
var _ = MINTCANDY_BRIDGE_LAB_REQUIRES_MINTCANDY_TESTNET
