//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"bytes"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkversion "github.com/cosmos/cosmos-sdk/version"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/maxwell2010/go-smart-node/network/identity"
	"io"
	"math/big"
	"sort"
)

// TEST ONLY. Optional migration consent is isolated genesis configuration.
const bridgeLabKey byte = 0xf3
const bridgeLabChain = "mintcandy_990098-1"

//go:embed native_bridge_lab_runtime.json
var bridgeLabArtifacts []byte

type bridgeLabConfig struct {
	Token         common.Address `json:"token"`
	Controller    common.Address `json:"controller"`
	Verifier      common.Address `json:"verifier"`
	Admin         common.Address `json:"admin"`
	Vault         common.Address `json:"vault"`
	ExternalToken common.Address `json:"external_token"`
	Domain        common.Hash    `json:"domain"`
}

func bridgeLabParse(raw []byte) (p bridgeLabConfig, err error) {
	if len(raw) == 0 || len(raw) > 4096 {
		return p, errors.New("invalid bridge lab profile size")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&p); err != nil {
		return
	}
	if decoder.Decode(new(json.RawMessage)) != io.EOF {
		err = errors.New("bridge profile trailing data")
		return
	}
	if p.Token == (common.Address{}) || p.Controller == (common.Address{}) || p.Verifier == (common.Address{}) || p.Admin == (common.Address{}) || p.Vault == (common.Address{}) || p.ExternalToken == (common.Address{}) || p.Domain == (common.Hash{}) {
		err = errors.New("empty bridge lab pin")
		return
	}
	for _, banned := range []common.Address{common.HexToAddress("0x16c1e12e5f0f338e9521082fd671559845406b96"), common.HexToAddress("0xdf85fb0ae97e5a753a732a8eb0c6180282e274ac"), common.HexToAddress("0xb79ed21615305a276ec32ce1caa27bc2f0012a40"), common.HexToAddress("0x40900a48273644768c09183e00e43528c17a29f6")} {
		if p.Token == banned || p.Controller == banned || p.Verifier == banned || p.Admin == banned {
			err = errors.New("production address forbidden in local bridge roles")
			return
		}
	}
	if p.Token == p.Controller || p.Token == p.Verifier || p.Controller == p.Verifier || p.Admin == p.Controller || p.Admin == p.Verifier || p.Admin == p.Token {
		err = errors.New("overlapping bridge lab roles")
	}
	return
}
func validateNativeBridgeLabEnvelope(chain string, state GenesisState) error {
	if state["kind"] != nil || state["not_genesis"] != nil {
		return errors.New("audit envelopes are not runnable genesis")
	}

	if state["native_bridge_lab"] == nil {
		if state[cusdtMigrationGenesisKey] != nil {
			return errors.New("migration requires bridge envelope")
		}
		return nil
	}
	if chain != bridgeLabChain || identity.ProfileChainID != bridgeLabChain || state[WithdrawalGenesisKey] == nil {
		return errors.New("bridge lab requires exact isolated testnet withdrawal genesis")
	}
	if state[cusdtMigrationGenesisKey] != nil {
		if _, e := parseCUSDTMigration(state[cusdtMigrationGenesisKey]); e != nil {
			return e
		}
	}
	if _, err := bridgeLabParse(state["native_bridge_lab"]); err != nil {
		return err
	}
	if state[bscProofGenesisKey] == nil {
		return errors.New("genuine BSC proof policy required for proof lab profile")
	}
	_, _, err := bscProofPolicy(state[bscProofGenesisKey])
	return err
}
func bridgeLabContract(name string) (abi.ABI, []byte, error) {
	artifacts := bridgeLabArtifacts
	if pending, ok := nativePendingArtifact(name); ok {
		artifacts = pending
	}
	var doc struct {
		Contracts map[string]struct {
			ABI json.RawMessage `json:"abi"`
			EVM struct {
				Runtime struct {
					Object string `json:"object"`
				} `json:"deployedBytecode"`
			} `json:"evm"`
		} `json:"contracts"`
	}
	if err := json.Unmarshal(artifacts, &doc); err != nil {
		return abi.ABI{}, nil, err
	}
	c, ok := doc.Contracts[name]
	if !ok {
		return abi.ABI{}, nil, errors.New("missing lab artifact")
	}
	if c.EVM.Runtime.Object == "" {
		return abi.ABI{}, nil, errors.New("empty lab runtime")
	}
	a, err := abi.JSON(bytes.NewReader(c.ABI))
	if err != nil {
		return a, nil, err
	}
	code, err := hex.DecodeString(c.EVM.Runtime.Object)
	return a, code, err
}
func (c *withdrawalController) bridgeLabAuthenticate(ctx sdk.Context, p bridgeLabConfig, genesis bool) error {
	r := c.customCollateral
	if r == nil {
		return errors.New("bridge requires registry")
	}
	if err := r.authenticateRoles(ctx); err != nil {
		return err
	}
	if ctx.ChainID() != bridgeLabChain || identity.ProfileChainID != bridgeLabChain || r == nil || !c.profile.EnableNativeConsensus {
		return errors.New("bridge lab profile outside isolated testnet")
	}
	controllerName := "NativeLabCUSDTController"
	migration, on, err := c.cusdtMigrationAt(ctx)
	if err != nil {
		return err
	}
	if on {
		controllerName = "MigratedCUSDTController"
		if isZeroMode(migration.Mode) {
			controllerName = nativePendingControllerName("ZeroSupplyController")
		}
	}
	for _, role := range []struct {
		name string
		addr common.Address
	}{{controllerName, p.Controller}, {"NativeLabBSCProofVerifier", p.Verifier}} {
		_, code, err := bridgeLabContract(role.name)
		if err != nil || !r.exactCode(ctx, role.addr, code) {
			return errors.New("bridge lab code pin mismatch")
		}
	}
	for _, system := range []common.Address{c.profile.Registry, c.profile.Gateway, c.profile.Library, c.profile.NFTCenter, c.profile.PositionVault, c.profile.MasterValidator, c.profile.WrappedDEL, c.profile.TokenCenter, c.profile.CurveConverter, c.profile.NativePool.Address} {
		if system != (common.Address{}) && (system == p.Token || system == p.Controller || system == p.Verifier || system == p.Admin) {
			return errors.New("bridge lab overlaps system role")
		}
	}
	if len(r.evm.GetCode(ctx, r.evm.GetCodeHash(ctx, p.Admin))) != 0 {
		return errors.New("bridge reserved bootstrap address must be EOA")
	}
	if !genesis && !bytes.Equal(ctx.KVStore(r.store).Get(reservelessMembershipKey(p.Token)), []byte{1}) {
		return errors.New("bridge token membership missing")
	}
	expected := []common.Hash{customAddressWord(p.Token), customAddressWord(p.Verifier), p.Domain, customAddressWord(p.Vault), customAddressWord(p.ExternalToken)}
	for i, want := range expected {
		if r.evm.GetState(ctx, p.Controller, common.BigToHash(big.NewInt(int64(i)))) != want {
			return errors.New("bridge lab controller storage pin mismatch")
		}
	}
	if r.evm.GetState(ctx, p.Verifier, common.Hash{}) != customAddressWord(p.Admin) {
		return errors.New("bridge reserved bootstrap storage pin mismatch")
	}
	beacon, err := r.authenticateReservelessFamily(ctx)
	if err != nil {
		return err
	}
	if err = r.authenticateReservelessProxy(ctx, p.Token, beacon); err != nil {
		return err
	}
	var flags common.Hash
	flags[30], flags[31] = 1, 1
	cap := new(big.Int).Exp(big.NewInt(10), big.NewInt(25), nil)
	expectedOwner, err := c.migrationExpectedOwner(ctx, p)
	if err != nil {
		return err
	}
	if r.evm.GetState(ctx, p.Token, customOwnableSlot) != customAddressWord(expectedOwner) || r.evm.GetState(ctx, p.Token, reservelessFlagsSlot) != flags || r.evm.GetState(ctx, p.Token, reservelessCapSlot).Big().Cmp(cap) != 0 || !r.storageStringEquals(ctx, p.Token, customSlotOffset(customERC20Slot, 3), "CUSDT") || !r.storageStringEquals(ctx, p.Token, customSlotOffset(customERC20Slot, 4), "cusdt") {
		return errors.New("bridge lab original CUSDT terms mismatch")
	}
	if on && migration.Mode == zeroProfileMode {
		fixed := profileStaticSlots(beacon, expectedOwner)
		for _, k := range profileSortedKeys(fixed) {
			if r.evm.GetState(ctx, p.Token, k) != fixed[k] {
				return errors.New("profile V2 original static terms mismatch")
			}
		}
	}
	supply := r.evm.GetState(ctx, p.Token, customSlotOffset(customERC20Slot, 2)).Big()
	escrow := r.evm.GetState(ctx, p.Controller, common.BigToHash(big.NewInt(6))).Big()
	if supply.Cmp(cap) > 0 || reservelessBalance(r, ctx, p.Token, p.Controller).Cmp(escrow) < 0 {
		return errors.New("bridge lab supply or escrow invariant")
	}
	if on && !c.migrationApplied(ctx, migration) {
		S, _ := new(big.Int).SetString(migration.SupplyAtoms, 10)
		if (!isZeroMode(migration.Mode) && supply.Cmp(S) != 0) || (isZeroMode(migration.Mode) && supply.Cmp(S) > 0) {
			return errors.New("migration supply fence")
		}
	}
	if genesis && !on && (supply.Sign() != 0 || escrow.Sign() != 0 || r.evm.GetState(ctx, p.Controller, common.BigToHash(big.NewInt(5))) != (common.Hash{})) {
		return errors.New("bridge lab must begin empty")
	}
	if genesis {
		controllerSlots := map[common.Hash]common.Hash{}
		for i, want := range expected {
			controllerSlots[common.BigToHash(big.NewInt(int64(i)))] = want
		}
		verifierSlots := map[common.Hash]common.Hash{common.Hash{}: customAddressWord(p.Admin)}
		short := func(text string) common.Hash {
			var w common.Hash
			copy(w[:], []byte(text))
			w[31] = byte(len(text) * 2)
			return w
		}
		eip := common.HexToHash("0xa16a46d94261c7517cc8ff89f61c0ce93598e3c849801011dee649a6a557d100")
		tokenSlots := map[common.Hash]common.Hash{
			customBeaconSlot: customAddressWord(beacon), customOwnableSlot: customAddressWord(p.Controller), reservelessFlagsSlot: flags, reservelessCapSlot: common.BigToHash(cap),
			customSlotOffset(customERC20Slot, 3): short("CUSDT"), customSlotOffset(customERC20Slot, 4): short("cusdt"),
			customSlotOffset(eip, 2): short("CUSDT"), customSlotOffset(eip, 3): short("1"),
			common.HexToHash("0xf0c57e16840df040f15088dc2f81fe391c3923bec73e23a9662efc9c229c6a00"): common.BigToHash(big.NewInt(1)),
			customSlotOffset(reservelessFlagsSlot, 1):                                              short("bridge-lab"),
		}
		for _, entry := range []struct {
			addr  common.Address
			slots map[common.Hash]common.Hash
		}{{p.Controller, controllerSlots}, {p.Verifier, verifierSlots}, {p.Token, tokenSlots}} {
			if on && entry.addr == p.Token {
				continue
			}
			if err := bridgeLabCheckGenesisStorage(entry.slots, func(cb func(common.Hash, common.Hash) bool) { r.evm.ForEachStorage(ctx, entry.addr, cb) }); err != nil {
				return err
			}
			keys := make([]common.Hash, 0, len(entry.slots))
			for key := range entry.slots {
				keys = append(keys, key)
			}
			sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
			for _, key := range keys {
				if r.evm.GetState(ctx, entry.addr, key) != entry.slots[key] {
					return errors.New("bridge lab genesis required slot mismatch")
				}
			}
		}
	}

	return nil
}
func initNativeBridgeLab(ctx sdk.Context, c *withdrawalController, state GenesisState) error {
	raw := state["native_bridge_lab"]
	if raw == nil {
		return nil
	}
	p, err := bridgeLabParse(raw)
	if err != nil {
		return err
	}
	if err = c.initCUSDTMigration(ctx, state, p); err != nil {
		return err
	}
	if err = c.bridgeLabAuthenticate(ctx, p, true); err != nil {
		return err
	}
	store := ctx.KVStore(c.customCollateral.store)
	if store.Has([]byte{bridgeLabKey}) {
		return errors.New("bridge lab profile already installed")
	}
	if old := store.Get(symbolKey("cusdt")); len(old) != 0 && !bytes.Equal(old, p.Token.Bytes()) {
		return errors.New("CUSDT ticker already registered to a different token")
	}
	store.Set(symbolKey("cusdt"), p.Token.Bytes())
	store.Set(publicTokenNameKey("CUSDT"), []byte{1})
	encoded, _ := json.Marshal(p)
	store.Set([]byte{bridgeLabKey}, encoded)
	store.Set(reservelessMembershipKey(p.Token), []byte{1})
	if state[bscProofGenesisKey] == nil {
		return errors.New("genuine BSC proof policy required")
	}
	return c.initBSCProofLab(ctx, state)
}
func bridgeLabEvent(addr common.Address, name string, topics []common.Hash, amount *big.Int) *ethtypes.Log {
	return &ethtypes.Log{Address: addr, Topics: append([]common.Hash{crypto.Keccak256Hash([]byte(name))}, topics...), Data: common.BigToHash(amount).Bytes()}
}
func (c *withdrawalController) admitNativeBridgeLab(ctx sdk.Context, sender common.Address, msg core.Message, receipt *ethtypes.Receipt) (bool, error) {
	r := c.customCollateral
	if r == nil {
		return false, nil
	}
	raw := ctx.KVStore(r.store).Get([]byte{bridgeLabKey})
	if raw == nil {
		return false, nil
	}
	p, err := bridgeLabParse(raw)
	if err != nil {
		return true, err
	}
	migration, on, migrationErr := c.cusdtMigrationAt(ctx)
	if migrationErr != nil {
		return true, migrationErr
	}
	if handled, e := c.admitProfilePermit(ctx, sender, msg, receipt); handled {
		return true, e
	}
	_ = migration
	applied := c.migrationApplied(ctx, migration)
	if on && !applied && msg.To != nil && *msg.To == p.Token && len(msg.Data) >= 4 {
		for _, sig := range []string{"mint(address,uint256)", "burn(uint256)", "burnFrom(address,uint256)", "transferOwnership(address)", "renounceOwnership()"} {
			if isZeroMode(migration.Mode) && (sig == "burn(uint256)" || sig == "burnFrom(address,uint256)") {
				continue
			}
			if bytes.Equal(msg.Data[:4], crypto.Keccak256([]byte(sig))[:4]) {
				return true, errors.New("CUSDT migration supply and authority fence")
			}
		}
	}
	if on && !applied && msg.To != nil && *msg.To == p.Controller && !(isZeroMode(migration.Mode) && len(msg.Data) == 68 && bytes.Equal(msg.Data[:4], crypto.Keccak256([]byte("activateZeroSupply(bytes32,bytes32)"))[:4])) {
		return true, errors.New("CUSDT bridge not migrated")
	}
	if msg.From == p.Controller || msg.From == p.Verifier {
		return true, errors.New("bridge contracts cannot be root transaction signers")
	}
	if msg.To == nil || (*msg.To != p.Controller && *msg.To != p.Verifier) {
		return false, nil
	}
	maxData := 512
	if *msg.To == p.Verifier {
		maxData = 131072 + 68 // exact one-bytes ABI envelope; other routes remain 512.
	}
	if sender != msg.From || sender == (common.Address{}) || msg.Value == nil || msg.Value.Sign() != 0 || len(msg.Data) < 4 || len(msg.Data) > maxData || len(msg.SetCodeAuthorizations) != 0 || receipt == nil || receipt.Status != 1 || len(receipt.Logs) > 3 {
		return true, errors.New("bridge lab requires bounded authenticated zero-value call")
	}
	if err = c.bridgeLabAuthenticate(ctx, p, false); err != nil {
		return true, err
	}
	name := "NativeLabCUSDTController"
	if on {
		name = "MigratedCUSDTController"
		if isZeroMode(migration.Mode) {
			name = nativePendingControllerName("ZeroSupplyController")
		}
	}
	if *msg.To == p.Verifier {
		name = "NativeLabBSCProofVerifier"
	}
	a, _, err := bridgeLabContract(name)
	if err != nil {
		return true, err
	}
	method, err := a.MethodById(msg.Data[:4])
	if err != nil {
		return true, err
	}
	args, err := canonicalReservelessArgs(*method, msg.Data)
	if err != nil {
		return true, err
	}
	if name == "NativeLabBSCProofVerifier" {
		if method.Sig != "submitProof(bytes)" || len(args) != 1 {
			return true, errors.New("only permissionless bounded proof submission is allowed")
		}
		proof, ok := args[0].([]byte)
		if !ok || len(proof) == 0 || len(proof) > 131072 {
			return true, errors.New("invalid BSC proof payload")
		}
		expected := []*ethtypes.Log{{Address: p.Verifier, Topics: []common.Hash{crypto.Keccak256Hash([]byte("ProofSubmitted(bytes32)")), crypto.Keccak256Hash(proof)}}}
		if !equalReservelessLogs(receipt.Logs, expected) {
			return true, errors.New("BSC proof marker differs from authenticated payload")
		}
		_, err := c.VerifyAndAcceptBSCProofLab(ctx, p, proof)
		return true, err
	}
	if method.Sig == "activateZeroSupply(bytes32,bytes32)" {
		return true, c.applyZeroCUSDTMigration(ctx, sender, msg, receipt, p, migration)
	}
	if handled, e := c.admitNativePendingCancel(ctx, sender, p, *method, args, receipt); handled {
		return true, e
	}
	var id common.Hash
	var amount *big.Int
	var owner, recipient common.Address
	var expected []*ethtypes.Log
	switch method.Sig {
	case "credit(bytes32,address,uint256)":
		id = common.Hash(args[0].([32]byte))
		recipient = args[1].(common.Address)
		amount = args[2].(*big.Int)
		expected = []*ethtypes.Log{reservelessLog(p.Token, "Transfer", common.Address{}, recipient, amount), bridgeLabEvent(p.Controller, "Credited(bytes32,address,uint256)", []common.Hash{id, customAddressWord(recipient)}, amount)}
		key := crypto.Keccak256Hash(id.Bytes(), common.BigToHash(big.NewInt(7)).Bytes())
		if r.evm.GetState(ctx, p.Controller, key) != common.BigToHash(big.NewInt(1)) {
			return true, errors.New("bridge replay state mismatch")
		}
	case "request(uint256,address)":
		amount = args[0].(*big.Int)
		recipient = args[1].(common.Address)
		owner = sender
		nonce := r.evm.GetState(ctx, p.Controller, common.BigToHash(big.NewInt(5)))
		id = crypto.Keccak256Hash(p.Domain.Bytes(), customAddressWord(p.Controller).Bytes(), nonce.Bytes())
		expected = []*ethtypes.Log{reservelessLog(p.Token, "Transfer", owner, p.Controller, amount), bridgeLabEvent(p.Controller, "Requested(bytes32,address,address,uint256)", []common.Hash{id, customAddressWord(owner), customAddressWord(recipient)}, amount)}
	case "finalize(bytes32)", "refund(bytes32)":
		id = common.Hash(args[0].([32]byte))
		base := crypto.Keccak256Hash(id.Bytes(), common.BigToHash(big.NewInt(8)).Bytes())
		owner = common.BytesToAddress(r.evm.GetState(ctx, p.Controller, base).Bytes())
		amount = r.evm.GetState(ctx, p.Controller, customSlotOffset(base, 2)).Big()
		status := r.evm.GetState(ctx, p.Controller, customSlotOffset(base, 3))
		if method.Name == "finalize" {
			if status != common.BigToHash(big.NewInt(2)) {
				return true, errors.New("bridge burn status mismatch")
			}
			expected = []*ethtypes.Log{reservelessLog(p.Token, "Transfer", p.Controller, common.Address{}, amount), bridgeLabEvent(p.Controller, "Burned(bytes32,uint256)", []common.Hash{id}, amount)}
		} else {
			if status != common.BigToHash(big.NewInt(3)) {
				return true, errors.New("bridge refund status mismatch")
			}
			expected = []*ethtypes.Log{reservelessLog(p.Token, "Transfer", p.Controller, owner, amount), bridgeLabEvent(p.Controller, "Refunded(bytes32,uint256)", []common.Hash{id}, amount)}
		}
	default:
		return true, errors.New("unsupported bridge lab selector")
	}
	if amount == nil || amount.Sign() <= 0 || !equalReservelessLogs(receipt.Logs, expected) {
		return true, errors.New("bridge lab receipt differs from exact token/controller operation")
	}
	if method.Name == "request" {
		if err := c.commitNativeBridgeEscrow(ctx, p, id, recipient, amount); err != nil {
			return true, err
		}
	}
	return true, nil
}

