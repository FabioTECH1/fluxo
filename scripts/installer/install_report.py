"""One bounded installer result. No daemon, retries, logs, or host identity.

This source is embedded verbatim in the standalone installer by embed_report.py.
Only fixed enums and validated versions can reach the collector.
"""
import fcntl
import ctypes
import errno
import json
import itertools
import os
import re
import signal
import stat
import sys
import uuid

ENDPOINT = 'https://fluxo-stats.fabiotech.dev/api/v1/install-report'
ID_DIRECTORY = '/var/lib/fluxo-install-reporting'
STAGES = frozenset(('preflight', 'release', 'compatibility', 'repositories',
    'packages', 'security', 'binary', 'runtime', 'service', 'execution',
    'finalize', 'complete', 'cleanup'))
ERRORS = frozenset(('installer_failed', 'preparation_required', 'interrupted', 'cleanup_failed'))
DIAGNOSTIC_STEPS = frozenset((
    'node_runtime', 'node_prerequisites', 'node_verify',
    'corepack', 'pnpm', 'yarn',
    'bun', 'python_prerequisites', 'python_venv',
    'python_uv', 'go_toolchain', 'rust_toolchain',
    'scheduler_lease', 'scheduler_verify', 'scheduler_complete',
    'mariadb_install', 'postgres_install', 'php_cli',
    'fail2ban_setup', 'ssh_setup',
    'unknown', 'release_download', 'release_checksum',
    'release_provenance', 'compatibility', 'host_preflight', 'php_repository',
    'apt_indexes', 'package_install', 'composer_install', 'wp_cli_install',
    'node_admission', 'node_snapshot', 'node_toolchain', 'python_admission',
    'python_toolchain', 'binary_install', 'service_configuration', 'service_start',
    'service_health', 'panel_health', 'scheduler_setup', 'cleanup',
    'package_guard', 'firewall_setup', 'database_install', 'redis_install',
    'host_configuration', 'upgrade_snapshot', 'managed_daemons',
    'installation_state', 'finalize'))
DIAGNOSTIC_CAUSES = frozenset((
    'health_connect', 'health_timeout', 'health_tls', 'health_http', 'health_response', 'service_inactive',
    'scheduler_journal', 'scheduler_library', 'scheduler_inactive', 'scheduler_missing', 'scheduler_ambiguous',
    'storage_full', 'access_denied', 'read_only',
    'operation_timeout', 'maintenance_wait', 'maintenance_active',
    'maintenance_check', 'lock_failed', 'lease_lost',
    'scheduler_wait', 'scheduler_ack', 'scheduler_backend',
    'scheduler_history', 'scheduler_admission', 'scheduler_verify_failed',
    'scheduler_registration', 'ubuntu_evidence', 'execution_check',
    'apt_indexes_failed', 'apt_download_failed', 'apt_install_failed',
    'prerequisites_failed', 'registry_failed', 'external_conflict',
    'runtime_setup', 'runtime_verify', 'ownership_failed',
    'extract_failed', 'integrity_failed', 'state_failed',
    'snapshot_failed', 'recovery_failed', 'offer_failed',
    'version_check', 'service_start_failed', 'service_config_failed',
    'panel_unhealthy', 'firewall_rule_failed', 'signature_failed',
    'unknown', 'download_failed', 'dns_failed',
    'connection_failed', 'timeout', 'tls_failed', 'http_error', 'checksum_mismatch',
    'provenance_failed', 'compatibility_required', 'repository_setup_failed',
    'service_unhealthy', 'cleanup_failed', 'command_failed',
    'dashboard_port_busy', 'diagnostic_port_busy', 'both_ports_busy',
    'port_check_failed', 'unsupported_os', 'os_unreadable', 'unsupported_arch',
    'systemd_unavailable', 'missing_command', 'sudo_failed', 'account_conflict',
    'invalid_management_cidr', 'preferences_failed', 'terminal_required',
    'ssh_server_missing', 'ssh_runtime_failed', 'ssh_config_failed', 'ssh_port_unknown',
    'ssh_key_required', 'firewall_check_failed', 'firewall_inconsistent',
    'firewall_conflict'))
