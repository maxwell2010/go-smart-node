//go:build mintcandy_nft_burn_release && mintcandy_testnet

package keeper

import (
	"bytes"
	"encoding/hex"
	"testing"
	"time"

	"cosmossdk.io/log"
	sdkmath "cosmossdk.io/math"
	multistore "cosmossdk.io/store"
	"cosmossdk.io/store/metrics"
	storetypes "cosmossdk.io/store/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/gogoproto/proto"
	"github.com/ethereum/go-ethereum/common"
	"github.com/maxwell2010/go-smart-node/network/decimal/nft/types"
	"github.com/maxwell2010/go-smart-node/network/identity"
	"github.com/stretchr/testify/require"
)

// The keeper receives only the NFT store. A second, unrelated store is a
// sentinel for unintended cross-store writes, not an emulated bank keeper.
func releaseBurnFixture(t *testing.T, initialize bool) (sdk.Context, *StateKeeper, []string, storetypes.StoreKey) {
	t.Helper()
	database := dbm.NewMemDB()
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	cms := multistore.NewCommitMultiStore(database, log.NewNopLogger(), metrics.NewNoOpMetrics())
	nftKey := storetypes.NewKVStoreKey("nft-release")
	sentinelKey := storetypes.NewKVStoreKey("unrelated-money-sentinel")
	cms.MountStoreWithDB(nftKey, storetypes.StoreTypeIAVL, nil)
	cms.MountStoreWithDB(sentinelKey, storetypes.StoreTypeIAVL, nil)
	require.NoError(t, cms.LoadLatestVersion())
	ctx := sdk.NewContext(cms, cmtproto.Header{
		ChainID: identity.TestnetChainID, Height: identity.ReservelessNFTBurnTestnetHeight,
		Time: time.Unix(2000, 0).UTC(),
	}, false, log.NewNopLogger())
	k, err := NewStateKeeperWithDomain(runtime.NewKVStoreService(nftKey), identity.TestnetChainID, identity.TestnetEVMChainID)
	require.NoError(t, err)
	owners := make([]string, 3)
	for i := range owners {
		owners[i], err = address.NewBech32Codec(identity.Bech32PrefixAccAddr).BytesToString(bytes.Repeat([]byte{byte(i + 1)}, 20))
		require.NoError(t, err)
	}
	ctx.KVStore(sentinelKey).Set([]byte("unrelated-balance"), []byte("123456789"))
	ctx.KVStore(sentinelKey).Set([]byte("unrelated-reserve"), []byte("987654321"))
	if initialize {
		require.NoError(t, k.InitGenesis(ctx, types.NewGenesisState(types.DefaultParams(), nil)))
	}
	return ctx, k, owners, sentinelKey
}

func releaseBurnRawState(t *testing.T, ctx sdk.Context, k *StateKeeper) map[string]string {
	t.Helper()
	iterator, err := k.service.OpenKVStore(ctx).Iterator(nil, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, iterator.Close()) }()
	result := map[string]string{}
	for ; iterator.Valid(); iterator.Next() {
		result[hex.EncodeToString(iterator.Key())] = hex.EncodeToString(iterator.Value())
	}
	require.NoError(t, iterator.Error())
	return result
}

func releaseBurnExport(t *testing.T, ctx sdk.Context, k *StateKeeper) (*types.GenesisState, []byte) {
	t.Helper()
	genesis, err := k.ExportGenesis(ctx)
	require.NoError(t, err)
	wire, err := proto.Marshal(genesis)
	require.NoError(t, err)
	return genesis, wire
}

func releaseBurnSentinel(t *testing.T, ctx sdk.Context, key storetypes.StoreKey) {
	t.Helper()
	require.Equal(t, []byte("123456789"), ctx.KVStore(key).Get([]byte("unrelated-balance")))
	require.Equal(t, []byte("987654321"), ctx.KVStore(key).Get([]byte("unrelated-reserve")))
	iterator := ctx.KVStore(key).Iterator(nil, nil)
	defer func() { require.NoError(t, iterator.Close()) }()
	count := 0
	for ; iterator.Valid(); iterator.Next() {
		count++
	}
	require.NoError(t, iterator.Error())
	require.Equal(t, 2, count, "burn must not add a payout or other monetary row")
}

