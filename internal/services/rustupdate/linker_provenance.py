"""Local Ubuntu archive proof for the exact reviewed package records."""
import datetime
import email.utils
import selectors

UBUNTU_SIGNER = "F6ECB3762474EDA9D21B7022871920D1991BC93C"
UBUNTU_KEYRING = "/usr/share/keyrings/ubuntu-archive-keyring.gpg"
APT_LISTS = "/var/lib/apt/lists"
MAX_INDEX = 192 * 1024**2


def file_stamp(info):
    return (info.st_dev, info.st_ino, info.st_mode, info.st_uid, info.st_nlink,
            info.st_size, info.st_mtime_ns, info.st_ctime_ns)


def protected_regular(path, limit):
    info = os.stat(path, follow_symlinks=False)
    if (not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_nlink != 1
            or info.st_mode & 0o7022 or not 0 < info.st_size <= limit):
        raise RuntimeError("Unsafe Ubuntu package evidence: " + path)
    return info


def protected_bytes(path, limit):
    before = protected_regular(path, limit)
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as source:
        if file_stamp(before) != file_stamp(os.fstat(source.fileno())):
            raise RuntimeError("Ubuntu package evidence was replaced")
        data = source.read(limit + 1)
        if len(data) != before.st_size or file_stamp(before) != file_stamp(os.fstat(source.fileno())):
            raise RuntimeError("Ubuntu package evidence changed while inspected")
    if file_stamp(before) != file_stamp(protected_regular(path, limit)):
        raise RuntimeError("Ubuntu package evidence was replaced")
    return data


def verified_release(path, suite, codename):
    signed = protected_bytes(path, 2 * 1024**2)
    before = protected_regular(UBUNTU_KEYRING, 64 * 1024)
    result = subprocess.run(["/usr/bin/gpgv", "--status-fd", "2", "--keyring", UBUNTU_KEYRING,
                             "--output", "-"], input=signed, capture_output=True, timeout=8)
    if file_stamp(before) != file_stamp(protected_regular(UBUNTU_KEYRING, 64 * 1024)):
        raise RuntimeError("Ubuntu archive trust key changed while inspected")
    status = [line.split() for line in result.stderr.decode("utf-8", "replace").splitlines()
              if line.startswith("[GNUPG:] ")]
    rejected = {"BADSIG", "EXPSIG", "EXPKEYSIG", "REVKEYSIG", "ERRSIG", "KEYEXPIRED", "SIGEXPIRED"}
    valid = [line for line in status if line[1] == "VALIDSIG"]
    if (result.returncode or any(line[1] in rejected for line in status)
            or len(valid) != 1 or len(valid[0]) != 12 or valid[0][2] != UBUNTU_SIGNER
            or valid[0][-1] != UBUNTU_SIGNER or valid[0][9] not in {"8", "9", "10"}):
        raise RuntimeError("Rust linker setup requires the approved Ubuntu archive signer")
    release = apt_pkg.TagSection(result.stdout.decode("utf-8") + "\n")
    if (release.get("Origin") != "Ubuntu" or release.get("Label") != "Ubuntu"
            or release.get("Codename") != codename or release.get("Suite") != suite):
        raise RuntimeError("Signed Ubuntu archive pocket does not match the selected index")
    now = datetime.datetime.now(datetime.timezone.utc)
    date = email.utils.parsedate_to_datetime(release["Date"])
    if (date > now + datetime.timedelta(minutes=10)
            or (suite != codename and date < now - datetime.timedelta(days=30))
            or (release.get("Valid-Until") and email.utils.parsedate_to_datetime(release["Valid-Until"]) <= now)):
        raise RuntimeError("Signed Ubuntu package indexes need refreshing")
    return release, hashlib.sha256(signed).hexdigest()


def index_chunks(path):
    # apt stores its original, uncompressed Packages digest in InRelease,
    # even on hosts which retain local APT lists in an LZ4 cache.
    if path.endswith("_Packages"):
        with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as source:
            for chunk in iter(lambda: source.read(1 << 18), b""):
                require_preparation_time()
                yield chunk
        return
    with subprocess.Popen(["/usr/lib/apt/apt-helper", "cat-file", path], stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL) as helper:
        try:
            with selectors.DefaultSelector() as selector:
                selector.register(helper.stdout, selectors.EVENT_READ)
                while True:
                    require_preparation_time()
                    if not selector.select(0.25):
                        continue
                    chunk = os.read(helper.stdout.fileno(), 1 << 18)
                    if not chunk:
                        break
                    yield chunk
            if helper.wait(timeout=2):
                raise RuntimeError("Could not read the Ubuntu Packages index")
        finally:
            if helper.poll() is None:
                helper.kill()
                helper.wait()


