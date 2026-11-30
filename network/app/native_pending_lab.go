//go:build mintcandy_pending_lab && mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"bytes"
	_ "embed"
	"errors"
	"math/big"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

// This artifact is separate from the frozen bridge runtime. No public beacon,
// token runtime, or legacy controller is changed by enabling this LAB tag.
//
//go:embed native_pending_lab_runtime.json
var nativePendingArtifacts []byte

func nativePendingControllerName(name string) string {
	if name == "ZeroSupplyController" {
		return "PendingCUSDTController"
	}
	return name
}
func nativePendingArtifact(name string) ([]byte, bool) {
	if name == "PendingCUSDTController" {
		return nativePendingArtifacts, true
	}
	return nil, false
}

func nativePendingCancelKey(p bridgeLabConfig, id common.Hash) []byte {
	key := nativeBridgeEscrowKey(p, id)
	key[53] = 2 // CANCEL_V1 purpose, never overwrites the REDEEM_V1 purpose 1.
	return key
}

func nativePendingCancelDigest(p bridgeLabConfig, id common.Hash, recipient common.Address, amount *big.Int) (common.Hash, error) {
	// Retain all validation of the original terms. Only the exact fixed claim
	// type changes; callers cannot supply an arbitrary commitment prefix/tag.
	if _, err := nativeBridgeEscrowDigest(p, id, recipient, amount); err != nil {
		return common.Hash{}, err
	}
	names := []string{"string", "bytes32", "address", "address", "bytes32", "address", "uint256"}
	args := make(abi.Arguments, len(names))
	for i, name := range names {
		t, err := abi.NewType(name, "", nil)
		if err != nil {
			return common.Hash{}, err
		}
		args[i] = abi.Argument{Type: t}
	}
	raw, err := args.Pack("CANCEL_V1", p.Domain, p.Vault, p.ExternalToken, id, recipient, amount)
	if err != nil {
		return common.Hash{}, err
	}
	return crypto.Keccak256Hash(raw), nil
}

func writeNativePendingCancel(store nativeBridgeCommitmentStore, p bridgeLabConfig, id common.Hash, recipient common.Address, amount *big.Int) error {
	redeem, err := nativeBridgeEscrowDigest(p, id, recipient, amount)
	if err != nil {
		return err
	}
	cancel, err := nativePendingCancelDigest(p, id, recipient, amount)
	if err != nil {
		return err
	}
	if !bytes.Equal(store.Get(nativeBridgeEscrowKey(p, id)), redeem.Bytes()) {
		return errors.New("cancel requires matching native escrow commitment")
	}
	key := nativePendingCancelKey(p, id)
	if store.Get(key) != nil {
		return errors.New("cancel intent already committed")
	}
	store.Set(key, cancel.Bytes())
	return nil
}

type nativePendingClaim struct {
	owner, recipient common.Address
	amount           *big.Int
	status, cancel   common.Hash
}

func (c *withdrawalController) nativePendingClaimAt(ctx sdk.Context, p bridgeLabConfig, id common.Hash) nativePendingClaim {
	r := c.customCollateral
	base := crypto.Keccak256Hash(id.Bytes(), common.BigToHash(big.NewInt(8)).Bytes())
	intent := crypto.Keccak256Hash(id.Bytes(), common.BigToHash(big.NewInt(10)).Bytes())
	return nativePendingClaim{
		owner:     common.BytesToAddress(r.evm.GetState(ctx, p.Controller, base).Bytes()),
		recipient: common.BytesToAddress(r.evm.GetState(ctx, p.Controller, customSlotOffset(base, 1)).Bytes()),
		amount:    r.evm.GetState(ctx, p.Controller, customSlotOffset(base, 2)).Big(),
		status:    r.evm.GetState(ctx, p.Controller, customSlotOffset(base, 3)),
		cancel:    r.evm.GetState(ctx, p.Controller, intent),
	}
}
func validateNativePendingClaim(claim nativePendingClaim, id common.Hash, sender common.Address, requireIntent bool) error {
	if id == (common.Hash{}) || claim.owner == (common.Address{}) || claim.recipient == (common.Address{}) || claim.amount == nil || claim.amount.Sign() <= 0 || claim.status != common.BigToHash(big.NewInt(1)) {
		return errors.New("native pending claim terms/status mismatch")
	}
	if sender != (common.Address{}) && sender != claim.owner {
		return errors.New("native cancel intent requires original claim owner")
	}
	if requireIntent && claim.cancel != common.BigToHash(big.NewInt(1)) {
		return errors.New("native cancelled proof requires owner cancel intent")
	}
	return nil
}

