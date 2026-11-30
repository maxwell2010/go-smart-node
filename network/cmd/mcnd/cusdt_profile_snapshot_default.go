//go:build !mintcandy_bridge_lab

package main

import (
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	"github.com/spf13/cobra"
)

func addCUSDTProfileSnapshotCommands(_ *cobra.Command, _ servertypes.AppCreator) {}
