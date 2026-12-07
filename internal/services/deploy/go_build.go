package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"fluxo/internal/services/laravelrust"
	"fluxo/internal/services/packages"
)

const (
	mib                 = 1024 * 1024
	goBuildReserve      = 512 * mib
	goBuildMinimum      = 640 * mib
	goBuildMaximum      = 1536 * mib
	goBuildPressure     = 256 * mib
	goBuildDeadline     = 15 * time.Minute
	goBuildScope        = packages.GoBuildScope
	goBuildControlGroup = packages.GoBuildControlGroup
	goBuildCgroup       = "/sys/fs/cgroup" + goBuildControlGroup
	goBuildNodeOptions  = "NODE_OPTIONS=--max-old-space-size=384"
)

type goBuildBudget struct {
	maxBytes  int64
	highBytes int64
	rust      bool
}

// This does not bound the native parts of Vite or the build group. The
// kernel-enforced scope remains authoritative even with explicit Node options.
func goBuildEnvironment(env []string) []string {
	env = append(env, "GOMEMLIMIT=512MiB")
	for _, entry := range env {
		if strings.HasPrefix(entry, "NODE_OPTIONS=") {
			return env
		}
	}
	return append(env, goBuildNodeOptions)
}

func newGoBuildBudget(available int64) (goBuildBudget, error) {
	if available < goBuildReserve+goBuildMinimum {
		return goBuildBudget{}, fmt.Errorf("building Go requires at least %d MiB available to run without taking memory reserved for hosted applications (%d MiB available)", (goBuildReserve+goBuildMinimum)/mib, available/mib)
	}
	// Align to MiB so that cgroup readback is exact on every supported page size.
	maxBytes := min(available-goBuildReserve, goBuildMaximum) / mib * mib
	return goBuildBudget{maxBytes: maxBytes}, nil
}

const rustBuildDeadline = laravelrust.BuildTimeout

func newRustBuildBudget(available int64) (goBuildBudget, error) {
	const minimum, ceiling = 1280, 1536
	availableMiB := available / mib
	if availableMiB < minimum {
		return goBuildBudget{}, fmt.Errorf("Rust compilation needs at least %d MiB available to protect running services (%d MiB available)", minimum, availableMiB)
	}
	return goBuildBudget{
		maxBytes:  min(ceiling, availableMiB-128) * mib,
		highBytes: min(ceiling, availableMiB-256) * mib,
		rust:      true,
	}, nil
}

func availableGoBuildMemory() (int64, error) {
	contents, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(contents), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] == "MemAvailable:" && fields[2] == "kB" {
			kib, err := strconv.ParseInt(fields[1], 10, 53)
			if err == nil && kib > 0 {
				return kib * 1024, nil
			}
		}
	}
	return 0, errors.New("MemAvailable is unavailable")
}

func runProtectedGoBuild(ctx context.Context, siteID int, deploymentID int64, script, commands, key string, env map[string]string, broadcaster LogBroadcaster) (string, error) {
	return runProtectedCompiledBuild(ctx, siteID, deploymentID, script, commands, key, env, broadcaster, false)
}

func runProtectedRustBuild(ctx context.Context, siteID int, deploymentID int64, script, commands, key string, env map[string]string, broadcaster LogBroadcaster) (string, error) {
	return runProtectedCompiledBuild(ctx, siteID, deploymentID, script, commands, key, env, broadcaster, true)
}

func runProtectedCompiledBuild(ctx context.Context, siteID int, deploymentID int64, script, commands, key string, env map[string]string, broadcaster LogBroadcaster, rust bool) (string, error) {
	label := "Go"
	budgetFor := newGoBuildBudget
	if rust {
		label, budgetFor = "Rust", newRustBuildBudget
	}
	lockCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	unlock, err := packages.GoBuild(lockCtx)
	if err != nil {
		return "", fmt.Errorf("cannot start %s build while the server build lock is unavailable: %w", label, err)
	}
	defer unlock()
	if err := packages.GoBuildIdle(); err != nil {
		return "", fmt.Errorf("cannot start %s build: %w", label, err)
	}
	available, err := availableGoBuildMemory()
	if err != nil {
		return "", fmt.Errorf("cannot determine available memory for %s build: %w", label, err)
	}
	budget, err := budgetFor(available)
	if err != nil {
		return "", err
	}
	if broadcaster != nil {
		message := fmt.Sprintf("%s build memory limit is %d MiB.", label, budget.maxBytes/mib)
		if rust {
			message += fmt.Sprintf(" Build memory reclaim threshold is %d MiB.", budget.highBytes/mib)
		} else {
			message += " Compiler soft heap target is 512 MiB."
		}
		broadcaster.BroadcastLog(siteID, deploymentID, message+"\n")
	}
	return runDeploymentScript(ctx, siteID, deploymentID, script, commands, key, env, broadcaster, &budget)
}