func (c *withdrawalController) admitNativePendingCancel(ctx sdk.Context, sender common.Address, p bridgeLabConfig, method abi.Method, args []interface{}, receipt *ethtypes.Receipt) (bool, error) {
	if method.Sig != "requestCancel(bytes32)" {
		return false, nil
	}
	if ctx.ChainID() != bridgeLabChain || c.customCollateral == nil || len(args) != 1 {
		return true, errors.New("isolated owner cancel route unavailable")
	}
	id, ok := args[0].([32]byte)
	if !ok {
		return true, errors.New("invalid cancel identifier")
	}
	claim := c.nativePendingClaimAt(ctx, p, common.Hash(id))
	if err := validateNativePendingClaim(claim, common.Hash(id), sender, true); err != nil {
		return true, err
	}
	expected := []*ethtypes.Log{bridgeLabEvent(p.Controller, "CancellationRequested(bytes32,address,address,uint256)", []common.Hash{common.Hash(id), customAddressWord(claim.owner), customAddressWord(claim.recipient)}, claim.amount)}
	if receipt == nil || !equalReservelessLogs(receipt.Logs, expected) {
		return true, errors.New("cancel receipt differs from exact original claim intent")
	}
	// All writes remain in the mandatory outer post-EVM cache: this append-only
	// native commitment and the EVM intent mapping both revert if admission fails.
	return true, writeNativePendingCancel(ctx.KVStore(c.customCollateral.store), p, common.Hash(id), claim.recipient, claim.amount)
}

func (c *withdrawalController) authenticateNativePendingTerminal(ctx sdk.Context, p bridgeLabConfig, out BSCProofLabAcceptance) error {
	if out.Kind != "paid" && out.Kind != "cancelled" {
		return nil
	}
	if ctx.ChainID() != bridgeLabChain || c.customCollateral == nil {
		return errors.New("isolated terminal claim unavailable")
	}
	claim := c.nativePendingClaimAt(ctx, p, out.ClaimID)
	return validateNativePendingTerminalCommitments(ctx.KVStore(c.customCollateral.store), p, out, claim)
}

func validateNativePendingTerminalCommitments(store nativeBridgeCommitmentStore, p bridgeLabConfig, out BSCProofLabAcceptance, claim nativePendingClaim) error {
	if err := validateNativePendingClaim(claim, out.ClaimID, common.Address{}, out.Kind == "cancelled"); err != nil {
		return err
	}
	if claim.recipient != out.Recipient || out.Amount == nil || claim.amount.Cmp(out.Amount) != 0 {
		return errors.New("external terminal differs from native escrow terms")
	}
	redeem, err := nativeBridgeEscrowDigest(p, out.ClaimID, claim.recipient, claim.amount)
	if err != nil {
		return err
	}
	if !bytes.Equal(store.Get(nativeBridgeEscrowKey(p, out.ClaimID)), redeem.Bytes()) {
		return errors.New("terminal proof missing native escrow commitment")
	}
	if out.Kind == "cancelled" {
		cancel, err := nativePendingCancelDigest(p, out.ClaimID, claim.recipient, claim.amount)
		if err != nil {
			return err
		}
		if !bytes.Equal(store.Get(nativePendingCancelKey(p, out.ClaimID)), cancel.Bytes()) {
			return errors.New("terminal cancel missing native owner intent commitment")
		}
	}
	// PAID after an intent is deliberately allowed. The external vault's one
	// terminal slot and the existing shared native replay namespace arbitrate it.
	return nil
}