func releaseBurnMint(t *testing.T, ctx sdk.Context, k *StateKeeper, owner, denom string, kind types.NftType, contract common.Address, quantity uint32) (string, common.Hash) {
	t.Helper()
	require.NoError(t, k.AdmitUserCollection(ctx, types.Collection{
		Creator: owner, Denom: denom, TypeNft: kind, AddressDRC: contract.Hex(),
		ReserveLess: true, ExternalName: "Reserveless release NFT", ExternalSymbol: "BURN",
	}))
	tokenID := common.HexToHash("0x123")
	require.NoError(t, k.AdmitUserMint(ctx, contract, tokenID, "ipfs://"+denom, owner, quantity, sdk.NewCoin(identity.BaseDenom, sdkmath.ZeroInt())))
	nativeID, err := types.FreshExternalTokenID(identity.TestnetChainID, identity.TestnetEVMChainID, contract.Bytes(), tokenID.Bytes())
	require.NoError(t, err)
	return nativeID, tokenID
}

func releaseBurnAssertToken(t *testing.T, ctx sdk.Context, k *StateKeeper, id, uri string, minted, burnt uint32) {
	t.Helper()
	token, err := k.GetToken(ctx, id)
	require.NoError(t, err)
	require.Equal(t, minted, token.Minted)
	require.Equal(t, burnt, token.Burnt)
	require.Equal(t, uri, token.URI)
	require.True(t, token.ReserveLess)
	require.Equal(t, identity.BaseDenom, token.Reserve.Denom)
	require.True(t, token.Reserve.IsZero())
	binding, err := k.GetExternalNFTBinding(ctx, id)
	require.NoError(t, err)
	require.Equal(t, uint64(minted)+1, binding.NextSubTokenID, "burn must not rewind lifetime serials")
	ids, _, err := k.ListTokenIDsByURI(ctx, uri, "", 10)
	require.NoError(t, err)
	require.Contains(t, ids, id, "the URI and external binding remain as tombstones")
}