// Verify the kernel's controls after joining the scope and dropping privileges,
// before executing an editable command or interpreting the application's files.
const verifyGoBuildScope = `
if ! IFS= read -r group </proc/self/cgroup ||
   [ "$group" != "0::$1" ] ||
   ! IFS= read -r max <"/sys/fs/cgroup$1/memory.max" || [ "$max" != "$2" ] ||
   ! IFS= read -r swap <"/sys/fs/cgroup$1/memory.swap.max" || [ "$swap" != 0 ] ||
   ! IFS= read -r oomgroup <"/sys/fs/cgroup$1/memory.oom.group" || [ "$oomgroup" != 1 ]; then
    echo "$0 cannot start because its memory controls could not be verified." >&2
    exit 1
fi
exec /usr/bin/bash "$3"`

const verifyRustBuildHigh = `
if ! IFS= read -r high <"/sys/fs/cgroup$1/memory.high" || [ "$high" != "$4" ]; then
    echo "Rust build cannot start because its reclaim threshold could not be verified." >&2
    exit 1
fi
`

func (budget goBuildBudget) command(script string, credential *syscall.Credential) *exec.Cmd {
	maxBytes := strconv.FormatInt(budget.maxBytes, 10)
	deadline, label := goBuildDeadline, "fluxo-go-build"
	if budget.rust {
		deadline, label = rustBuildDeadline, "Rust build"
	}
	args := []string{"--scope", "--quiet", "--expand-environment=no", "--unit=" + goBuildScope, "--slice=system.slice",
		"--property=BindsTo=fluxo.service", "--property=After=fluxo.service",
		fmt.Sprintf("--property=RuntimeMaxSec=%dmin", deadline/time.Minute), "--property=TimeoutStopSec=5s",
		"--property=MemoryAccounting=yes", "--property=MemoryMax=" + maxBytes,
		"--property=MemorySwapMax=0", "--property=OOMPolicy=kill"}
	verification := verifyGoBuildScope
	var additional []string
	if budget.rust {
		high := strconv.FormatInt(budget.highBytes, 10)
		args = append(args, "--property=MemoryHigh="+high)
		verification = verifyRustBuildHigh + verification
		additional = []string{high}
	}
	args = append(args, "--", "/usr/bin/setpriv", "--reuid="+strconv.FormatUint(uint64(credential.Uid), 10),
		"--regid="+strconv.FormatUint(uint64(credential.Gid), 10), "--init-groups", "--no-new-privs", "--",
		"/bin/sh", "-c", verification, label, goBuildControlGroup, maxBytes, script)
	cmd := exec.Command("/usr/bin/systemd-run", append(args, additional...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 3 * time.Second
	return cmd
}

func waitForGoBuild(ctx context.Context, cmd *exec.Cmd, done <-chan error, rust bool) (err error) {
	label := "Go"
	if rust {
		label = "Rust"
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		result, _ := exec.CommandContext(cleanupCtx, "/usr/bin/systemctl", "show", "--property=Result", "--value", goBuildScope).Output()
		if strings.TrimSpace(string(result)) == "oom-kill" {
			err = fmt.Errorf("%s build exceeded its memory budget and was stopped", label)
			_ = exec.CommandContext(cleanupCtx, "/usr/bin/systemctl", "reset-failed", goBuildScope).Run()
		}
		if _, statErr := os.Stat(goBuildCgroup); !errors.Is(statErr, os.ErrNotExist) {
			cleanupErr := exec.CommandContext(cleanupCtx, "/usr/bin/systemctl", "stop", goBuildScope).Run()
			if _, statErr = os.Stat(goBuildCgroup); !errors.Is(statErr, os.ErrNotExist) {
				err = errors.Join(err, fmt.Errorf("unable to confirm the %s build stopped (%v): %v", label, cleanupErr, statErr))
			}
		}
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	lowSamples := 0
	for {
		select {
		case err = <-done:
			return err
		case <-ctx.Done():
			return stopGoBuild(cmd, done, ctx.Err())
		case <-tick.C:
			available, readErr := availableGoBuildMemory()
			if readErr != nil {
				return stopGoBuild(cmd, done, fmt.Errorf("%s build stopped because server memory could not be checked: %w", label, readErr))
			}
			if available >= goBuildPressure {
				lowSamples = 0
				continue
			}
			lowSamples++
			if lowSamples >= 3 {
				return stopGoBuild(cmd, done, fmt.Errorf("%s build stopped because the server is running low on available memory", label))
			}
		}
	}
}

func stopGoBuild(cmd *exec.Cmd, done <-chan error, reason error) error {
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	<-done
	return reason
}
