package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/cron"
	"fluxo/internal/services/laravelgoruntime"
	"fluxo/internal/services/laravelrust"
	"fluxo/internal/services/maintenancetask"
	"github.com/google/uuid"
)

type rustSchedulerIntent struct {
	contract maintenancetask.Contract
	identity string
}

type rustSchedulerQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

var observeRustSchedule = maintenancetask.ApplicationRegistrationState
var retireRustSchedule = cron.RetireOwnedGuardedApplication
var checkRustScheduleWithdrawal = maintenancetask.CheckOwnedApplicationWithdrawal
var retainedRustSchedule = maintenancetask.RustSchedulerRegistrations

func loadRustScheduler(ctx context.Context, db rustSchedulerQuery, siteID int, path string) (rustSchedulerIntent, error) {
	var intent rustSchedulerIntent
	var id, owner int
	var name, expression, command, user string
	err := db.QueryRowContext(ctx, `SELECT f.cron_id,f.registration_id,
		COALESCE(c.site_id,0),COALESCE(c.name,''),COALESCE(c.expression,''),COALESCE(c.command,''),COALESCE(c.user,'')
		FROM rust_site_schedulers f LEFT JOIN crons c ON c.id=f.cron_id WHERE f.site_id=?`, siteID).
		Scan(&id, &intent.identity, &owner, &name, &expression, &command, &user)
	if err != nil {
		return intent, err
	}
	identity, err := uuid.Parse(intent.identity)
	if err != nil || identity.String() != intent.identity || owner != siteID || name != laravelrust.SchedulerName ||
		expression != "* * * * *" || user != "fluxo" || command != laravelrust.SchedulerCommand(path) {
		return intent, errors.New("Rust Scheduler job no longer matches its owned configuration")
	}
	var ok bool
	intent.contract, ok = maintenancetask.QualifyApplication(id, owner, path, expression, command, user)
	if !ok {
		return intent, errors.New("Rust Scheduler job directory is invalid")
	}
	return intent, nil
}

