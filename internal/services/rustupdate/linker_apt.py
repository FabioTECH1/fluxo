"""Review and install only additive Ubuntu Rust linker prerequisites."""
import hashlib
import json
import os
import pwd
import re
import stat
import subprocess
import sys
import tempfile

import apt
import apt.progress.base

DPKG = "/usr/bin/dpkg"
QUERY = "/usr/bin/dpkg-query"
ACTIVE = {"installed", "config-files", "not-installed"}
TRIGGER_PACKAGES = {"man-db", "libc-bin", "install-info"}
SCHEDULERS = {"cron", "cronie", "cron-daemon-common", "systemd-cron", "bcron", "fcron"}
PHP = re.compile(r"^(?:php(?:$|[0-9-])|libapache2-mod-php)")
RELEASE = {"jammy", "noble", "resolute"}
MARKER = "FLUXO_RUST_APT:"


def protected(package, provides):
    names = {entry.strip().split()[0] for entry in provides.split(",") if entry.strip()}
    return bool(PHP.match(package) or package in SCHEDULERS or "cron-daemon" in names)


def dpkg_status():
    fields = ("${Package}\\t${Architecture}\\t${Version}\\t${db:Status-Status}\\t"
              "${db:Status-Eflag}\\t${Provides}\\t${Triggers-Pending}\\t${Triggers-Awaited}\\n")
    with subprocess.Popen([QUERY, "-W", "-f=" + fields], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL) as process:
        deadline = time.monotonic() + 8
        raw = bytearray()
        try:
            with selectors.DefaultSelector() as selector:
                selector.register(process.stdout, selectors.EVENT_READ)
                while True:
                    left = deadline - time.monotonic()
                    if left <= 0:
                        raise RuntimeError("Timed out reading native dpkg state")
                    require_preparation_time()
                    if not selector.select(min(left, 0.25)):
                        continue
                    block = os.read(process.stdout.fileno(), min(65536, (8 << 20) + 1 - len(raw)))
                    if not block:
                        break
                    raw.extend(block)
                    if len(raw) > 8 << 20:
                        raise RuntimeError("Native dpkg state exceeds its size limit")
            if process.wait(timeout=max(0, deadline - time.monotonic())):
                raise RuntimeError("Could not read native dpkg state")
        finally:
            if process.poll() is None:
                process.kill()
                process.wait()
    entries = {}
    for line in raw.decode("utf-8").splitlines():
        name, arch, version, state, error, provides, pending, awaited = line.split("\t")
        key = package_id(name, arch)
        if key in entries or len(entries) >= 100000:
            raise RuntimeError("Cannot verify the native package inventory")
        entries[key] = (version, state, error, provides, pending, awaited)
    return entries


def package_id(name, arch):
    if not re.fullmatch(r"[a-z0-9][a-z0-9+.-]*", name) or not re.fullmatch(r"[a-z0-9][a-z0-9-]*", arch):
        raise RuntimeError("Invalid native package identity")
    return name + ":" + arch


def check_state(state, expected=None, started=False):
    packages = {} if expected is None else {entry["id"]: entry["version"] for entry in expected["packages"]}
    triggers = {} if expected is None else expected["triggers"]
    protected_now = {}
    pending_now = []
    for key, (version, status, error, provides, pending, awaited) in state.items():
        name = key.split(":")[0]
        guarded = protected(name, provides)
        if guarded:
            protected_now[key] = [version, status, provides]
        if status in ACTIVE and error == "ok" and not pending and not awaited:
            continue
        if started and not guarded and error == "ok":
            if packages.get(key) == version and not pending and status in {"unpacked", "half-configured", "triggers-awaited"}:
                continue
            if triggers.get(key) == version and status == "triggers-pending" and pending and not awaited:
                pending_now.append(key)
                continue
        raise RuntimeError("An unreviewed or interrupted dpkg action requires operator review: " + key)
    if expected is not None and protected_now != expected["protected"]:
        raise RuntimeError("Protected PHP or Scheduler packages changed after Rust linker review")
    return protected_now, pending_now


