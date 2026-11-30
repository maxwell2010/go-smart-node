// Package bsc implements a bounded current Parlia finality proof predicate.
// State is trusted consensus state, NOT a field supplied in relayer requests.
// This does not execute BSC transactions. Safety assumes a BSC-honest quorum
// votes only for valid executed blocks. Initial keys must have trusted BSC PoP
// registration. Source rules pinned to v1.8.2 /54afaff4... .
package bsc

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	blst "github.com/supranational/blst/bindings/go"
)

const Profile = "BSC_V182_FERMI_PASTEUR_QC_V1"
const Upstream = "54afaff4da31ac9e49ba646a4f65104edac5a2f3"

var dst = []byte("BLS_SIG_BLS12381G2_XMD:SHA-256_SSWU_RO_POP_")

type Validator struct {
	Address common.Address
	BLS     [48]byte
}
type Header struct {
	Number, Millis                               uint64
	Hash, Parent, StateRoot, TxRoot, ReceiptRoot common.Hash
	Raw                                          []byte
	Extra                                        []byte
	Coinbase                                     common.Address
	Difficulty                                   uint64
}
type Pending struct {
	Epoch, Activation uint64
	HeaderHash        common.Hash
	Validators        []Validator
	TurnLength        uint64
	Authorized        bool
}
type State struct {
	Profile     string
	ChainID     uint64
	GenesisHash common.Hash
	// Pinned fork interval excludes Jenner and unknown future formats.
	MinTime, MaxTime        uint64
	EpochLength, TurnLength uint64
	Head                    Header
	Justified               Header
	Finalized               *Header
	KnownFinalized          *Header // certificate learned later; does not alter as-of-head protocol context
	Validators              []Validator
	Previous                []Validator
	PreviousActivation      uint64
	Pending                 *Pending
	Recent                  map[uint64]common.Address
	Headers                 map[uint64]Header
}
type Vote struct {
	SourceNumber uint64
	SourceHash   common.Hash
	TargetNumber uint64
	TargetHash   common.Hash
}
type Attestation struct {
	Bitmap    uint64
	Signature [96]byte
	Data      *Vote
	Extra     []byte
}
type Roots struct {
	ChainID                                                uint64
	GenesisHash, BlockHash, StateRoot, TxRoot, ReceiptRoot common.Hash
	Height                                                 uint64
}

