package maintenancetask

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"fluxo/internal/services/executiondomain"
	"fluxo/internal/services/scheduler"
)

// Retire removes launch authority before the trigger. A cached dispatcher can
// no longer submit work, and an already admitted invocation finishes naturally.
func Retire(ctx context.Context, id int) error {
	unlock, err := gate(ctx, false)
	if err != nil {
		return err
	}
	defer unlock()
	j, err := read()
	if err != nil {
		return err
	}
	r, ok := j.Entries[id]
	if !ok {
		return errors.New("Scheduled-job registration is missing")
	}
	return retireLocked(ctx, j, r)
}

func retireLocked(ctx context.Context, j journal, r registration) error {
	id := r.Contract.ID
	var err error
	if r.Enabled {
		// Revocation must remain possible after row/layout drift. Authenticate
		// the exact published trigger/helper and legacy cutover, not permission
		// to execute the changed database command. Admitted work stays journaled.
		if err = verifyRegistrationFiles(r); err != nil {
			return err
		}
		if err = readyBackend(ctx, r); err != nil {
			return err
		}
		r.Enabled = false
		j.Entries[id] = r
		if err = save(j); err != nil {
			return err
		}
	}
	b, err := readRegular(cronPath(id), 1<<20)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if string(b) != cronContent(r) {
		return errors.New("Retired scheduled-job trigger changed")
	}
	if err = os.Remove(cronPath(id)); err != nil {
		return err
	}
	return syncDir(filepath.Dir(cronPath(id)))
}

var ownedWithdrawalGate = gate
var ownedWithdrawalJournal = read
var ownedWithdrawalArchive = readRegular

// WithdrawOwnedApplication cancels an exact application registration under
// its task gate. Only positively new publication without any invocation or
// predecessor history can be withdrawn before acknowledgement.
func WithdrawOwnedApplication(ctx context.Context, c Contract, database, identity string) error {
	return withdrawOwnedApplication(ctx, c, database, identity, true)
}

// CheckOwnedApplicationWithdrawal attests the same authority without
// changing the task, trigger or journal. Actual withdrawal rechecks it.
func CheckOwnedApplicationWithdrawal(ctx context.Context, c Contract, database, identity string) error {
	return withdrawOwnedApplication(ctx, c, database, identity, false)
}

func withdrawOwnedApplication(ctx context.Context, c Contract, database, identity string, commit bool) error {
	if c.Kind != ApplicationJob || c.SiteID <= 0 || !validOwnedIdentity(identity) {
		return errors.New("invalid application Scheduler ownership")
	}
	unlock, err := ownedWithdrawalGate(ctx, false)
	if os.IsNotExist(err) {
		empty, err := absent()
		if err != nil || !empty {
			return errors.New("cannot establish missing application Scheduler authority")
		}
		return requireMissingTrigger(c.ID)
	}
	if err != nil {
		return err
	}
	defer unlock()
	j, err := ownedWithdrawalJournal()
	if err != nil {
		return err
	}
	r, exists := j.Entries[c.ID]
	if !exists {
		for _, other := range j.Entries {
			if other.Identity == identity {
				return errors.New("Scheduler withdrawal identity belongs to a different registration")
			}
		}
		if err := requireNoInvocation(ctx, j, c.ID, identity); err != nil {
			return err
		}
		if err := requireMissingTrigger(c.ID); err != nil {
			return err
		}
		backend, err := scheduler.QualifyCronBackend(ctx)
		if err != nil {
			return err
		}
		return scheduler.VerifyCronBackendEmpty(ctx, backend)
	}
	if r.Contract != c || r.Database != database || r.Identity != identity {
		return errors.New("guarded application Scheduler identity changed")
	}
	if err := withDatabase(ctx, r, false); err != nil {
		return err
	}
	if !r.Enabled || r.Received {
		if !commit {
			if r.Enabled {
				if err := verifyRegistrationFiles(r); err != nil {
					return err
				}
				return readyBackend(ctx, r)
			}
			raw, err := readRegular(cronPath(c.ID), 1<<20)
			if os.IsNotExist(err) || err == nil && string(raw) == cronContent(r) {
				return nil
			}
			return errors.Join(errors.New("retired application Scheduler trigger changed"), err)
		}
		return retireLocked(ctx, j, r)
	}
	if !withdrawalCandidate(r, j) {
		return errors.New("Scheduler withdrawal needs its exact loader acknowledgement and history review")
	}
	if err := requireNoInvocation(ctx, j, c.ID, identity); err != nil {
		return err
	}
	if err := verifyRetainedHelper(r); err != nil {
		return err
	}
	if err := scheduler.VerifyCronBackendEmpty(ctx, r.Backend); err != nil {
		return err
	}
	trigger := cronPath(c.ID)
	raw, err := readRegular(trigger, 1<<20)
	missing := os.IsNotExist(err)
	if (!missing && (err != nil || string(raw) != cronContent(r))) || (missing && r.Published) {
		return errors.New("pending application Scheduler trigger changed")
	}
	if !commit {
		return nil
	}
	r.Enabled = false
	j.Entries[c.ID] = r
	if err := save(j); err != nil {
		return err
	}
	if missing {
		return nil
	}
	if err := os.Remove(trigger); err != nil {
		return err
	}
	return syncDir(filepath.Dir(trigger))
}