def resolve(cache, state, hooks):
    if cache.dpkg_journal_dirty or cache.broken_count:
        raise RuntimeError("Repair the interrupted Ubuntu package transaction before installing Rust")
    protected_now, _ = check_state(state)
    for requested in ("gcc", "libc6-dev"):
        package = cache[requested]
        if not package.is_installed:
            package.mark_install(auto_fix=True, auto_inst=True, from_user=True)
    changes = cache.get_changes()
    if cache.broken_count or not changes or len(changes) > 100:
        raise RuntimeError("Could not resolve an additive Ubuntu linker package plan")
    result, candidates = [], []
    for package in changes:
        if (not package.marked_install or package.is_installed or package.marked_delete
                or package.marked_downgrade or package.marked_upgrade or package.marked_reinstall):
            raise RuntimeError("Rust linker setup would change an installed Ubuntu package")
        candidate = package.candidate
        if candidate is None:
            raise RuntimeError("Missing Ubuntu linker package candidate")
        record = candidate.record
        name, arch = record.get("Package", ""), candidate.architecture
        key = package_id(name, arch)
        if protected(name, record.get("Provides", "")) or key in protected_now:
            raise RuntimeError("Rust linker setup would change a protected PHP or Scheduler package")
        digest = record.get("SHA256", "").lower()
        if not re.fullmatch(r"[a-f0-9]{64}", digest) or not 0 < candidate.size <= 256 * 1024**2:
            raise RuntimeError("Rust linker setup requires a verified Ubuntu package archive")
        candidates.append((candidate, record))
        result.append(dict(id=key, version=candidate.version, sha256=digest, size=candidate.size))
    result.sort(key=lambda entry: entry["id"])
    if sum(entry["size"] for entry in result) > 512 * 1024**2:
        raise RuntimeError("Rust linker package download exceeds its size limit")
    triggers = {key: values[0] for key, values in state.items()
                if key.split(":")[0] in TRIGGER_PACKAGES and values[1] == "installed"}
    starting = {item["id"]: list(state[item["id"]]) for item in result if item["id"] in state}
    return dict(packages=result, triggers=triggers, protected=protected_now,
                sources=ubuntu_sources(candidates, ubuntu_host_series()), hooks=hooks, starting=starting)


def archive_identity(path, limit, destination=None):
    if not os.path.isabs(path) or not path.endswith(".deb"):
        raise RuntimeError("APT returned an unexpected archive name")
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as stream:
        info = os.fstat(stream.fileno())
        owners = {0} if destination is None else {0, pwd.getpwnam("_apt").pw_uid}
        if (not stat.S_ISREG(info.st_mode) or not 0 < limit <= 256 * 1024**2 or info.st_size != limit
                or info.st_nlink != 1 or info.st_uid not in owners or info.st_mode & 0o7022):
            raise RuntimeError("APT returned an unsafe linker archive")
        digest = hashlib.sha256()
        total = 0
        while total <= limit:
            require_preparation_time()
            piece = stream.read(min(1 << 18, limit + 1 - total))
            if not piece:
                break
            total += len(piece)
            if total > limit:
                raise RuntimeError("APT archive exceeded its reviewed length")
            digest.update(piece)
            if destination is not None:
                destination.write(piece)
        after = os.fstat(stream.fileno())
        named = os.stat(path, follow_symlinks=False)
        identity = lambda st: (st.st_dev, st.st_ino, st.st_mode, st.st_uid, st.st_size, st.st_mtime_ns, st.st_ctime_ns)
        if total != limit or identity(info) != identity(after) or identity(info) != identity(named):
            raise RuntimeError("APT archive changed while inspected")
        return digest.hexdigest(), info.st_size


def verify_archive(path, package):
    if archive_identity(path, package["size"]) != (package["sha256"], package["size"]):
        raise RuntimeError("APT archive differs from the reviewed Ubuntu package")


def retain_reviewed_archive(directory, path, package):
    if os.path.dirname(path) != "/var/cache/apt/archives":
        raise RuntimeError("APT did not provide a native Ubuntu archive-cache file")
    target = os.path.join(directory, package["sha256"] + ".deb")
    with open(target, "xb") as retained:
        os.fchmod(retained.fileno(), 0o600)
        if archive_identity(path, package["size"], retained) != (package["sha256"], package["size"]):
            raise RuntimeError("APT archive differs from the reviewed Ubuntu package")
        retained.flush()
        os.fsync(retained.fileno())
    return target