func TestNFTBurnReleaseBothFamiliesExportImport(t *testing.T) {
	ctx, k, owners, sentinel := releaseBurnFixture(t, true)
	contract721 := common.HexToAddress("0x1111111111111111111111111111111111111111")
	contract1155 := common.HexToAddress("0x2222222222222222222222222222222222222222")
	id721, token721 := releaseBurnMint(t, ctx, k, owners[0], "release_721", types.NftType_NFT721, contract721, 1)
	id1155, _ := releaseBurnMint(t, ctx, k, owners[0], "release_1155", types.NftType_NFT1155, contract1155, 3)
	require.NoError(t, k.AdmitUserMint(ctx, contract1155, common.HexToHash("0x123"), "ipfs://release_1155", owners[1], 2, sdk.NewCoin(identity.BaseDenom, sdkmath.ZeroInt())))
	owner0, err := account(owners[0])
	require.NoError(t, err)
	owner1, err := account(owners[1])
	require.NoError(t, err)

	require.NoError(t, k.TransferSubTokens(ctx, id721, []uint32{1}, owners[0], owners[1]))
	before := releaseBurnRawState(t, ctx, k)
	_, err = k.RetireReservelessUserNFTUnits(ctx, id721, owner0, 1)
	require.Error(t, err, "the former owner cannot burn a transferred NFT")
	require.Equal(t, before, releaseBurnRawState(t, ctx, k))
	ids, err := k.RetireReservelessUserNFTUnits(ctx, id721, owner1, 1)
	require.NoError(t, err)
	require.Equal(t, []uint32{1}, ids)
	ids, err = k.RetireReservelessUserNFTUnits(ctx, id1155, owner0, 2)
	require.NoError(t, err)
	require.Equal(t, []uint32{1, 2}, ids)
	releaseBurnAssertToken(t, ctx, k, id721, "ipfs://release_721", 1, 1)
	releaseBurnAssertToken(t, ctx, k, id1155, "ipfs://release_1155", 5, 2)
	requireOwnerCount(t, ctx, k, id721, owners[1], 0)
	requireOwnerCount(t, ctx, k, id1155, owners[0], 1)
	requireOwnerCount(t, ctx, k, id1155, owners[1], 2)

	genesis, wire := releaseBurnExport(t, ctx, k)
	rawBefore := releaseBurnRawState(t, ctx, k)
	restored, imported, importedOwners, importedSentinel := releaseBurnFixture(t, false)
	require.Equal(t, owners, importedOwners)
	require.NoError(t, imported.InitGenesis(restored, genesis))
	_, importedWire := releaseBurnExport(t, restored, imported)
	require.Equal(t, wire, importedWire)
	require.Equal(t, rawBefore, releaseBurnRawState(t, restored, imported), "every NFT row and reconstructed index survives module import")
	for _, id := range []string{id721, id1155} {
		bindingBefore, err := k.GetExternalNFTBinding(ctx, id)
		require.NoError(t, err)
		bindingAfter, err := imported.GetExternalNFTBinding(restored, id)
		require.NoError(t, err)
		require.Equal(t, bindingBefore, bindingAfter)
	}
	for _, unit := range []uint32{1, 2} {
		_, err = imported.GetSubToken(restored, id1155, unit)
		require.ErrorIs(t, err, ErrNotFound)
	}
	_, err = imported.GetSubToken(restored, id721, 1)
	require.ErrorIs(t, err, ErrNotFound)
	requireOwnerCount(t, restored, imported, id1155, owners[0], 1)
	requireOwnerCount(t, restored, imported, id1155, owners[1], 2)
	before = releaseBurnRawState(t, restored, imported)
	_, err = imported.RetireReservelessUserNFTUnits(restored, id1155, owner0, 2)
	require.Error(t, err, "a holder cannot consume another holder's units")
	require.Equal(t, before, releaseBurnRawState(t, restored, imported))
	_, err = imported.RetireReservelessUserNFTUnits(restored, id1155, owner0, 1)
	require.NoError(t, err)
	_, err = imported.RetireReservelessUserNFTUnits(restored, id1155, owner1, 2)
	require.NoError(t, err)
	for _, id := range []string{id721, id1155} {
		before = releaseBurnRawState(t, restored, imported)
		_, err = imported.RetireReservelessUserNFTUnits(restored, id, owner1, 1)
		require.Error(t, err, "retired units cannot be burned twice")
		require.Equal(t, before, releaseBurnRawState(t, restored, imported))
		for _, owner := range owners {
			requireOwnerCount(t, restored, imported, id, owner, 0)
		}
	}
	releaseBurnAssertToken(t, restored, imported, id721, "ipfs://release_721", 1, 1)
	releaseBurnAssertToken(t, restored, imported, id1155, "ipfs://release_1155", 5, 5)
	before = releaseBurnRawState(t, restored, imported)
	require.ErrorContains(t, imported.AdmitUserMint(restored, contract721, token721, "ipfs://release_721", owners[0], 1, sdk.NewCoin(identity.BaseDenom, sdkmath.ZeroInt())), "cannot remint")
	require.Equal(t, before, releaseBurnRawState(t, restored, imported))
	for _, denom := range []string{"release_721", "release_1155"} {
		collection, err := imported.GetCollection(restored, owners[0], denom)
		require.NoError(t, err)
		require.Equal(t, uint32(1), collection.Supply, "collection count is historical token IDs, not active units")
	}
	terminal, terminalWire := releaseBurnExport(t, restored, imported)
	terminalCtx, terminalKeeper, _, terminalSentinel := releaseBurnFixture(t, false)
	require.NoError(t, terminalKeeper.InitGenesis(terminalCtx, terminal))
	_, terminalImportedWire := releaseBurnExport(t, terminalCtx, terminalKeeper)
	require.Equal(t, terminalWire, terminalImportedWire, "fully retired tombstones also survive export/import")
	require.Equal(t, releaseBurnRawState(t, restored, imported), releaseBurnRawState(t, terminalCtx, terminalKeeper))
	releaseBurnSentinel(t, ctx, sentinel)
	releaseBurnSentinel(t, restored, importedSentinel)
	releaseBurnSentinel(t, terminalCtx, terminalSentinel)
}

