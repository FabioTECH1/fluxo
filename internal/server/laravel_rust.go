package server

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelgoruntime"
	"fluxo/internal/services/laravelrust"
	"fluxo/internal/services/rustupdate"
	"github.com/google/uuid"
)

func isCompiledLaravel(appType string) bool {
	return appType == "laravel-go" || appType == laravelrust.AppType
}

func writeLaravelRustFeatures(ctx context.Context, w http.ResponseWriter, id int, path, strategy string) {
	var capabilities laravelrust.Capabilities
	if release, err := laravelrust.ActiveRelease(path); err == nil {
		capabilities, _ = laravelrust.InspectRelease(release)
	}
	connection, _ := laravelrust.EnvValue(path, "QUEUE_CONNECTION")
	queueConfig, settingsErr := compiledQueueConfiguration(id, connection)
	if settingsErr != nil {
		http.Error(w, "Could not read queue worker settings", http.StatusInternalServerError)
		return
	}
	schedulerConfigured, schedulerState := rustSchedulerStatus(ctx, id, path)
	phpJSON(w, http.StatusOK, map[string]any{
		"app_type": laravelrust.AppType, "deployment_strategy": strategy,
		"laravel_rust_available": capabilities.Serve, "laravel_rust_version": capabilities.Version,
		"scheduler_available": capabilities.Scheduler, "scheduler_enabled": schedulerState == "ready",
		"scheduler_configured": schedulerConfigured, "scheduler_state": schedulerState,
		"scheduler_pending":      schedulerState == "pending_publication" || schedulerState == "pending_loader",
		"queue_worker_supported": capabilities.QueueWorker,
		"queue_worker_available": capabilities.QueueWorker && laravelgoruntime.AsyncQueueConnection(connection),
		"queue_worker_enabled":   laravelgoruntime.HasRole(id, laravelrust.QueueKind),
		"queue_worker_setup":     laravelgoruntime.WorkerSetupState(id),
		"queue_connection":       connection,
		"queue_worker_config":    queueConfig,
	})
}

