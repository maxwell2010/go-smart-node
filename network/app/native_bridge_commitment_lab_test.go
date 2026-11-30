//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"bytes"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

type bridgeCommitMap map[string][]byte

func (m bridgeCommitMap) Get(key []byte) []byte { return m[string(key)] }
func (m bridgeCommitMap) Set(key, value []byte) { m[string(key)] = append([]byte(nil), value...) }

func TestBridgeEscrowCommitmentMatchesSolidityAndDomain(t *testing.T) {
	p := labValidConfig()
	p.Domain = common.HexToHash("0x1111111111111111111111111111111111111111111111111111111111111111")
	id := common.HexToHash("0x2222222222222222222222222222222222222222222222222222222222222222")
	recipient := common.HexToAddress("0x1007")
	amount := new(big.Int).Mul(big.NewInt(40), new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil))
	digest, err := nativeBridgeEscrowDigest(p, id, recipient, amount)
	// Golden generated independently with ethers AbiCoder on the vault's ABI.
	if err != nil || digest != common.HexToHash("0xb6d13fe7f0e7192858b8d6f667b6fad72c7a97d5e3e7b560809dd9e4832a7e1d") {
		t.Fatal("vault digest mismatch", digest, err)
	}
	key := nativeBridgeEscrowKey(p, id)
	if len(key) != 86 || key[0] != 0xf4 || key[53] != 1 || !bytes.Equal(key[54:], id.Bytes()) {
		t.Fatal("wrong commitment key")
	}
	changed := p
	changed.Controller = common.HexToAddress("0x2002")
	if bytes.Equal(key, nativeBridgeEscrowKey(changed, id)) {
		t.Fatal("controller domain collision")
	}
	changed = p
	changed.Vault = common.HexToAddress("0x2005")
	other, err := nativeBridgeEscrowDigest(changed, id, recipient, amount)
	if err != nil || other == digest {
		t.Fatal("vault domain collision")
	}
	store := bridgeCommitMap{}
	if err := writeNativeBridgeEscrow(store, p, id, recipient, amount); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(store.Get(key), digest.Bytes()) {
		t.Fatal("stored value differs")
	}
	if err := writeNativeBridgeEscrow(store, p, id, recipient, big.NewInt(1)); err == nil || !bytes.Equal(store.Get(key), digest.Bytes()) {
		t.Fatal("conflicting ID overwrote escrow")
	}
}

func TestBridgeEscrowCommitmentInvalidTermsCannotWrite(t *testing.T) {
	p := labValidConfig()
	id := common.HexToHash("0x1234")
	recipient := common.HexToAddress("0x1007")
	for _, amount := range []*big.Int{nil, new(big.Int), big.NewInt(-1), new(big.Int).Lsh(big.NewInt(1), 256)} {
		store := bridgeCommitMap{}
		if err := writeNativeBridgeEscrow(store, p, id, recipient, amount); err == nil || len(store) != 0 {
			t.Fatal("invalid amount wrote state")
		}
	}
	for _, zero := range []bool{false, true} {
		badID, badRecipient := id, recipient
		if zero {
			badID = common.Hash{}
		} else {
			badRecipient = common.Address{}
		}
		store := bridgeCommitMap{}
		if err := writeNativeBridgeEscrow(store, p, badID, badRecipient, big.NewInt(1)); err == nil || len(store) != 0 {
			t.Fatal("empty claim terms wrote state")
		}
	}
}
