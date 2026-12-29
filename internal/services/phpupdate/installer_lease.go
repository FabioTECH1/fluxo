package phpupdate

import (
	"context"
	"database/sql"
	"errors"
	"fluxo/internal/installdiag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"fluxo/internal/services/maintenancetask"
	"fluxo/internal/services/packages"
	"fluxo/internal/services/scheduler"
)

// VerifySchedulerPanel uses the installer's admission and drain contract without
// changing packages, stopping the panel, or resetting any maintenance history.
func VerifySchedulerPanel(ctx context.Context, dataDir string) error {
	if os.Geteuid() != 0 || !filepath.IsAbs(dataDir) {
		return errors.New("Scheduler verification requires root and an absolute Fluxo data directory")
	}
	release, err := packages.Lifecycle(ctx, false)
	if err != nil {
		return err
	}
	defer release()
	if err = CheckInstallerDatabase(ctx, dataDir); err != nil {
		return err
	}
	return scheduler.VerifyPanel(ctx)
}

// HoldInstallerLease closes admission before the installer stops the HTTP
// daemon or snapshots SQLite/cron. A verified root signal releases it after
// successful health checks. A killed helper leaves a durable marker for retry.
func HoldInstallerLease(dataDir string, parentPID int, output io.Writer) error {
	if os.Geteuid() != 0 || !filepath.IsAbs(dataDir) {
		return ErrSupervisor
	}
	if parentPID <= 0 {
		return errors.New("Invalid installer parent")
	}
	parentRaw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", parentPID))
	if err != nil {
		return err
	}
	parentFields := strings.Fields(string(parentRaw)[strings.LastIndex(string(parentRaw), ")")+1:])
	if len(parentFields) < 20 {
		return errors.New("Invalid installer parent identity")
	}
	parentKey := parentFields[19]
	// Read-only inventories and registration can hold shared admission longer
	// than ten seconds. Wait for ownership without interrupting them; retain a
	// fresh admission window AFTER acquisition. The base also retains its
	// bounded brief-cron drainage. A real maintenance generation/barrier still refuses through the existing database checks.
	lockCtx, stopWaiting := context.WithTimeout(context.Background(), 90*time.Second)
	defer stopWaiting()
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-lockCtx.Done():
				return
			case <-tick.C:
				if !sameInstallerParent(parentPID, parentKey) {
					stopWaiting()
					return
				}
			}
		}
	}()
	cronRestartAttempted := false
	release, id, err := retryInstallerLeaseAdmission(lockCtx,
		func() bool { return sameInstallerParent(parentPID, parentKey) },
		func(ctx context.Context) (func(), error) { return packages.Lifecycle(ctx, false) },
		func(ctx context.Context) (string, error) {
			return prepareInstallerLease(ctx, dataDir, parentPID, parentKey, &cronRestartAttempted)
		}, installerAdmissionPending,
		func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
				return nil
			}
		})
	stopWaiting()
	if err != nil {
		return err
	}
	defer release()
	if !sameInstallerParent(parentPID, parentKey) {
		return errors.New("Installer exited after upgrade admission; retry the installer to recover its recorded lease")
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGUSR1)
	defer signal.Stop(signals)
	if _, err = fmt.Fprintln(output, "READY "+id); err != nil {
		return err
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-signals:
			return scheduler.EndUpgrade(context.Background(), id)
		case <-tick.C:
			if !sameInstallerParent(parentPID, parentKey) {
				return errors.New("Installer exited or its identity changed before releasing its lease; retry the installer")
			}
		}
	}
}

// Keep the base's existing 90-second ownership/brief-cron budget, while
// guaranteeing the new short admission window after a long ownership wait.
// Total readiness stays within 100 seconds, below the shell's 120-second bound.
func installerAdmissionBudget(waited time.Duration) time.Duration {
	if waited < 0 {
		waited = 0
	}
	remaining := 90*time.Second - waited
	if remaining < 10*time.Second {
		return 10 * time.Second
	}
	return remaining
}

func installerAdmissionPending(err error) bool {
	return scheduler.InstallerAdmissionPending(err) || maintenancetask.InstallerTaskDrainPending(err)
}

