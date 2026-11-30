//go:build mintcandy_nft_burn_lab && mintcandy_testnet

package main

import sdkversion "github.com/cosmos/cosmos-sdk/version"

func init() {
	sdkversion.Name = "MintCandy-NFT-Burn-Lab"
	sdkversion.AppName = "mcnd-nft-burn-lab"
	sdkversion.Version = "1.2.4-nft-burn-lab"
	sdkversion.Commit = "9dcddf5c9e5a5c84b912d30502eb7f484d95a95b+nft-reserveless-burn-lab"
}
