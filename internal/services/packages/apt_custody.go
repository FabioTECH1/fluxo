package packages

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// APTLifecycle is a shared lifecycle lease that may be handed to APT.
// Closing it drops only this process's reference to the locked description.
type APTLifecycle struct {
	file *os.File
}

func AcquireAPTLifecycle(ctx context.Context) (*APTLifecycle, error) {
	f, err := acquireFile(ctx, LifecycleLockPath, true)
	if err != nil {
		return nil, err
	}
	return &APTLifecycle{file: f}, nil
}

func (l *APTLifecycle) Close() { _ = l.file.Close() }

// APTLease serializes the fixed apt-get calls of one admitted package
// operation. A nil lifecycle leaves lifecycle ownership with the outer
// caller. Callers that need both leases must acquire lifecycle first.
type APTLease struct {
	mu        sync.Mutex
	file      *os.File
	lifecycle *APTLifecycle
	path      string
	unsettled error
}

func AcquireAPT(ctx context.Context, lifecycle *APTLifecycle) (*APTLease, error) {
	f, err := acquireFile(ctx, LockPath, false)
	if err != nil {
		return nil, err
	}
	lease := &APTLease{file: f, lifecycle: lifecycle, path: LockPath}
	witness, err := lease.witness()
	if err != nil {
		lease.Close()
		return nil, err
	}
	_ = witness.Close()
	if err := ctx.Err(); err != nil {
		lease.Close()
		return nil, err
	}
	return lease, nil
}

func (l *APTLease) Close() { _ = l.file.Close() }

func (l *APTLease) Run(ctx context.Context, budget time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	return l.run(ctx, "/usr/bin/apt-get", nil, args...)
}

// RunAPTCommand owns package custody for one apt-get command. The caller
// supplies the admission and result deadline and retains its existing
// lifecycle ownership. A started command and its retained children drain
// before this call returns, even if the context expires.
func RunAPTCommand(ctx context.Context, executable string, env []string, args ...string) (string, error) {
	if executable != "apt-get" && executable != "/usr/bin/apt-get" {
		return "", errors.New("package command must be apt-get")
	}
	lease, err := AcquireAPT(ctx, nil)
	if err != nil {
		return "", err
	}
	defer lease.Close()
	out, err := lease.run(ctx, executable, env, args...)
	if err != nil {
		return "", err
	}
	return out, nil
}

func (l *APTLease) run(ctx context.Context, executable string, env []string, args ...string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.unsettled != nil {
		return "", l.unsettled
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	witness, err := l.witness()
	if err != nil {
		return "", err
	}
	files := []*os.File{l.file, witness}
	if l.lifecycle != nil {
		files = append(files, l.lifecycle.file)
	}
	keep := make([]string, 0, 2*len(files))
	for i := range files {
		keep = append(keep, "-o", "APT::Keep-Fds::="+strconv.Itoa(3+i))
	}
	// Once started, let the package operation settle naturally. A deadline
	// prevents later work and reports an error without interrupting dpkg.
	cmd := exec.Command(executable, append(keep, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	cmd.ExtraFiles = files
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr aptOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := ctx.Err(); err != nil {
		_ = witness.Close()
		return "", err
	}
	err = cmd.Start()
	_ = witness.Close()
	if err != nil {
		return "", fmt.Errorf("start apt-get: %w", err)
	}
	err = cmd.Wait()
	if drainErr := l.waitForDescendants(); drainErr != nil {
		l.unsettled = fmt.Errorf("APT descendants could not be confirmed settled: %w", drainErr)
		return "", errors.Join(err, l.unsettled)
	}
	if failure := errors.Join(err, ctx.Err()); failure != nil {
		return stdout.text(), fmt.Errorf("apt-get: %w\nStderr: %s\nStdout: %s", failure, stderr.text(), stdout.text())
	}
	return stdout.text(), nil
}

// The FLOCK lease blocks competing coordinators. This byte-range lock is on
// a separate open file description so the owner can detect child references
// even while it still holds the package flock across an update/install pair.
const aptWitnessByte = 8192

func aptWitnessLock() unix.Flock_t {
	return unix.Flock_t{Type: unix.F_WRLCK, Start: aptWitnessByte, Len: 1}
}

func (l *APTLease) witness() (*os.File, error) {
	f, err := os.OpenFile(l.path, os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	var current, held unix.Stat_t
	if err := errors.Join(unix.Fstat(int(l.file.Fd()), &held), unix.Fstat(int(f.Fd()), &current)); err != nil {
		_ = f.Close()
		return nil, err
	}
	if current.Dev != held.Dev || current.Ino != held.Ino {
		_ = f.Close()
		return nil, errors.New("APT lease inode changed")
	}
	marker := aptWitnessLock()
	if err := unix.FcntlFlock(f.Fd(), unix.F_OFD_SETLK, &marker); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("APT command custody could not be reserved: %w", err)
	}
	return f, nil
}

func (l *APTLease) waitForDescendants() error {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		marker := aptWitnessLock()
		if err := unix.FcntlFlock(l.file.Fd(), unix.F_OFD_GETLK, &marker); err != nil {
			return err
		}
		if marker.Type == unix.F_UNLCK {
			return nil
		}
		if marker.Type != unix.F_WRLCK || marker.Pid != -1 || marker.Start != aptWitnessByte || marker.Len != 1 {
			return errors.New("APT command custody marker changed")
		}
		<-tick.C
	}
}

type aptOutput struct {
	b         bytes.Buffer
	truncated bool
}

func (o *aptOutput) Write(p []byte) (int, error) {
	n := len(p)
	const cap = 64 << 10
	if n > cap {
		p = p[n-cap:]
		o.b.Reset()
		o.truncated = true
	}
	if extra := o.b.Len() + len(p) - cap; extra > 0 {
		o.b.Next(extra)
		o.truncated = true
	}
	_, _ = o.b.Write(p)
	return n, nil
}

func (o *aptOutput) text() string {
	if o.truncated {
		return "[Earlier APT output omitted]\n" + o.b.String()
	}
	return o.b.String()
}