func TestNFTBurnReleaseLateFailureRollsBackAllRows(t *testing.T) {
	ctx, k, owners, sentinel := releaseBurnFixture(t, true)
	id, _ := releaseBurnMint(t, ctx, k, owners[0], "release_atomic", types.NftType_NFT1155, common.HexToAddress("0x3333333333333333333333333333333333333333"), 3)
	owner, err := account(owners[0])
	require.NoError(t, err)
	broken, err := NewStateKeeperWithDomain(ownerCountTestService{KVStoreService: k.service, failWrites: true}, identity.TestnetChainID, identity.TestnetEVMChainID)
	require.NoError(t, err)
	before := releaseBurnRawState(t, ctx, k)
	_, beforeWire := releaseBurnExport(t, ctx, k)
	_, err = broken.RetireReservelessUserNFTUnits(ctx, id, owner, 1)
	require.ErrorContains(t, err, "NFT owner count write failed")
	require.Equal(t, before, releaseBurnRawState(t, ctx, k), "late index failure must undo unit deletion and token counter writes")
	_, afterWire := releaseBurnExport(t, ctx, k)
	require.Equal(t, beforeWire, afterWire)
	requireOwnerCount(t, ctx, k, id, owners[0], 3)
	releaseBurnSentinel(t, ctx, sentinel)
}

func TestNFTBurnReleaseHeightAndOuterTransactionCache(t *testing.T) {
	ctx, k, owners, sentinel := releaseBurnFixture(t, true)
	id, _ := releaseBurnMint(t, ctx, k, owners[0], "release_cache", types.NftType_NFT1155, common.HexToAddress("0x4444444444444444444444444444444444444444"), 3)
	owner, err := account(owners[0])
	require.NoError(t, err)
	before := releaseBurnRawState(t, ctx, k)
	for _, rejected := range []sdk.Context{ctx.WithBlockHeight(identity.ReservelessNFTBurnTestnetHeight - 1), ctx.WithChainID("unrelated_990098-1")} {
		require.False(t, k.ReservelessNFTBurnActive(rejected))
		_, err = k.RetireReservelessUserNFTUnits(rejected, id, owner, 1)
		require.ErrorContains(t, err, "not active")
		require.Equal(t, before, releaseBurnRawState(t, ctx, k))
	}
	for _, quantity := range []uint32{0, 4, 129} {
		_, err = k.RetireReservelessUserNFTUnits(ctx, id, owner, quantity)
		require.ErrorContains(t, err, "invalid reserveless NFT burn quantity")
		require.Equal(t, before, releaseBurnRawState(t, ctx, k))
	}
	require.True(t, k.ReservelessNFTBurnActive(ctx))
	child, _ := ctx.CacheContext()
	_, err = k.RetireReservelessUserNFTUnits(child, id, owner, 1)
	require.NoError(t, err)
	requireOwnerCount(t, child, k, id, owners[0], 2)
	require.Equal(t, before, releaseBurnRawState(t, ctx, k), "discarding the outer transaction must discard its successful inner burn")
	child, commit := ctx.CacheContext()
	_, err = k.RetireReservelessUserNFTUnits(child, id, owner, 1)
	require.NoError(t, err)
	commit()
	requireOwnerCount(t, ctx, k, id, owners[0], 2)
	releaseBurnAssertToken(t, ctx, k, id, "ipfs://release_cache", 3, 1)
	releaseBurnSentinel(t, ctx, sentinel)
}
