#!/usr/bin/env python3
"""One disposable Ubuntu24 AMD64 source-acceptance case, never a public release gate.

Authentic immutable055 on actual Ubuntu systemd .19 reproduces the incomplete
loader state, then the source candidate's normal installer must publish and
verify its genuine first empty-target loader epoch. No proof journal, receipt,
ACK, package metadata, clock or production selector is fabricated here.
"""
import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import platform
import re
import signal
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
import time

from arm64_candidate import digest, stock_profile_files, stock_ubuntu_sources
from arm64_release_probe import isolate_ci_microsoft_source, run, runner_system_paths, state_summary

BRANCH = 'refs/heads/test/noble-systemd-compatibility'
VERSION = '0.4.59-source-acceptance'
OLD_TAG = 'v0.4.55'
OLD_SOURCE = 'e5e27a7925e315150ff43987d474b647613aabfa'
OLD_BINARY = '4be2cf6e84a9c0412f313721dedf432d227a2a1f1b17197639c0c1c6f7d4a418'
OLD_INSTALLER = 'c0e9936b8b4ecbcf2a61aa28feaa081c17d962e2bc8fa40a4179055796d830f1'
SYSTEMD_VERSION = '255.4-1ubuntu8.19'
SYSTEMD_PACKAGES = ('systemd', 'libsystemd-shared', 'libsystemd0', 'libudev1', 'libnss-systemd', 'libpam-systemd')
HOSTS = {('amd64', '24.04', 'cron'): 'fluxo-bridge-prod-20261101'}
FLAGS = ['--db-engine=none', '--no-redis', '--no-node', '--no-python', '--no-harden-ssh']
EXISTING = ('/usr/local/bin/fluxo', '/etc/systemd/system/fluxo.service', '/var/lib/fluxo',
            '/var/lib/fluxo-scheduler', '/var/lib/fluxo-system-tasks', '/home/fluxo',
            '/etc/sudoers.d/fluxo', '/var/lib/fluxo-noble-hosted-report.json')


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def hosted_guard(environ=None, uid=None, machine=None, release=None, exists=None):
    environ = os.environ if environ is None else environ
    uid = os.geteuid() if uid is None else uid
    machine = platform.machine() if machine is None else machine
    expected = {'FLUXO_NOBLE_SYSTEMD_CANDIDATE': '1', 'GITHUB_ACTIONS': 'true',
                'RUNNER_ENVIRONMENT': 'github-hosted', 'RUNNER_ARCH': 'X64', 'GITHUB_REF': BRANCH}
    require(uid == 0 and machine == 'x86_64' and all(environ.get(k) == v for k, v in expected.items()),
            'Explicit root disposable Ubuntu24 AMD64 hosted branch opt-in required')
    if release is None:
        release = dict(line.split('=', 1) for line in Path('/usr/lib/os-release').read_text().splitlines() if '=' in line)
    require(release.get('ID', '').strip('"') == 'ubuntu' and release.get('VERSION_ID', '').strip('"') == '24.04',
            'Ubuntu24.04 required')
    exists = os.path.lexists if exists is None else exists
    require(not any(exists(p) for p in EXISTING), 'Refuse any existing Fluxo installation or retained authority')


def package_selection():
    return [name + '=' + SYSTEMD_VERSION for name in SYSTEMD_PACKAGES]


def systemd_inventory(text):
    result = {}
    for line in text.splitlines():
        fields = line.split('\t')
        require(len(fields) == 2, 'Invalid package observation')
        name = fields[0].split(':', 1)[0]
        require(name in SYSTEMD_PACKAGES and name not in result, 'Unexpected/duplicate systemd package')
        result[name] = fields[1]
    require(set(result) == set(SYSTEMD_PACKAGES) and all(v == SYSTEMD_VERSION for v in result.values()),
            'Actual installed systemd family is not coherent reviewed .19')
    return result


def safe_diagnostic(text):
    text = re.sub(r'-----BEGIN [^-]*PRIVATE KEY-----.*?-----END [^-]*PRIVATE KEY-----',
                  '[redacted private key]', text, flags=re.S)
    text = re.sub(r'\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b', '[redacted JWT]', text)
    text = re.sub(r'\b[0-9a-fA-F]{32}\b', '[redacted possible bootstrap value]', text)
    return '\n'.join('[redacted secret-bearing line]' if re.search(
        r'password|token|credential|secret|authorization|private.key|bootstrap', line, re.I) else line
        for line in text.splitlines())[-32768:]


