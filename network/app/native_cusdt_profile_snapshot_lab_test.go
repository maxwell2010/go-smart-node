//go:build mintcandy_bridge_lab && mintcandy_testnet

package app

import (
	"bytes"
	abci "github.com/cometbft/cometbft/abci/types"
	cmttypes "github.com/cometbft/cometbft/types"
	validatortypes "github.com/maxwell2010/go-smart-node/network/decimal/validator/types"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestCUSDTProfileSnapshotBounds(t *testing.T) {
	lb := &cmttypes.LightBlock{SignedHeader: &cmttypes.SignedHeader{Header: &cmttypes.Header{ChainID: bridgeLabChain, Height: 11, AppHash: bytes.Repeat([]byte{1}, 32)}}}
	g := strings.Repeat("a", 64)
	base := cusdtProfileSnapshot{Schema: cusdtSnapshotSchema, ChainID: bridgeLabChain, GenesisSHA256: g, Height: 10, AppHash: lb.AppHash, Descriptor: &abci.Snapshot{Height: 10, Chunks: 1}, Chunks: [][]byte{{1}}}
	require.NoError(t, validateCUSDTProfileSnapshot(&base, lb, g))
	for _, mutate := range []func(*cusdtProfileSnapshot){
		func(b *cusdtProfileSnapshot) { b.ChainID = "mintcandy_9905401-1" }, func(b *cusdtProfileSnapshot) { b.GenesisSHA256 = strings.Repeat("b", 64) }, func(b *cusdtProfileSnapshot) { b.Height = 9 }, func(b *cusdtProfileSnapshot) { b.AppHash = []byte{9} }, func(b *cusdtProfileSnapshot) { b.Schema = "AUDIT_NOT_GENESIS" }, func(b *cusdtProfileSnapshot) { b.Chunks = nil }, func(b *cusdtProfileSnapshot) { b.Chunks = [][]byte{{}} },
	} {
		b := base
		mutate(&b)
		require.Error(t, validateCUSDTProfileSnapshot(&b, lb, g))
	}
	_, e := CUSDTProfileSnapshotAnchor([]byte("{}"), strings.Repeat("0", 64))
	require.Error(t, e)
}
func TestCUSDTProfileSnapshotActualSDKPendingRoundtrip(t *testing.T) {
	for _, status := range []string{"UNPAID", "PAID_UNBURNED", "CANCELLED_WAIT_REFUND"} {
		t.Run(status, func(t *testing.T) {
			source := newWithdrawalSnapshotTestApp(t)
			store := source.CommitMultiStore().GetKVStore(source.keys[validatortypes.StoreKey])
			// Synthetic keys test full SDK storage transport; not CUSDT lifecycle authority.
			rows := map[string][]byte{"test/allowance": []byte("123"), "test/permit_nonce": []byte("7"), "test/pending_status": []byte(status), "test/replay": []byte("CONSUMED")}
			for k, v := range rows {
				store.Set([]byte(k), v)
			}
			id := source.CommitMultiStore().Commit()
			_, e := source.SnapshotManager().Create(uint64(id.Version))
			require.NoError(t, e)
			list, e := source.ListSnapshots(&abci.RequestListSnapshots{})
			require.NoError(t, e)
			require.Len(t, list.Snapshots, 1)
			desc := list.Snapshots[0]
			bundle := cusdtProfileSnapshot{Height: uint64(id.Version), AppHash: id.Hash, Descriptor: desc}
			for i := uint32(0); i < desc.Chunks; i++ {
				c, e := source.LoadSnapshotChunk(&abci.RequestLoadSnapshotChunk{Height: desc.Height, Format: desc.Format, Chunk: i})
				require.NoError(t, e)
				bundle.Chunks = append(bundle.Chunks, c.Chunk)
			}
			target := newWithdrawalSnapshotTestApp(t)
			target.stateSync.prepared = true
			require.NoError(t, target.restoreCUSDTProfileSnapshot(&bundle))
			require.Equal(t, id, target.LastCommitID())
			restored := target.CommitMultiStore().GetKVStore(target.keys[validatortypes.StoreKey])
			for k, v := range rows {
				require.Equal(t, v, restored.Get([]byte(k)))
			}
		})
	}
}
