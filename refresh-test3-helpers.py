#!/usr/bin/env python3
"""One-off repair for the three unconfirmed tasks on the AMD64 test.3 VPS."""

import argparse
import base64
import contextlib
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import tempfile
import time
import uuid

IMAGE = "53d7b165a2f35c650aef938e373a883ec0ce867a46c6b3a3a2e5977dd327ce90"
VERSION = "0.4.64-test.3"
JOBS = {1: "package-cleanup", 2: "certificate-renewal", 3: "composer-update"}
PANEL = Path("/usr/local/bin/fluxo")
DATA = Path("/var/lib/fluxo")
TASKS = Path("/var/lib/fluxo-system-tasks")
CORE = TASKS / "state.json"
CRONS = Path("/etc/cron.d")
GROUP = "/system.slice/cronie.service"
PROC_GROUP = Path("/sys/fs/cgroup" + GROUP)


def need(ok, message):
    if not ok:
        raise ValueError(message)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def uuid_value(value):
    result = uuid.UUID(value)
    need(str(result) == value, "Expected a canonical operation identifier")
    return result


def secure_dir(path):
    for ancestor in [path, *path.parents]:
        st = ancestor.lstat()
        need(stat.S_ISDIR(st.st_mode) and st.st_uid == os.geteuid()
             and not st.st_mode & 0o022, f"Unsafe directory {ancestor}")


def secure_file(st, path):
    need(stat.S_ISREG(st.st_mode) and st.st_uid == os.geteuid()
         and st.st_nlink == 1 and not st.st_mode & 0o022, f"Unsafe file {path}")


def read_bytes(path, limit=8 << 20):
    secure_dir(path.parent)
    flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK
    with os.fdopen(os.open(path, flags), "rb") as src:
        st = os.fstat(src.fileno())
        secure_file(st, path)
        raw = src.read(limit + 1)
        current = path.lstat()
        need(len(raw) == st.st_size <= limit and os.path.samestat(st, current)
             and (st.st_mode, st.st_uid, st.st_size, st.st_mtime_ns, st.st_ctime_ns)
             == (current.st_mode, current.st_uid, current.st_size, current.st_mtime_ns, current.st_ctime_ns),
             f"Unexpected size or changed file {path}")
        return raw


def read_json(path):
    return json.loads(read_bytes(path))


def cmd(*args):
    return subprocess.check_output(
        args, text=True, timeout=25, stderr=subprocess.STDOUT,
        env={"PATH": "/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL": "C",
             "FLUXO_ENV": "prod", "FLUXO_DATA_DIR": str(DATA)},
    ).strip()


@contextlib.contextmanager
def hold(paths):
    with contextlib.ExitStack() as files:
        deadline = time.monotonic() + 20
        for path, native in paths:
            fd = os.open(path, os.O_RDWR | os.O_NOFOLLOW | os.O_NONBLOCK)
            files.callback(os.close, fd)
            st = os.fstat(fd)
            secure_file(st, path)
            lock = fcntl.lockf if native else fcntl.flock
            while True:
                try:
                    lock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    break
                except BlockingIOError:
                    need(time.monotonic() < deadline, f"Busy lock {path}. Retry later.")
                    time.sleep(0.1)
            need(os.path.samestat(st, path.lstat()), f"Replaced lock {path}")
        yield


def fsync_dir(path):
    fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def write(path, raw, mode, *, create=False, distinct_mtime=False):
    secure_dir(path.parent)
    old_mtime = int(path.lstat().st_mtime) if distinct_mtime else None
    fd, name = tempfile.mkstemp(prefix=".fluxo-test3-", dir=path.parent)
    try:
        with os.fdopen(fd, "wb") as f:
            f.write(raw)
            f.flush()
            os.fchmod(f.fileno(), mode)
            if old_mtime is not None and int(os.fstat(f.fileno()).st_mtime) == old_mtime:
                os.utime(f.fileno(), (old_mtime + 1, old_mtime + 1))
            os.fsync(f.fileno())
        if create:
            need(not os.path.lexists(path), f"New file appeared at {path}")
        os.replace(name, path)
        fsync_dir(path.parent)
    finally:
        Path(name).unlink(missing_ok=True)


def trigger(job, row):
    identity = str(uuid_value(row["identity"]))
    nonce = str(uuid_value(row["nonce"]))
    expression = row["contract"]["expression"]
    need(isinstance(expression, str) and expression and
         not any(c in expression for c in "\0\r\n"), "Unexpected saved cron expression")
    helper = row["helper"]
    return (
        f"# Fluxo Cron ID: {job}\n"
        f"{expression} root {helper} system-task-dispatch {job} {identity}"
        f" >> /var/log/fluxo/cron-{job}.log 2>&1\n"
        f"* * * * * root {helper} system-task-receipt {job} {nonce}\n"
    ).encode()


