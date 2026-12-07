package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/safeinput"
	"fluxo/internal/services/daemon"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/laravelgoruntime"
	"fluxo/internal/services/laravelrust"
	sitepkg "fluxo/internal/services/site"
	"fluxo/internal/services/siteexecution"
	"fluxo/internal/syscmd"
)

var checkGoDaemonRole = laravelgoruntime.CheckGoRoleUnit
var checkGoSSRDaemonRole = laravelgoruntime.CheckGoSSRRoleUnit

type CreateDaemonRequest struct {
	Name            string `json:"name"`
	Command         string `json:"command"`
	Directory       string `json:"directory"`
	User            string `json:"user"`
	Instances       int    `json:"instances"`
	StartSec        int    `json:"start_seconds"`
	StopSec         int    `json:"stop_seconds"`
	StopSignal      string `json:"stop_signal"`
	RestartOnDeploy *bool  `json:"restart_on_deploy"`
}

var errInvalidDaemonRequest = errors.New("invalid daemon request")

// handleListDaemons returns all daemons for a site with live status.
func (s *Server) handleListDaemons() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		siteID, _ := strconv.Atoi(r.PathValue("id"))

		rows, err := database.DB.Query("SELECT id, site_id, name, COALESCE(managed_kind, ''), command, directory, user, instances, status, start_seconds, stop_seconds, stop_signal, COALESCE(restart_on_deploy, 1) FROM daemons WHERE site_id = ?", siteID)
		if err != nil {
			http.Error(w, "DB error", http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		var daemons = make([]database.Daemon, 0)
		for rows.Next() {
			var d database.Daemon
			rows.Scan(&d.ID, &d.SiteID, &d.Name, &d.ManagedKind, &d.Command, &d.Directory, &d.User, &d.Instances, &d.Status, &d.StartSeconds, &d.StopSeconds, &d.StopSignal, &d.RestartOnDeploy)

			// Refresh status from systemd
			if d.Status != "enable_pending" && d.Status != "enable_publish_pending" && d.Status != "enable_fallback_pending" && d.Status != "enable_cleanup_pending" && d.Status != "rust_setup_reserved" && d.Status != "rust_setup_pending" && d.Status != "rust_setup_failed" && !(d.ManagedKind == laravelgo.SSRKind && strings.HasPrefix(d.Status, "go_ssr_setup_")) {
				d.Status = strings.TrimSpace(daemon.Status(r.Context(), d.ID))
			}

			daemons = append(daemons, d)
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(daemons)
	}
}

// createDaemonCommon inserts a daemon record into the database.
func createDaemonCommon(siteID int, req CreateDaemonRequest) (int64, error) {
	instances := req.Instances
	if instances <= 0 {
		instances = 1
	}
	if instances > 64 {
		return 0, fmt.Errorf("%w: processes must be between 1 and 64", errInvalidDaemonRequest)
	}
	if req.StopSignal == "" {
		req.StopSignal = "SIGTERM"
	}
	restartOnDeploy := siteID > 0
	if siteID > 0 && req.RestartOnDeploy != nil {
		restartOnDeploy = *req.RestartOnDeploy
	}
	if !safeinput.ValidateCronUser(req.User, false) {
		return 0, fmt.Errorf("%w: invalid daemon user", errInvalidDaemonRequest)
	}
	if safeinput.HasControlChars(req.Command) || safeinput.HasControlChars(req.Directory) || safeinput.HasControlChars(req.StopSignal) {
		return 0, fmt.Errorf("%w: invalid daemon fields", errInvalidDaemonRequest)
	}
	res, err := database.DB.Exec(
		"INSERT INTO daemons (site_id, name, command, directory, user, instances, start_seconds, stop_seconds, stop_signal, restart_on_deploy) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		siteID, req.Name, req.Command, req.Directory, req.User, instances, req.StartSec, req.StopSec, req.StopSignal, restartOnDeploy,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// handleCreateDaemon creates and starts a systemd daemon for a site.
func (s *Server) handleCreateDaemon() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		siteID, _ := strconv.Atoi(r.PathValue("id"))

		var req CreateDaemonRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid payload", http.StatusBadRequest)
			return
		}
		if req.User == "" {
			req.User = "fluxo"
		}
		var sitePath, deploymentStrategy, appType, appDirectory string
		if err := database.DB.QueryRow(`SELECT path, COALESCE(deployment_strategy, 'standard'),
			COALESCE(app_type, 'php'), COALESCE(app_directory, '.') FROM sites WHERE id = ?`, siteID).
			Scan(&sitePath, &deploymentStrategy, &appType, &appDirectory); err != nil {
			http.Error(w, "Site not found", http.StatusNotFound)
			return
		}
		req.Directory = sitepkg.ActiveSitePath(sitePath, deploymentStrategy)
		if appType == "python" {
			normalized, err := sitepkg.NormalizeAppDirectory(appDirectory)
			if err != nil {
				http.Error(w, "Invalid Python application directory", http.StatusInternalServerError)
				return
			}
			req.Directory = filepath.Join(req.Directory, normalized)
			parts := strings.Fields(req.Command)
			if len(parts) > 0 && strings.Contains(parts[0], "/") && !filepath.IsAbs(parts[0]) {
				req.Command = "/usr/bin/env " + req.Command
			}
		}

		req.Command = resolveArtisanCommand(req.Command, siteID)

		id, err := createDaemonCommon(siteID, req)
		if err != nil {
			if errors.Is(err, errInvalidDaemonRequest) {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			http.Error(w, "Failed to insert", http.StatusInternalServerError)
			return
		}

		environmentFile := ""
		if appType == "python" {
			environmentFile = filepath.Join(sitePath, ".env")
		}
		if err := daemon.GenerateServiceFileWithEnvironmentFile(int(id), req.Command, req.Directory, req.User, req.StartSec, req.StopSec, req.StopSignal, environmentFile); err != nil {
			database.DB.Exec("DELETE FROM daemons WHERE id = ?", id)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := daemon.EnableAndStart(r.Context(), int(id)); err != nil {
			if cleanupErr := daemon.Delete(r.Context(), int(id)); cleanupErr != nil {
				database.DB.Exec("UPDATE daemons SET status = 'cleanup_failed' WHERE id = ?", id)
				http.Error(w, "Failed to start daemon and its systemd service could not be cleaned up: "+err.Error()+"; cleanup: "+cleanupErr.Error(), http.StatusInternalServerError)
				return
			}
			database.DB.Exec("DELETE FROM daemons WHERE id = ?", id)
			http.Error(w, "Failed to start daemon: "+err.Error(), http.StatusInternalServerError)
			return
		}

		database.DB.Exec("UPDATE daemons SET status = 'active' WHERE id = ?", id)

		label := req.Name
		if label == "" {
			label = req.Command
		}
		LogActivity(siteID, "daemon_created", "Daemon \""+label+"\" was created")

		w.WriteHeader(http.StatusCreated)
	}
}

// handleDeleteDaemon stops and removes a daemon.
func (s *Server) handleDeleteDaemon() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		daemonID, _ := strconv.Atoi(r.PathValue("daemon_id"))

		var name, managedKind, command string
		var siteID int
		if err := database.DB.QueryRow("SELECT COALESCE(name,''), COALESCE(managed_kind, ''), command,COALESCE(site_id,0) FROM daemons WHERE id = ?", daemonID).Scan(&name, &managedKind, &command, &siteID); err != nil {
			http.Error(w, "Daemon not found", http.StatusNotFound)
			return
		}
		if raw := r.PathValue("id"); raw != "" {
			want, err := strconv.Atoi(raw)
			if err != nil || want <= 0 || want != siteID {
				http.Error(w, "Daemon not found", http.StatusNotFound)
				return
			}
		}
		if managedKind != "" {
			http.Error(w, "Managed processes must be disabled from their feature control", http.StatusConflict)
			return
		}
		label := name
		if label == "" {
			label = command
		}

		if err := daemon.Delete(r.Context(), daemonID); err != nil {
			http.Error(w, "Failed to remove daemon service: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if _, err := database.DB.Exec("DELETE FROM daemons WHERE id = ?", daemonID); err != nil {
			http.Error(w, "Daemon service was removed but its record could not be deleted: "+err.Error(), http.StatusInternalServerError)
			return
		}

		LogActivity(0, "daemon_deleted", "Daemon \""+label+"\" was deleted")
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleRestartDaemon restarts a daemon via systemctl.
func (s *Server) handleRestartDaemon() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		daemonID, _ := strconv.Atoi(r.PathValue("daemon_id"))
		unlock, ok := s.admitDaemonControl(w, r, daemonID)
		if !ok {
			return
		}
		defer unlock()
		var pending int
		if err := database.DB.QueryRow("SELECT COUNT(*) FROM daemons WHERE id=? AND managed_kind='laravel_octane' AND status IN ('enable_pending','enable_publish_pending','enable_fallback_pending','enable_cleanup_pending')", daemonID).Scan(&pending); err != nil {
			http.Error(w, "Unable to inspect pending Octane cleanup", http.StatusInternalServerError)
			return
		}
		if pending > 0 {
			http.Error(w, "Octane enablement cleanup is pending; use the feature control to safely finish cleanup", http.StatusConflict)
			return
		}

		if err := daemon.Restart(r.Context(), daemonID); err != nil {
			http.Error(w, "Failed to restart daemon: "+err.Error(), http.StatusInternalServerError)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

// handleUpdateDaemonDeploymentPolicy controls whether a custom site process
// is restarted after managed deployments activate new application code.
func (s *Server) handleUpdateDaemonDeploymentPolicy() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		siteID, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.Error(w, "Invalid site ID", http.StatusBadRequest)
			return
		}
		daemonID, err := strconv.Atoi(r.PathValue("daemon_id"))
		if err != nil {
			http.Error(w, "Invalid daemon ID", http.StatusBadRequest)
			return
		}
		var req struct {
			RestartOnDeploy *bool `json:"restart_on_deploy"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.RestartOnDeploy == nil {
			http.Error(w, "Invalid payload", http.StatusBadRequest)
			return
		}
		var managedKind string
		if err := database.DB.QueryRow("SELECT COALESCE(managed_kind, '') FROM daemons WHERE id = ? AND site_id = ?", daemonID, siteID).Scan(&managedKind); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				http.Error(w, "Daemon not found", http.StatusNotFound)
				return
			}
			http.Error(w, "Failed to load deployment policy", http.StatusInternalServerError)
			return
		}
		if managedKind != "" {
			http.Error(w, "Deployment behavior for managed processes is controlled by its feature", http.StatusConflict)
			return
		}
		result, err := database.DB.Exec("UPDATE daemons SET restart_on_deploy = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND site_id = ?", *req.RestartOnDeploy, daemonID, siteID)
		if err != nil {
			http.Error(w, "Failed to update deployment policy", http.StatusInternalServerError)
			return
		}
		if affected, err := result.RowsAffected(); err != nil || affected != 1 {
			http.Error(w, "Daemon not found", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleStartDaemon starts a daemon via systemctl.
func (s *Server) handleStartDaemon() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		daemonID, _ := strconv.Atoi(r.PathValue("daemon_id"))
		unlock, ok := s.admitDaemonControl(w, r, daemonID)
		if !ok {
			return
		}
		defer unlock()
		var pending int
		if err := database.DB.QueryRow("SELECT COUNT(*) FROM daemons WHERE id=? AND managed_kind='laravel_octane' AND status IN ('enable_pending','enable_publish_pending','enable_fallback_pending','enable_cleanup_pending')", daemonID).Scan(&pending); err != nil {
			http.Error(w, "Unable to inspect pending Octane cleanup", http.StatusInternalServerError)
			return
		}
		if pending > 0 {
			http.Error(w, "Octane enablement cleanup is pending; use the feature control to safely finish cleanup", http.StatusConflict)
			return
		}

		if err := daemon.Start(r.Context(), daemonID); err != nil {
			http.Error(w, "Failed to start daemon: "+err.Error(), http.StatusInternalServerError)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

// handleStopDaemon stops a daemon via systemctl.
func (s *Server) handleStopDaemon() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		daemonID, _ := strconv.Atoi(r.PathValue("daemon_id"))
		unlock, ok := s.admitDaemonControl(w, r, daemonID)
		if !ok {
			return
		}
		defer unlock()
		var pending int
		if err := database.DB.QueryRow("SELECT COUNT(*) FROM daemons WHERE id=? AND managed_kind='laravel_octane' AND status IN ('enable_pending','enable_publish_pending','enable_fallback_pending','enable_cleanup_pending')", daemonID).Scan(&pending); err != nil {
			http.Error(w, "Unable to inspect pending Octane cleanup", http.StatusInternalServerError)
			return
		}
		if pending > 0 {
			http.Error(w, "Octane enablement cleanup is pending; use the feature control to safely finish cleanup", http.StatusConflict)
			return
		}

		if err := daemon.Stop(r.Context(), daemonID); err != nil {
			http.Error(w, "Failed to stop daemon: "+err.Error(), http.StatusInternalServerError)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) admitDaemonControl(w http.ResponseWriter, r *http.Request, id int) (func(), bool) {
	var siteID int
	var kind, status string
	err := database.DB.QueryRowContext(r.Context(), "SELECT COALESCE(site_id,0),COALESCE(managed_kind,''),status FROM daemons WHERE id=?", id).Scan(&siteID, &kind, &status)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "Daemon not found", http.StatusNotFound)
		return nil, false
	}
	if err != nil {
		http.Error(w, "Unable to inspect daemon ownership", http.StatusInternalServerError)
		return nil, false
	}
	if raw := r.PathValue("id"); raw != "" {
		want, err := strconv.Atoi(raw)
		if err != nil || want <= 0 || want != siteID {
			http.Error(w, "Daemon not found", http.StatusNotFound)
			return nil, false
		}
	}
	goWorkerStart := (kind == laravelgo.QueueKind || kind == laravelgo.AppKind) && (strings.HasSuffix(r.URL.Path, "/start") || strings.HasSuffix(r.URL.Path, "/restart"))
	goSSR := kind == laravelgo.SSRKind
	if !laravelrust.IsRole(kind) && !goWorkerStart && !goSSR {
		return func() {}, true
	}
	releaseSite := func() {}
	if r.PathValue("id") == "" {
		var admitted bool
		releaseSite, admitted = siteexecution.Write(siteID)
		if !admitted {
			http.Error(w, "The application is busy", http.StatusConflict)
			return nil, false
		}
	}
	unlock, err := s.lockExistingGitHubSite(r.Context(), siteID)
	if err != nil {
		releaseSite()
		writeGitHubSiteLockError(w, err)
		return nil, false
	}
	var roleErr error
	if goSSR {
		roleErr = checkGoSSRDaemonRole(r.Context(), siteID, id, kind)
	} else if goWorkerStart {
		roleErr = checkGoDaemonRole(r.Context(), siteID, id, kind)
	} else {
		roleErr = laravelgoruntime.CheckRustRoleUnit(r.Context(), siteID, id, kind, status)
	}
	if roleErr != nil {
		unlock()
		releaseSite()
		http.Error(w, roleErr.Error(), http.StatusConflict)
		return nil, false
	}
	return func() { unlock(); releaseSite() }, true
}

// handleGetDaemonLogs returns the last 100 lines of a daemon's log file.
func (s *Server) handleGetDaemonLogs() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		daemonID, _ := strconv.Atoi(r.PathValue("daemon_id"))

		logPath := fmt.Sprintf("/var/log/fluxo/fluxo-daemon-%d.log", daemonID)

		if _, err := os.Stat(logPath); os.IsNotExist(err) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]interface{}{
				"lines": []string{},
				"total": 0,
			})
			return
		}

		out, err := syscmd.Run(r.Context(), 5*time.Second, "tail", "-n", "100", logPath)
		if err != nil {
			out = ""
		}

		lines := strings.Split(strings.TrimSpace(out), "\n")
		if len(lines) == 1 && lines[0] == "" {
			lines = []string{}
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"lines": lines,
			"total": len(lines),
		})
	}
}

// handleCreateGlobalDaemon creates a standalone daemon not tied to a site.
func (s *Server) handleCreateGlobalDaemon() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req CreateDaemonRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid payload", http.StatusBadRequest)
			return
		}
		if req.User == "" {
			req.User = "fluxo"
		}

		// Create with site_id = 0 (standalone, no site)
		id, err := createDaemonCommon(0, req)
		if err != nil {
			if errors.Is(err, errInvalidDaemonRequest) {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			http.Error(w, "Failed to insert", http.StatusInternalServerError)
			return
		}

		if err := daemon.GenerateServiceFile(int(id), req.Command, req.Directory, req.User, req.StartSec, req.StopSec, req.StopSignal); err != nil {
			database.DB.Exec("DELETE FROM daemons WHERE id = ?", id)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := daemon.EnableAndStart(r.Context(), int(id)); err != nil {
			if cleanupErr := daemon.Delete(r.Context(), int(id)); cleanupErr != nil {
				database.DB.Exec("UPDATE daemons SET status = 'cleanup_failed' WHERE id = ?", id)
				http.Error(w, "Failed to start daemon and its systemd service could not be cleaned up: "+err.Error()+"; cleanup: "+cleanupErr.Error(), http.StatusInternalServerError)
				return
			}
			database.DB.Exec("DELETE FROM daemons WHERE id = ?", id)
			http.Error(w, "Failed to start daemon: "+err.Error(), http.StatusInternalServerError)
			return
		}

		database.DB.Exec("UPDATE daemons SET status = 'active' WHERE id = ?", id)

		var d database.Daemon
		database.DB.QueryRow("SELECT id, site_id, name, COALESCE(managed_kind, ''), command, directory, user, instances, status, start_seconds, stop_seconds, stop_signal, COALESCE(restart_on_deploy, 0), created_at, updated_at FROM daemons WHERE id = ?", id).Scan(
			&d.ID, &d.SiteID, &d.Name, &d.ManagedKind, &d.Command, &d.Directory, &d.User, &d.Instances, &d.Status, &d.StartSeconds, &d.StopSeconds, &d.StopSignal, &d.RestartOnDeploy, &d.CreatedAt, &d.UpdatedAt,
		)

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(d)
	}
}

// handleListAllDaemons returns all daemons across all sites.
func (s *Server) handleListAllDaemons() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := database.DB.Query(`
			SELECT d.id, d.site_id, d.name, COALESCE(d.managed_kind, ''), d.command, d.directory, d.user, d.instances, d.status, d.start_seconds, d.stop_seconds, d.stop_signal, COALESCE(d.restart_on_deploy, 0), COALESCE(s.domain, '')
			FROM daemons d LEFT JOIN sites s ON d.site_id = s.id
		`)
		if err != nil {
			http.Error(w, "DB error", http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		type DaemonWithSite struct {
			database.Daemon
			SiteDomain string `json:"site_domain"`
		}

		var daemons []DaemonWithSite
		for rows.Next() {
			var d DaemonWithSite
			rows.Scan(&d.ID, &d.SiteID, &d.Name, &d.ManagedKind, &d.Command, &d.Directory, &d.User, &d.Instances, &d.Status, &d.StartSeconds, &d.StopSeconds, &d.StopSignal, &d.RestartOnDeploy, &d.SiteDomain)
			if d.Status != "enable_pending" && d.Status != "enable_publish_pending" && d.Status != "enable_fallback_pending" && d.Status != "enable_cleanup_pending" && d.Status != "rust_setup_reserved" && d.Status != "rust_setup_pending" && d.Status != "rust_setup_failed" && !(d.ManagedKind == laravelgo.SSRKind && strings.HasPrefix(d.Status, "go_ssr_setup_")) {
				d.Status = daemon.Status(r.Context(), d.ID)
			}
			daemons = append(daemons, d)
		}
		if daemons == nil {
			daemons = []DaemonWithSite{}
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(daemons)
	}
}
