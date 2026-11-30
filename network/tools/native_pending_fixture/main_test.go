package main

import (
	"bytes"
	"encoding/json"
	"github.com/ethereum/go-ethereum/crypto"
	inclusion "mintcandy/bridge/inclusion"
	bsc "mintcandy/bsc-core"
	"strings"
	"testing"
)

func TestInvalidPurposeAndTerminalIDLeaveSessionUnchanged(t *testing.T) {
	id := "0x" + strings.Repeat("1", 64)
	s := &session{producer: new(bsc.FixtureProducer), terminal: map[string]string{id: "paid"}}
	before, _ := json.Marshal(s.producer.State)
	for _, c := range []command{
		{Op: "event", Kind: "cancelled", Purpose: "01", ID: id, Recipient: "0x" + strings.Repeat("2", 40), Amount: "1"},
		{Op: "event", Kind: "cancelled", Purpose: "02", ID: id, Recipient: "0x" + strings.Repeat("2", 40), Amount: "1"},
	} {
		if _, e := s.apply(c); e == nil {
			t.Fatal("invalid purpose/terminal replay accepted")
		}
	}
	after, _ := json.Marshal(s.producer.State)
	if !bytes.Equal(before, after) || len(s.terminal) != 1 || s.terminal[id] != "paid" {
		t.Fatal("rejected command changed session")
	}
}

// These tests never initialize a fixture, generate keys, run chains or use RPC.
func TestDecodeBoundsAndUnknowns(t *testing.T) {
	for _, raw := range []string{`{"op":"unknown"}`, `{"op":"stop","private_key":"x"}`, `{"op":"stop"} {}`, `{"op":"event","now_millis":-1}`, `{"op":3}`} {
		if _, e := decode([]byte(raw)); e == nil {
			t.Fatalf("malformed command accepted: %s", raw)
		}
	}
	if c, e := decode([]byte(`{"op":"stop"}`)); e != nil || c.Op != "stop" {
		t.Fatal("valid stop rejected")
	}
}
func TestRejectBeforeAnyKeyGeneration(t *testing.T) {
	if _, e := (&session{}).apply(command{Op: "init", Now: 10000}); e == nil {
		t.Fatal("empty pins accepted")
	}
	if _, e := (&session{}).apply(command{Op: "event", Kind: "paid"}); e == nil {
		t.Fatal("uninitialized event accepted")
	}
	s := &session{producer: new(bsc.FixtureProducer)}
	for _, c := range []command{
		{Op: "event", Kind: "cancelled", Purpose: "01"},
		{Op: "event", Kind: "deposit", Purpose: "00", ID: "0x01"},
	} {
		if _, e := s.apply(c); e == nil {
			t.Fatal("invalid event reached fixture generation")
		}
	}
}
func TestSyntheticTrieProofWithoutKeys(t *testing.T) {
	key := []byte{0x80}
	value := []byte{0x01, 0x02, 0x03}
	root, nodes, e := makeTrie(map[string][]byte{string(key): value})
	if e != nil {
		t.Fatal(e)
	}
	got, e := inclusion.VerifyMPT(root, key, nodes[string(key)])
	if e != nil || !bytes.Equal(got, value) {
		t.Fatal("MPT differential", e)
	}
	if _, e := inclusion.VerifyMPT(crypto.Keccak256Hash([]byte("wrong")), key, nodes[string(key)]); e == nil {
		t.Fatal("wrong trie root accepted")
	}
}
