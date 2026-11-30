//go:build mintcandy_bridge_lab && mintcandy_testnet

package main

import sdkversion "github.com/cosmos/cosmos-sdk/version"

var (
	buildVersion = "1.2.4-cusdt-migration-lab"
	buildCommit  = "9dcddf5c9e5a5c84b912d30502eb7f484d95a95b+cusdt-migration-lab"
)

func init() {
	sdkversion.Name = "MintCandy-CUSDT-Migration-Lab"
	sdkversion.AppName = "mcnd-bridge-lab"
	sdkversion.Version = buildVersion
	sdkversion.Commit = buildCommit
	sdkversion.BuildTags = "mintcandy_bridge_lab,mintcandy_testnet"
}
