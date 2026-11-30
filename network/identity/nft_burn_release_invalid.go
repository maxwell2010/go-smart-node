//go:build (mintcandy_nft_burn_release && mintcandy_nft_burn_lab) || (mintcandy_nft_burn_release && !mintcandy_testnet && !mintcandy_mainnet)

package identity

var _ = MINTCANDY_NFT_BURN_RELEASE_REQUIRES_ONE_NETWORK_AND_NO_LAB_TAG
