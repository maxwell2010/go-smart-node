//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtjson "github.com/cometbft/cometbft/libs/json"
	cmttypes "github.com/cometbft/cometbft/types"
	"io"
)

const cusdtSnapshotSchema = "CUSDT_PROFILE_FULL_SDK_SNAPSHOT_V1"
const maxCUSDTProfileSnapshot = 256 << 20

type cusdtProfileSnapshot struct {
	Schema        string         `json:"schema"`
	ChainID       string         `json:"chain_id"`
	GenesisSHA256 string         `json:"genesis_sha256"`
	Height        uint64         `json:"height"`
	AppHash       []byte         `json:"app_hash"`
	Descriptor    *abci.Snapshot `json:"descriptor"`
	Chunks        [][]byte       `json:"chunks"`
}

// The checkpoint bytes must be pinned by an independent trusted caller, not the
// portable snapshot. This verifies the actual H+1 commit and extracts H root.
func CUSDTProfileSnapshotAnchor(raw []byte, trustedSHA string) (*cmttypes.LightBlock, error) {
	sum := sha256.Sum256(raw)
	if len(raw) > 4<<20 || len(trustedSHA) != 64 || hex.EncodeToString(sum[:]) != trustedSHA {
		return nil, errors.New("snapshot checkpoint external pin")
	}
	var lb cmttypes.LightBlock
	if err := cmtjson.Unmarshal(raw, &lb); err != nil {
		return nil, err
	}
	if err := lb.ValidateBasic(bridgeLabChain); err != nil {
		return nil, err
	}
	if lb.Height <= 1 || len(lb.AppHash) != 32 {
		return nil, errors.New("snapshot checkpoint height/root")
	}
	if err := lb.ValidatorSet.VerifyCommitLight(bridgeLabChain, lb.Commit.BlockID, lb.Height, lb.Commit); err != nil {
		return nil, err
	}
	return &lb, nil
}
func snapshotGenesisHash(h string) bool {
	v, e := hex.DecodeString(h)
	return e == nil && len(v) == 32 && hex.EncodeToString(v) == h
}
func validateCUSDTProfileSnapshot(b *cusdtProfileSnapshot, lb *cmttypes.LightBlock, genesisSHA string) error {
	if lb == nil || lb.Header == nil || !snapshotGenesisHash(genesisSHA) || b.Schema != cusdtSnapshotSchema || b.ChainID != bridgeLabChain || lb.ChainID != bridgeLabChain || b.GenesisSHA256 != genesisSHA || b.Height == 0 || b.Height != uint64(lb.Height-1) || !bytes.Equal(b.AppHash, lb.AppHash) || b.Descriptor == nil || b.Descriptor.Height != b.Height || b.Descriptor.Chunks == 0 || b.Descriptor.Chunks > 256 || int(b.Descriptor.Chunks) != len(b.Chunks) {
		return errors.New("snapshot domain/height/root/descriptor mismatch")
	}
	total := 0
	for _, c := range b.Chunks {
		if len(c) == 0 || len(c) > 16<<20 {
			return errors.New("snapshot chunk bounds")
		}
		total += len(c)
		if total > maxCUSDTProfileSnapshot {
			return errors.New("snapshot aggregate bounds")
		}
	}
	return nil
}
func (app *App) ExportCUSDTProfileSnapshot(lb *cmttypes.LightBlock, genesisSHA string) ([]byte, error) {
	if app.chainID != bridgeLabChain || lb == nil || app.LastBlockHeight() < lb.Height-1 {
		return nil, errors.New("snapshot requires exact committed isolated height")
	}
	if app.LastBlockHeight() != lb.Height-1 {
		if err := app.LoadHeight(lb.Height - 1); err != nil {
			return nil, err
		}
	}
	id := app.LastCommitID()
	if !bytes.Equal(id.Hash, lb.AppHash) {
		return nil, errors.New("snapshot source root differs from signed checkpoint")
	}
	if err := app.loadCommittedState(); err != nil {
		return nil, err
	}
	_, err := app.SnapshotManager().Create(uint64(id.Version))
	if err != nil {
		return nil, err
	}
	list, err := app.ListSnapshots(&abci.RequestListSnapshots{})
	if err != nil {
		return nil, err
	}
	var desc *abci.Snapshot
	for _, s := range list.Snapshots {
		if s.Height == uint64(id.Version) {
			desc = s
			break
		}
	}
	if desc == nil {
		return nil, errors.New("snapshot descriptor absent")
	}
	b := cusdtProfileSnapshot{Schema: cusdtSnapshotSchema, ChainID: bridgeLabChain, GenesisSHA256: genesisSHA, Height: uint64(id.Version), AppHash: id.Hash, Descriptor: desc}
	for i := uint32(0); i < desc.Chunks; i++ {
		c, e := app.LoadSnapshotChunk(&abci.RequestLoadSnapshotChunk{Height: desc.Height, Format: desc.Format, Chunk: i})
		if e != nil {
			return nil, e
		}
		b.Chunks = append(b.Chunks, c.Chunk)
	}
	if err := validateCUSDTProfileSnapshot(&b, lb, genesisSHA); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	if len(encoded) > maxCUSDTProfileSnapshot {
		return nil, errors.New("snapshot encoded aggregate bounds")
	}
	return encoded, nil
}
func (app *App) ImportCUSDTProfileSnapshot(raw []byte, lb *cmttypes.LightBlock, genesis GenesisState, genesisSHA string) error {
	if len(raw) > maxCUSDTProfileSnapshot || app.chainID != bridgeLabChain || app.LastBlockHeight() != 0 || app.LastCommitID().Version != 0 {
		return errors.New("snapshot import requires empty isolated application")
	}
	var b cusdtProfileSnapshot
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&b); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("snapshot trailing JSON")
	}
	// Canonical encoding rejects duplicate fields, alternate aliases and padding.
	canonical, _ := json.Marshal(b)
	if !bytes.Equal(raw, canonical) {
		return errors.New("snapshot noncanonical envelope")
	}
	if err := validateCUSDTProfileSnapshot(&b, lb, genesisSHA); err != nil {
		return err
	}
	if err := app.PrepareStateSyncGenesis(genesis); err != nil {
		return err
	}
	if err := app.restoreCUSDTProfileSnapshot(&b); err != nil {
		return err
	}
	return app.loadCommittedState()
}
func (app *App) restoreCUSDTProfileSnapshot(b *cusdtProfileSnapshot) error {
	offer, e := app.OfferSnapshot(&abci.RequestOfferSnapshot{Snapshot: b.Descriptor, AppHash: b.AppHash})
	if e != nil {
		return e
	}
	if offer.Result != abci.ResponseOfferSnapshot_ACCEPT {
		return errors.New("snapshot offer rejected")
	}
	for i, c := range b.Chunks {
		r, e := app.ApplySnapshotChunk(&abci.RequestApplySnapshotChunk{Index: uint32(i), Chunk: c})
		if e != nil {
			return e
		}
		if r.Result != abci.ResponseApplySnapshotChunk_ACCEPT {
			return errors.New("snapshot chunk/import attestation rejected")
		}
	}
	if id := app.LastCommitID(); id.Version != int64(b.Height) || !bytes.Equal(id.Hash, b.AppHash) {
		return errors.New("snapshot restored root/height mismatch")
	}
	return nil
}
