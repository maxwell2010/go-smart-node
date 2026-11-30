//go:build mintcandy_pending_lab && mintcandy_bridge_lab && mintcandy_testnet

package main

import sdkversion "github.com/cosmos/cosmos-sdk/version"

var (
	buildVersion = "1.2.4-cusdt-pending-lab.1"
	buildCommit  = "c23317d0+cusdt-pending-lab.1"
)

func init() {
	sdkversion.Name = "MintCandy-CUSDT-Pending-Lab"
	sdkversion.AppName = "mcnd-pending-lab"
	sdkversion.Version = buildVersion
	sdkversion.Commit = buildCommit
	sdkversion.BuildTags = "mintcandy_pending_lab,mintcandy_bridge_lab,mintcandy_testnet"
}
