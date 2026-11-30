//go:build appstate && (mintcandy_nft_burn_lab || mintcandy_nft_burn_release || mintcandy_nft_burn_replay_fixture) && mintcandy_testnet

package systemcontracts_test

import (
	sdkmath "cosmossdk.io/math"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"cosmossdk.io/log"
	storetypes "cosmossdk.io/store/types"
	abci "github.com/cometbft/cometbft/abci/types"
	cmttypes "github.com/cometbft/cometbft/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/client/flags"
	sdk "github.com/cosmos/cosmos-sdk/types"
	srvflags "github.com/cosmos/evm/server/flags"
	"github.com/cosmos/evm/x/vm/statedb"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	ownedapp "github.com/maxwell2010/go-smart-node/network/app"
	cointypes "github.com/maxwell2010/go-smart-node/network/decimal/coin/types"
	nfttypes "github.com/maxwell2010/go-smart-node/network/decimal/nft/types"
	"github.com/maxwell2010/go-smart-node/network/identity"
	contracts "github.com/maxwell2010/go-smart-node/network/systemcontracts"
	"github.com/stretchr/testify/require"
)

func nftBurnFixtureDomain(string, uint64) (string, uint64) { return "mintcandy_990098-1", 990098 }
func nftBurnFixtureEVMID(uint64) uint64                    { return 990098 }

