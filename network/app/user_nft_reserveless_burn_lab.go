//go:build (mintcandy_nft_burn_lab && mintcandy_testnet) || mintcandy_nft_burn_release

package app

import (
	"errors"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	nfttypes "github.com/maxwell2010/go-smart-node/network/decimal/nft/types"
	"github.com/maxwell2010/go-smart-node/network/identity"
	"math/big"
)

func (c *withdrawalController) admitUserReservelessNFTBurn(ctx sdk.Context, msg core.Message, receipt *ethtypes.Receipt, asset abi.ABI, family byte, args []interface{}) (bool, error) {
	if family != 4 && family != 5 {
		return false, nil
	}
	// Preserve the historical fallback, including its error and gas behavior,
	// before activation. Merely returning a new refusal here changes tx results.
	if c.nft == nil || !c.nft.ReservelessNFTBurnActive(ctx) {
		return false, nil
	}
	return true, c.projectReservelessNFTBurn(ctx, msg, receipt, asset, family, args)
}

// The exact authenticated original runtime permits only the NFT owner (721) or
// the caller's own units (1155). Approved operators never gain burn authority.
func (c *withdrawalController) projectReservelessNFTBurn(ctx sdk.Context, msg core.Message, receipt *ethtypes.Receipt, asset abi.ABI, family byte, args []interface{}) error {
	if (family != 4 && family != 5) || c.customCollateral == nil || c.nft == nil || !c.nft.ReservelessNFTBurnActive(ctx) || msg.From == (common.Address{}) || msg.To == nil || msg.Value == nil || msg.Value.Sign() != 0 || receipt == nil || receipt.Status != 1 {
		return errors.New("reserveless NFT burn requires active authenticated zero-value call")
	}
	owner := sdk.AccAddress(msg.From[:])
	target := *msg.To
	if c.delRecipientAllowed == nil || !c.delRecipientAllowed(owner) || len(c.customCollateral.evm.GetCode(ctx, c.customCollateral.evm.GetCodeHash(ctx, msg.From))) != 0 {
		return errors.New("reserveless NFT burn requires ordinary owner")
	}
	multi := family == 5
	wantArgs := 1
	if multi {
		wantArgs = 2
	}
	if len(args) != wantArgs {
		return errors.New("invalid reserveless burn arguments")
	}
	idValue, ok := args[0].(*big.Int)
	if !ok || idValue.Sign() < 0 || idValue.BitLen() > 256 {
		return errors.New("invalid NFT token ID")
	}
	id := common.BigToHash(idValue)
	quantity := uint32(1)
	if multi {
		q, ok := args[1].(*big.Int)
		if !ok || !q.IsUint64() || q.Uint64() == 0 || q.Uint64() > 128 {
			return errors.New("NFT burn quantity exceeds bound")
		}
		quantity = uint32(q.Uint64())
	}
	values, err := c.userNFTRead(ctx, target, asset, "getBurnable")
	if err != nil {
		return err
	}
	if len(values) != 1 || values[0] != true {
		return errors.New("collection does not allow burn")
	}
	values, err = c.userNFTRead(ctx, target, asset, "withReserve")
	if err != nil {
		return err
	}
	if len(values) != 1 || values[0] != false {
		return errors.New("reserveless burn cannot retire reserved asset")
	}
	binding, err := c.nft.ResolveExternalNFT(ctx, target[:], id[:])
	if err != nil {
		return err
	}
	token, err := c.nft.GetToken(ctx, binding.NativeTokenID)
	if err != nil {
		return err
	}
	typ := nfttypes.NftType_NFT721
	if multi {
		typ = nfttypes.NftType_NFT1155
	}
	if binding.NFTType != typ || token.Burnt > token.Minted || token.IsolatedReceipt || !token.ReserveLess || token.Reserve.Denom != identity.BaseDenom || token.Reserve.Amount.IsNil() || !token.Reserve.Amount.IsZero() {
		return errors.New("burn differs from zero-reserve native origin")
	}
	supply := token.Minted - token.Burnt
	if quantity > supply || (!multi && supply != 1) {
		return errors.New("burn exceeds active supply")
	}
	count, err := c.nft.GetActiveSubTokenCount(ctx, binding.NativeTokenID, owner.String())
	if err != nil {
		return err
	}
	if count < quantity {
		return errors.New("signer does not own burn units")
	}
	var expected *ethtypes.Log
	if multi {
		expected, err = userNFTEvent(asset, target, "TransferSingle", []common.Hash{customAddressWord(msg.From), customAddressWord(msg.From), {}}, idValue, new(big.Int).SetUint64(uint64(quantity)))
	} else {
		expected, err = userNFTEvent(asset, target, "Transfer", []common.Hash{customAddressWord(msg.From), {}, id})
	}
	if err != nil {
		return err
	}
	if err = requireUserNFTLogs(receipt.Logs, []*ethtypes.Log{expected}); err != nil {
		return err
	}
	if multi {
		method := userNFTSupplyMethod(asset)
		if method == "" {
			return errors.New("missing pinned ERC1155 supply getter")
		}
		values, err = c.userNFTRead(ctx, target, asset, method, idValue)
		if err != nil {
			return err
		}
		if values[0].(*big.Int).Cmp(new(big.Int).SetUint64(uint64(supply-quantity))) != 0 {
			return errors.New("ERC1155 burn supply differs")
		}
		values, err = c.userNFTRead(ctx, target, asset, "balanceOf", msg.From, idValue)
		if err != nil {
			return err
		}
		if values[0].(*big.Int).Cmp(new(big.Int).SetUint64(uint64(count-quantity))) != 0 {
			return errors.New("ERC1155 burn owner balance differs")
		}
	} else {
		// OZ ERC721 namespace in the exact pinned original artifact. _owners and
		// _tokenApprovals must both be cleared, including a prior token approval.
		base := common.HexToHash("0x80bb2b638cc20bc4d0a60d66940f3ab4a00c1d7b313497ca82fb0b4ab0079300")
		for _, offset := range []int64{2, 4} {
			slot := crypto.Keccak256Hash(id.Bytes(), customSlotOffset(base, offset).Bytes())
			if c.customCollateral.evm.GetState(ctx, target, slot) != (common.Hash{}) {
				return errors.New("ERC721 burn leaves owner or approval")
			}
		}
	}
	units, err := c.nft.RetireReservelessUserNFTUnits(ctx, binding.NativeTokenID, owner, quantity)
	if err != nil {
		return err
	}
	// Empty Return is deliberate: there is no collateral and no payout path.
	return ctx.EventManager().EmitTypedEvent(&nfttypes.EventBurnToken{Sender: owner.String(), ID: binding.NativeTokenID, Return: "", SubTokenIDs: units})
}
