//go:build mintcandy_pending_lab && (!mintcandy_bridge_lab || !mintcandy_testnet)

package app

// A pending candidate is never available in public/default/production builds.
var _ = MINTCANDY_PENDING_LAB_REQUIRES_BRIDGE_LAB_AND_TESTNET
