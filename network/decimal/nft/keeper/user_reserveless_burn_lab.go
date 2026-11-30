//go:build mintcandy_nft_burn_lab && mintcandy_testnet

package keeper

import (
	"errors"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/maxwell2010/go-smart-node/network/decimal/nft/types"
	"github.com/maxwell2010/go-smart-node/network/identity"
)

// RetireReservelessUserNFTUnits has no bank/reserve payout. Lifetime serials,
// metadata and the external binding stay as tombstones, preventing ID reuse.
func (k *StateKeeper) RetireReservelessUserNFTUnits(ctx sdk.Context, nativeID string, owner sdk.AccAddress, quantity uint32) ([]uint32, error) {
	if k.chainID != "mintcandy_990098-1" || ctx.ChainID() != k.chainID || k.evmChainID != 990098 {
		return nil, errors.New("reserveless NFT burn requires isolated lab")
	}
	token, err := k.GetToken(ctx, nativeID)
	if err != nil {
		return nil, err
	}
	if token.Burnt > token.Minted || !token.ReserveLess || token.IsolatedReceipt || token.Reserve.Denom != identity.BaseDenom || token.Reserve.Amount.IsNil() || !token.Reserve.Amount.IsZero() {
		return nil, errors.New("burn requires zero-reserve native NFT")
	}
	before := token.Minted - token.Burnt
	if quantity == 0 || quantity > 128 || quantity > before {
		return nil, errors.New("invalid reserveless NFT burn quantity")
	}
	child, commit := ctx.CacheContext()
	indexed, err := k.hasActiveSubTokenCounts(child)
	if err != nil {
		return nil, err
	}
	if !indexed {
		return nil, ErrActiveSubTokenCountUnavailable
	}
	ids, err := k.selectUniformOriginUnits(child, token, owner, quantity)
	if err != nil {
		return nil, err
	}
	state := k.service.OpenKVStore(child)
	for _, id := range ids {
		if err := state.Delete(types.GetSubTokenKey(nativeID, id)); err != nil {
			return nil, err
		}
		if err := state.Delete(types.GetSubTokenByOwnerKey(owner, nativeID, id)); err != nil {
			return nil, err
		}
	}
	token.Burnt += quantity
	if err := k.put(child, types.GetTokenKey(nativeID), &token); err != nil {
		return nil, err
	}
	if err := k.adjustActiveSubTokenCount(child, nativeID, owner, -int64(quantity), before, before-quantity); err != nil {
		return nil, err
	}
	commit()
	return ids, nil
}