def verify_actions(stream, plan, verify=verify_archive):
    if stream.readline(65536) != "VERSION 3\n":
        raise RuntimeError("APT does not supply the required package action protocol")
    for _ in range(4096):
        line = stream.readline(65536)
        if line == "\n":
            break
        if not line or len(line) >= 65536:
            raise RuntimeError("Invalid APT action protocol configuration")
    else:
        raise RuntimeError("APT action protocol configuration exceeds its limit")
    packages = {entry["id"]: entry for entry in plan["packages"]}
    unpack, configure = set(), set()
    for index in range(2 * len(packages) + 1):
        line = stream.readline(8193)
        if not line:
            break
        if index >= 2 * len(packages) or len(line) > 8192 or not line.endswith("\n"):
            raise RuntimeError("APT action list exceeds the reviewed plan")
        fields = line.rstrip("\n").split(" ", 8)
        if len(fields) != 9:
            raise RuntimeError("Invalid APT package action")
        name, old, _old_arch, _old_multi, direction, new, arch, _multi, action = fields
        key = package_id(name, arch)
        if key not in packages or old != "-" or direction != "<" or new != packages[key]["version"]:
            raise RuntimeError("APT would change or configure an unreviewed package")
        if action == "**CONFIGURE**" and key not in configure:
            configure.add(key)
        elif key not in unpack and not action.startswith("**"):
            verify(action, packages[key])
            unpack.add(key)
        else:
            raise RuntimeError("Unexpected APT package action")
    if set(packages) != unpack or set(packages) != configure:
        raise RuntimeError("APT did not bind every reviewed unpack and configure action")


def qualified_dpkg(plan, arguments, state, archives=None, actions=None):
    _, pending = check_state(state, plan, True)
    packages = {entry["id"]: entry for entry in plan["packages"]}
    options = []
    while arguments and arguments[0].startswith("-") and arguments[0] not in {"--unpack", "--configure", "--triggers-only"}:
        option, *arguments = arguments
        if option == "--status-fd":
            if not arguments or not arguments[0].isdigit():
                raise RuntimeError("Invalid dpkg status descriptor")
            number, *arguments = arguments
            options.extend([option, number])
        elif option in {"--force-confold", "--no-triggers"}:
            options.append(option)
        elif option == "--auto-deconfigure":
            # Native APT can request this flag during unpack. Additive linker
            # installs never authorize deconfiguring an installed package.
            continue
        else:
            raise RuntimeError("Unreviewed dpkg option: " + option)
    if not arguments:
        raise RuntimeError("APT did not supply a reviewed dpkg action")
    action, *operands = arguments
    if not operands:
        raise RuntimeError("Missing reviewed dpkg action operands")
    if action == "--unpack":
        if operands[0] == "--auto-deconfigure":
            operands = operands[1:]
        if not operands:
            raise RuntimeError("dpkg did not supply a reviewed archive")
        approved_archives = {item["sha256"] + ".deb": item for item in packages.values()}
        retained = []
        identities = []
        for archive in operands:
            verified = (archives or {}).get(archive)
            if verified is None or os.path.basename(verified) not in approved_archives:
                raise RuntimeError("dpkg would unpack an unreviewed archive")
            package = approved_archives[os.path.basename(verified)]
            identity = package["id"]
            current = list(state[identity]) if identity in state else None
            if (identity in identities or current != plan.get("starting", {}).get(identity)
                    or current is not None and current[1] not in {"not-installed", "config-files"}):
                raise RuntimeError("dpkg would repeat an unpack or change its reviewed starting state")
            verify_archive(verified, package)
            identities.append(identity)
            retained.append(verified)
        if actions is not None:
            actions.extend("unpack-" + item for item in identities)
        return options + ["--no-triggers", action] + retained
    if action == "--configure":
        exact = [resolve_operand(operand, packages) for operand in operands]
        if len(set(exact)) != len(exact) or any(state[item][0] != packages[item]["version"] or state[item][1] != "unpacked"
               for item in exact if item in state) or any(item not in state for item in exact):
            raise RuntimeError("dpkg would configure a package outside its reviewed state")
        if actions is not None:
            actions.extend("configure-" + item for item in exact)
        return options + ["--no-triggers", action] + operands
    if action == "--triggers-only":
        if operands != ["--pending"]:
            exact = [resolve_operand(operand, plan["triggers"]) for operand in operands]
            if not set(exact).issubset(pending):
                raise RuntimeError("dpkg would run an unreviewed trigger")
        return options + ["--no-triggers", action] + sorted(pending) if pending else []
    raise RuntimeError("dpkg would run an unreviewed action")


def resolve_operand(operand, approved):
    entries = [key for key in approved if operand == key or operand == key.split(":")[0]]
    if len(entries) != 1:
        raise RuntimeError("dpkg would act on an unreviewed package")
    return entries[0]


PREPARATION_DEADLINE = None
NATIVE_HANDOFF = None
CANCEL_FILE = None
NATIVE_STARTED = False


