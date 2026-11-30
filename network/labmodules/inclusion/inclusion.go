// Package inclusion verifies authenticated trie commitments. It does not verify
// finality: roots MUST come from the separate consensus light client.
package inclusion

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"

	ics23 "github.com/cosmos/ics23/go"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethdb/memorydb"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
)

const MaxProofNodes = 128
const MaxProofBytes = 1 << 20
const MaxPayloadBytes = 64 << 10

type RootSet struct {
	ChainID                                                uint64
	GenesisHash, BlockHash, StateRoot, TxRoot, ReceiptRoot common.Hash
	Height                                                 uint64
}

func (r RootSet) Validate() error {
	if r.ChainID == 0 || r.Height == 0 || r.GenesisHash == (common.Hash{}) || r.BlockHash == (common.Hash{}) {
		return errors.New("missing consensus domain")
	}
	return nil
}

func VerifyMPT(root common.Hash, key []byte, nodes [][]byte) ([]byte, error) {
	if root == (common.Hash{}) || len(key) == 0 || len(key) > 64 || len(nodes) == 0 || len(nodes) > MaxProofNodes {
		return nil, errors.New("invalid proof bounds/root")
	}
	db := memorydb.New()
	defer db.Close()
	size := 0
	for _, node := range nodes {
		size += len(node)
		if len(node) == 0 || size > MaxProofBytes {
			return nil, errors.New("oversized/empty proof node")
		}
		digest := crypto.Keccak256(node)
		if old, _ := db.Get(digest); old != nil {
			return nil, errors.New("duplicate proof node")
		}
		if err := db.Put(digest, node); err != nil {
			return nil, err
		}
	}
	value, err := trie.VerifyProof(root, key, db)
	if err != nil {
		return nil, fmt.Errorf("MPT verification: %w", err)
	}
	if value == nil {
		return nil, errors.New("membership absent")
	}
	return value, nil
}

type EventProof struct {
	TransactionIndex               uint64
	ReceiptLogIndex                uint64 // Local index, NOT the unproven global RPC logIndex.
	RawTransaction, RawReceipt     []byte
	TransactionNodes, ReceiptNodes [][]byte
}
type ExpectedLog struct {
	Address common.Address
	Topics  []common.Hash
	Data    []byte
}
type ProvenEvent struct {
	ID, TransactionHash common.Hash
	Log                 *types.Log
}

func VerifyEvent(roots RootSet, p EventProof, want ExpectedLog) (ProvenEvent, error) {
	var out ProvenEvent
	if err := roots.Validate(); err != nil {
		return out, err
	}
	if want.Address == (common.Address{}) || len(want.Topics) == 0 || len(want.Topics) > 4 || len(want.Data) > MaxPayloadBytes || len(p.RawReceipt) == 0 || len(p.RawReceipt) > MaxPayloadBytes || len(p.RawTransaction) == 0 || len(p.RawTransaction) > MaxPayloadBytes {
		return out, errors.New("invalid event bounds")
	}
	key, _ := rlp.EncodeToBytes(p.TransactionIndex)
	raw, err := VerifyMPT(roots.TxRoot, key, p.TransactionNodes)
	if err != nil || !bytes.Equal(raw, p.RawTransaction) {
		return out, errors.New("transaction inclusion mismatch")
	}
	var tx types.Transaction
	if err = tx.UnmarshalBinary(raw); err != nil {
		return out, err
	}
	if !tx.Protected() || tx.ChainId().Cmp(new(big.Int).SetUint64(roots.ChainID)) != 0 {
		return out, errors.New("transaction chain domain mismatch")
	}
	raw, err = VerifyMPT(roots.ReceiptRoot, key, p.ReceiptNodes)
	if err != nil || !bytes.Equal(raw, p.RawReceipt) {
		return out, errors.New("receipt inclusion mismatch")
	}
	var receipt types.Receipt
	if err = receipt.UnmarshalBinary(raw); err != nil {
		return out, err
	}
	if receipt.Type != tx.Type() || receipt.Status != types.ReceiptStatusSuccessful || len(receipt.PostState) != 0 || p.ReceiptLogIndex >= uint64(len(receipt.Logs)) {
		return out, errors.New("receipt unsuccessful/type mismatch/log missing")
	}
	log := receipt.Logs[p.ReceiptLogIndex]
	if log == nil || log.Address != want.Address || len(log.Topics) != len(want.Topics) || !bytes.Equal(log.Data, want.Data) {
		return out, errors.New("event terms mismatch")
	}
	for i := range want.Topics {
		if log.Topics[i] != want.Topics[i] {
			return out, errors.New("event topics mismatch")
		}
	}
	// RLP tuple prevents field-boundary ambiguity. A caller can use this exact ID
	// as its atomic replay key after checking the bridge's configured event ABI.
	domain, _ := rlp.EncodeToBytes([]interface{}{[]byte("MINTCANDY_BRIDGE_EVENT_V1"), roots.ChainID, roots.GenesisHash, roots.BlockHash, p.TransactionIndex, p.ReceiptLogIndex})
	out.ID = crypto.Keccak256Hash(domain)
	out.TransactionHash = tx.Hash()
	out.Log = &types.Log{Address: log.Address, Topics: append([]common.Hash(nil), log.Topics...), Data: append([]byte(nil), log.Data...)}
	return out, nil
}

