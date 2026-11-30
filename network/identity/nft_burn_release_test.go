//go:build mintcandy_nft_burn_release

package identity

import "testing"

func TestReservelessBurnReleaseDomainAndHeight(t *testing.T) {
	for _, h := range []int64{-1, 0, 1, 9, 10, 11, 1000000, 9223372036854775807} {
		if ReservelessNFTBurnActive(MainnetChainID, MainnetEVMChainID, h) {
			t.Fatal("candidate must not activate mainnet", h)
		}
		want := ProfileChainID == TestnetChainID && h >= 10
		if got := ReservelessNFTBurnActive(TestnetChainID, TestnetEVMChainID, h); got != want {
			t.Fatalf("height %d: got %v want %v", h, got, want)
		}
		for _, pair := range []struct {
			chain string
			evm   uint64
		}{
			{TestnetChainID, MainnetEVMChainID}, {MainnetChainID, TestnetEVMChainID},
			{"mintcandy_990098-2", TestnetEVMChainID}, {"decimal_75-1", 75}, {"", 0},
		} {
			if ReservelessNFTBurnActive(pair.chain, pair.evm, h) {
				t.Fatal("wrong signing domain admitted", pair)
			}
		}
	}
}