def require_preparation_time(now=time.monotonic):
    if NATIVE_HANDOFF is None or not os.path.exists(NATIVE_HANDOFF):
        if CANCEL_FILE is not None and os.path.exists(CANCEL_FILE):
            raise RuntimeError("Rust linker preparation was cancelled before package handoff")
        if PREPARATION_DEADLINE is not None and now() >= PREPARATION_DEADLINE:
            raise RuntimeError("Rust linker preparation or downloads exceeded their deadline")


class BoundedAcquisition(apt.progress.base.AcquireProgress):
    def pulse(self, owner):
        try:
            require_preparation_time()
        except RuntimeError:
            return False
        return super().pulse(owner)


DEBCONF = "/usr/sbin/dpkg-preconfigure --apt || true"
UPDATE_NOTIFIER = ("if [ -d /var/lib/update-notifier ]; then touch /var/lib/update-notifier/dpkg-run-stamp; fi; "
                   "/usr/lib/update-notifier/update-motd-updates-available 2>/dev/null || true")
NEEDRESTART = ("test -x /usr/lib/needrestart/apt-pinvoke && "
               "/usr/lib/needrestart/apt-pinvoke -m u || true")
DPKG_CONFIG_DIGEST = "fead43b89af3ea5691c48f32d7fe1ba0f7ab229fb5d230f612d76fe8e6f5a015"
HOOK_INPUTS = {
    NEEDRESTART: {
        "/etc/apt/apt.conf.d/99needrestart": "d453d945957bf2fb33a26cb74eacd38244291919715a1bb1d6179d0290c95c52",
        "/etc/dpkg/dpkg.cfg.d/needrestart": "a906969392a7a72cbe731718792a98c396f8aee414760b8b0c51fbc7477d5ca7",
        "/usr/sbin/needrestart": "b9e500935f06d6116823d1d6ab2d89587ce02e28c231dd3b0120524e4077c5a8",
        "/usr/lib/needrestart/apt-pinvoke": "ee34cc66a524a871515f2aaf23e558f1f29382c499fd3918136f2371820df0ca",
        "/usr/lib/needrestart/dpkg-status": "7431617eeb9f795caa235078f4d3c59fc46661f68f6188ebc80c781ad83f4010",
        "/usr/lib/needrestart/iucode-scan-versions": "28422c54a34545b8d93f4dddde618fee90756de22c34fb9713b8a79e2149b620",
        "/usr/lib/needrestart/notify.d.sh": "ad6b414e467b6315489ef705d5e65942e18ade8587759376fc32b76e39157c27",
        "/usr/lib/needrestart/vmlinuz-get-version": "278c65ab6e49f46df0eb9ab0cffc0a7ea409fe861b7d4483982873e8833f361b",
        "/etc/needrestart/conf.d/README.needrestart": "7d6b97614b312a84399ea53794de7f612e03a730379535bb147ae6a2af62b6ef",
        "/etc/needrestart/hook.d/10-dpkg": "bb8418d20760a4aa4fe850e9737697e1ce078db33882c7c6d041bf8ba7fb4e77",
        "/etc/needrestart/hook.d/20-rpm": "9a1bcc44a0508a26b0bcea734ef80470b10f1a340474ddbfc07ad5ceb29192e6",
        "/etc/needrestart/hook.d/90-none": "4530510a8f4da70767313961d54c6881ed2377dd2d21fcce916fff851f0de6a1",
        "/etc/needrestart/iucode.sh": "016969ecd10c131bc1da62cd44debd219f742cde5fd61d9cf5251b39cb54284e",
        "/etc/needrestart/needrestart.conf": "baacdd683222532d35770efbf7cd83360fc33a4c49ef010787628f0da778f7ee",
        "/etc/needrestart/notify.conf": "534c1bce75dabd46e265a6e3854c1ae37ea77cce6c66dd72351c85f7651e5687",
        "/etc/needrestart/notify.d/200-write": "05a0da3eec442338faae83ffeec76ba54e5ace50fa9aa7723886f142ad57753c",
        "/etc/needrestart/notify.d/400-notify-send": "ac5a3f05ce0bddfc5a245612e0188ccd8d807c659d51bcbdd94a76406fa57cb8",
        "/etc/needrestart/notify.d/600-mail": "77a76c4570de51d391c13d9252af208195c053400f76e1b4313bbb64653c96f8",
        "/etc/needrestart/notify.d/README.needrestart": "e1997480e5e5829efda69ef4157f203d384003d0fafff9019166407624fa6b0b",
        "/etc/needrestart/restart.d/README.needrestart": "475ee62eace4fe4138747765b849182575266722bf07bd1da4039237dde35fd8",
        "/etc/needrestart/restart.d/dbus.service": "f902fde4b71d365f81c906bc5bf34a31b2395a616aace913442382f3fd8cfee8",
        "/etc/needrestart/restart.d/systemd-manager": "e817b5de2d29d819502f664c4dc9fc7397b38ccffaf51e60b16f0a9cd15d454b",
        "/etc/needrestart/restart.d/sysv-init": "454732f0e6886e81c4bafedb72461d123fd62c29a3de417bb5c04e5211f81ac8",
    },
    DEBCONF: {
        "/etc/apt/apt.conf.d/70debconf": "db749e19baf3b72ca2c157c70c52522cae23d94bc8b2dc5793fd43d427445367",
        "/usr/sbin/dpkg-preconfigure": "8f389d049e6b15029ca7311cd449861f47b7e3381f4083646b812380f07f28c9",
        "/etc/debconf.conf": "0d0e7109df366b0e963add08e218d62afb516218deeb3b5aa9259b821efb569c",
    },
    UPDATE_NOTIFIER: {
        "/etc/apt/apt.conf.d/99update-notifier": "c01bac21ce3df26d6a5ef0bcd6fae53c924d6915121f20f1d412824367bfe930",
        "/usr/lib/update-notifier/update-motd-updates-available": "67534b56d8258013df3f4994b5738d9178278362af77da07da9afb902ab3a9cf",
        "/usr/lib/update-notifier/apt-check": "a398c9a220df61480269e30b0471ad68cffca86ae7498620ca938af67a77a2e6",
    },
}