func uint64RLP(b []byte) (uint64, error) {
	if len(b) > 8 || (len(b) > 0 && b[0] == 0) {
		return 0, errors.New("noncanonical uint64")
	}
	return new(big.Int).SetBytes(b).Uint64(), nil
}
func parse(raw []byte) (Header, [][]byte, error) {
	var h Header
	var f [][]byte
	if len(raw) == 0 || len(raw) > 65536 {
		return h, nil, errors.New("header size")
	}
	if err := rlp.DecodeBytes(raw, &f); err != nil {
		return h, nil, err
	}
	if len(f) != 21 {
		return h, nil, errors.New("unsupported header fork: requires Fermi/Pasteur 21 fields")
	}
	for _, x := range []struct{ i, n int }{{0, 32}, {1, 32}, {2, 20}, {3, 32}, {4, 32}, {5, 32}, {6, 256}, {13, 32}, {14, 8}, {16, 32}, {19, 32}, {20, 32}} {
		if len(f[x.i]) != x.n {
			return h, nil, errors.New("header field width")
		}
	}
	if len(f[12]) < 97 || len(f[12]) > 8192 {
		return h, nil, errors.New("extra bounds")
	}
	n, e := uint64RLP(f[8])
	if e != nil {
		return h, nil, e
	}
	t, e := uint64RLP(f[11])
	if e != nil {
		return h, nil, e
	}
	d, e := uint64RLP(f[7])
	if e != nil || d < 1 || d > 2 {
		return h, nil, errors.New("difficulty")
	}
	mix := new(big.Int).SetBytes(f[13])
	if !mix.IsUint64() || mix.Uint64() >= 1000 || t > (^uint64(0)-999)/1000 {
		return h, nil, errors.New("millisecond timestamp")
	}
	if !bytes.Equal(f[1], crypto.Keccak256([]byte{0xc0})) || !bytes.Equal(f[14], make([]byte, 8)) {
		return h, nil, errors.New("Parlia uncle/nonce")
	}
	// Current Parlia does not process withdrawals or a beacon-chain parent.
	if !bytes.Equal(f[16], crypto.Keccak256([]byte{0x80})) || !bytes.Equal(f[19], make([]byte, 32)) {
		return h, nil, errors.New("Parlia withdrawals/beacon root")
	}
	if len(f[15]) > 32 || (len(f[15]) > 0 && f[15][0] == 0) {
		return h, nil, errors.New("noncanonical base fee")
	}
	for _, i := range []int{17, 18} {
		if _, err := uint64RLP(f[i]); err != nil {
			return h, nil, errors.New("noncanonical blob gas")
		}
	}
	gas, e := uint64RLP(f[9])
	if e != nil || gas < 5000 || gas > 1<<63-1 {
		return h, nil, errors.New("gas limit bounds")
	}
	used, e := uint64RLP(f[10])
	if e != nil || used > gas {
		return h, nil, errors.New("gas bounds")
	}
	h = Header{n, t*1000 + mix.Uint64(), crypto.Keccak256Hash(raw), common.BytesToHash(f[0]), common.BytesToHash(f[3]), common.BytesToHash(f[4]), common.BytesToHash(f[5]), append([]byte{}, raw...), append([]byte{}, f[12]...), common.BytesToAddress(f[2]), d}
	return h, f, nil
}
func validateSet(v []Validator) error {
	if len(v) == 0 || len(v) > 64 {
		return errors.New("validator count")
	}
	seen := map[[48]byte]bool{}
	for i, x := range v {
		if i > 0 && bytes.Compare(v[i-1].Address[:], x.Address[:]) >= 0 {
			return errors.New("validator order/duplicate")
		}
		p := new(blst.P1Affine).Uncompress(x.BLS[:])
		if p == nil || !p.KeyValidate() || seen[x.BLS] {
			return errors.New("invalid/duplicate registered BLS key")
		}
		seen[x.BLS] = true
	}
	return nil
}

// New establishes a trusted justified checkpoint. It is not automatically
// finalized. The initial validator registration and exact checkpoint hash must
// be pinned in immutable bridge genesis/config, not accepted from a proof.
func New(chain uint64, genesis common.Hash, checkpoint []byte, pin common.Hash, validators []Validator, turn uint64) (State, error) {
	h, _, err := parse(checkpoint)
	if err != nil {
		return State{}, err
	}
	if chain == 0 || genesis == (common.Hash{}) || h.Hash != pin || turn == 0 || turn > 64 {
		return State{}, errors.New("invalid trust domain")
	}
	if err = validateSet(validators); err != nil {
		return State{}, err
	}
	// If bootstrap is not at genesis, a pinned valid recent-signer context is
	// required by NewFromSnapshot below. New is limited to synthetic genesis.
	if h.Number != 0 {
		return State{}, errors.New("use NewFromSnapshot for non-genesis checkpoint")
	}
	if genesis != h.Hash {
		return State{}, errors.New("genesis hash is not checkpoint zero")
	}
	return State{Profile: Profile, ChainID: chain, GenesisHash: genesis, MinTime: 1787625000, MaxTime: 1796697000, EpochLength: 1000, TurnLength: turn, Head: h, Justified: h, Validators: append([]Validator{}, validators...), Recent: map[uint64]common.Address{}, Headers: map[uint64]Header{h.Number: h}}, nil
}

