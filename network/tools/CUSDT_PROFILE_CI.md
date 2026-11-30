# CUSDT isolated profile CI

Workflow: `.github/workflows/cusdt-profile-isolated.yml`, restricted to
`testnet/cusdt-profile-recovery-20261130` in `maxwell2010/go-smart-node`.

The workflow checks portable pinned local dependencies, bounded consensus and
inclusion unit tests, tagged CUSDT profile/pending/snapshot tests, default-build
denial, the invalid tag combination and the isolated Linux binary identity.
It runs no daemon, RPC, wallet, live BSC node, deployment or release operation.
The output verdict is `PASS_BUILD_UNIT_GUARD_TESTS_ONLY`, not bridge readiness.

`network/labmodules/provenance.json` binds the unchanged Go sources to the prior
frozen source manifest `196ab6207881a5a1c3d1802e9349b1d09789369920e36e80efa73fa4e7dcb23c`.
Only local module paths were made relative. The embedded contract remains
byte-identical. The CI binary has the new CI commit in its build identity and
must not be substituted for either binary in the earlier financial run.

Go verifies downloaded module checksums during download. An additional
`go mod verify` uses a temporary root modfile excluding the two locally pinned
module names, which have no remote zip. All other requirements/replacements
remain; the real root modfile is used for every test and build, and is checked
for changes afterwards. Local sources are SHA256-verified before and after.

The earlier four-validator financial/permit/SDK snapshot report is separate:
`e5c424e1961e3a0f910435aced9da0fbfa6d71c1487a7738d01c1098eec95d3e`.
This workflow does not repeat it. Full live Parlia integration, cross-chain
pending/cancel/refund flows and production approval remain outside this CI.
Mainnet and presale are unchanged.
