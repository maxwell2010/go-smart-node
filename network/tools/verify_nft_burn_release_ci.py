"""Public NFT release CI evidence, not a production runtime/deployment check.
Runs no daemon, RPC, wallet, test or build. Source assertions are explicit; signed
App evidence is not relabelled four-validator consensus or independent raw-tx replay.
"""
import fnmatch
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys

NETWORK = Path(__file__).resolve().parents[1]
REPO = NETWORK.parent
OUT = Path(sys.argv[2]).resolve()
if 'RUNNER_TEMP' not in os.environ or OUT != Path(os.environ['RUNNER_TEMP']).resolve() / 'nft-burn-release-ci':
    raise ValueError('public evidence must stay in the dedicated RUNNER_TEMP directory')
CONTRACT = json.loads((NETWORK / 'tools/nft_burn_release_ci_contract.json').read_text(encoding='utf-8'))
PACKAGE = 'github.com/maxwell2010/go-smart-node/network/'
SHA = lambda b: hashlib.sha256(b).hexdigest()
HISTORICAL_MANIFEST_SHA256 = '6fb24606a5d9d9ceed702b941d80f71fb14e4c78f55da4575cd12044b52acc68'
HISTORICAL_PROFILE_EXTRACTION_SHA256 = '17b1a6b4528a28567ffe099f27171470af976e4fb2b2378762bc497137046008'


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def object_pairs(items):
    result = {}
    for k, v in items:
        require(k not in result, 'duplicate JSON field: ' + k)
        result[k] = v
    return result


def read_json(path):
    raw = path.read_bytes()
    require(len(raw) <= 64 << 20, 'public JSON size bound')
    return json.loads(raw, object_pairs_hook=object_pairs, parse_constant=lambda _: (_ for _ in ()).throw(ValueError('nonfinite JSON')))


def write(name, value):
    OUT.mkdir(parents=True, exist_ok=True)
    (OUT / name).write_text(json.dumps(value, sort_keys=True, indent=2) + '\n', encoding='utf-8')


def workflow_push_audit():
    found = {}
    for p in (REPO / '.github/workflows').glob('*.yml'):
        text = p.read_text(encoding='utf-8')
        push = re.search(r'(?ms)^  push:\s*\n(.*?)(?=^  [^ ]|^[^ \n]|\Z)', text)
        if not push:
            continue
        branches = re.search(r'(?m)^    branches:\s*\[([^\]]*)\]', push.group(1))
        require(branches is not None, 'unreviewed unrestricted push workflow: ' + p.name)
        patterns = [s.strip().strip("'\"") for s in branches.group(1).split(',')]
        matches = [s for s in patterns if fnmatch.fnmatchcase(CONTRACT['branch'], s)]
        if p.name == 'nft-burn-release.yml':
            require(patterns == [CONTRACT['branch']], 'NFT CI push branch must be exact')
        else:
            require(not matches, 'broader workflow would run on NFT push: ' + p.name)
        found[p.name] = {'push_patterns': patterns, 'matches_nft_branch': bool(matches)}
    require('nft-burn-release.yml' in found, 'NFT workflow missing')
    return found