// NewFromSnapshot requires an out-of-band pinned complete locally trusted state.
// The hash is SHA256 over JSON bytes; pin MUST come from immutable configuration.
func NewFromSnapshot(raw []byte, pin [32]byte) (State, error) {
	var s State
	if len(raw) > 4<<20 || sha256.Sum256(raw) != pin {
		return s, errors.New("snapshot pin")
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, err
	}
	if err := s.validate(); err != nil {
		return s, err
	}
	return s, nil
}
func sameHeader(a, b Header) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}
func (s State) validate() error {
	if s.Profile != Profile || s.ChainID == 0 || s.GenesisHash == (common.Hash{}) || s.EpochLength != 1000 || s.TurnLength == 0 || s.TurnLength > 64 || s.MinTime != 1787625000 || s.MaxTime != 1796697000 {
		return errors.New("unsupported trusted profile")
	}
	if err := validateSet(s.Validators); err != nil {
		return err
	}
	h, _, e := parse(s.Head.Raw)
	if e != nil || h.Hash != s.Head.Hash {
		return errors.New("corrupt head")
	}
	if s.Headers == nil || s.Recent == nil || len(s.Headers) > 261 || len(s.Recent) > 4096 {
		return errors.New("missing/oversized persisted context")
	}
	if x, ok := s.Headers[s.Justified.Number]; !ok || !sameHeader(x, s.Justified) {
		return errors.New("corrupt justified context")
	}
	for n, x := range s.Headers {
		h, _, err := parse(x.Raw)
		if err != nil || h.Number != n {
			return errors.New("corrupt retained header")
		}
		a, _ := json.Marshal(h)
		b, _ := json.Marshal(x)
		if !bytes.Equal(a, b) {
			return errors.New("retained header fields differ from RLP")
		}
	}
	if x, ok := s.Headers[s.Head.Number]; !ok || !sameHeader(x, s.Head) {
		return errors.New("head missing from context")
	}
	if s.Finalized != nil {
		if x, ok := s.Headers[s.Finalized.Number]; !ok || !sameHeader(x, *s.Finalized) || s.Finalized.Number > s.Justified.Number {
			return errors.New("corrupt finalized context")
		}
	}
	if s.KnownFinalized != nil {
		if x, ok := s.Headers[s.KnownFinalized.Number]; !ok || !sameHeader(x, *s.KnownFinalized) || x.Number > s.Head.Number {
			return errors.New("corrupt known-finalized anchor")
		}
	}
	if s.Previous != nil {
		if err := validateSet(s.Previous); err != nil {
			return err
		}
	}
	for n, a := range s.Recent {
		if n > s.Head.Number {
			return errors.New("future recent signer")
		}
		found := false
		for _, v := range s.Validators {
			if a == v.Address {
				found = true
				break
			}
		}
		if !found {
			return errors.New("unknown recent signer")
		}
	}
	if s.Pending != nil {
		epoch, ok := s.Headers[s.Pending.Epoch]
		expectedActivation := s.Pending.Epoch + (uint64(len(s.Validators)/2+1) * s.TurnLength) - 1
		if !ok || epoch.Hash != s.Pending.HeaderHash || s.Pending.Epoch%s.EpochLength != 0 || s.Pending.Epoch > s.Head.Number || s.Pending.Activation != expectedActivation || s.Head.Number > s.Pending.Activation {
			return errors.New("corrupt pending epoch context")
		}
		certified := s.highestFinalized() != nil && s.highestFinalized().Number >= s.Pending.Epoch
		if s.Pending.Authorized != certified {
			return errors.New("pending epoch authorization mismatch")
		}
		if err := validateSet(s.Pending.Validators); err != nil {
			return err
		}
		if s.Pending.Activation < s.Pending.Epoch || s.Pending.TurnLength == 0 || s.Pending.TurnLength > 64 {
			return errors.New("corrupt pending epoch")
		}
	}
	return nil
}

