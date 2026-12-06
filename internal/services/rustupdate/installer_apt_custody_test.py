"""Run the shipped installer APT wrapper with inert child commands."""
import fcntl
import ctypes
import ctypes.util
import os
import pathlib
import subprocess
import sys
import tempfile
import time
import types
import unittest

adapter = {"__name__": "fixture"}
exec(sys.argv.pop(), adapter)
actual_run = subprocess.run
actual_fstat = os.fstat


class InstallerCustody(unittest.TestCase):
    def test_fresh_phase_is_rechecked_inside_the_package_lease(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            adapter.update(PACKAGE_LOCK=root / "packages", RUST_WORKER=root / "domain", RUST_HOLD=root / "hold",
                           RUST_UNIT_FILES=())
            candidate = "/usr/local/bin/.fluxo-install.a123Z9"
            native = []
            phase = (0, b"provision\n")

            def fstat(fd):
                st = actual_fstat(fd)
                return types.SimpleNamespace(st_mode=st.st_mode, st_nlink=st.st_nlink, st_uid=0)

            def inert(argv, **options):
                with open(root / "packages", "rb+") as competitor, self.assertRaises(BlockingIOError):
                    fcntl.flock(competitor, fcntl.LOCK_EX | fcntl.LOCK_NB)
                if argv == [candidate, "rust-toolchain", "phase"]:
                    self.assertEqual(options["env"]["FLUXO_DATA_DIR"], "/var/lib/fluxo")
                    self.assertEqual(options["timeout"], 20)
                    return types.SimpleNamespace(returncode=phase[0], stdout=phase[1])
                native.append(argv)
                return types.SimpleNamespace(returncode=0)

            adapter["subprocess"].run = inert
            adapter["os"].fstat = fstat
            try:
                for flags in (["--download-only"], ["--no-download"], []):
                    args = ["--fresh-rust-candidate", candidate] + flags + ["install", "gcc"]
                    for phase in ((0, b"verify\n"), (1, b""), (0, b"unexpected\n")):
                        with self.assertRaisesRegex(RuntimeError, "changed before package admission"):
                            adapter["run_apt"](args)
                    self.assertFalse(native)
                phase = (0, b"provision\n")
                self.assertEqual(adapter["run_apt"](args), 0)
                self.assertEqual(len(native), 1)
                self.assertEqual(native[0][-2:], ["install", "gcc"])
                with self.assertRaisesRegex(RuntimeError, "invalid staged Rust installer candidate"):
                    adapter["run_apt"](["--fresh-rust-candidate", "/usr/local/bin/fluxo", "install", "gcc"])
                self.assertEqual(len(native), 1)
            finally:
                adapter["subprocess"].run = actual_run
                adapter["os"].fstat = actual_fstat

    def test_real_flock_spans_child_and_keeps_exit_status(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            adapter.update(PACKAGE_LOCK=root / "packages", RUST_WORKER=root / "domain", RUST_HOLD=root / "hold")
            observed = []
            # Supply the expected owner in this unprivileged fixture only.
            def fstat(fd):
                st = actual_fstat(fd)
                return types.SimpleNamespace(st_mode=st.st_mode, st_nlink=st.st_nlink, st_uid=0)

            def inert(argv, check, pass_fds):
                observed.append(argv)
                self.assertEqual(argv[:3], ["/usr/bin/apt-get", "-o", "APT::Keep-Fds::=" + str(pass_fds[0])])
                return actual_run([sys.executable, "-I", "-c", """
import fcntl, sys
with open(sys.argv[1], "rb+") as lock:
    try:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        sys.exit(35)
sys.exit(78)
""", str(root / "packages")], check=check, pass_fds=pass_fds)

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

    def test_owner_death_and_libapt_execfork_keep_the_open_file_description(self):
        # Use the host's libapt fork primitive with an inert executable. No
        # apt-get, resolver, native locks, acquisition or dpkg is invoked.
        soname = ctypes.util.find_library("apt-pkg")
        if not soname:
            self.skipTest("local libapt is unavailable")
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            self.assertEqual(ctypes.CDLL(None, use_errno=True).prctl(36, 1, 0, 0, 0), 0) # child subreaper
            owner, apt, grandchild = 0, 0, 0
            try:
                owner = os.fork()
                if owner == 0:
                    try:
                        adapter.update(PACKAGE_LOCK=root / "packages", RUST_WORKER=root / "domain", RUST_HOLD=root / "hold",
                                       RUST_UNIT_FILES=())
                        def owner_info(fd):
                            st = actual_fstat(fd)
                            return types.SimpleNamespace(st_mode=st.st_mode, st_nlink=st.st_nlink, st_uid=0)

                        def inert(argv, check, pass_fds):
                            return actual_run([sys.executable, "-I", "-c", """
import apt_pkg, ctypes, os, pathlib, sys, time
directory = pathlib.Path(sys.argv[1])
fd = int(sys.argv[2])
key, value = sys.argv[3].split("=", 1)
apt_pkg.init_config()
apt_pkg.config.set(key, value)
fork = ctypes.CDLL(sys.argv[4])._Z8ExecForkv
fork.restype = ctypes.c_int
child = fork()
if child == 0:
    os.execv(sys.executable, [sys.executable, "-I", "-c", '''
import os, pathlib, sys, time
os.fstat(int(sys.argv[2]))
directory = pathlib.Path(sys.argv[1])
(directory / "grandchild").write_text(str(os.getpid()))
for _ in range(500):
    if (directory / "exit").exists():
        sys.exit(0)
    time.sleep(.01)
sys.exit(27)
''', str(directory), str(fd)])
(directory / "apt").write_text(str(os.getpid()))
sys.exit(os.waitstatus_to_exitcode(os.waitpid(child, 0)[1]))
""", str(root), str(pass_fds[0]), argv[2], soname], pass_fds=pass_fds, check=check)

                        adapter["subprocess"].run = inert
                        adapter["os"].fstat = owner_info
                        os._exit(adapter["run_apt"](["install", "inert"]))
                    except BaseException:
                        os._exit(91)
                deadline = time.monotonic() + 4
                while not all((root / phase).exists() and (root / phase).stat().st_size for phase in ("apt", "grandchild")):
                    self.assertLess(time.monotonic(), deadline, "inert libapt ExecFork did not retain the descriptor")
                    time.sleep(.01)
                apt, grandchild = (int((root / phase).read_text()) for phase in ("apt", "grandchild"))
                os.kill(owner, 9)
                os.waitpid(owner, 0)
                owner = 0
                with open(root / "packages", "rb+") as competing:
                    with self.assertRaises(BlockingIOError):
                        fcntl.flock(competing, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    # The inherited description also survives in the native
                    # fork/exec branch, even after the inert apt parent dies.
                    os.kill(apt, 9)
                    os.waitpid(apt, 0)
                    apt = 0
                    with self.assertRaises(BlockingIOError):
                        fcntl.flock(competing, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    (root / "exit").touch()
                    self.assertEqual(os.waitstatus_to_exitcode(os.waitpid(grandchild, 0)[1]), 0)
                    grandchild = 0
                    fcntl.flock(competing, fcntl.LOCK_EX | fcntl.LOCK_NB)
            finally:
                for pid in (owner, apt, grandchild):
                    if pid:
                        try:
                            os.kill(pid, 9)
                            os.waitpid(pid, 0)
                        except ProcessLookupError:
                            pass
                ctypes.CDLL(None).prctl(36, 0, 0, 0, 0)


unittest.main()
