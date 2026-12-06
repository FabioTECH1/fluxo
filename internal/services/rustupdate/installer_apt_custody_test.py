"""Run the shipped installer APT wrapper with inert child commands."""
import fcntl
import os
import pathlib
import subprocess
import sys
import tempfile
import types
import unittest

adapter = {"__name__": "fixture"}
exec(sys.argv.pop(), adapter)
actual_run = subprocess.run
actual_fstat = os.fstat


class InstallerCustody(unittest.TestCase):
    def test_real_flock_spans_child_and_keeps_exit_status(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            adapter.update(PACKAGE_LOCK=root / "packages", RUST_WORKER=root / "domain", RUST_HOLD=root / "hold")
            observed = []
            # Supply the expected owner in this unprivileged fixture only.
            def fstat(fd):
                st = actual_fstat(fd)
                return types.SimpleNamespace(st_mode=st.st_mode, st_nlink=st.st_nlink, st_uid=0)

            def inert(argv, check):
                observed.append(argv)
                return actual_run([sys.executable, "-I", "-c", """
import fcntl, sys
with open(sys.argv[1], "rb+") as lock:
    try:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        sys.exit(35)
sys.exit(78)
""", str(root / "packages")], check=check)

            adapter["subprocess"].run = inert
            adapter["os"].fstat = fstat
            try:
                with open(root / "lifecycle", "wb") as lifecycle:
                    fcntl.flock(lifecycle, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    for args in (["--download-only", "install", "gcc"], ["--no-download", "install", "gcc"]):
                        self.assertEqual(adapter["run_apt"](args), 35)
                        with open(root / "packages", "rb+") as lock:
                            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                self.assertEqual(len(observed), 2)
                for obstruction in ("domain", "hold"):
                    (root / obstruction).touch()
                    with self.assertRaises(RuntimeError):
                        adapter["run_apt"](["update"])
                    (root / obstruction).unlink()
                self.assertEqual(len(observed), 2)
            finally:
                adapter["subprocess"].run = actual_run
                adapter["os"].fstat = actual_fstat


unittest.main()
