//go:build appstate && ((!mintcandy_nft_burn_lab && !mintcandy_nft_burn_release && !mintcandy_nft_burn_replay_fixture) || !mintcandy_testnet)

package systemcontracts_test

func nftBurnFixtureDomain(chain string, evm uint64) (string, uint64) { return chain, evm }
func nftBurnFixtureEVMID(evm uint64) uint64                          { return evm }