VERSION = re.compile(r'(?:0|[1-9][0-9]{0,5})\.(?:0|[1-9][0-9]{0,5})\.(?:0|[1-9][0-9]{0,5})(?:-(?:base-|bridge-)?test\.[1-9][0-9]{0,3})?\Z')
UUID = re.compile(r'[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\Z')


def publish_id(directory_fd, temporary_name):
    """Linux atomic no-replace rename: the published ID never has two links."""
    libc = ctypes.CDLL(None, use_errno=True)
    rename = libc.renameat2
    rename.argtypes = (ctypes.c_int, ctypes.c_char_p, ctypes.c_int, ctypes.c_char_p, ctypes.c_uint)
    rename.restype = ctypes.c_int
    if rename(directory_fd, temporary_name.encode('ascii'), directory_fd, b'id', 1):
        code = ctypes.get_errno()
        if code != errno.EEXIST:
            raise OSError(code, os.strerror(code))
    os.fsync(directory_fd)


def clean_temporary_ids(directory_fd, owner):
    # This namespace is reserved for interrupted reporter writes. Never touch
    # unrelated names, links, devices or files with unexpected ownership/mode.
    with os.scandir(directory_fd) as entries:
        names = [entry.name for entry in itertools.islice(entries, 100)]
    for name in names:
        if not name.startswith('.id-') or not UUID.fullmatch(name[4:]):
            continue
        info = os.stat(name, dir_fd=directory_fd, follow_symlinks=False)
        if stat.S_ISREG(info.st_mode) and info.st_uid == owner and info.st_nlink == 1 and stat.S_IMODE(info.st_mode) == 0o600 and info.st_size <= 37:
            os.unlink(name, dir_fd=directory_fd)


def version(value):
    value = value.removeprefix('v')
    return value if VERSION.fullmatch(value) else None


def installation_id(directory=ID_DIRECTORY, owner=0):
    """Walk protected directories by fd; never follow or repair unsafe objects."""
    if not directory.startswith('/'):
        raise ValueError('absolute directory required')
    parts = directory.strip('/').split('/')
    fd = os.open('/', os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC)
    try:
        for index, part in enumerate(parts):
            if part in ('', '.', '..'):
                raise ValueError('unsafe directory')
            if index == len(parts) - 1:
                try:
                    os.mkdir(part, 0o700, dir_fd=fd)
                except FileExistsError:
                    pass
            next_fd = os.open(part, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC, dir_fd=fd)
            os.close(fd)
            fd = next_fd
            info = os.fstat(fd)
            # Test fixtures may have root-owned ancestors before an owned root.
            if info.st_uid not in (0, owner) or info.st_mode & 0o022:
                raise ValueError('unprotected directory')
            if index == len(parts) - 1 and (info.st_uid != owner or info.st_mode & 0o077):
                raise ValueError('unprotected reporting directory')
        # Only the reporting directory is locked; never a Fluxo maintenance lock.
        fcntl.flock(fd, fcntl.LOCK_EX)
        clean_temporary_ids(fd, owner)
        try:
            read_fd = os.open('id', os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK, dir_fd=fd)
        except FileNotFoundError:
            name = '.id-' + str(uuid.uuid4())
            temporary = os.open(name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC, 0o600, dir_fd=fd)
            try:
                body = (str(uuid.uuid4()) + '\n').encode('ascii')
                if os.write(temporary, body) != len(body):
                    raise OSError('short reporting identity write')
                os.fsync(temporary)
                publish_id(fd, name)
            finally:
                os.close(temporary)
                try:
                    os.unlink(name, dir_fd=fd)
                except FileNotFoundError:
                    pass
            read_fd = os.open('id', os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK, dir_fd=fd)
        try:
            info = os.fstat(read_fd)
            if not stat.S_ISREG(info.st_mode) or info.st_uid != owner or info.st_nlink != 1 or stat.S_IMODE(info.st_mode) != 0o600 or info.st_size != 37:
                raise ValueError('unsafe reporting id')
            value = os.read(read_fd, 38).decode('ascii').removesuffix('\n')
            if not UUID.fullmatch(value):
                raise ValueError('invalid reporting id')
            return value
        finally:
            os.close(read_fd)
    finally:
        os.close(fd)


