package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"

	sdkmath "cosmossdk.io/math"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	coinkeeper "github.com/maxwell2010/go-smart-node/network/decimal/coin/keeper"
	nftview "github.com/maxwell2010/go-smart-node/network/decimal/nft/evmview"
	nftkeeper "github.com/maxwell2010/go-smart-node/network/decimal/nft/keeper"
	nftreceipts "github.com/maxwell2010/go-smart-node/network/decimal/nft/receipts"
	validatorkeeper "github.com/maxwell2010/go-smart-node/network/decimal/validator/keeper"
	"github.com/maxwell2010/go-smart-node/network/decimal/validator/settlement"
	validatortypes "github.com/maxwell2010/go-smart-node/network/decimal/validator/types"
	"github.com/maxwell2010/go-smart-node/network/decimal/validator/withdrawalassets"
	contracts "github.com/maxwell2010/go-smart-node/network/systemcontracts"
)

// WithdrawalProfileKey is reserved in the native validator store for the
// canonical profile installed by an authenticated financial bootstrap.
const WithdrawalProfileKey byte = 0x6f

const (
	withdrawalAttempts   = 1
	withdrawalAttemptGas = 24_000_000
	withdrawalMaxLogs    = 32
	withdrawalLogBytes   = 16384
)

// WithdrawalProfile pins the system addresses for the isolated-position profile.
// It is read from consensus state, never from node-local operator settings.
type WithdrawalProfile struct {
	Registry                        common.Address             `json:"registry"`
	Gateway                         common.Address             `json:"gateway"`
	Library                         common.Address             `json:"library"`
	NFTCenter                       common.Address             `json:"nft_center"`
	PositionVault                   common.Address             `json:"position_vault"`
	MasterValidator                 common.Address             `json:"master_validator"`
	WrappedDEL                      common.Address             `json:"wrapped_del"`
	TokenCenter                     common.Address             `json:"token_center,omitzero"`
	CurveConverter                  common.Address             `json:"curve_converter,omitzero"`
	NativePool                      NativeLiquidityPoolProfile `json:"native_pool,omitzero"`
	SettlementOnly                  bool                       `json:"settlement_only,omitempty"`
	EnableDELDelegation             bool                       `json:"enable_del_delegation,omitempty"`
	EnableDELHold                   bool                       `json:"enable_del_hold,omitempty"`
	EnableDELHoldReset              bool                       `json:"enable_del_hold_reset,omitempty"`
	EnableNFTDelegation             bool                       `json:"enable_nft_delegation,omitempty"`
	EnableNativeConsensus           bool                       `json:"enable_native_consensus,omitempty"`
	EnableNativeFeeRewards          bool                       `json:"enable_native_fee_rewards,omitempty"`
	EnableNativeIBCV1               bool                       `json:"enable_native_ibc_v1,omitempty"`
	EnableNativeGovernance          bool                       `json:"enable_native_governance,omitempty"`
	EnableNativeUpgradeGovernance   bool                       `json:"enable_native_upgrade_governance,omitempty"`
	EnableNativeOrdinaryDELDowntime bool                       `json:"enable_native_ordinary_del_downtime,omitempty"`
	EnableNativeHeldDELDowntime     bool                       `json:"enable_native_held_del_downtime,omitempty"`
	EnableNativeNFTDowntime         bool                       `json:"enable_native_nft_downtime,omitempty"`
	EnableNativeDuplicateVote       bool                       `json:"enable_native_duplicate_vote,omitempty"`
	TestGraceUntilHeight            int64                      `json:"test_grace_until_height,omitempty"`
}

type withdrawalController struct {
	profile             WithdrawalProfile
	abi                 abi.ABI
	topic               common.Hash
	keeper              *validatorkeeper.StateKeeper
	nft                 *nftkeeper.StateKeeper
	executor            *settlement.Executor
	assets              *withdrawalassets.Projector
	customCollateral    *customCollateralRegistry
	nativePool          *nativeLiquidityPool
	nativePoolAddress   common.Address
	delRecipientAllowed func(sdk.AccAddress) bool
	consensusParams     func(sdk.Context) cmtproto.ConsensusParams
}