def historical_build_profile():
    require(CONTRACT['historical_mainnet_build_profile'] == 'provenance/historical-mainnet-build-profile.json', 'historical provenance path')
    path = NETWORK / CONTRACT['historical_mainnet_build_profile']
    require(SHA(path.read_bytes()) == HISTORICAL_PROFILE_EXTRACTION_SHA256, 'reviewed historical profile extraction changed')
    profile = read_json(path)
    require(profile['schema'] == 'mintcandy-historical-mainnet-build-profile-v1' and profile['scope'] == 'HISTORICAL_SAVED_MANIFEST_EXTRACTION_NOT_CURRENT_RUNTIME', 'historical profile scope')
    require(profile['source_manifest']['raw_sha256'] == HISTORICAL_MANIFEST_SHA256, 'historical external manifest fingerprint')
    require(profile['source_manifest']['status'] == 'AWAITING_OPERATOR_SIGNATURES' and profile['source_manifest']['activation_authorized'] is False, 'historical unsigned stage is not approval')
    require(profile['historical_activation_height'] == 62000 and profile['historical_source_commit'] == '9dcddf5c9e5a5c84b912d30502eb7f484d95a95b', 'historical source/height context')
    require(profile['build_tags'] == ['mintcandy_mainnet', 'mintcandy_coordinated_assets'], 'historical mainnet semantic build flags')
    require(profile['current_production_runtime'] == 'NOT_CONFIRMED' and profile['runtime_reconciliation_performed'] is False and profile['production_update_authorized'] is False, 'historical input cannot attest current runtime or authorize updates')
    require(CONTRACT['role_build_tags']['mainnet'] == profile['build_tags'] + ['mintcandy_nft_burn_release'], 'mainnet candidate must preserve old flags plus source-pinned NFT activation candidate')
    require(CONTRACT['role_build_tags']['testnet'] == ['mintcandy_nft_burn_release', 'mintcandy_testnet'], 'testnet remains a narrow feature fixture')
    return {'historical_profile': profile, 'historical_profile_extraction_sha256': HISTORICAL_PROFILE_EXTRACTION_SHA256, 'external_manifest_raw_sha256': HISTORICAL_MANIFEST_SHA256, 'expected_role_build_tags': CONTRACT['role_build_tags']}


def source_capture():
    commit = subprocess.check_output(['git', '-C', str(REPO), 'rev-parse', 'HEAD']).decode().strip()
    require(re.fullmatch('[0-9a-f]{40}', commit) is not None and os.environ.get('GITHUB_SHA') == commit, 'source Git SHA mismatch')
    branch = os.environ.get('GITHUB_REF', 'refs/heads/' + CONTRACT['branch'])
    require(branch == 'refs/heads/' + CONTRACT['branch'], 'wrong CI branch')
    tracked = subprocess.check_output(['git', '-C', str(REPO), 'ls-files', '-z', '--', 'network', '.github/workflows']).decode().split('\0')
    files = {name: SHA((REPO / name).read_bytes()) for name in sorted(tracked) if name}
    required = {'network/tools/ci_nft_burn_release.sh', 'network/tools/verify_nft_burn_release_ci.py', 'network/tools/nft_burn_release_ci_contract.json', '.github/workflows/nft-burn-release.yml', 'network/provenance/historical-mainnet-build-profile.json'}
    require(required <= files.keys(), 'stage/commit all NFT CI sources before evidence capture')
    identity = (NETWORK / 'identity/nft_burn_release.go').read_text(encoding='utf-8')
    height = CONTRACT['mainnet_activation_height']
    require(type(height) is int and height == 140000 and CONTRACT['mainnet_readiness_cutoff_height'] == 130000, 'wrong proposed activation/cutoff heights')
    match = re.search(r'const\s+ReservelessNFTBurnMainnetHeight\s+int64\s*=\s*([0-9]+)\b', identity)
    require(match is not None and int(match[1]) == height, 'source mainnet height differs from reviewed contract')
    require(re.search(r'const\s+ReservelessNFTBurnTestnetHeight\s+int64\s*=\s*10\b', identity) is not None, 'isolated release gate must activate at H10')
    for target in re.findall(r'=>\s+(\S+)', (NETWORK / 'go.mod').read_text(encoding='utf-8')):
        require(not target.startswith(('/', '\\')) and re.match(r'^[A-Za-z]:', target) is None, 'nonportable module replacement')
        if target.startswith('.'):
            require((NETWORK / target).resolve().is_relative_to(NETWORK) and (NETWORK / target).is_dir(), 'local replacement escapes candidate')
    dirty = subprocess.check_output(['git', '-C', str(REPO), 'status', '--porcelain', '--untracked-files=all', '--', 'network', '.github/workflows']).decode()
    if os.environ.get('GITHUB_ACTIONS') == 'true':
        require(not dirty, 'hosted CI requires exact committed clean source')
    return {'source_commit': commit, 'files_sha256': files, 'source_tree_sha256': SHA(''.join(n + '\0' + d + '\n' for n, d in files.items()).encode()), 'source_tree_encoding': 'sorted relativepath NUL sha256 LF', 'source_matches_clean_commit': not bool(dirty), 'workflow_push_audit': workflow_push_audit(), 'historical_mainnet_build_profile': historical_build_profile(), 'local_dirty_tree_notice': dirty if dirty else None}


