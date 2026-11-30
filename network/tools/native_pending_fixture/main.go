// Local synthetic QC/MPT fixture producer for an explicitly isolated native test.
// No sockets, EVM, BSC node, external execution, key export or production chain.
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"regexp"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethdb/memorydb"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
	"github.com/ethereum/go-ethereum/triedb"
	inclusion "mintcandy/bridge/inclusion"
	bsc "mintcandy/bsc-core"
)

const scope = "SYNTHETIC_BSC_CONSENSUS_WITH_REAL_BLS_NOT_LIVE_BSC_NO_EXTERNAL_EXECUTION"

type command struct {
	Op        string `json:"op"`
	Now       uint64 `json:"now_millis"`
	Vault     string `json:"vault"`
	Token     string `json:"token"`
	Domain    string `json:"domain"`
	VaultCode string `json:"vault_code_hash"`
	TokenCode string `json:"token_code_hash"`
	Kind      string `json:"kind"`
	Purpose   string `json:"purpose"`
	ID        string `json:"id"`
	Recipient string `json:"recipient"`
	Amount    string `json:"amount_atoms"`
}
type policy struct {
	Bootstrap    json.RawMessage `json:"bootstrap"`
	BootstrapSHA common.Hash     `json:"bootstrap_sha256"`
	ChainID      uint64          `json:"chain_id"`
	Genesis      common.Hash     `json:"genesis_hash"`
	VaultCode    common.Hash     `json:"vault_code_hash"`
	TokenCode    common.Hash     `json:"token_code_hash"`
	Trust        uint64          `json:"trust_period_millis"`
	Drift        uint64          `json:"max_future_drift_millis"`
	AcceptedSlot uint64          `json:"accepted_mapping_slot"`
}
type bundle struct {
	Kind         string               `json:"kind"`
	Headers      [][]byte             `json:"headers"`
	Ancestors    [][]byte             `json:"ancestors"`
	AnchorHeight uint64               `json:"anchor_height"`
	Height       uint64               `json:"height"`
	Event        inclusion.EventProof `json:"event"`
	VaultNodes   [][]byte             `json:"vault_account_nodes"`
	TokenNodes   [][]byte             `json:"token_account_nodes"`
}
type session struct {
	producer *bsc.FixtureProducer
	config   command
	terminal map[string]string
}

var addressRE = regexp.MustCompile(`^0x[0-9a-fA-F]{40}$`)
var hashRE = regexp.MustCompile(`^0x[0-9a-fA-F]{64}$`)
var amountRE = regexp.MustCompile(`^[1-9][0-9]{0,77}$`)