func prepareInstallerLease(ctx context.Context, dataDir string, parentPID int, parentKey string, cronRestartAttempted *bool) (string, error) {
	id, err := prepareInstallerLeaseOnce(ctx, dataDir, parentPID, parentKey, cronRestartAttempted)
	if scheduler.UbuntuPackageEvidencePending(err) {
		if proofErr := scheduler.PrepareUbuntuPackageEvidence(ctx, dataDir); proofErr != nil {
			return "", proofErr
		}
		id, err = prepareInstallerLeaseOnce(ctx, dataDir, parentPID, parentKey, cronRestartAttempted)
	}
	if installerAdmissionPending(err) {
		// Transient cron/launch activity cannot mask a real PHP/Node operation,
		// generation, migration or barrier while the installer waits.
		if maintenanceErr := checkInstallerMaintenanceState(ctx, dataDir); maintenanceErr != nil {
			return "", maintenanceErr
		}
	}
	return id, err
}

func prepareInstallerLeaseOnce(ctx context.Context, dataDir string, parentPID int, parentKey string, cronRestartAttempted *bool) (string, error) {
	if err := scheduler.ReconcileInstallerDomains(ctx); err != nil {
		return "", err
	}
	verifyParent := func() error {
		if !sameInstallerParent(parentPID, parentKey) {
			return errors.New("Installer exited while waiting for earlier cron activity; no upgrade lease was created")
		}
		return nil
	}
	if err := verifyInstallerCronDrain(ctx, verifyParent,
		func() error {
			err := CheckInstallerUpgradeDatabase(ctx, dataDir)
			if err == nil || *cronRestartAttempted || dataDir != "/var/lib/fluxo" {
				return err
			}
			attempted, err := scheduler.RefreshInstallerScheduler(ctx, err, func() error {
				if err := checkInstallerMaintenanceState(ctx, dataDir); err != nil {
					return err
				}
				return verifyParent()
			}, os.Stderr)
			*cronRestartAttempted = attempted
			if err != nil {
				return err
			}
			return CheckInstallerUpgradeDatabase(ctx, dataDir)
		},
		func() error { return checkInstallerMaintenanceState(ctx, dataDir) },
		scheduler.InstallerCronDrainPending, os.Stderr); err != nil {
		return "", err
	}
	if !sameInstallerParent(parentPID, parentKey) {
		return "", errors.New("Installer identity changed before upgrade admission")
	}
	proof, err := scheduler.PanelBeforeStop(ctx)
	if err != nil {
		return "", err
	}
	id, err := scheduler.BeginUpgrade(ctx)
	if err != nil {
		return "", err
	}
	if err = scheduler.SavePanelProof(ctx, proof); err != nil {
		_ = scheduler.EndUpgrade(context.Background(), id)
		return "", err
	}
	return id, nil
}

func sameInstallerParent(pid int, start string) bool {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	end := strings.LastIndex(string(raw), ")")
	if end < 0 {
		return false
	}
	fields := strings.Fields(string(raw)[end+1:])
	return len(fields) >= 20 && fields[0] != "Z" && fields[19] == start
}

// Rechecked after the old panel stops: older releases can still enqueue checks
// while the exclusive lease blocks their execution. Never snapshot that race.
func CheckInstallerDatabase(ctx context.Context, dataDir string) error {
	return checkInstallerDatabase(ctx, dataDir, maintenancetask.Quiescent)
}

// CheckInstallerSchedulerDatabase retains current registration readiness but
// recognizes a verified maintenance unit finishing during Scheduler setup.
func CheckInstallerSchedulerDatabase(ctx context.Context, dataDir string) error {
	return checkInstallerDatabase(ctx, dataDir, func(ctx context.Context) error {
		return maintenancetask.InstallerSchedulerQuiescent(ctx, true)
	})
}

// CheckInstallerSchedulerRefresh checks durable work and maintenance ownership
// while the installed panel holds exclusive lifecycle admission. Registrations
// must be qualified again against the new process after a guarded restart.
func CheckInstallerSchedulerRefresh(ctx context.Context, dataDir string) error {
	return checkInstallerDatabase(ctx, dataDir, func(ctx context.Context) error {
		return maintenancetask.InstallerSchedulerQuiescent(ctx, false)
	})
}

// Only the authenticated installer lease and installed orchestration phase use
// this admission. Ordinary runtime maintenance still requires exact old
// registration readiness through CheckInstallerDatabase.
func CheckInstallerUpgradeDatabase(ctx context.Context, dataDir string) error {
	return checkInstallerDatabase(ctx, dataDir, maintenancetask.InstallerQuiescent)
}

