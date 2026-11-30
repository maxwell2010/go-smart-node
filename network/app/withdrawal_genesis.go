package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	sdkmath "cosmossdk.io/math"
	abci "github.com/cometbft/cometbft/abci/types"
	cryptoenc "github.com/cometbft/cometbft/crypto/encoding"
	"github.com/cosmos/cosmos-sdk/codec/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	nfttypes "github.com/maxwell2010/go-smart-node/network/decimal/nft/types"
	validatorkeeper "github.com/maxwell2010/go-smart-node/network/decimal/validator/keeper"
	"github.com/maxwell2010/go-smart-node/network/decimal/validator/settlement"
	validatortypes "github.com/maxwell2010/go-smart-node/network/decimal/validator/types"
	"github.com/maxwell2010/go-smart-node/network/identity"
)

const (
	// WithdrawalGenesisKey is an application genesis envelope, not a module.
	WithdrawalGenesisKey     = "withdrawal_settlement"
	maxWithdrawalGenesisRows = 16
	withdrawalGenesisGas     = 192_000_000
	maxWithdrawalProfileJSON = 1408
)

func parseWithdrawalGenesisProfile(raw json.RawMessage) (*WithdrawalProfile, error) {
	if raw == nil {
		return nil, nil
	}
	if len(raw) > 4*maxWithdrawalProfileJSON {
		return nil, errors.New("withdrawal genesis profile exceeds size limit")
	}
	// Comet and SDK genesis writers can indent the embedded profile. Keep the
	// original content bound and separately bound work on the raw input.
	if len(raw) > maxWithdrawalProfileJSON {
		var compact bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			return nil, fmt.Errorf("decode withdrawal genesis profile: %w", err)
		}
		if compact.Len() > maxWithdrawalProfileJSON {
			return nil, errors.New("withdrawal genesis profile exceeds size limit")
		}
		raw = compact.Bytes()
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var profile WithdrawalProfile
	if err := decoder.Decode(&profile); err != nil {
		return nil, fmt.Errorf("decode withdrawal genesis profile: %w", err)
	}
	if decoder.Decode(new(json.RawMessage)) != io.EOF {
		return nil, errors.New("withdrawal genesis profile has trailing data")
	}
	if profile.EnableDELHoldReset && !profile.EnableDELHold {
		return nil, errors.New("DEL hold reset genesis requires DEL hold admission")
	}
	if profile.EnableDELHold && !profile.EnableDELDelegation {
		return nil, errors.New("DEL hold genesis requires DEL delegation admission")
	}
	if profile.EnableNFTDelegation && !profile.EnableDELDelegation {
		return nil, errors.New("NFT delegation genesis requires the fresh DEL delegation profile")
	}
	if profile.EnableNativeConsensus && !profile.EnableDELDelegation {
		return nil, errors.New("native consensus genesis requires DEL delegation admission")
	}
	if profile.EnableNativeFeeRewards && !profile.EnableNativeConsensus {
		return nil, errors.New("native fee rewards genesis requires native consensus")
	}
	if profile.EnableNativeIBCV1 && !profile.EnableNativeConsensus {
		return nil, errors.New("native IBC v1 genesis requires native consensus")
	}
	if profile.EnableNativeGovernance && !profile.EnableNativeConsensus {
		return nil, errors.New("native governance genesis requires native consensus")
	}
	if profile.EnableNativeUpgradeGovernance && !profile.EnableNativeGovernance {
		return nil, errors.New("native upgrade governance genesis requires native governance")
	}
	if err := validateNativeOrdinaryDELDowntimeProfile(profile); err != nil {
		return nil, err
	}
	if err := validateCustomCollateralProfile(profile); err != nil {
		return nil, err
	}
	if err := validateNativeLiquidityPoolProfile(profile); err != nil {
		return nil, err
	}
	seen := make(map[common.Address]bool)
	for _, addr := range []common.Address{profile.Registry, profile.Gateway, profile.Library, profile.NFTCenter,
		profile.PositionVault, profile.MasterValidator, profile.WrappedDEL} {
		if addr == (common.Address{}) || seen[addr] {
			return nil, errors.New("withdrawal genesis requires distinct nonzero system addresses")
		}
		seen[addr] = true
	}
	return &profile, nil
}