// LoadWithdrawalSettlement wires the profile after store load. An absent
// profile leaves default networks unchanged. Only the financial bootstrap or
// a coordinated state upgrade may install the profile in the validator store.
func (app *App) LoadWithdrawalSettlement(ctx sdk.Context) error {
	if ctx.ChainID() != app.chainID {
		return errors.New("withdrawal profile context differs from the application chain")
	}
	raw := ctx.KVStore(app.keys[validatortypes.StoreKey]).Get([]byte{WithdrawalProfileKey})
	if raw == nil && app.withdrawals == nil {
		if err := app.verifyNativeDuplicateVoteState(ctx, false); err != nil {
			return err
		}
		return app.verifyNativeConsensusState(ctx, false)
	}
	var profile WithdrawalProfile
	if len(raw) > maxWithdrawalProfileJSON || json.Unmarshal(raw, &profile) != nil {
		return errors.New("invalid stored withdrawal profile")
	}
	canonical, err := json.Marshal(profile)
	if err != nil || !bytes.Equal(canonical, raw) {
		return errors.New("noncanonical stored withdrawal profile")
	}
	if err := app.verifyNativeConsensusState(ctx, profile.EnableNativeConsensus); err != nil {
		return err
	}
	if err := app.verifyNativeIBCState(ctx, profile); err != nil {
		return err
	}
	if err := app.verifyNativeDuplicateVoteState(ctx, profile.EnableNativeDuplicateVote); err != nil {
		return err
	}
	if app.withdrawals != nil {
		if app.withdrawals.profile != profile {
			return errors.New("withdrawal profile changed without a coordinated restart")
		}
		return app.withdrawals.verifyRestoredAssets(ctx, nil)
	}
	controller, err := app.newWithdrawalController(profile)
	if err != nil {
		return err
	}
	if err := controller.verifyRestoredAssets(ctx, nil); err != nil {
		return err
	}
	app.installWithdrawalController(controller)
	return nil
}

func (app *App) newWithdrawalController(profile WithdrawalProfile) (*withdrawalController, error) {
	if err := validateTestGraceProfile(app.evmChainID, profile); err != nil {
		return nil, err
	}
	customCollateral, err := newCustomCollateralRegistry(app, profile)
	if err != nil {
		return nil, err
	}
	nativePool, err := newNativeLiquidityPool(profile, customCollateral)
	if err != nil {
		return nil, err
	}
	if err := validateNativeOrdinaryDELDowntimeProfile(profile); err != nil {
		return nil, err
	}
	if profile.EnableNativeIBCV1 && !profile.EnableNativeConsensus {
		return nil, errors.New("native IBC v1 requires native consensus")
	}
	if profile.EnableNativeGovernance && !profile.EnableNativeConsensus {
		return nil, errors.New("native governance requires native consensus")
	}
	if profile.EnableNativeUpgradeGovernance && !profile.EnableNativeGovernance {
		return nil, errors.New("native upgrade governance requires native governance")
	}
	if profile.EnableNativeFeeRewards && !profile.EnableNativeConsensus {
		return nil, errors.New("native fee rewards require native consensus")
	}
	if profile.EnableNativeConsensus && (!profile.SettlementOnly || !profile.EnableDELDelegation) {
		return nil, errors.New("native consensus requires restricted DEL admission")
	}
	if profile.EnableNFTDelegation && !profile.EnableDELDelegation {
		return nil, errors.New("NFT delegation requires the fresh DEL delegation profile")
	}
	if profile.EnableDELHoldReset && !profile.EnableDELHold {
		return nil, errors.New("DEL hold reset requires DEL hold admission")
	}
	if profile.EnableDELHold && !profile.EnableDELDelegation {
		return nil, errors.New("DEL hold requires DEL delegation admission")
	}
	if profile.EnableDELDelegation && !profile.SettlementOnly {
		return nil, errors.New("DEL delegation requires restricted Gateway admission")
	}
	reader, err := nftview.New(app.NativeNFTKeeper, app.EVMKeeper, nftview.Config{
		Protocol: nftview.ProfileIsolatedPositionsV1, ChainID: app.chainID, EVMChainID: app.evmChainID,
		Registry: profile.Registry, Delegation: profile.Gateway, DelegationLibrary: profile.Library,
		NFTCenter: profile.NFTCenter, PositionVault: profile.PositionVault, MasterValidator: profile.MasterValidator,
		WrappedDEL: profile.WrappedDEL, EVMGas: 250_000, SDKGas: 5_000_000, MaxOwners: 4, MaxQuantity: 10000,
	})
	if err != nil {
		return nil, err
	}
	executor, err := settlement.NewExecutor(app.EVMKeeper, reader, settlement.Config{
		EVMGas: 750_000, MaxLogs: withdrawalMaxLogs, MaxLogBytes: withdrawalLogBytes,
	})
	if err != nil {
		return nil, err
	}
	coinABI, err := contracts.CompiledABI("DRC20")
	if err != nil {
		return nil, err
	}
	// This profile settles DEL and receipts backed by DEL. A recognized
	// custom-coin reserve mutation would require a separate admitted reader.
	reserve, err := coinkeeper.NewReserveHook(app.NativeCoinKeeper, coinABI,
		func(sdk.Context, common.Address) (sdkmath.Int, sdkmath.Int, error) {
			return sdkmath.Int{}, sdkmath.Int{}, errors.New("custom reserve mutation is outside the withdrawal profile")
		}, withdrawalMaxLogs)
	if err != nil {
		return nil, err
	}
	projector, err := withdrawalassets.New(reserve, app.NativeNFTKeeper, reader, app.NativeValidatorKeeper, nftreceipts.Limits{
		MaxLogs: withdrawalMaxLogs, MaxBytes: withdrawalLogBytes, MaxAssets: 1, MaxIDs: 1, MaxUnits: 1,
	}, profile.EnableNFTDelegation)
	if err != nil {
		return nil, err
	}
	gatewayABI, err := contracts.CompiledABI("MintCandyIsolatedDelegation")
	if err != nil {
		return nil, err
	}
	controller := &withdrawalController{
		profile: profile, abi: gatewayABI, topic: gatewayABI.Events["WithdrawCompleted"].ID,
		keeper: app.NativeValidatorKeeper, nft: app.NativeNFTKeeper, executor: executor, assets: projector,
		customCollateral:  customCollateral,
		nativePool:        nativePool,
		nativePoolAddress: nativeLiquidityPoolUpgradeAddress(app.chainID),
		consensusParams:   app.GetConsensusParams,
	}
	if profile.EnableNativeFeeRewards || profile.EnableNFTDelegation {
		controller.delRecipientAllowed = app.nativeDELRecipientPolicy(profile)
	}
	return controller, nil
}

