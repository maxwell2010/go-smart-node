#!/usr/bin/env bash
set -euo pipefail
umask 077
export GOENV=off GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=2 CGO_ENABLED=1 GOAMD64=v1
: "${RUNNER_TEMP:?RUNNER_TEMP must name a disposable output directory}"
: "${GITHUB_SHA:?GITHUB_SHA must pin the source revision}"
out="$RUNNER_TEMP/nft-burn-release-ci"
# Never overwrite a previous attempt or its public failure evidence.
mkdir -m 700 "$out"
test -z "$(go env GOFLAGS)"
python3 -B tools/verify_nft_burn_release_ci.py sources "$out"
go version > "$out/go-version.txt"
go mod download
go mod verify > "$out/module-verification.log"

# IMPORTANT: no profile tags here. Historical keeper fixtures use del.
go list -json ./decimal/nft/keeper > "$out/default-keeper-package.json"
go test -mod=readonly -p 2 -count=1 -timeout 20m -json ./decimal/nft/keeper \
  | tee "$out/default-keeper-tests.jsonl"

release_testnet=mintcandy_nft_burn_release,mintcandy_testnet
legacy_mainnet=mintcandy_mainnet,mintcandy_coordinated_assets
release_mainnet=mintcandy_mainnet,mintcandy_coordinated_assets,mintcandy_nft_burn_release
# Preserve the historical mainnet semantic profile; the proposed gate is source-pinned at H140000.
# Testnet intentionally retains its narrow two-tag fixture profile.
for package in app identity decimal/nft/keeper; do
  label="${package##*/}"
  go list -mod=readonly -json -tags "$legacy_mainnet" "./$package" > "$out/legacy-mainnet-$label-package.json"
  go list -mod=readonly -json -tags "$release_mainnet" "./$package" > "$out/candidate-mainnet-$label-package.json"
done
keeper_pattern='^TestNFTBurnRelease(BothFamiliesExportImport|LateFailureRollsBackAllRows|HeightAndOuterTransactionCache)$'
go test -mod=readonly -p 2 -count=1 -timeout 20m -json -tags "$release_testnet" \
  ./decimal/nft/keeper -run "$keeper_pattern" | tee "$out/release-keeper-tests.jsonl"
for role in testnet mainnet; do
  tags="$release_testnet"
  if [ "$role" = mainnet ]; then tags="$release_mainnet"; fi
  go test -mod=readonly -p 2 -count=1 -timeout 10m -json -tags "$tags" ./identity \
    -run '^TestReservelessBurnReleaseDomainAndHeight$' | tee "$out/identity-$role-tests.jsonl"
  go test -mod=readonly -p 2 -count=1 -timeout 20m -json -tags "$tags" ./app \
    -run '^TestNFTBurnReleaseAdmission(BeforeActivationPreservesFallback|AtActivationDispatches)$' | tee "$out/app-$role-tests.jsonl"
done
go test -mod=readonly -p 2 -count=1 -timeout 20m -json ./app -run '^$' \
  | tee "$out/default-app-compile.jsonl"
go test -mod=readonly -p 2 -count=1 -timeout 20m -json \
  -tags mintcandy_nft_burn_lab,mintcandy_testnet ./app -run '^$' \
  | tee "$out/lab-app-compile.jsonl"

# The App test forks separate seed/run/restart test processes. No daemon/RPC.
unset MCND_NFT_BURN_LAB_PHASE MCND_NFT_BURN_LAB_DIR MCND_NFT_BURN_LAB_PUBLIC_DIR
unset MCND_NATIVE_CONSENSUS_FIXTURE_DIR MCND_EMPTY_USER_ASSETS_PHASE
export MCND_NFT_BURN_REPLAY_ONLY=1
for role in default release; do
  tags=appstate,mintcandy_nft_burn_replay_fixture,mintcandy_testnet
  if [ "$role" = release ]; then tags=appstate,mintcandy_nft_burn_release,mintcandy_testnet; fi
  export MCND_NFT_BURN_LAB_REPORT="$out/replay-$role.json"
  go test -mod=readonly -p 2 -count=1 -timeout 20m -json -tags "$tags" ./systemcontracts \
    -run '^TestOwnedAppReservelessNFTBurnLab$' | tee "$out/replay-$role-tests.jsonl"
done
unset MCND_NFT_BURN_REPLAY_ONLY
export MCND_NFT_BURN_LAB_REPORT="$out/nft-burn-report.json"
go test -mod=readonly -p 2 -count=1 -timeout 20m -json \
  -tags appstate,mintcandy_nft_burn_release,mintcandy_testnet ./systemcontracts \
  -run '^TestOwnedAppReservelessNFTBurnLab$' | tee "$out/signed-app-tests.jsonl"
unset MCND_NFT_BURN_LAB_REPORT

invalid() {
  local name="$1" tags="$2" expected="$3"
  local target="$out/invalid-$name-must-not-exist"
  test ! -e "$target"
  if go build -mod=readonly -p 2 -tags "$tags" -o "$target" ./cmd/mcnd \
    > "$out/invalid-$name.log" 2>&1; then
    echo "Invalid $name tag combination unexpectedly compiled" >&2
    exit 1
  fi
  grep -Fq "$expected" "$out/invalid-$name.log"
  test ! -e "$target"
}
invalid no-network mintcandy_nft_burn_release MINTCANDY_NFT_BURN_RELEASE_REQUIRES_ONE_NETWORK_AND_NO_LAB_TAG
invalid mixed-lab mintcandy_nft_burn_release,mintcandy_nft_burn_lab,mintcandy_testnet MINTCANDY_NFT_BURN_RELEASE_REQUIRES_ONE_NETWORK_AND_NO_LAB_TAG
invalid both-networks mintcandy_nft_burn_release,mintcandy_testnet,mintcandy_mainnet 'ProfileChainID redeclared'

for role in testnet mainnet; do
  tags="$release_testnet"; binary="$out/mcnd-nft-burn-testnet-candidate"
  if [ "$role" = mainnet ]; then tags="$release_mainnet"; binary="$out/mcnd-nft-burn-mainnet-activation-candidate"; fi
  go build -mod=readonly -p 2 -trimpath -buildvcs=false -tags "$tags" \
    -ldflags "-X main.buildVersion=1.2.5-nft-burn-activation-rc.1 -X main.buildCommit=$GITHUB_SHA" \
    -o "$binary" ./cmd/mcnd
  "$binary" version --long --output json > "$out/version-$role.json"
  go version -m "$binary" > "$out/build-info-$role.txt"
  sha256sum "$binary" > "$out/binary-$role.sha256"
done
git diff --exit-code -- go.mod go.sum third_party
python3 -B tools/verify_nft_burn_release_ci.py result "$out"