def approved_hook_inputs(hook):
    qualified = {}
    for path, digest in HOOK_INPUTS[hook].items():
        if hashlib.sha256(protected_bytes(path, 1 << 20)).hexdigest() != digest:
            raise RuntimeError("Rust linker setup cannot qualify the installed APT hook input " + path)
        qualified[path] = digest
    if hook == NEEDRESTART:
        for directory in ("conf.d", "hook.d", "notify.d", "restart.d"):
            path = "/etc/needrestart/" + directory
            expected = sorted(os.path.basename(file) for file in qualified if os.path.dirname(file) == path)
            if sorted(os.listdir(path)) != expected:
                raise RuntimeError("Rust linker setup cannot qualify additional needrestart configuration")
    if hook == DEBCONF and os.path.lexists("/usr/bin/apt-extracttemplates"):
        path = "/usr/bin/apt-extracttemplates"
        # This is the stock helper that extracts debconf scripts from the
        # exact archives. Bind its reviewed bytes as well as the driver.
        digest = "c6a92a81dc5b26f12a2ae2ce0a6de3b3783d22ca0a8cf5d8c01807f34201f197"
        if hashlib.sha256(protected_bytes(path, 1 << 20)).hexdigest() != digest:
            raise RuntimeError("Rust linker setup cannot qualify the installed debconf archive helper")
        qualified[path] = digest
    return qualified


def qualify_dpkg_config(needrestart):
    conf = "/etc/dpkg/dpkg.cfg"
    digest = hashlib.sha256(protected_bytes(conf, 1 << 20)).hexdigest()
    if digest != DPKG_CONFIG_DIGEST or os.path.lexists("/root/.dpkg.cfg"):
        raise RuntimeError("Rust linker setup requires the reviewed dpkg configuration")
    fragments = "/etc/dpkg/dpkg.cfg.d"
    expected = ["needrestart"] if needrestart else []
    if sorted(os.listdir(fragments)) != expected:
        raise RuntimeError("Rust linker setup cannot qualify the installed dpkg configuration fragments")
    return {conf: digest}


def qualify_hooks(config=None, verify=approved_hook_inputs, dpkg_config=qualify_dpkg_config):
    config = apt_pkg.config if config is None else config
    before = config.value_list("DPkg::Pre-Invoke")
    install = config.value_list("DPkg::Pre-Install-Pkgs")
    after = config.value_list("DPkg::Post-Invoke")
    if (before or install not in ([], [DEBCONF]) or after not in ([], [UPDATE_NOTIFIER], [NEEDRESTART], [NEEDRESTART, UPDATE_NOTIFIER])
            or any(config.find("DPkg::" + key) for key in ("Pre-Invoke", "Pre-Install-Pkgs", "Post-Invoke"))
            or config.value_list("DPkg::Options") or config.keys("DPkg::Tools::Options")
            or config.find("Dir::Bin::dpkg", DPKG) != DPKG
            or config.find("DPkg::Path", "/usr/sbin:/usr/bin:/sbin:/bin") != "/usr/sbin:/usr/bin:/sbin:/bin"):
        raise RuntimeError("Rust linker setup requires review of the host's APT hook and dpkg configuration")
    result = dpkg_config(NEEDRESTART in after)
    for hook in install + after:
        result.update(verify(hook))
    return result


