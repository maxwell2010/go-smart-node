//go:build !mintcandy_nft_burn_lab && !mintcandy_nft_burn_release

package app

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/core"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
)

// Production/default builds preserve the existing NFT admission policy.
func (c *withdrawalController) admitUserReservelessNFTBurn(sdk.Context, core.Message, *ethtypes.Receipt, abi.ABI, byte, []interface{}) (bool, error) {
	return false, nil
}