def sources():
    write('source-pins.json', source_capture())


def tests(filename, required, package, compile_only=False, restart=False):
    raw = (OUT / filename).read_text(encoding='utf-8')
    events = [json.loads(line, object_pairs_hook=object_pairs) for line in raw.splitlines() if line.strip()]
    require(events and not any(e.get('Action') in ('fail', 'skip') for e in events), 'failed/skipped/empty tests: ' + filename)
    passed = {e['Test'] for e in events if e.get('Action') == 'pass' and 'Test' in e and '/' not in e['Test']}
    require(set(required) <= passed, 'missing named PASS: ' + filename + ' ' + str(sorted(set(required) - passed)))
    packages = {e['Package'] for e in events if e.get('Action') == 'pass' and 'Test' not in e}
    require(packages == {PACKAGE + package}, 'wrong package/test selection: ' + filename)
    if compile_only:
        require(not passed, 'compile-only gate unexpectedly executed tests')
    marker_lines = []
    if restart:
        marker_lines = [e['Output'] for e in events if e.get('Action') == 'output' and e.get('Test') == 'TestOwnedAppReservelessNFTBurnLab' and CONTRACT['restart_marker'] in e.get('Output', '')]
        require(marker_lines, 'cold separate-process restart PASS marker missing from JSON events')
    return {'passed': sorted(passed), 'packages': sorted(packages), 'compile_only': compile_only, 'jsonl_sha256': SHA((OUT / filename).read_bytes()), 'restart_marker_sha256': SHA(''.join(marker_lines).encode()) if restart else None}


def default_keeper_names():
    meta = read_json(OUT / 'default-keeper-package.json')
    require(meta['ImportPath'] == PACKAGE + 'decimal/nft/keeper', 'wrong default keeper package')
    names = set()
    for file in meta.get('TestGoFiles', []) + meta.get('XTestGoFiles', []):
        require('/' not in file and '\\' not in file and file.endswith('_test.go'), 'test source filename')
        text = (NETWORK / 'decimal/nft/keeper' / file).read_text(encoding='utf-8')
        names.update(name for name in re.findall(r'(?m)^func\s+(Test[A-Za-z0-9_]*)\s*\(', text) if name != 'TestMain')
    require(len(names) >= 6, 'default keeper full-suite inventory unexpectedly small')
    return sorted(names)


def public_only(value):
    if isinstance(value, dict):
        for key, child in value.items():
            require(key.lower() not in {'private_key', 'priv_key', 'privatekey', 'mnemonic', 'seed', 'seed_phrase', 'secret_key'}, 'private field in public report')
            public_only(child)
    elif isinstance(value, list):
        for child in value:
            public_only(child)