def dpkg_handoff(directory, plan, deadline):
    # The approved plan and launcher exist only within this native locked
    # transaction. These fixed paths never come from project inputs.
    raw = os.path.join(directory, "review.json")
    with open(raw, "x", encoding="utf-8") as stream:
        os.fchmod(stream.fileno(), 0o600)
        json.dump(dict(plan=plan, deadline=deadline, cancel_file=CANCEL_FILE), stream)
    guard = os.path.join(directory, "dpkg-guard")
    with open(guard, "x", encoding="utf-8") as stream:
        os.fchmod(stream.fileno(), 0o700)
        stream.write("#!/usr/bin/python3 -I\n" + APT_GUARD_SOURCE)
    hook = guard + " --verify-actions"
    # The approved stock preconfigurer executes inside the guarded hook
    # after the complete v3 action list has been bound to private archives.
    # Unknown host hooks were refused before reaching this configuration.
    apt_pkg.config.clear("DPkg::Pre-Install-Pkgs")
    apt_pkg.config.set("DPkg::Pre-Install-Pkgs::", hook)
    apt_pkg.config.clear("DPkg::Post-Invoke")
    for stock, name in ((NEEDRESTART, "--needrestart"), (UPDATE_NOTIFIER, "--notify")):
        if any(path in plan["hooks"] for path in HOOK_INPUTS[stock] if path.startswith("/etc/apt/apt.conf.d/")):
            apt_pkg.config.set("DPkg::Post-Invoke::", guard + " " + name)
    # APT looks up the first word of the hook command in Tools::Options.
    apt_pkg.config.set("DPkg::Tools::Options::" + guard + "::Version", "3")
    apt_pkg.config.set("PackageManager::Configure", "all")
    apt_pkg.config.set("DPkg::ConfigurePending", "false")
    apt_pkg.config.set("DPkg::TriggersPending", "true")
    apt_pkg.config.set("DPkg::Install::Recursive", "false")
    apt_pkg.config.set("DPkg::Options::", "--force-confold")
    apt_pkg.config.set("Dir::Bin::dpkg", guard)


def verify_installed(plan, cache):
    check_state(dpkg_status(), plan)
    if cache.broken_count or cache.dpkg_journal_dirty:
        raise RuntimeError("Ubuntu package state requires review after Rust linker setup")
    for entry in plan["packages"]:
        package = cache[entry["id"].removesuffix(":all")]
        if (not package.is_installed or package.installed.version != entry["version"]
                or package_id(package.shortname, package.installed.architecture) != entry["id"]):
            raise RuntimeError("A reviewed Rust linker package did not finish configuring")


def qualify_native_execution(config):
    # Authenticate exclusion and helper selection before invoking libapt.
    if config.find_b("Debug::NoLocking", False):
        raise RuntimeError("Rust linker setup requires real native APT locking")
    for key, expected in (
        ("Dir::Bin::Methods", "/usr/lib/apt/methods"),
        ("Dir::Bin::Solvers", "/usr/lib/apt/solvers"),
        ("Dir::Bin::Planners", "/usr/lib/apt/planners"),
    ):
        if (config.find_dir(key, expected).rstrip("/") != expected
                or any(value.rstrip("/") != expected for value in config.value_list(key))):
            raise RuntimeError("Rust linker setup does not support alternate APT helpers: " + key)
    for key in ("APT::Solver", "APT::Planner"):
        if config.find(key, "internal") not in ("", "internal"):
            raise RuntimeError("Rust linker setup requires the native internal resolver: " + key)
    for key in config.keys():
        normalized = key.lower().replace("-", "")
        if normalized.startswith("acquire::") and "proxyautodetect" in normalized and config.find(key):
            raise RuntimeError("Rust linker setup does not support proxy detection commands")


