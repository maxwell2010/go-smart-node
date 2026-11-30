//go:build mintcandy_bridge_lab && mintcandy_testnet

package main

import (
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestCUSDTProfileSnapshotIncompleteQuarantined(t *testing.T) {
	h := t.TempDir()
	require.NoError(t, validateCUSDTProfileImportHome(h))
	require.NoError(t, os.WriteFile(filepath.Join(h, profileImportMarker), []byte("incomplete"), 0600))
	require.Error(t, validateCUSDTProfileImportHome(h))
}

func TestCUSDTProfileSnapshotInputBounds(t *testing.T) {
	h := t.TempDir()
	p := filepath.Join(h, "data")
	require.NoError(t, os.WriteFile(p, []byte("abcd"), 0600))
	_, e := readCUSDTProfileSnapshotFile(p, 3)
	require.Error(t, e)
	b, e := readCUSDTProfileSnapshotFile(p, 4)
	require.NoError(t, e)
	require.Equal(t, "abcd", string(b))
	require.NoError(t, os.Symlink(p, filepath.Join(h, "link")))
	_, e = readCUSDTProfileSnapshotFile(filepath.Join(h, "link"), 4)
	require.Error(t, e)
}
