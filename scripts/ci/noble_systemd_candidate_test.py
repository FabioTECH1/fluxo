import copy
import json
from pathlib import Path
import subprocess
import sys
import unittest
from unittest.mock import patch

import noble_systemd_candidate as candidate


class HostedScopeTests(unittest.TestCase):
    def setUp(self):
        self.env = {'FLUXO_NOBLE_SYSTEMD_CANDIDATE': '1', 'GITHUB_ACTIONS': 'true',
                    'RUNNER_ENVIRONMENT': 'github-hosted', 'RUNNER_ARCH': 'X64',
                    'GITHUB_REF': candidate.BRANCH}
        self.args = dict(environ=self.env, uid=0, machine='x86_64',
                         release={'ID': 'ubuntu', 'VERSION_ID': '"24.04"'}, exists=lambda _: False)

    def test_all_guards_required(self):
        candidate.hosted_guard(**self.args)
        for key in self.env:
            with self.subTest(key=key):
                args = dict(self.args, environ={**self.env, key: 'wrong'})
                with self.assertRaises(RuntimeError):
                    candidate.hosted_guard(**args)
        for field, value in [('uid', 1000), ('machine', 'aarch64'),
                             ('release', {'ID': 'ubuntu', 'VERSION_ID': '22.04'}),
                             ('release', {'ID': 'debian', 'VERSION_ID': '24.04'})]:
            with self.subTest(field=field, value=value):
                with self.assertRaises(RuntimeError):
                    candidate.hosted_guard(**{**self.args, field: value})

    def test_every_existing_authority_path_refuses_including_dangling_links(self):
        for path in candidate.EXISTING:
            with self.subTest(path=path):
                with self.assertRaises(RuntimeError):
                    candidate.hosted_guard(**{**self.args, 'exists': lambda value: value == path})

    def test_unopted_invocation_has_no_creation_or_command(self):
        with patch.dict('os.environ', {}, clear=True), patch.object(candidate, 'run') as command, \
                patch.object(Path, 'mkdir') as mkdir, patch.object(subprocess, 'Popen') as popen:
            with self.assertRaises(RuntimeError):
                candidate.main(['--build-dir', '/tmp/untrusted', '--output', '/tmp/untrusted-out'])
            command.assert_not_called()
            mkdir.assert_not_called()
            popen.assert_not_called()

    def test_source_candidate_and_workflow_are_one_amd_case(self):
        root = Path(__file__).resolve().parents[2]
        workflow = (root / '.github/workflows/noble-systemd-candidate.yml').read_text()
        self.assertIn('runs-on: ubuntu-24.04', workflow)
        self.assertIn("go-version: '1.26.3'", workflow)
        self.assertIn(candidate.BRANCH, workflow)
        self.assertIn(candidate.VERSION, workflow)
        self.assertNotIn('matrix:', workflow)
        self.assertNotIn('self-hosted', workflow)
        self.assertNotIn('contents: write', workflow)
        self.assertNotIn('id-token: write', workflow)
        self.assertLess(workflow.index('npm run build'), workflow.index('build_release_candidate.py'))


class ObservationTests(unittest.TestCase):
    def test_package_family_exact_and_complete(self):
        self.assertEqual(candidate.package_selection(),
                         [name + '=255.4-1ubuntu8.19' for name in candidate.SYSTEMD_PACKAGES])
        rows = [name + ':amd64\t' + candidate.SYSTEMD_VERSION for name in candidate.SYSTEMD_PACKAGES]
        self.assertEqual(len(candidate.systemd_inventory('\n'.join(rows))), 6)
        for value in ['\n'.join(rows[:-1]), '\n'.join(rows + [rows[0]]),
                      '\n'.join(rows).replace(candidate.SYSTEMD_VERSION, '255.4-1ubuntu8.18', 1),
                      '\n'.join(rows).replace('libudev1:', 'unreviewed:')]:
            with self.subTest(value=value):
                with self.assertRaises(RuntimeError):
                    candidate.systemd_inventory(value)

    def test_actual_predecessor_problem_required_not_arbitrary_failure(self):
        value = {'schema': 5, 'registrations': [], 'outstanding_invocations': 0,
                 'holds_present': False, 'upgrade_active': False, 'status': {'backend': {
                     'engine': 'cron', 'state': 'active', 'qualification': 'unqualified',
                     'message': 'reviewed systemd lookup dependency version differs: systemd'}}}
        self.assertEqual(candidate.validate_predecessor(value)['registrations'], 0)
        for field, replacement in [('schema', 4), ('registrations', [{}]),
                                   ('outstanding_invocations', 1), ('holds_present', True),
                                   ('upgrade_active', True)]:
            with self.subTest(field=field):
                with self.assertRaises(RuntimeError):
                    candidate.validate_predecessor({**value, field: replacement})
        for field, replacement in [('qualification', 'qualified'), ('engine', 'cronie'),
                                   ('message', 'some unrelated failure'), ('state', 'inactive')]:
            changed = copy.deepcopy(value)
            changed['status']['backend'][field] = replacement
            with self.subTest(field=field):
                with self.assertRaises(RuntimeError):
                    candidate.validate_predecessor(changed)

    def test_native_success_requires_all_distinct_facts(self):
        value = {'qualified': True, 'loader_ready': True,
                 'empty_target_epoch_published': True, 'systemd_version': candidate.SYSTEMD_VERSION}
        self.assertIs(candidate.validate_native_report(value), value)
        for key in value:
            with self.subTest(key=key):
                altered = {**value, key: 'unknown' if key == 'systemd_version' else False}
                with self.assertRaises(RuntimeError):
                    candidate.validate_native_report(altered)

    def test_secret_redaction_preserves_exact_apt_diagnostic(self):
        raw = ('File has unexpected size (217028 !=218472)\n'
               'Authorization: Bearer private\n'
               'eyJabc.def.ghi\n'
               '00112233445566778899aabbccddeeff\n'
               '-----BEGIN RSA PRIVATE KEY-----\nprivate bytes\n-----END RSA PRIVATE KEY-----')
        clean = candidate.safe_diagnostic(raw)
        self.assertIn('File has unexpected size (217028 !=218472)', clean)
        for secret in ('Bearer private', 'eyJabc.def.ghi', '00112233445566778899aabbccddeeff', 'private bytes'):
            self.assertNotIn(secret, clean)


if __name__ == '__main__':
    unittest.main()
