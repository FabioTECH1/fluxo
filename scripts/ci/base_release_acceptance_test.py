"""Nonprivileged fail-closed tests; synthetic identities never authorize a run."""
import copy
import hashlib
import io
import json
import os
from pathlib import Path
import shlex
import subprocess
import sys
import tempfile
import tarfile
import textwrap
import time
import unittest
from unittest.mock import Mock, patch

import base_release_acceptance as acceptance
import base_public_preserve_busy as busy_preserve


def subject_fixture():
    releases = {}
    for role, tag in acceptance.TAGS.items():
        releases[role] = {'tag': tag, 'source': (acceptance.PINNED_SOURCES.get(role) or 'ab' * 20),
            'release_id': 123, 'assets': {name: {'id': index + 1, 'size': 10,
                'sha256': hashlib.sha256(name.encode()).hexdigest()}
                for index, name in enumerate(sorted(acceptance.ASSETS))}}
    for role, images in acceptance.PINNED_IMAGES.items():
        for arch, digest in images.items():
            if digest is not None:
                releases[role]['assets']['fluxo-linux-' + arch]['sha256'] = digest
    return {'schema_version': 1, 'releases': releases}


class SubjectTest(unittest.TestCase):
    def setUp(self):
        # Explicit synthetic unit fixtures only; production remains unbound.
        source = patch.dict(acceptance.PINNED_SOURCES, {'bridge': 'ac' * 20})
        images = patch.dict(acceptance.PINNED_IMAGES,
            {'bridge': {'amd64': 'bc' * 32, 'arm64': 'de' * 32}})
        source.start()
        images.start()
        self.addCleanup(source.stop)
        self.addCleanup(images.stop)

    def test_unbound_public_bridge_subject_refuses_before_execution(self):
        value = subject_fixture()
        with patch.dict(acceptance.PINNED_SOURCES, {'bridge': None}), self.assertRaisesRegex(RuntimeError, 'exact predecessor source'):
            self.load(value)

    def test_only_stock_index_download_gets_bounded_optional_translation_adjustment(self):
        args = ['apt-get', '-o', 'APT::Update::Error-Mode=any', '-o', 'Acquire::http::No-Cache=true',
                '-o', 'Acquire::https::No-Cache=true', 'update']
        revised, seconds = acceptance.public_fixture_download_budget('stock-source-refresh', args, 180)
        self.assertEqual(seconds, 420)
        self.assertEqual(args[-1], 'update')
        self.assertEqual(revised[-1], 'update')
        self.assertIn('Acquire::Languages=none', revised)
        self.assertIn('APT::Update::Error-Mode=any', revised)
        self.assertNotIn('trusted=yes', revised)
        self.assertEqual(acceptance.public_fixture_download_budget('old_base-public-install', ['bash', 'install.sh'], 1200),
                         (['bash', 'install.sh'], 1200))
        for bad in [args[:-1] + ['install'], args + ['--allow-unauthenticated']]:
            with self.assertRaises(RuntimeError):
                acceptance.public_fixture_download_budget('stock-source-refresh', bad, 180)

    def load(self, value):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'subject.json'
            path.write_text(json.dumps(value))
            return acceptance.load_subject(path)

    def test_exact_four_release_eight_asset_subject_only(self):
        value = subject_fixture()
        self.assertEqual(self.load(value), value)
        for change in ('tag', 'source', 'missing', 'extra', 'override', 'placeholder', 'size', 'id', 'duplicate-id', 'boolean'):
            value = subject_fixture()
            subject = value['releases']['base']
            if change == 'tag': subject['tag'] = 'v0.4.53-base-test.2'
            if change == 'source': value['releases']['bootstrap']['source'] = 'fe' * 20
            if change == 'missing': subject['assets'].pop('LICENSE')
            if change == 'extra': subject['assets']['extra'] = subject['assets']['LICENSE']
            if change == 'override': value['binary_url'] = 'https://example.invalid/unsigned'
            if change == 'placeholder': subject['assets']['install.sh']['sha256'] = '0' * 64
            if change == 'size': subject['assets']['install.sh']['size'] = 0
            if change == 'id': subject['assets']['install.sh']['id'] = -1
            if change == 'duplicate-id': subject['assets']['install.sh']['id'] = subject['assets']['LICENSE']['id']
            if change == 'boolean': subject['release_id'] = True
            with self.subTest(change=change), self.assertRaises(RuntimeError):
                self.load(value)

    def test_duplicate_json_fields_refused(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'subject.json'
            path.write_text('{"schema_version":1,"schema_version":1,"releases":{}}')
            with self.assertRaisesRegex(RuntimeError, 'Duplicate'):
                acceptance.load_subject(path)

    def test_both_predecessors_bind_exact_source_and_both_public_images(self):
        for role in ('bridge', 'bootstrap', 'old_base'):
            for arch in ('amd64', 'arm64'):
                value = subject_fixture()
                value['releases'][role]['assets']['fluxo-linux-' + arch]['sha256'] = 'ef' * 32
                with self.subTest(role=role, arch=arch), self.assertRaisesRegex(RuntimeError, 'exact predecessor image'):
                    self.load(value)
            value = subject_fixture()
            value['releases'][role]['source'] = 'fe' * 20
            with self.subTest(role=role), self.assertRaisesRegex(RuntimeError, 'exact predecessor source'):
                self.load(value)


class PublicMetadataTest(unittest.TestCase):
    def test_metadata_token_is_consumed_before_first_child_and_excluded_from_custom_environment(self):
        token = 'ghs_test_read_only_in_memory_transport'
        class StopBeforeNativeWork(Exception):
            pass
        def guard(case):
            self.assertEqual(case, 'amd64-bridge')
            self.assertNotIn('FLUXO_METADATA_TOKEN', os.environ)
            self.assertEqual(acceptance._METADATA_TOKEN, token)
            inherited = subprocess.check_output([sys.executable, '-c',
                'import os; print("FLUXO_METADATA_TOKEN" in os.environ)'], text=True)
            self.assertEqual(inherited.strip(), 'False')
            custom = acceptance.command_environment(Path('/root/private-fixture'))
            self.assertNotIn('GH_TOKEN', custom)
            self.assertNotIn('FLUXO_METADATA_TOKEN', custom)
            self.assertNotIn(token, repr(custom))
            raise StopBeforeNativeWork()
        with patch.dict(os.environ, {'FLUXO_METADATA_TOKEN': token}, clear=True), \
             patch.object(acceptance, '_METADATA_TOKEN', None), \
             patch.object(sys, 'argv', ['fixture', '--subject', '/unused/subject', '--output', '/unused/output',
                '--case', 'amd64-bridge', '--go', '/unused/go']), \
             patch.object(acceptance, 'hosted_profile', side_effect=guard), \
             self.assertRaises(StopBeforeNativeWork):
            acceptance.main()

    def test_metadata_redirects_are_refused_without_forwarding_authorization(self):
        token = 'ghs_dummy_redirect_secret'
        request = acceptance.urllib.request.Request('https://api.github.com/repos/' + acceptance.REPO + '/releases/latest',
            headers={'Authorization': 'Bearer ' + token})
        opener = acceptance.urllib.request.build_opener(acceptance.RejectMetadataRedirects())
        handler = next(item for item in opener.handlers if isinstance(item, acceptance.RejectMetadataRedirects))
        for destination in ('https://example.invalid/steal', request.full_url):
            response = Mock()
            with self.subTest(destination=destination), \
                 patch.object(opener, 'open') as forward, self.assertRaises(acceptance.urllib.error.HTTPError) as refusal:
                handler.redirect_request(request, response, 302, 'Found', {'Location': destination}, destination)
            forward.assert_not_called()
            response.close.assert_called_once()
            self.assertNotIn(token, str(refusal.exception))

    def test_read_only_token_authenticates_only_fixed_api_request_without_output_or_url_exposure(self):
        token = 'ghs_test_read_only_secret_not_a_real_token'
        for configured in (None, token):
            seen = []
            def opened(request, timeout):
                seen.append(request)
                self.assertEqual(timeout, 60)
                return io.BytesIO(b'{"tag_name":"v0.4.54-base-test.1"}')
            environment = dict(os.environ)
            environment.pop('FLUXO_METADATA_TOKEN', None)
            if configured:
                environment['FLUXO_METADATA_TOKEN'] = configured
            with self.subTest(authenticated=bool(configured)), patch.dict(os.environ, environment, clear=True), \
                 patch.object(acceptance.urllib.request.OpenerDirector, 'open', side_effect=opened), \
                 patch.object(sys, 'stdout', io.StringIO()) as output, patch.object(sys, 'stderr', io.StringIO()) as errors:
                with patch.object(acceptance, '_METADATA_TOKEN', acceptance.take_metadata_token()):
                    result = acceptance.public_json('releases/latest')
            self.assertEqual(seen[0].full_url, 'https://api.github.com/repos/' + acceptance.REPO + '/releases/latest')
            self.assertEqual(seen[0].get_header('Authorization'), 'Bearer ' + token if configured else None)
            self.assertNotIn(token, seen[0].full_url + json.dumps(result) + output.getvalue() + errors.getvalue())
        with patch.object(acceptance, '_METADATA_TOKEN', token), \
             patch.object(acceptance.urllib.request.OpenerDirector, 'open') as opened:
            for path in ('https://example.invalid', 'releases/latest?token=secret', '../other', 'releases/tags/unknown'):
                with self.subTest(path=path), self.assertRaises(RuntimeError): acceptance.public_json(path)
            opened.assert_not_called()
        with patch.dict(os.environ, {'FLUXO_METADATA_TOKEN': 'bad\nheader'}), \
             patch.object(acceptance.urllib.request.OpenerDirector, 'open') as opened, self.assertRaises(RuntimeError):
            acceptance.take_metadata_token()
        opened.assert_not_called()

    def test_api_failure_diagnostic_contains_only_bounded_rate_headers(self):
        error = acceptance.urllib.error.HTTPError('https://api.github.com/repos/' + acceptance.REPO + '/releases/latest',
            403, 'private response text not exported', {'X-RateLimit-Remaining': '0', 'X-RateLimit-Resource': 'core',
                'X-RateLimit-Reset': '1795350000', 'Authorization': 'Bearer private-secret'}, None)
        self.assertEqual(acceptance.public_api_diagnostic(error), {'http_status': 403, 'rate_limit_remaining': '0',
            'rate_limit_resource': 'core', 'rate_limit_reset': '1795350000'})
        error.headers = {'X-RateLimit-Remaining': 'private-secret', 'X-RateLimit-Reset': '1' * 21,
                         'X-RateLimit-Resource': 'private-secret'}
        self.assertEqual(acceptance.public_api_diagnostic(error), {'http_status': 403})
        error.url = 'https://example.invalid/'
        self.assertIsNone(acceptance.public_api_diagnostic(error))

    def setUp(self):
        self.subject = subject_fixture()['releases']['base']
        self.release = {'id': 123, 'tag_name': self.subject['tag'], 'draft': False, 'immutable': True, 'prerelease': '-' in self.subject['tag'],
            'assets': [dict(name=name, id=a['id'], size=a['size'], digest='sha256:' + a['sha256'], state='uploaded',
                browser_download_url='https://github.com/' + acceptance.REPO + '/releases/download/' + self.subject['tag'] + '/' + name)
                for name, a in self.subject['assets'].items()]}

    def test_eight_asset_identity_must_match_reviewed_subject(self):
        acceptance.verify_metadata(self.subject, self.release)
        for field, bad in (('id', 999), ('tag_name', 'v0.4.52'), ('immutable', False), ('draft', True), ('prerelease', not self.release['prerelease'])):
            with self.subTest(field=field), self.assertRaises(RuntimeError):
                acceptance.verify_metadata(self.subject, dict(self.release, **{field: bad}))
        for field, bad in (('id', 999), ('digest', 'sha256:' + 'ab' * 32), ('size', 11),
                           ('state', 'new'), ('browser_download_url', 'https://example.invalid')):
            value = copy.deepcopy(self.release)
            value['assets'][0][field] = bad
            with self.subTest(field=field), self.assertRaises(RuntimeError):
                acceptance.verify_metadata(self.subject, value)
        value = copy.deepcopy(self.release)
        value['assets'][-1] = value['assets'][0]
        with self.assertRaises(RuntimeError): acceptance.verify_metadata(self.subject, value)


class BinaryProofTest(unittest.TestCase):
    def setUp(self):
        self.subject = subject_fixture()['releases']['base']
        self.pins = acceptance.official_pins(Path('.github/release-tool-versions.conf').read_bytes())
        self.settings = {'CGO_ENABLED': '0', 'GOOS': 'linux', 'GOARCH': 'amd64',
            'vcs.revision': self.subject['source'], 'vcs.modified': 'true'}
        self.assignments = dict(self.pins, **{'main.version': self.subject['tag'][1:]})
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.binary = Path(self.temp.name) / 'fluxo'
        header = bytearray(64)
        header[:6] = b'\x7fELF\x02\x01'
        header[18:20] = (62).to_bytes(2, 'little')
        self.binary.write_bytes(header)

    def verify(self):
        flags = shlex.join([value for k, v in self.assignments.items() for value in ('-X', k + '=' + v)])
        raw = 'fluxo: go1.26.3\n' + '\n'.join('\tbuild\t' + k + '=' + v for k, v in
            dict(self.settings, **{'-ldflags': '"-s -w ' + flags + '"'}).items())
        with patch.object(acceptance.base, 'run', return_value={'exit_code': 0, 'stdout': raw}):
            return acceptance.verify_binary(self.binary, 'amd64', self.subject, self.pins, '/go')

    def test_official_modified_true_is_recorded_and_all_19_assignments_checked(self):
        result = self.verify()
        self.assertEqual(result['official_pin_assignments_checked'], 19)
        self.assertEqual(result['vcs_modified'], 'true')
        self.assertNotIn('build_metadata', result)
        self.settings['vcs.modified'] = 'false'
        self.assertEqual(self.verify()['vcs_modified'], 'false')

    def test_wrong_source_cgo_arch_and_each_individual_pin_fail(self):
        for key, bad in (('CGO_ENABLED', '1'), ('GOOS', 'darwin'), ('GOARCH', 'arm64'),
                         ('vcs.revision', 'fe' * 20), ('vcs.modified', 'unknown')):
            with self.subTest(key=key), patch.dict(self.settings, {key: bad}), self.assertRaises(RuntimeError):
                self.verify()
        for key in self.pins:
            with self.subTest(key=key), patch.dict(self.assignments, {key: 'wrong'}), self.assertRaises(RuntimeError):
                self.verify()
        self.assignments['extra.assignment'] = 'unreviewed'
        with self.assertRaises(RuntimeError): self.verify()

    def test_real_elf_machine_required(self):
        self.binary.write_bytes(b'\x7fELF' + b'0' * 60)
        with self.assertRaisesRegex(RuntimeError, 'ELF'):
            self.verify()

    def test_preview_flag_is_absent_for_both_current_base_subjects(self):
        self.assignments[acceptance.PREVIEW_ASSIGNMENT] = acceptance.TAGS['old_base']
        with self.assertRaises(RuntimeError): self.verify()
        self.subject = subject_fixture()['releases']['old_base']
        self.settings['vcs.revision'] = self.subject['source']
        self.assignments['main.version'] = self.subject['tag'][1:]
        with self.assertRaises(RuntimeError): self.verify()
        self.assignments.pop(acceptance.PREVIEW_ASSIGNMENT)
        self.assertEqual(self.verify()['official_pin_assignments_checked'], 19)
        # Historical .1 still requires its own exact scoped assignment.
        self.subject['tag'] = 'v0.4.54-base-test.1'
        self.assignments['main.version'] = self.subject['tag'][1:]
        with self.assertRaises(RuntimeError): self.verify()
        self.assignments[acceptance.PREVIEW_ASSIGNMENT] = self.subject['tag']
        self.assertEqual(self.verify()['official_pin_assignments_checked'], 19)


class PublicRelayTest(unittest.TestCase):
    def fixture(self, directory):
        source, output = directory / 'private', directory / 'output'
        source.mkdir(mode=0o700)
        output.mkdir()
        subject = subject_fixture()['releases']['base']
        for name in acceptance.ASSETS:
            raw = ('authentic-public-' + name).encode()
            (source / name).write_bytes(raw)
            subject['assets'][name].update(size=len(raw), sha256=hashlib.sha256(raw).hexdigest())
        proof = {key: subject[key] for key in ('tag', 'source', 'release_id', 'assets')}
        proof.update(immutable=True, source_identical_installer=True, signed_subjects_verified=list(acceptance.SIGNED),
            pinned_verifier={'version': '2.94.0', 'archive_sha256': 'ab' * 32, 'executable_sha256': 'cd' * 32},
            binaries={arch: {'sha256': subject['assets']['fluxo-linux-' + arch]['sha256'],
                'goarch': arch, 'cgo_enabled': False, 'source': subject['source'], 'vcs_modified': 'true',
                'official_pin_assignments_checked': 19} for arch in ('amd64', 'arm64')})
        (source / 'credentials.log').write_text('private-secret-never-export')
        return source, output, subject, proof

    def test_only_eight_public_assets_and_safe_complete_verification_are_atomically_relayed(self):
        with tempfile.TemporaryDirectory() as directory:
            source, output, subject, proof = self.fixture(Path(directory))
            result = acceptance.export_public_assets(source, output, subject, proof, 'ef' * 20)
            relay = output / 'public-assets'
            self.assertEqual({p.name for p in relay.iterdir()}, acceptance.ASSETS | {'verified-public-release.json'})
            self.assertTrue(result['verified_before_native_execution'])
            for name in acceptance.ASSETS:
                self.assertEqual((relay / name).read_bytes(), (source / name).read_bytes())
                self.assertEqual((relay / name).stat().st_mode & 0o777, 0o644)
            report = json.loads((relay / 'verified-public-release.json').read_text())
            self.assertEqual(report['release'], proof)
            self.assertEqual(report['fixture_source'], 'ef' * 20)
            self.assertNotIn('private-secret', json.dumps(report))

    def test_partial_provenance_changed_bytes_symlinks_or_extra_private_proof_never_export(self):
        for defect in ('signature', 'binary-proof', 'private-proof', 'tamper', 'symlink'):
            with self.subTest(defect=defect), tempfile.TemporaryDirectory() as directory:
                source, output, subject, proof = self.fixture(Path(directory))
                if defect == 'signature': proof['signed_subjects_verified'].pop()
                if defect == 'binary-proof': proof['binaries']['arm64']['source'] = 'fe' * 20
                if defect == 'private-proof': proof['pinned_verifier']['raw_private_log'] = 'must not export'
                if defect == 'tamper': (source / 'LICENSE').write_text('different')
                if defect == 'symlink':
                    (source / 'LICENSE').unlink()
                    (source / 'LICENSE').symlink_to(source / 'credentials.log')
                with self.assertRaises(RuntimeError):
                    acceptance.export_public_assets(source, output, subject, proof, 'ef' * 20)
                self.assertFalse((output / 'public-assets').exists())
                self.assertFalse((output / '.public-assets.pending').exists())


class PreviewAndNodeTest(unittest.TestCase):
    def test_busy_preserve_requires_owned_real_lease_state(self):
        state = {'upgrade': {'id': 'owned', 'pid': 123}, 'holds': {'actual-entry': 'owned'}}
        busy_preserve.verify_lease_state(state, 'owned', 123)
        for changed in (dict(state, upgrade={'id': 'other', 'pid': 123}),
                        dict(state, upgrade={'id': 'owned', 'pid': 456}),
                        dict(state, holds={}), dict(state, holds={'actual-entry': 'foreign'})):
            with self.assertRaises(RuntimeError): busy_preserve.verify_lease_state(changed, 'owned', 123)

    def test_busy_preserve_requires_wait_before_reuse_and_actual_child_completion_inside_call(self):
        waited = ('Waiting for earlier cron workers to finish before continuing the upgrade...\n'
                  'Earlier cron workers finished; continuing the upgrade.\n' + acceptance.node.REUSED)
        busy_preserve.verify_natural_preserve_completion(waited, 10, 20, 30)
        for begun, complete, end in ((20, 10, 30), (20, 20, 30), (10, 31, 30)):
            with self.subTest(complete=complete), self.assertRaises(RuntimeError):
                busy_preserve.verify_natural_preserve_completion(waited, begun, complete, end)
        for raw in (acceptance.node.REUSED, acceptance.node.REUSED + '\n' + waited,
                    waited.replace('Earlier cron workers finished; continuing the upgrade.', ''),
                    waited + '\nInstalling Corepack'):
            with self.subTest(raw=raw), self.assertRaises(RuntimeError):
                busy_preserve.verify_natural_preserve_completion(raw, 10, 20, 30)

    def test_current_contract_uses_stable059_without_historical_preview_admission(self):
        current = {'role': 'base', 'bridge_release': 'v0.4.59'}
        acceptance.base_release_contract(current, acceptance.TAGS['base'])
        for changed in (dict(current, role='bridge'), dict(current, bridge_release='v0.4.53'),
                        dict(current, preview_bridge_admission={})):
            with self.subTest(changed=changed), self.assertRaises(RuntimeError):
                acceptance.base_release_contract(changed, acceptance.TAGS['base'])
        preview = {'base_tag': 'v0.4.54-base-test.1', 'bridge_tag': 'v0.4.54-bridge-test.7',
            'bridge_source': 'bec82832c07a5a7dbd64a318a965b3831edb00d5',
            'amd64_sha256': 'd3b10d64f15ee64326c9c63528c08749531d229ea967014210bb531d23cb00cd',
            'arm64_sha256': '0cb7b04e266848dd2c64976280cb6c7755e62aa37b175d8a02dae2cc444862a0'}
        historical = {'role': 'base', 'bridge_release': 'v0.4.53', 'preview_bridge_admission': preview}
        acceptance.base_release_contract(historical, 'v0.4.54-base-test.1')
        for field in preview:
            changed = copy.deepcopy(historical)
            changed['preview_bridge_admission'][field] = 'unknown'
            with self.subTest(field=field), self.assertRaises(RuntimeError):
                acceptance.base_release_contract(changed, 'v0.4.54-base-test.1')

    def test_actual_selected_update_requires_reuse_message_no_repair_and_identical_payload(self):
        proof = {'sha256': 'ab' * 32}
        before = {'selection': {'node': '24.16.0'}, 'payload': {'trees': 'independent-tree-proof'},
                  'versions': {'version': 'v24.16.0'}, 'receipt': proof}
        after = copy.deepcopy(before)
        result = acceptance.verified_node_preservation(acceptance.node.REUSED, before, after, False)
        self.assertTrue(result['actual_preserve_path'])
        self.assertFalse(result['registry_install_prepare_invoked'])
        for key in before:
            changed = copy.deepcopy(after)
            changed[key] = None
            with self.subTest(key=key), self.assertRaises(RuntimeError):
                acceptance.verified_node_preservation(acceptance.node.REUSED, before, changed, False)
        for suffix in ('Installing Corepack', 'Preparing pnpm', 'Preparing Yarn', 'registry.npmjs.org',
                       'Authenticating existing Bun'):
            with self.subTest(suffix=suffix), self.assertRaises(RuntimeError):
                acceptance.verified_node_preservation(acceptance.node.REUSED + '\n' + suffix, before, after, False)
        with self.assertRaises(RuntimeError): acceptance.verified_node_preservation('Node ready', before, after, False)

    def test_bridge_enrollment_requires_authentication_but_ordinary_update_must_already_have_proof(self):
        before = {'selection': {}, 'payload': {}, 'versions': {}, 'receipt': None}
        after = dict(before, receipt={'sha256': 'ab' * 32})
        enrolled = acceptance.node.REUSED + '\nAuthenticating the installed Node.js release\n' + '\n'.join(
            'Authenticating existing ' + name for name in ('Corepack', 'pnpm', 'Yarn', 'Bun'))
        self.assertTrue(acceptance.verified_node_preservation(enrolled, before, after, True)['authenticated_enrollment'])
        with self.assertRaises(RuntimeError): acceptance.verified_node_preservation(enrolled, before, after, False)
        with self.assertRaises(RuntimeError): acceptance.verified_node_preservation(acceptance.node.REUSED, before, after, True)


class SignedReleaseTest(unittest.TestCase):
    def test_all_four_signed_subjects_bind_tag_source_and_official_hosted_workflow_before_metadata_execution(self):
        subject = subject_fixture()['releases']['base']
        pin_raw = Path('.github/release-tool-versions.conf').read_bytes()
        pins = acceptance.parse_pins(pin_raw)
        payloads = {name: name.encode() for name in acceptance.ASSETS}
        payloads['TOOLCHAIN-VERSIONS'] = ('\n'.join(label + ' ' + pins[key] for label, key in
            zip(acceptance.TOOLCHAIN_LABELS, (*acceptance.PIN_NAMES.values(), 'ATTESTATION_GH_VERSION'))) + '\n').encode()
        payloads['SHA256SUMS'] = ''.join(hashlib.sha256(payloads[name]).hexdigest() + '  ' + name + '\n'
            for name in sorted(acceptance.CHECKSUMMED)).encode()
        subject['assets'] = {name: {'id': i + 1, 'size': len(raw), 'sha256': hashlib.sha256(raw).hexdigest()}
            for i, (name, raw) in enumerate(payloads.items())}
        def download(_subject, name, target, expected):
            target.write_bytes(payloads[name])
            acceptance.require(acceptance.base.digest(target) == expected, 'Pinned bytes differ')
        sources = {'install.sh': payloads['install.sh'], 'ui-site/public/install.sh': payloads['install.sh'],
            'LICENSE': payloads['LICENSE'], '.github/release-tool-versions.conf': pin_raw, 'go.mod': b'module fluxo\ngo 1.26.3\n'}
        with tempfile.TemporaryDirectory() as directory, \
             patch.object(acceptance, 'git', return_value=(subject['source'] + '\n').encode()), \
             patch.object(acceptance, 'public_json', return_value={}), \
             patch.object(acceptance, 'verify_metadata') as metadata, \
             patch.object(acceptance, 'download_public_subject', side_effect=download), \
             patch.object(acceptance, 'source_file', side_effect=lambda source, path: sources[path]), \
             patch.object(acceptance, 'pinned_verifier', return_value=(Path('/pinned/gh'), {'verified': True})), \
             patch.object(acceptance, 'verify_binary', return_value={'checked': True}) as binary:
            command = Mock(return_value='verified')
            result = acceptance.verify_release('base', subject, Path(directory), command, '/go')
            metadata.assert_called_once_with(subject, {})
            self.assertEqual(binary.call_count, 2)
            self.assertEqual({call.args[1] for call in binary.call_args_list}, {'amd64', 'arm64'})
            self.assertEqual(result['signed_subjects_verified'], list(acceptance.SIGNED))
            self.assertEqual(command.call_count, 4)
            for call in command.call_args_list:
                argv = call.args[1]
                self.assertIn('--deny-self-hosted-runners', argv)
                self.assertEqual(argv[argv.index('--source-digest') + 1], subject['source'])
                self.assertEqual(argv[argv.index('--source-ref') + 1], 'refs/tags/' + subject['tag'])
                self.assertEqual(argv[argv.index('--signer-workflow') + 1], acceptance.REPO + '/.github/workflows/release.yml')
            binary.reset_mock()
            with self.assertRaisesRegex(RuntimeError, 'signature refused'):
                acceptance.verify_release('refused', subject, Path(directory), Mock(side_effect=RuntimeError('signature refused')), '/go')
            binary.assert_not_called()
            sources['install.sh'] = b'other source installer'
            with self.assertRaisesRegex(RuntimeError, 'exact source'):
                acceptance.verify_release('different-source', subject, Path(directory), command, '/go')
            binary.assert_not_called()


class VerifierBootstrapTest(unittest.TestCase):
    def test_exact_source_pinned_archive_precedes_any_verifier_execution(self):
        for change in ('none', 'digest', 'alias', 'duplicate'):
            with self.subTest(change=change), tempfile.TemporaryDirectory() as directory:
                data = io.BytesIO()
                with tarfile.open(fileobj=data, mode='w:gz') as bundle:
                    member = tarfile.TarInfo('gh_2.94.0_linux_amd64/bin/gh')
                    if change == 'alias':
                        member.type, member.linkname = tarfile.SYMTYPE, '/untrusted'
                        bundle.addfile(member)
                    else:
                        member.size = 4
                        bundle.addfile(member, io.BytesIO(b'tool'))
                        if change == 'duplicate': bundle.addfile(member, io.BytesIO(b'tool'))
                raw = data.getvalue()
                sha = hashlib.sha256(raw).hexdigest() if change != 'digest' else 'a' * 64
                source = ('ATTESTATION_GH_VERSION="2.94.0"\nATTESTATION_GH_AMD64_SHA256="' + sha + '"\n').encode()
                command = Mock(return_value='gh version 2.94.0 (2026-01-01)\n')
                with patch.object(acceptance, 'source_file', return_value=source), \
                     patch.object(acceptance.platform, 'machine', return_value='x86_64'), \
                     patch.object(acceptance.urllib.request, 'urlopen', return_value=io.BytesIO(raw)):
                    if change == 'none':
                        path, proof = acceptance.pinned_verifier(subject_fixture()['releases']['base'], Path(directory), command)
                        self.assertEqual(path.read_bytes(), b'tool')
                        self.assertEqual(proof['archive_sha256'], sha)
                        self.assertEqual(path.stat().st_mode & 0o777, 0o700)
                        command.assert_called_once()
                    else:
                        with self.assertRaises(RuntimeError):
                            acceptance.pinned_verifier(subject_fixture()['releases']['base'], Path(directory), command)
                        command.assert_not_called()


class RetentionCompatibilityTest(unittest.TestCase):
    def test_a_new_origin_request_cannot_mask_lost_old_aggregate(self):
        requests = [0]
        old = {'retention_days': 30, 'retained_requests': 1}
        observer, api = Mock(), Mock()
        observer.API.return_value = api
        api.request.side_effect = [{'retention_days': 30, 'master_enabled': True,
                                    'sites': [{'site_id': 1, 'enabled': True}]},
                                   {'totals': {'requests': requests[0]}}]
        def origin(*args):
            requests[0] += 1
            return {'request_ok': True}
        with patch.object(acceptance.base, 'application_checks', side_effect=origin) as application, \
             patch.object(acceptance.base, 'retention_check') as select_manual, self.assertRaises(RuntimeError):
            acceptance.release_application_checks(observer, {'site_id': 1}, 'base', old, Mock())
        self.assertEqual(requests, [0])
        application.assert_not_called()
        select_manual.assert_not_called()

    def test_three_updates_preserve_the_probe_s_actual_disabled_selection(self):
        seed = {'site_id': 1}
        old = {'retention_days': 0, 'retained_requests': 4}
        state = {'retention_days': 0, 'master_enabled': True, 'sites': [{'site_id': 1, 'enabled': True}]}
        api, observer = Mock(), Mock()
        observer.API.return_value = api
        def read(method, path):
            self.assertEqual(method, 'GET')
            return copy.deepcopy(state) if path == '/traffic-analytics' else {'totals': {'requests': 4}}
        api.request.side_effect = read
        def probe(_observer, _seed, previous=None):
            if previous is not None:
                state['master_enabled'] = False  # Shared real probe deliberately drains collection.
            return old
        with patch.object(acceptance.base, 'retention_check', side_effect=probe) as check:
            first = acceptance.release_retention(observer, seed, 'old_base', None)
            self.assertEqual(first, dict(old, master_enabled=True, site_enabled=True))
            second = acceptance.release_retention(observer, seed, 'base', first)
            self.assertEqual(second, dict(old, master_enabled=False, site_enabled=True))
            self.assertEqual(check.call_count, 2)
            third = acceptance.release_retention(observer, seed, 'base', second)
            self.assertFalse(third['master_enabled'])
            self.assertTrue(third['site_enabled'])
            self.assertTrue(third['collection_state_preserved'])
            self.assertEqual(third['retained_requests'], 4)
            self.assertFalse(third['new_traffic_requested'])
            self.assertEqual(check.call_count, 2)  # OFF must never be repaired into ON for a sample.

    def test_disabled_history_selection_policy_and_aggregate_loss_still_refuse(self):
        seed = {'site_id': 1}
        previous = {'retention_days': 0, 'retained_requests': 4, 'master_enabled': False, 'site_enabled': True}
        state = {'retention_days': 0, 'master_enabled': False, 'sites': [{'site_id': 1, 'enabled': True}]}
        api, observer = Mock(), Mock()
        observer.API.return_value = api
        for changed, total in ((dict(state, retention_days=30), 4), (dict(state, master_enabled=True), 4),
                               (dict(state, sites=[]), 4), (dict(state, sites=[{'site_id': 1, 'enabled': False}]), 4),
                               (state, 3)):
            api.request.side_effect = [changed, {'totals': {'requests': total}}]
            with self.subTest(changed=changed, total=total), \
                 patch.object(acceptance.base, 'retention_check') as check, self.assertRaises(RuntimeError):
                acceptance.release_retention(observer, seed, 'base', previous)
            check.assert_not_called()

    def test_collection_snapshot_requires_actual_boolean_selections(self):
        for state in ({'master_enabled': 1, 'sites': [{'site_id': 1, 'enabled': True}]},
                      {'master_enabled': False, 'sites': [{'site_id': 1, 'enabled': None}]},
                      {'master_enabled': False, 'sites': []}):
            with self.subTest(state=state), self.assertRaises(RuntimeError):
                acceptance.retention_selection(state, 1)


class PublicInstallerTest(unittest.TestCase):
    def test_workflow_shell_passes_exact_unquoted_argument_values_and_real_continuations(self):
        workflow = Path('.github/workflows/base-release-acceptance.yml').read_text()
        step = workflow.split('      - name: Bounded signed public bridge-to-base and ordinary-update acceptance\n', 1)[1]
        block = step.split('      - name: Exact-public CLI and installer terminal presentation\n', 1)[0].split('        run: |\n', 1)[1]
        block = textwrap.dedent(block).replace('${{ matrix.case }}', 'amd64-bridge')
        values = {'GITHUB_ACTIONS': 'true', 'GITHUB_REF': acceptance.BRANCH, 'GITHUB_SHA': 'ab' * 20,
            'GITHUB_REPOSITORY': acceptance.REPO, 'GITHUB_WORKFLOW': acceptance.WORKFLOW,
            'RUNNER_ARCH': 'X64', 'RUNNER_ENVIRONMENT': 'github-hosted',
            'ImageOS': 'ubuntu24', 'ImageVersion': '20261122.1', 'RUNNER_TEMP': '/tmp/runner directory with spaces'}
        self.assertIn('          FLUXO_METADATA_TOKEN: ${{ github.token }}\n', step)
        self.assertNotIn('${{ github.token }}', block)
        token = 'ghs_dummy_read_only_test_secret'
        with tempfile.TemporaryDirectory() as directory:
            capture = Path(directory) / 'argv'
            # The shell functions intercept sudo and go: this test never runs
            # the root installer, env, package commands, or a Go executable.
            program = ('sudo() { test "$FLUXO_METADATA_TOKEN" = "$EXPECTED_TOKEN"; printf "%s\\0" "$@" > "$CAPTURE"; }\n'
                       'go() { :; }\n' + block)
            subprocess.run(['bash', '-eu'], input=program, text=True, check=True, capture_output=True,
                env=dict(os.environ, **values, CAPTURE=str(capture), FLUXO_METADATA_TOKEN=token, EXPECTED_TOKEN=token))
            argv = [value.decode() for value in capture.read_bytes().split(b'\0')[:-1]]
        expected = ['--preserve-env=FLUXO_METADATA_TOKEN', 'env', 'FLUXO_BASE_RELEASE_ACCEPTANCE=1',
            *[key + '=' + value for key, value in values.items() if key != 'RUNNER_TEMP'],
            'PYTHONDONTWRITEBYTECODE=1', 'python3', 'scripts/ci/base_release_acceptance.py',
            '--subject', 'scripts/ci/evidence/base-release-acceptance-subject.json',
            '--output', values['RUNNER_TEMP'] + '/base-public-report', '--case', 'amd64-bridge', '--go', 'go']
        self.assertEqual(argv, expected)
        self.assertNotIn(token, repr(argv))

    def test_selected_architecture_workflow_inputs_do_not_expand_unique_native_cases(self):
        workflow = Path('.github/workflows/base-release-acceptance.yml').read_text()
        self.assertIn('options: [bridge]', workflow)
        self.assertIn("group: base-public-release-${{ github.ref }}-${{ inputs.cases || 'bridge' }}", workflow)
        self.assertIn('cancel-in-progress: false', workflow)
        self.assertIn('default: bridge', workflow)
        self.assertNotIn("|| inputs.cases != 'all' &&", workflow)
        self.assertIn("startsWith(matrix.case, 'arm64-') && 'arm64' || 'amd64'", workflow)
        # Decode the literal matrix alternatives, including the no-input push
        # default. No YAML parser or privileged/native execution is needed.
        matrix = next(line for line in workflow.splitlines() if 'include: ${{ fromJSON(' in line)
        alternatives = __import__('re').findall(r"'([\[][^']*\])'", matrix)
        rows = [json.loads(value) for value in alternatives]
        self.assertEqual([[row['case'] for row in group] for group in rows], [
            ['amd64-bridge']])
        self.assertEqual({row['case'] for group in rows for row in group}, {'amd64-bridge'})
        self.assertIn('options: [bridge]', workflow)
        self.assertIn('default: bridge', workflow)

    def test_healthy_ordinary_update_uses_remembered_node_selection_not_a_new_install_request(self):
        installer = Path('/private/base/install.sh')
        self.assertIn('--no-node', acceptance.installer_command(installer))
        selected = acceptance.installer_command(installer, managed_node=True)
        self.assertIn('--node', selected)
        self.assertNotIn('--no-node', selected)
        remembered = acceptance.installer_command(installer, reinstall=True, remembered_node=True)
        self.assertIn('--reinstall', remembered)
        self.assertNotIn('--node', remembered)
        self.assertNotIn('--no-node', remembered)
        with self.assertRaises(RuntimeError):
            acceptance.installer_command(installer, managed_node=True, remembered_node=True)

    def test_every_same_release_update_forces_full_public_path(self):
        command = acceptance.installer_command(Path('/private/base/install.sh'), reinstall=True)
        self.assertEqual(command.count('--reinstall'), 1)
        self.assertEqual(command[0], 'bash')
        self.assertFalse(any('local-binary' in flag or 'attestation' in flag for flag in command))
        self.assertNotIn('--reinstall', acceptance.installer_command(Path('/private/base/install.sh')))
        good = 'Fluxo release provenance verified against signed provenance.\nFluxo 0.4.53-base-test.1 installed successfully!'
        acceptance.require_public_install(good)
        for raw in ('Fluxo is already up to date', good + '\nSkipping release attestation',
                    good + '\nRelease attestation verification was explicitly disabled',
                    'Fluxo release provenance verified', 'Fluxo 0.4.53 installed successfully!'):
            with self.subTest(raw=raw), self.assertRaises(RuntimeError):
                acceptance.require_public_install(raw)

    def test_private_stream_observer_exports_only_fixed_phase_labels(self):
        with tempfile.TemporaryDirectory() as directory:
            log = Path(directory) / 'private.log'
            boundaries = []
            code = acceptance.logged_process([sys.executable, '-c',
                'print("Downloading and validating Fluxo secret-output"); print("sensitive private line"); '
                'print("Fluxo 0.4.53-base-test.1 installed successfully!")'], dict(os.environ), None,
                log, 5, time.monotonic(), boundaries, acceptance.installer_boundaries('0.4.53-base-test.1'))
            self.assertEqual(code, 0)
            self.assertEqual([x['boundary'] for x in boundaries], ['public_download', 'success'])
            self.assertNotIn('secret', json.dumps(boundaries))
            self.assertEqual(log.stat().st_mode & 0o777, 0o600)

    def test_shared_node_stream_default_rules_remain_unchanged(self):
        with tempfile.TemporaryDirectory() as directory:
            boundaries = []
            code = acceptance.logged_process([sys.executable, '-c',
                'print("Configuring systemd service..."); '
                'print("Fluxo 0.0.0-base.dev installed successfully!"); '
                'print("Fluxo 0.4.53-base-test.1 installed successfully!")'], dict(os.environ), None,
                Path(directory) / 'private.log', 5, time.monotonic(), boundaries)
            self.assertEqual(code, 0)
            self.assertEqual([x['boundary'] for x in boundaries], ['systemd', 'success'])


class NativeGuardTest(unittest.TestCase):
    def test_v2_release_retains_v1_and_requires_exact_extended_capability(self):
        def cap(features):
            return {'format': 1, 'role_contracts': {'system-task-optional-profile': list(features)}}
        self.assertEqual(set(acceptance.optional_profiles(cap(acceptance.OPTIONAL_V2), 'v0.4.54-bridge-test.1')), acceptance.OPTIONAL_V2)
        self.assertEqual(set(acceptance.optional_profiles(cap(acceptance.OPTIONAL_MANUAL), 'v0.4.54')), acceptance.OPTIONAL_MANUAL)
        self.assertEqual(set(acceptance.optional_profiles(cap(acceptance.OPTIONAL_MANUAL), 'v0.4.54-bridge-test.2')), acceptance.OPTIONAL_MANUAL)
        for tag in ('v0.4.54-bridge-test.6', 'v0.4.54-bridge-test.7', 'v0.4.54-base-test.1', *acceptance.TAGS.values()):
            self.assertEqual(set(acceptance.optional_profiles(cap(acceptance.OPTIONAL_MANUAL), tag)), acceptance.OPTIONAL_MANUAL)
        self.assertEqual(set(acceptance.optional_profiles(cap(acceptance.OPTIONAL_V1), 'v0.4.53')), acceptance.OPTIONAL_V1)
        self.assertEqual(acceptance.optional_profiles({'format': 1}, 'v0.4.52-base-test.2'), [])
        for features, tag in ((acceptance.OPTIONAL_V1, 'v0.4.54'),
                              (acceptance.OPTIONAL_V2, 'v0.4.54'),
                              (acceptance.OPTIONAL_MANUAL, 'v0.4.54-bridge-test.1'),
                              ({'nginx-conditional-v2'}, 'v0.4.54'),
                              (acceptance.OPTIONAL_V2, 'v0.4.53'),
                              (list(acceptance.OPTIONAL_V2) * 2, 'v0.4.54')):
            with self.subTest(tag=tag, features=features), self.assertRaises(RuntimeError):
                acceptance.optional_profiles(cap(features), tag)

    def test_apt_trace_exports_only_apt_stderr_and_redacts_urls(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / 'bridge-apt-trace.1').write_text(
                'execve("/usr/bin/apt-get", ["apt-get"], []) = 0\n'
                'write(2, "E", 1) = 1\n'
                'write(2, ": Failed to fetch https://name:secret@example.invalid/private?token=private\\n", 99) = 99\n'
                'write(2, "W: https://packages.sury.org/php/private?token=private\\n", 99) = 99\n'
                'write(1, "bootstrap-private", 17) = 17\n')
            (root / 'bridge-apt-trace.2').write_text('write(2, "E: unrelated-private", 20) = 20\n')
            values = acceptance.apt_trace_diagnostics(root)
            self.assertEqual(values, ['E: Failed to fetch <repository-url>', 'W: <repository:packages.sury.org>'])
            self.assertNotIn('private', repr(values))
            self.assertNotIn('secret', repr(values))

    def test_predecessor_observer_preserves_argv_and_limits_diagnostic_source(self):
        argv = ['/usr/bin/bash', '/private/public/install.sh', '--no-node']
        root = Path('/private/fixture')
        with patch.object(acceptance.os, 'access', return_value=True):
            observed, enabled = acceptance.predecessor_apt_observer('old_base-public-install', argv, root)
            normal, normal_enabled = acceptance.predecessor_apt_observer('bootstrap-normal-public-install', argv, root)
        self.assertTrue(enabled)
        self.assertTrue(normal_enabled)
        self.assertEqual(normal, observed)
        self.assertEqual(observed[-len(argv):], argv)
        self.assertEqual(observed[:3], ['/usr/bin/strace', '-ff', '-qq'])
        for stage in ('base-public-install', 'base-ordinary-update', 'api GET /server/nginx-updates'):
            unchanged, enabled = acceptance.predecessor_apt_observer(stage, argv, root)
            self.assertIs(unchanged, argv)
            self.assertFalse(enabled)
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            (directory / 'predecessor-apt-trace.1').write_text(
                'execve("/usr/bin/apt-get", ["apt-get"], []) = 0\n'
                'write(2, "E: Failed to fetch https://packages.sury.org/php/private?token=secret hash mismatch\\n", 100) = 100\n')
            (directory / 'bridge-apt-trace.2').write_text(
                'execve("/usr/bin/apt-get", ["apt-get"], []) = 0\n'
                'write(2, "E: unrelated trace", 18) = 18\n')
            self.assertEqual(acceptance.apt_trace_diagnostics(directory, 'predecessor-apt-trace'),
                ['E: Failed to fetch <repository:packages.sury.org> hash mismatch'])
            with self.assertRaises(RuntimeError):
                acceptance.apt_trace_diagnostics(directory, '../*')

    def test_retained_scheduler_execution_requires_original_or_current_signed_image(self):
        old, current, unknown = ('ab' * 32, 'cd' * 32, 'ef' * 32)
        def invocation(image):
            return {'helper_sha256': image, 'helper': '/var/lib/fluxo-scheduler/helpers/' + image}
        for actual, first, dispatcher in ((old, None, old), (old, old, current), (current, old, old)):
            panel = old if first is None else current
            result = acceptance.scheduler_image_proof(invocation(actual), panel, first, actual, actual, dispatcher)
            self.assertEqual(result['helper_sha256'], actual)
        for actual, first, worker, helper, dispatcher in (
                (old, None, old, old, current), (old, None, old, old, old),
                (unknown, old, unknown, unknown, current), (old, old, unknown, old, current),
                (old, old, old, unknown, current), (old, old, old, old, unknown)):
            with self.subTest(actual=actual, first=first, worker=worker, helper=helper, dispatcher=dispatcher), \
                 self.assertRaisesRegex(RuntimeError, 'authenticated public images'):
                acceptance.scheduler_image_proof(invocation(actual), current, first, worker, helper, dispatcher)
        value = invocation(old)
        value['helper'] = '/unbound/helper'
        with self.assertRaises(RuntimeError):
            acceptance.scheduler_image_proof(value, current, old, old, old, current)

    def test_original_database_projection_preserves_complete_history_snapshot(self):
        retained = {'/protected/archive': 'ab' * 32, '/protected/history/receipt.json': 'cd' * 32}
        captured = {'retained': retained, 'root_history': {'unit': 'ef' * 32}}
        projected = {'columns': {'users': ['id'], 'sites': ['id'], 'crons': ['id']},
                     'users': 'users-hash', 'sites': 'sites-hash', 'crons': 'crons-hash',
                     'retained': {'/protected/archive': 'ab' * 32}}
        database = Mock()
        database.execute.side_effect = [
            [(0, 'id'), (1, 'created_at')], Mock(fetchall=Mock(return_value=[(1, 'old-date')]))]
        connection = Mock()
        connection.__enter__ = Mock(return_value=database)
        connection.__exit__ = Mock(return_value=False)
        with patch.object(acceptance.base, 'capture_invariants', return_value=captured), \
             patch.object(acceptance.base, 'installation_invariants', return_value=projected), \
             patch.object(acceptance.sqlite3, 'connect', return_value=connection), \
             patch.object(acceptance.pwd, 'getpwnam', return_value=Mock(pw_uid=123, pw_gid=123)), \
             patch.object(acceptance.base, 'digest', return_value='ff' * 32), \
             patch.object(acceptance.Path, 'rglob', return_value=[]):
            after = acceptance.preservation_snapshot({}, {'columns': projected['columns'],
                                                        'deployment_columns': ['id', 'created_at']})
        self.assertEqual(after['retained'], retained)
        self.assertEqual(after['root_history'], {'unit': 'ef' * 32})
        for key in ('columns', 'users', 'sites', 'crons'):
            self.assertEqual(after[key], projected[key])

    def test_preservation_diagnostics_keep_original_refusal(self):
        before = {'retained': {'/protected/archive': 'ab' * 32}, 'root_history': {'unit': 'cd' * 32}}
        report = {}
        self.assertTrue(acceptance.compare_preservation(before, copy.deepcopy(before), report, 'predecessor'))
        self.assertEqual(report, {})
        after = copy.deepcopy(before)
        after['root_history']['unit'] = 'ef' * 32
        with self.assertRaisesRegex(RuntimeError, 'Retained execution'):
            acceptance.compare_preservation(before, after, report, 'predecessor')
        self.assertEqual(report['predecessor_retained_mismatches'], [{'category': 'root_history',
            'path': 'unit', 'before_sha256': 'cd' * 32, 'after_sha256': 'ef' * 32}])
        self.assertEqual(report['predecessor_retained_mismatch_count'], 1)

    def test_public_metadata_only_retries_one_transient_http_error(self):
        def error(code):
            return acceptance.urllib.error.HTTPError('https://api.github.com/', code, 'failure', {}, None)
        with patch.object(acceptance.urllib.request.OpenerDirector, 'open', side_effect=[error(503), io.BytesIO(b'{"id":1}')]) as fetch, \
             patch.object(acceptance.time, 'sleep') as sleep:
            self.assertEqual(acceptance.public_json('releases/latest'), {'id': 1})
            self.assertEqual(fetch.call_count, 2)
            sleep.assert_called_once_with(2)
        for code in (403, 404, 503):
            with self.subTest(code=code), \
                 patch.object(acceptance.urllib.request.OpenerDirector, 'open', side_effect=error(code)) as fetch, \
                 patch.object(acceptance.time, 'sleep'), self.assertRaises(acceptance.urllib.error.HTTPError):
                acceptance.public_json('releases/latest')
            self.assertEqual(fetch.call_count, 2 if code == 503 else 1)

    def test_post_prepare_guard_uses_actual_hostname_despite_cached_uname(self):
        for arch in ('amd64', 'arm64'):
            expected = acceptance.base.HOSTS[arch, '24.04', 'cron']
            with self.subTest(arch=arch), \
                 patch.object(acceptance.platform, 'node', return_value='original-hosted-runner'), \
                 patch.object(acceptance.socket, 'gethostname', return_value=expected):
                acceptance.require_named_fixture(arch)
            with patch.object(acceptance.platform, 'node', return_value=expected), \
                 patch.object(acceptance.socket, 'gethostname', return_value='unexpected-host'), \
                 self.assertRaisesRegex(RuntimeError, 'Original named native fixture'):
                acceptance.require_named_fixture(arch)

    def test_three_native_noble_update_cases_and_original_named_hosts(self):
        self.assertEqual(acceptance.CASES, {'amd64-bridge': ('amd64', 'bridge'), 'arm64-bridge': ('arm64', 'bridge'), 'amd64-base': ('amd64', 'old_base')})
        env = {'FLUXO_BASE_RELEASE_ACCEPTANCE': '1', 'GITHUB_ACTIONS': 'true',
            'RUNNER_ENVIRONMENT': 'github-hosted', 'GITHUB_WORKFLOW': acceptance.WORKFLOW,
            'GITHUB_REF': acceptance.BRANCH, 'GITHUB_REPOSITORY': acceptance.REPO,
            'RUNNER_ARCH': 'X64', 'ImageOS': 'ubuntu24', 'ImageVersion': '20261120.1'}
        with patch.dict(os.environ, env, clear=True), patch.object(acceptance.os, 'geteuid', return_value=0), \
             patch.object(acceptance.platform, 'machine', return_value='x86_64'), \
             patch.object(acceptance.Path, 'read_text', return_value='ID=ubuntu\nVERSION_ID="24.04"\n'), \
             patch.object(acceptance.base, 'run', return_value={'stdout': 'amd64'}):
            self.assertEqual(acceptance.hosted_profile('amd64-base'), 'amd64')
            for key, bad in (('GITHUB_REF', 'refs/heads/main'), ('RUNNER_ARCH', 'ARM64'),
                             ('RUNNER_ENVIRONMENT', 'self-hosted'), ('FLUXO_BASE_RELEASE_ACCEPTANCE', '0'),
                             ('GITHUB_WORKFLOW', 'Other'), ('GITHUB_REPOSITORY', 'other/repo'), ('ImageOS', '')):
                with self.subTest(key=key), patch.dict(os.environ, {key: bad}), self.assertRaises(RuntimeError):
                    acceptance.hosted_profile('amd64-base')
            with patch.dict(os.environ, {'RUNNER_ARCH': 'ARM64'}), self.assertRaises(RuntimeError):
                acceptance.hosted_profile('amd64-bridge')
            with patch.object(acceptance.os, 'geteuid', return_value=1000), self.assertRaises(RuntimeError):
                acceptance.hosted_profile('amd64-base')
        with patch.dict(os.environ, {**env, 'RUNNER_ARCH': 'ARM64'}, clear=True), patch.object(acceptance.os, 'geteuid', return_value=0), \
             patch.object(acceptance.platform, 'machine', return_value='aarch64'), \
             patch.object(acceptance.Path, 'read_text', return_value='ID=ubuntu\nVERSION_ID="24.04"\n'), \
             patch.object(acceptance.base, 'run', return_value={'stdout': 'arm64'}):
            self.assertEqual(acceptance.hosted_profile('arm64-bridge'), 'arm64')
            with self.assertRaises(RuntimeError):
                acceptance.hosted_profile('amd64-bridge')


class StableJournalObservationTest(unittest.TestCase):
    def setUp(self):
        self.original = acceptance.base.observer_module()

    def observer(self, effects):
        from types import SimpleNamespace
        observer = self.original
        return SimpleNamespace(ProtectedSnapshotChanged=observer.ProtectedSnapshotChanged,
                               protected_read=Mock(side_effect=effects))

    def test_only_live_typed_churn_reopens_and_returns_stable_bytes(self):
        original = self.original
        for path in ('/var/lib/fluxo-system-tasks/state.json', '/var/lib/fluxo-scheduler/state.json',
                     '/var/lib/fluxo-scheduler/loader-epochs.json'):
            observer = self.observer([original.ProtectedSnapshotChanged('changed'), b'{"stable":true}'])
            read, pause = observer.protected_read, Mock()
            acceptance.stable_journal_observer(observer, pause)
            self.assertEqual(observer.protected_read(Path(path), 1024), b'{"stable":true}')
            self.assertEqual(read.call_args_list, [unittest.mock.call(Path(path), 1024)] * 2)
            pause.assert_called_once_with(.025)

    def test_unsafe_corrupt_history_and_lookalike_fail_without_retry(self):
        original = self.original
        for path, error in (
                ('/var/lib/fluxo-system-tasks/state.json', RuntimeError('unsafe protected file')),
                ('/var/lib/fluxo-system-tasks/state.json', RuntimeError('protected file changed during read')),
                ('/var/lib/fluxo-system-tasks/history/x.json', original.ProtectedSnapshotChanged('changed')),
                ('/var/lib/fluxo-system-tasks/state.json', ValueError('invalid JSON'))):
            observer = self.observer([error])
            read, pause = observer.protected_read, Mock()
            acceptance.stable_journal_observer(observer, pause)
            with self.subTest(path=path, error=error), self.assertRaises(type(error)):
                observer.protected_read(path)
            self.assertEqual(read.call_count, 1)
            pause.assert_not_called()

    def test_continued_churn_still_refuses_after_five_attempts(self):
        original = self.original
        observer = self.observer([original.ProtectedSnapshotChanged('changed')] * 5)
        read, pause = observer.protected_read, Mock()
        acceptance.stable_journal_observer(observer, pause)
        with self.assertRaises(original.ProtectedSnapshotChanged):
            observer.protected_read('/var/lib/fluxo-system-tasks/state.json')
        self.assertEqual(read.call_count, 5)
        self.assertEqual(pause.call_count, 4)


class CoordinatedLoaderObservationTest(unittest.TestCase):
    def snapshot(self, enabled=False):
        current = '2177ef94-161b-4a2e-b37d-7dab78129c9d'
        core = {'schema': 5, 'loader_epochs_established': True,
                'entries': {'7': {'enabled': enabled}}}
        ledger = {'current': current, 'pending': '', 'epochs': {current: {
            'id': current, 'phase': 'published',
            'targets': {'7': {'received': True}} if enabled else {}}}}
        return core, ledger

    def test_actual_empty_target_epoch_and_acknowledged_job_are_distinct_from_missing_loading(self):
        for enabled in (False, True):
            core, ledger = self.snapshot(enabled)
            before = copy.deepcopy((core, ledger))
            result = acceptance.published_loader_snapshot(core, ledger)
            self.assertEqual(result['acknowledged_enabled_count'], int(enabled))
            self.assertTrue(result['current_published'])
            self.assertFalse(result['zero_job_shortcut_used'])
            self.assertEqual((core, ledger), before)
            self.assertNotIn(ledger['current'], json.dumps(result))

    def test_missing_marker_history_publication_and_ack_refuse_without_repair(self):
        for mode in ('schema', 'marker', 'current', 'missing', 'pending', 'prepared', 'wrong-id', 'unacked', 'no-target'):
            core, ledger = self.snapshot(True)
            epoch = ledger['epochs'][ledger['current']]
            if mode == 'schema': core['schema'] = 4
            if mode == 'marker': core['loader_epochs_established'] = False
            if mode == 'current': ledger['current'] = ''
            if mode == 'missing': ledger['epochs'] = {}
            if mode == 'pending': ledger['pending'] = 'real-pending-publication'
            if mode == 'prepared': epoch['phase'] = 'prepared'
            if mode == 'wrong-id': epoch['id'] = 'different-epoch'
            if mode == 'unacked': epoch['targets']['7']['received'] = False
            if mode == 'no-target': epoch['targets'] = {}
            before = copy.deepcopy((core, ledger))
            with self.subTest(mode=mode), self.assertRaises(RuntimeError):
                acceptance.published_loader_snapshot(core, ledger)
            self.assertEqual((core, ledger), before)

    def test_native_coherent19_inventory_requires_all_six_actual_versions(self):
        rows = [name + '\t255.4-1ubuntu8.19' for name in acceptance.SYSTEMD_PACKAGES]
        result = acceptance.native_systemd19_inventory('\n'.join(rows) + '\n')
        self.assertEqual(set(result), set(acceptance.SYSTEMD_PACKAGES))
        self.assertEqual(set(result.values()), {'255.4-1ubuntu8.19'})
        for bad in (rows[:-1], [*rows, rows[0]], [*rows, 'unknown\t255.4-1ubuntu8.19'],
                    [rows[0].replace('.19', '.18'), *rows[1:]],
                    [rows[0] + ' ', *rows[1:]]):
            with self.subTest(rows=bad), self.assertRaises(RuntimeError):
                acceptance.native_systemd19_inventory('\n'.join(bad))

    def production_cli(self):
        core, ledger = self.snapshot()
        publication = acceptance.published_loader_snapshot(core, ledger)
        diagnostic = {'format': 1, 'schema': 5, 'status': {'backend': {
            'engine': 'cron', 'state': 'active', 'qualification': 'qualified'}}}
        provider = {'identity': {'boot': ledger['current'], 'pid': 42, 'start': '123', 'group_inode': 456},
                    'profile': 'ubuntu-noble-cron-v1/loader-policy-v1',
                    'policy_hash': 'ab' * 32, 'runtime_hash': 'cd' * 32}
        review = {'epoch': ledger['current'], 'saved': provider, 'candidate': copy.deepcopy(provider)}
        return diagnostic, review, publication

    def test_actual_cli_review_accepts_historical_noble_without_invented_group_or_backend_labels(self):
        diagnostic, review, publication = self.production_cli()
        result = acceptance.qualified_cli_loader(diagnostic, review, publication)
        self.assertTrue(result['production_cli_qualified'])
        self.assertTrue(result['same_saved_and_candidate'])
        self.assertNotIn('group', review['saved']['identity'])
        self.assertNotIn('backend', review['saved']['identity'])
        command = Mock(side_effect=[json.dumps(diagnostic), json.dumps(review)])
        with patch.object(acceptance, 'published_loader_observation', return_value=publication) as read:
            self.assertEqual(acceptance.verified_loading('observer', command, 'bridge'), result)
        self.assertEqual([call.args[1] for call in command.call_args_list], [
            ['/usr/local/bin/fluxo', 'scheduler-diagnostics'],
            ['/usr/local/bin/fluxo', 'scheduler-loader', 'inspect']])
        read.assert_called_once_with('observer')

    def test_cli_exit_success_without_actual_qualification_or_matching_epoch_and_provider_is_not_a_pass(self):
        for mode in ('unqualified', 'inactive', 'schema', 'pending', 'epoch', 'policy', 'runtime', 'identity', 'hash', 'profile'):
            diagnostic, review, publication = self.production_cli()
            if mode == 'unqualified': diagnostic['status']['backend']['qualification'] = 'unqualified'
            if mode == 'inactive': diagnostic['status']['backend']['state'] = 'inactive'
            if mode == 'schema': diagnostic['schema'] = 4
            if mode == 'pending': review['pending_publication'] = 'real-pending-operation'
            if mode == 'epoch': review['epoch'] = 'another-epoch'
            if mode == 'policy': review['candidate']['policy_hash'] = 'ef' * 32
            if mode == 'runtime': review['candidate']['runtime_hash'] = 'ef' * 32
            if mode == 'identity': review['candidate']['identity']['pid'] = 43
            if mode == 'hash':
                review['saved']['policy_hash'] = review['candidate']['policy_hash'] = 'not-a-digest'
            if mode == 'profile':
                review['saved']['profile'] = review['candidate']['profile'] = ''
            with self.subTest(mode=mode), self.assertRaises(RuntimeError):
                acceptance.qualified_cli_loader(diagnostic, review, publication)

    def test_native_controller_excludes_optional_runtime_and_apply_paths(self):
        import ast
        source = Path('scripts/ci/base_release_acceptance.py').read_text()
        tree = ast.parse(source)
        main = next(node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name == 'main')
        calls = {ast.unparse(node.func) for node in ast.walk(main) if isinstance(node, ast.Call)}
        self.assertFalse(calls & {'optional_runtime_fixture', 'node_snapshot', 'verified_node_preservation',
            'base.deployment_check', 'feature_checks.new_base_observations', 'wordpress.begin', 'wordpress.maintenance', 'wordpress.finish'})
        self.assertIn('verified_loading', calls)
        self.assertIn('native_systemd19_inventory', calls)
        self.assertIn("args.case == 'amd64-bridge'", ast.unparse(main))
        self.assertIn("roles = ['bridge', 'base']", ast.unparse(main))
        self.assertLess(source.index("report[role + '_initial_loader']"), source.index('seed = base.seed_application'))
        self.assertLess(source.index("report['bridge_current_loader']"), source.index('seed = base.seed_application'))
        self.assertIn("command('bridge-normal-current-public-rerun'", source)


class PublicPredecessorCompletionTest(unittest.TestCase):
    def test_preparation_uses_only_normal_signed055_installer_and_preserves_original_options(self):
        subjects = subject_fixture()['releases']
        env, report, seen = {'FLUXO_VERSION': 'saved-selection'}, {}, []
        def command(name, argv, timeout):
            seen.append((name, argv, timeout, env['FLUXO_VERSION']))
            return ('Fluxo release provenance verified\nFluxo 0.4.55 installed successfully!\n'
                    if name == 'bootstrap-normal-public-install' else 'Installation compatibility setup is complete.\n')
        with patch.object(acceptance.os.path, 'lexists', return_value=False), \
             patch.object(acceptance.base, 'verify_installed', return_value={'verified': True}) as verified:
            acceptance.existing_public_predecessor(Path('/root/verified'), subjects, 'amd64', env, report, command)
        exact = ['bash', '/root/verified/bootstrap/install.sh', '--db-engine=none', '--no-redis',
                 '--no-node', '--no-python', '--no-harden-ssh']
        self.assertEqual([(row[0], row[1], row[3]) for row in seen], [
            ('bootstrap-normal-public-install', exact, 'v0.4.55'),
            ('bootstrap-normal-current-compatibility', exact, 'v0.4.55')])
        self.assertEqual(verified.call_count, 2)
        self.assertEqual(env['FLUXO_VERSION'], 'saved-selection')
        self.assertFalse(report['existing_predecessor_fixture']['manual_authority_or_ack_edits'])
        self.assertFalse(report['existing_predecessor_fixture']['fresh_base060_install_claimed'])
        import ast
        tree = ast.parse(Path('scripts/ci/base_release_acceptance.py').read_text())
        func = next(node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name == 'existing_public_predecessor')
        rendered = ast.unparse(func)
        for forbidden in ('useradd', 'php-repository-setup', 'apt-get', 'systemctl', 'open(', 'write_bytes', 'copyfileobj'):
            self.assertNotIn(forbidden, rendered)

    def test_normal055_failure_stops_and_restores_selection_without_synthetic_preparation(self):
        for result in ('apt-failure', 'no-provenance'):
            env, report = {}, {}
            command = Mock(side_effect=RuntimeError('actual APT failure')) if result == 'apt-failure' else Mock(return_value='Fluxo 0.4.55 installed successfully!')
            with patch.object(acceptance.os.path, 'lexists', return_value=False), \
                 patch.object(acceptance.base, 'verify_installed') as verified, self.assertRaises(RuntimeError):
                acceptance.existing_public_predecessor(Path('/root/verified'), subject_fixture()['releases'], 'amd64', env, report, command)
            command.assert_called_once()
            verified.assert_not_called()
            self.assertNotIn('FLUXO_VERSION', env)
            self.assertNotIn('existing_predecessor_fixture', report)

    def test_public055_full_install_footer_is_not_a_shortcut_claim(self):
        raw = ('Fluxo release provenance verified against GitHub signed provenance.\n'
               '{"phase":"committed","format_active":true}\n'
               'Fluxo 0.4.55 installed successfully!\n'
               'Execution reader setup is complete. Scheduled jobs acknowledge the new helpers automatically.\n')
        self.assertEqual(acceptance.predecessor_installer_path(raw, acceptance.TAGS['bootstrap']),
                         'normal_signed_full_predecessor_install')
        with self.assertRaises(RuntimeError):
            acceptance.predecessor_installer_path(raw.replace('Fluxo release provenance verified', 'Unverified'),
                                                 acceptance.TAGS['bootstrap'])
        with self.assertRaises(RuntimeError):
            acceptance.predecessor_installer_path(raw, acceptance.TAGS['bridge'])

    def test_shortcut_and_unfinished_output_remain_distinct(self):
        self.assertEqual(acceptance.predecessor_installer_path(
            'Installation compatibility setup is complete.\n', acceptance.TAGS['bootstrap']),
            'normal_same_version_compatibility_shortcut')
        for raw in ('{"phase":"committed","format_active":true}',
                    'Execution reader setup is complete.', 'already up to date'):
            with self.subTest(raw=raw), self.assertRaises(RuntimeError):
                acceptance.predecessor_installer_path(raw, acceptance.TAGS['bootstrap'])


if __name__ == '__main__':
    unittest.main()
