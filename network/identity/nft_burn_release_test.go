//go:build mintcandy_nft_burn_release

package identity

import "testing"

func TestReservelessBurnReleaseDomainAndHeight(t *testing.T) {
	if ReservelessNFTBurnMainnetHeight != 140000 || ReservelessNFTBurnTestnetHeight != 10 {
		t.Fatal("unexpected source-pinned activation heights")
	}
	for _, h := range []int64{-1, 0, 1, 9, 10, 11, ReservelessNFTBurnMainnetHeight - 1, ReservelessNFTBurnMainnetHeight, ReservelessNFTBurnMainnetHeight + 1, 9223372036854775807} {
		mainWant := ProfileChainID == MainnetChainID && h >= ReservelessNFTBurnMainnetHeight
		if got := ReservelessNFTBurnActive(MainnetChainID, MainnetEVMChainID, h); got != mainWant {
			t.Fatalf("mainnet height %d: got %v want %v", h, got, mainWant)
		}
		testWant := ProfileChainID == TestnetChainID && h >= ReservelessNFTBurnTestnetHeight
		if got := ReservelessNFTBurnActive(TestnetChainID, TestnetEVMChainID, h); got != testWant {
			t.Fatalf("testnet height %d: got %v want %v", h, got, testWant)
		}
		for _, pair := range []struct {
			chain string
			evm   uint64
		}{
			{TestnetChainID, MainnetEVMChainID}, {MainnetChainID, TestnetEVMChainID},
			{"mintcandy_990098-2", TestnetEVMChainID}, {"mintcandy_9905401-2", MainnetEVMChainID}, {"decimal_75-1", 75}, {"", 0},
		} {
			if ReservelessNFTBurnActive(pair.chain, pair.evm, h) {
				t.Fatal("wrong signing domain admitted", pair, h)
			}
		}
	}
}
