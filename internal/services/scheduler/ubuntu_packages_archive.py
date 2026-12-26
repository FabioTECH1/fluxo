"""Find exact native package archives in the signed local Ubuntu indexes."""
import hashlib
import json
import os
import re
import stat
import subprocess
import sys
import time

import apt
import apt_pkg

RELEASE = {"jammy", "noble", "resolute"}
DEADLINE = time.monotonic() + 8


def require_preparation_time():
    if time.monotonic() >= DEADLINE:
        raise RuntimeError("Ubuntu archive inspection timed out")


def maintenance_archive_record(selected, series, arch, name, source, version):
    if not selected or selected.version != version or selected.architecture != arch:
        raise RuntimeError("Ubuntu package changed during archive observation: " + name)
    record = selected.record
    bucket = source[:4] if source.startswith("lib") else source[:1]
    filename = f"pool/main/{bucket}/{source}/{name}_{version.split(':')[-1]}_{arch}.deb"
    if (record.get("Package") != name or record.get("Source", name) != source
            or record.get("Version") != version or record.get("Architecture") != arch
            or record.get("Filename") != filename or not re.fullmatch(r"[0-9a-f]{64}", record.get("SHA256", ""))
            or not re.fullmatch(r"[1-9][0-9]{0,8}", record.get("Size", ""))):
        raise RuntimeError("Exact installed archive is unavailable in the Ubuntu indexes: " + name)
    sources = [entry for entry, _ in selected._cand.file_list if entry.archive != "now"]
    if not sources or any(entry.archive not in {series + "-updates", series + "-security"}
                          or entry.component != "main" or entry.architecture != arch for entry in sources):
        raise RuntimeError("Expected an official Ubuntu updates or security archive for " + name)
    return record


def resolve_archives(series, arch, packages):
    if arch not in {"amd64", "arm64"} or ubuntu_host_series() != series or not 1 <= len(packages) <= 13:
        raise RuntimeError("Expected maintenance packages for the installed Ubuntu release")
    require_preparation_time()
    cache = apt.Cache(memonly=True)
    candidates = []
    archives = {}
    for name, expected in packages.items():
        source, version = expected["source"], expected["version"]
        selected = cache[name + ":" + arch].installed
        record = maintenance_archive_record(selected, series, arch, name, source, version)
        candidates.append((selected, record))
        archives[name] = {"sha256": record["SHA256"], "size": int(record["Size"])}
    ubuntu_sources(candidates, series)
    return archives


if __name__ == "__main__":
    try:
        print(json.dumps(resolve_archives(sys.argv[1], sys.argv[2], json.load(sys.stdin))))
    except (RuntimeError, OSError, KeyError, ValueError, subprocess.SubprocessError) as exc:
        print(str(exc), file=sys.stderr)
        sys.exit(1)
