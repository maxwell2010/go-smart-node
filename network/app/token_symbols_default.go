//go:build !mintcandy_symbol_lab || !mintcandy_testnet || mintcandy_mainnet

package app

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
)

func nativePoolCUSDTName() string { return "CUSDT" }

func (*App) applyTokenSymbols(sdk.Context) error                                   { return nil }
func (*customCollateralRegistry) symbolArtifact(_ sdk.Context, name string) string { return name }
func (*customCollateralRegistry) symbolRuntime(_ sdk.Context, _ string, old []byte) []byte {
	return old
}
func (r *customCollateralRegistry) symbolProxyMatches(ctx sdk.Context, token, _ common.Address, _ uint8, old []byte) bool {
	return r.exactCode(ctx, token, old)
}