def report(filename, count, success_burns, rejects):
    data = read_json(OUT / filename); public_only(data)
    require(data['status'] == 'PASS_SIGNED_APP_RESERVELESS_NFT_BURN_NO_REFUND', 'signed App report status')
    require(data['chain_id'] == 'mintcandy_990098-1' and type(data['evm_chain_id']) is int and data['evm_chain_id'] == 990098, 'signed App signing domain')
    require(data['mainnet_modified'] is False and data['scope'] == 'Signed SDK App finalize/commit only; not four running validators', 'report execution scope')
    rows = data['transactions']; require(len(rows) == count, 'signed transaction count')
    labels, hashes = set(), set(); good_burn, failed = [], []
    for tx in rows:
        # Creation labels intentionally recur for burnable/nonburnable
        # collections; the signed transaction hash remains unique.
        require(type(tx['label']) is str and 0 < len(tx['label']) <= 128 and tx['hash'] not in hashes, 'invalid label or duplicate transaction hash')
        labels.add(tx['label']); hashes.add(tx['hash'])
        require(re.fullmatch('0x[0-9a-fA-F]{64}', tx['hash']) is not None, 'reported EVM hash format')
        require(re.fullmatch('0x(?:[0-9a-fA-F]{2}){16,32768}', tx['raw_signed_ethereum']) is not None, 'raw signed EVM input missing/bound')
        require(type(tx['success']) is bool and type(tx['height']) is int and tx['height'] > 0, 'transaction outcome/height')
        require((not tx['error']) if tx['success'] else bool(tx['error']), 'VM outcome mismatch')
        require(tx['native_collection_before'] == tx['native_collection_after'] and tx['native_supply_before'] == tx['native_supply_after'], 'native reserve/supply moved')
        if not tx['success']:
            require(not tx['logs'] and tx['before'] is not None and tx['before'] == tx['after'], 'revert failed complete NFT/EVM rollback')
            failed.append(tx['label'])
        if tx['method'] != 'burn':
            continue
        require(type(tx['gas']) is int and 0 < tx['gas'] <= 24000000 and tx['gas_price'] == '1000000000000', 'burn gas witness')
        require(int(tx['native_before']) - int(tx['native_after']) == tx['gas'] * int(tx['gas_price']), 'burn returned native reserve or changed balance beyond gas')
        for log in tx['logs'] or []:
            require(log['address'].lower() == tx['to'].lower(), 'burn emitted ERC20/third-party payout log')
        if tx['success']:
            good_burn.append(tx['label'])
            native = [e for e in tx['native_events'] if e['type'].endswith('.EventBurnToken')]
            require(len(native) == 1, 'native burn event missing/duplicated')
            values = [a['value'] for a in native[0]['attributes'] if a['key'] == 'return']
            require(len(values) == 1 and json.loads(values[0]) == '', 'reserve-free burn return must be empty')
    require(len(good_burn) == success_burns and len(failed) == rejects, 'burn/rejection totals')
    return data, {'transactions': len(rows), 'successful_burns': good_burn, 'rejected': failed, 'report_sha256': SHA((OUT / filename).read_bytes()), 'native_refunds': 0, 'raw_signed_inputs_present_not_independent_crypto_replay': True}


def historical(default, release):
    require(len(default['transactions']) == len(release['transactions']) == 6, 'historical transaction count')
    fields = ['label','from','to','data','method','raw_signed_ethereum','hash','height','error','gas','gas_price','success','logs','native_events','native_before','native_after','native_collection_before','native_collection_after','native_supply_before','native_supply_after','before','after','before_reads','after_reads']
    for a, b in zip(default['transactions'], release['transactions']):
        for name in fields:
            require(name in a and name in b and a[name] == b[name], 'preactivation DEFAULT/release result differs: ' + a.get('label', '?') + '/' + name)
        require(a.get('ret') == b.get('ret') and ('ret' in a) == ('ret' in b), 'historical return bytes differ')
    rejected = [x for x in release['transactions'] if not x['success']]
    require({x['height'] for x in rejected} == {4, 7} and all(x['method'] == 'burn' and x['height'] < 10 for x in rejected), 'historical burn gates must be H4/H7')
    return {'status': 'PASS_ACTUAL_SIGNED_APP_PREACTIVATION_RESULT_DIFFERENTIAL', 'transactions_compared': 6, 'rejected_burn_heights': [4,7], 'fields_compared': fields + ['ret if present'], 'excluded': ['app_hash','fixture_path'], 'consensus_replay_on_existing_production_db': False}