type AccountProof struct {
	Address          common.Address
	Nodes            [][]byte
	ExpectedCodeHash common.Hash
}

func VerifyStorage(stateRoot common.Hash, account AccountProof, slot, want common.Hash, nodes [][]byte) error {
	if account.Address == (common.Address{}) || account.ExpectedCodeHash == (common.Hash{}) {
		return errors.New("account/code pin missing")
	}
	raw, err := VerifyMPT(stateRoot, crypto.Keccak256(account.Address.Bytes()), account.Nodes)
	if err != nil {
		return err
	}
	var decoded types.StateAccount
	if err = rlp.DecodeBytes(raw, &decoded); err != nil {
		return err
	}
	if !bytes.Equal(decoded.CodeHash, account.ExpectedCodeHash.Bytes()) {
		return errors.New("account implementation/code hash mismatch")
	}
	raw, err = VerifyMPT(decoded.Root, crypto.Keccak256(slot.Bytes()), nodes)
	if err != nil {
		return err
	}
	var value []byte
	if err = rlp.DecodeBytes(raw, &value); err != nil {
		return err
	}
	if len(value) > 32 || (len(value) > 0 && value[0] == 0) || common.BytesToHash(value) != want {
		return errors.New("storage value mismatch/noncanonical")
	}
	return nil
}

// VerifyCosmosStore links an IAVL leaf to the multistore AppHash using the
// SDK's fixed specs. No caller-supplied proof spec is accepted.
func VerifyCosmosStore(appHash, store, key, value []byte, inner, outer *ics23.CommitmentProof) error {
	if len(appHash) != 32 || len(store) == 0 || len(store) > 128 || len(key) == 0 || len(key) > 512 || len(value) == 0 || len(value) > MaxPayloadBytes || inner == nil || outer == nil {
		return errors.New("invalid Cosmos proof bounds")
	}
	// Reject batch/compressed variants; bridge state is a bounded single leaf.
	if inner.GetExist() == nil || outer.GetExist() == nil || len(inner.GetExist().Path) > 128 || len(outer.GetExist().Path) > 128 || inner.Size()+outer.Size() > MaxProofBytes {
		return errors.New("single bounded existence proofs required")
	}
	root, err := inner.GetExist().Calculate()
	if err != nil {
		return err
	}
	if !ics23.VerifyMembership(ics23.IavlSpec, root, inner, key, value) || !ics23.VerifyMembership(ics23.TendermintSpec, appHash, outer, store, root) {
		return errors.New("Cosmos IAVL/multistore commitment mismatch")
	}
	return nil
}