func (app *App) installWithdrawalController(controller *withdrawalController) {
	if controller.customCollateral != nil {
		app.BankKeeper.AppendSendRestriction(controller.customCollateral.restrictReserveCredit)
		app.EVMKeeper.SetTransactionContext(controller.reserveTradeContext)
	}
	app.EVMKeeper.SetInternalCommitGuard(controller.guardInternalCommit)
	app.EVMKeeper.AppendHooks(controller)
	app.withdrawals = controller
}

func (c *withdrawalController) withdrawalActivity(ctx sdk.Context, msg core.Message, logs []*ethtypes.Log) (managed, completion bool) {
	ctx.GasMeter().ConsumeGas(uint64(len(logs))*5, "withdrawal receipt routing")
	managed = msg.To != nil && *msg.To == c.profile.Gateway
	completion = c.isCompletionCall(msg)
	for _, log := range logs {
		if log == nil || log.Address != c.profile.Gateway {
			continue
		}
		managed = true
		completion = completion || (len(log.Topics) != 0 && log.Topics[0] == c.topic)
	}
	return managed, completion
}

func (c *withdrawalController) checkMessage(msg core.Message, index common.Hash) error {
	expected, err := c.abi.Pack("complete", []*big.Int{index.Big()})
	if err != nil {
		return err
	}
	if msg.To == nil || *msg.To != c.profile.Gateway || msg.Value == nil || msg.Value.Sign() != 0 ||
		len(msg.SetCodeAuthorizations) != 0 || !bytes.Equal(expected, msg.Data) {
		return errors.New("withdrawal requires a direct completion of one admitted Gateway ID")
	}
	return nil
}

func (c *withdrawalController) isCompletionCall(msg core.Message) bool {
	return msg.To != nil && *msg.To == c.profile.Gateway && len(msg.Data) >= 4 &&
		bytes.Equal(msg.Data[:4], c.abi.Methods["complete"].ID)
}

func (c *withdrawalController) isDELStakeCall(msg core.Message) bool {
	if !c.profile.EnableDELDelegation || msg.To == nil || *msg.To != c.profile.Gateway || len(msg.Data) < 4 {
		return false
	}
	method, err := c.abi.MethodById(msg.Data[:4])
	if err != nil {
		return false
	}
	switch method.Sig {
	case "delegateDEL(address)", "withdraw(address,address,uint256)":
		return true
	case "delegateHoldDEL(address,uint256)", "withdrawHold(address,address,uint256,uint256)":
		return c.profile.EnableDELHold
	case "resetHolds(address,address,address,uint256[])":
		return c.profile.EnableDELHoldReset
	default:
		return false
	}
}