func (s *Server) withRustFeature(next http.HandlerFunc, feature string, enabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		var appType string
		if err := database.DB.QueryRow("SELECT COALESCE(NULLIF(app_type,''),'php') FROM sites WHERE id=?", id).Scan(&appType); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				http.Error(w, "Site not found", 404)
			} else {
				http.Error(w, "Could not identify site application", 500)
			}
			return
		}
		if appType != laravelrust.AppType {
			next(w, r)
			return
		}
		if feature != "scheduler" && feature != "queue" {
			http.Error(w, "This feature is unavailable for Laravel Rust", http.StatusUnprocessableEntity)
			return
		}
		if feature == "scheduler" {
			s.setRustScheduler(w, r, id, enabled)
			return
		}
		selection := compiledQueueSelection{}
		if enabled {
			var ok bool
			selection, ok = compiledQueueSettingsRequest(w, r)
			if !ok {
				return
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
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		LogActivity(id, "feature", "Laravel Rust queue worker configuration updated")
		if enabled {
			w.WriteHeader(http.StatusCreated)
		} else {
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

func (s *Server) restartRustSite(w http.ResponseWriter, r *http.Request) {
	s.restartCompiledSite(w, r, true)
}
func (s *Server) restartCompiledApplicationSite(w http.ResponseWriter, r *http.Request) {
	s.restartCompiledSite(w, r, false)
}
func (s *Server) restartCompiledSite(w http.ResponseWriter, r *http.Request, rustOnly bool) {
	id, parseErr := strconv.Atoi(r.PathValue("id"))
	if parseErr != nil || id <= 0 {
		http.Error(w, "Choose a valid site", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	config, err := laravelgoruntime.Load(id)
	if err != nil || rustOnly && config.AppType != laravelrust.AppType {
		http.Error(w, "Compiled Laravel site not found", http.StatusNotFound)
		return
	}
	if config.AppType == laravelrust.AppType {
		if _, err := laravelrust.ActiveRelease(config.Path); err != nil {
			http.Error(w, "Deploy the application before restarting it", http.StatusConflict)
			return
		}
	}
	if err := restartCompiledRoles(ctx, id); err != nil {
		log.Printf("Compiled Laravel restart for site %d: %v", id, err)
		http.Error(w, "The application did not restart successfully. Check the application and worker logs.", http.StatusConflict)
		return
	}
	LogActivity(id, "runtime", "Restarted "+config.Label()+" application and managed worker")
	w.WriteHeader(http.StatusNoContent)
}

func rustUpdateError(w http.ResponseWriter, err error) {
	status := http.StatusConflict
	if errors.Is(err, sql.ErrNoRows) {
		status = http.StatusNotFound
	}
	phpJSON(w, status, map[string]string{"code": "rust_operation_unavailable", "message": err.Error()})
}

func (s *Server) rustUpdateRoutes() {
	s.mux.HandleFunc("GET /api/v1/server/rust/updates", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.rustUpdates.Status(r.Context())
		if err != nil {
			rustUpdateError(w, err)
			return
		}
		phpJSON(w, http.StatusOK, result)
	})
	s.mux.HandleFunc("POST /api/v1/server/rust/updates/check", func(w http.ResponseWriter, r *http.Request) {
		var request *struct{}
		if !decodePHPRequest(w, r, &request) {
			return
		}
		if request == nil {
			http.Error(w, "Send an empty JSON object", 400)
			return
		}
		result, err := s.rustUpdates.Check(r.Context())
		if err != nil {
			rustUpdateError(w, err)
			return
		}
		phpJSON(w, http.StatusOK, result)
	})
	s.mux.HandleFunc("POST /api/v1/server/rust/updates/review", func(w http.ResponseWriter, r *http.Request) {
		var request rustupdate.Request
		if !decodePHPRequest(w, r, &request) {
			return
		}
		if !laravelrust.ValidVersion(request.Version) || request.SiteID < 0 || (request.Action == "select") != (request.SiteID > 0) ||
			(request.Action != "select" && request.Action != "set_default" && request.Action != "install" && request.Action != "remove") {
			http.Error(w, "Choose a valid Rust compiler action and exact stable version", http.StatusBadRequest)
			return
		}
		result, err := s.rustUpdates.Review(r.Context(), request)
		if err != nil {
			rustUpdateError(w, err)
			return
		}
		phpJSON(w, http.StatusOK, result)
	})
	s.mux.HandleFunc("POST /api/v1/server/rust/updates/apply", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			PlanID    string `json:"plan_id"`
			RequestID string `json:"request_id"`
		}
		if !decodePHPRequest(w, r, &request) {
			return
		}
		plan, planErr := uuid.Parse(request.PlanID)
		operation, operationErr := uuid.Parse(request.RequestID)
		if planErr != nil || operationErr != nil || plan == operation {
			http.Error(w, "Supply distinct Rust review and request UUIDs", http.StatusBadRequest)
			return
		}
		result, err := s.rustUpdates.Apply(r.Context(), plan.String(), operation.String())
		if err != nil {
			rustUpdateError(w, err)
			return
		}
		phpJSON(w, http.StatusAccepted, result)
	})
	s.mux.HandleFunc("GET /api/v1/server/rust/updates/operations/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if uuid.Validate(id) != nil {
			http.Error(w, "Invalid Rust operation ID", http.StatusBadRequest)
			return
		}
		result, err := rustupdate.GetOperation(id)
		if err != nil {
			rustUpdateError(w, err)
			return
		}
		phpJSON(w, http.StatusOK, result)
	})
	s.mux.HandleFunc("POST /api/v1/sites/{id}/rust/restart", s.restartRustSite)
	s.mux.HandleFunc("POST /api/v1/sites/{id}/runtime/restart", s.restartCompiledApplicationSite)
}

func recoverRustToolchains(ctx context.Context) {
	for {
		recovery, cancel := context.WithTimeout(ctx, 2*time.Minute)
		err := rustupdate.Recover(recovery)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("Rust toolchain recovery deferred: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(15 * time.Second):
		}
	}
}
