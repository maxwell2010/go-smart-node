//go:build mintcandy_symbol_lab && mintcandy_testnet && !mintcandy_mainnet

package app

import (
	"bytes"
	"errors"
	"fmt"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	validatortypes "github.com/maxwell2010/go-smart-node/network/decimal/validator/types"
	"github.com/maxwell2010/go-smart-node/network/identity"
	contracts "github.com/maxwell2010/go-smart-node/network/systemcontracts"
)

const symbolLabHeight int64 = 256
const symbolLabMarker byte = 0x89

// The symbol experiment has an independently generated, disposable sponsor and
// an explicitly named pre-upgrade CUSDT. This is not a production pool profile.
func nativePoolCUSDTName() string { return "SYMBOL CUSDT" }

func (r *customCollateralRegistry) symbolActive(ctx sdk.Context) bool {
	return identity.ProfileChainID == identity.TestnetChainID && identity.BaseDenom == "tmsp" && ctx.ChainID() == identity.TestnetChainID && ctx.BlockHeight() >= symbolLabHeight && bytes.Equal(ctx.KVStore(r.store).Get([]byte{symbolLabMarker}), []byte{1})
}
func (r *customCollateralRegistry) symbolArtifact(ctx sdk.Context, name string) string {
	if r.symbolActive(ctx) {
		return "SymbolLab" + name
	}
	return name
}
func (r *customCollateralRegistry) symbolRuntime(ctx sdk.Context, name string, old []byte) []byte {
	if !r.symbolActive(ctx) {
		return old
	}
	code, err := contracts.ExpectedRuntime("SymbolLab"+name, nil, nil)
	if err != nil {
		panic(err)
	}
	return code
}
func (r *customCollateralRegistry) symbolProxyMatches(ctx sdk.Context, token, beacon common.Address, family uint8, old []byte) bool {
	if r.exactCode(ctx, token, old) {
		return true
	}
	if !r.symbolActive(ctx) {
		return false
	}
	prefix := "NewNetworkReadableProxies.sol:NewNetworkTokenReadableProxy."
	code, err := contracts.ExpectedRuntime("SymbolLabNewNetworkTokenReadableProxy", nil, map[string]common.Hash{"owned/DecimalTokenCenter.sol:BeaconProxy._beacon": customAddressWord(beacon), prefix + "FACTORY": customAddressWord(r.profile.TokenCenter), prefix + "FAMILY": common.BytesToHash([]byte{family})})
	return err == nil && r.exactCode(ctx, token, code)
}
func (app *App) applyTokenSymbols(ctx sdk.Context) error {
	if ctx.BlockHeight() < symbolLabHeight {
		return nil
	}
	if identity.ProfileChainID != identity.TestnetChainID || identity.BaseDenom != "tmsp" || ctx.ChainID() != identity.TestnetChainID || app.chainID != ctx.ChainID() || ctx.ExecMode() != sdk.ExecModeFinalize {
		return errors.New("symbol lab is testnet-only FinalizeBlock")
	}
	store := ctx.KVStore(app.keys[validatortypes.StoreKey])
	mark := store.Get([]byte{symbolLabMarker})
	if ctx.BlockHeight() > symbolLabHeight {
		if !bytes.Equal(mark, []byte{1}) {
			return errors.New("symbol activation missing")
		}
		return nil
	}
	if mark != nil || app.withdrawals == nil || app.withdrawals.customCollateral == nil {
		return errors.New("invalid symbol activation state")
	}
	child, write := ctx.CacheContext()
	r := app.withdrawals.customCollateral
	if err := r.authenticateRoles(child); err != nil {
		return err
	}
	if _, err := r.authenticateReservelessFamily(child); err != nil {
		return err
	}
	rows := []struct {
		name string
		slot common.Hash
	}{{"NewNetworkTokenCenter", customImplementationSlot}, {"DRC20", customTokenCenterSlot}, {"DRC20Reserveless", customSlotOffset(customTokenCenterSlot, 1)}}
	for _, row := range rows {
		word := r.evm.GetState(child, r.profile.TokenCenter, row.slot)
		target := common.BytesToAddress(word[12:])
		if target == (common.Address{}) || word != customAddressWord(target) {
			return errors.New("invalid implementation pointer")
		}
		code, err := contracts.ExpectedRuntime("SymbolLab"+row.name, nil, nil)
		if err != nil {
			return fmt.Errorf("symbol artifact: %w", err)
		}
		hash := crypto.Keccak256Hash(code)
		app.EVMKeeper.SetCode(child, hash.Bytes(), code)
		app.EVMKeeper.SetCodeHash(child, target.Bytes(), hash.Bytes())
	}
	child.KVStore(r.store).Set([]byte{symbolLabMarker}, []byte{1})
	if err := r.authenticateRoles(child); err != nil {
		return err
	}
	if _, err := r.authenticateReservelessFamily(child); err != nil {
		return err
	}
	child.EventManager().EmitEvent(sdk.NewEvent("mintcandy_testnet_token_symbols_activated", sdk.NewAttribute("height", "256")))
	write()
	return nil
}