func (c *withdrawalController) PostTxProcessing(ctx sdk.Context, sender common.Address, msg core.Message, receipt *ethtypes.Receipt) error {
	if receipt == nil || receipt.Status != ethtypes.ReceiptStatusSuccessful {
		return nil
	}
	if handled, err := c.admitNativeBridgeLab(ctx, sender, msg, receipt); handled {
		return err
	}
	if msg.To != nil && (*msg.To == c.profile.WrappedDEL || *msg.To == c.nativePoolAddress ||
		c.nativePool != nil && *msg.To == c.nativePool.pin.Address) {
		pool, err := c.nativeLiquidityPoolAt(ctx)
		if err != nil {
			return err
		}
		if handled, err := pool.admit(ctx, sender, msg, receipt); handled {
			return err
		}
	}
	if handled, err := c.admitBackedToken(ctx, sender, msg, receipt); handled {
		return err
	}
	if handled, err := c.admitReservelessToken(ctx, sender, msg, receipt); handled {
		return err
	}
	if handled, err := c.admitUserNFT(ctx, sender, msg, receipt); handled {
		return err
	}
	if handled, err := c.admitNativeValidatorControl(ctx, sender, msg, receipt); handled {
		return err
	}
	if c.isNFTReceiptRedemption(msg) {
		if sender != msg.From {
			return errors.New("NFT redemption requires the authenticated transaction sender")
		}
		return c.projectNFTReceiptRedemption(ctx, msg, receipt)
	}
	if c.isCollateralConversionCall(msg) {
		if sender != msg.From {
			return errors.New("DRC20 collateral admission requires the authenticated transaction sender")
		}
		return c.projectAndCheckConsensus(ctx, func(child sdk.Context) error {
			return c.projectCollateralConversion(child, msg, receipt)
		})
	}
	if c.profile.EnableNativeOrdinaryDELDowntime && msg.To != nil && *msg.To == c.profile.MasterValidator {
		if sender != msg.From {
			return errors.New("native unjail requires the authenticated transaction sender")
		}
		return c.projectAndCheckConsensus(ctx, func(child sdk.Context) error {
			return c.projectDowntimeUnjail(child, msg, receipt)
		})
	}
	managed, completion := c.withdrawalActivity(ctx, msg, receipt.Logs)
	if c.profile.EnableNativeConsensus && (msg.To == nil || *msg.To != c.profile.Gateway || !managed) {
		if c.profile.EnableNFTDelegation && sender == msg.From && msg.To != nil && *msg.To != c.profile.PositionVault &&
			isDirectNFTApproval(msg, receipt.Logs) && receipt.Logs[0].Topics[2] == common.BytesToHash(c.profile.Gateway[:]) {
			origin, err := c.isManagedNFT(ctx, *msg.To)
			if err != nil {
				return err
			}
			if origin {
				return nil
			}
		}
		return errors.New("isolated native consensus requires an approved Gateway transaction or NFT origin approval")
	}
	if !completion {
		if c.isDELStakeCall(msg) {
			if sender != msg.From {
				return errors.New("DEL stake requires the authenticated transaction sender")
			}
			return c.projectAndCheckConsensus(ctx, func(child sdk.Context) error { return c.projectSignedDEL(child, msg, receipt) })
		}
		if c.isNFTStakeCall(msg) {
			if sender != msg.From {
				return errors.New("NFT stake requires the authenticated transaction sender")
			}
			return c.projectAndCheckConsensus(ctx, func(child sdk.Context) error { return c.projectSignedNFT(child, msg, receipt) })
		}
		var signed *ethtypes.Receipt
		if sender == msg.From {
			signed = receipt
		}
		if err := c.checkNFTAdmission(ctx, msg, receipt.Logs, signed); err != nil {
			return err
		}
		return c.checkColdAdmission(managed)
	}
	ids, err := c.executor.CompletionIDs(receipt)
	if err != nil {
		return err
	}
	if sender != msg.From || len(ids) != 1 {
		return errors.New("signed withdrawal must settle one ID")
	}
	if err = c.checkMessage(msg, ids[0]); err != nil {
		return err
	}
	row, err := c.keeper.GetEVMFrozenBinding(ctx, c.profile.Gateway.Bytes(), ids[0].Bytes())
	if err != nil {
		return fmt.Errorf("load signed withdrawal: %w", err)
	}
	if err := c.checkWithdrawalPayout(ctx, row); err != nil {
		return err
	}
	proof, err := c.executor.ValidateSigned(ctx, row, receipt)
	if err != nil {
		return err
	}
	return c.project(ctx, row, proof)
}

