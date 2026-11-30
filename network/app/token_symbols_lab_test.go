//go:build mintcandy_symbol_lab && mintcandy_testnet && !mintcandy_mainnet

package app

import (
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	validatortypes "github.com/maxwell2010/go-smart-node/network/decimal/validator/types"
	"github.com/maxwell2010/go-smart-node/network/identity"
	contracts "github.com/maxwell2010/go-smart-node/network/systemcontracts"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestSymbolLabCommittedNetworkGate(t *testing.T) {
	app := testApp(t, identity.TestnetChainID, identity.TestnetEVMChainID)
	ctx, _ := app.NewUncachedContext(false, cmtproto.Header{ChainID: identity.TestnetChainID, Height: symbolLabHeight - 1}).CacheContext()
	r := &customCollateralRegistry{store: app.keys[validatortypes.StoreKey], evm: app.EVMKeeper}
	ctx.KVStore(r.store).Set([]byte{symbolLabMarker}, []byte{1})
	require.Equal(t, "DRC20", r.symbolArtifact(ctx, "DRC20"))
	active := ctx.WithBlockHeight(symbolLabHeight)
	require.Equal(t, "SymbolLabDRC20", r.symbolArtifact(active, "DRC20"))
	require.Equal(t, "DRC20", r.symbolArtifact(active.WithChainID(identity.MainnetChainID), "DRC20"))
	ctx.KVStore(r.store).Delete([]byte{symbolLabMarker})
	require.Equal(t, "DRC20", r.symbolArtifact(active, "DRC20"))
	// The display upgrade must never rewrite the canonical ERC20 symbol slot or native denom key.
	token := common.HexToAddress("0x4242")
	var word common.Hash
	copy(word[:], "bonus")
	word[31] = 10
	app.EVMKeeper.SetState(active, token, customSlotOffset(customERC20Slot, 4), word[:])
	ctx.KVStore(r.store).Set(symbolKey("bonus"), token.Bytes())
	ctx.KVStore(r.store).Set([]byte{symbolLabMarker}, []byte{1})
	require.Equal(t, word, app.EVMKeeper.GetState(active, token, customSlotOffset(customERC20Slot, 4)))
	require.Equal(t, token.Bytes(), ctx.KVStore(r.store).Get(symbolKey("bonus")))
	require.Nil(t, ctx.KVStore(r.store).Get(symbolKey("BONUS")))
	require.Error(t, app.applyTokenSymbols(active.WithExecMode(sdk.ExecModeCheck)))
	ctx.KVStore(r.store).Delete([]byte{symbolLabMarker})
	require.Error(t, app.applyTokenSymbols(active.WithBlockHeight(symbolLabHeight+1).WithExecMode(sdk.ExecModeFinalize)))
}
func TestSymbolLabBaselineArtifactsUntouchedABI(t *testing.T) {
	for _, name := range []string{"DRC20", "DRC20Reserveless", "NewNetworkTokenCenter", "NewNetworkTokenReadableProxy"} {
		old, err := contracts.Load(name)
		require.NoError(t, err)
		next, err := contracts.Load("SymbolLab" + name)
		require.NoError(t, err)
		require.NotEqual(t, old.Runtime, next.Runtime)
		require.Equal(t, old.ABI.Methods, next.ABI.Methods)
		require.Equal(t, old.ABI.Events, next.ABI.Events)
	}
}

func TestSymbolLabExactDisposablePoolPin(t *testing.T) {
	app := testApp(t, identity.TestnetChainID, identity.TestnetEVMChainID)
	ctx, _ := app.NewUncachedContext(false, cmtproto.Header{ChainID: identity.TestnetChainID, Height: 79}).CacheContext()
	r := &customCollateralRegistry{store: app.keys[validatortypes.StoreKey], evm: app.EVMKeeper}
	cusdt := common.HexToAddress("0x453b547465d3Dde207C30994FeF8F7A92e218773")
	ctx.KVStore(r.store).Set(symbolKey("cusdt"), cusdt.Bytes())
	pin := coordinatedPoolPin(ctx, r)
	require.Equal(t, cusdt, pin.CUSDT)
	require.Equal(t, common.HexToAddress("0x68626B0654c9c937e7Dd299B4ADa84550CB22B66"), pin.CUSDTOwner)
	require.Equal(t, pin.CUSDTOwner, pin.Initializer)
	require.Equal(t, "SYMBOL CUSDT", nativePoolCUSDTName())
}
