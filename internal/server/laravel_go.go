package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/cron"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/laravelgoruntime"
	sitepkg "fluxo/internal/services/site"
)

func isLaravelGoSite(id int) bool {
	var appType string
	return database.DB.QueryRow("SELECT app_type FROM sites WHERE id=?", id).Scan(&appType) == nil && appType == laravelgo.AppType
}

// PHP feature cleanup can change ports, deploy hooks and storage. Both sides
// of those toggles are unavailable to Go sites.
func rejectLaravelGoPHPFeature(w http.ResponseWriter, _ *http.Request, _ int, _ bool) {
	http.Error(w, "This PHP feature is unavailable for Laravel Go", http.StatusUnprocessableEntity)
}

func (s *Server) withLaravelGoFeature(php http.HandlerFunc, goFeature func(http.ResponseWriter, *http.Request, int, bool), enable bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		if isLaravelGoSite(id) {
			goFeature(w, r, id, enable)
			return
		}
		php(w, r)
	}
}

func (s *Server) writeLaravelGoFeatures(w http.ResponseWriter, id int, path, strategy string) {
	var schedulerCount int
	_ = database.DB.QueryRow("SELECT COUNT(*) FROM crons WHERE site_id=? AND name=?", id, laravelgo.SchedulerName).Scan(&schedulerCount)
	capabilities, err := sitepkg.DetectLaravelFeatures(path, laravelgo.AppType, strategy)
	if err != nil {
		log.Printf("Could not inspect Laravel Go capabilities for site %d: %v", id, err)
	}
	connection, _ := laravelgo.QueueConnection(path)
	queueConfig, settingsErr := compiledQueueConfiguration(id, connection)
	if settingsErr != nil {
		http.Error(w, "Could not read queue worker settings", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"app_type": laravelgo.AppType, "deployment_strategy": strategy,
		"laravel_go_available": capabilities.Detected && laravelgo.Enabled(), "laravel_go_version": capabilities.Version,
		"composer_lock_found": false, "laravel_detected": false,
		"scheduler_available": capabilities.Scheduler.Available, "scheduler_enabled": schedulerCount > 0,
		"queue_worker_supported": capabilities.QueueWorker.Available,
		"queue_worker_available": capabilities.QueueWorker.Available && laravelgoruntime.AsyncQueueConnection(connection),
		"queue_worker_enabled":   laravelgoruntime.HasRole(id, laravelgo.QueueKind),
		"queue_connection":       connection,
		"queue_worker_config":    queueConfig,
		"horizon_available":      false, "horizon_enabled": false, "horizon_installed": false,
		"nightwatch_available": false, "nightwatch_enabled": false, "nightwatch_installed": false,
		"octane_available": false, "octane_enabled": false, "octane_installed": false,
		"maintenance_available": capabilities.Maintenance.Available, "in_maintenance": laravelgo.InMaintenance(path),
	})
}

