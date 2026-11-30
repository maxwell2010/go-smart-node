package bsc

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	blst "github.com/supranational/blst/bindings/go"
	"os"
	"sort"
	"strings"
	"testing"
)

type member struct {
	v     Validator
	ecdsa *ecdsa.PrivateKey
	sk    *blst.SecretKey
}

func committee(t *testing.T) []member {
	t.Helper()
	out := []member{}
	for i := 0; i < 4; i++ {
		k, e := crypto.GenerateKey()
		if e != nil {
			t.Fatal(e)
		}
		seed := make([]byte, 32)
		rand.Read(seed)
		sk := blst.KeyGen(seed)
		var pk [48]byte
		copy(pk[:], new(blst.P1Affine).From(sk).Compress())
		out = append(out, member{Validator{crypto.PubkeyToAddress(k.PublicKey), pk}, k, sk})
	}
	sort.Slice(out, func(i, j int) bool { return string(out[i].v.Address[:]) < string(out[j].v.Address[:]) })
	return out
}
func vals(m []member) []Validator {
	out := []Validator{}
	for _, x := range m {
		out = append(out, x.v)
	}
	return out
}
func vote(t *testing.T, source, target Header, m []member, n int) []byte {
	t.Helper()
	v := Vote{source.Number, source.Hash, target.Number, target.Hash}
	msg, _ := rlp.EncodeToBytes(v)
	ss := []*blst.P2Affine{}
	for i := 0; i < n; i++ {
		ss = append(ss, new(blst.P2Affine).Sign(m[i].sk, crypto.Keccak256(msg), dst))
	}
	a := Attestation{Bitmap: (1 << n) - 1, Data: &v}
	sig := new(blst.P2Aggregate)
	if !sig.Aggregate(ss, true) {
		t.Fatal("aggregate")
	}
	copy(a.Signature[:], sig.ToAffine().Compress())
	raw, _ := rlp.EncodeToBytes(a)
	return raw
}
func header(t *testing.T, parent Header, n uint64, m []member, att []byte, newset []member) Header {
	t.Helper()
	idx := n % uint64(len(m))
	extra := make([]byte, 32)
	if n > 0 && n%1000 == 0 {
		extra = append(extra, byte(len(newset)))
		for _, x := range newset {
			extra = append(extra, x.v.Address[:]...)
			extra = append(extra, x.v.BLS[:]...)
		}
		extra = append(extra, 1)
	}
	extra = append(extra, att...)
	extra = append(extra, make([]byte, 65)...)
	f := []interface{}{parent.Hash, crypto.Keccak256Hash([]byte{0xc0}), m[idx].v.Address, crypto.Keccak256Hash([]byte("state")), crypto.Keccak256Hash([]byte("transactions")), crypto.Keccak256Hash([]byte("receipts")), make([]byte, 256), uint64(2), n, uint64(30000000), uint64(100), uint64(1788000000) + n, extra, common.Hash{}, make([]byte, 8), uint64(0), crypto.Keccak256Hash([]byte{0x80}), uint64(0), uint64(0), common.Hash{}, common.Hash{}}
	toSign := append([]interface{}{uint64(31337)}, f...)
	toSign[13] = extra[:len(extra)-65]
	raw, _ := rlp.EncodeToBytes(toSign)
	seal, e := crypto.Sign(crypto.Keccak256(raw), m[idx].ecdsa)
	if e != nil {
		t.Fatal(e)
	}
	copy(extra[len(extra)-65:], seal)
	f[12] = extra
	raw, _ = rlp.EncodeToBytes(f)
	h, _, e := parse(raw)
	if e != nil {
		t.Fatal(e)
	}
	return h
}
func initial(t *testing.T, m []member) (State, Header) {
	h := header(t, Header{}, 0, m, nil, nil)
	s, e := New(31337, h.Hash, h.Raw, h.Hash, vals(m), 1)
	if e != nil {
		t.Fatal(e)
	}
	return s, h
}
func TestRealBLSAndFinalizedRoots(t *testing.T) {
	m := committee(t)
	s, h0 := initial(t, m)
	h1 := header(t, h0, 1, m, nil, nil)
	h2 := header(t, h1, 2, m, vote(t, h0, h1, m, 3), nil)
	h3 := header(t, h2, 3, m, vote(t, h1, h2, m, 3), nil)
	next, roots, e := Advance(s, [][]byte{h1.Raw, h2.Raw, h3.Raw}, 1)
	if e != nil {
		t.Fatal(e)
	}
	if roots.BlockHash != h1.Hash || next.Finalized.Number != 1 {
		t.Fatal("wrong roots")
	}
	if s.Head.Number != 0 {
		t.Fatal("mutated caller")
	}
	raw, _ := json.Marshal(next)
	restored, e := NewFromSnapshot(raw, sha256.Sum256(raw))
	if e != nil || restored.Head.Hash != next.Head.Hash {
		t.Fatal("restore", e)
	}
	same, e := RootsAt(restored, 1)
	if e != nil || same.BlockHash != roots.BlockHash {
		t.Fatal("persisted roots", e)
	}
	fixture, _ := json.MarshalIndent(struct {
		Kind     string
		Trusted  State
		Headers  [][]byte
		Wanted   uint64
		Expected Roots
	}{"SYNTHETIC_CURRENT_FORMAT_REAL_BLS_NOT_LIVE_BSC", s, [][]byte{h1.Raw, h2.Raw, h3.Raw}, 1, roots}, "", "  ")
	if output := os.Getenv("BSC_FIXTURE_OUTPUT"); output != "" {
		if err := os.WriteFile(output, fixture, 0644); err != nil {
			t.Fatal(err)
		}
	}
}
func TestNoJustifiedAnchorFinality(t *testing.T) {
	m := committee(t)
	s, h0 := initial(t, m)
	h1 := header(t, h0, 1, m, nil, nil)
	_, _, e := Advance(s, [][]byte{h1.Raw}, 0)
	if e == nil {
		t.Fatal("justified anchor accepted")
	}
}
func TestWrongBLSAndQuorumAtomic(t *testing.T) {
	m := committee(t)
	s, h0 := initial(t, m)
	h1 := header(t, h0, 1, m, nil, nil)
	for _, which := range []string{"quorum", "signature"} {
		v := vote(t, h0, h1, m, 2)
		if which == "signature" {
			v = vote(t, h0, h1, committee(t), 3)
		}
		h2 := header(t, h1, 2, m, v, nil)
		before, _ := json.Marshal(s)
		returned, _, e := Advance(s, [][]byte{h1.Raw, h2.Raw}, 0)
		after, _ := json.Marshal(returned)
		if e == nil || string(before) != string(after) {
			t.Fatal("bad proof accepted/mutated", which, e)
		}
	}
}
func TestOldQuorumAuthorizesEpoch(t *testing.T) {
	old, newset := committee(t), committee(t)
	s, _ := initial(t, old)
	anchor := header(t, Header{}, 997, old, nil, nil)
	s.Head = anchor
	s.Justified = anchor
	s.Headers = map[uint64]Header{997: anchor}
	h998 := header(t, anchor, 998, old, nil, nil)
	h999 := header(t, h998, 999, old, vote(t, anchor, h998, old, 3), nil)
	h1000 := header(t, h999, 1000, old, vote(t, h998, h999, old, 3), newset)
	h1001 := header(t, h1000, 1001, old, vote(t, h999, h1000, old, 3), nil)
	h1002 := header(t, h1001, 1002, old, vote(t, h1000, h1001, old, 3), nil)
	h1003 := header(t, h1002, 1003, newset, vote(t, h1001, h1002, old, 3), nil)
	h1004 := header(t, h1003, 1004, newset, vote(t, h1002, h1003, newset, 3), nil)
	next, roots, e := Advance(s, [][]byte{h998.Raw, h999.Raw, h1000.Raw, h1001.Raw, h1002.Raw, h1003.Raw, h1004.Raw}, 1000)
	if e != nil {
		t.Fatal(e)
	}
	if roots.BlockHash != h1000.Hash || next.Validators[0] != newset[0].v {
		t.Fatal("transition/root")
	}
}
func TestEpochCannotSelfAuthorize(t *testing.T) {
	old, newset := committee(t), committee(t)
	s, _ := initial(t, old)
	anchor := header(t, Header{}, 997, old, nil, nil)
	s.Head = anchor
	s.Justified = anchor
	s.Headers = map[uint64]Header{997: anchor}
	h998 := header(t, anchor, 998, old, nil, nil)
	h999 := header(t, h998, 999, old, nil, nil)
	h1000 := header(t, h999, 1000, old, nil, newset)
	h1001 := header(t, h1000, 1001, old, nil, nil)
	h1002 := header(t, h1001, 1002, old, nil, nil)
	h1003 := header(t, h1002, 1003, newset, nil, nil)
	_, _, e := Advance(s, [][]byte{h998.Raw, h999.Raw, h1000.Raw, h1001.Raw, h1002.Raw, h1003.Raw}, 997)
	if e == nil || !strings.Contains(e.Error(), "UNFINALIZED_VALIDATOR") {
		t.Fatal("self-authorized epoch", e)
	}
}
func TestFermiAncestorTarget(t *testing.T) {
	m := committee(t)
	s, h0 := initial(t, m)
	h1 := header(t, h0, 1, m, nil, nil)
	h2 := header(t, h1, 2, m, nil, nil)
	h3 := header(t, h2, 3, m, vote(t, h0, h1, m, 3), nil)
	h4 := header(t, h3, 4, m, vote(t, h1, h2, m, 3), nil)
	_, roots, e := Advance(s, [][]byte{h1.Raw, h2.Raw, h3.Raw, h4.Raw}, 1)
	if e != nil || roots.BlockHash != h1.Hash {
		t.Fatal("ancestor", e)
	}
}
func TestWrongDomainReplayAndUnsupportedFork(t *testing.T) {
	m := committee(t)
	s, h0 := initial(t, m)
	h1 := header(t, h0, 1, m, nil, nil)
	bad := s
	bad.ChainID = 56
	if _, _, e := Advance(bad, [][]byte{h1.Raw}, 0); e == nil {
		t.Fatal("wrong domain")
	}
	if _, _, e := Advance(s, [][]byte{h1.Raw, h1.Raw}, 0); e == nil {
		t.Fatal("replay")
	}
	s.MaxTime = 1
	if _, _, e := Advance(s, [][]byte{h1.Raw}, 0); e == nil {
		t.Fatal("unsupported fork")
	}
}