def archived_targets():
    intent = read_json(DATA / "execution-installer.json")
    operation = uuid_value(intent["operation_id"])
    need(intent["version"] == VERSION and intent["image_sha256"] == IMAGE
         and intent["phase"] == "committed" and intent["task_transition"] == "backend-renewal",
         "This repair needs the exact committed test.3 backend renewal")
    floor = read_json(DATA / "execution-readers.json")
    need(floor["phase"] == "committed"
         and all(floor[k] == intent[k] for k in ("installation_id", "plan_sha256"))
         and floor["activation_id"] == str(operation) and floor["binary_sha256"] == IMAGE,
         "The committed floor differs from the installer operation")
    need(read_json(DATA / "scheduler-installer.json")["phase"] == "complete",
         "The separate Scheduler installer still needs attention")
    need(not read_json(DATA.parent / "fluxo-scheduler/loader-epochs.json").get("pending"),
         "A separate Scheduler publication is in progress")
    archive = DATA / "execution-activations" / str(operation)
    raw = read_bytes(archive / "plan.json", 128 << 20)
    need(sha(raw) == intent["plan_sha256"], "Activation plan checksum differs")
    plan = json.loads(raw)
    need(plan["id"] == str(operation) and plan["binary_sha256"] == IMAGE
         and plan["version"] == VERSION and plan["installation_id"] == intent["installation_id"]
         and plan["kind"] == "installer-task-backend-renewal" and plan["format"] == 4,
         "Unexpected activation plan")
    crons = {job: CRONS / f"fluxo-cron-{job}" for job in JOBS}
    expected = {CORE, *crons.values()}
    need(len(plan["files"]) == len(expected), "The activation has other targets")
    targets = {}
    for index, file in enumerate(plan["files"]):
        path = Path(file["path"])
        need(path in expected and path not in targets
             and file["mode"] == (0o600 if path == CORE else 0o644)
             and not any(file.get(k) for k in ("executing_image", "create_directory",
                                              "coordination_gate", "creation_fence")),
             "The activation has a different file transition")
        before = read_bytes(archive / f"before-{index}")
        need(sha(before) == file["before_sha256"], "Retained predecessor checksum differs")
        targets[path] = base64.b64decode(file["data"], validate=True)
    return operation, targets, crons


def replacement(operation, original, job, helper):
    return {**original, "helper": helper,
            "nonce": str(uuid.uuid5(operation, f"test3-helper-replacement-{job}")),
            "refresh_from": {"helper": original["helper"], "nonce": original["nonce"]}}