// The cold profile admits only the financial rows independently attested
// against the approved Gateway during InitChain.
func validateWithdrawalGenesisSnapshot(profile WithdrawalProfile, nft *nfttypes.GenesisState, validators *validatortypes.GenesisState) error {
	if profile.EnableNativeIBCV1 {
		if _, err := nativeIBCWithdrawalSeconds(validators.Params.UndelegationTime); err != nil {
			return err
		}
	}
	if validators.BindingDomain == nil || len(validators.Validators) > maxWithdrawalGenesisRows ||
		len(validators.EVMFrozenBindings) > maxWithdrawalGenesisRows ||
		len(validators.Undelegations) > maxWithdrawalGenesisRows || len(validators.Redelegations) != 0 ||
		len(validators.ScheduledValidatorSets) != 0 ||
		len(validators.ValidatorOfflineSince) != 0 || len(validators.LastValidatorPowers) != 0 || validators.LastTotalPower != 0 {
		return errors.New("withdrawal genesis is limited to a bounded pending settlement snapshot")
	}
	if profile.EnableNativeConsensus {
		n := len(validators.EVMStakeBindings)
		if n == 0 || n > maxWithdrawalGenesisRows || len(validators.Delegations) != n ||
			len(validators.EVMFrozenBindings) != 0 || len(validators.Undelegations) != 0 {
			return errors.New("native consensus genesis requires a bounded set of active ordinary DEL positions")
		}
	} else if validators.BindingRevision != 0 || len(validators.Delegations) != 0 || len(validators.EVMStakeBindings) != 0 {
		return errors.New("withdrawal genesis cannot import active positions")
	}
	for _, val := range validators.Validators {
		if val.Stake != 0 || val.Status != validatortypes.BondStatus_Unbonded || val.Online != profile.EnableNativeConsensus ||
			(profile.EnableNativeConsensus && val.Jailed) {
			return errors.New("withdrawal genesis cannot import precomputed native power or mismatched eligibility")
		}
		if profile.EnableNativeConsensus {
			if !identity.ValidDisplayName(val.Description.Moniker, validatortypes.MaxValidatorNameBytes) {
				return errors.New("withdrawal genesis: invalid validator name")
			}
			if err := validateNativeValidatorCommission(val.Commission); err != nil {
				return fmt.Errorf("withdrawal genesis: %w", err)
			}
		}
	}
	if profile.EnableDELDelegation {
		if len(validators.Validators) == 0 || len(validators.EVMFrozenBindings) != 0 || len(validators.Undelegations) != 0 {
			return errors.New("DEL delegation genesis requires declared source validators and empty native positions and queues")
		}
		if profile.EnableNFTDelegation {
			_, err := freshNFTGenesisOrigins(profile, nft)
			return err
		}
		if len(nft.Collections) != 0 || len(nft.ExternalBindings) != 0 || len(nft.IsolatedVaults) != 0 || len(nft.IsolatedPositions) != 0 {
			return errors.New("DEL-only genesis requires empty native NFT metadata")
		}
		return nil
	}
	if len(validators.EVMFrozenBindings) == 0 {
		return errors.New("withdrawal genesis requires pending settlement claims")
	}
	tokenIDs := make(map[string]bool)
	nftRows := 0
	for _, row := range validators.EVMFrozenBindings {
		if !row.Active || row.FreezeType != 1 || common.BytesToAddress(row.Gateway) != profile.Gateway {
			return errors.New("withdrawal genesis contains a nonpending or differently scoped claim")
		}
		if row.NFTPosition != nil {
			nftRows++
			if common.BytesToAddress(row.NFTPosition.Vault) != profile.PositionVault {
				return errors.New("withdrawal genesis uses a different NFT vault")
			}
			tokenIDs[row.NFTPosition.Origin.NativeTokenID] = true
			tokenIDs[row.NFTPosition.Custody.NativeTokenID] = true
		}
	}
	vaults := 0
	if nftRows > 0 {
		vaults = 1
	}
	if len(nft.IsolatedPositions) != nftRows || len(nft.IsolatedVaults) != vaults ||
		len(nft.ExternalBindings) != len(tokenIDs) || len(nft.Collections) > len(tokenIDs) {
		return errors.New("withdrawal genesis native NFT state differs from its pending claims")
	}
	remaining := len(tokenIDs)
	for _, collection := range nft.Collections {
		if len(collection.Tokens) == 0 {
			return errors.New("withdrawal genesis includes an unrelated NFT collection")
		}
		for _, token := range collection.Tokens {
			if token == nil || !tokenIDs[token.ID] {
				return errors.New("withdrawal genesis includes an unrelated NFT token")
			}
			delete(tokenIDs, token.ID)
			remaining--
		}
	}
	if remaining != 0 {
		return errors.New("withdrawal genesis is missing native NFT token metadata")
	}
	return nil
}