func (c *withdrawalController) projectSignedDEL(ctx sdk.Context, msg core.Message, receipt *ethtypes.Receipt) error {
	if c.profile.EnableNativeOrdinaryDELDowntime {
		if handled, err := c.projectPenalizedDELWithdrawal(ctx, msg, receipt); handled || err != nil {
			return err
		}
	}
	if bytes.Equal(msg.Data[:4], c.abi.Methods["resetHolds"].ID) {
		held, ordinary, err := c.executor.VerifySignedDELHoldReset(ctx, msg, receipt)
		if err != nil {
			return fmt.Errorf("verify signed DEL hold reset: %w", err)
		}
		return c.keeper.ApplyGatewayDELHoldReset(ctx, c.delStakePosition(held), c.delStakePosition(ordinary), held.Amount)
	}
	verify := c.executor.VerifySignedDEL
	if c.profile.EnableNativeOrdinaryDELDowntime && (bytes.Equal(msg.Data[:4], c.abi.Methods["delegateDEL"].ID) ||
		bytes.Equal(msg.Data[:4], c.abi.Methods["delegateHoldDEL"].ID)) {
		verify = c.executor.VerifySignedDELDepositWithDowntime
	}
	result, err := verify(ctx, msg, receipt)
	if err != nil {
		return fmt.Errorf("verify signed DEL stake: %w", err)
	}
	position := c.delStakePosition(result)
	if result.Deadline.IsZero() {
		return c.projectGatewayDELDeposit(ctx, position, result.Amount)
	}
	return c.keeper.ApplyGatewayDELWithdrawal(ctx, position, result.FrozenIndex, result.Amount, result.Deadline)
}

// The signed stake route calls this inside projectAndCheckConsensus's cache.
func (c *withdrawalController) projectGatewayDELDeposit(ctx sdk.Context, position validatorkeeper.GatewayDELStake, amount sdkmath.Int) error {
	apply := c.keeper.ApplyGatewayDELDelegation
	if position.PenaltyCursor != (common.Hash{}) {
		apply = c.keeper.ApplyRecoveredGatewayDELDelegation
	}
	if !c.profile.EnableNativeHeldDELDowntime || position.HoldDeadline == 0 {
		return apply(ctx, position, amount)
	}
	child, write := ctx.CacheContext()
	if err := apply(child, position, amount); err != nil {
		return err
	}
	lots, err := c.nativePairHoldLots(child, position.Validator, position.Beneficiary)
	if err != nil {
		return err
	}
	// Keep one slot for a partial withdrawal that splits an active lot.
	// Compare the prestate only at the ceiling so a same-lot top-up can
	// still use a timestamp already represented in the native ledger.
	const depositLimit = nativeDowntimeHoldLots - 1
	if lots > depositLimit {
		before, err := c.nativePairHoldLots(ctx, position.Validator, position.Beneficiary)
		if err != nil {
			return err
		}
		if lots > before {
			return fmt.Errorf("native held DEL deposit exceeds its owner/operator limit of %d hold lots", depositLimit)
		}
	}
	write()
	return nil
}

func (c *withdrawalController) delStakePosition(result settlement.DELTransition) validatorkeeper.GatewayDELStake {
	return validatorkeeper.GatewayDELStake{
		Gateway: c.profile.Gateway, WrappedDEL: c.profile.WrappedDEL, Validator: result.Validator, Beneficiary: result.Beneficiary,
		StakeID: result.StakeID, PenaltyCursor: result.PenaltyCursor, Amount: result.Remaining, NFTBacked: result.NFTBacked,
		HoldDeadline: result.HoldDeadline, HoldStartTime: result.HoldStartTime,
	}
}

type automaticWithdrawalKey struct{}

