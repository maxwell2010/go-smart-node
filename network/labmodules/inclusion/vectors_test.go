package inclusion

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	ics23 "github.com/cosmos/ics23/go"
	"os"
	"testing"
)

func cosmosFixture(t *testing.T) ([]byte, []byte, []byte, []byte, *ics23.CommitmentProof, *ics23.CommitmentProof) {
	t.Helper()
	key, value, store := []byte("bridge/redeem/42"), []byte("PAID:recipient:77"), []byte("bridge")
	leaf := *ics23.IavlSpec.LeafSpec
	leaf.Prefix = []byte{0, 2, 2}
	sibling := &ics23.ExistenceProof{Key: []byte("bridge/redeem/43"), Value: []byte("LOCKED"), Leaf: &leaf}
	siblingRoot, err := sibling.Calculate()
	if err != nil {
		t.Fatal(err)
	}
	ep := &ics23.ExistenceProof{Key: key, Value: value, Leaf: &leaf, Path: []*ics23.InnerOp{{Hash: ics23.HashOp_SHA256, Prefix: []byte{2, 4, 2, 32}, Suffix: append([]byte{32}, siblingRoot...)}}}
	inner := &ics23.CommitmentProof{Proof: &ics23.CommitmentProof_Exist{Exist: ep}}
	innerRoot, err := ep.Calculate()
	if err != nil {
		t.Fatal(err)
	}
	outerLeaf := *ics23.TendermintSpec.LeafSpec
	bank := &ics23.ExistenceProof{Key: []byte("bank"), Value: bytes.Repeat([]byte{0x42}, 32), Leaf: &outerLeaf}
	bankRoot, err := bank.Calculate()
	if err != nil {
		t.Fatal(err)
	}
	outer := &ics23.CommitmentProof{Proof: &ics23.CommitmentProof_Exist{Exist: &ics23.ExistenceProof{Key: store, Value: innerRoot, Leaf: &outerLeaf, Path: []*ics23.InnerOp{{Hash: ics23.HashOp_SHA256, Prefix: append([]byte{1}, bankRoot...)}}}}}
	appHash, err := outer.GetExist().Calculate()
	if err != nil {
		t.Fatal(err)
	}
	return appHash, store, key, value, inner, outer
}
func TestNontrivialCosmosVector(t *testing.T) {
	root, store, key, value, inner, outer := cosmosFixture(t)
	if err := VerifyCosmosStore(root, store, key, value, inner, outer); err != nil {
		t.Fatal(err)
	}
	original := inner.GetExist().Leaf.Hash
	inner.GetExist().Leaf.Hash = ics23.HashOp_NO_HASH
	if err := VerifyCosmosStore(root, store, key, value, inner, outer); err == nil {
		t.Fatal("attacker-selected hash op accepted")
	}
	inner.GetExist().Leaf.Hash = original
	inner.GetExist().Path[0].Suffix[0] = 31
	if err := VerifyCosmosStore(root, store, key, value, inner, outer); err == nil {
		t.Fatal("malformed child encoding accepted")
	}
}
func TestExportVectors(t *testing.T) {
	filename := os.Getenv("INCLUSION_VECTOR_FILE")
	if filename == "" {
		t.Skip("explicit public vector export not requested")
	}
	roots, p, want := eventFixture(t)
	appHash, store, key, value, inner, outer := cosmosFixture(t)
	normalized := func(p *ics23.CommitmentProof) map[string]interface{} {
		e := p.GetExist()
		path := []map[string]string{}
		for _, op := range e.Path {
			path = append(path, map[string]string{"prefix": "0x" + hex.EncodeToString(op.Prefix), "suffix": "0x" + hex.EncodeToString(op.Suffix)})
		}
		return map[string]interface{}{"leafPrefix": "0x" + hex.EncodeToString(e.Leaf.Prefix), "path": path}
	}
	ib, _ := inner.Marshal()
	ob, _ := outer.Marshal()
	doc := map[string]interface{}{"status": "SYNTHETIC_REAL_CRYPTOGRAPHIC_INCLUSION_VECTORS_NOT_FINALITY", "event": map[string]interface{}{"Roots": roots, "Proof": p, "Expected": want}, "cosmos": map[string]interface{}{"appHash": "0x" + hex.EncodeToString(appHash), "store": "0x" + hex.EncodeToString(store), "key": "0x" + hex.EncodeToString(key), "value": "0x" + hex.EncodeToString(value), "inner": normalized(inner), "outer": normalized(outer), "innerProto": ib, "outerProto": ob}}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filename, append(raw, '\n'), 0644); err != nil {
		t.Fatal(err)
	}
}
