//go:build mintcandy_symbol_lab && mintcandy_testnet && mintcandy_coordinated_assets && !mintcandy_mainnet

package app

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/maxwell2010/go-smart-node/network/identity"
)

// Pinned to the sponsor of the separately generated symbol laboratory. The
// production pool pin and the normal coordinated rehearsal remain unchanged.
func coordinatedPoolPin(ctx sdk.Context, r *customCollateralRegistry) NativeLiquidityPoolProfile {
	issuer := common.HexToAddress("0x68626B0654c9c937e7Dd299B4ADa84550CB22B66")
	return NativeLiquidityPoolProfile{
		Address:     nativeLiquidityPoolUpgradeAddress(identity.TestnetChainID),
		CUSDT:       common.BytesToAddress(ctx.KVStore(r.store).Get(symbolKey("cusdt"))),
		CUSDTOwner:  issuer,
		Initializer: issuer,
	}
}
