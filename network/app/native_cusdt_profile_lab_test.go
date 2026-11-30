//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"bytes"
	"encoding/json"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	validatortypes "github.com/maxwell2010/go-smart-node/network/decimal/validator/types"
	"strings"
	"testing"
)

func TestCUSDTProfileWitness(t *testing.T) {
	a := common.HexToAddress("0x1234")
	b := common.HexToAddress("0x5678")
	w := profileWitness{Allowances: []profileAllowance{{a, b}}, Nonces: []common.Address{a}}
	raw, _ := json.Marshal(w)
	if _, e := parseProfileWitness(string(raw)); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{string(raw) + " ", strings.Replace(string(raw), "allowances", "unknown", 1), "{\"allowances\":null,\"nonces\":[]}", "{\"allowances\":[],\"nonces\":[\"0x0000000000000000000000000000000000000000\"]}"} {
		if _, e := parseProfileWitness(bad); e == nil {
			t.Fatal("invalid witness accepted", bad)
		}
	}
	w.Allowances = append(w.Allowances, w.Allowances[0])
	raw, _ = json.Marshal(w)
	if _, e := parseProfileWitness(string(raw)); e == nil {
		t.Fatal("duplicate")
	}
	w.Allowances = make([]profileAllowance, 65)
	raw, _ = json.Marshal(w)
	if _, e := parseProfileWitness(string(raw)); e == nil {
		t.Fatal("bounds")
	}
}
func TestCUSDTProfileStorageIdentity(t *testing.T) {
	a := common.HexToAddress("0x1234")
	s := profileStaticSlots(a, a)
	slot := customSlotOffset(reservelessFlagsSlot, 1)
	if len(profileCUSDTIdentity) != 66 || s[slot].Big().Uint64() != 133 {
		t.Fatal("long identity head")
	}
	start := crypto.Keccak256Hash(slot.Bytes())
	var raw []byte
	for i := int64(0); i < 3; i++ {
		w := s[customSlotOffset(start, i)]
		raw = append(raw, w[:]...)
	}
	if !bytes.Equal(raw[:66], []byte(profileCUSDTIdentity)) || !bytes.Equal(raw[66:], make([]byte, 30)) {
		t.Fatal("identity payload")
	}
	aSlot := profileAllowanceSlot(profileAllowance{a, common.HexToAddress("0x5678")})
	nSlot := profileNonceSlot(a)
	if aSlot == nSlot || aSlot == crypto.Keccak256Hash(customAddressWord(a).Bytes(), customERC20Slot.Bytes()) {
		t.Fatal("slot domain collision")
	}
}
func TestCUSDTProfileModeSeparation(t *testing.T) {
	base := cusdtMigrationConfig{Mode: zeroProfileMode, ProfileWitness: "{\"allowances\":[],\"nonces\":[]}", OldOwner: common.HexToAddress("0x1234"), SupplyAtoms: "5000000000000000000000", Manifest: common.HexToHash("0x1"), Epoch: common.HexToHash("0x2")}
	raw, _ := json.Marshal(base)
	if _, e := parseCUSDTMigration(raw); e != nil {
		t.Fatal(e)
	}
	base.Mode = zeroSupplyMode
	raw, _ = json.Marshal(base)
	if _, e := parseCUSDTMigration(raw); e == nil {
		t.Fatal("v1 witness accepted")
	}
	base.Mode = zeroProfileMode
	base.FundingID = common.HexToHash("0x3")
	raw, _ = json.Marshal(base)
	if _, e := parseCUSDTMigration(raw); e == nil {
		t.Fatal("funding")
	}
}

// Actual SDK cache/KV gate used by activation, not an end-to-end EVM transaction.
func TestCUSDTProfilePendingNativeCache(t *testing.T) {
	a := newWithdrawalSnapshotTestApp(t)
	ctx := a.NewUncachedContext(false, cmtproto.Header{ChainID: bridgeLabChain, Height: 1})
	key := a.keys[validatortypes.StoreKey]
	for _, tc := range []struct {
		name   string
		prefix byte
	}{
		{"ESCROWED", nativeBridgeEscrowPrefix}, {"PAID_UNBURNED", bscProofReplayPrefix},
		{"CANCELLED_WAIT_REFUND", bscProofReplayPrefix}, {"UNCREDITED_DEPOSIT", bscProofReplayPrefix},
	} {
		t.Run(tc.name, func(t *testing.T) {
			child, _ := ctx.CacheContext()
			store := child.KVStore(key)
			seed := append([]byte{tc.prefix}, crypto.Keccak256([]byte(tc.name))...)
			store.Set(seed, common.HexToHash("0x1234").Bytes())
			// Even with scalar-zero absent aggregates, one hidden native record rejects.
			if zeroPendingFinancialHistory(store) == nil {
				t.Fatal("native pending record accepted")
			}
			store.Set([]byte{zeroSupplyAppliedKey}, []byte("uncommitted"))
			if ctx.KVStore(key).Has(seed) || ctx.KVStore(key).Has([]byte{zeroSupplyAppliedKey}) {
				t.Fatal("child state leaked")
			}
		})
	}
	if err := zeroPendingFinancialHistory(ctx.KVStore(key)); err != nil {
		t.Fatal(err)
	}
}