func (c *withdrawalController) guardInternalCommit(ctx sdk.Context, msg core.Message, logs []*ethtypes.Log) error {
	if handled, err := c.authorizeReserveFeeCommit(ctx, msg, logs); handled {
		return err
	}
	if c.profile.EnableNativeDuplicateVote && c.profile.EnableNativeGovernance &&
		(c.executor.AuthorizeNativeValidatorRegistration(ctx, msg) || c.executor.AuthorizeNativeValidatorRetirement(ctx, msg)) {
		return nil
	}
	if c.profile.EnableNativeDuplicateVote &&
		(c.executor.AuthorizeMasterHistoricalPenalty(ctx, msg) || c.executor.AuthorizeActiveHistoricalDELPenalty(ctx, msg) ||
			c.executor.AuthorizeFrozenHistoricalDELPenalty(ctx, msg) || c.executor.AuthorizeActiveHistoricalNFTPenalty(ctx, msg) ||
			c.executor.AuthorizeFrozenHistoricalNFTPenalty(ctx, msg)) {
		return nil
	}
	if c.profile.EnableNativeOrdinaryDELDowntime &&
		(c.executor.AuthorizeMasterPenalty(ctx, msg) || c.executor.AuthorizeOrdinaryDELPenalty(ctx, msg) ||
			c.executor.AuthorizeFrozenDELPenalty(ctx, msg) ||
			(c.profile.EnableNativeHeldDELDowntime && c.executor.AuthorizeHeldDELPenalty(ctx, msg)) ||
			(c.profile.EnableNativeNFTDowntime && c.executor.AuthorizeActiveNFTPenalty(ctx, msg))) {
		return nil
	}
	managed, completion := c.withdrawalActivity(ctx, msg, logs)
	if !completion {
		if c.profile.EnableNativeConsensus {
			return errors.New("internal EVM commits are restricted to approved native consensus settlement")
		}
		if err := c.checkNFTAdmission(ctx, msg, logs, nil); err != nil {
			return err
		}
		return c.checkColdAdmission(managed)
	}
	id, ok := ctx.Value(automaticWithdrawalKey{}).(common.Hash)
	if !ok || msg.From != settlement.Sender() {
		return errors.New("internal withdrawal requires the block settlement handler")
	}
	ids, err := c.executor.CompletionIDs(&ethtypes.Receipt{Status: ethtypes.ReceiptStatusSuccessful, Logs: logs})
	if err != nil {
		return err
	}
	if len(ids) != 1 || ids[0] != id {
		return errors.New("internal withdrawal receipt differs from the scheduled ID")
	}
	return c.checkMessage(msg, id)
}

func (c *withdrawalController) checkColdAdmission(managed bool) error {
	if managed && c.profile.SettlementOnly {
		return errors.New("withdrawal genesis Gateway admits only completion of existing claims")
	}
	return nil
}

func (c *withdrawalController) settle(ctx sdk.Context) error {
	gasBefore := ctx.GasMeter().GasConsumed()
	result, err := c.keeper.SettleMatureWithdrawalsLimit(ctx, withdrawalAttempts, withdrawalAttemptGas,
		func(child sdk.Context, row validatortypes.EVMFrozenBinding) error {
			if err := c.checkWithdrawalPayout(child, row); err != nil {
				return err
			}
			child = child.WithValue(automaticWithdrawalKey{}, common.BytesToHash(row.FrozenIndex))
			return c.executor.Complete(child, row, func(projectCtx sdk.Context, proof settlement.Proof) error {
				return c.project(projectCtx, row, proof)
			})
		})
	if err == nil && (result.Settled != 0 || result.Retried != 0) {
		ctx.Logger().Info("withdrawal block settlement work", "settled", result.Settled,
			"deferred", result.Retried, "gas", ctx.GasMeter().GasConsumed()-gasBefore)
	}
	return err
}

func (c *withdrawalController) project(ctx sdk.Context, row validatortypes.EVMFrozenBinding, proof settlement.Proof) error {
	if proof.Source.Gateway != c.profile.Gateway || proof.Index != common.BytesToHash(row.FrozenIndex) {
		return errors.New("withdrawal proof differs from native binding")
	}
	child, commit := ctx.CacheContext()
	if err := c.assets.Project(child, row, proof.Receipt); err != nil {
		return fmt.Errorf("project withdrawal assets: %w", err)
	}
	if err := c.keeper.ApplyWithdrawalCompletion(child, row); err != nil {
		return fmt.Errorf("project native withdrawal: %w", err)
	}
	commit()
	return nil
}
