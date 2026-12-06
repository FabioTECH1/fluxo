package packages

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestAPTLeaseDrainsInheritedNativeCustodyAfterCancellation(t *testing.T) {
	dir := t.TempDir()
	packagePath := filepath.Join(dir, "packages")
	lifecyclePath := filepath.Join(dir, "lifecycle")
	pack, err := acquireFile(t.Context(), packagePath, false)
	if err != nil {
		t.Fatal(err)
	}
	life, err := acquireFile(t.Context(), lifecyclePath, true)
	if err != nil {
		pack.Close()
		t.Fatal(err)
	}
	lifecycle := &APTLifecycle{file: life}
	defer lifecycle.Close()
	lease := &APTLease{file: pack, lifecycle: lifecycle, path: packagePath}
	defer lease.Close()

	// A direct APT process returns, but a detached child keeps the exact
	// descriptors that APT::Keep-Fds transfers through the native fork.
	apt := filepath.Join(dir, "apt")
	ready := filepath.Join(dir, "ready")
	release := filepath.Join(dir, "release")
	finished := filepath.Join(dir, "finished")
	const fake = `#!/usr/bin/python3
import os, subprocess, sys
assert sys.argv[1:7] == ["-o", "APT::Keep-Fds::=3", "-o", "APT::Keep-Fds::=4", "-o", "APT::Keep-Fds::=5"]
if sys.argv[7] == "descendant":
    os._exit(61)
child = """
import os, sys, time
from pathlib import Path
ready, release, finished = map(Path, sys.argv[1:])
for fd in (3, 4, 5):
    os.fstat(fd)
ready.touch()
deadline = time.monotonic() + 6
while not release.exists() and time.monotonic() < deadline:
    time.sleep(.01)
finished.touch()
"""
subprocess.Popen([sys.executable, "-c", child] + sys.argv[8:], pass_fds=(3,4,5),
                 start_new_session=True, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
`
	if err := os.WriteFile(apt, []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}
	cleanup := func() {
		_ = os.WriteFile(release, nil, 0600)
	}
	defer cleanup()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	first := make(chan error, 1)
	go func() {
		_, err := lease.run(ctx, apt, nil, "update", ready, release, finished)
		first <- err
	}()
	waitAPTTestFile(t, ready)
	cancel()
	assertAPTTestFlock(t, packagePath, false)
	assertAPTTestFlock(t, lifecyclePath, false)
	second := make(chan error, 1)
	go func() {
		_, err := lease.run(ctx, apt, nil, "descendant")
		second <- err
	}()
	select {
	case err := <-first:
		t.Fatalf("cancellation reported while child still had custody: %v", err)
	case err := <-second:
		t.Fatalf("second call returned ahead of the surviving child: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	cleanup()
	waitAPTTestFile(t, finished)
	for _, result := range []chan error{first, second} {
		select {
		case err := <-result:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected cancellation after custody settled: %v", err)
			}
		case <-time.After(4 * time.Second):
			t.Fatal("APT custody did not settle")
		}
	}
	lease.Close()
	lifecycle.Close()
	assertAPTTestFlock(t, packagePath, true)
	assertAPTTestFlock(t, lifecyclePath, true)
}

func TestAPTLeaseBoundsOutputAndRejectsLateStart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "packages")
	file, err := acquireFile(t.Context(), path, false)
	if err != nil {
		t.Fatal(err)
	}
	lease := &APTLease{file: file, path: path}
	defer lease.Close()
	apt := filepath.Join(dir, "apt")
	const fake = `#!/usr/bin/python3
import sys
assert sys.argv[1:3] == ["-o","APT::Keep-Fds::=3"]
assert sys.argv[3:5] == ["-o","APT::Keep-Fds::=4"]
sys.stdout.write("x" * 200000 + "retained-failure-detail\n")
`
	if err := os.WriteFile(apt, []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if out, err := lease.run(ctx, apt, nil, "update"); err != nil ||
		len(out) > 65<<10 || !strings.HasPrefix(out, "[Earlier APT output omitted]") || !strings.HasSuffix(out, "retained-failure-detail\n") {
		t.Fatalf("output bound failed: bytes=%d, err=%v", len(out), err)
	}
	expired, stop := context.WithTimeout(t.Context(), 0)
	defer stop()
	if _, err := lease.run(expired, filepath.Join(dir, "invalid-executable"), nil, "install"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired call attempted spawn: %v", err)
	}
}

func assertAPTTestFlock(t *testing.T, path string, wantIdle bool) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if (wantIdle && err != nil) || (!wantIdle && !errors.Is(err, unix.EWOULDBLOCK)) {
		t.Fatalf("independent flock %s, expected idle=%t, got %v", path, wantIdle, err)
	}
}

func waitAPTTestFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("waiting for fixture %s", path)
}
