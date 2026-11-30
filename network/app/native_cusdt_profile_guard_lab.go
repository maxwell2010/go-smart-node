//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"bytes"
	storetypes "cosmossdk.io/store/types"
	"errors"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"math/big"
)

// This is an explicitly read-only diagnostic, not a signer or admission bypass.
// Every successful or rejected simulated execution is discarded without write().
func (app *App) CheckCUSDTProfilePendingGuards() (any, error) {
	if app.withdrawals == nil || app.chainID != bridgeLabChain || app.LastBlockHeight() <= 0 {
		return nil, errors.New("pending diagnostic requires isolated committed financial app")
	}
	c := app.withdrawals
	r := c.customCollateral
	if r == nil {
		return nil, errors.New("registry missing")
	}
	ctx := app.NewUncachedContext(false, cmtproto.Header{ChainID: app.chainID, Height: app.LastBlockHeight()}).WithGasMeter(storetypes.NewGasMeter(20000000))
	m, on, err := c.cusdtMigrationAt(ctx)
	if err != nil {
		return nil, err
	}
	if !on || m.Mode != zeroProfileMode || c.migrationApplied(ctx, m) {
		return nil, errors.New("pending diagnostic requires unapplied V2 cutover")
	}
	p, err := bridgeLabParse(ctx.KVStore(r.store).Get([]byte{bridgeLabKey}))
	if err != nil {
		return nil, err
	}
	data := append(append(append([]byte{}, crypto.Keccak256([]byte("activateZeroSupply(bytes32,bytes32)"))[:4]...), m.Manifest.Bytes()...), m.Epoch.Bytes()...)
	msg := core.Message{From: m.OldOwner, To: &p.Controller, Value: new(big.Int), Data: data}
	receipt := &ethtypes.Receipt{Status: 1, Logs: []*ethtypes.Log{{Address: p.Controller, Topics: []common.Hash{crypto.Keccak256Hash([]byte("ZeroSupplyActivated(bytes32,bytes32)")), m.Manifest, m.Epoch}}}}
	fingerprint := func(x sdk.Context) common.Hash {
		var raw []byte
		for _, a := range []common.Address{p.Token, p.Controller, p.Verifier, c.profile.NativePool.Address, c.profile.WrappedDEL} {
			h := migrationStorageDigest(r, x, a, false)
			raw = append(raw, h.Bytes()...)
		}
		s := x.KVStore(r.store)
		for _, prefix := range []byte{zeroSupplyAppliedKey, nativeBridgeEscrowPrefix, bscProofReplayPrefix} {
			it := s.Iterator([]byte{prefix}, []byte{prefix + 1})
			for ; it.Valid(); it.Next() {
				raw = append(raw, it.Key()...)
				raw = append(raw, it.Value()...)
			}
			it.Close()
		}
		return crypto.Keccak256Hash(raw)
	}
	parent := fingerprint(ctx)
	control, _ := ctx.CacheContext()
	if err = c.applyZeroCUSDTMigration(control, m.OldOwner, msg, receipt, p, m); err != nil {
		return nil, errors.New("pending diagnostic happy control: " + err.Error())
	}
	if fingerprint(ctx) != parent {
		return nil, errors.New("happy control leaked parent state")
	}
	type row struct {
		Name      string `json:"name"`
		Rejected  bool   `json:"rejected"`
		Reason    string `json:"reason"`
		Unchanged bool   `json:"fixture_unchanged"`
	}
	cases := []struct {
		name string
		seed func(sdk.Context)
	}{}
	addSlot := func(name string, slot, value common.Hash) {
		cases = append(cases, struct {
			name string
			seed func(sdk.Context)
		}{name, func(x sdk.Context) { r.evm.SetState(x, p.Controller, slot, value.Bytes()) }})
	}
	addSlot("controller_nonce", common.BigToHash(big.NewInt(5)), common.BigToHash(big.NewInt(1)))
	addSlot("escrow_nonzero", common.BigToHash(big.NewInt(6)), common.BigToHash(big.NewInt(1)))
	id := crypto.Keccak256Hash([]byte("DISCARDED_PENDING_DIAGNOSTIC"))
	base := crypto.Keccak256Hash(id.Bytes(), common.BigToHash(big.NewInt(8)).Bytes())
	for _, tc := range []struct {
		name   string
		status int64
	}{{"hidden_ESCROWED", 1}, {"hidden_terminal_BURNED", 2}, {"hidden_terminal_REFUNDED", 3}} {
		addSlot(tc.name, customSlotOffset(base, 3), common.BigToHash(big.NewInt(tc.status)))
	}
	for _, tc := range []struct {
		name   string
		prefix byte
	}{{"native_ESCROWED", nativeBridgeEscrowPrefix}, {"PAID_UNBURNED", bscProofReplayPrefix}, {"CANCELLED_WAIT_REFUND", bscProofReplayPrefix}, {"UNCREDITED_DEPOSIT", bscProofReplayPrefix}} {
		name, prefix := tc.name, tc.prefix
		cases = append(cases, struct {
			name string
			seed func(sdk.Context)
		}{name, func(x sdk.Context) {
			key := append([]byte{prefix}, crypto.Keccak256([]byte(name))...)
			x.KVStore(r.store).Set(key, crypto.Keccak256([]byte("discarded financial fixture")))
		}})
	}
	rows := []row{}
	for _, test := range cases {
		child, _ := ctx.CacheContext()
		test.seed(child)
		before := fingerprint(child)
		e := c.applyZeroCUSDTMigration(child, m.OldOwner, msg, receipt, p, m)
		unchanged := fingerprint(child) == before && fingerprint(ctx) == parent
		if e == nil || !unchanged {
			return nil, errors.New("pending diagnostic failed case " + test.name)
		}
		rows = append(rows, row{test.name, true, e.Error(), unchanged})
	}
	if !bytes.Equal(ctx.KVStore(r.store).Get([]byte{zeroSupplyAppliedKey}), nil) {
		return nil, errors.New("diagnostic record leaked")
	}
	return struct {
		Status             string `json:"status"`
		Scope              string `json:"scope"`
		Height             int64  `json:"height"`
		HappyControl       bool   `json:"happy_control_discarded"`
		Cases              []row  `json:"cases"`
		SignedTransactions bool   `json:"signed_transactions"`
		WritesCommitted    bool   `json:"writes_committed"`
	}{
		"PASS_READONLY_REAL_KEEPER_PENDING_GUARDS", "INPROCESS_REAL_KEEPER_HANDLER_ON_CHAIN_DERIVED_STATE", ctx.BlockHeight(), true, rows, false, false}, nil
}