// A site may be the recorded intent owner or the cron owner of an
// inconsistent intent. Neither side may cascade-delete the other side's job.
func rustSchedulerForTeardown(ctx context.Context, siteID int) (rustSchedulerIntent, error) {
	var ours, foreign int
	err := database.DB.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE f.site_id=? AND c.site_id=?),
		COUNT(*) FILTER (WHERE f.site_id!=? OR c.site_id IS NULL OR c.site_id!=?)
		FROM rust_site_schedulers f LEFT JOIN crons c ON c.id=f.cron_id WHERE f.site_id=? OR c.site_id=?`,
		siteID, siteID, siteID, siteID, siteID, siteID).Scan(&ours, &foreign)
	if err != nil {
		return rustSchedulerIntent{}, err
	}
	if foreign != 0 || ours > 1 {
		return rustSchedulerIntent{}, errors.New("Rust Scheduler ownership needs review before site deletion")
	}
	ids, err := retainedRustSchedule(ctx, 0, siteID)
	if err != nil {
		return rustSchedulerIntent{}, err
	}
	if ours == 0 {
		if len(ids) != 0 {
			return rustSchedulerIntent{}, errors.New("Rust Scheduler registration has no owned site intent")
		}
		return rustSchedulerIntent{}, nil
	}
	config, err := laravelgoruntime.Load(siteID)
	if err != nil {
		return rustSchedulerIntent{}, err
	}
	if config.AppType != laravelrust.AppType {
		return rustSchedulerIntent{}, errors.New("Rust Scheduler has the wrong site application")
	}
	intent, err := loadRustScheduler(ctx, database.DB, siteID, config.Path)
	if err != nil {
		return rustSchedulerIntent{}, err
	}
	if len(ids) > 1 || len(ids) == 1 && ids[0] != intent.contract.ID {
		return rustSchedulerIntent{}, errors.New("Rust Scheduler registration has a different site intent")
	}
	dbPath, err := cron.PanelDatabasePath()
	if err != nil {
		return rustSchedulerIntent{}, err
	}
	if err := checkRustScheduleWithdrawal(ctx, intent.contract, dbPath, intent.identity); err != nil {
		return rustSchedulerIntent{}, err
	}
	return intent, nil
}

func removeOwnedRustScheduler(ctx context.Context, intent rustSchedulerIntent, attest func() (rustSchedulerIntent, error)) error {
	confirm := func() error {
		current, err := attest()
		if err != nil || current != intent {
			return errors.New("Rust Scheduler ownership changed")
		}
		return nil
	}
	return retireRustSchedule(ctx, intent.contract, intent.identity, confirm, func() error { return deleteRustScheduler(ctx, intent) })
}

func rustSchedulerStatus(ctx context.Context, siteID int, path string) (configured bool, state string) {
	intent, err := loadRustScheduler(ctx, database.DB, siteID, path)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "disabled"
	}
	if err != nil {
		return false, "needs_review"
	}
	dbPath, err := cron.PanelDatabasePath()
	if err != nil {
		return true, "needs_review"
	}
	return true, observeRustSchedule(ctx, intent.contract, dbPath, intent.identity)
}

func reserveRustScheduler(ctx context.Context, siteID int, path string) (rustSchedulerIntent, error) {
	ids, retainedErr := retainedRustSchedule(ctx, 0, siteID)
	if retainedErr != nil {
		return rustSchedulerIntent{}, retainedErr
	}
	tx, err := database.DB.BeginTx(ctx, nil)
	if err != nil {
		return rustSchedulerIntent{}, err
	}
	defer tx.Rollback()
	intent, err := loadRustScheduler(ctx, tx, siteID, path)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return intent, err
	}
	var orphaned bool
	err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM crons WHERE site_id=? AND command=? AND expression='* * * * *' AND user='fluxo')",
		siteID, laravelrust.SchedulerCommand(path)).Scan(&orphaned)
	if err != nil {
		return intent, err
	}
	if orphaned || len(ids) != 0 {
		return intent, errors.New("an existing Rust Scheduler job requires ownership review")
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO crons(site_id,name,expression,command,user) VALUES(?,?,'* * * * *',?,'fluxo')",
		siteID, laravelrust.SchedulerName, laravelrust.SchedulerCommand(path))
	if err != nil {
		return intent, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return intent, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO rust_site_schedulers(site_id,cron_id,registration_id) VALUES(?,?,?)", siteID, id, uuid.NewString()); err != nil {
		return intent, err
	}
	intent, err = loadRustScheduler(ctx, tx, siteID, path)
	if err != nil {
		return intent, err
	}
	return intent, tx.Commit()
}

func (s *Server) setRustScheduler(w http.ResponseWriter, r *http.Request, id int, enable bool) {
	config, err := laravelgoruntime.Load(id)
	if err != nil || config.AppType != laravelrust.AppType {
		http.Error(w, "Laravel Rust site not found", 404)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	intent, err := loadRustScheduler(ctx, database.DB, id, config.Path)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if !enable && errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	confirm := func() error {
		current, err := loadRustScheduler(ctx, database.DB, id, config.Path)
		if err != nil || current != intent {
			return errors.New("Rust Scheduler ownership changed")
		}
		return nil
	}
	if enable {
		if err == nil {
			if _, state := rustSchedulerStatus(ctx, id, config.Path); state == "ready" || state == "pending_loader" {
				w.WriteHeader(http.StatusCreated)
				return
			}
		}
		release, err := laravelrust.ActiveRelease(config.Path)
		if err != nil {
			http.Error(w, "Deploy a Laravel Rust application first", http.StatusConflict)
			return
		}
		caps, err := laravelrust.InspectRelease(release)
		if err != nil || !caps.Scheduler {
			http.Error(w, "Deploy a Laravel Rust application with Scheduler support", http.StatusConflict)
			return
		}
		intent, err = reserveRustScheduler(ctx, id, config.Path)
		if err != nil {
			http.Error(w, "Could not save Rust Scheduler configuration", http.StatusConflict)
			return
		}
		if err := cron.CreateOwnedGuardedApplication(ctx, intent.contract, intent.identity, confirm); err != nil {
			http.Error(w, "Rust Scheduler could not publish its guarded job: "+err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusCreated)
	} else {
		if err := removeOwnedRustScheduler(ctx, intent, func() (rustSchedulerIntent, error) {
			return loadRustScheduler(ctx, database.DB, id, config.Path)
		}); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
	LogActivity(id, "feature", "Laravel Rust Scheduler configuration updated")
}

func deleteRustScheduler(ctx context.Context, intent rustSchedulerIntent) error {
	c := intent.contract
	result, err := database.DB.ExecContext(ctx, `DELETE FROM crons
		WHERE id=? AND site_id=? AND name=? AND expression=? AND command=? AND user=?
		AND EXISTS(SELECT 1 FROM rust_site_schedulers WHERE site_id=? AND cron_id=? AND registration_id=?)`,
		c.ID, c.SiteID, laravelrust.SchedulerName, c.Expression, c.Command, c.User, c.SiteID, c.ID, intent.identity)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return errors.New("Rust Scheduler intent changed before deletion")
	}
	return nil
}