// Advance is atomic: errors leave caller State untouched. Callers persist the
// returned state only inside the same consensus cache transaction as bridge mint.
func Advance(trusted State, rawHeaders [][]byte, wanted uint64) (State, Roots, error) {
	var roots Roots
	if err := proofBounds(rawHeaders); err != nil {
		return trusted, roots, err
	}
	if err := trusted.validate(); err != nil {
		return trusted, roots, err
	}
	if len(rawHeaders) == 0 || len(rawHeaders) > 128 {
		return trusted, roots, errors.New("proof header count")
	}
	raw, _ := json.Marshal(trusted)
	var s State
	if err := json.Unmarshal(raw, &s); err != nil {
		return trusted, roots, err
	}
	for _, raw := range rawHeaders {
		if err := s.add(raw); err != nil {
			return trusted, roots, err
		}
	}
	if s.highestFinalized() == nil || wanted > s.highestFinalized().Number {
		return trusted, roots, errors.New("block not finalized")
	}
	h, ok := s.Headers[wanted]
	if !ok {
		return trusted, roots, errors.New("finalized root unavailable")
	}
	roots = Roots{s.ChainID, s.GenesisHash, h.Hash, h.StateRoot, h.TxRoot, h.ReceiptRoot, h.Number}
	return s, roots, nil
}
func (s *State) add(raw []byte) error {
	h, f, err := parse(raw)
	if err != nil {
		return err
	}
	if h.Number != s.Head.Number+1 || h.Parent != s.Head.Hash {
		return errors.New("ancestry/replay")
	}
	if h.Millis/1000 < s.MinTime || h.Millis/1000 >= s.MaxTime {
		return errors.New("unsupported fork time")
	}
	if h.Millis < s.Head.Millis+450 {
		return errors.New("block interval")
	}
	// An advertised set is not authoritative merely because a producer included
	// it. Old-set finality must authorize it before the exact activation point.
	if s.Pending != nil && s.Head.Number >= s.Pending.Activation {
		if !s.Pending.Authorized {
			return errors.New("UNFINALIZED_VALIDATOR_TRANSITION")
		}
		s.Previous = s.Validators
		s.PreviousActivation = s.Pending.Activation
		s.Validators = s.Pending.Validators
		s.TurnLength = s.Pending.TurnLength
		s.Pending = nil
		s.Recent = map[uint64]common.Address{}
	}
	seal := h.Extra[len(h.Extra)-65:]
	if seal[64] > 1 || !crypto.ValidateSignatureValues(seal[64], new(big.Int).SetBytes(seal[:32]), new(big.Int).SetBytes(seal[32:64]), true) {
		return errors.New("invalid producer seal")
	}
	f[12] = f[12][:len(f[12])-65]
	signFields := make([]interface{}, 0, 22)
	signFields = append(signFields, s.ChainID)
	for _, v := range f {
		signFields = append(signFields, v)
	}
	encoded, _ := rlp.EncodeToBytes(signFields)
	pub, err := crypto.SigToPub(crypto.Keccak256(encoded), seal)
	if err != nil {
		return err
	}
	signer := crypto.PubkeyToAddress(*pub)
	idx := sort.Search(len(s.Validators), func(i int) bool { return bytes.Compare(s.Validators[i].Address[:], signer[:]) >= 0 })
	if idx == len(s.Validators) || s.Validators[idx].Address != signer || signer != h.Coinbase {
		return errors.New("unauthorized producer")
	}
	inturn := s.Validators[h.Number/s.TurnLength%uint64(len(s.Validators))].Address
	if (signer == inturn) != (h.Difficulty == 2) {
		return errors.New("in/out turn difficulty")
	}
	history := (uint64(len(s.Validators)/2+1) * s.TurnLength) - 1
	count := uint64(0)
	for n, a := range s.Recent {
		if n+history < h.Number {
			delete(s.Recent, n)
		} else if a == signer {
			count++
		}
	}
	if count >= s.TurnLength {
		return errors.New("recent producer limit")
	}
	extra := h.Extra[32 : len(h.Extra)-65]
	if h.Number%s.EpochLength == 0 {
		if s.Pending != nil {
			return errors.New("pending validator transition")
		}
		if len(extra) < 2 {
			return errors.New("epoch keys missing")
		}
		n := int(extra[0])
		offset := 1 + n*68
		if n == 0 || n > 64 || len(extra) < offset+1 {
			return errors.New("epoch layout")
		}
		vv := make([]Validator, n)
		for i := range vv {
			copy(vv[i].Address[:], extra[1+i*68:1+i*68+20])
			copy(vv[i].BLS[:], extra[1+i*68+20:1+(i+1)*68])
		}
		if err = validateSet(vv); err != nil {
			return err
		}
		turn := uint64(extra[offset])
		if turn == 0 || turn > 64 {
			return errors.New("epoch turn length")
		}
		s.Pending = &Pending{Epoch: h.Number, Activation: h.Number + history, HeaderHash: h.Hash, Validators: vv, TurnLength: turn}
		extra = extra[offset+1:]
	}
	if len(extra) > 0 {
		var a Attestation
		if err = rlp.DecodeBytes(extra, &a); err != nil {
			return err
		}
		if a.Data == nil || len(a.Extra) > 256 {
			return errors.New("vote layout")
		}
		v := a.Data
		if v.SourceNumber != s.Justified.Number || v.SourceHash != s.Justified.Hash || v.SourceNumber >= v.TargetNumber {
			return errors.New("vote source")
		}
		target, ok := s.Headers[v.TargetNumber]
		if !ok || target.Hash != v.TargetHash || h.Number-v.TargetNumber < 1 || h.Number-v.TargetNumber > 3 {
			return errors.New("vote target ancestor")
		}
		vv := s.Validators
		if s.Previous != nil && v.TargetNumber-1 < s.PreviousActivation {
			vv = s.Previous
		}
		if len(vv) < 64 && a.Bitmap>>len(vv) != 0 {
			return errors.New("bitmap bounds")
		}
		pks := []*blst.P1Affine{}
		for i, x := range vv {
			if a.Bitmap&(uint64(1)<<i) != 0 {
				pks = append(pks, new(blst.P1Affine).Uncompress(x.BLS[:]))
			}
		}
		if len(pks) < (2*len(vv)+2)/3 {
			return errors.New("vote quorum")
		}
		data, _ := rlp.EncodeToBytes(v)
		sig := new(blst.P2Affine).Uncompress(a.Signature[:])
		if sig == nil || !sig.SigValidate(true) || !sig.FastAggregateVerify(true, pks, crypto.Keccak256(data), dst) {
			return errors.New("BLS aggregate")
		}
		if v.SourceNumber+1 == v.TargetNumber {
			copy := s.Justified
			s.Finalized = &copy
		}
		s.Justified = target
	}
	s.Headers[h.Number] = h
	s.Head = h
	s.Recent[h.Number] = signer
	if s.Finalized != nil {
		for n := range s.Recent {
			if n <= s.Finalized.Number {
				delete(s.Recent, n)
			}
		}
	}
	if s.Pending != nil && s.highestFinalized() != nil && s.highestFinalized().Number >= s.Pending.Epoch {
		epoch, ok := s.Headers[s.Pending.Epoch]
		if !ok || epoch.Hash != s.Pending.HeaderHash {
			return errors.New("epoch finality link")
		}
		s.Pending.Authorized = true
	}
	// Bounded retained ancestry; final roots older than this need a separate
	// authenticated backfill proof. Never silently trust an omitted old header.
	for n := range s.Headers {
		if n+256 < h.Number && n != s.Justified.Number && (s.Finalized == nil || n != s.Finalized.Number) && (s.KnownFinalized == nil || n != s.KnownFinalized.Number) && (s.Pending == nil || n != s.Pending.Epoch) {
			delete(s.Headers, n)
		}
	}
	return nil
}

