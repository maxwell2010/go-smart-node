"""Fail closed on missing test selections, source pins and isolated build identity."""
import hashlib
import json
import os
from pathlib import Path
import re
import sys

network = Path(__file__).resolve().parents[1]
out = Path(sys.argv[2]).resolve()
out.mkdir(parents=True, exist_ok=True)
sha = lambda b: hashlib.sha256(b).hexdigest()


def write(name, value):
    (out / name).write_text(json.dumps(value, indent=2, sort_keys=True) + "\n", encoding="utf-8")


def sources():
    provenance_path = network / "labmodules/provenance.json"
    provenance = json.loads(provenance_path.read_text(encoding="utf-8"))
    assert provenance["source_manifest_sha256"] == "196ab6207881a5a1c3d1802e9349b1d09789369920e36e80efa73fa4e7dcb23c"
    assert len(provenance["files"]) == 13
    checked = {}
    for name, pin in provenance["files"].items():
        path = (network / "labmodules" / name).resolve()
        assert path.is_relative_to(network / "labmodules"), name
        actual = sha(path.read_bytes())
        assert actual == pin["sha256"], name
        if not name.endswith("/go.mod"):
            assert actual == pin["source_sha256"], name
        checked[name] = actual
    for path in [network / "go.mod", *network.glob("labmodules/*/go.mod")]:
        for target in re.findall(r"=>\s+(\S+)", path.read_text(encoding="utf-8")):
            assert not target.startswith(("/", "\\")), (path, target)
            assert not re.match(r"^[A-Za-z]:", target), (path, target)
            if target.startswith("."):
                assert (path.parent / target).resolve().is_relative_to(network), target
                assert (path.parent / target).is_dir(), target
    assert sha((network / "app/native_bridge_lab_runtime.json").read_bytes()) == "95b87ec5eda36fa70f28a3b0911bf41a3e7adb875b3f8af01206d0b6d5c94a94"
    write("source-pins.json", {"commit": os.environ["GITHUB_SHA"], "files": checked,
          "provenance_sha256": sha(provenance_path.read_bytes()), "scope": "ISOLATED_LAB_ONLY"})


def tests(filename, required):
    events = [json.loads(line) for line in (out / filename).read_text(encoding="utf-8").splitlines() if line.strip()]
    assert not any(e.get("Action") == "fail" for e in events), filename
    passed = {e["Test"] for e in events if e.get("Action") == "pass" and "Test" in e and "/" not in e["Test"]}
    assert set(required) <= passed, (filename, sorted(set(required) - passed))
    packages = {e["Package"] for e in events if e.get("Action") == "pass" and "Test" not in e}
    assert len(packages) == 2, (filename, packages)
    return {"passed_top_level_tests": sorted(passed), "packages": sorted(packages)}


def result():
    groups = {
        "verifier": tests("verifier-tests.jsonl", ["TestWrongBLSAndQuorumAtomic", "TestStableCheckpointAllowsUnfinalizedCarrierFork", "TestEventInclusion", "TestStorageInclusion"]),
        "tagged": tests("tagged-tests.jsonl", ["TestCUSDTProfileWitness", "TestCUSDTProfileStorageIdentity", "TestCUSDTProfileModeSeparation", "TestCUSDTProfilePendingNativeCache", "TestCUSDTProfileSnapshotActualSDKPendingRoundtrip", "TestCUSDTProfileSnapshotHistoricalInitialLoadRegression", "TestCUSDTProfileSnapshotAlreadyLoadedWrongHeightFailsWithoutReload", "TestCUSDTProfileSnapshotInitialLoadIsExplicitTyped", "TestBSCProofMaintenanceNeverSetsFinancialAuthority"]),
        "default": tests("default-tests.jsonl", ["TestCUSDTZeroDefaultPendingDenied", "TestBridgeLabDefaultRejectsEnvelope", "TestRegisteredSnapshotsRequireTheFreshNetworkDomain"]),
    }
    version = json.loads((out / "version.json").read_text(encoding="utf-8"))
    assert version["name"] == "MintCandy-CUSDT-Profile-Lab", version
    assert version["server_name"] == "mcnd-bridge-lab", version
    assert version["version"] == "1.2.4-cusdt-profile-lab.2", version
    assert version["commit"] == os.environ["GITHUB_SHA"], version
    assert set(version["build_tags"].split(",")) == {"mintcandy_bridge_lab", "mintcandy_testnet"}, version
    assert "MINTCANDY_BRIDGE_LAB_REQUIRES_MINTCANDY_TESTNET" in (out / "invalid-tag.log").read_text(encoding="utf-8")
    assert not (out / "invalid-tag-must-not-exist").exists()
    sources()
    write("verdict.json", {"status": "PASS_BUILD_UNIT_GUARD_TESTS_ONLY", "source_commit": os.environ["GITHUB_SHA"],
          "binary_sha256": sha((out / "mcnd-cusdt-profile-lab").read_bytes()), "test_groups": groups,
          "four_validator_financial_run_repeated": False, "live_bsc_parlia": "NOT_RUN_HELD",
          "mainnet_touched": False, "presale_touched": False, "production_ready": False})


{"sources": sources, "result": result}[sys.argv[1]]()
