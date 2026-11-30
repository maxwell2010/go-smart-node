//go:build mintcandy_bridge_lab && mintcandy_testnet && !mintcandy_pending_lab

package main

import sdkversion "github.com/cosmos/cosmos-sdk/version"

var (
	buildVersion = "1.2.4-cusdt-profile-lab.2"
	buildCommit  = "9dcddf5c9e5a5c84b912d30502eb7f484d95a95b+cusdt-profile-lab.2"
)

func init() {
	sdkversion.Name = "MintCandy-CUSDT-Profile-Lab"
	sdkversion.AppName = "mcnd-bridge-lab"
	sdkversion.Version = buildVersion
	sdkversion.Commit = buildCommit
	sdkversion.BuildTags = "mintcandy_bridge_lab,mintcandy_testnet"
}