func TestBitmapAndHeaderExtensionRejected(t *testing.T) {
	m := committee(t)
	s, h0 := initial(t, m)
	h1 := header(t, h0, 1, m, nil, nil)
	var a Attestation
	_ = rlp.DecodeBytes(vote(t, h0, h1, m, 3), &a)
	a.Bitmap |= 1 << 20
	bad, _ := rlp.EncodeToBytes(a)
	h2 := header(t, h1, 2, m, bad, nil)
	if _, _, e := Advance(s, [][]byte{h1.Raw, h2.Raw}, 0); e == nil {
		t.Fatal("high bitmap accepted")
	}
	var fields [][]byte
	_ = rlp.DecodeBytes(h1.Raw, &fields)
	fields = append(fields, []byte{})
	raw, _ := rlp.EncodeToBytes(fields)
	if _, _, e := Advance(s, [][]byte{raw}, 0); e == nil {
		t.Fatal("unknown header extension accepted")
	}
}

func TestSnapshotPinAndParsedRootIntegrity(t *testing.T) {
	m := committee(t)
	s, _ := initial(t, m)
	raw, _ := json.Marshal(s)
	pin := sha256.Sum256(raw)
	s.ChainID = 56
	tampered, _ := json.Marshal(s)
	if _, e := NewFromSnapshot(tampered, pin); e == nil {
		t.Fatal("wrong snapshot accepted")
	}
	s.ChainID = 31337
	h := s.Headers[0]
	h.StateRoot = common.HexToHash("0xdead")
	s.Headers[0] = h
	tampered, _ = json.Marshal(s)
	if _, e := NewFromSnapshot(tampered, sha256.Sum256(tampered)); e == nil {
		t.Fatal("forged cached root accepted")
	}
}