def atomic_fixture(path, raw):
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as stream:
        os.fchmod(stream.fileno(), 0o644)
        stream.write(raw)
        stream.flush()
        os.fsync(stream.fileno())
        staged = Path(stream.name)
    staged.replace(path)


def isolate_ci_biarch_loader(private, report, command, directory=Path('/etc/ld.so.conf.d')):
    """Prepare stock AMD64 loader inputs, retaining the hosted multilib add-on.

    This never changes the production allowlist or removes a package/library.
    Only the exact disposable CI compatibility search list may be archived.
    """
    path = directory / 'zz_i386-biarch-compat.conf'
    if not os.path.lexists(path):
        return
    info = path.lstat()
    require(stat.S_ISREG(info.st_mode) and info.st_uid == 0 and info.st_nlink == 1
            and not info.st_mode & 0o022 and info.st_size <= 256, 'Unsafe CI biarch loader fixture')
    raw = path.read_bytes()
    lines = [line.strip() for line in raw.decode('ascii').splitlines()
             if line.strip() and not line.lstrip().startswith('#')]
    require(lines == ['/lib32', '/usr/lib32'], 'Unexpected CI biarch loader search paths')
    archive = private / (path.name + '.original')
    require(not os.path.lexists(archive), 'CI biarch fixture archive already exists')
    report['biarch_loader_fixture'] = {'path': str(path), 'original_sha256': digest(path),
        'archived_search_paths': lines, 'production_validation_changed': False}
    path.rename(archive)
    command('stock-loader-cache', ['/sbin/ldconfig'], 30)