def binary(role):
    name = 'mcnd-nft-burn-testnet-candidate' if role == 'testnet' else 'mcnd-nft-burn-mainnet-activation-candidate'
    version = read_json(OUT / ('version-' + role + '.json'))
    require(version['name'] == 'MintCandy' and version['server_name'] == 'mcnd' and version['version'] == CONTRACT['version'] and version['commit'] == os.environ['GITHUB_SHA'], 'compiled version/source mismatch')
    info = (OUT / ('build-info-' + role + '.txt')).read_text(encoding='utf-8')
    tags = re.search(r'(?m)^\s*build\s+-tags=(\S+)', info)
    require(tags is not None and set(tags[1].split(',')) == set(CONTRACT['role_build_tags'][role]) and len(tags[1].split(',')) == len(CONTRACT['role_build_tags'][role]), 'actual binary build-tag mismatch')
    return {'binary': name, 'sha256': SHA((OUT/name).read_bytes()), 'version': version, 'build_info_sha256': SHA(info.encode()), 'actual_build_tags': tags[1].split(','), 'activation_height': 10 if role == 'testnet' else CONTRACT['mainnet_activation_height'], 'activation': 'TESTNET_ENABLED_AT_H10' if role == 'testnet' else 'COMPILED_MAINNET_GATE_AT_H_NOT_INSTALLED', 'profile_scope': 'HISTORICAL_MAINNET_FLAGS_PLUS_PROPOSED_NFT_ACTIVATION_BOUNDARY_TESTS' if role == 'mainnet' else 'ISOLATED_TWO_TAG_TESTNET_FEATURE_FIXTURE', 'production_compatibility_proven': False, 'installed': False, 'running': False}


def mainnet_file_selection():
    selected = {}
    for label, expected in CONTRACT['mainnet_file_selection'].items():
        profiles = {}
        for role in ('legacy', 'candidate'):
            meta = read_json(OUT / (role + '-mainnet-' + label + '-package.json'))
            require(meta['ImportPath'] == PACKAGE + expected['package'] and 'Error' not in meta, 'mainnet go-list package/error: ' + label)
            files = meta.get('GoFiles', [])
            require(isinstance(files, list) and files and len(files) == len(set(files)), 'compiled source list empty/duplicate')
            for filename in files:
                require(isinstance(filename, str) and '/' not in filename and '\\' not in filename and filename.endswith('.go'), 'compiled source filename')
                require((NETWORK / expected['package'] / filename).is_file(), 'compiled source file missing')
            profiles[role] = {'go_files': sorted(files), 'ignored_go_files': sorted(meta.get('IgnoredGoFiles', [])), 'go_list_sha256': SHA((OUT / (role + '-mainnet-' + label + '-package.json')).read_bytes()), 'selected_source_sha256': {filename: SHA((NETWORK / expected['package'] / filename).read_bytes()) for filename in sorted(files)}}
        old = set(profiles['legacy']['go_files']); new = set(profiles['candidate']['go_files'])
        require(set(expected['required']) <= new, 'historical mainnet implementation omitted: ' + label)
        require(set(expected['excluded']).isdisjoint(new) and set(expected['excluded']) <= set(profiles['candidate']['ignored_go_files']), 'legacy fallback unexpectedly selected: ' + label)
        require(new - old == set(expected['added']) and old - new == set(expected['removed']), 'unexpected semantic-profile source selection delta: ' + label)
        require(set(expected['required']) - set(expected['added']) <= old, 'legacy reference did not select mainnet implementation: ' + label)
        selected[label] = {'package': expected['package'], 'legacy': profiles['legacy'], 'candidate': profiles['candidate'], 'added': sorted(new - old), 'removed': sorted(old - new), 'scope': 'COMPILED_FILE_SELECTION_ONLY_NOT_PRODUCTION_REPLAY'}
    require(set(selected) == {'app', 'identity', 'keeper'}, 'all three semantic-profile selections required')
    return {'status': 'PASS_HISTORICAL_MAINNET_FLAG_AND_COMPILED_FILE_PRESERVATION', 'historical_manifest_raw_sha256': HISTORICAL_MANIFEST_SHA256, 'historical_profile_extraction_sha256': HISTORICAL_PROFILE_EXTRACTION_SHA256, 'packages': selected, 'current_production_runtime': 'NOT_CONFIRMED', 'full_h62000_replay_performed': False}