def repair(image, observed, apply):
    operation, targets, crons = archived_targets()
    archive_core = json.loads(targets[CORE])
    raw_core = read_bytes(CORE)
    live = json.loads(raw_core)
    need(archive_core["schema"] == live["schema"] == 3, "Unexpected journal schema")
    for unit, inv in live["invocations"].items():
        valid = re.fullmatch(r"fluxo-system-task-([0-9a-f-]{36})\.service", unit)
        need(valid and inv["unit"] == unit
             and inv["status"] in {"completed", "blocked", "interrupted"},
             "An invocation is still active or needs reconciliation")
        uuid_value(valid[1])
        group = Path("/sys/fs/cgroup/system.slice") / unit
        if group.exists():
            need((group / "pids.current").read_text().strip() == "0",
                 f"Wait for {unit} to drain")

    helper = TASKS / "helpers" / IMAGE
    changes = {}
    new_core = False
    original_files = {}
    for job, kind in JOBS.items():
        row = archive_core["entries"][str(job)]
        backend = row["backend"]
        need(row["contract"]["kind"] == kind and row["contract"]["id"] == job
             and row["database"] == str(DATA / "fluxo.db")
             and row["enabled"] is True and row["published"] is True and row["received"] is False,
             f"Job {job} is outside the documented test.3 failure")
        need(backend["backend"] == "cronie-noble-1" and backend["group"] == GROUP
             and row["boot"] == backend["boot"] == observed["boot"]
             and backend["pid"] == observed["pid"] and backend["start"] == observed["start_ticks"]
             and backend["group_inode"] == observed["cgroup_inode"],
             f"Job {job} belongs to a different Cronie process or boot")
        old = Path(row["helper"])
        need(old.parent == helper.parent and old != helper
             and re.fullmatch(r"[a-f0-9]{64}", old.name), "Unexpected retained helper path")
        need(sha(read_bytes(old, 128 << 20)) == old.name
             and cmd(str(old), "--version") == "fluxo version 0.4.46-bridge.8",
             "Retained helper differs from the reported bridge.8 image")

        path = crons[job]
        existing = read_bytes(path)
        original_files[path] = existing
        need(targets[path] == trigger(job, row), "Archived trigger differs from the registration")
        new_row = replacement(operation, row, job, str(helper))
        new_trigger = trigger(job, new_row)
        actual = live["entries"][str(job)]
        if actual == row:
            need(existing in (targets[path], new_trigger), f"Unexpected live contents at {path}")
            live["entries"][str(job)] = new_row
            new_core = True
        else:
            need(actual in (new_row, {**new_row, "received": True}) and existing == new_trigger,
                 f"Job {job} changed beyond this one-off repair")
        if existing != new_trigger:
            changes[path] = new_trigger

    already_published = helper.exists()
    if already_published:
        need(sha(read_bytes(helper, 128 << 20)) == IMAGE and stat.S_IMODE(helper.lstat().st_mode) == 0o700,
             "Existing new helper differs")
    if not apply:
        print(f"Preflight passed. {len(changes)} trigger(s) need the test.3 helper.")
        return

    recheck_host(observed)
    evidence = DATA / f"test3-helper-repair-{operation}"
    try:
        evidence.mkdir(mode=0o700)
        fsync_dir(DATA)
    except FileExistsError:
        secure_dir(evidence)
        need(stat.S_IMODE(evidence.lstat().st_mode) == 0o700, "Unsafe repair evidence directory")
    live_backup = evidence / "state-at-repair.json"
    if not live_backup.exists():
        write(live_backup, raw_core, 0o600, create=True)
    for path, content in {CORE: targets[CORE], **{p: targets[p] for p in original_files}}.items():
        saved = evidence / path.name
        if saved.exists():
            need(read_bytes(saved) == content, f"Unexpected repair backup {saved}")
        else:
            write(saved, content, 0o600, create=True)
    if not already_published:
        write(helper, image, 0o700, create=True)
    recheck_host(observed)
    for path, content in changes.items():
        need(read_bytes(path) == original_files[path], f"Changed trigger {path}")
        write(path, content, 0o644, distinct_mtime=True)
    if new_core:
        need(read_bytes(CORE) == raw_core, "Task state changed while preparing repair")
        write(CORE, (json.dumps(live, separators=(",", ":")) + "\n").encode(), 0o600)
    print(f"Helper repair completed. Original state and triggers are in {evidence}.")
    print("Cronie must confirm the new receipts before the test.3 installer can finish.")


def recheck_host(observed):
    pid = observed["pid"]
    boot = Path("/proc/sys/kernel/random/boot_id").read_text().strip()
    start = Path(f"/proc/{pid}/stat").read_text().rsplit(") ", 1)[1].split()[19]
    need(boot == observed["boot"] and start == observed["start_ticks"]
         and PROC_GROUP.stat().st_ino == observed["cgroup_inode"]
         and (PROC_GROUP / "pids.current").read_text().strip() == "1",
         "Cronie changed or has live jobs. Retry after it drains.")


def main(apply):
    need(os.geteuid() == 0 and os.uname().machine == "x86_64", "Run as root on the AMD64 test VPS")
    image = read_bytes(PANEL, 128 << 20)
    need(sha(image) == IMAGE, "The installed panel is not the signed test.3 AMD64 image")
    native_locks = [(Path(f"/var/lib/dpkg/{p}"), True) for p in ("lock-frontend", "lock")]
    admission = [(Path(f"/run/lock/{p}"), False) for p in ("fluxo-php-lifecycle.lock", "fluxo-packages.lock")]
    journals = [(Path(f"/var/lib/{p}"), False) for p in (
        "fluxo-scheduler.init.lock", "fluxo-scheduler/gate.lock", "fluxo-system-tasks.lock")]
    with hold(admission + native_locks):
        need(sha(read_bytes(PANEL, 128 << 20)) == IMAGE, "Installed image changed")
        diagnostic = json.loads(cmd(str(PANEL), "scheduler-diagnostics"))
        backend = diagnostic["status"]["backend"]
        observed = diagnostic["current_host"]
        need(backend["unit"] == "cronie.service" and backend["qualification"] == "qualified"
             and observed["consistency"] == "consistent"
             and observed["service"]["ControlGroup"] == GROUP,
             "The test.3 image could not qualify the current Cronie process")
        recheck_host(observed)
        with hold(journals):
            repair(image, observed, apply)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--apply", action="store_true", help="Apply the one-off repair after checking")
    args = parser.parse_args()
    if not __debug__:
        raise SystemExit("Run Python without optimization")
    try:
        main(args.apply)
    except (ValueError, KeyError, TypeError, IndexError, OSError, subprocess.SubprocessError) as error:
        raise SystemExit(f"Stopped: {error}") from None