class HostedFixture:
    """Same stock-profile preparation/cleanup as arm64_candidate, no guard edits."""
    def __init__(self, private, report, env, command, arch, release, engine):
        self.private, self.report, self.env, self.command = private, report, env, command
        self.arch, self.release, self.engine = arch, release, engine
        self.moved = []
        self.timers = {u: run(['systemctl', 'is-active', '--quiet', u])['exit_code'] == 0
                       for u in ('apt-daily.timer', 'apt-daily-upgrade.timer')}
        self.nginx_active = run(['systemctl', 'is-active', '--quiet', 'nginx.service'])['exit_code'] == 0
        self.hostname = platform.node()

    def prepare(self):
        p, r, command = self.private, self.report, self.command
        self.umask = os.umask(0o022)
        r['fixture_directories'] = runner_system_paths()
        r['nginx_fixture_permissions'] = []
        root = Path('/usr/share/nginx')
        for path in ([root, *root.rglob('*')] if root.is_dir() and not root.is_symlink() else []):
            info = path.lstat()
            if info.st_uid == 0 and (stat.S_ISDIR(info.st_mode) or stat.S_ISREG(info.st_mode)) and info.st_mode & 0o022:
                r['nginx_fixture_permissions'].append((str(path), stat.S_IMODE(info.st_mode)))
                path.chmod(stat.S_IMODE(info.st_mode) & ~0o022)
        isolate_ci_microsoft_source(p, self.moved)
        for timer in self.timers:
            command('pause-' + timer, ['systemctl', 'stop', timer])
        command('hostname', ['hostnamectl', 'set-hostname', HOSTS[self.arch, self.release, self.engine]])
        pam = Path('/etc/pam.d/common-session-noninteractive')
        raw = pam.read_bytes()
        if digest(pam) == 'ed47c9b6671f3977d679102cb4d836ef2982613aaa47647d851fe7d695eaaead':
            require(raw.endswith(b'session required pam_limits.so\n'), 'Unexpected CI PAM suffix')
            stock = raw[:-len(b'session required pam_limits.so\n')]
            require(hashlib.sha256(stock).hexdigest() == '1bd1ef2b6241fc8b3c97bbaf57e5c6038c96c275e30c62ebee6eec15701e2e07',
                    'Stock PAM reconstruction disagrees')
            shutil.copy2(pam, p / 'common-session-noninteractive.original')
            atomic_fixture(pam, stock)
        fallback = Path('/etc/pam.d/common-session')
        raw = fallback.read_bytes()
        if raw.endswith(b'session required pam_limits.so\n'):
            shutil.copy2(fallback, p / 'common-session.original')
            atomic_fixture(fallback, raw[:-len(b'session required pam_limits.so\n')])
        environment = Path('/etc/environment')
        shutil.copy2(environment, p / 'environment.original')
        atomic_fixture(environment, b'PATH="/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/usr/games:/usr/local/games:/snap/bin"\n')
        command('apt-refresh', ['apt-get', '-o', 'APT::Update::Error-Mode=any', 'update'], 180)
        apt = {'22.04': '2.4.15ubuntu0.1', '24.04': '2.8.4ubuntu0.1', '26.04': '3.2.1ubuntu0.1'}[self.release]
        command('apt-security-baseline', ['apt-get', 'install', '-y', 'apt=' + apt], 180)
        if self.release == '24.04':
            command('libc-security-baseline', ['apt-get', 'install', '-y',
                *[name + '=2.39-0ubuntu8.12' for name in ('libc6', 'libc-bin', 'libc6-dev', 'libc-dev-bin')]], 240)
        command('reviewed-systemd19', ['apt-get', 'install', '-y', *package_selection()], 240)
        # A package replacement is not proof that PID1 adopted its new image.
        # This disposable hosted fixture explicitly reexecutes the vendor
        # manager, then the production closure authenticates /proc/1/exe.
        command('vendor-manager-reexec', ['systemctl', 'daemon-reexec'], 45)
        # Restart only an empty fixture provider before installing Fluxo.
        until = time.monotonic() + 90
        while True:
            pid = run(['systemctl', 'show', 'cron.service', '--property=MainPID', '--value'])['stdout']
            group = Path('/sys/fs/cgroup/system.slice/cron.service/cgroup.procs')
            pids = group.read_text().split() if group.exists() else []
            if not pids or pids == [pid]:
                break
            require(time.monotonic() < until, 'Fixture cron failed natural drainage')
            time.sleep(.5)
        if self.engine == 'cronie':
            command('cronie-install', ['apt-get', 'install', '-y', 'cronie=1.7.1-1'], 180)
        command('cron-restart', ['systemctl', 'restart', self.engine + '.service'])
        # The shared helper's vendor archive glob is ARM-specific. On AMD64
        # restore that same authenticated stock limits file before calling it.
        limits = Path('/etc/security/limits.conf')
        wanted = ('efe8446a3c499818e7c5736c9494f222cb9098e8733aee91508b3631ad053b27'
                  if self.release == '22.04' else '0adf64deecea56e9ed5c2229db357900218b10b76f7e69830c9d209347896206')
        if self.arch == 'amd64' and digest(limits) != wanted:
            info = limits.lstat()
            require(stat.S_ISREG(info.st_mode) and info.st_uid == 0 and info.st_nlink == 1
                    and not info.st_mode & 0o022, 'Unsafe limits fixture metadata')
            version = run(['dpkg-query', '-W', '-f=${Version}', 'libpam-modules'])['stdout']
            command('vendor-pam-download', ['apt-get', 'download', 'libpam-modules=' + version], 120, cwd=p)
            archives = list(p.glob('libpam-modules_*_amd64.deb'))
            require(len(archives) == 1, 'Ambiguous vendor PAM archive')
            raw = subprocess.check_output(['dpkg-deb', '--fsys-tarfile', str(archives[0])], timeout=20)
            with tarfile.open(fileobj=io.BytesIO(raw), mode='r:') as archive:
                member = archive.getmember('./etc/security/limits.conf')
                require(member.isfile() and member.size <= 1 << 20, 'Unexpected PAM archive input')
                stock = archive.extractfile(member).read()
            require(hashlib.sha256(stock).hexdigest() == wanted, 'Packaged stock limits differs')
            shutil.copy2(limits, p / 'limits.conf.original')
            atomic_fixture(limits, stock)
            r['limits_vendor_archive_sha256'] = digest(archives[0])
        stock_profile_files(p, self.release, self.env, r)
        if self.arch == 'amd64':
            isolate_ci_biarch_loader(p, r, command)
        if self.arch == 'arm64':
            stock_ubuntu_sources(p, r)
        else:
            r['source_fixtures'] = []
            for name in ('/etc/apt/sources.list', '/etc/apt/sources.list.d/ubuntu.sources'):
                path = Path(name)
                if not path.exists():
                    continue
                info = path.lstat()
                require(stat.S_ISREG(info.st_mode) and info.st_uid == 0 and info.st_nlink == 1
                        and not info.st_mode & 0o022, 'Unsafe Ubuntu source metadata')
                raw = path.read_bytes()
                stock = raw.replace(b'mirror+file:/etc/apt/apt-mirrors.txt', b'https://archive.ubuntu.com/ubuntu')
                stock = stock.replace(b'mirror+file:/etc/apt/apt-mirrors-security.txt', b'https://security.ubuntu.com/ubuntu')
                if raw != stock:
                    shutil.copy2(path, p / (path.name + '.source.original'))
                    atomic_fixture(path, stock)
                    r['source_fixtures'].append({'path': name, 'before_sha256': hashlib.sha256(raw).hexdigest()})
        command('stock-source-refresh', ['apt-get', '-o', 'APT::Update::Error-Mode=any',
            '-o', 'Acquire::http::No-Cache=true', '-o', 'Acquire::https::No-Cache=true', 'update'], 180)
        python_local = Path('/usr/local/lib/python%d.%d/dist-packages' % sys.version_info[:2])
        if python_local.exists() and any(python_local.iterdir()):
            info = python_local.lstat()
            require(stat.S_ISDIR(info.st_mode) and info.st_uid == 0 and not info.st_mode & 0o022,
                    'Unsafe local Python fixture')
            python_local.rename(p / 'python-local.original')
            python_local.mkdir(mode=0o755)
            r['python_local_fixture'] = str(python_local)

    def cleanup(self):
        p, r = self.private, self.report
        run(['systemctl', 'stop', 'fluxo.service'], 60)
        if not self.nginx_active:
            run(['systemctl', 'stop', 'nginx.service'], 60)
        for name in ('/etc/environment', '/etc/pam.d/common-session-noninteractive',
                     '/etc/pam.d/common-session', '/etc/security/limits.conf'):
            target = Path(name)
            archive = p / (target.name + '.original')
            if archive.exists():
                shutil.copy2(archive, target)
                require(digest(archive) == digest(target), 'Fixture bytes failed restoration')
        if (p / 'apt.conf.d.original').exists():
            Path('/etc/apt/apt.conf.d').rename(p / 'apt.conf.d.tested')
            (p / 'apt.conf.d.original').rename('/etc/apt/apt.conf.d')
        for item in r.get('source_fixtures', []):
            path = Path(item['path'])
            shutil.copy2(p / (path.name + '.source.original'), path)
            require(digest(path) == item['before_sha256'], 'Source fixture failed restoration')
        if r.get('python_local_fixture'):
            path = Path(r['python_local_fixture'])
            path.rename(p / 'python-local.tested')
            (p / 'python-local.original').rename(path)
        if r.get('biarch_loader_fixture'):
            item = r['biarch_loader_fixture']
            path = Path(item['path'])
            archive = p / (path.name + '.original')
            if os.path.lexists(path):
                info = path.lstat()
                require(stat.S_ISREG(info.st_mode) and info.st_uid == 0 and info.st_nlink == 1
                        and digest(path) == item['original_sha256'], 'CI biarch loader input changed')
            shutil.copy2(archive, path)
            require(digest(path) == item['original_sha256'], 'CI biarch loader failed restoration')
            require(run(['/sbin/ldconfig'], 30)['exit_code'] == 0, 'Restored loader cache failed refresh')
            item['restored'] = True
        for original, archive in self.moved:
            require(not original.exists(), 'CI tool source appeared during fixture')
            archive.rename(original)
        for unit, active in self.timers.items():
            run(['systemctl', 'start' if active else 'stop', unit])
        require(all((run(['systemctl', 'is-active', '--quiet', unit])['exit_code'] == 0) == active
                    for unit, active in self.timers.items()), 'APT timers failed restoration')
        require(run(['hostnamectl', 'set-hostname', self.hostname])['exit_code'] == 0, 'Hostname failed restoration')
        for path, mode in r.get('nginx_fixture_permissions', []):
            Path(path).chmod(mode)
        for item in r.get('fixture_directories', []):
            if item.get('fixture_permissions_hardened'):
                Path(item['path']).chmod(int(item['mode_before'], 8))
        if hasattr(self, 'umask'):
            os.umask(self.umask)
        r['fixture_cleanup_passed'] = True


