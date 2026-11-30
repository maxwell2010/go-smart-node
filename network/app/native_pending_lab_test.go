//go:build mintcandy_pending_lab && mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"bytes"
	"encoding/json"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

func TestNativePendingTypedCommitment(t *testing.T) {
	p := labValidConfig()
	id := common.HexToHash("0x2345")
	recipient := common.HexToAddress("0x1007")
	amount := big.NewInt(40)
	store := bridgeCommitMap{}
	if err := writeNativePendingCancel(store, p, id, recipient, amount); err == nil || len(store) != 0 {
		t.Fatal("intent without escrow accepted")
	}
	if err := writeNativeBridgeEscrow(store, p, id, recipient, amount); err != nil {
		t.Fatal(err)
	}
	redeem := append([]byte(nil), store.Get(nativeBridgeEscrowKey(p, id))...)
	if err := writeNativePendingCancel(store, p, id, recipient, big.NewInt(41)); err == nil || len(store) != 1 {
		t.Fatal("mismatched amount accepted")
	}
	if err := writeNativePendingCancel(store, p, id, recipient, amount); err != nil {
		t.Fatal(err)
	}
	key := nativePendingCancelKey(p, id)
	if len(key) != 86 || key[0] != 0xf4 || key[53] != 2 || bytes.Equal(key, nativeBridgeEscrowKey(p, id)) {
		t.Fatal("cancel/redeem purpose collision")
	}
	digest, err := nativePendingCancelDigest(p, id, recipient, amount)
	// Independent ethers 6 AbiCoder standard ABI vector, not packed encoding.
	if digest != common.HexToHash("0x499f816bbe6a743cffae3a396c8453f6bc2ceabced51738243654cc7aea10867") {
		t.Fatal("independent cancel vector differs", digest)
	}
	if err != nil || !bytes.Equal(store.Get(key), digest.Bytes()) || bytes.Equal(digest.Bytes(), redeem) {
		t.Fatal("cancel digest binding", err)
	}
	if !bytes.Equal(store.Get(nativeBridgeEscrowKey(p, id)), redeem) {
		t.Fatal("cancel overwrote redeem")
	}
	if err := writeNativePendingCancel(store, p, id, recipient, amount); err == nil || len(store) != 2 {
		t.Fatal("duplicate cancel accepted")
	}
	changed := p
	changed.Domain = common.HexToHash("0xbad")
	if err := writeNativePendingCancel(store, changed, id, recipient, amount); err == nil || len(store) != 2 {
		t.Fatal("foreign domain cancel accepted")
	}
	for _, a := range []*big.Int{nil, big.NewInt(0), big.NewInt(-1), new(big.Int).Lsh(big.NewInt(1), 256)} {
		if _, err := nativePendingCancelDigest(p, id, recipient, a); err == nil {
			t.Fatal("invalid cancel amount accepted")
		}
	}
}

func TestNativePendingTerminalIntentBindings(t *testing.T) {
	p := labValidConfig()
	id := common.HexToHash("0x2345")
	recipient := common.HexToAddress("0x1007")
	claim := nativePendingClaim{owner: common.HexToAddress("0x1008"), recipient: recipient, amount: big.NewInt(40), status: common.BigToHash(big.NewInt(1))}
	out := BSCProofLabAcceptance{Kind: "paid", ClaimID: id, Recipient: recipient, Amount: big.NewInt(40)}
	store := bridgeCommitMap{}
	if err := validateNativePendingTerminalCommitments(store, p, out, claim); err == nil {
		t.Fatal("paid without escrow commitment accepted")
	}
	if err := writeNativeBridgeEscrow(store, p, id, recipient, claim.amount); err != nil {
		t.Fatal(err)
	}
	if err := validateNativePendingTerminalCommitments(store, p, out, claim); err != nil {
		t.Fatal("paid requires no cancel intent", err)
	}
	out.Kind = "cancelled"
	if err := validateNativePendingTerminalCommitments(store, p, out, claim); err == nil {
		t.Fatal("cancelled without original owner intent accepted")
	}
	claim.cancel = common.BigToHash(big.NewInt(1))
	if err := validateNativePendingTerminalCommitments(store, p, out, claim); err == nil {
		t.Fatal("cancelled without intent commitment accepted")
	}
	if err := writeNativePendingCancel(store, p, id, recipient, claim.amount); err != nil {
		t.Fatal(err)
	}
	if err := validateNativePendingTerminalCommitments(store, p, out, claim); err != nil {
		t.Fatal(err)
	}
	bad := out
	bad.Recipient = common.HexToAddress("0x9999")
	if err := validateNativePendingTerminalCommitments(store, p, bad, claim); err == nil {
		t.Fatal("changed recipient accepted")
	}
	bad = out
	bad.Amount = big.NewInt(41)
	if err := validateNativePendingTerminalCommitments(store, p, bad, claim); err == nil {
		t.Fatal("changed amount accepted")
	}
	out.Kind = "paid"
	if err := validateNativePendingTerminalCommitments(store, p, out, claim); err != nil {
		t.Fatal("paid race blocked merely by intent", err)
	}
	claim.status = common.BigToHash(big.NewInt(3))
	if err := validateNativePendingTerminalCommitments(store, p, out, claim); err == nil {
		t.Fatal("paid accepted after refund")
	}
}