def result():
    before = read_json(OUT/'source-pins.json'); after = source_capture()
    require(before == after, 'source changed during CI')
    groups = {'default_keeper': tests('default-keeper-tests.jsonl', default_keeper_names(), 'decimal/nft/keeper'), 'release_keeper': tests('release-keeper-tests.jsonl', CONTRACT['release_keeper_tests'], 'decimal/nft/keeper')}
    for role in ('testnet','mainnet'):
        groups['identity_'+role] = tests('identity-'+role+'-tests.jsonl', CONTRACT['identity_tests'], 'identity')
        groups['app_'+role] = tests('app-'+role+'-tests.jsonl', CONTRACT['app_tests'], 'app')
    for role in ('default','lab'):
        groups['compile_'+role] = tests(role+'-app-compile.jsonl', [], 'app', compile_only=True)
    groups['signed_app'] = tests('signed-app-tests.jsonl', CONTRACT['signed_app_tests'], 'systemcontracts', restart=True)
    full, full_summary = report('nft-burn-report.json',35,6,14)
    require(set(full_summary['successful_burns']) == set(CONTRACT['successful_burn_labels']) and set(full_summary['rejected']) == set(CONTRACT['rejected_burn_labels']), 'selected signed App cases missing')
    replays = {}
    for role in ('default','release'):
        groups['replay_'+role] = tests('replay-'+role+'-tests.jsonl', CONTRACT['signed_app_tests'], 'systemcontracts', restart=True)
        replays[role], _ = report('replay-'+role+'.json',6,0,2)
    guards = {}
    for name, expected in CONTRACT['invalid_tags'].items():
        log = (OUT/('invalid-'+name+'.log')).read_text(encoding='utf-8')
        require(expected in log and not (OUT/('invalid-'+name+'-must-not-exist')).exists(), 'invalid tag did not fail at expected guard: '+name)
        guards[name] = {'expected_error': expected, 'log_sha256': SHA(log.encode()), 'binary_created': False}
    write('verdict.json', {'status':'PASS_NFT_ACTIVATION_CANDIDATE_DISPATCH_BOUNDARY_TESTNET_SIGNED_APP_AND_RESTART', 'source_commit':before['source_commit'], 'source_tree_sha256':before['source_tree_sha256'], 'source_matches_clean_commit':before['source_matches_clean_commit'], 'test_groups':groups, 'signed_app':full_summary, 'historical_pre_activation':historical(replays['default'],replays['release']), 'mainnet_compiled_profile':mainnet_file_selection(), 'invalid_tag_guards':guards, 'compiled_candidates':{role:binary(role) for role in ('testnet','mainnet')}, 'production_runtime':'NOT_RECONCILED_BY_CI_SEPARATE_OPERATOR_READ_ONLY_RECORD_REQUIRED', 'historical_context':'H62000 is historical evidence only; CI itself performs no production read or binary reconciliation', 'prior_two_tag_mainnet_binary_profile':'NOT_PRODUCTION_PROFILE_MISSING_COORDINATED_ASSETS', 'testnet_signed_app_scope':'TWO_TAG_FEATURE_FIXTURE_NOT_H62000_PROFILE_REPLAY', 'production_baseline_reproduced':False, 'mainnet_installed_or_activated':False, 'mainnet_touched':False, 'presale_touched':False, 'daemon_or_rpc_started':False, 'four_running_validator_test':False, 'independent_raw_transaction_crypto_replay':False, 'production_ready':False})


{'sources': sources, 'result': result}[sys.argv[1]]()
