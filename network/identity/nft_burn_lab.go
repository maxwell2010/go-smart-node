//go:build mintcandy_nft_burn_lab && !mintcandy_nft_burn_release

package identity

func ReservelessNFTBurnActive(chain string, evmID uint64, height int64) bool {
	return chain == ProfileChainID && chain == TestnetChainID && evmID == TestnetEVMChainID && height > 0
}