func TestNativePendingOwnerAndTerminalValidation(t *testing.T) {
	id := common.HexToHash("0x2345")
	owner := common.HexToAddress("0x1008")
	claim := nativePendingClaim{owner: owner, recipient: common.HexToAddress("0x1007"), amount: big.NewInt(40), status: common.BigToHash(big.NewInt(1)), cancel: common.BigToHash(big.NewInt(1))}
	if err := validateNativePendingClaim(claim, id, owner, true); err != nil {
		t.Fatal(err)
	}
	if err := validateNativePendingClaim(claim, id, common.HexToAddress("0x9999"), true); err == nil {
		t.Fatal("outsider cancelled")
	}
	for _, status := range []int64{0, 2, 3, 4} {
		wrong := claim
		wrong.status = common.BigToHash(big.NewInt(status))
		if err := validateNativePendingClaim(wrong, id, owner, true); err == nil {
			t.Fatal("nonpending accepted", status)
		}
	}
	without := claim
	without.cancel = common.Hash{}
	if err := validateNativePendingClaim(without, id, common.Address{}, true); err == nil {
		t.Fatal("cancelled without intent")
	}
	if err := validateNativePendingClaim(without, id, common.Address{}, false); err != nil {
		t.Fatal("paid must not require cancellation", err)
	}
	if err := validateNativePendingClaim(claim, common.Hash{}, owner, true); err == nil {
		t.Fatal("zero id accepted")
	}
}

func TestNativePendingRuntimeABIAndStorage(t *testing.T) {
	if nativePendingControllerName("ZeroSupplyController") != "PendingCUSDTController" || nativePendingControllerName("MigratedCUSDTController") != "MigratedCUSDTController" {
		t.Fatal("runtime selection widened")
	}
	a, code, err := bridgeLabContract("PendingCUSDTController")
	if err != nil || len(code) == 0 {
		t.Fatal("missing pending runtime", err)
	}
	if method, ok := a.Methods["requestCancel"]; !ok || method.Sig != "requestCancel(bytes32)" {
		t.Fatal("cancel ABI")
	}
	event := a.Events["CancellationRequested"]
	if event.ID != crypto.Keccak256Hash([]byte("CancellationRequested(bytes32,address,address,uint256)")) || len(event.Inputs) != 4 || !event.Inputs[0].Indexed || !event.Inputs[1].Indexed || !event.Inputs[2].Indexed || event.Inputs[3].Indexed {
		t.Fatal("cancel event shape")
	}
	var doc struct {
		Contracts map[string]struct {
			StorageLayout struct {
				Storage []struct {
					Label string `json:"label"`
					Slot  string `json:"slot"`
				} `json:"storage"`
			} `json:"storageLayout"`
		} `json:"contracts"`
	}
	if err := json.Unmarshal(nativePendingArtifacts, &doc); err != nil {
		t.Fatal(err)
	}
	layout := doc.Contracts["PendingCUSDTController"].StorageLayout.Storage
	want := []string{"token", "verifier", "domain", "vault", "externalToken", "nonce", "escrow", "credited", "claims", "entered", "cancellationRequested"}
	if len(layout) != len(want) {
		t.Fatal("layout length")
	}
	for i, name := range want {
		if layout[i].Label != name || layout[i].Slot != big.NewInt(int64(i)).String() {
			t.Fatal("storage moved", i, layout[i])
		}
	}
	_, old, err := bridgeLabContract("ZeroSupplyController")
	if err != nil || bytes.Equal(old, code) {
		t.Fatal("original runtime not preserved distinctly", err)
	}
}
