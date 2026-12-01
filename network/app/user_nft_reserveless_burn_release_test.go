//go:build mintcandy_nft_burn_release && (mintcandy_testnet || mintcandy_mainnet)

package app

import (
	"testing"

	storetypes "cosmossdk.io/store/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/core"
	nftkeeper "github.com/maxwell2010/go-smart-node/network/decimal/nft/keeper"
	"github.com/maxwell2010/go-smart-node/network/identity"
	"github.com/stretchr/testify/require"
)

func releaseBurnAdmissionFixture(t *testing.T) (sdk.Context, *withdrawalController, int64) {
	t.Helper()
	key := storetypes.NewKVStoreKey("nft-release-admission")
	ctx := testutil.DefaultContext(key, storetypes.NewTransientStoreKey("transient"))
	evm := uint64(identity.TestnetEVMChainID)
	activation := identity.ReservelessNFTBurnTestnetHeight
	if identity.ProfileChainID == identity.MainnetChainID {
		evm = identity.MainnetEVMChainID
		activation = identity.ReservelessNFTBurnMainnetHeight
	}
	k, err := nftkeeper.NewStateKeeperWithDomain(runtime.NewKVStoreService(key), identity.ProfileChainID, evm)
	require.NoError(t, err)
	return ctx, &withdrawalController{nft: k}, activation
}

func TestNFTBurnReleaseAdmissionBeforeActivationPreservesFallback(t *testing.T) {
	ctx, c, activation := releaseBurnAdmissionFixture(t)
	for _, height := range []int64{-1, 0, 1, activation - 1} {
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

func TestNFTBurnReleaseAdmissionAtActivationDispatches(t *testing.T) {
	ctx, c, activation := releaseBurnAdmissionFixture(t)
	require.Positive(t, activation)
	for _, height := range []int64{activation, activation + 1} {
		for _, family := range []byte{2, 3, 4, 5} {
			read := ctx.WithChainID(identity.ProfileChainID).WithBlockHeight(height).WithGasMeter(storetypes.NewGasMeter(10000))
			handled, err := c.admitUserReservelessNFTBurn(read, core.Message{}, nil, abi.ABI{}, family, nil)
			if family == 4 || family == 5 {
				require.True(t, handled, "active reserveless family must leave historical fallback")
				require.EqualError(t, err, "reserveless NFT burn requires active authenticated zero-value call")
			} else {
				require.False(t, handled)
				require.NoError(t, err)
			}
			require.Zero(t, read.GasMeter().GasConsumed())
			require.Empty(t, read.EventManager().Events())
		}
	}
}