func requireMissingTrigger(id int) error {
	if _, err := os.Lstat(cronPath(id)); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	return errors.New("Scheduler trigger has no exact owned registration")
}

func withdrawalCandidate(r registration, j journal) bool {
	if r.Received || !r.PredecessorAbsent || r.RefreshFrom != nil || r.Predecessor != LegacyContent(r.Contract) {
		return false
	}
	for _, v := range j.Invocations {
		if v.Registration.Contract.ID == r.Contract.ID {
			return false
		}
	}
	return true
}

func requireNoInvocation(ctx context.Context, j journal, id int, identity string) error {
	for _, current := range j.Invocations {
		if current.Registration.Contract.ID == id || current.Registration.Identity == identity {
			return errors.New("Scheduler withdrawal cannot prove the job has no prior invocation")
		}
	}
	dir := filepath.Join(stateRoot, "history")
	entries, err := os.Open(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer entries.Close()
	total := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch, err := entries.ReadDir(32)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		total += len(batch)
		if total > 4096 {
			return errors.New("Scheduler history requires review before withdrawal")
		}
		for _, entry := range batch {
			raw, err := ownedWithdrawalArchive(filepath.Join(dir, entry.Name()), 8<<20)
			if err != nil {
				return err
			}
			var old invocation
			if json.Unmarshal(raw, &old) != nil || old.Registration.Contract.ID == 0 || old.Registration.Contract.ID == id || old.Registration.Identity == identity {
				return errors.New("Scheduler withdrawal cannot prove the job has no prior invocation")
			}
		}
	}
}

func DefaultRetired(kind Kind) (bool, error) {
	a, err := absent()
	if err != nil || a {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5e9)
	defer cancel()
	unlock, err := gate(ctx, false)
	if err != nil {
		return false, err
	}
	defer unlock()
	j, err := read()
	if err != nil {
		return false, err
	}
	for _, r := range j.Entries {
		if r.Contract.Kind == kind && !r.Enabled {
			return true, nil
		}
	}
	return false, nil
}

// compact revokes only proven terminal/empty authorities. Complete immutable
// receipts remain on disk before their live entries are removed. Missing live
// authority always rejects a delayed Execute, including across reboot.
func compact(ctx context.Context, j *journal) error {
	for name, v := range j.Invocations {
		if v.Status != "completed" && v.Status != "blocked" && v.Status != "interrupted" {
			continue
		}
		p, err := inspectInvocation(ctx, v)
		if err != nil {
			return err
		}
		n, err := domainCount(name)
		if err != nil {
			return err
		}
		if n != 0 || !executiondomain.UnitQuiescent(v.Adapter, p) {
			continue
		}
		if err = retireEmptyTaskUnit(ctx, v, p); err != nil {
			return err
		}
		dir := filepath.Join(stateRoot, "history")
		if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		path := filepath.Join(dir, name+".json")
		if old, e := readRegular(path, 8<<20); e == nil {
			if string(old) != string(b) {
				return errors.New("Scheduled-job history receipt changed")
			}
		} else if os.IsNotExist(e) {
			if err = atomicFile(path, b, 0600); err != nil {
				return err
			}
		} else {
			return e
		}
		delete(j.Invocations, name)
	}
	return save(*j)
}

// retireAbsentSubmissions is deliberately distinct from completion. No effect
// authority has been consumed; revoking it makes any delayed service harmless.
func retireAbsentSubmissions(ctx context.Context, j *journal) error {
	changed := false
	for name, v := range j.Invocations {
		if v.Status != "submitted" {
			continue
		}
		p, err := inspectInvocation(ctx, v)
		if err != nil {
			return err
		}
		n, err := domainCount(name)
		if err != nil {
			return err
		}
		if n == 0 && (p["LoadState"] == "not-found" || v.Adapter == executiondomain.PersistentV1 && executiondomain.UnitQuiescent(v.Adapter, p)) {
			v.Status = "blocked"
			v.Error = "Unconfirmed unstarted submission retired; it was not executed or replayed"
			j.Invocations[name] = v
			changed = true
		}
	}
	if changed {
		return save(*j)
	}
	return nil
}