// This harness signs and commits real Ethereum transactions in a fresh SDK app.
// It never starts a daemon, connects to RPC, or emits a private key.
func TestOwnedAppReservelessNFTBurnLab(t *testing.T) {
	dir := os.Getenv("MCND_NFT_BURN_LAB_DIR")
	if dir == "" {
		dir = t.TempDir()
	}
	require.NoError(t, os.Chmod(dir, 0700))
	phase := os.Getenv("MCND_NFT_BURN_LAB_PHASE")
	if phase == "restart" {
		l, _ := openNFTBurnLab(t, dir, "restart", false)
		var checkpoint nftBurnRestartCheckpoint
		raw, err := os.ReadFile(filepath.Join(dir, "nft-burn-restart.json"))
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &checkpoint))
		require.Equal(t, checkpoint.Height, l.app.LastBlockHeight())
		require.Equal(t, checkpoint.AppHash, fmt.Sprintf("%X", l.app.LastCommitID().Hash))
		state, err := l.app.ModuleManager.ExportGenesisForModules(l.snapshot(), l.app.AppCodec(), nil)
		require.NoError(t, err)
		actual, err := json.Marshal(state)
		require.NoError(t, err)
		require.JSONEq(t, string(checkpoint.State), string(actual))
		t.Log("PASS_NFT_BURN_PERSISTENT_RESTART_ALL_MODULES_AND_APPHASH")
		return
	}
	if phase != "run" {
		binary, err := os.Executable()
		require.NoError(t, err)
		for _, phase := range []string{"seed", "run", "restart"} {
			filter := "^TestOwnedAppReservelessNFTBurnLab$"
			if phase == "seed" {
				filter = "^TestOwnedAppSignedRegistryBootstrap$/^authenticated_isolated_position_reader$"
			}
			child := exec.CommandContext(t.Context(), binary, "-test.v", "-test.timeout=6m", "-test.run="+filter)
			child.Env = append(os.Environ(), nativeConsensusDaemonFixtureEnv+"="+dir, emptyUserAssetsPhaseEnv+"="+phase, "MCND_NFT_BURN_LAB_DIR="+dir, "MCND_NFT_BURN_LAB_PHASE="+phase)
			output, err := child.CombinedOutput()
			require.NoError(t, err, "phase %s: %s", phase, output)
			t.Logf("%s", output)
		}
		return
	}
	l, profile := openNFTBurnLab(t, dir, "run", false)
	// The release candidate remains inactive during its historical prefix.
	for os.Getenv("MCND_NFT_BURN_REPLAY_ONLY") != "1" && l.app.LastBlockHeight() < 10 {
		l.commit(l.finalize(nil, nil))
	}
	for _, file := range []string{"genesis.json", "expectations.json"} {
		b, err := os.ReadFile(filepath.Join(dir, file))
		require.NoError(t, err)
		if output := os.Getenv("MCND_NFT_BURN_LAB_PUBLIC_DIR"); output != "" {
			require.NoError(t, os.MkdirAll(output, 0700))
			require.NoError(t, os.WriteFile(filepath.Join(output, "seed-"+file), b, 0600))
		}
	}

	require.Equal(t, "mintcandy_990098-1", l.doc.ChainID)
	center, err := contracts.CompiledABI("NewNetworkNFTCenter")
	require.NoError(t, err)
	ownerKey, err := registryFixtureKey(3, true)
	require.NoError(t, err)
	otherKey, err := registryFixtureKey(4, true)
	require.NoError(t, err)
	owner, other := common.BytesToAddress(ownerKey.PubKey().Address()), common.BytesToAddress(otherKey.PubKey().Address())
	zero := new(big.Int)
	records := []map[string]interface{}{}
	var audit func() interface{}
	var readCapture *[]map[string]interface{}
	readRaw := func(to common.Address, a abi.ABI, method string, args ...interface{}) ([]interface{}, string) {
		t.Helper()
		payload, err := a.Pack(method, args...)
		require.NoError(t, err)
		ctx, _ := l.snapshot().CacheContext()
		ctx = ctx.WithGasMeter(storetypes.NewGasMeter(3000000))
		msg := core.Message{From: owner, To: &to, Value: new(big.Int), Data: payload, GasLimit: 1000000, GasPrice: new(big.Int), GasFeeCap: new(big.Int), GasTipCap: new(big.Int), SkipNonceChecks: true, SkipFromEOACheck: true}
		result, err := l.app.EVMKeeper.ApplyMessage(ctx, statedb.New(ctx, l.app.EVMKeeper, statedb.NewEmptyTxConfig()), msg, nil, false, false, true)
		require.NoError(t, err)
		if readCapture != nil {
			*readCapture = append(*readCapture, map[string]interface{}{"to": to.Hex(), "data": hexutil.Encode(payload), "ret": hexutil.Encode(result.Ret), "vm_error": result.VmError})
		}
		if result.VmError != "" {
			return nil, result.VmError
		}
		v, err := a.Unpack(method, result.Ret)
		require.NoError(t, err)
		return v, ""
	}
	read := func(to common.Address, a abi.ABI, method string, args ...interface{}) []interface{} {
		t.Helper()
		v, e := readRaw(to, a, method, args...)
		require.Empty(t, e, method)
		return v
	}
	send := func(label string, actor int, to common.Address, a abi.ABI, method string, args []interface{}, value *big.Int, success bool) []byte {
		t.Helper()
		key, err := registryFixtureKey(actor, true)
		require.NoError(t, err)
		pk, err := crypto.ToECDSA(key.Bytes())
		require.NoError(t, err)
		from := crypto.PubkeyToAddress(pk.PublicKey)
		payload, err := a.Pack(method, args...)
		require.NoError(t, err)
		tx := ethtypes.NewTx(&ethtypes.LegacyTx{Nonce: l.app.EVMKeeper.GetNonce(l.snapshot(), from), To: &to, Value: value, Gas: 24000000, GasPrice: big.NewInt(1000000000000), Data: payload})
		signed, err := ethtypes.SignTx(tx, ethtypes.NewEIP155Signer(big.NewInt(990098)), pk)
		require.NoError(t, err)
		var before interface{}
		beforeReads := []map[string]interface{}{}
		if audit != nil {
			readCapture = &beforeReads
			before = audit()
			readCapture = nil
		}
		nativeBefore := l.app.BankKeeper.GetBalance(l.snapshot(), sdk.AccAddress(from[:]), identity.BaseDenom).Amount
		collectionBefore := l.app.BankKeeper.GetBalance(l.snapshot(), sdk.AccAddress(to[:]), identity.BaseDenom).Amount
		supplyBefore := l.app.BankKeeper.GetSupply(l.snapshot(), identity.BaseDenom).Amount
		block, result := l.finalizeSignedEthereum(signed)
		if success {
			require.Empty(t, result.VmError, "%s return=%x", label, result.Ret)
		} else {
			require.NotEmpty(t, result.VmError, label)
			require.Empty(t, result.Logs, label)
		}
		l.commit(block)
		var after interface{}
		afterReads := []map[string]interface{}{}
		if audit != nil {
			readCapture = &afterReads
			after = audit()
			readCapture = nil
			if !success {
				require.Equal(t, before, after, "full failed-state rollback: %s", label)
			}
		}
		require.Equal(t, supplyBefore, l.app.BankKeeper.GetSupply(l.snapshot(), identity.BaseDenom).Amount, "native supply changed")
		require.Equal(t, collectionBefore, l.app.BankKeeper.GetBalance(l.snapshot(), sdk.AccAddress(to[:]), identity.BaseDenom).Amount, "collection paid/received native reserve")
		nativeAfter := l.app.BankKeeper.GetBalance(l.snapshot(), sdk.AccAddress(from[:]), identity.BaseDenom).Amount
		if method == "burn" {
			require.True(t, nativeAfter.LT(nativeBefore), "burn payer must only pay gas, no refund")
			gasFee := sdkmath.NewIntFromBigInt(new(big.Int).Mul(new(big.Int).SetUint64(result.GasUsed), signed.GasPrice()))
			require.Equal(t, gasFee, nativeBefore.Sub(nativeAfter), "burn native change must equal only its actual gas fee")
		}
		if method == "burn" {
			for _, entry := range result.Logs {
				require.Equal(t, to.Hex(), common.HexToAddress(entry.Address).Hex(), "unexpected ERC20 or third-party payout log")
			}
		}
		raw, err := signed.MarshalBinary()
		require.NoError(t, err)
		records = append(records, map[string]interface{}{"label": label, "from": from.Hex(), "to": to.Hex(), "data": hexutil.Encode(payload), "method": method, "hash": signed.Hash().Hex(), "raw_signed_ethereum": hexutil.Encode(raw), "gas_price": "1000000000000", "height": l.app.LastBlockHeight(), "success": success, "error": result.VmError, "gas": result.GasUsed, "logs": result.Logs, "native_events": block.TxResults[0].Events, "app_hash": fmt.Sprintf("%X", block.AppHash), "native_before": nativeBefore.String(), "native_after": nativeAfter.String(), "native_collection_before": collectionBefore.String(), "native_collection_after": l.app.BankKeeper.GetBalance(l.snapshot(), sdk.AccAddress(to[:]), identity.BaseDenom).Amount.String(), "native_supply_before": supplyBefore.String(), "native_supply_after": l.app.BankKeeper.GetSupply(l.snapshot(), identity.BaseDenom).Amount.String(), "before": before, "after": after, "before_reads": beforeReads, "after_reads": afterReads})
		return result.Ret
	}
	collections := []common.Address{}
	for _, is1155 := range []bool{false, true} {
		family, name, create := "721", "DRC721Reserveless", "createDRC721Reserveless"
		if is1155 {
			family, name, create = "1155", "DRC1155Reserveless", "createDRC1155Reserveless"
		}
		asset, err := contracts.CompiledABI(name)
		require.NoError(t, err)
		idSupply, allSupply := "", ""
		for key, m := range asset.Methods {
			if m.Sig == "totalSupply(uint256)" {
				idSupply = key
			}
			if m.Sig == "totalSupply()" {
				allSupply = key
			}
		}
		makeCollection := func(burnable bool) common.Address {
			meta := struct {
				Creator                   common.Address
				Symbol, Name, ContractURI string
				Refundable, Burnable      bool
			}{owner, "BURNLAB", "NO RESERVE NFT", "ipfs://burn-lab", false, burnable}
			ret := send("create-"+family, 3, profile.NFTCenter, center, create, []interface{}{meta}, zero, true)
			values, err := center.Unpack(create, ret)
			require.NoError(t, err)
			return values[0].(common.Address)
		}
		target := makeCollection(true)
		collections = append(collections, target)
		id := big.NewInt(1)
		if is1155 {
			id = big.NewInt(123)
		}
		nativeID, err := nfttypes.FreshExternalTokenID(l.doc.ChainID, 990098, target[:], common.BigToHash(id).Bytes())
		require.NoError(t, err)
		mintArgs := []interface{}{owner, "ipfs://burn-target", zero, common.Address{}}
		if is1155 {
			mintArgs = []interface{}{owner, id, big.NewInt(5), "ipfs://burn-target", zero, common.Address{}}
		}
		send("mint-"+family, 3, target, asset, "mint", mintArgs, zero, true)
		if os.Getenv("MCND_NFT_BURN_REPLAY_ONLY") == "1" {
			require.Less(t, l.app.LastBlockHeight()+1, int64(10))
			audit = func() interface{} {
				native, err := l.app.NativeNFTKeeper.ExportGenesis(l.snapshot())
				require.NoError(t, err)
				encoded, err := json.Marshal(native)
				require.NoError(t, err)
				evm := []interface{}{}
				if is1155 {
					evm = append(evm, read(target, asset, "balanceOf", owner, id)[0], read(target, asset, idSupply, id)[0])
				} else {
					evm = append(evm, read(target, asset, "ownerOf", id)[0], read(target, asset, "balanceOf", owner)[0])
				}
				return map[string]interface{}{"native": string(encoded), "evm": evm}
			}
			burn := []interface{}{id}
			if is1155 {
				burn = append(burn, big.NewInt(1))
			}
			send("preactivation-owner-burn-denied-"+family, 3, target, asset, "burn", burn, zero, false)
			audit = nil
			continue
		}
		initialCollection, err := l.app.NativeNFTKeeper.GetCollectionByDRC(l.snapshot(), target.Hex())
		require.NoError(t, err)
		require.True(t, initialCollection.ReserveLess)
		balances := func() []string {
			if is1155 {
				return []string{read(target, asset, "balanceOf", owner, id)[0].(*big.Int).String(), read(target, asset, "balanceOf", other, id)[0].(*big.Int).String(), read(target, asset, idSupply, id)[0].(*big.Int).String(), read(target, asset, allSupply)[0].(*big.Int).String()}
			}
			return []string{read(target, asset, "balanceOf", owner)[0].(*big.Int).String(), read(target, asset, "balanceOf", other)[0].(*big.Int).String()}
		}
		audit = func() interface{} {
			token, err := l.app.NativeNFTKeeper.GetToken(l.snapshot(), nativeID)
			require.NoError(t, err)
			require.True(t, token.ReserveLess)
			require.True(t, token.Reserve.Amount.IsZero())
			collection, err := l.app.NativeNFTKeeper.GetCollectionByDRC(l.snapshot(), target.Hex())
			require.NoError(t, err)
			activeOwner, err := l.app.NativeNFTKeeper.GetActiveSubTokenCount(l.snapshot(), nativeID, sdk.AccAddress(owner[:]).String())
			require.NoError(t, err)
			activeOther, err := l.app.NativeNFTKeeper.GetActiveSubTokenCount(l.snapshot(), nativeID, sdk.AccAddress(other[:]).String())
			require.NoError(t, err)
			approvals := []interface{}{read(target, asset, "isApprovedForAll", owner, other)[0]}
			if !is1155 {
				v, e := readRaw(target, asset, "getApproved", id)
				if e == "" {
					approvals = append(approvals, v[0])
				} else {
					approvals = append(approvals, e)
				}
			}
			return map[string]interface{}{"native_id": nativeID, "native": token, "collection": collection, "active_owner": activeOwner, "active_other": activeOther, "evm_balances_supply": balances(), "approvals": approvals}
		}
		burnArgs := []interface{}{id}
		if is1155 {
			burnArgs = []interface{}{id, big.NewInt(1)}
		}
		send("outsider-denied-"+family, 4, target, asset, "burn", burnArgs, zero, false)
		send("approve-operator-"+family, 3, target, asset, "setApprovalForAll", []interface{}{other, true}, zero, true)
		if !is1155 {
			send("approve-token-721", 3, target, asset, "approve", []interface{}{other, id}, zero, true)
		}
		send("approved-operator-denied-"+family, 4, target, asset, "burn", burnArgs, zero, false)
		transferMethod := "transferFrom"
		transferArgs := []interface{}{owner, other, id}
		if is1155 {
			transferMethod = "safeTransferFrom"
			transferArgs = []interface{}{owner, other, id, big.NewInt(2), []byte{}}
		}
		send("transfer-"+family, 3, target, asset, transferMethod, transferArgs, zero, true)
		if is1155 {
			send("above-balance-1155", 4, target, asset, "burn", []interface{}{id, big.NewInt(3)}, zero, false)
			send("zero-1155", 4, target, asset, "burn", []interface{}{id, zero}, zero, false)
			send("wrong-id-1155", 4, target, asset, "burn", []interface{}{big.NewInt(999), big.NewInt(1)}, zero, false)
			send("partial-1155", 4, target, asset, "burn", []interface{}{id, big.NewInt(1)}, zero, true)
			require.Equal(t, "4", read(target, asset, idSupply, id)[0].(*big.Int).String())
			send("full-other-1155", 4, target, asset, "burn", []interface{}{id, big.NewInt(1)}, zero, true)
			send("double-burn-other-1155", 4, target, asset, "burn", []interface{}{id, big.NewInt(1)}, zero, false)
			send("remaining-owner-1155", 3, target, asset, "burn", []interface{}{id, big.NewInt(3)}, zero, true)
			require.Zero(t, read(target, asset, idSupply, id)[0].(*big.Int).Sign())
			require.Zero(t, read(target, asset, allSupply)[0].(*big.Int).Sign())
		} else {
			require.Equal(t, common.Address{}, read(target, asset, "getApproved", id)[0].(common.Address), "transfer must clear token approval")
			send("old-owner-denied-721", 3, target, asset, "burn", burnArgs, zero, false)
			send("wrong-id-721", 4, target, asset, "burn", []interface{}{big.NewInt(999)}, zero, false)
			send("new-owner-burn-721", 4, target, asset, "burn", burnArgs, zero, true)
			_, failure := readRaw(target, asset, "ownerOf", id)
			require.NotEmpty(t, failure)
			require.Zero(t, read(target, asset, "balanceOf", owner)[0].(*big.Int).Sign())
			require.Zero(t, read(target, asset, "balanceOf", other)[0].(*big.Int).Sign())
			send("double-burn-721", 4, target, asset, "burn", burnArgs, zero, false)
		}
		token, err := l.app.NativeNFTKeeper.GetToken(l.snapshot(), nativeID)
		require.NoError(t, err)
		require.Equal(t, token.Minted, token.Burnt)
		require.Equal(t, "ipfs://burn-target", token.URI)
		for _, wallet := range []common.Address{owner, other} {
			active, err := l.app.NativeNFTKeeper.GetActiveSubTokenCount(l.snapshot(), nativeID, sdk.AccAddress(wallet[:]).String())
			require.NoError(t, err)
			require.Zero(t, active)
		}
		finalCollection, err := l.app.NativeNFTKeeper.GetCollectionByDRC(l.snapshot(), target.Hex())
		require.NoError(t, err)
		require.Equal(t, initialCollection.Supply, finalCollection.Supply, "lifetime ID count is historical, not circulating supply")
		binding, err := l.app.NativeNFTKeeper.GetExternalNFTBinding(l.snapshot(), nativeID)
		require.NoError(t, err)
		require.Equal(t, target.Bytes(), binding.Contract)

		if is1155 {
			originalID, originalNativeID := id, nativeID
			activeAudit := audit
			audit = nil
			id = big.NewInt(999)
			nativeID, err = nfttypes.FreshExternalTokenID(l.doc.ChainID, 990098, target[:], common.BigToHash(id).Bytes())
			require.NoError(t, err)
			send("late-rollback-mint128-1155", 3, target, asset, "mint", []interface{}{owner, id, big.NewInt(128), "ipfs://large-burn", zero, common.Address{}}, zero, true)
			audit = activeAudit
			send("late-rollback-mint1-1155", 3, target, asset, "mint", []interface{}{owner, id, big.NewInt(1), "ipfs://large-burn", zero, common.Address{}}, zero, true)
			require.Equal(t, "129", read(target, asset, idSupply, id)[0].(*big.Int).String())
			// The original Solidity burn succeeds for 129 units. The mandatory
			// native hook rejects q>128 after EVM writes, exercising real rollback.
			send("late-native-burn129-denied-1155", 3, target, asset, "burn", []interface{}{id, big.NewInt(129)}, zero, false)
			require.Equal(t, "129", read(target, asset, idSupply, id)[0].(*big.Int).String())
			send("large-cleanup-burn128-1155", 3, target, asset, "burn", []interface{}{id, big.NewInt(128)}, zero, true)
			send("large-cleanup-burn1-1155", 3, target, asset, "burn", []interface{}{id, big.NewInt(1)}, zero, true)
			large, err := l.app.NativeNFTKeeper.GetToken(l.snapshot(), nativeID)
			require.NoError(t, err)
			require.Equal(t, uint32(129), large.Minted)
			require.Equal(t, large.Minted, large.Burnt)
			id, nativeID = originalID, originalNativeID
		}
		audit = nil
		noBurn := makeCollection(false)
		send("mint-nonburnable-"+family, 3, noBurn, asset, "mint", mintArgs, zero, true)
		beforeBalances := func() []byte {
			coin, err := l.app.NativeNFTKeeper.ExportGenesis(l.snapshot())
			require.NoError(t, err)
			b, err := json.Marshal(coin)
			require.NoError(t, err)
			return b
		}()
		audit = func() interface{} {
			exported, err := l.app.NativeNFTKeeper.ExportGenesis(l.snapshot())
			require.NoError(t, err)
			b, err := json.Marshal(exported)
			require.NoError(t, err)
			evm := []interface{}{}
			if is1155 {
				evm = append(evm, read(noBurn, asset, "balanceOf", owner, id)[0], read(noBurn, asset, idSupply, id)[0], read(noBurn, asset, allSupply)[0])
			} else {
				evm = append(evm, read(noBurn, asset, "ownerOf", id)[0], read(noBurn, asset, "balanceOf", owner)[0])
			}
			nID, err := nfttypes.FreshExternalTokenID(l.doc.ChainID, 990098, noBurn[:], common.BigToHash(id).Bytes())
			require.NoError(t, err)
			nToken, err := l.app.NativeNFTKeeper.GetToken(l.snapshot(), nID)
			require.NoError(t, err)
			return map[string]interface{}{"native_id": nID, "native": nToken, "native_export": string(b), "evm": evm}
		}
		send("nonburnable-denied-"+family, 3, noBurn, asset, "burn", burnArgs, zero, false)
		audit = nil
		afterGenesis, err := l.app.NativeNFTKeeper.ExportGenesis(l.snapshot())
		require.NoError(t, err)
		afterBytes, err := json.Marshal(afterGenesis)
		require.NoError(t, err)
		require.Equal(t, beforeBalances, afterBytes)
		if is1155 {
			require.Equal(t, "5", read(noBurn, asset, "balanceOf", owner, id)[0].(*big.Int).String())
			require.Equal(t, "5", read(noBurn, asset, idSupply, id)[0].(*big.Int).String())
		} else {
			require.Equal(t, owner, read(noBurn, asset, "ownerOf", id)[0].(common.Address))
		}
	}
	state, err := l.app.ModuleManager.ExportGenesisForModules(l.snapshot(), l.app.AppCodec(), nil)
	require.NoError(t, err)
	checkpointState, err := json.Marshal(state)
	require.NoError(t, err)
	checkpointBytes, err := json.Marshal(nftBurnRestartCheckpoint{Height: l.app.LastBlockHeight(), AppHash: fmt.Sprintf("%X", l.app.LastCommitID().Hash), State: checkpointState})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "nft-burn-restart.json"), checkpointBytes, 0600))
	report := map[string]interface{}{"status": "PASS_SIGNED_APP_RESERVELESS_NFT_BURN_NO_REFUND", "chain_id": l.doc.ChainID, "evm_chain_id": 990098, "collections": collections, "transactions": records, "scope": "Signed SDK App finalize/commit only; not four running validators", "mainnet_modified": false, "fixture_path": dir}
	raw, err := json.MarshalIndent(report, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "nft-burn-report.json"), raw, 0600))
	if out := os.Getenv("MCND_NFT_BURN_LAB_REPORT"); out != "" {
		require.NoError(t, os.WriteFile(out, raw, 0600))
	}
}