// RootsAt reads an already authenticated retained finalized root. Useful for
// multiple transfers in one block; it never accepts a root from the proof caller.
func RootsAt(s State, wanted uint64) (Roots, error) {
	var zero Roots
	if err := s.validate(); err != nil {
		return zero, err
	}
	if s.highestFinalized() == nil || wanted > s.highestFinalized().Number {
		return zero, errors.New("block not finalized")
	}
	h, ok := s.Headers[wanted]
	if !ok {
		return zero, errors.New("retained finalized root missing")
	}
	return Roots{s.ChainID, s.GenesisHash, h.Hash, h.StateRoot, h.TxRoot, h.ReceiptRoot, h.Number}, nil
}
func (s State) String() string {
	return fmt.Sprintf("%s head=%d justified=%d", s.Profile, s.Head.Number, s.Justified.Number)
}

// AdvanceAt is the on-node entrypoint: nowMillis is trusted SDK block time,
// and trustPeriod/maxFutureDrift are immutable profile policy, never proof input.
// Advance alone is for offline/differential fixtures without a chain clock.
func AdvanceAt(trusted State, headers [][]byte, wanted, nowMillis, trustPeriodMillis, maxFutureDrift uint64) (State, Roots, error) {
	var zero Roots
	if err := proofBounds(headers); err != nil {
		return trusted, zero, err
	}
	if trustPeriodMillis == 0 || maxFutureDrift > 1000 || nowMillis > ^uint64(0)-maxFutureDrift {
		return trusted, zero, errors.New("invalid trusted clock policy")
	}
	if trusted.Head.Millis > nowMillis+maxFutureDrift || nowMillis > trusted.Head.Millis && nowMillis-trusted.Head.Millis > trustPeriodMillis {
		return trusted, zero, errors.New("trusted checkpoint expired/future")
	}
	for _, raw := range headers {
		h, _, err := parse(raw)
		if err != nil {
			return trusted, zero, err
		}
		if h.Millis > nowMillis+maxFutureDrift {
			return trusted, zero, errors.New("future header")
		}
	}
	return Advance(trusted, headers, wanted)
}

