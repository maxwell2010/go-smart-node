package bsc

// Synthetic consensus-format fixture producer. Private validator keys exist only
// in memory. This is NOT a BSC node, transaction executor, relay authority or
// production signing service. Native code must independently verify every QC.
import (
	"crypto/ecdsa"
	"crypto/rand"
	"encoding/json"
	"errors"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	blst "github.com/supranational/blst/bindings/go"
	"math/big"
	"sort"
)

type ExecutionRoots struct{ StateRoot, TxRoot, ReceiptRoot common.Hash }
type FixtureProducer struct {
	State   State
	source  State // includes source carrier tail; never a persisted client snapshot
	members []fixtureMember
}
type fixtureMember struct {
	v     Validator
	ecdsa *ecdsa.PrivateKey
	bls   *blst.SecretKey
}
type FixtureProof struct {
	Kind    string
	Before  State
	Headers [][]byte
	Wanted  uint64
	Roots   Roots
	After   State
}

func NewFixture(nowMillis uint64) (*FixtureProducer, error) {
	if nowMillis < 10000 {
		return nil, errors.New("fixture clock")
	}
	f := &FixtureProducer{}
	for i := 0; i < 4; i++ {
		ec, e := crypto.GenerateKey()
		if e != nil {
			return nil, e
		}
		seed := make([]byte, 32)
		if _, e = rand.Read(seed); e != nil {
			return nil, e
		}
		sk := blst.KeyGen(seed)
		var pk [48]byte
		copy(pk[:], new(blst.P1Affine).From(sk).Compress())
		f.members = append(f.members, fixtureMember{Validator{crypto.PubkeyToAddress(ec.PublicKey), pk}, ec, sk})
	}
	sort.Slice(f.members, func(i, j int) bool { return string(f.members[i].v.Address[:]) < string(f.members[j].v.Address[:]) })
	empty := crypto.Keccak256Hash([]byte{0x80})
	gen, e := f.makeHeader(Header{}, 0, nowMillis-10000, ExecutionRoots{empty, empty, empty}, nil)
	if e != nil {
		return nil, e
	}
	vv := []Validator{}
	for _, m := range f.members {
		vv = append(vv, m.v)
	}
	f.State, e = New(31337, gen.Hash, gen.Raw, gen.Hash, vv, 1)
	f.source = f.State
	return f, e
}
func (f *FixtureProducer) makeHeader(parent Header, n, millis uint64, roots ExecutionRoots, att []byte) (Header, error) {
	m := f.members[n%uint64(len(f.members))]
	extra := append(make([]byte, 32), att...)
	extra = append(extra, make([]byte, 65)...)
	fields := []interface{}{parent.Hash, crypto.Keccak256Hash([]byte{0xc0}), m.v.Address, roots.StateRoot, roots.TxRoot, roots.ReceiptRoot, make([]byte, 256), uint64(2), n, uint64(30000000), uint64(0), millis / 1000, extra, common.BigToHash(new(big.Int).SetUint64(millis % 1000)), make([]byte, 8), uint64(0), crypto.Keccak256Hash([]byte{0x80}), uint64(0), uint64(0), common.Hash{}, common.Hash{}}
	signed := append([]interface{}{uint64(31337)}, fields...)
	signed[13] = extra[:len(extra)-65]
	encoded, e := rlp.EncodeToBytes(signed)
	if e != nil {
		return Header{}, e
	}
	seal, e := crypto.Sign(crypto.Keccak256(encoded), m.ecdsa)
	if e != nil {
		return Header{}, e
	}
	copy(extra[len(extra)-65:], seal)
	fields[12] = extra
	raw, e := rlp.EncodeToBytes(fields)
	if e != nil {
		return Header{}, e
	}
	h, _, e := parse(raw)
	return h, e
}
func (f *FixtureProducer) Produce(roots ExecutionRoots, nowMillis uint64) (FixtureProof, error) {
	var result FixtureProof
	if f.source.Head.Number+3 >= 1000 {
		return result, errors.New("fixture epoch exhausted")
	}
	raw, _ := json.Marshal(f.source)
	var temporary State
	_ = json.Unmarshal(raw, &temporary)
	headers := [][]byte{}
	wanted := temporary.Head.Number + 1
	empty := crypto.Keccak256Hash([]byte{0x80})
	for i := 0; i < 3; i++ {
		parent := temporary.Head
		var vote []byte
		if temporary.Justified.Number < parent.Number {
			v := Vote{temporary.Justified.Number, temporary.Justified.Hash, parent.Number, parent.Hash}
			data, _ := rlp.EncodeToBytes(v)
			sigs := []*blst.P2Affine{}
			for j := 0; j < 3; j++ {
				sigs = append(sigs, new(blst.P2Affine).Sign(f.members[j].bls, crypto.Keccak256(data), dst))
			}
			agg := new(blst.P2Aggregate)
			if !agg.Aggregate(sigs, true) {
				return result, errors.New("fixture aggregation")
			}
			a := Attestation{Bitmap: 7, Data: &v}
			copy(a.Signature[:], agg.ToAffine().Compress())
			vote, _ = rlp.EncodeToBytes(a)
		}
		er := roots
		if i > 0 {
			er.TxRoot = empty
			er.ReceiptRoot = empty
		}
		millis := parent.Millis + 450
		if millis > nowMillis {
			return result, errors.New("fixture must wait for source block time")
		}
		h, e := f.makeHeader(parent, parent.Number+1, millis, er, vote)
		if e != nil {
			return result, e
		}
		if e = temporary.add(h.Raw); e != nil {
			return result, e
		}
		headers = append(headers, h.Raw)
	}
	next, _, e := AdvanceAt(f.source, headers, wanted, nowMillis, 86400000, 0)
	if e != nil {
		return result, e
	}
	// Repeat the earlier unfinalized carrier ancestry because a safe native
	// client intentionally discarded it after the previous finalized anchor.
	full := [][]byte{}
	for n := f.State.Head.Number + 1; n <= f.source.Head.Number; n++ {
		h, ok := f.source.Headers[n]
		if !ok {
			return result, errors.New("fixture missing carrier ancestry")
		}
		full = append(full, h.Raw)
	}
	full = append(full, headers...)
	stable, verified, e := AdvanceStableAt(f.State, full, wanted, nowMillis, 86400000, 0)
	if e != nil {
		return result, e
	}
	result = FixtureProof{"SYNTHETIC_BSC_CONSENSUS_WITH_REAL_BLS_NOT_LIVE_BSC", f.State, full, wanted, verified, stable}
	f.source = next
	f.State = stable
	return result, nil
}