def validate_predecessor(diagnostic):
    require(diagnostic.get('schema') == 5 and diagnostic.get('registrations') == []
            and diagnostic.get('outstanding_invocations') == 0 and not diagnostic.get('holds_present')
            and not diagnostic.get('upgrade_active'), 'Unexpected predecessor work; preserve its state')
    backend = diagnostic.get('status', {}).get('backend', {})
    require(backend.get('engine') == 'cron' and backend.get('state') == 'active'
            and backend.get('qualification') == 'unqualified'
            and backend.get('message', '').startswith('reviewed systemd lookup dependency version differs:'),
            'Published055 did not reproduce the actual package-qualification refusal')
    return {'schema': 5, 'registrations': 0, 'invocations': 0,
            'backend_qualification': backend['qualification'], 'reason': backend['message']}


def validate_native_report(value):
    require(value.get('qualified') is True and value.get('loader_ready') is True
            and value.get('empty_target_epoch_published') is True
            and value.get('systemd_version') == SYSTEMD_VERSION,
            'Native source test did not prove actual closure and first empty-target publication')
    return value


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--build-dir', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args(argv)
    # No mkdir, downloads, package or service command may precede this guard.
    hosted_guard()
    require(run(['dpkg', '--print-architecture'])['stdout'] == 'amd64', 'Native dpkg architecture differs')
    build = args.build_dir.resolve()
    require(all((build / name).is_file() and not (build / name).is_symlink()
                for name in ('fluxo', 'scheduler.test')), 'Actual source build artifacts required')
    output = args.output.resolve()
    require(not output.exists(), 'Refuse reuse of acceptance output')
    output.mkdir(mode=0o755, parents=True)
    private = Path(tempfile.mkdtemp(prefix='fluxo-noble-systemd-', dir='/root'))
    private.chmod(0o700)
    report = {'passed': False, 'scope': 'native source candidate; NOT signed public release acceptance',
              'source': os.environ.get('GITHUB_SHA'), 'predecessor_tag': OLD_TAG,
              'predecessor_source': OLD_SOURCE, 'native_architecture': 'amd64',
              'ubuntu': '24.04', 'critical_mutations_hosted_only': True, 'commands': {}}
    env = {'PATH': '/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin',
           'LANG': 'C.UTF-8', 'LC_ALL': 'C.UTF-8', 'DEBIAN_FRONTEND': 'noninteractive',
           'FLUXO_ENV': 'prod', 'FLUXO_DATA_DIR': '/var/lib/fluxo',
           **{key: os.environ[key] for key in ('FLUXO_NOBLE_SYSTEMD_CANDIDATE', 'GITHUB_ACTIONS',
               'RUNNER_ENVIRONMENT', 'RUNNER_ARCH', 'GITHUB_REF', 'GITHUB_SHA') if key in os.environ}}

    def command(name, arguments, timeout=120, required=True, cwd=None):
        log = private / (name + '.log')
        began = time.monotonic()
        timed_out = False
        with log.open('x') as stream:
            log.chmod(0o600)
            proc = subprocess.Popen(arguments, env=env, cwd=cwd, stdin=subprocess.DEVNULL,
                                    stdout=stream, stderr=subprocess.STDOUT, start_new_session=True)
            try:
                code = proc.wait(timeout=timeout)
            except subprocess.TimeoutExpired:
                timed_out = True
                os.killpg(proc.pid, signal.SIGTERM)
                try:
                    code = proc.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    os.killpg(proc.pid, signal.SIGKILL)
                    code = proc.wait(timeout=10)
        raw = log.read_text(errors='replace')
        report['commands'][name] = {'exit_code': code, 'timed_out': timed_out,
            'seconds': round(time.monotonic() - began, 3), 'private_log_sha256': digest(log)}
        (output / (name + '-sanitized.log')).write_text(safe_diagnostic(raw) + '\n')
        if required and (code or timed_out):
            raise RuntimeError(name + ' failed; inspect its retained sanitized diagnostic')
        return code, raw

    fixture = HostedFixture(private, report, env, command, 'amd64', '24.04', 'cron')
    try:
        fixture.prepare()
        command('systemd-package-observation', ['dpkg-query', '-W', '-f=${binary:Package}\t${Version}\n',
                                               *SYSTEMD_PACKAGES])
        report['systemd_packages'] = systemd_inventory((private / 'systemd-package-observation.log').read_text())
        published = private / 'published055-install.sh'
        command('download-public055-installer', ['curl', '-fsSL', '--retry', '2', '--connect-timeout', '10',
            '--max-time', '180', 'https://github.com/FabioTECH1/fluxo/releases/download/' + OLD_TAG + '/install.sh',
            '-o', str(published)], 570)
        require(digest(published) == OLD_INSTALLER, 'Published055 installer differs from immutable source')
        env['FLUXO_VERSION'] = OLD_TAG
        _, old_output = command('published055-install', ['bash', str(published), *FLAGS], 1200)
        require('Fluxo release provenance verified' in old_output, 'Old public installation did not authenticate its release')
        require(digest('/usr/local/bin/fluxo') == OLD_BINARY, 'Actual installed055 binary differs')
        # This is the customer's same-current rerun, without receipt edits.
        _, old_repeat = command('published055-current-rerun', ['bash', str(published), *FLAGS], 420)
        require('Installation compatibility setup is complete.' in old_repeat,
                'Old same-current path did not reproduce the premature completion message')
        _, raw = command('published055-diagnostics', ['/usr/local/bin/fluxo', 'scheduler-diagnostics'])
        report['reproduced_predecessor'] = validate_predecessor(json.loads(raw))
        code, _ = command('published055-loader-inspect', ['/usr/local/bin/fluxo', 'scheduler-loader', 'inspect'], required=False)
        require(code != 0, 'Old loader unexpectedly qualified; do not claim the reported regression reproduced')
        for name in ('fluxo', 'scheduler.test'):
            shutil.copyfile(build / name, private / name)
            (private / name).chmod(0o700)
        image = digest(private / 'fluxo')
        report['candidate_sha256'] = image
        env.pop('FLUXO_VERSION', None)
        env['FLUXO_LOCAL_BINARY_SHA256'] = image
        command('source059-normal-upgrade', ['bash', 'install.sh', '--local-binary=' + str(private / 'fluxo'), *FLAGS], 1200)
        require(digest('/usr/local/bin/fluxo') == image, 'Source candidate was not installed exactly')
        pid = run(['systemctl', 'show', 'fluxo.service', '--property=MainPID', '--value'])['stdout']
        require(pid.isdigit() and int(pid) > 1 and digest('/proc/' + pid + '/exe') == image,
                'Running panel image differs from installed source candidate')
        command('source059-current-diagnostics', ['/usr/local/bin/fluxo', 'scheduler-diagnostics'])
        command('source059-current-loader', ['/usr/local/bin/fluxo', 'scheduler-loader', 'inspect'])
        command('native-systemd19-closure-and-first-publication', [str(private / 'scheduler.test'),
            '-test.run=^TestHostedNobleSystemd19ClosureAndFirstEpoch$', '-test.v'], 180)
        report['native'] = validate_native_report(json.loads(Path('/var/lib/fluxo-noble-hosted-report.json').read_text()))
        # Explicit same-version selection uses the normal source installer
        # shortcut. The version is synthetic source metadata, NOT a public tag.
        env['FLUXO_VERSION'] = 'v' + VERSION
        _, repeated = command('source059-current-rerun', ['bash', 'install.sh', *FLAGS], 420)
        require('Installation compatibility setup is complete.' in repeated,
                'Corrected same-current setup did not report verified completion')
        require(digest('/usr/local/bin/fluxo') == image, 'Same-current source rerun replaced the binary')
        report['current_rerun_verified'] = True
        report['state'] = {key: state_summary(Path(path)) for key, path in {
            'floor': '/var/lib/fluxo/execution-readers.json',
            'scheduler': '/var/lib/fluxo-scheduler/state.json',
            'tasks': '/var/lib/fluxo-system-tasks/state.json'}.items()}
        report['passed'] = True
    except Exception as error:
        report['error_type'] = type(error).__name__
        report['error'] = safe_diagnostic(str(error))
    finally:
        errors = []
        try:
            fixture.cleanup()
        except Exception as error:
            errors.append(type(error).__name__ + ': ' + safe_diagnostic(str(error)))
        report['cleanup_errors'] = errors
        report['cleanup_passed'] = not errors and report.get('fixture_cleanup_passed') is True
        report['passed'] = report['passed'] and report['cleanup_passed']
        (output / 'report.json').write_text(json.dumps(report, indent=2) + '\n')
        print(json.dumps({'passed': report['passed'], 'error': report.get('error'),
                          'cleanup_passed': report['cleanup_passed']}))
    return 0 if report['passed'] else 1


if __name__ == '__main__':
    raise SystemExit(main())