func freshNFTGenesisOrigins(profile WithdrawalProfile, nft *nfttypes.GenesisState) ([]settlement.NFTGenesisOrigin, error) {
	if len(nft.IsolatedPositions) != 0 || len(nft.IsolatedVaults) != 1 || len(nft.Collections) < 1 ||
		len(nft.ExternalBindings) > maxWithdrawalGenesisRows || len(nft.Collections) > len(nft.ExternalBindings)+1 {
		return nil, errors.New("NFT delegation genesis requires bounded origins and one empty isolated vault")
	}
	vault := nft.IsolatedVaults[0]
	if common.BytesToAddress(vault.Vault) != profile.PositionVault || common.BytesToHash(vault.NextPositionID) != common.BytesToHash([]byte{1}) {
		return nil, errors.New("NFT delegation genesis has a different vault or an advanced cursor")
	}
	bindings := make(map[string]nfttypes.ExternalNFTBinding, len(nft.ExternalBindings))
	for _, binding := range nft.ExternalBindings {
		bindings[binding.NativeTokenID] = binding
	}
	ownerCodec := address.NewBech32Codec(identity.Bech32PrefixAccAddr)
	origins := make([]settlement.NFTGenesisOrigin, 0, len(bindings))
	receiptCollections := 0
	for _, collection := range nft.Collections {
		contract := common.HexToAddress(collection.AddressDRC)
		if contract == profile.PositionVault {
			receiptCollections++
			if collection.TypeNft != nfttypes.NftType_NFT721 || collection.ReserveLess || len(collection.Tokens) != 0 || collection.Supply != 0 {
				return nil, errors.New("NFT delegation genesis receipt collection must be empty")
			}
			continue
		}
		if contract == (common.Address{}) || collection.TypeNft != nfttypes.NftType_NFT1155 || collection.ReserveLess || len(collection.Tokens) == 0 {
			return nil, errors.New("NFT delegation genesis origins must be bound reserve ERC1155 collections")
		}
		for _, token := range collection.Tokens {
			binding, found := bindings[token.ID]
			if !found || !bytes.Equal(binding.Contract, contract[:]) || token.IsolatedReceipt || token.ReserveLess ||
				token.Burnt != 0 || token.Minted == 0 || int(token.Minted) != len(token.SubTokens) ||
				!token.Reserve.IsPositive() {
				return nil, errors.New("NFT delegation genesis origin token differs from its fresh backed native binding")
			}
			if token.Reserve.Denom != identity.BaseDenom &&
				(profile.TokenCenter == (common.Address{}) || profile.CurveConverter == (common.Address{})) {
				return nil, errors.New("NFT genesis custom backing requires an attested conversion profile")
			}
			delete(bindings, token.ID)
			origin := settlement.NFTGenesisOrigin{Contract: contract, TokenID: common.BytesToHash(binding.TokenID),
				Supply: token.Minted, UnitReserve: token.Reserve.Amount, ReserveDenom: token.Reserve.Denom}
			ownerIndexes := make(map[common.Address]int)
			for _, unit := range token.SubTokens {
				if unit.Reserve != nil && !unit.Reserve.IsEqual(token.Reserve) {
					return nil, errors.New("NFT delegation genesis origin units require one exact collateral rate")
				}
				owner, err := ownerCodec.StringToBytes(unit.Owner)
				if err != nil || len(owner) != common.AddressLength {
					return nil, errors.New("invalid NFT delegation genesis origin owner")
				}
				addr := common.BytesToAddress(owner)
				index, found := ownerIndexes[addr]
				if !found {
					index = len(origin.Owners)
					ownerIndexes[addr] = index
					origin.Owners = append(origin.Owners, settlement.NFTGenesisOwner{Address: addr})
				}
				origin.Owners[index].Units++
			}
			origins = append(origins, origin)
		}
	}
	if receiptCollections != 1 {
		return nil, errors.New("NFT delegation genesis requires exactly one receipt collection")
	}
	if len(bindings) != 0 {
		return nil, errors.New("NFT delegation genesis contains an untracked external binding")
	}
	return origins, nil
}

