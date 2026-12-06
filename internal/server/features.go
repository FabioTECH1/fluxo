package server

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/laravelrust"
	sitepkg "fluxo/internal/services/site"
)

// GET /api/v1/sites/{id}/features
func (s *Server) handleGetFeatures() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		siteID, _ := strconv.Atoi(r.PathValue("id"))

		var sitePath, appType, deploymentStrategy string
		err := database.DB.QueryRow("SELECT path, app_type, deployment_strategy FROM sites WHERE id = ?", siteID).Scan(&sitePath, &appType, &deploymentStrategy)
		if err != nil {
			http.Error(w, "Site not found", http.StatusNotFound)
			return
		}

		if appType == laravelrust.AppType {
			writeLaravelRustFeatures(r.Context(), w, siteID, sitePath, deploymentStrategy)
			return
		}
		if appType == laravelgo.AppType {
			s.writeLaravelGoFeatures(w, siteID, sitePath, deploymentStrategy)
			return
		}
		capabilities, err := sitepkg.DetectLaravelFeatures(sitePath, appType, deploymentStrategy)
		if err != nil {
			log.Printf("Failed to inspect composer.lock for site %d: %v", siteID, err)
			capabilities = sitepkg.LaravelFeatureCapabilities{}
		}

		// Check if scheduler cron exists
		var schedulerCount int
		database.DB.QueryRow("SELECT COUNT(*) FROM crons WHERE site_id = ? AND (name = 'Laravel Scheduler' OR command LIKE '%artisan schedule:run%')", siteID).Scan(&schedulerCount)

		// Check if Horizon daemon exists
		var horizonCount int
		database.DB.QueryRow("SELECT COUNT(*) FROM daemons WHERE site_id = ? AND "+horizonDaemonSelector, siteID, horizonDaemonName).Scan(&horizonCount)

		queueConfig, _, queueConfigErr := loadQueueWorkerConfig(siteID)
		if queueConfigErr != nil {
			log.Printf("Failed to load queue worker configuration for site %d: %v", siteID, queueConfigErr)
			queueConfig = defaultQueueWorkerConfig()
		}
		var queueWorkerCount, customQueueWorkerCount int
		database.DB.QueryRow("SELECT COUNT(*) FROM daemons WHERE site_id = ? AND COALESCE(managed_kind, '') = ?", siteID, queueWorkerManagedKind).Scan(&queueWorkerCount)
		database.DB.QueryRow(`SELECT COUNT(*) FROM daemons WHERE site_id = ?
			AND COALESCE(managed_kind, '') != ?
			AND (command LIKE '%artisan queue:work%' OR command LIKE '%artisan queue:listen%')`, siteID, queueWorkerManagedKind).Scan(&customQueueWorkerCount)
		queueEnvironmentConnection := readDotEnvValue(filepath.Join(sitePath, ".env"), "QUEUE_CONNECTION")
		if queueEnvironmentConnection == "" {
			queueEnvironmentConnection = readDotEnvValue(filepath.Join(sitePath, ".env"), "QUEUE_DRIVER")
		}

		// Check if Octane daemon exists
		octaneEnabled := isOctaneEnabled(siteID)

		nextPort := nightwatchStartingPort
		if availablePort, portErr := nextNightwatchPort(); portErr == nil {
			nextPort = availablePort
		}

		// Check if in maintenance mode
		activePath := sitepkg.ActiveSitePath(sitePath, deploymentStrategy)
		downFile := filepath.Join(activePath, "storage/framework/down")
		inMaintenance := false
		if appType == "laravel" || appType == "php" {
			_, downErr := os.Stat(downFile)
			inMaintenance = downErr == nil
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"composer_lock_found":    capabilities.DependencyFileFound,
			"laravel_detected":       capabilities.Detected,
			"laravel_version":        capabilities.Version,
			"scheduler_enabled":      schedulerCount > 0,
			"scheduler_available":    capabilities.Scheduler.Available,
			"nightwatch_enabled":     isNightwatchEnabled(siteID),
			"nightwatch_installed":   capabilities.Nightwatch.Installed,
			"nightwatch_version":     capabilities.Nightwatch.Version,
			"nightwatch_available":   capabilities.Nightwatch.Available,
			"horizon_enabled":        horizonCount > 0,
			"horizon_installed":      capabilities.Horizon.Installed,
			"horizon_version":        capabilities.Horizon.Version,
			"horizon_available":      capabilities.Horizon.Available,
			"queue_worker_enabled":   queueWorkerCount > 0,
			"queue_worker_available": capabilities.QueueWorker.Available,
			"queue_worker_config":    queueConfig,
			"queue_connection":       queueEnvironmentConnection,
			"custom_queue_workers":   customQueueWorkerCount,
			"octane_enabled":         octaneEnabled,
			"octane_installed":       capabilities.Octane.Installed,
			"octane_version":         capabilities.Octane.Version,
			"octane_available":       capabilities.Octane.Available,
			"maintenance_available":  capabilities.Maintenance.Available,
			"deployment_strategy":    deploymentStrategy,
			"in_maintenance":         inMaintenance,
			"app_type":               appType,
			"next_nightwatch_port":   nextPort,
		})
	}
}