def report(args, identity):
    if len(args) not in (9, 13) or not UUID.fullmatch(identity):
        raise ValueError('invalid reporting arguments')
    origin, operation, outcome, previous, target, installed, stage, error, status = args[:9]
    if origin not in ('fresh', 'existing') or operation not in ('fresh', 'upgrade', 'reinstall', 'verify') or outcome not in ('success', 'failed', 'unchanged'):
        raise ValueError('invalid result')
    if stage not in STAGES or error and error not in ERRORS or not status.isdecimal() or not 0 <= int(status) <= 255:
        raise ValueError('invalid stage or status')
    previous, target, installed = version(previous), version(target), version(installed)
    if outcome == 'failed':
        if int(status) == 0 or not error:
            raise ValueError('invalid failure')
        installed = None  # A failed attempt never proves the target was installed.
    elif int(status) != 0 or error or not installed:
        raise ValueError('unverified completion')
    if origin == 'fresh' and previous is not None or operation == 'fresh' and origin != 'fresh' or outcome == 'unchanged' and origin != 'existing':
        raise ValueError('invalid installation state')
    result = dict(schema=1, event_id=str(uuid.uuid4()), installation_id=identity,
        origin=origin, operation=operation, outcome=outcome, previous_version=previous,
        target_version=target, installed_version=installed, stage=stage,
        error_code=error or None, exit_code=int(status))
    if len(args) == 13:
        step, cause, tool_status, http_status = args[9:]
        # Do not redact arbitrary output: accept no free text in the first place.
        if step not in DIAGNOSTIC_STEPS or cause not in DIAGNOSTIC_CAUSES:
            raise ValueError('invalid diagnostic category')
        def numeric(value, low, high):
            if value == '':
                return None
            if not re.fullmatch(r'[1-9][0-9]{0,2}', value) or not low <= int(value) <= high:
                raise ValueError('invalid diagnostic status')
            return int(value)
        diagnostic = dict(step=step, cause=cause,
            tool_exit_code=numeric(tool_status, 1, 255),
            http_status=numeric(http_status, 400, 599))
        result.update(schema=2, diagnostic=diagnostic if outcome == 'failed' else None)
    return result


def capacity(value, thresholds, labels):
    return labels[sum(value >= limit for limit in thresholds)]


def failure_context(channel):
    # Only fixed labels leave this function. Never source or execute os-release.
    result = dict(channel=channel, os='unknown', arch='unknown',
                  memory='unknown', disk='unknown')
    try:
        with open('/etc/os-release', encoding='ascii', errors='replace') as f:
            release = dict(line.split('=', 1) for line in f.read(8192).splitlines() if '=' in line)
        if release.get('ID', '').strip('"\'') == 'ubuntu':
            result['os'] = {'22.04': 'ubuntu_22', '24.04': 'ubuntu_24',
                            '26.04': 'ubuntu_26'}.get(release.get('VERSION_ID', '').strip('"\''), 'other')
        elif release.get('ID'):
            result['os'] = 'other'
    except OSError:
        pass
    try:
        result['arch'] = {'x86_64': 'amd64', 'aarch64': 'arm64'}.get(os.uname().machine, 'other')
    except OSError:
        pass
    try:
        with open('/proc/meminfo', encoding='ascii') as f:
            match = re.search(r'^MemAvailable:\s+([0-9]+) kB$', f.read(8192), re.M)
        if match:
            result['memory'] = capacity(int(match[1]), (1<<20, 2<<20, 4<<20),
                                        ('lt1', '1_2', '2_4', 'ge4'))
    except (OSError, ValueError):
        pass
    try:
        fs = os.statvfs('/')
        result['disk'] = capacity(fs.f_bavail * fs.f_frsize, (1<<30, 5<<30, 10<<30, 20<<30),
                                  ('lt1', '1_5', '5_10', '10_20', 'ge20'))
    except OSError:
        pass
    return result