func TestSDKClockExpiryAndFutureHeader(t *testing.T) {
	m := committee(t)
	s, h0 := initial(t, m)
	h1 := header(t, h0, 1, m, nil, nil)
	h2 := header(t, h1, 2, m, vote(t, h0, h1, m, 3), nil)
	h3 := header(t, h2, 3, m, vote(t, h1, h2, m, 3), nil)
	proof := [][]byte{h1.Raw, h2.Raw, h3.Raw}
	if _, _, e := AdvanceAt(s, proof, 1, h3.Millis, 100000, 0); e != nil {
		t.Fatal(e)
	}
	if _, _, e := AdvanceAt(s, proof, 1, h0.Millis, 100000, 0); e == nil {
		t.Fatal("future header accepted")
	}
	if _, _, e := AdvanceAt(s, proof, 1, h3.Millis+200000, 100000, 0); e == nil {
		t.Fatal("expired trust accepted")
	}
	if _, _, e := AdvanceAt(s, proof, 1, h3.Millis, 100000, 5000); e == nil {
		t.Fatal("unbounded drift accepted")
	}
}

func TestStableCheckpointAllowsUnfinalizedCarrierFork(t *testing.T) {
	m := committee(t)
	s, h0 := initial(t, m)
	h1 := header(t, h0, 1, m, nil, nil)
	h2 := header(t, h1, 2, m, vote(t, h0, h1, m, 3), nil)
	h3 := header(t, h2, 3, m, vote(t, h1, h2, m, 3), nil)
	stable, _, e := AdvanceStableAt(s, [][]byte{h1.Raw, h2.Raw, h3.Raw}, 1, h3.Millis, 100000, 0)
	if e != nil {
		t.Fatal(e)
	}
	if stable.Head.Number != 1 || stable.Justified.Number != 0 || stable.KnownFinalized == nil || stable.KnownFinalized.Number != 1 {
		t.Fatal("as-of-anchor context lost")
	}
	var a Attestation
	_ = rlp.DecodeBytes(vote(t, h1, h2, m, 3), &a)
	a.Extra = []byte("alternate carrier")
	encoded, _ := rlp.EncodeToBytes(a)
	alternate := header(t, h2, 3, m, encoded, nil)
	h4 := header(t, alternate, 4, m, vote(t, h2, alternate, m, 3), nil)
	next, roots, e := AdvanceStableAt(stable, [][]byte{h2.Raw, alternate.Raw, h4.Raw}, 2, h4.Millis, 100000, 0)
	if e != nil {
		t.Fatal(e)
	}
	if roots.BlockHash != h2.Hash || next.Head.Number != 2 {
		t.Fatal("valid continuation locked")
	}
}