func openNFTBurnLab(t *testing.T, dir, phase string, upgradeGovernance bool) (nativeHistoricalLifecycle, ownedapp.WithdrawalProfile) {
	t.Helper()
	doc, err := cmttypes.GenesisDocFromFile(filepath.Join(dir, "genesis.json"))
	require.NoError(t, err)
	require.Equal(t, int64(1), doc.InitialHeight)
	require.Equal(t, "mintcandy_990098-1", doc.ChainID)
	doc.ConsensusParams.Block.MaxGas = 24_000_000
	var state ownedapp.GenesisState
	require.NoError(t, json.Unmarshal(doc.AppState, &state))
	var profile ownedapp.WithdrawalProfile
	require.NoError(t, json.Unmarshal(state[ownedapp.WithdrawalGenesisKey], &profile))
	require.True(t, profile.EnableNFTDelegation)
	require.True(t, profile.EnableNativeFeeRewards)
	var expected nativeHistoricalExpectations
	readNativeHistoricalJSON(t, filepath.Join(dir, "expectations.json"), &expected)
	require.Len(t, expected.Validators, 4)
	for _, validator := range expected.Validators {
		require.Equal(t, int64(10000), validator.Initial)
	}
	database, err := dbm.NewDB("nft-burn-lab", dbm.GoLevelDBBackend, dir)
	require.NoError(t, err)
	app := ownedapp.NewApp(log.NewNopLogger(), database, true, appOptions{flags.FlagHome: filepath.Join(dir, "home"),
		flags.FlagChainID: doc.ChainID, srvflags.EVMChainID: uint64(990098)})
	t.Cleanup(func() { require.NoError(t, app.Close()) })
	if upgradeGovernance {
		profile.EnableNativeGovernance = true
		profile.EnableNativeUpgradeGovernance = true
		state[ownedapp.WithdrawalGenesisKey], err = json.Marshal(profile)
		require.NoError(t, err)
		configureNativeRegistrationGovernance(t, isolatedBackendEnv{app: app}, state)
		doc.AppState, err = json.Marshal(state)
		require.NoError(t, err)
	}
	var coins cointypes.GenesisState
	require.NoError(t, app.AppCodec().UnmarshalJSON(state[cointypes.ModuleName], &coins))
	require.Empty(t, coins.Coins)
	var nft nfttypes.GenesisState
	require.NoError(t, app.AppCodec().UnmarshalJSON(state[nfttypes.ModuleName], &nft))
	require.Len(t, nft.Collections, 1)
	require.Equal(t, profile.PositionVault.Hex(), nft.Collections[0].AddressDRC)
	require.Empty(t, nft.Collections[0].Tokens)
	require.Empty(t, nft.ExternalBindings)
	require.Empty(t, nft.IsolatedPositions)
	require.Len(t, nft.IsolatedVaults, 1)
	l := nativeHistoricalLifecycle{t: t, app: app, doc: doc, expect: expected, target: expected.Validators[2]}
	if phase == "run" {
		params := doc.ConsensusParams.ToProto()
		init, err := app.InitChain(&abci.RequestInitChain{ChainId: doc.ChainID, InitialHeight: 1, Time: doc.GenesisTime,
			ConsensusParams: &params, AppStateBytes: doc.AppState})
		require.NoError(t, err)
		validators, err := cmttypes.PB2TM.ValidatorUpdates(init.Validators)
		require.NoError(t, err)
		require.Len(t, validators, 4)
		l.set = cmttypes.NewValidatorSet(validators)
		l.commit(l.finalize(nil, nil))
	} else {
		require.Equal(t, "restart", phase)
	}
	return l, profile
}

type nftBurnRestartCheckpoint struct {
	Height  int64           `json:"height"`
	AppHash string          `json:"app_hash"`
	State   json.RawMessage `json:"state"`
}