func validAddress(s string) bool {
	return addressRE.MatchString(s) && common.HexToAddress(s) != (common.Address{})
}
func validHash(s string) bool { return hashRE.MatchString(s) && common.HexToHash(s) != (common.Hash{}) }
func decode(raw []byte) (command, error) {
	var c command
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if e := d.Decode(&c); e != nil {
		return c, errors.New("malformed fixture command")
	}
	if d.Decode(new(any)) != io.EOF {
		return c, errors.New("trailing fixture input")
	}
	if c.Op != "init" && c.Op != "event" && c.Op != "stop" {
		return c, errors.New("unknown fixture operation")
	}
	return c, nil
}
func (s *session) apply(c command) (any, error) {
	if c.Op == "init" {
		if s.producer != nil {
			return nil, errors.New("fixture already initialized")
		}
		if c.Now < 10000 || !validAddress(c.Vault) || !validAddress(c.Token) || c.Vault == c.Token || !validHash(c.Domain) || !validHash(c.VaultCode) || !validHash(c.TokenCode) {
			return nil, errors.New("fixture init pins")
		}
		p, e := bsc.NewFixture(c.Now)
		if e != nil {
			return nil, errors.New("fixture initialization failed")
		}
		raw, e := json.Marshal(p.State)
		if e != nil {
			return nil, e
		}
		s.producer = p
		s.config = c
		s.terminal = map[string]string{}
		return map[string]any{"scope": scope, "policy": policy{raw, sha256.Sum256(raw), 31337, p.State.GenesisHash, common.HexToHash(c.VaultCode), common.HexToHash(c.TokenCode), 86400000, 0, 1}}, nil
	}
	if c.Op == "stop" {
		return map[string]any{"scope": scope, "stopped": true}, nil
	}
	if s.producer == nil {
		return nil, errors.New("fixture not initialized")
	}
	wantPurpose := map[string]string{"deposit": "00", "paid": "01", "cancelled": "02"}[c.Kind]
	if wantPurpose == "" || c.Purpose != wantPurpose || !validHash(c.ID) || !validAddress(c.Recipient) || !amountRE.MatchString(c.Amount) {
		return nil, errors.New("fixture event terms")
	}
	a, ok := new(big.Int).SetString(c.Amount, 10)
	if !ok || a.Sign() <= 0 || a.BitLen() > 256 {
		return nil, errors.New("fixture amount bounds")
	}
	id := common.HexToHash(c.ID)
	recipient := common.HexToAddress(c.Recipient)
	if old := s.terminal[id.Hex()]; c.Kind != "deposit" && old != "" {
		return nil, errors.New("synthetic terminal event already produced")
	}
	vault := common.HexToAddress(s.config.Vault)
	token := common.HexToAddress(s.config.Token)
	topics := []common.Hash{}
	data := common.BigToHash(a).Bytes()
	switch c.Kind {
	case "deposit":
		topics = []common.Hash{crypto.Keccak256Hash([]byte("Deposit(bytes32,address,address,uint256,bytes32)")), id, common.BytesToHash(recipient.Bytes()), common.BytesToHash(recipient.Bytes())}
		data = append(data, common.HexToHash(s.config.Domain).Bytes()...)
	case "paid":
		topics = []common.Hash{crypto.Keccak256Hash([]byte("Paid(bytes32,address,uint256)")), id, common.BytesToHash(recipient.Bytes())}
	case "cancelled":
		topics = []common.Hash{crypto.Keccak256Hash([]byte("Cancelled(bytes32,address,uint256)")), id, common.BytesToHash(recipient.Bytes())}
	}
	key, e := crypto.GenerateKey()
	if e != nil {
		return nil, errors.New("synthetic transaction key generation failed")
	}
	tx := ethtypes.NewTx(&ethtypes.DynamicFeeTx{ChainID: big.NewInt(31337), Gas: 100000, GasFeeCap: big.NewInt(2), GasTipCap: big.NewInt(1), To: &vault})
	tx, e = ethtypes.SignTx(tx, ethtypes.LatestSignerForChainID(big.NewInt(31337)), key)
	if e != nil {
		return nil, e
	}
	rawtx, e := tx.MarshalBinary()
	if e != nil {
		return nil, e
	}
	receipt := &ethtypes.Receipt{Type: tx.Type(), Status: 1, CumulativeGasUsed: 21000, Logs: []*ethtypes.Log{{Address: vault, Topics: topics, Data: data}}}
	rawreceipt, e := receipt.MarshalBinary()
	if e != nil {
		return nil, e
	}
	idx, _ := rlp.EncodeToBytes(uint64(0))
	txroot, txproof, e := makeTrie(map[string][]byte{string(idx): rawtx})
	if e != nil {
		return nil, e
	}
	rr, rp, e := makeTrie(map[string][]byte{string(idx): rawreceipt})
	if e != nil {
		return nil, e
	}
	accounts := map[string][]byte{}
	for addr, code := range map[common.Address]common.Hash{vault: common.HexToHash(s.config.VaultCode), token: common.HexToHash(s.config.TokenCode)} {
		ac := ethtypes.NewEmptyStateAccount()
		ac.CodeHash = code.Bytes()
		v, e := rlp.EncodeToBytes(ac)
		if e != nil {
			return nil, e
		}
		accounts[string(crypto.Keccak256(addr.Bytes()))] = v
	}
	root, proofs, e := makeTrie(accounts)
	if e != nil {
		return nil, e
	}
	produced, e := s.producer.Produce(bsc.ExecutionRoots{StateRoot: root, TxRoot: txroot, ReceiptRoot: rr}, c.Now)
	if e != nil {
		return nil, errors.New("synthetic fixture continuation failed")
	}
	b := bundle{Kind: c.Kind, Headers: produced.Headers, Height: produced.Wanted, Event: inclusion.EventProof{RawTransaction: rawtx, RawReceipt: rawreceipt, TransactionNodes: txproof[string(idx)], ReceiptNodes: rp[string(idx)]}, VaultNodes: proofs[string(crypto.Keccak256(vault.Bytes()))], TokenNodes: proofs[string(crypto.Keccak256(token.Bytes()))]}
	if c.Kind != "deposit" {
		s.terminal[id.Hex()] = c.Kind
	}
	return map[string]any{"scope": scope, "purpose": c.Purpose, "bundle": b, "before": produced.Before, "after": produced.After, "roots": produced.Roots, "kind": c.Kind, "id": id, "recipient": recipient, "amount_atoms": c.Amount}, nil
}
func makeTrie(values map[string][]byte) (common.Hash, map[string][][]byte, error) {
	tree := trie.NewEmpty(triedb.NewDatabase(rawdb.NewMemoryDatabase(), nil))
	for k, v := range values {
		if e := tree.Update([]byte(k), v); e != nil {
			return common.Hash{}, nil, e
		}
	}
	root := tree.Hash()
	out := map[string][][]byte{}
	for k := range values {
		db := memorydb.New()
		if e := tree.Prove([]byte(k), db); e != nil {
			return common.Hash{}, nil, e
		}
		it := db.NewIterator(nil, nil)
		for it.Next() {
			out[k] = append(out[k], append([]byte(nil), it.Value()...))
		}
		e := it.Error()
		it.Release()
		db.Close()
		if e != nil {
			return common.Hash{}, nil, e
		}
	}
	return root, out, nil
}
func main() {
	if os.Getenv("MC_PENDING_FIXTURE_AUTHORIZED") != "1" {
		fmt.Fprintln(os.Stderr, "explicit isolated fixture authorization required")
		os.Exit(2)
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 4096), 65536)
	s := &session{}
	enc := json.NewEncoder(os.Stdout)
	for sc.Scan() {
		c, e := decode(sc.Bytes())
		var v any
		if e == nil {
			v, e = s.apply(c)
		}
		if e != nil {
			enc.Encode(map[string]any{"ok": false, "error": "FIXTURE_COMMAND_REJECTED"})
			continue
		}
		enc.Encode(map[string]any{"ok": true, "result": v})
		if c.Op == "stop" {
			return
		}
	}
	if sc.Err() != nil {
		fmt.Fprintln(os.Stderr, "bounded fixture input error")
		os.Exit(1)
	}
}
