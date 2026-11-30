#!/usr/bin/env bash
set -euo pipefail
umask 077
export GOENV=off GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=2 CGO_ENABLED=1 GOAMD64=v1
: "${RUNNER_TEMP:?RUNNER_TEMP must name an isolated output directory}"
: "${GITHUB_SHA:?GITHUB_SHA must pin the source revision}"
out="$RUNNER_TEMP/cusdt-profile-ci"
mkdir -p "$out"
python3 -B tools/verify_cusdt_profile_ci.py sources "$out"
go version > "$out/go-version.txt"
go mod download
# go mod verify checks original module paths even for local replacements.
# The two lab-only module names have no downloadable zip. Their exact bytes
# were verified above; verify every remote dependency via a temporary modfile.
cp go.mod "$out/remote-dependencies.mod"
cp go.sum "$out/remote-dependencies.sum"
go mod edit -modfile="$out/remote-dependencies.mod" \
  -droprequire=mintcandy/bsc-core -dropreplace=mintcandy/bsc-core \
  -droprequire=mintcandy/bridge/inclusion -dropreplace=mintcandy/bridge/inclusion
go mod verify -modfile="$out/remote-dependencies.mod" > "$out/module-verification.log"
go test -mod=readonly -p 2 -count=1 -timeout 20m -json \
  mintcandy/bsc-core mintcandy/bridge/inclusion | tee "$out/verifier-tests.jsonl"
tags=mintcandy_bridge_lab,mintcandy_testnet
go test -mod=readonly -p 2 -count=1 -timeout 20m -json -tags "$tags" \
  ./app ./cmd/mcnd -run 'CUSDTProfile|CUSDTZero|CUSDTMigration|BridgeLab|BSCProof|BridgeEscrow' \
  | tee "$out/tagged-tests.jsonl"
go test -mod=readonly -p 2 -count=1 -timeout 20m -json ./app ./cmd/mcnd \
  -run 'TestCUSDTZeroDefaultPendingDenied|TestBridgeLabDefault|TestRegisteredSnapshotsRequireTheFreshNetworkDomain' \
  | tee "$out/default-tests.jsonl"
if go build -mod=readonly -p 2 -tags mintcandy_bridge_lab \
  -o "$out/invalid-tag-must-not-exist" ./cmd/mcnd > "$out/invalid-tag.log" 2>&1; then
  echo 'Invalid tag combination unexpectedly compiled' >&2
  exit 1
fi
grep -Fq MINTCANDY_BRIDGE_LAB_REQUIRES_MINTCANDY_TESTNET "$out/invalid-tag.log"
go build -mod=readonly -p 2 -trimpath -buildvcs=false -tags "$tags" \
  -ldflags "-X main.buildCommit=$GITHUB_SHA" -o "$out/mcnd-cusdt-profile-lab" ./cmd/mcnd
"$out/mcnd-cusdt-profile-lab" version --long --output json > "$out/version.json"
go version -m "$out/mcnd-cusdt-profile-lab" > "$out/go-build-info.txt"
git diff --exit-code -- go.mod go.sum labmodules
python3 -B tools/verify_cusdt_profile_ci.py result "$out"
sha256sum "$out/mcnd-cusdt-profile-lab" > "$out/binary.sha256"