func (s State) highestFinalized() *Header {
	h := s.Finalized
	if s.KnownFinalized != nil && (h == nil || s.KnownFinalized.Number > h.Number) {
		h = s.KnownFinalized
	}
	return h
}
func proofBounds(headers [][]byte) error {
	if len(headers) == 0 || len(headers) > 128 {
		return errors.New("proof header count")
	}
	total := 0
	for _, h := range headers {
		if len(h) == 0 || len(h) > 65536 {
			return errors.New("header size")
		}
		total += len(h)
		if total > 2<<20 {
			return errors.New("aggregate header size")
		}
	}
	return nil
}

// AdvanceStableAt persists only a finalized anchor snapshot. Unfinalized carrier
// headers are discarded, so a valid later canonical carrier branch remains usable.
// KnownFinalized records the later certificate without altering as-of-anchor
// protocol Justified/Finalized/recent-signer context.
func AdvanceStableAt(trusted State, headers [][]byte, wanted, nowMillis, period, drift uint64) (State, Roots, error) {
	var zero Roots
	if err := proofBounds(headers); err != nil {
		return trusted, zero, err
	}
	next, roots, err := AdvanceAt(trusted, headers, wanted, nowMillis, period, drift)
	if err != nil {
		return trusted, zero, err
	}
	anchor := next.highestFinalized()
	if anchor == nil {
		return trusted, zero, errors.New("no finalized anchor")
	}
	raw, _ := json.Marshal(trusted)
	var stable State
	_ = json.Unmarshal(raw, &stable)
	if stable.Head.Number > anchor.Number {
		return trusted, zero, errors.New("trusted state must already be stable")
	}
	for _, raw := range headers {
		h, _, err := parse(raw)
		if err != nil {
			return trusted, zero, err
		}
		if h.Number > anchor.Number {
			break
		}
		if err = stable.add(raw); err != nil {
			return trusted, zero, err
		}
	}
	if stable.Head.Hash != anchor.Hash {
		return trusted, zero, errors.New("final anchor not on proof ancestry")
	}
	copy := *anchor
	stable.KnownFinalized = &copy
	if stable.Pending != nil {
		stable.Pending.Authorized = copy.Number >= stable.Pending.Epoch
	}
	if err := stable.validate(); err != nil {
		return trusted, zero, err
	}
	return stable, roots, nil
}

// Backfill authenticates old headers through parent-hash ancestry into an anchor
// already loaded from trusted consensus KV. The anchor is NOT proof input.
// Chunked backfill anchors can be cached for arbitrarily old deposit recovery.
func Backfill(anchor Roots, ancestors [][]byte, wanted uint64) (Roots, error) {
	var zero Roots
	if err := proofBounds(ancestors); err != nil {
		return zero, err
	}
	var previous *Header
	var result *Header
	for _, raw := range ancestors {
		h, _, err := parse(raw)
		if err != nil {
			return zero, err
		}
		if previous != nil && (h.Number != previous.Number+1 || h.Parent != previous.Hash) {
			return zero, errors.New("backfill ancestry")
		}
		if h.Number == wanted {
			copy := h
			result = &copy
		}
		copy := h
		previous = &copy
	}
	if previous == nil || previous.Number != anchor.Height || previous.Hash != anchor.BlockHash || result == nil {
		return zero, errors.New("backfill final anchor mismatch")
	}
	return Roots{anchor.ChainID, anchor.GenesisHash, result.Hash, result.StateRoot, result.TxRoot, result.ReceiptRoot, result.Number}, nil
}
