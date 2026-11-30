//go:build mintcandy_bridge_lab && mintcandy_testnet && !mintcandy_pending_lab

package app

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
)

func nativePendingControllerName(name string) string   { return name }
func nativePendingArtifact(name string) ([]byte, bool) { return nil, false }
func (c *withdrawalController) admitNativePendingCancel(ctx sdk.Context, sender common.Address, p bridgeLabConfig, method abi.Method, args []interface{}, receipt *ethtypes.Receipt) (bool, error) {
	return false, nil
}
func (c *withdrawalController) authenticateNativePendingTerminal(ctx sdk.Context, p bridgeLabConfig, out BSCProofLabAcceptance) error {
	return nil
}
