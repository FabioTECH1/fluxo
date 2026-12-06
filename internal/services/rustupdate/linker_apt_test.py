"""Inert guard fixtures. No native package commands run."""
import io
import os
import sys
import tempfile
import types
import unittest

adapter = {"__name__": "fixture"}
exec(sys.argv.pop(), adapter)
packages = [{"id": "gcc:amd64", "version": "4:13.2.0", "sha256": "ab" * 32, "size": 1}]
plan = {
    "packages": packages,
    "protected": {"cron:amd64": ["1", "installed", "cron-daemon"]},
    "triggers": {"man-db:amd64": "1"},
    "hooks": {},
}
installed = {"cron:amd64": ("1", "installed", "ok", "cron-daemon", "", "")}
archive = "gcc - - none < 4:13.2.0 amd64 none /tmp/gcc.deb\n"
configure = "gcc - - none < 4:13.2.0 amd64 none **CONFIGURE**\n"


class RustLinkerGuard(unittest.TestCase):
    def test_native_policy_refuses_before_lock_or_resolver(self):
        class ReachedLock(Exception):
            pass

        def tripwire(*_):
            raise ReachedLock()

        pkg = adapter["apt_pkg"]
        original_config, original_init = pkg.config, pkg.init
        original_lock = adapter["system_lock"]
        cases = (
            (None, None),
            ("Debug::NoLocking", "true"),
            ("Dir::Bin::Methods", "/unqualified/methods"),
            ("Dir::Bin::Solvers", "/unqualified/solvers"),
            ("Dir::Bin::Planners", "/unqualified/planners"),
            ("Dir::Bin::Solvers::", "/unqualified/solvers"),
            ("Dir::Bin::Planners::", "/unqualified/planners"),
            ("APT::Solver", "unqualified"),
            ("APT::Planner", "unqualified"),
            ("Acquire::http::Proxy-Auto-Detect", "/unqualified/proxy"),
            ("Acquire::https::ProxyAutoDetect", "/unqualified/proxy"),
        )
        try:
            pkg.init = lambda: None
            adapter["system_lock"] = tripwire
            for key, value in cases:
                with self.subTest(key=key or "ordinary profile"):
                    config = pkg.Configuration()
                    config.set("Dir::State::status", "/var/lib/dpkg/status")
                    config.set("Dir::Cache::archives", "/var/cache/apt/archives")
                    if key:
                        config.set(key, value)
                    pkg.config = config
                    expected = RuntimeError if key else ReachedLock
                    with self.assertRaises(expected):
                        adapter["run"]({"prepare_seconds": 1, "action": "inspect"})
            stock = pkg.Configuration()
            for key, path in (("Dir::Bin::Solvers::", "/usr/lib/apt/solvers/"), ("Dir::Bin::Planners::", "/usr/lib/apt/planners/")):
                stock.set(key, path)
            adapter["qualify_native_execution"](stock)
        finally:
            pkg.config, pkg.init = original_config, original_init
            adapter["system_lock"] = original_lock

    def test_linker_profile_binds_selected_ubuntu_series(self):
        original = adapter["protected_bytes"]
        try:
            adapter["protected_bytes"] = lambda *_: b'NAME="Ubuntu"\nID=ubuntu\nVERSION_CODENAME=jammy\n'
            self.assertEqual(adapter["ubuntu_host_series"](), "jammy")
            source = types.SimpleNamespace(archive="noble-updates", architecture="amd64", component="main",
                                           filename="/var/lib/apt/lists/archive.ubuntu.com_ubuntu_dists_noble-updates_main_binary-amd64_Packages",
                                           origin="Ubuntu", label="Ubuntu", codename="noble", index_type="Debian Package Index")
            candidate = types.SimpleNamespace(architecture="amd64", version="1", _cand=types.SimpleNamespace(file_list=[(source, 0)]))
            with self.assertRaisesRegex(RuntimeError, "supported Ubuntu archive pocket"):
                adapter["ubuntu_sources"]([(candidate, {"Package": "gcc"})], adapter["ubuntu_host_series"]())
            adapter["protected_bytes"] = lambda *_: b'ID=debian\nVERSION_CODENAME=jammy\n'
            with self.assertRaisesRegex(RuntimeError, "supported Ubuntu host series"):
                adapter["ubuntu_host_series"]()
        finally:
            adapter["protected_bytes"] = original

    def test_expired_acquisition_stops_before_dpkg(self):
        adapter["PREPARATION_DEADLINE"] = adapter["time"].monotonic() - 1
        try:
            self.assertFalse(adapter["BoundedAcquisition"]().pulse(None))
            with self.assertRaises(RuntimeError):
                adapter["require_preparation_time"]()
        finally:
            adapter["PREPARATION_DEADLINE"] = None

    def test_exact_action_set(self):
        def review(actions):
            return adapter["verify_actions"](io.StringIO("VERSION 3\nAPT::Example=x\n\n" + actions), plan,
                                             lambda path, item: self.assertEqual((path, item), ("/tmp/gcc.deb", packages[0])))
        review(archive + configure)
        for bad in (
            "php8.4-fpm 1 amd64 none = 1 amd64 none **CONFIGURE**\n",
            "cron 1 amd64 none = 1 amd64 none **CONFIGURE**\n",
            "gcc - - none < 4:13.2.1 amd64 none **CONFIGURE**\n",
            "gcc - - none < 4:13.2.0 arm64 none **CONFIGURE**\n",
            configure,
        ):
            with self.subTest(bad=bad), self.assertRaises(RuntimeError):
                review(archive + configure + bad)
        with self.assertRaises(RuntimeError):
            review(archive)
        class BoundedLines(io.StringIO):
            def readline(self, size=-1):
                self.assert_bounded(size)
                return super().readline(size)

            def assert_bounded(self, size):
                if not 0 < size <= 65536:
                    raise AssertionError("unbounded APT protocol read")

            def __iter__(self):
                raise AssertionError("unbounded line iteration")

        malformed = BoundedLines("VERSION 3\n\n" + "x" * (1 << 20))
        with self.assertRaisesRegex(RuntimeError, "action list"):
            adapter["verify_actions"](malformed, plan)

    def test_no_dirty_preflight_or_pending_configure(self):
        d = dict(installed, **{"gcc:amd64": ("4:13.2.0", "unpacked", "ok", "", "", "")})
        with self.assertRaises(RuntimeError):
            adapter["check_state"](d, plan)
        self.assertEqual(adapter["qualified_dpkg"](plan, ["--configure", "gcc"], d), ["--no-triggers", "--configure", "gcc"])
        for operands in (["--pending"], ["php8.4-fpm"], ["cron"], ["unknown"]):
            with self.assertRaises(RuntimeError):
                adapter["qualified_dpkg"](plan, ["--configure"] + operands, d)
        for name, provided in (("php8.4-fpm", ""), ("cron", ""), ("exotic-provider", "cron-daemon")):
            dirty = dict(installed, **{name + ":amd64": ("1", "unpacked", "ok", provided, "", "")})
            with self.assertRaises(RuntimeError):
                adapter["check_state"](dirty, plan, True)

    def test_only_reviewed_triggers(self):
        expected = dict(installed, **{"man-db:amd64": ("1", "triggers-pending", "ok", "", "file", "")})
        self.assertEqual(adapter["qualified_dpkg"](plan, ["--triggers-only", "--pending"], expected),
                         ["--no-triggers", "--triggers-only", "man-db:amd64"])
        expected["cron:amd64"] = ("1", "triggers-pending", "ok", "cron-daemon", "file", "")
        with self.assertRaises(RuntimeError):
            adapter["qualified_dpkg"](plan, ["--triggers-only", "--pending"], expected)

    def test_real_unpack_uses_only_the_private_authenticated_archive(self):
        source, retained = "/var/cache/apt/archives/gcc.deb", "/private/" + packages[0]["sha256"] + ".deb"
        original = adapter["archive_identity"]
        adapter["archive_identity"] = lambda path, size: (packages[0]["sha256"], size) if path == retained else ("unexpected", 0)
        try:
            self.assertEqual(adapter["qualified_dpkg"](plan,
                ["--status-fd", "3", "--unpack", "--auto-deconfigure", source], installed, {source: retained}),
                ["--status-fd", "3", "--no-triggers", "--unpack", retained])
            with self.assertRaises(RuntimeError):
                adapter["qualified_dpkg"](plan, ["--unpack", source + ".other"], installed, {source: retained})
            with self.assertRaisesRegex(RuntimeError, "repeat an unpack"):
                adapter["qualified_dpkg"](plan, ["--unpack", source, source], installed, {source: retained})
            unpacked = dict(installed, **{"gcc:amd64": ("4:13.2.0", "unpacked", "ok", "", "", "")})
            with self.assertRaisesRegex(RuntimeError, "repeat an unpack"):
                adapter["qualified_dpkg"](plan, ["--unpack", source], unpacked, {source: retained})
            half = dict(installed, **{"gcc:amd64": ("4:13.2.0", "half-configured", "ok", "", "", "")})
            with self.assertRaisesRegex(RuntimeError, "configure"):
                adapter["qualified_dpkg"](plan, ["--configure", "gcc"], half)
        finally:
            adapter["archive_identity"] = original

    def test_outcome_requires_all_reviewed_actions_and_post_hook(self):
        with tempfile.TemporaryDirectory() as directory:
            candidate = dict(plan, hooks={"/etc/apt/apt.conf.d/99needrestart": "expected"})
            actions = ["unpack-gcc:amd64", "configure-gcc:amd64", "--needrestart"]
            with self.assertRaisesRegex(RuntimeError, "lacks"):
                adapter["admit_actions"](directory, [actions[1]])
            for action in actions[:2]:
                adapter["admit_actions"](directory, [action])
                with self.assertRaisesRegex(RuntimeError, "already admitted"):
                    adapter["admit_actions"](directory, [action])
                adapter["record_action"](directory, "done", action)
            with self.assertRaisesRegex(RuntimeError, "acknowledge"):
                adapter["verify_consumed_actions"](directory, candidate)
            adapter["admit_actions"](directory, [actions[2]])
            with self.assertRaisesRegex(RuntimeError, "acknowledge"):
                adapter["verify_consumed_actions"](directory, candidate)
            adapter["record_action"](directory, "done", actions[2])
            adapter["verify_consumed_actions"](directory, candidate)

    def test_read_only_dpkg_state_capture_refuses_noisy_or_cancelled_process(self):
        original_popen = adapter["subprocess"].Popen
        try:
            def inert(*_args, **kwargs):
                return original_popen([sys.executable, "-I", "-c", "import sys; sys.stdout.write('x' * (10 << 20))"], **kwargs)
            adapter["subprocess"].Popen = inert
            with self.assertRaisesRegex(RuntimeError, "size limit"):
                adapter["dpkg_status"]()
            adapter["PREPARATION_DEADLINE"] = adapter["time"].monotonic() - 1
            with self.assertRaisesRegex(RuntimeError, "deadline"):
                adapter["dpkg_status"]()
        finally:
            adapter["PREPARATION_DEADLINE"] = None
            adapter["subprocess"].Popen = original_popen

    def test_hook_contract_refuses_unknown_and_preserves_one_guarded_stock_hook(self):
        config = adapter["apt_pkg"].Configuration()
        config.set("DPkg::Pre-Install-Pkgs::", adapter["DEBCONF"])
        observed = adapter["qualify_hooks"](config, lambda hook: {"hook": hook}, lambda _: {})
        self.assertEqual(observed, {"hook": adapter["DEBCONF"]})
        for key in ("DPkg::Pre-Invoke::", "DPkg::Post-Invoke::", "DPkg::Pre-Install-Pkgs::"):
            with self.subTest(key=key):
                unknown = adapter["apt_pkg"].Configuration()
                unknown.set(key, "/unrecognized --hook")
                with self.assertRaises(RuntimeError):
                    adapter["qualify_hooks"](unknown, lambda hook: self.fail("unknown hook reached executable qualification"))
        pkg = adapter["apt_pkg"]
        old = pkg.config
        pkg.config = config
        adapter["APT_GUARD_SOURCE"] = "# inert fixture"
        try:
            with tempfile.TemporaryDirectory() as path:
                adapter["dpkg_handoff"](path, plan, 100)
                self.assertEqual(config.value_list("DPkg::Pre-Install-Pkgs"), [path + "/dpkg-guard --verify-actions"])
                self.assertNotIn(adapter["DEBCONF"], config.value_list("DPkg::Pre-Install-Pkgs"))
        finally:
            pkg.config = old

    def test_named_trigger_cascade_rechecks_state_after_every_handler(self):
        pending = dict(installed, **{"man-db:amd64": ("1", "triggers-pending", "ok", "", "file", "")})
        unexpected = dict(installed, **{"other:amd64": ("1", "triggers-pending", "ok", "", "second", "")})
        approved = ["--no-triggers", "--triggers-only", "man-db:amd64"]
        states = iter((pending, unexpected))
        ran = []
        with self.assertRaises(RuntimeError):
            adapter["drain_named_triggers"](plan, approved, states.__next__, ran.append)
        self.assertEqual(ran, [approved])
        states = iter((pending, installed))
        adapter["drain_named_triggers"](plan, approved, states.__next__, ran.append)
        self.assertEqual(ran, [approved, approved])

    def test_archive_copy_checks_reviewed_length_growth_and_cancellation(self):
        with tempfile.TemporaryDirectory() as path:
            archive = os.path.join(path, "archive.deb")
            with open(archive, "wb") as f:
                f.write(b"a")
            os.chmod(archive, 0o600)
            original = adapter["os"].fstat
            before = os.stat(archive)
            def grow(fd):
                with open(archive, "ab") as f:
                    f.write(b"b" * (1 << 20))
                return before
            adapter["os"].fstat = grow
            original_uid = adapter["pwd"].getpwnam
            adapter["pwd"].getpwnam = lambda _, uid=before.st_uid: type("Owner", (), {"pw_uid": uid})
            try:
                with self.assertRaisesRegex(RuntimeError, "reviewed length"):
                    adapter["archive_identity"](archive, 1, io.BytesIO())
            finally:
                adapter["os"].fstat = original
                adapter["pwd"].getpwnam = original_uid
            adapter["CANCEL_FILE"] = archive
            try:
                with self.assertRaisesRegex(RuntimeError, "cancelled"):
                    adapter["require_preparation_time"]()
            finally:
                adapter["CANCEL_FILE"] = None


unittest.main()
