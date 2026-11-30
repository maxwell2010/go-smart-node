//go:build mintcandy_nft_burn_release

package identity

// No mainnet activation is approved by this candidate. A later reviewed source
// change must select a height; local flags and environment cannot enable it.
const ReservelessNFTBurnMainnetHeight int64 = 0
const ReservelessNFTBurnTestnetHeight int64 = 10

func ReservelessNFTBurnActive(chain string, evmID uint64, height int64) bool {
	if chain != ProfileChainID || height <= 0 {
		return false
	}
	if chain == MainnetChainID && evmID == MainnetEVMChainID {
		return ReservelessNFTBurnMainnetHeight > 0 && height >= ReservelessNFTBurnMainnetHeight
	}
	return chain == TestnetChainID && evmID == TestnetEVMChainID && height >= ReservelessNFTBurnTestnetHeight
}