func (app *App) initWithdrawalGenesis(ctx sdk.Context, req *abci.RequestInitChain, genesis GenesisState, raw json.RawMessage) (*abci.ResponseInitChain, error) {
	if req.Time.Unix() <= 0 {
		return nil, errors.New("invalid initial context for withdrawal genesis")
	}
	profile, err := parseWithdrawalGenesisProfile(raw)
	if err != nil || profile == nil {
		return nil, errors.New("missing or invalid withdrawal genesis profile")
	}
	profile.SettlementOnly = true
	controller := app.withdrawals
	if app.stateSync.prepared {
		if controller == nil || controller.profile != *profile {
			return nil, errors.New("withdrawal genesis profile differs from the prepared state sync profile")
		}
	} else {
		if controller != nil {
			return nil, errors.New("withdrawal genesis profile is already installed")
		}
		controller, err = app.newWithdrawalController(*profile)
		if err != nil {
			return nil, err
		}
	}
	var validators validatortypes.GenesisState
	if err := app.appCodec.UnmarshalJSON(genesis[validatortypes.ModuleName], &validators); err != nil {
		return nil, err
	}
	if profile.EnableNativeDuplicateVote {
		if ctx.BlockHeight() != 0 || max(req.InitialHeight, 1) != 1 || len(validators.EVMFrozenBindings) != 0 {
			return nil, errors.New("native duplicate-vote settlement requires a fresh height-one genesis without frozen bindings")
		}
		if fraction := validators.Params.SlashFractionDoubleSign; fraction.IsNil() ||
			!fraction.Equal(sdkmath.LegacyNewDecWithPrec(validatorkeeper.HistoricalDELPenaltyPercent, 2)) {
			return nil, errors.New("native duplicate-vote genesis requires the exact five percent slash fraction")
		}
	}
	for _, row := range validators.EVMFrozenBindings {
		if row.UpdatedHeight > max(req.InitialHeight, 1) {
			return nil, errors.New("withdrawal genesis binding height exceeds the initial height")
		}
	}
	child, commit := ctx.CacheContext()
	if profile.EnableNativeGovernance {
		if err := app.validateNativeGovernanceGenesis(genesis); err != nil {
			return nil, err
		}
	}
	if profile.EnableNativeConsensus {
		if req.InitialHeight < 0 || len(req.Validators) != 0 {
			return nil, errors.New("native consensus requires fresh genesis with application-derived validators")
		}
		child = child.WithValue(nativeConsensusInitKey{}, true)
	}
	if err := app.UpgradeKeeper.SetModuleVersionMap(child, app.ModuleManager.GetVersionMap()); err != nil {
		return nil, err
	}
	var response *abci.ResponseInitChain
	if profile.EnableNativeConsensus {
		response, err = app.initNativeConsensusModules(child, genesis, &validators, max(req.InitialHeight, 1))
	} else {
		response, err = app.ModuleManager.InitGenesis(child, app.appCodec, genesis)
	}
	if err != nil {
		return nil, err
	}
	if profile.EnableNativeFeeRewards {
		if err := app.validateNativeFeeRewardGenesis(child, controller); err != nil {
			return nil, err
		}
	}
	if profile.EnableNativeOrdinaryDELDowntime {
		if err := controller.validateOrdinaryDowntimeAdmission(child); err != nil {
			return nil, err
		}
	}
	// InitChain has no proposer. A deterministic initialized validator
	// supplies COINBASE for discarded EVM getter calls only.
	var proposer []byte
	for _, val := range response.Validators {
		key, err := cryptoenc.PubKeyFromProto(val.PubKey)
		if err != nil {
			return nil, fmt.Errorf("decode withdrawal genesis proposer: %w", err)
		}
		addr := key.Address()
		if !profile.EnableNativeConsensus {
			if _, err := app.SlashingKeeper.GetValidatorSigningInfo(child, sdk.ConsAddress(addr)); err != nil {
				return nil, fmt.Errorf("withdrawal genesis consensus validator signing state: %w", err)
			}
		}
		if len(proposer) == 0 || bytes.Compare(addr, proposer) < 0 {
			proposer = bytes.Clone(addr)
		}
	}
	if len(proposer) == 0 {
		return nil, errors.New("withdrawal genesis has no initialized consensus validator")
	}
	header := child.BlockHeader()
	header.ProposerAddress = proposer
	header.Height = max(req.InitialHeight, 1)
	read, _ := child.CacheContext()
	read = read.WithBlockHeader(header)
	gasBefore := read.GasMeter().GasConsumed()
	limits := settlement.GenesisLimits{
		MaxRows: maxWithdrawalGenesisRows, SDKGas: withdrawalGenesisGas,
		RequireEmptyNFTVault: profile.EnableNFTDelegation,
	}
	if profile.EnableNativeIBCV1 {
		limits.DELWithdrawalSeconds, err = nativeIBCWithdrawalSeconds(validators.Params.UndelegationTime)
		if err != nil {
			return nil, err
		}
	}
	if profile.EnableNativeConsensus {
		for _, row := range validators.EVMStakeBindings {
			if err := app.NativeValidatorKeeper.VerifyGenesisGatewayDEL(read, profile.Gateway, profile.WrappedDEL, row); err != nil {
				return nil, fmt.Errorf("authenticate native consensus genesis position: %w", err)
			}
		}
		limits.ActiveDEL = validators.EVMStakeBindings
	}
	if profile.EnableDELDelegation {
		for _, val := range validators.Validators {
			operator, err := app.NativeValidatorKeeper.ValidatorAddressCodec().StringToBytes(val.OperatorAddress)
			if err != nil || len(operator) != common.AddressLength {
				return nil, errors.New("invalid DEL genesis source validator address")
			}
			limits.DELValidators = append(limits.DELValidators, common.BytesToAddress(operator))
		}
	}
	if profile.EnableNFTDelegation {
		var nft nfttypes.GenesisState
		if err := app.appCodec.UnmarshalJSON(genesis[nfttypes.ModuleName], &nft); err != nil {
			return nil, err
		}
		limits.NFTOrigins, err = freshNFTGenesisOrigins(*profile, &nft)
		if err != nil {
			return nil, err
		}
		for i := range limits.NFTOrigins {
			origin := &limits.NFTOrigins[i]
			if origin.ReserveDenom == identity.BaseDenom {
				continue
			}
			// This address is a candidate from native metadata. The custom
			// registry independently authenticates every such row before InitChain commits.
			coin, err := app.NativeCoinKeeper.GetCoin(read, origin.ReserveDenom)
			if err != nil {
				return nil, fmt.Errorf("resolve custom NFT genesis collateral: %w", err)
			}
			origin.ReserveToken = common.HexToAddress(coin.DRC20Contract)
			if origin.ReserveToken == (common.Address{}) {
				return nil, errors.New("custom NFT genesis collateral requires a registered DRC20 address")
			}
		}
	}
	if err := controller.executor.AttestGenesis(read, validators.EVMFrozenBindings, limits, controller.assets.AttestGenesisNFT); err != nil {
		return nil, fmt.Errorf("authenticate withdrawal genesis: %w", err)
	}
	if err := controller.customCollateral.attestGenesis(child); err != nil {
		return nil, fmt.Errorf("authenticate DRC20 genesis: %w", err)
	}
	if err := initNativeBridgeLab(child, controller, genesis); err != nil {
		return nil, err
	}
	if controller.nativePool != nil {
		if err := controller.nativePool.verifySnapshot(child, true); err != nil {
			return nil, fmt.Errorf("authenticate liquidity pool genesis: %w", err)
		}
	}
	if profile.EnableNativeDuplicateVote {
		if err := app.NativeValidatorKeeper.InitializeDELProvenance(child, profile.Gateway, profile.WrappedDEL); err != nil {
			return nil, fmt.Errorf("initialize native stake history: %w", err)
		}
		if err := app.NativeValidatorKeeper.InitializeNativeLiveValidatorRoster(child); err != nil {
			return nil, fmt.Errorf("initialize native validator roster: %w", err)
		}
		if err := app.NativeValidatorKeeper.InitializeNativeEvidenceLimits(child, app.GetConsensusParams(child).Evidence); err != nil {
			return nil, fmt.Errorf("initialize native evidence limits: %w", err)
		}
	}
	if profile.EnableNativeIBCV1 {
		// Hermes reads the SDK staking query. The native duration is safe to
		// expose here only after verifying the actual Gateway delay.
		params, err := app.StakingKeeper.GetParams(child)
		if err != nil {
			return nil, err
		}
		params.UnbondingTime = validators.Params.UndelegationTime
		if err := app.StakingKeeper.SetParams(child, params); err != nil {
			return nil, err
		}
	}
	encoded, err := json.Marshal(profile)
	if err != nil {
		return nil, err
	}
	child.KVStore(app.keys[validatortypes.StoreKey]).Set([]byte{WithdrawalProfileKey}, encoded)
	commit()
	if app.withdrawals == nil {
		app.installWithdrawalController(controller)
	}
	ctx.Logger().Info("authenticated withdrawal genesis admitted", "pending", len(validators.EVMFrozenBindings),
		"gas", read.GasMeter().GasConsumed()-gasBefore)
	return response, nil
}
