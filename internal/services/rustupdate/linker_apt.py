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
    process = subprocess.Popen([QUERY, "-W", "-f=" + fields], stdout=subprocess.PIPE, text=True)
    entries = {}
    with process.stdout:
        for line in process.stdout:
            name, arch, version, state, error, provides, pending, awaited = line.rstrip("\n").split("\t")
            key = package_id(name, arch)
            if key in entries or len(entries) >= 100000:
                raise RuntimeError("Cannot verify the native package inventory")
            entries[key] = (version, state, error, provides, pending, awaited)
    if process.wait():
        raise RuntimeError("Could not read native dpkg state")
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


def resolve(cache, state):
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
    result = []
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
        origins = [origin for origin in candidate.origins if origin.archive != "now"]
        if (not origins or any(not origin.trusted or origin.origin not in {"Ubuntu", "UbuntuESM", "UbuntuESMApps"}
                               or origin.archive.split("-")[0] not in RELEASE for origin in origins)
                or not re.fullmatch(r"[a-f0-9]{64}", digest) or not 0 < candidate.size <= 256 * 1024**2):
            raise RuntimeError("Rust linker setup requires a verified Ubuntu package archive")
        result.append(dict(id=key, version=candidate.version, sha256=digest, size=candidate.size))
    result.sort(key=lambda entry: entry["id"])
    if sum(entry["size"] for entry in result) > 512 * 1024**2:
        raise RuntimeError("Rust linker package download exceeds its size limit")
    triggers = {key: values[0] for key, values in state.items()
                if key.split(":")[0] in TRIGGER_PACKAGES and values[1] == "installed"}
    return dict(packages=result, triggers=triggers, protected=protected_now)


def archive_identity(path, destination=None):
    if not os.path.isabs(path) or not path.endswith(".deb"):
        raise RuntimeError("APT returned an unexpected archive name")
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as stream:
        info = os.fstat(stream.fileno())
        owners = {0} if destination is None else {0, pwd.getpwnam("_apt").pw_uid}
        if (not stat.S_ISREG(info.st_mode) or not 0 < info.st_size <= 256 * 1024**2
                or info.st_uid not in owners or info.st_mode & 0o7022):
            raise RuntimeError("APT returned an unsafe linker archive")
        digest = hashlib.sha256()
        for piece in iter(lambda: stream.read(1 << 18), b""):
            require_preparation_time()
            digest.update(piece)
            if destination is not None:
                destination.write(piece)
        after = os.fstat(stream.fileno())
        named = os.stat(path, follow_symlinks=False)
        identity = lambda st: (st.st_dev, st.st_ino, st.st_mode, st.st_uid, st.st_size, st.st_mtime_ns, st.st_ctime_ns)
        if identity(info) != identity(after) or identity(info) != identity(named):
            raise RuntimeError("APT archive changed while inspected")
        return digest.hexdigest(), info.st_size


def verify_archive(path, package):
    if archive_identity(path) != (package["sha256"], package["size"]):
        raise RuntimeError("APT archive differs from the reviewed Ubuntu package")


def retain_reviewed_archive(directory, path, package):
    if os.path.dirname(path) != "/var/cache/apt/archives":
        raise RuntimeError("APT did not provide a native Ubuntu archive-cache file")
    target = os.path.join(directory, package["sha256"] + ".deb")
    with open(target, "xb") as retained:
        os.fchmod(retained.fileno(), 0o600)
        if archive_identity(path, retained) != (package["sha256"], package["size"]):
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
    for index, line in enumerate(stream):
        if index >= 2 * len(packages) or len(line) > 8192:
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


def qualified_dpkg(plan, arguments, state, archives=None):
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
        approved_archives = {(item["sha256"], item["size"]) for item in packages.values()}
        retained = []
        for archive in operands:
            verified = (archives or {}).get(archive)
            if verified is None or archive_identity(verified) not in approved_archives:
                raise RuntimeError("dpkg would unpack an unreviewed archive")
            retained.append(verified)
        return options + ["--no-triggers", action] + retained
    if action == "--configure":
        exact = [resolve_operand(operand, packages) for operand in operands]
        if any(state[item][0] != packages[item]["version"] or state[item][1] not in {"unpacked", "half-configured"}
               for item in exact if item in state) or any(item not in state for item in exact):
            raise RuntimeError("dpkg would configure a package outside its reviewed state")
        return options + ["--no-triggers", action] + operands
    if action == "--triggers-only" and operands == ["--pending"]:
        return [option for option in options if option != "--no-triggers"] + [action, "--pending"] if pending else []
    if action == "--triggers-only" and all(resolve_operand(operand, plan["triggers"]) in pending for operand in operands):
        return [option for option in options if option != "--no-triggers"] + [action] + operands
    raise RuntimeError("dpkg would run an unreviewed action")


def resolve_operand(operand, approved):
    entries = [key for key in approved if operand == key or operand == key.split(":")[0]]
    if len(entries) != 1:
        raise RuntimeError("dpkg would act on an unreviewed package")
    return entries[0]


PREPARATION_DEADLINE = None
NATIVE_HANDOFF = None


def require_preparation_time(now=time.monotonic):
    if PREPARATION_DEADLINE is not None and now() >= PREPARATION_DEADLINE:
        if NATIVE_HANDOFF is None or not os.path.exists(NATIVE_HANDOFF):
            raise RuntimeError("Rust linker preparation or downloads exceeded their deadline")


class BoundedAcquisition(apt.progress.base.AcquireProgress):
    def pulse(self, owner):
        try:
            require_preparation_time()
        except RuntimeError:
            return False
        return super().pulse(owner)


