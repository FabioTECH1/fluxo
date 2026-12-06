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
)

func rustSchedulerStatus(ctx context.Context, siteID int, path string) (enabled, pending bool) {
	var id int
	var published bool
	if err := database.DB.QueryRowContext(ctx, "SELECT cron_id,published FROM rust_site_schedulers WHERE site_id=?", siteID).Scan(&id, &published); err != nil {
		return false, false
	}
	if !published {
		return false, true
	}
	contract, ok := maintenancetask.QualifyApplication(id, siteID, path, "* * * * *", laravelrust.SchedulerCommand(path), "fluxo")
	dbPath, err := cron.PanelDatabasePath()
	if !ok || err != nil {
		return false, true
	}
	configured := maintenancetask.ConfigurationState(ctx, contract, dbPath) == "configured"
	return configured, !configured
}

func reserveRustScheduler(ctx context.Context, siteID int, command string) (int, error) {
	tx, err := database.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var id int
	err = tx.QueryRowContext(ctx, "SELECT cron_id FROM rust_site_schedulers WHERE site_id=?", siteID).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO crons(site_id,name,expression,command,user) VALUES(?,?,'* * * * *',?,'fluxo')",
		siteID, laravelrust.SchedulerName, command)
	if err != nil {
		return 0, err
	}
	value, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO rust_site_schedulers(site_id,cron_id) VALUES(?,?)", siteID, value); err != nil {
		return 0, err
	}
	return int(value), tx.Commit()
}

func (s *Server) setRustScheduler(w http.ResponseWriter, r *http.Request, id int, enable bool) {
	config, err := laravelgoruntime.Load(id)
	if err != nil || config.AppType != laravelrust.AppType {
		http.Error(w, "Laravel Rust site not found", 404)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	command := laravelrust.SchedulerCommand(config.Path)
	if enable {
		if enabled, _ := rustSchedulerStatus(ctx, id, config.Path); enabled {
			w.WriteHeader(http.StatusCreated)
			return
		}
		release, err := laravelrust.ActiveRelease(config.Path)
		if err != nil {
			http.Error(w, "Deploy a Laravel Rust application first", 409)
			return
		}
		caps, err := laravelrust.InspectRelease(release)
		if err != nil || !caps.Scheduler {
			http.Error(w, "Deploy a Laravel Rust application with Scheduler support", 409)
			return
		}
		cronID, err := reserveRustScheduler(ctx, id, command)
		if err != nil {
			http.Error(w, "Could not save Rust Scheduler configuration", 500)
			return
		}
		discard := func() error {
			_, err := database.DB.Exec("DELETE FROM crons WHERE id=? AND site_id=?", cronID, id)
			return err
		}
		if err := cron.CreateGuardedApplication(ctx, cronID, id, config.Path, "* * * * *", command, discard); err != nil {
			http.Error(w, "Rust Scheduler could not publish its guarded job: "+err.Error(), 409)
			return
		}
		if _, err := database.DB.Exec("UPDATE rust_site_schedulers SET published=1 WHERE site_id=? AND cron_id=?", id, cronID); err != nil {
			http.Error(w, "Rust Scheduler publication status needs recovery", 409)
			return
		}
		w.WriteHeader(http.StatusCreated)
	} else {
		var cronID int
		err := database.DB.QueryRowContext(ctx, "SELECT cron_id FROM rust_site_schedulers WHERE site_id=?", id).Scan(&cronID)
		if errors.Is(err, sql.ErrNoRows) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err != nil {
			http.Error(w, "Could not read Rust Scheduler identity", 500)
			return
		}
		if err := cron.RetireGuardedApplication(ctx, cronID); err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		if _, err := database.DB.Exec("DELETE FROM crons WHERE id=? AND site_id=?", cronID, id); err != nil {
			http.Error(w, "Could not remove Rust Scheduler intent", 500)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
	LogActivity(id, "feature", "Laravel Rust Scheduler configuration updated")
}