func (c *withdrawalController) verifyNativeBridgeLabRestored(ctx sdk.Context) error {
	if c.customCollateral == nil {
		return nil
	}
	raw := ctx.KVStore(c.customCollateral.store).Get([]byte{bridgeLabKey})
	if raw == nil {
		return nil
	}
	p, err := bridgeLabParse(raw)
	if err != nil {
		return err
	}
	encoded, _ := json.Marshal(p)
	if !bytes.Equal(encoded, raw) {
		return errors.New("noncanonical bridge profile")
	}
	if err := c.bridgeLabAuthenticate(ctx, p, false); err != nil {
		return err
	}
	return c.verifyBSCProofLabRestored(ctx)
}

func bridgeLabCheckGenesisStorage(expected map[common.Hash]common.Hash, each func(func(common.Hash, common.Hash) bool)) error {
	invalid := false
	each(func(key, value common.Hash) bool {
		want, ok := expected[key]
		if !ok || value != want {
			invalid = true
			return false
		}
		return true
	})
	if invalid {
		return errors.New("bridge lab genesis has unexpected storage or seeded balances/replay/claims")
	}
	return nil
}

func init() {
	sdkversion.Name = "MintCandy-Bridge-Proofs-Lab"
	sdkversion.AppName = "mcnd-bridge-lab"
	sdkversion.Version = "1.2.4-bridge-proofs-lab"
}
