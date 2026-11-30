#!/usr/bin/env bash
set -euo pipefail
umask 077
export GOENV=off GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=2 CGO_ENABLED=1 GOAMD64=v1
: "${RUNNER_TEMP:?RUNNER_TEMP must name an isolated output directory}"
: "${GITHUB_SHA:?GITHUB_SHA must pin the checked-out source}"
out="$RUNNER_TEMP/native-pending-ci"
mkdir -p "$out"
python3 -B tools/verify_native_pending_ci.py sources "$out"
go version > "$out/go-version.txt"
go mod download
# These two local module names have no remote zip. Their exact bytes are pinned
# separately. Verify remote dependencies through a temporary modfile only.
cp go.mod "$out/remote-dependencies.mod"
cp go.sum "$out/remote-dependencies.sum"
go mod edit -modfile="$out/remote-dependencies.mod" \
  -droprequire=mintcandy/bsc-core -dropreplace=mintcandy/bsc-core \
  -droprequire=mintcandy/bridge/inclusion -dropreplace=mintcandy/bridge/inclusion
go mod verify -modfile="$out/remote-dependencies.mod" > "$out/module-verification.log"
go test -mod=readonly -p 2 -count=1 -timeout 20m -json \
  mintcandy/bsc-core mintcandy/bridge/inclusion | tee "$out/verifier-tests.jsonl"
tags=mintcandy_pending_lab,mintcandy_bridge_lab,mintcandy_testnet
go test -mod=readonly -p 2 -count=1 -timeout 20m -json -tags "$tags" \
  ./app ./cmd/mcnd -run 'CUSDTProfile|CUSDTZero|CUSDTMigration|BridgeLab|BSCProof|BridgeEscrow|NativePending' \
  | tee "$out/tagged-tests.jsonl"
go test -mod=readonly -p 2 -count=1 -timeout 20m -json ./tools/native_pending_fixture \
  | tee "$out/fixture-tests.jsonl"
go test -mod=readonly -p 2 -count=1 -timeout 20m -json ./app ./cmd/mcnd \
  -run 'TestCUSDTZeroDefaultPendingDenied|TestBridgeLabDefault|TestRegisteredSnapshotsRequireTheFreshNetworkDomain' \
  | tee "$out/default-tests.jsonl"
go test -mod=readonly -p 2 -count=1 -timeout 20m -json \
  -tags mintcandy_bridge_lab,mintcandy_testnet ./app -run '^TestNativePendingRouteAbsentWithoutTag$' \
  | tee "$out/feature-off-tests.jsonl"
for invalid in mintcandy_pending_lab mintcandy_pending_lab,mintcandy_testnet mintcandy_pending_lab,mintcandy_bridge_lab; do
  label=${invalid//,/_}
  if go test -mod=readonly -p 2 -tags "$invalid" ./app -run '^$' > "$out/invalid-$label.log" 2>&1; then
    echo 'Invalid pending tag combination unexpectedly compiled' >&2
    exit 1
  fi
  grep -Fq MINTCANDY_PENDING_LAB_REQUIRES_BRIDGE_LAB_AND_TESTNET "$out/invalid-$label.log"
done
go build -mod=readonly -p 2 -trimpath -buildvcs=false -tags "$tags" \
  -ldflags "-X main.buildCommit=$GITHUB_SHA" -o "$out/mcnd-cusdt-pending-lab" ./cmd/mcnd
# The sole native binary invocation is version metadata. No start/init, fixture
# main, genesis creation, wallets, signing service or chain/network process runs.
"$out/mcnd-cusdt-pending-lab" version --long --output json > "$out/version.json"
go version -m "$out/mcnd-cusdt-pending-lab" > "$out/go-build-info.txt"
git diff --exit-code -- go.mod go.sum labmodules app/native_pending_lab_runtime.json app/native_bridge_lab_runtime.json
python3 -B tools/verify_native_pending_ci.py result "$out"
sha256sum "$out/mcnd-cusdt-pending-lab" > "$out/binary.sha256"
