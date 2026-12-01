//go:build mintcandy_nft_burn_release

package identity

// Proposed activation candidate only; installation is not approved.
// Height is source-pinned and cannot be changed by local flags or environment.
const ReservelessNFTBurnMainnetHeight int64 = 140000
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