func TestOldDepositRootRecoveredWithBoundedBackfill(t *testing.T) {
	m := committee(t)
	s, h0 := initial(t, m)
	all := []Header{h0}
	proof := [][]byte{}
	for n := uint64(1); n <= 302; n++ {
		var att []byte
		if n >= 2 {
			att = vote(t, all[n-2], all[n-1], m, 3)
		}
		h := header(t, all[n-1], n, m, att, nil)
		all = append(all, h)
		proof = append(proof, h.Raw)
	}
	for start := 0; start < len(proof); start += 128 {
		end := start + 128
		if end > len(proof) {
			end = len(proof)
		}
		var e error
		s, _, e = Advance(s, proof[start:end], uint64(end-2))
		if e != nil {
			t.Fatal(e)
		}
	}
	if _, e := RootsAt(s, 1); e == nil {
		t.Fatal("old header unexpectedly retained")
	}
	anchor, e := RootsAt(s, 300)
	if e != nil {
		t.Fatal(e)
	}
	for _, span := range [][2]int{{173, 300}, {46, 173}, {1, 46}} {
		raw := [][]byte{}
		for n := span[0]; n <= span[1]; n++ {
			raw = append(raw, all[n].Raw)
		}
		anchor, e = Backfill(anchor, raw, uint64(span[0]))
		if e != nil {
			t.Fatal(e)
		}
	}
	if anchor.BlockHash != all[1].Hash || anchor.ReceiptRoot != all[1].ReceiptRoot {
		t.Fatal("old deposit root lost")
	}
	if _, e = Backfill(anchor, [][]byte{all[2].Raw}, 2); e == nil {
		t.Fatal("unanchored backfill accepted")
	}
}

func TestProofBoundsBeforeParser(t *testing.T) {
	var s State
	if _, _, e := AdvanceStableAt(s, make([][]byte, 129), 0, 0, 1, 0); e == nil {
		t.Fatal("header count")
	}
	h := make([]byte, 65536)
	proof := [][]byte{}
	for i := 0; i < 33; i++ {
		proof = append(proof, h)
	}
	if _, _, e := AdvanceAt(s, proof, 0, 0, 1, 0); e == nil || !strings.Contains(e.Error(), "aggregate") {
		t.Fatal("aggregate bound before parsing", e)
	}
}

func TestCanonicalCurrentHeaderFields(t *testing.T) {
	m := committee(t)
	_, h := initial(t, m)
	var fields [][]byte
	if err := rlp.DecodeBytes(h.Raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		index int
		value []byte
	}{{16, make([]byte, 32)}, {19, append(make([]byte, 31), 1)}, {15, []byte{0}}, {17, []byte{0}}, {18, make([]byte, 9)}, {9, []byte{1}}} {
		copyFields := make([][]byte, len(fields))
		copy(copyFields, fields)
		copyFields[c.index] = c.value
		raw, _ := rlp.EncodeToBytes(copyFields)
		if _, _, err := parse(raw); err == nil {
			t.Fatalf("accepted invalid field %d", c.index)
		}
	}
}

func TestFixtureConsecutiveProofsUseStableAncestry(t *testing.T) {
	now := uint64(1795900000000)
	f, e := NewFixture(now)
	if e != nil {
		t.Fatal(e)
	}
	client := f.State
	for i := 0; i < 3; i++ {
		p, e := f.Produce(ExecutionRoots{crypto.Keccak256Hash([]byte("s")), crypto.Keccak256Hash([]byte("t")), crypto.Keccak256Hash([]byte("r"))}, now+uint64(i)*3000)
		if e != nil {
			t.Fatal(e)
		}
		client, _, e = AdvanceStableAt(client, p.Headers, p.Wanted, now+uint64(i)*3000, 86400000, 0)
		if e != nil {
			t.Fatal(e)
		}
		if client.Head.Hash != p.After.Head.Hash || client.Head.Number != p.Wanted {
			t.Fatal("unstable fixture")
		}
	}
}