// VerifyInstallerUpgradeAfterStop is only for the installer's existing held
// lease after stopping the old panel. Brief cron receipt workers can appear
// after the initial admission; wait outside journal gates so they can drain.
// Persistent activity, lost ownership and every other refusal remain blockers.
func VerifyInstallerUpgradeAfterStop(ctx context.Context, dataDir, lease string, progress io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	return verifyInstallerCronDrain(ctx,
		func() error { return scheduler.VerifyInstallerLease(ctx, lease) },
		func() error { return CheckInstallerUpgradeDatabase(ctx, dataDir) },
		func() error { return checkInstallerMaintenanceState(ctx, dataDir) },
		func(err error) bool {
			return scheduler.InstallerCronDrainPending(err) || maintenancetask.InstallerTaskDrainPending(err)
		}, progress)
}

func verifyInstallerCronDrain(ctx context.Context, verify, check, maintenance func() error, pending func(error) bool, progress io.Writer) error {
	waited := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := verify(); err != nil {
			return err
		}
		err := check()
		if contextErr := ctx.Err(); contextErr != nil {
			return contextErr
		}
		if err == nil {
			if err = verify(); err != nil {
				return err
			}
			if waited && progress != nil {
				fmt.Fprintln(progress, "Earlier cron workers finished; continuing the upgrade.")
			}
			return nil
		}
		if !pending(err) {
			return err
		}
		// A busy cron hierarchy cannot mask an operation, generation or barrier
		// in the database. These must still refuse rather than enter this wait.
		if err = maintenance(); err != nil {
			return err
		}
		if !waited && progress != nil {
			fmt.Fprintln(progress, "Waiting for earlier cron workers to finish before continuing the upgrade...")
		}
		waited = true
		select {
		case <-ctx.Done():
			return installdiag.At(fmt.Errorf("earlier cron jobs did not drain before the installer deadline: %w", ctx.Err()), "", "scheduler_wait")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Only read-only check workers may finish during an automatic installer retry.
// Runtime callers still refuse this error; mutations, recovery generations and
// barriers retain the ordinary explicit-maintenance refusal.
var ErrInstallerChecksPending = installdiag.At(errors.New("Finish PHP or Node.js checks and maintenance before upgrading Fluxo"), "", "maintenance_active")

func installerOnlyChecks(ctx context.Context, db *sql.DB, table string) (bool, error) {
	if table != "php_update_operations" && table != "node_update_operations" {
		return false, nil
	}
	var mutations int
	err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE status IN ('queued','running') AND (kind IS NULL OR kind <> 'check')").Scan(&mutations)
	return mutations == 0, err
}

func checkInstallerDatabase(ctx context.Context, dataDir string, checkTasks func(context.Context) error) error {
	if err := scheduler.Quiescent(ctx); err != nil {
		return err
	}
	if err := checkTasks(ctx); err != nil {
		return err
	}
	return checkInstallerMaintenanceState(ctx, dataDir)
}

func checkInstallerMaintenanceState(ctx context.Context, dataDir string) error {
	if !filepath.IsAbs(dataDir) {
		return errors.New("Installer maintenance checks require an absolute data directory")
	}
	path := filepath.Join(dataDir, "fluxo.db")
	if err := rootOwned(path); err != nil {
		return err
	}
	uri := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", uri.String()+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return err
	}
	admissionErr := checkInstallerMaintenanceDatabase(ctx, db)
	if err = db.Close(); err != nil {
		return err
	}
	return admissionErr
}

func checkInstallerMaintenanceDatabase(ctx context.Context, db *sql.DB) error {
	checksPending := false
	// Older releases without these tables cannot own a maintenance generation.
	for _, check := range []struct{ table, predicate string }{
		{"php_update_operations", "status IN ('queued','running')"},
		{"php_update_generations", "state NOT IN ('succeeded','rolled_back')"},
		{"php_update_barriers", "1"},
		{"php_repository_migrations", "state='pending'"},
		{"node_update_operations", "status IN ('queued','running')"},
		{"node_update_generations", "state NOT IN ('succeeded','rolled_back')"},
		{"node_update_barriers", "1"},
		{"node_update_php_barriers", "1"},
	} {
		table, predicate := check.table, check.predicate
		var exists, count int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			continue
		}
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE "+predicate).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			checks, checkErr := installerOnlyChecks(ctx, db, table)
			if checkErr != nil {
				return checkErr
			}
			if checks {
				checksPending = true
				continue
			}
			return installdiag.At(errors.New("Finish PHP or Node.js checks and maintenance before upgrading Fluxo"), "", "maintenance_active")
		}
	}
	// All tables must be inspected before a read-only retry is admitted. A
	// check in one subsystem cannot mask a mutation, generation or barrier in
	// another. A retry is returned only after every possible hard blocker.
	if checksPending {
		return ErrInstallerChecksPending
	}
	return nil
}
