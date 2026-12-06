import apt_pkg
import contextlib
import time


@contextlib.contextmanager
def system_lock(work="scoped PHP maintenance", deadline=None):
    limit = time.monotonic() + 120
    deadline = limit if deadline is None else min(deadline, limit)
    while True:
        try:
            apt_pkg.pkgsystem_lock()
            break
        except SystemError as error:
            # RunMaintenance fixes LC_ALL=C.UTF-8. libapt refuses this lock
            # for an interrupted dpkg journal too; waiting cannot repair it.
            if "dpkg was interrupted" in str(error):
                raise RuntimeError(f"The interrupted package journal requires operator repair before {work}") from error
            if time.monotonic() >= deadline:
                raise RuntimeError("Package manager is busy; retry after its current operation finishes")
            time.sleep(1)
    try:
        yield
    finally:
        apt_pkg.pkgsystem_unlock()
