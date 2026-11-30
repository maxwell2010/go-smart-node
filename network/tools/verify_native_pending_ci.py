"""Fail closed on missing actual tests, source pins or isolated build identity."""
import hashlib
import json
import os
from pathlib import Path
import re
import sys

network = Path(__file__).resolve().parents[1]
out = Path(sys.argv[2]).resolve()
out.mkdir(parents=True, exist_ok=True)
sha = lambda p: hashlib.sha256(p.read_bytes()).hexdigest()

def write(name, value):
    (out / name).write_text(json.dumps(value, indent=2, sort_keys=True) + '\n', encoding='utf-8')

def sources():
    pins_path = network / 'tools/native_pending_ci_source_pins.json'
    pins = json.loads(pins_path.read_bytes())
    assert pins['native_run_source_commit'] == '5b26fb2e8ec75aa90f06f3308798fa8a016c482e'
    checked = {}
    for name, expected in pins['files_sha256'].items():
        path = (network / name).resolve()
        assert path.is_relative_to(network), name
        assert sha(path) == expected, name
        checked[name] = expected
    provenance_path = network / 'labmodules/provenance.json'
    provenance = json.loads(provenance_path.read_bytes())
    assert len(provenance['files']) == 13
    for name, item in provenance['files'].items():
        path = (network / 'labmodules' / name).resolve()
        assert path.is_relative_to(network / 'labmodules')
        assert sha(path) == item['sha256'], name
        if not name.endswith('/go.mod'):
            assert sha(path) == item['source_sha256'], name
        checked['labmodules/' + name] = sha(path)
    for path in [network / 'go.mod', *network.glob('labmodules/*/go.mod')]:
        for target in re.findall(r'=>\s+(\S+)', path.read_text(encoding='utf-8')):
            assert not target.startswith(('/', '\\')) and not re.match(r'^[A-Za-z]:', target), target
            if target.startswith('.'):
                assert (path.parent / target).resolve().is_relative_to(network)
                assert (path.parent / target).is_dir()
    write('source-pins.json', {'source_commit': os.environ['GITHUB_SHA'], 'files_sha256': checked,
          'ci_source_pin_file_sha256': sha(pins_path), 'provenance_sha256': sha(provenance_path),
          'scope': 'NATIVE_LAB_BUILD_UNIT_GUARDS_ONLY'})

def tests(filename, required, package_count):
    events = [json.loads(x) for x in (out / filename).read_text(encoding='utf-8').splitlines() if x.strip()]
    assert not any(e.get('Action') == 'fail' for e in events), filename
    passed = {e['Test'] for e in events if e.get('Action') == 'pass' and 'Test' in e and '/' not in e['Test']}
    assert set(required) <= passed, (filename, sorted(set(required) - passed))
    packages = {e['Package'] for e in events if e.get('Action') == 'pass' and 'Test' not in e}
    assert len(packages) == package_count, (filename, packages)
    return {'passed_top_level_tests': sorted(passed), 'packages': sorted(packages)}

def result():
    before = json.loads((out / 'source-pins.json').read_bytes())
    for name, expected in before['files_sha256'].items():
        assert sha(network / name) == expected, name
    groups = {
        'verifier': tests('verifier-tests.jsonl', ['TestWrongBLSAndQuorumAtomic', 'TestStableCheckpointAllowsUnfinalizedCarrierFork', 'TestEventInclusion', 'TestStorageInclusion'], 2),
        'tagged': tests('tagged-tests.jsonl', ['TestNativePendingTypedCommitment', 'TestNativePendingTerminalIntentBindings', 'TestNativePendingOwnerAndTerminalValidation', 'TestNativePendingRuntimeABIAndStorage', 'TestCUSDTProfileSnapshotActualSDKPendingRoundtrip', 'TestCUSDTProfileSnapshotHistoricalInitialLoadRegression', 'TestBSCProofMaintenanceNeverSetsFinancialAuthority'], 2),
        'fixture': tests('fixture-tests.jsonl', ['TestInvalidPurposeAndTerminalIDLeaveSessionUnchanged', 'TestDecodeBoundsAndUnknowns', 'TestRejectBeforeAnyKeyGeneration', 'TestSyntheticTrieProofWithoutKeys'], 1),
        'default': tests('default-tests.jsonl', ['TestCUSDTZeroDefaultPendingDenied', 'TestBridgeLabDefaultRejectsEnvelope', 'TestRegisteredSnapshotsRequireTheFreshNetworkDomain'], 2),
        'feature_off': tests('feature-off-tests.jsonl', ['TestNativePendingRouteAbsentWithoutTag'], 1),
    }
    version = json.loads((out / 'version.json').read_bytes())
    assert version['name'] == 'MintCandy-CUSDT-Pending-Lab'
    assert version['server_name'] == 'mcnd-pending-lab'
    assert version['version'] == '1.2.4-cusdt-pending-lab.1'
    assert version['commit'] == os.environ['GITHUB_SHA']
    assert set(version['build_tags'].split(',')) == {'mintcandy_pending_lab', 'mintcandy_bridge_lab', 'mintcandy_testnet'}
    invalid = list(out.glob('invalid-*.log'))
    assert len(invalid) == 3
    assert all('MINTCANDY_PENDING_LAB_REQUIRES_BRIDGE_LAB_AND_TESTNET' in p.read_text() for p in invalid)
    write('verdict.json', {'status': 'PASS_NATIVE_PENDING_BUILD_UNIT_GUARD_TESTS_ONLY',
          'source_commit': os.environ['GITHUB_SHA'], 'binary_sha256': sha(out / 'mcnd-cusdt-pending-lab'),
          'test_groups': groups, 'test_count': sum(len(g['passed_top_level_tests']) for g in groups.values()),
          'four_validator_financial_run_repeated': False, 'nodes_started': False,
          'fixture_main_executed': False, 'live_bsc_parlia': 'NOT_RUN_HELD',
          'mainnet_touched': False, 'presale_touched': False, 'production_ready': False})

{'sources': sources, 'result': result}[sys.argv[1]]()