def index_records(path, reviewed_size, reviewed_hash, expected):
    before = protected_regular(path, MAX_INDEX)
    sha = hashlib.sha256()
    total = 0
    pending = b""
    found = set()
    for chunk in index_chunks(path):
        total += len(chunk)
        if total > reviewed_size:
            raise RuntimeError("Ubuntu index exceeded its signed byte size")
        sha.update(chunk)
        sections = (pending + chunk).split(b"\n\n")
        pending = sections.pop()
        if len(pending) > 1 << 18:
            raise RuntimeError("Ubuntu Packages record exceeds its size limit")
        for section in sections:
            package = section.split(b"\n", 1)[0]
            if not package.startswith(b"Package: ") or package[9:] not in expected:
                continue
            record = apt_pkg.TagSection(section.decode("utf-8") + "\n\n")
            key = (record.get("Package", ""), record.get("Architecture", ""), record.get("Version", ""))
            if key not in expected.get(key[0].encode("ascii"), {}):
                continue
            if key in found or (record.get("SHA256"), record.get("Size"), record.get("Filename")) != expected[key[0].encode("ascii")][key]:
                raise RuntimeError("Selected Ubuntu package record differs from its signed index")
            found.add(key)
    want = {key for group in expected.values() for key in group}
    if (pending.strip() or total != reviewed_size or sha.hexdigest() != reviewed_hash or found != want
            or file_stamp(before) != file_stamp(protected_regular(path, MAX_INDEX))):
        raise RuntimeError("Ubuntu Packages index does not match its signed release")


def ubuntu_host_series():
    raw = protected_bytes("/usr/lib/os-release", 16 << 10).decode("utf-8")
    fields = {}
    for line in raw.splitlines():
        key, equals, value = line.partition("=")
        if equals and key in {"ID", "VERSION_CODENAME"}:
            if key in fields:
                raise RuntimeError("Ubuntu host profile has duplicate identity fields")
            fields[key] = value.strip('"')
    codename = fields.get("VERSION_CODENAME")
    if fields.get("ID") != "ubuntu" or codename not in RELEASE:
        raise RuntimeError("Rust linker setup requires an activated, supported Ubuntu host series")
    return codename


def ubuntu_sources(candidates, host_series):
    indexes = {}
    releases = {}
    for candidate, record in candidates:
        key = (record["Package"], candidate.architecture, candidate.version)
        files = [f for f, _ in candidate._cand.file_list if f.archive != "now"]
        if not files:
            raise RuntimeError("Selected linker package has no Ubuntu archive index")
        for source in files:
            suite = source.archive
            codename = suite.split("-")[0]
            arch, component = source.architecture, source.component
            suffix = "_" + component + "_binary-" + arch + "_Packages"
            filename = source.filename
            for compression in (".lz4", ".gz", ".xz"):
                filename = filename.removesuffix(compression)
            prefix = filename.removesuffix(suffix)
            if (codename != host_series or suite not in {codename, codename + "-updates", codename + "-security"}
                    or source.origin != "Ubuntu" or source.label != "Ubuntu" or source.codename != codename
                    or source.index_type != "Debian Package Index" or arch not in {"amd64", "arm64"}
                    or component not in {"main", "universe", "restricted", "multiverse"}
                    or os.path.dirname(filename) != APT_LISTS or prefix == filename
                    or not re.fullmatch(r"[A-Za-z0-9.%_-]+_dists_" + suite, os.path.basename(prefix))):
                raise RuntimeError("Rust linker setup requires a supported Ubuntu archive pocket")
            release_path = prefix + "_InRelease"
            if release_path not in releases:
                releases[release_path] = verified_release(release_path, suite, codename)
            release, release_hash = releases[release_path]
            index_name = component + "/binary-" + arch + "/Packages"
            matching = [line.split() for line in release.get("SHA256", "").splitlines()
                        if line.strip().endswith(" " + index_name)]
            if len(matching) != 1 or len(matching[0]) != 3:
                raise RuntimeError("Ubuntu release does not sign the selected Packages index")
            sha, length, name = matching[0]
            if (name != index_name or not re.fullmatch("[a-f0-9]{64}", sha) or not length.isdecimal()
                    or not 0 < int(length) <= MAX_INDEX):
                raise RuntimeError("Invalid signed Ubuntu Packages length or digest")
            evidence = (sha, int(length), release_hash)
            before, selected = indexes.setdefault(filename, (evidence, {}))
            if before != evidence or len(indexes) > 16:
                raise RuntimeError("Ubuntu archive index review exceeded its contract")
            selected.setdefault(key[0].encode("ascii"), {})[key] = (record["SHA256"], record["Size"], record["Filename"])
    receipts = {}
    for filename, ((sha, length, release), selected) in sorted(indexes.items()):
        paths = [path for path in (filename, filename + ".lz4", filename + ".gz", filename + ".xz") if os.path.lexists(path)]
        if len(paths) != 1:
            raise RuntimeError("Ubuntu Packages index cache path is absent or ambiguous")
        index_records(paths[0], length, sha, selected)
        receipts[filename] = UBUNTU_SIGNER + ":" + release + ":" + sha
    return receipts
