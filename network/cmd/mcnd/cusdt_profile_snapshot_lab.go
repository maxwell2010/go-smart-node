//go:build mintcandy_bridge_lab && mintcandy_testnet

package main

import (
	"cosmossdk.io/log"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/server"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	ownedapp "github.com/maxwell2010/go-smart-node/network/app"
	"github.com/spf13/cobra"
	"io"
	"os"
	"path/filepath"
)

func addCUSDTProfileSnapshotCommands(root *cobra.Command, _ servertypes.AppCreator) {
	parent := &cobra.Command{Use: "cusdt-profile-snapshot", Short: "Isolated LAB full SDK snapshot, not genesis or Comet key backup"}
	for _, operation := range []string{"export", "import"} {
		op := operation
		c := &cobra.Command{Use: op + " <bundle.json>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			ctx := server.GetServerContextFromCmd(cmd)
			home := ctx.Config.RootDir
			genesisRaw, e := readCUSDTProfileSnapshotFile(filepath.Join(home, "config", "genesis.json"), 64<<20)
			if e != nil {
				return e
			}
			wanted, _ := cmd.Flags().GetString("genesis-sha256")
			gh := sha256.Sum256(genesisRaw)
			if hex.EncodeToString(gh[:]) != wanted {
				return errors.New("original genesis external SHA mismatch")
			}
			doc, state, e := readNativeGenesisAt(filepath.Join(home, "config", "genesis.json"))
			if e != nil {
				return e
			}
			if doc.ChainID != "mintcandy_990098-1" {
				return errors.New("profile snapshot LAB chain only")
			}
			checkpoint, _ := cmd.Flags().GetString("checkpoint")
			cp, e := readCUSDTProfileSnapshotFile(checkpoint, 4<<20)
			if e != nil {
				return e
			}
			cpPin, _ := cmd.Flags().GetString("checkpoint-sha256")
			lb, e := ownedapp.CUSDTProfileSnapshotAnchor(cp, cpPin)
			if e != nil {
				return e
			}
			var raw []byte
			if op == "import" {
				raw, e = readCUSDTProfileSnapshotFile(args[0], 256<<20)
				if e != nil {
					return e
				}
				if _, e = os.Lstat(filepath.Join(home, "data", "application.db")); e == nil {
					return errors.New("profile import refuses existing application DB")
				} else if !os.IsNotExist(e) {
					return e
				}
				ctx.Viper.Set(server.FlagInterBlockCache, false)
			}
			db, e := dbm.NewDB("application", server.GetAppDBBackend(ctx.Viper), filepath.Join(home, "data"))
			if e != nil {
				return e
			}
			if op == "export" {
				ctx.Viper.Set(cusdtProfileInitialHeightOption, lb.Height-1)
			}
			a := newApp(log.NewNopLogger(), db, nil, ctx.Viper).(*ownedapp.App)
			defer a.Close()
			if op == "export" {
				if _, e = os.Stat(args[0]); e == nil {
					return errors.New("snapshot output already exists")
				} else if !os.IsNotExist(e) {
					return e
				}
				raw, e = a.ExportCUSDTProfileSnapshot(lb, wanted)
				if e != nil {
					return e
				}
				f, e := os.OpenFile(args[0], os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if e != nil {
					return e
				}
				_, e = f.Write(raw)
				ce := f.Close()
				if e != nil {
					return e
				}
				if ce != nil {
					return ce
				}
			} else {
				marker := filepath.Join(home, profileImportMarker)
				if e = os.WriteFile(marker, []byte("NOT_RUNNABLE_UNTIL_FULL_ROOT_AND_PROFILE_VALIDATION\n"), 0600); e != nil {
					return e
				}
				if e = a.ImportCUSDTProfileSnapshot(raw, lb, state, wanted); e != nil {
					return e
				}
				if e = os.Remove(marker); e != nil {
					return e
				}
			}
			out := map[string]any{"status": "PASS_FULL_SDK_SNAPSHOT_" + op, "height": a.LastBlockHeight(), "app_hash": hex.EncodeToString(a.LastCommitID().Hash), "genesis_sha256": wanted, "checkpoint_sha256": cpPin, "json_genesis_import": false, "comet_signing_keys_included": false, "node_started": false}
			b, _ := json.Marshal(out)
			_, e = fmt.Fprintln(cmd.OutOrStdout(), string(b))
			return e
		}}
		c.Flags().String("checkpoint", "", "Trusted signed Comet LightBlock H+1 JSON")
		c.Flags().String("checkpoint-sha256", "", "Externally trusted checkpoint bytes SHA256")
		c.Flags().String("genesis-sha256", "", "Externally trusted original genesis bytes SHA256")
		for _, f := range []string{"checkpoint", "checkpoint-sha256", "genesis-sha256"} {
			_ = c.MarkFlagRequired(f)
		}
		parent.AddCommand(c)
	}
	parent.AddCommand(&cobra.Command{Use: "check-pending", Args: cobra.NoArgs, Short: "Read-only in-process keeper guards on stopped isolated DB; no signed transaction", RunE: func(cmd *cobra.Command, _ []string) error {
		ctx := server.GetServerContextFromCmd(cmd)
		home := ctx.Config.RootDir
		doc, _, e := readNativeGenesisAt(filepath.Join(home, "config", "genesis.json"))
		if e != nil {
			return e
		}
		if doc.ChainID != "mintcandy_990098-1" {
			return errors.New("pending guard LAB chain only")
		}
		if _, e = os.Lstat(filepath.Join(home, "data", "application.db")); e != nil {
			return e
		}
		db, e := dbm.NewDB("application", server.GetAppDBBackend(ctx.Viper), filepath.Join(home, "data"))
		if e != nil {
			return e
		}
		a := newApp(log.NewNopLogger(), db, nil, ctx.Viper).(*ownedapp.App)
		defer a.Close()
		result, e := a.CheckCUSDTProfilePendingGuards()
		if e != nil {
			return e
		}
		raw, e := json.Marshal(result)
		if e != nil {
			return e
		}
		_, e = fmt.Fprintln(cmd.OutOrStdout(), string(raw))
		return e
	}})
	root.AddCommand(parent)
}

func readCUSDTProfileSnapshotFile(path string, limit int64) ([]byte, error) {
	info, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > limit {
		return nil, errors.New("snapshot input type/size bounds")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil {
		return nil, e
	}
	if int64(len(raw)) > limit {
		return nil, errors.New("snapshot input grew beyond bounds")
	}
	return raw, nil
}

const cusdtProfileInitialHeightOption = "cusdt.profile.snapshot.initial-height"

func cusdtProfileInitialLoadHeight(opts servertypes.AppOptions) (int64, bool) {
	height, ok := opts.Get(cusdtProfileInitialHeightOption).(int64)
	return height, ok && height > 0
}