def run(request):
    global PREPARATION_DEADLINE, NATIVE_HANDOFF, CANCEL_FILE, NATIVE_STARTED
    seconds = request["prepare_seconds"]
    if not isinstance(seconds, (int, float)) or not 0 < seconds <= 180:
        raise RuntimeError("Rust linker preparation budget expired")
    PREPARATION_DEADLINE = time.monotonic() + seconds
    CANCEL_FILE = request.get("cancel_file")
    apt_pkg.init()
    qualify_native_execution(apt_pkg.config)
    if (apt_pkg.config.find_file("Dir::State::status") != "/var/lib/dpkg/status"
            or apt_pkg.config.find_dir("Dir::Cache::archives").rstrip("/") != "/var/cache/apt/archives"
            or apt_pkg.config.find("DPkg::Chroot-Directory", "/") != "/"):
        raise RuntimeError("Rust linker setup requires the installed Ubuntu APT and dpkg paths")
    for key, value in {
        "APT::Install-Recommends": "false", "APT::Get::AllowUnauthenticated": "false",
        "Dpkg::Use-Pty": "false", "Acquire::Retries": "0",
        "Acquire::http::Timeout": "25", "Acquire::https::Timeout": "25",
    }.items():
        apt_pkg.config.set(key, value)
    with system_lock("Rust linker setup", PREPARATION_DEADLINE):
        require_preparation_time()
        hooks = qualify_hooks()
        cache = apt.Cache(apt.progress.base.OpProgress())
        if request["action"] == "observe":
            verify_installed(request["plan"], cache)
            return {}
        plan = resolve(cache, dpkg_status(), hooks)
        require_preparation_time()
        if request["action"] == "inspect":
            return plan
        if request["action"] != "apply" or plan != request["plan"]:
            raise RuntimeError("Ubuntu linker transaction changed after review")
        with tempfile.TemporaryDirectory(prefix="rust-apt-", dir="/var/lib/fluxo") as directory:
            dpkg_handoff(directory, plan, PREPARATION_DEADLINE)
            NATIVE_HANDOFF = os.path.join(directory, "accepted-dpkg")
            try:
                if not cache.commit(BoundedAcquisition(), apt.progress.base.InstallProgress(), allow_unauthenticated=False):
                    raise RuntimeError("APT did not finish the reviewed Rust linker transaction")
            finally:
                NATIVE_STARTED = os.path.lexists(NATIVE_HANDOFF)
            cache.open(apt.progress.base.OpProgress())
            verify_installed(plan, cache)
            verify_consumed_actions(directory, plan)
        return {}


def mark_native_started():
    if not os.path.exists(NATIVE_HANDOFF):
        require_preparation_time()
        with open(NATIVE_HANDOFF, "x", encoding="utf-8") as marker:
            marker.flush()
            os.fsync(marker.fileno())
        parent = os.open(os.path.dirname(NATIVE_HANDOFF), os.O_RDONLY | os.O_DIRECTORY)
        try:
            os.fsync(parent)
        finally:
            os.close(parent)


def execute_dpkg(checked):
    fds = tuple(int(checked[i + 1]) for i, word in enumerate(checked) if word == "--status-fd")
    subprocess.run([DPKG] + checked, check=True, pass_fds=fds)


def action_path(directory, phase, action):
    return os.path.join(directory, phase + "-" + action)


