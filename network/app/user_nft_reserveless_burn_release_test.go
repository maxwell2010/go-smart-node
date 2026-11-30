//go:build mintcandy_nft_burn_release && (mintcandy_testnet || mintcandy_mainnet)

package app

import (
	"testing"

	storetypes "cosmossdk.io/store/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/testutil"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/core"
	nftkeeper "github.com/maxwell2010/go-smart-node/network/decimal/nft/keeper"
	"github.com/maxwell2010/go-smart-node/network/identity"
	"github.com/stretchr/testify/require"
)

func TestNFTBurnReleaseAdmissionBeforeActivationPreservesFallback(t *testing.T) {
	key := storetypes.NewKVStoreKey("nft-release-admission")
	ctx := testutil.DefaultContext(key, storetypes.NewTransientStoreKey("transient"))
	evm := uint64(identity.TestnetEVMChainID)
	heights := []int64{-1, 0, 1, 9}
	if identity.ProfileChainID == identity.MainnetChainID {
		evm = identity.MainnetEVMChainID
		heights = append(heights, 10, 104476, 9223372036854775807)
	}
	k, err := nftkeeper.NewStateKeeperWithDomain(runtime.NewKVStoreService(key), identity.ProfileChainID, evm)
	require.NoError(t, err)
	c := &withdrawalController{nft: k}
	for _, height := range heights {
		read := ctx.WithChainID(identity.ProfileChainID).WithBlockHeight(height).WithGasMeter(storetypes.NewGasMeter(10000))
		for _, family := range []byte{2, 3, 4, 5} {
			handled, err := c.admitUserReservelessNFTBurn(read, core.Message{}, nil, abi.ABI{}, family, nil)
			require.False(t, handled, "historical fallback must remain the caller's responsibility")
			require.NoError(t, err)
			require.Zero(t, read.GasMeter().GasConsumed(), "gate must not change historical gas")
			require.Empty(t, read.EventManager().Events())
		}
	}
}