def dpkg_handoff(directory, plan, deadline):
    # The approved plan and launcher exist only within this native locked
    # transaction. These fixed paths never come from project inputs.
    raw = os.path.join(directory, "review.json")
    with open(raw, "x", encoding="utf-8") as stream:
        os.fchmod(stream.fileno(), 0o600)
        json.dump(dict(plan=plan, deadline=deadline), stream)
    guard = os.path.join(directory, "dpkg-guard")
    with open(guard, "x", encoding="utf-8") as stream:
        os.fchmod(stream.fileno(), 0o700)
        stream.write("#!/usr/bin/python3 -I\n" + APT_GUARD_SOURCE)
    hook = guard + " --verify-actions"
    apt_pkg.config.set("DPkg::Pre-Install-Pkgs::", hook)
    # APT looks up the first word of the hook command in Tools::Options.
    apt_pkg.config.set("DPkg::Tools::Options::" + guard + "::Version", "3")
    apt_pkg.config.set("PackageManager::Configure", "all")
    apt_pkg.config.set("DPkg::ConfigurePending", "false")
    apt_pkg.config.set("DPkg::TriggersPending", "true")
    apt_pkg.config.set("DPkg::Install::Recursive", "false")
    apt_pkg.config.set("Dir::Bin::dpkg", guard)


def run(request):
    global PREPARATION_DEADLINE, NATIVE_HANDOFF
    seconds = request["prepare_seconds"]
    if not isinstance(seconds, (int, float)) or not 0 < seconds <= 180:
        raise RuntimeError("Rust linker preparation budget expired")
    PREPARATION_DEADLINE = time.monotonic() + seconds
    apt_pkg.init()
    if (apt_pkg.config.find_file("Dir::State::status") != "/var/lib/dpkg/status"
            or apt_pkg.config.find_dir("Dir::Cache::archives").rstrip("/") != "/var/cache/apt/archives"
            or apt_pkg.config.find("DPkg::Chroot-Directory", "/") != "/"):
        raise RuntimeError("Rust linker setup requires the installed Ubuntu APT and dpkg paths")
    for key, value in {
        "APT::Install-Recommends": "false", "APT::Get::AllowUnauthenticated": "false",
        "Dpkg::Use-Pty": "false", "DPkg::Options::": "--force-confold", "Acquire::Retries": "0",
        "Acquire::http::Timeout": "25", "Acquire::https::Timeout": "25",
    }.items():
        apt_pkg.config.set(key, value)
    with system_lock("Rust linker setup", PREPARATION_DEADLINE):
        require_preparation_time()
        cache = apt.Cache(apt.progress.base.OpProgress())
        plan = resolve(cache, dpkg_status())
        require_preparation_time()
        if request["action"] == "inspect":
            return plan
        if request["action"] != "apply" or plan != request["plan"]:
            raise RuntimeError("Ubuntu linker transaction changed after review")
        with tempfile.TemporaryDirectory(prefix="rust-apt-", dir="/var/lib/fluxo") as directory:
            dpkg_handoff(directory, plan, PREPARATION_DEADLINE)
            NATIVE_HANDOFF = os.path.join(directory, "accepted-dpkg")
            if not cache.commit(BoundedAcquisition(), apt.progress.base.InstallProgress(), allow_unauthenticated=False):
                raise RuntimeError("APT did not finish the reviewed Rust linker transaction")
            check_state(dpkg_status(), plan)
            cache.open(apt.progress.base.OpProgress())
            if cache.broken_count or cache.dpkg_journal_dirty:
                raise RuntimeError("Ubuntu package state requires review after Rust linker setup")
            for entry in plan["packages"]:
                lookup = entry["id"].removesuffix(":all")
                package = cache[lookup]
                if (not package.is_installed or package.installed.version != entry["version"]
                        or package_id(package.shortname, package.installed.architecture) != entry["id"]):
                    raise RuntimeError("A reviewed Rust linker package did not finish configuring")
        return {}


def guard_main():
    global PREPARATION_DEADLINE, NATIVE_HANDOFF
    directory = os.path.dirname(__file__)
    with open(os.path.join(directory, "review.json"), encoding="utf-8") as stream:
        review = json.load(stream)
    plan = review["plan"]
    PREPARATION_DEADLINE = review["deadline"]
    NATIVE_HANDOFF = os.path.join(directory, "accepted-dpkg")
    archive_record = os.path.join(directory, "archives.json")
    arguments = sys.argv[1:]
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
    elif arguments in (["--print-architecture"], ["--print-foreign-architectures"], ["--version"], ["--assert-multi-arch"]):
        os.execv(DPKG, [DPKG] + arguments)
    else:
        with open(archive_record, encoding="utf-8") as stream:
            archives = json.load(stream)
        checked = qualified_dpkg(plan, arguments, dpkg_status(), archives)
        if checked:
            require_preparation_time()
            if not os.path.exists(NATIVE_HANDOFF):
                with open(NATIVE_HANDOFF, "x", encoding="utf-8"):
                    pass
            os.execv(DPKG, [DPKG] + checked)


if __name__ == "__main__":
    try:
        if sys.argv[0] == "-c":
            print(MARKER + json.dumps({"plan": run(json.load(sys.stdin))}), flush=True)
        else:
            guard_main()
    except Exception as error:
        if sys.argv[0] == "-c":
            print(MARKER + json.dumps({"error": str(error)}), flush=True)
        else:
            print("Unreviewed Rust linker package work was blocked: " + str(error), file=sys.stderr)
        sys.exit(1)
