package maintenancetask

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"

	"fluxo/internal/services/laravelrust"
)

func absent() (bool, error) {
	for _, p := range []string{stateRoot, stateRoot + ".initialized", stateRoot + ".lock"} {
		_, err := os.Lstat(p)
		if err == nil {
			return false, nil
		}
		if !os.IsNotExist(err) {
			return false, err
		}
	}
	return true, nil
}

// CompatibilityRequired includes partial initialization. Downgrading must not
// reintroduce raw cron triggers or discard an uncertain invocation journal.
func CompatibilityRequired() (bool, error) {
	a, err := absent()
	return !a, err
}

// Quiescent is called with the exclusive lifecycle lease before installer or
// runtime mutation. It performs no initialization, retirement or history edits.
func Quiescent(ctx context.Context) error {
	return quiescent(ctx, true, false)
}

// ExecutionDomainsQuiescent checks execution obligations only. Repairing a
// Scheduler loader policy does not authorize or require rebinding unrelated
// task registrations to a restarted cron provider. Runtime upgrades continue
// to use Quiescent and its stronger registration/legacy-readiness contract.
func ExecutionDomainsQuiescent(ctx context.Context) error {
	return quiescent(ctx, false, false)
}

// InstallerSchedulerQuiescent is called under the exclusive lifecycle lease.
// A verified submitted unit can be waiting on that lease. A terminal unit can
// be exiting after releasing it. Wait and recheck both without changing the
// registration checks required at the calling Scheduler phase.
func InstallerSchedulerQuiescent(ctx context.Context, requireRegistrations bool) error {
	return quiescent(ctx, requireRegistrations, true)
}

func quiescent(ctx context.Context, requireRegistrations, installerDrain bool) error {
	a, err := absent()
	if err != nil || a {
		return err
	}
	unlock, err := gate(ctx, false)
	if err != nil {
		return err
	}
	defer unlock()
	j, err := read()
	if err != nil {
		return err
	}
	if installerDrain && j.Schema == 3 {
		err = installerTaskDomainsEmpty(ctx, j, observeInvocationDomain)
	} else {
		err = settled(ctx, &j)
	}
	if err != nil {
		return err
	}
	if !requireRegistrations {
		return nil
	}
	for _, r := range j.Entries {
		if r.Enabled {
			if err = ready(ctx, r); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return fmt.Errorf("A removed scheduled job still has guarded registration evidence; run system-task-reconcile to revoke it without replaying work: %w", err)
				}
				return err
			}
		}
	}
	return nil
}

func RunNow(ctx context.Context, c Contract, database string) (string, error) {
	unlock, err := gate(ctx, false)
	if err != nil {
		return "", err
	}
	j, err := read()
	if err != nil {
		unlock()
		return "", err
	}
	r, ok := j.Entries[c.ID]
	unlock()
	if !ok || r.Contract != c || r.Database != database {
		return "", errors.New("System-task registration does not match the current panel row")
	}
	return Dispatch(ctx, c.ID, r.Identity)
}

// Registered is used only to prevent a managed identity falling back to a raw
// shell command after its row is edited. Missing or unreadable evidence refuses.
func Registered(ctx context.Context, id int) (bool, error) {
	a, err := absent()
	if err != nil || a {
		return false, err
	}
	unlock, err := gate(ctx, false)
	if err != nil {
		return false, err
	}
	defer unlock()
	j, err := read()
	if err != nil {
		return false, err
	}
	_, ok := j.Entries[id]
	return ok, nil
}

func retainedRustScheduler(c Contract) bool {
	return c.Kind == ApplicationJob && c.SiteID > 0 && c.Expression == "* * * * *" &&
		c.User == "fluxo" && c.Command == laravelrust.SchedulerCommand(c.Directory)
}

// RustSchedulerRegistrations exposes only the protected ownership needed by
// generic cron mutations and site teardown. A disabled ID remains reserved
// but a retired registration does not keep a site from being deleted.
func RustSchedulerRegistrations(ctx context.Context, id, siteID int) ([]int, error) {
	empty, err := absent()
	if err != nil || empty {
		return nil, err
	}
	unlock, err := gate(ctx, false)
	if err != nil {
		return nil, err
	}
	defer unlock()
	j, err := read()
	if err != nil {
		return nil, err
	}
	if id > 0 {
		if r, ok := j.Entries[id]; ok && retainedRustScheduler(r.Contract) {
			return []int{id}, nil
		}
		return nil, nil
	}
	var ids []int
	for id, r := range j.Entries {
		if r.Enabled && r.Contract.SiteID == siteID && retainedRustScheduler(r.Contract) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func ConfigurationState(ctx context.Context, c Contract, dbPath string) string {
	unlock, err := gate(ctx, false)
	if err != nil {
		return "unknown"
	}
	defer unlock()
	j, err := read()
	if err != nil {
		return "unknown"
	}
	r, ok := j.Entries[c.ID]
	if !ok || !r.Enabled {
		return "missing"
	}
	if r.Contract != c || r.Database != dbPath {
		return "modified"
	}
	if err = verifyRegistration(ctx, r); err != nil {
		if os.IsNotExist(err) {
			return "missing"
		}
		return "modified"
	}
	return "configured"
}

// ApplicationRegistrationState reports the durable registration and its
// current loader acknowledgement. It does not write or simulate a receipt.
func ApplicationRegistrationState(ctx context.Context, c Contract, dbPath, identity string) string {
	unlock, err := gate(ctx, false)
	if os.IsNotExist(err) {
		if empty, err := absent(); err == nil && empty {
			return "pending_publication"
		}
		return "needs_review"
	}
	if err != nil {
		return "needs_review"
	}
	defer unlock()
	j, err := read()
	if err != nil {
		return "needs_review"
	}
	r, ok := j.Entries[c.ID]
	if !ok {
		return "pending_publication"
	}
	if r.Contract != c || r.Database != dbPath || r.Identity != identity || !r.Enabled {
		return "needs_review"
	}
	if !r.Published {
		return "pending_publication"
	}
	if err := verifyRegistration(ctx, r); err != nil {
		return "needs_review"
	}
	if err := requireCurrentLaunchAcknowledgement(ctx, r); err != nil {
		return "pending_loader"
	}
	return "ready"
}
