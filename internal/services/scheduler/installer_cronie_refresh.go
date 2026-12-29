package scheduler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"fluxo/internal/services/packages"
	"fluxo/internal/syscmd"
)

// RefreshInstallerScheduler is called only by the installer under exclusive
// lifecycle admission after the Scheduler and maintenance invocation checks.
// The original refusal must identify an otherwise qualified stock cron or Cronie
// daemon with replaced PCRE2 or paired libc6 images. Runtime callers cannot restart it.
// The result reports whether a restart was attempted, even if it failed.
func RefreshInstallerScheduler(ctx context.Context, refusal error, beforeRestart func() error, progress io.Writer) (bool, error) {
	stale, ok := refusal.(*staleCronDaemonMapping)
	if !ok || !refreshableInstallerScheduler(stale) {
		return false, refusal
	}
	previousGroup, attempted, err := restartInstallerScheduler(ctx, stale, beforeRestart, progress)
	if err != nil || !attempted {
		return attempted, err
	}
	defer previousGroup.Close()
	// The main-process-only restart can leave an old crond supervisor behind.
	// Let it finish before qualifying the new daemon as the sole provider.
	// The package locks have been released, so earlier jobs can finish normally.
	if err = waitAfterInstallerSchedulerRestart(ctx, previousGroup, progress); err != nil {
		return true, err
	}
	return true, verifyInstallerSchedulerRestart(ctx, stale.host, previousGroup)
}

func refreshableInstallerScheduler(stale *staleCronDaemonMapping) bool {
	if stale == nil || !stale.reviewed || ValidateBackendIdentity(stale.host) != nil {
		return false
	}
	if stale.host.Backend == "cronie-noble-1" {
		return stale.unit == cronieAdapter.unit
	}
	return stale.unit == "cron.service" && (stale.host.Backend == "" || newDistributionBackend(stale.host.Backend))
}

func restartInstallerScheduler(ctx context.Context, stale *staleCronDaemonMapping, beforeRestart func() error, progress io.Writer) (*os.File, bool, error) {
	release, err := packages.Acquire(ctx)
	if err != nil {
		return nil, false, err
	}
	defer release()
	native, err := packages.NativeDPKG(ctx)
	if err != nil {
		return nil, false, err
	}
	defer native()

	host := stale.host
	// Reauthenticate the running provider and the replacement files under both
	// package locks. A concurrent successful refresh needs no service action.
	current, err := RequalifyCronBackend(ctx, host)
	if err == nil {
		return nil, false, ValidateInstallerBackendRenewal(host, current)
	}
	latest, ok := err.(*staleCronDaemonMapping)
	if !ok || *latest != *stale {
		return nil, false, err
	}
	group, err := openCronBackendGroup(host)
	if err != nil {
		return nil, false, err
	}
	restarted := false
	defer func() {
		if !restarted {
			group.Close()
		}
	}()
	n, err := cronGroupTaskCount(group)
	if err != nil {
		return nil, false, err
	}
	if n != 1 {
		return nil, false, diagnostic("waiting_for_legacy_jobs", "Scheduled jobs are still finishing before the scheduler can restart")
	}
	if err = beforeRestart(); err != nil {
		return nil, false, err
	}
	if err = verifyInstallerSchedulerRestartUnit(ctx, stale.unit, host); err != nil {
		return nil, false, err
	}
	if progress != nil {
		fmt.Fprintln(progress, "Restarting the scheduler to load the updated system library...")
	}
	// A job may fork after the idle observation. The verified main-process-only
	// stop leaves that child alive, and the post-restart count still sees it.
	if _, err = syscmd.Run(ctx, 10*time.Second, "/usr/bin/systemctl", "try-restart", stale.unit); err != nil {
		return nil, true, fmt.Errorf("could not restart the scheduler: %w", err)
	}
	restarted = true
	return group, true, nil
}

func waitAfterInstallerSchedulerRestart(ctx context.Context, group *os.File, progress io.Writer) error {
	announced := false
	for {
		n, err := cronGroupTaskCount(group)
		if os.IsNotExist(err) {
			// A removed hierarchy is verified against the replacement below.
			return nil
		}
		if err != nil {
			return err
		}
		if n <= 1 {
			return nil
		}
		if !announced && progress != nil {
			fmt.Fprintln(progress, "Waiting for scheduled jobs started before the scheduler restarted...")
			announced = true
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("earlier scheduled jobs are still running after the scheduler restarted: %w", ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func verifyInstallerSchedulerRestart(ctx context.Context, host legacyHost, previousGroup *os.File) error {
	current, err := RequalifyCronBackend(ctx, host)
	if err != nil {
		return fmt.Errorf("could not verify the restarted scheduler: %w", err)
	}
	if err = ValidateInstallerBackendRenewal(host, current); err != nil {
		return err
	}
	if host.Boot != current.Boot || host.PID == current.PID && host.Start == current.Start {
		return errors.New("could not confirm a new scheduler process")
	}
	// If systemd recreated the cgroup, the retained predecessor must be empty
	// or removed. Linux only removes a cgroup after its live tasks have exited.
	if current.GroupInode != host.GroupInode {
		n, err := cronGroupTaskCount(previousGroup)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil && n != 0 {
			return errors.New("earlier scheduler processes are still running in the previous execution group")
		}
	}
	return VerifyCronBackendEmpty(ctx, current)
}

func verifyInstallerSchedulerRestartUnit(ctx context.Context, unit string, host legacyHost) error {
	// The pinned scheduler unit has no stop hooks and stops just its main
	// process. Also check systemd's live configuration before invoking it.
	const fields = "Id,MainPID,ControlPID,ControlGroup,ActiveState,SubState,KillMode,NeedDaemonReload,DropInPaths,ExecStop,ExecStopPost,SendSIGHUP"
	out, err := syscmd.Run(ctx, 5*time.Second, "/usr/bin/systemctl", "show", "--property="+fields, unit)
	if err != nil {
		return err
	}
	p := properties(out)
	if p["Id"] != unit || p["MainPID"] != strconv.Itoa(host.PID) || p["ControlPID"] != "0" ||
		p["ControlGroup"] != host.controlGroup() || p["ActiveState"] != "active" || p["SubState"] != "running" ||
		p["KillMode"] != "process" || p["NeedDaemonReload"] != "no" || p["DropInPaths"] != "" ||
		p["ExecStop"] != "" || p["ExecStopPost"] != "" || p["SendSIGHUP"] != "no" {
		return errors.New("Could not verify a scheduler restart that preserves running jobs")
	}
	// Both providers suppress @reboot on a restart, using distinct markers.
	marker := "/run/crond.reboot"
	if unit == cronieAdapter.unit {
		marker = "/run/cron.reboot"
	}
	if err = trustedFile(marker); err != nil {
		return errors.New("Could not verify the scheduler's current boot marker")
	}
	start, err := startKey(host.PID)
	if err != nil || start != host.Start {
		return errors.New("The scheduling process changed before restart")
	}
	return ctx.Err()
}