def record_action(directory, phase, action):
    try:
        with open(action_path(directory, phase, action), "xb") as marker:
            os.fchmod(marker.fileno(), 0o600)
            os.fsync(marker.fileno())
    except FileExistsError:
        raise RuntimeError("Ubuntu package or hook action was already admitted") from None
    parent = os.open(directory, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(parent)
    finally:
        os.close(parent)


def admit_actions(directory, actions):
    for action in actions:
        name = action.removeprefix("configure-")
        if name != action and not os.path.isfile(action_path(directory, "done", "unpack-" + name)):
            raise RuntimeError("Ubuntu configure lacks its completed reviewed unpack")
    for action in actions:
        record_action(directory, "begun", action)


def verify_consumed_actions(directory, plan):
    expected = [prefix + item["id"] for item in plan["packages"] for prefix in ("unpack-", "configure-")]
    for path, hook in (("/etc/apt/apt.conf.d/70debconf", "debconf"),
                       ("/etc/apt/apt.conf.d/99needrestart", "--needrestart"),
                       ("/etc/apt/apt.conf.d/99update-notifier", "--notify")):
        if path in plan["hooks"]:
            expected.append(hook)
    if any(not os.path.isfile(action_path(directory, "done", action)) for action in expected):
        raise RuntimeError("Ubuntu package transaction did not acknowledge every reviewed action and hook")


def drain_named_triggers(plan, checked, current=dpkg_status, run=execute_dpkg, directory=None):
    action = checked.index("--triggers-only")
    prefix = checked[:action + 1]
    seen = set()
    for _ in range(128):
        state = current()
        _, pending = check_state(state, plan, True)
        if not pending:
            return
        name = min(pending)
        key = (name, state[name][4])
        if key in seen:
            raise RuntimeError("Ubuntu named triggers did not converge")
        seen.add(key)
        action = "trigger-" + hashlib.sha256(json.dumps(key).encode()).hexdigest()
        if directory is not None:
            admit_actions(directory, [action])
        run(prefix + [name])
        if directory is not None:
            record_action(directory, "done", action)
    raise RuntimeError("Ubuntu named triggers exceeded their reviewed action budget")


def guard_main():
    global PREPARATION_DEADLINE, NATIVE_HANDOFF, CANCEL_FILE
    directory = os.path.dirname(__file__)
    with open(os.path.join(directory, "review.json"), encoding="utf-8") as stream:
        review = json.load(stream)
    plan = review["plan"]
    PREPARATION_DEADLINE = review["deadline"]
    CANCEL_FILE = review.get("cancel_file")
    NATIVE_HANDOFF = os.path.join(directory, "accepted-dpkg")
    archive_record = os.path.join(directory, "archives.json")
    arguments = sys.argv[1:]
    needrestart = "/etc/dpkg/dpkg.cfg.d/needrestart" in plan["hooks"]
    if any(plan["hooks"].get(path) != digest for path, digest in qualify_dpkg_config(needrestart).items()):
        raise RuntimeError("Ubuntu dpkg configuration changed after review")
    if needrestart and any(plan["hooks"].get(path) != digest for path, digest in approved_hook_inputs(NEEDRESTART).items()):
        raise RuntimeError("Ubuntu dpkg status logger changed after review")
    if arguments == ["--verify-actions"]:
        require_preparation_time()
        check_state(dpkg_status(), plan)
        approved = {}

        def retain(archive, package):
            approved[archive] = retain_reviewed_archive(directory, archive, package)

        verify_actions(sys.stdin, plan, retain)
        with open(archive_record, "x", encoding="utf-8") as stream:
            os.fchmod(stream.fileno(), 0o600)
            json.dump(approved, stream)
        if "/etc/apt/apt.conf.d/70debconf" in plan["hooks"]:
            if any(plan["hooks"].get(path) != digest for path, digest in approved_hook_inputs(DEBCONF).items()):
                raise RuntimeError("Ubuntu debconf hook identity changed after review")
            mark_native_started()
            admit_actions(directory, ["debconf"])
            # Keep the stock hook exit contract and its input order. The
            # archives are now root-private and byte-for-byte verified.
            subprocess.run(["/usr/sbin/dpkg-preconfigure", "--apt"],
                           input="".join(path + "\n" for path in approved.values()), text=True, check=False)
            record_action(directory, "done", "debconf")
    elif arguments in (["--print-architecture"], ["--print-foreign-architectures"], ["--version"], ["--assert-multi-arch"]):
        os.execv(DPKG, [DPKG] + arguments)
    elif arguments in (["--needrestart"], ["--notify"]):
        if os.path.exists(NATIVE_HANDOFF):
            hook = NEEDRESTART if arguments == ["--needrestart"] else UPDATE_NOTIFIER
            if any(plan["hooks"].get(path) != digest for path, digest in approved_hook_inputs(hook).items()):
                raise RuntimeError("Ubuntu post-install hook changed after review")
            admit_actions(directory, arguments)
            subprocess.run(["/bin/sh", "-c", hook], check=True)
            record_action(directory, "done", arguments[0])
    else:
        with open(archive_record, encoding="utf-8") as stream:
            archives = json.load(stream)
        actions = []
        checked = qualified_dpkg(plan, arguments, dpkg_status(), archives, actions)
        if checked:
            mark_native_started()
            admit_actions(directory, actions)
            if "--triggers-only" in checked:
                drain_named_triggers(plan, checked, directory=directory)
            else:
                execute_dpkg(checked)
                check_state(dpkg_status(), plan, True)
            for action in actions:
                record_action(directory, "done", action)


if __name__ == "__main__":
    try:
        if sys.argv[0] == "-c":
            print(MARKER + json.dumps({"plan": run(json.load(sys.stdin))}), flush=True)
        else:
            guard_main()
    except Exception as error:
        if sys.argv[0] == "-c":
            print(MARKER + json.dumps({"error": str(error), "before_handoff": not NATIVE_STARTED}), flush=True)
        else:
            print("Unreviewed Rust linker package work was blocked: " + str(error), file=sys.stderr)
        sys.exit(1)
