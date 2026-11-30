//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"errors"
	"math/big"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// Test-only, append-only commitment to an authenticated escrow request. This
// record does not verify BSC finality or authorize cancellation by itself.
const nativeBridgeEscrowPrefix byte = 0xf4

type nativeBridgeCommitmentStore interface {
	Get([]byte) []byte
	Set([]byte, []byte)
}

func nativeBridgeEscrowKey(p bridgeLabConfig, id common.Hash) []byte {
	key := make([]byte, 0, 86)
	key = append(key, nativeBridgeEscrowPrefix)
	key = append(key, p.Domain.Bytes()...)
	key = append(key, p.Controller.Bytes()...)
	key = append(key, 1) // v1 ESCROWED purpose, not a mutable status byte.
	return append(key, id.Bytes()...)
}

func nativeBridgeEscrowDigest(p bridgeLabConfig, id common.Hash, recipient common.Address, amount *big.Int) (common.Hash, error) {
	if p.Domain == (common.Hash{}) || p.Controller == (common.Address{}) || p.Vault == (common.Address{}) ||
		p.ExternalToken == (common.Address{}) || id == (common.Hash{}) || recipient == (common.Address{}) ||
		amount == nil || amount.Sign() <= 0 || amount.BitLen() > 256 {
		return common.Hash{}, errors.New("invalid bridge escrow commitment terms")
	}
	// Identical to BridgeVault.redeemClaim: abi.encode, not packed encoding.
	names := []string{"string", "bytes32", "address", "address", "bytes32", "address", "uint256"}
	args := make(abi.Arguments, len(names))
	for i, name := range names {
		t, err := abi.NewType(name, "", nil)
		if err != nil {
			return common.Hash{}, err
		}
		args[i] = abi.Argument{Type: t}
	}
	raw, err := args.Pack("REDEEM_V1", p.Domain, p.Vault, p.ExternalToken, id, recipient, amount)
	if err != nil {
		return common.Hash{}, err
	}
	return crypto.Keccak256Hash(raw), nil
}

func writeNativeBridgeEscrow(store nativeBridgeCommitmentStore, p bridgeLabConfig, id common.Hash, recipient common.Address, amount *big.Int) error {
	digest, err := nativeBridgeEscrowDigest(p, id, recipient, amount)
	if err != nil {
		return err
	}
	key := nativeBridgeEscrowKey(p, id)
	if store.Get(key) != nil {
		return errors.New("bridge escrow commitment ID already exists")
	}
	store.Set(key, digest.Bytes())
	return nil
}

func (c *withdrawalController) commitNativeBridgeEscrow(ctx sdk.Context, p bridgeLabConfig, id common.Hash, recipient common.Address, amount *big.Int) error {
	if ctx.ChainID() != bridgeLabChain || c.customCollateral == nil {
		return errors.New("bridge escrow commitment requires isolated native profile")
	}
	// Called only after exact controller runtime, token, calldata, and receipt
	// admission. The outer EVM hook cache rolls this back with the request on error.
	return writeNativeBridgeEscrow(ctx.KVStore(c.customCollateral.store), p, id, recipient, amount)
}
