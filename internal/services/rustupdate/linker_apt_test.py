"""Inert guard fixtures. No native package commands run."""
import io
import sys
import unittest

adapter = {"__name__": "fixture"}
exec(sys.argv.pop(), adapter)
packages = [{"id": "gcc:amd64", "version": "4:13.2.0", "sha256": "ab" * 32, "size": 1}]
plan = {
    "packages": packages,
    "protected": {"cron:amd64": ["1", "installed", "cron-daemon"]},
    "triggers": {"man-db:amd64": "1"},
}
installed = {"cron:amd64": ("1", "installed", "ok", "cron-daemon", "", "")}
archive = "gcc - - none < 4:13.2.0 amd64 none /tmp/gcc.deb\n"
configure = "gcc - - none < 4:13.2.0 amd64 none **CONFIGURE**\n"


class RustLinkerGuard(unittest.TestCase):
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
                         ["--triggers-only", "--pending"])
        expected["cron:amd64"] = ("1", "triggers-pending", "ok", "cron-daemon", "file", "")
        with self.assertRaises(RuntimeError):
            adapter["qualified_dpkg"](plan, ["--triggers-only", "--pending"], expected)

    def test_real_unpack_uses_only_the_private_authenticated_archive(self):
        source, retained = "/var/cache/apt/archives/gcc.deb", "/private/hash.deb"
        original = adapter["archive_identity"]
        adapter["archive_identity"] = lambda path: (packages[0]["sha256"], packages[0]["size"]) if path == retained else ("unexpected", 0)
        try:
            self.assertEqual(adapter["qualified_dpkg"](plan,
                ["--status-fd", "3", "--unpack", "--auto-deconfigure", source], installed, {source: retained}),
                ["--status-fd", "3", "--no-triggers", "--unpack", retained])
            with self.assertRaises(RuntimeError):
                adapter["qualified_dpkg"](plan, ["--unpack", source + ".other"], installed, {source: retained})
        finally:
            adapter["archive_identity"] = original


unittest.main()
