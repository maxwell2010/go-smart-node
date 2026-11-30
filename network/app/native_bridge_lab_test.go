//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"encoding/json"
	"github.com/ethereum/go-ethereum/common"
	"math/big"
	"testing"
)

func labValidConfig() bridgeLabConfig {
	return bridgeLabConfig{common.HexToAddress("0x1001"), common.HexToAddress("0x1002"), common.HexToAddress("0x1003"), common.HexToAddress("0x1004"), common.HexToAddress("0x1005"), common.HexToAddress("0x1006"), common.HexToHash("0x1234")}
}
func TestBridgeLabConfigFences(t *testing.T) {
	p := labValidConfig()
	raw, _ := json.Marshal(p)
	if _, err := bridgeLabParse(raw); err != nil {
		t.Fatal(err)
	}
	if err := validateNativeBridgeLabEnvelope("mintcandy_9905401-1", GenesisState{"native_bridge_lab": raw, WithdrawalGenesisKey: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("mainnet accepted")
	}
	if err := validateNativeBridgeLabEnvelope(bridgeLabChain, GenesisState{"native_bridge_lab": raw}); err == nil {
		t.Fatal("missing withdrawal profile accepted")
	}
	for _, bad := range [][]byte{[]byte(`{}`), []byte(`{"unknown":1}`), append(append([]byte{}, raw...), []byte(` {}`)...)} {
		if _, err := bridgeLabParse(bad); err == nil {
			t.Fatal("malformed accepted")
		}
	}
	p.Token = p.Admin
	raw, _ = json.Marshal(p)
	if _, err := bridgeLabParse(raw); err == nil {
		t.Fatal("overlap accepted")
	}
}
func TestBridgeLabStorageRejectsLaterMaliciousSlot(t *testing.T) {
	key := common.Hash{}
	value := common.BigToHash(big.NewInt(7))
	expected := map[common.Hash]common.Hash{key: value}
	seen := 0
	err := bridgeLabCheckGenesisStorage(expected, func(cb func(common.Hash, common.Hash) bool) {
		seen++
		if !cb(key, value) {
			return
		}
		seen++
		cb(common.HexToHash("0xdeadbeef"), value)
	})
	if err == nil || seen != 2 {
		t.Fatal("seeded later mapping escaped", err, seen)
	}
	if err := bridgeLabCheckGenesisStorage(expected, func(cb func(common.Hash, common.Hash) bool) { cb(key, value) }); err != nil {
		t.Fatal(err)
	}
}
func TestBridgeLabArtifactsAndCanonicalCalldata(t *testing.T) {
	a, code, err := bridgeLabContract("NativeLabCUSDTController")
	if err != nil || len(code) < 100 {
		t.Fatal("missing runtime", err)
	}
	if _, _, err := bridgeLabContract("MISSING"); err == nil {
		t.Fatal("missing artifact accepted")
	}
	m := a.Methods["credit"]
	data, err := a.Pack("credit", [32]byte{}, common.HexToAddress("0x1234"), big.NewInt(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := canonicalReservelessArgs(m, data); err != nil {
		t.Fatal(err)
	}
	if _, err := canonicalReservelessArgs(m, append(data, 0)); err == nil {
		t.Fatal("noncanonical accepted")
	}
	if _, err := a.MethodById([]byte{0xff, 0xff, 0xff, 0xff}); err == nil {
		t.Fatal("unsupported selector accepted")
	}
}