func (s *Server) setLaravelGoMaintenance(w http.ResponseWriter, r *http.Request, id int, enabled bool) {
	config, err := laravelgoruntime.Load(id)
	if err != nil {
		http.Error(w, "Invalid Laravel Go site", http.StatusConflict)
		return
	}
	capabilities, err := laravelgo.DetectCapabilities(laravelgo.RuntimePath(config.Path))
	if err != nil || !capabilities.Maintenance || (enabled && !laravelgo.Enabled()) {
		http.Error(w, "Deploy a Laravel Go app that supports maintenance mode first", http.StatusConflict)
		return
	}
	command := "up"
	if enabled {
		command = "down"
	}
	if _, err := laravelgoruntime.RunCommand(r.Context(), config, command); err != nil {
		http.Error(w, "Laravel Go could not change maintenance mode", http.StatusConflict)
		return
	}
	LogActivity(id, "feature", "Laravel Go maintenance mode updated")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setLaravelGoWorker(w http.ResponseWriter, r *http.Request, id int, enabled bool) {
	selection := compiledQueueSelection{}
	if enabled {
		if !laravelgo.Enabled() {
			http.Error(w, "Laravel Go support is disabled", 409)
			return
		}
		var ok bool
		selection, ok = compiledQueueSettingsRequest(w, r)
		if !ok {
			return
		}
		config, err := laravelgoruntime.Load(id)
		if err != nil {
			http.Error(w, "Invalid Laravel Go site", 409)
			return
		}
		if selection.Connection == "" && len(selection.fields) == 0 {
			connection, err := laravelgo.QueueConnection(config.Path)
			if err != nil {
				http.Error(w, "Could not read Laravel Go environment", http.StatusConflict)
				return
			}
			if !laravelgoruntime.AsyncQueueConnection(connection) {
				http.Error(w, "Choose database, redis or sqs for the queue connection", 422)
				return
			}
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	var err error
	if enabled && (selection.Connection != "" || len(selection.fields) > 0) {
		err = applyCompiledQueueSelection(ctx, id, selection)
	} else {
		err = laravelgoruntime.SetWorker(ctx, id, enabled)
	}
	if err != nil {
		http.Error(w, err.Error(), 409)
		return
	}
	LogActivity(id, "feature", "Laravel Go queue worker configuration updated")
	if enabled {
		w.WriteHeader(201)
	} else {
		w.WriteHeader(204)
	}
}

func (s *Server) setLaravelGoScheduler(w http.ResponseWriter, r *http.Request, siteID int, enabled bool) {
	config, err := laravelgoruntime.Load(siteID)
	if err != nil {
		http.Error(w, "Invalid Laravel Go site", 409)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if enabled {
		capabilities, err := laravelgo.DetectCapabilities(laravelgo.RuntimePath(config.Path))
		if !laravelgo.Enabled() || err != nil || !capabilities.Scheduler {
			http.Error(w, "Deploy a supported Laravel Go artifact first", 409)
			return
		}
		accepted, err := laravelgo.AcceptedSchedulerRelease(config.Path)
		if err != nil || accepted == "" {
			http.Error(w, "Deploy the Laravel Go app once before enabling Scheduler", http.StatusConflict)
			return
		}
		command := laravelgo.SchedulerCommand(config.Path)
		result, err := database.DB.Exec(`INSERT INTO crons(site_id,name,expression,command,user)
SELECT ?,?,'* * * * *',?,'fluxo' WHERE NOT EXISTS(SELECT 1 FROM crons WHERE site_id=? AND name=?)`, siteID, laravelgo.SchedulerName, command, siteID, laravelgo.SchedulerName)
		if err != nil {
			http.Error(w, "Failed to save Go scheduler intent", 500)
			return
		}
		count, err := result.RowsAffected()
		if err != nil {
			http.Error(w, "Failed to read Go scheduler intent", 500)
			return
		}
		if count == 0 {
			http.Error(w, errSchedulerAlreadyConfigured.Error(), 409)
			return
		}
		id, err := result.LastInsertId()
		if err != nil {
			http.Error(w, "Failed to read Go scheduler identity", 500)
			return
		}
		err = cron.CreateGuardedApplication(ctx, int(id), siteID, config.Path, "* * * * *", command, func() error {
			_, e := database.DB.Exec("DELETE FROM crons WHERE id=?", id)
			return e
		})
		if err != nil {
			message := "Go scheduler publication failed; saved intent was preserved for review"
			if errors.Is(err, cron.ErrNoGuardedRegistration) {
				message = "Go scheduler was refused before publication; unpublished intent was discarded"
			}
			http.Error(w, message+": "+err.Error(), 409)
			return
		}
		w.WriteHeader(201)
	} else {
		rows, err := database.DB.Query("SELECT id FROM crons WHERE site_id=? AND name=?", siteID, laravelgo.SchedulerName)
		if err != nil {
			http.Error(w, "Failed to load Go scheduler", 500)
			return
		}
		var ids []int
		for rows.Next() {
			var id int
			if err = rows.Scan(&id); err != nil {
				break
			}
			ids = append(ids, id)
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			http.Error(w, "Failed to read Go scheduler", 500)
			return
		}
		for _, id := range ids {
			if err = cron.RetireGuardedApplication(ctx, id); err != nil {
				http.Error(w, err.Error(), 409)
				return
			}
			if _, err = database.DB.Exec("DELETE FROM crons WHERE id=?", id); err != nil {
				http.Error(w, "Failed to remove Go scheduler record", 500)
				return
			}
		}
		w.WriteHeader(204)
	}
	LogActivity(siteID, "feature", "Laravel Go scheduler configuration updated")
}

func (s *Server) handleGoToolchainInfo(w http.ResponseWriter, r *http.Request) {
	if versions, supplied := r.URL.Query()["versions"]; supplied {
		if len(versions) != 1 || versions[0] != "1" {
			http.Error(w, "versions must be 1 when supplied", http.StatusBadRequest)
			return
		}
		status, err := laravelgo.InspectCreationToolchains(r.Context(), database.DB)
		if err != nil {
			http.Error(w, "Could not check installed Go compilers", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(laravelgo.InspectToolchain(r.Context(), database.DB))
}
