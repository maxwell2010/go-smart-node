//go:build mintcandy_nft_burn_lab && !mintcandy_testnet

package app

// Intentionally fail compilation: the lab must never be a mainnet build.
var _ = MINTCANDY_NFT_BURN_LAB_REQUIRES_MINTCANDY_TESTNET