def delivery(value, channel):
    if value['outcome'] != 'failed' or not value.get('diagnostic'):
        return value
    if channel not in ('installer', 'dashboard'):
        raise ValueError('invalid reporting channel')
    try:
        context = failure_context(channel)
    except Exception:
        return value  # Optional observation must never suppress a usable report.
    return dict(value, schema=3, diagnostic=dict(value['diagnostic'], context=context))


def send(value):
    # Imported after environment/FD cleanup. No environment proxy or credentials.
    import ssl
    import urllib.request

    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, req, fp, code, msg, headers, newurl):
            return None

    body = json.dumps(value, separators=(',', ':')).encode('ascii')
    if len(body) > 2048:
        return
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect(),
        urllib.request.HTTPSHandler(context=ssl.create_default_context()))
    request = urllib.request.Request(ENDPOINT, data=body, method='POST',
        headers={'Content-Type': 'application/json', 'User-Agent': 'Fluxo-Installer/1'})
    with opener.open(request, timeout=1.5):
        pass  # Never read a response body, follow redirects, or retry.


def detach(args, work=None):
    """Parent returns immediately; one detached child has a hard 3-second life."""
    if os.fork():
        return
    try:
        os.setsid()
        signal.signal(signal.SIGALRM, signal.SIG_DFL)
        signal.pthread_sigmask(signal.SIG_UNBLOCK, {signal.SIGALRM})
        signal.alarm(3)
        null = os.open(os.devnull, os.O_RDWR)
        for fd in (0, 1, 2):
            os.dup2(null, fd)
        # Enumerate actual inherited descriptors: a caller may have lowered its
        # limit after opening a maintenance-lock fd above that limit.
        for entry in os.listdir('/proc/self/fd'):
            fd = int(entry)
            if fd > 2:
                try:
                    os.close(fd)
                except OSError:
                    pass
        os.environ.clear()
        os.umask(0o077)
        os.chdir('/')
        if work is not None:
            work(args)  # Test-only callable, unreachable through installer argv/env.
        else:
            send(delivery(report(args, installation_id()), 'installer'))
    except BaseException:
        pass
    finally:
        os._exit(0)


def panel_result(args, detail, identity):
    """The worker owns the outcome. Only accept a sanitized failure classification."""
    if args[2] == 'failed' and detail:
        try:
            stage, error, step, cause, tool, http = detail.rstrip('\n').split('|')
            if error:
                return report(args[:6] + [stage, error, args[8], step, cause, tool, http], identity)
        except ValueError:
            pass  # Missing, damaged or newer diagnostics use the worker's fallback.
    return report(args, identity)


if __name__ == '__main__':
    try:
        if os.geteuid() == 0:
            if sys.argv[1:2] == ['--panel']:
                # A transient systemd service may kill detached children on exit.
                # The worker bounds this process and has already released its locks.
                args, detail = json.load(sys.stdin)
                os.environ.clear()
                send(delivery(panel_result(args, detail, installation_id()), 'dashboard'))
            elif sys.argv[1:2] == ['--wait']:
                # Older dashboard workers cannot accept a diagnostic handoff.
                os.environ.clear()
                send(delivery(report(sys.argv[2:], installation_id()), 'dashboard'))
            else:
                detach(sys.argv[1:])
    except BaseException:
        pass
