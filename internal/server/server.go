// Package server implements the Fluxo HTTP server with REST API, WebSocket, and SPA fallback.
package server

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"fluxo/internal/bridge"
	"fluxo/internal/database"
	backupservice "fluxo/internal/services/backup"
	"fluxo/internal/services/deploy"
	"fluxo/internal/services/goupdate"
	"fluxo/internal/services/hostsystem"
	"fluxo/internal/services/nginxupdate"
	"fluxo/internal/services/nodeupdate"
	"fluxo/internal/services/notifications"
	"fluxo/internal/services/packages"
	"fluxo/internal/services/phpupdate"
	"fluxo/internal/services/rustupdate"
	"fluxo/internal/services/scheduler"
	"fluxo/internal/services/updatecheck"
	"fluxo/ui"
)

// Server wraps Go 1.22+ enhanced ServeMux with method + path pattern routing.
type Server struct {
	panelGate                sync.RWMutex
	hostSystem               *hostsystem.Host
	hostSystemAdmission      func(context.Context) (func(), error)
	tinker                   tinkerManager
	databaseExports          databaseExportManager
	mux                      *http.ServeMux
	dataDir                  string
	migrateLegacyCredentials bool
	phpMyAdminAccess         *phpMyAdminAccessManager
	backupManager            *backupservice.Manager
	certificateCleanupWake   chan struct{}
	certificateOperationMu   sync.Mutex
	certificateIssuances     map[int]int
	certificateSiteDeletions map[int]bool
	githubOperationTimeout   time.Duration
	githubAccountMu          sync.Mutex
	// Membership precedes site-key, Octane and webhook locks. Disconnect waits
	// for in-flight site mutations before detaching their account.
	githubMembershipMu    sync.RWMutex
	githubSiteOperations  sync.Map // site ID -> channel closed when the operation finishes
	githubAccountProvider func(string) githubAccountProvider
	githubAccessCheck     func(context.Context, int, string) error
	githubPublicKey       func(int) (string, error)
	githubWebhookMu       sync.Mutex
	githubWebhookProvider func(string) githubWebhookProvider
	panelDomainMu         sync.Mutex
	updateChecker         *updatecheck.Checker
	phpUpdates            *phpupdate.Manager
	nodeUpdates           *nodeupdate.Manager
	goUpdates             *goupdate.Manager
	rustUpdates           *rustupdate.Manager
	nginxUpdates          *nginxupdate.Manager
	traffic               *trafficControl
	renewSchedulerPolicy  func(context.Context) error
	notifications         *notifications.Manager
	notificationTestMu    sync.Mutex
}

// Version is set from main at startup via ldflags or defaults to "dev".
var Version = "dev"

// NewServer creates a fully configured HTTP server with all routes registered.
func NewServer(backupManager *backupservice.Manager, dataDir string, migrateLegacyCredentials bool) *Server {
	s := &Server{
		hostSystem: hostsystem.New(), hostSystemAdmission: hostsystem.Admission,
		mux:                      http.NewServeMux(),
		dataDir:                  dataDir,
		migrateLegacyCredentials: migrateLegacyCredentials,
		phpMyAdminAccess:         newPHPMyAdminAccessManager(),
		backupManager:            backupManager,
		certificateCleanupWake:   make(chan struct{}, 1),
		certificateIssuances:     make(map[int]int),
		certificateSiteDeletions: make(map[int]bool),
		githubWebhookProvider:    newGitHubWebhookProvider,
		updateChecker:            updatecheck.NewBase(Version),
		phpUpdates:               phpupdate.NewManager(dataDir),
		nodeUpdates:              nodeupdate.NewManager(dataDir),
		goUpdates:                goupdate.New(),
		rustUpdates:              rustupdate.NewManager(),
		nginxUpdates:             nginxupdate.New(nginxDiscoveryStore{}),
		traffic:                  newTrafficControl(dataDir),
		notifications:            notifications.New(database.DB),
	}
	if migrateLegacyCredentials {
		s.traffic.admit = func(ctx context.Context) (func(), error) {
			release, err := packages.Lifecycle(ctx, false)
			if err != nil {
				return nil, err
			}
			if busy, err := phpupdate.Applying(); err != nil || busy {
				release()
				if err != nil {
					return nil, err
				}
				return nil, phpupdate.ErrBusy
			}
			return release, nil
		}
	}
	if migrateLegacyCredentials {
		s.renewSchedulerPolicy = func(ctx context.Context) error { return bridge.ReconcileRuntimeSchedulerPolicy(ctx, dataDir) }
	}
	s.routes()
	deploy.Broadcaster = GlobalHub
	return s
}

// Start launches background maintenance owned by the HTTP server.
func (s *Server) Start(ctx context.Context) {
	s.traffic.Start(ctx)
	go s.notifications.Run(ctx)
	if s.migrateLegacyCredentials {
		go s.notifications.WatchCertificates(ctx)
	}
	if s.migrateLegacyCredentials {
		s.phpUpdates.Start(ctx)
		s.nodeUpdates.Start(ctx)
		go recoverRustToolchains(ctx)
		s.goUpdates.Start(ctx)
		s.nginxUpdates.Start(ctx)
		scheduler.StartBackendReconciler(ctx, s.renewSchedulerPolicy)
	}
	if err := s.reconcilePanelDomain(ctx); err != nil {
		log.Printf("Warning: failed to reconcile panel domain: %v", err)
	}
	go s.reconcileGitHubWebhooks(ctx)
	go s.certificateCleanupLoop(ctx)
	go s.databaseExportCleanupLoop(ctx)
	go s.tinkerCleanupLoop(ctx)
}

// routes registers all HTTP endpoints using Go 1.22 method + path pattern syntax.
func (s *Server) routes() {
	s.systemRoutes()
	s.siteNetworkRoutes()
	s.notificationRoutes()
	// Authentication
	s.mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin())
	s.mux.HandleFunc("GET /api/v1/auth/bootstrap", s.handleBootstrapStatus())

	// Unauthenticated GitHub webhook
	s.mux.HandleFunc("POST /api/v1/github/webhook", s.handleGitHubWebhook())

	// Health check (unauthenticated by middleware bypass)
	s.mux.HandleFunc("GET /api/v1/health", s.handleHealth())
	s.mux.HandleFunc("GET /api/v1/version", s.handleVersion())
	s.mux.HandleFunc("GET /api/v1/update-status", s.handleUpdateStatus())
	s.mux.HandleFunc("GET "+panelUpdatePath, s.panelUpdate)
	s.mux.HandleFunc("POST "+panelUpdatePath, s.panelUpdate)
	s.mux.HandleFunc("GET /api/v1/traffic-analytics", s.handleTrafficAnalytics())
	s.mux.HandleFunc("PUT /api/v1/traffic-analytics", s.handleTrafficAnalytics())
	s.mux.HandleFunc("GET /api/v1/sites/{id}/traffic-analytics", s.handleSiteTrafficAnalytics())
	s.mux.HandleFunc("PUT /api/v1/sites/{id}/traffic-analytics", s.handleSiteTrafficAnalytics())
	s.mux.HandleFunc("DELETE /api/v1/sites/{id}/traffic-analytics", s.handleSiteTrafficAnalytics())
	s.mux.HandleFunc("GET /api/v1/sites/{id}/traffic-analytics/api-settings", s.handleTrafficAPISettings())
	s.mux.HandleFunc("PUT /api/v1/sites/{id}/traffic-analytics/api-settings", s.handleTrafficAPISettings())

	// Sites CRUD
	s.mux.HandleFunc("GET /api/v1/sites", s.handleListSites())
	s.mux.HandleFunc("POST /api/v1/sites", s.handleCreateSite())
	s.mux.HandleFunc("GET /api/v1/sites/{id}", s.handleGetSite())
	s.mux.HandleFunc("PUT /api/v1/sites/{id}", s.handleUpdateSite())
	s.mux.HandleFunc("DELETE /api/v1/sites/{id}", s.handleDeleteSite())
	s.mux.HandleFunc("GET /api/v1/sites/{id}/vhost", s.handleGetSiteVhost())
	s.mux.HandleFunc("PUT /api/v1/sites/{id}/vhost", s.handleUpdateSiteVhost())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/vhost/restore", s.handleRestoreSiteVhost())

	// Server runtime
	s.mux.HandleFunc("GET /api/v1/server/php", s.handleGetPHPVersions())
	s.mux.HandleFunc("GET /api/v1/settings", s.handleGetSettings())
	s.mux.HandleFunc("POST /api/v1/settings", s.handleUpdateSettings())
	s.mux.HandleFunc("POST /api/v1/settings/password", s.handleUpdatePassword())
	s.mux.HandleFunc("GET /api/v1/settings/bootstrap-credentials", s.handleGetBootstrapCredentials())
	s.mux.HandleFunc("GET /api/v1/settings/bootstrap-credentials/status", s.handleGetBootstrapCredentialsStatus())
	s.mux.HandleFunc("GET /api/v1/settings/bootstrap-credentials/download", s.handleDownloadBootstrapCredentials())
	s.mux.HandleFunc("POST /api/v1/settings/bootstrap-credentials/copied", s.handleMarkCredentialsCopied())
	s.mux.HandleFunc("GET /api/v1/settings/panel-domain", s.handleGetPanelDomain())
	s.mux.HandleFunc("GET /api/v1/settings/panel-domain/cloneable", s.handleListPanelCloneableCertificates())
	s.mux.HandleFunc("POST /api/v1/settings/panel-domain/letsencrypt", s.handlePanelLetsEncrypt())
	s.mux.HandleFunc("POST /api/v1/settings/panel-domain/custom", s.handlePanelCustomCertificate())
	s.mux.HandleFunc("POST /api/v1/settings/panel-domain/clone", s.handlePanelCloneCertificate())
	s.mux.HandleFunc("DELETE /api/v1/settings/panel-domain", s.handleRemovePanelDomain())

	// GitHub integration
	s.mux.HandleFunc("GET /api/v1/github/repos", s.handleGetGitHubRepos())
	s.mux.HandleFunc("GET /api/v1/github/branches", s.handleGetGitHubBranches())
	s.mux.HandleFunc("GET /api/v1/github/accounts", s.handleListGitHubAccounts())
	s.mux.HandleFunc("POST /api/v1/github/accounts", s.handleConnectGitHubAccount())
	s.mux.HandleFunc("PUT /api/v1/github/accounts/{id}", s.handleUpdateGitHubAccount())
	s.mux.HandleFunc("POST /api/v1/github/accounts/{id}/check", s.handleCheckGitHubAccount())
	s.mux.HandleFunc("POST /api/v1/github/accounts/{id}/recovery-review", s.handleReviewGitHubRecovery())
	s.mux.HandleFunc("DELETE /api/v1/github/accounts/{id}", s.handleDeleteGitHubAccount())

	// Per-site environment
	s.mux.HandleFunc("GET /api/v1/sites/{id}/env", s.handleGetEnv())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/env", s.handleUpdateEnv())
	s.mux.HandleFunc("GET /api/v1/sites/{id}/wordpress-config", s.handleGetWordPressConfig())
	s.mux.HandleFunc("GET /api/v1/sites/{id}/wordpress-cron", s.handleWordPressCron())
	s.mux.HandleFunc("PUT /api/v1/sites/{id}/wordpress-cron", s.handleWordPressCron())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/wordpress-config", s.handleUpdateWordPressConfig())

	// Site-scoped file manager
	s.mux.HandleFunc("GET /api/v1/sites/{id}/files", s.handleListSiteFiles())
	s.mux.HandleFunc("GET /api/v1/sites/{id}/files/content", s.handleReadSiteFile())
	s.mux.HandleFunc("PUT /api/v1/sites/{id}/files/content", s.handleWriteSiteFile())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/files/entries", s.handleCreateSiteFileEntry())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/files/move", s.handleMoveSiteFileEntry())
	s.mux.HandleFunc("DELETE /api/v1/sites/{id}/files", s.handleDeleteSiteFileEntry())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/files/upload", s.handleUploadSiteFile())
	s.mux.HandleFunc("GET /api/v1/sites/{id}/files/download", s.handleDownloadSiteFile())

	// Daemons (systemd services)
	s.mux.HandleFunc("GET /api/v1/sites/{id}/daemons", s.handleListDaemons())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/daemons", s.handleCreateDaemon())
	s.mux.HandleFunc("PUT /api/v1/sites/{id}/daemons/{daemon_id}", s.handleUpdateDaemonDeploymentPolicy())
	s.mux.HandleFunc("DELETE /api/v1/sites/{id}/daemons/{daemon_id}", s.handleDeleteDaemon())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/daemons/{daemon_id}/restart", s.handleRestartDaemon())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/daemons/{daemon_id}/start", s.handleStartDaemon())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/daemons/{daemon_id}/stop", s.handleStopDaemon())
	s.mux.HandleFunc("GET /api/v1/sites/{id}/daemons/{daemon_id}/logs", s.handleGetDaemonLogs())

	// Cron jobs
	s.mux.HandleFunc("GET /api/v1/sites/{id}/crons", s.handleListCrons())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/crons", s.handleCreateCron())
	s.mux.HandleFunc("DELETE /api/v1/sites/{id}/crons/{cron_id}", s.handleDeleteCron())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/crons/{cron_id}/run", s.handleRunCron())
	s.mux.HandleFunc("GET /api/v1/sites/{id}/crons/{cron_id}/logs", s.handleGetCronLogs())

	// SSL
	s.mux.HandleFunc("GET /api/v1/sites/{id}/certificates", s.handleListCertificates())
	s.mux.HandleFunc("GET /api/v1/sites/{id}/ssl/cloneable", s.handleListCloneableCertificates())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/ssl/letsencrypt", s.handleLetsEncrypt())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/ssl/custom", s.handleCustomSSL())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/ssl/clone", s.handleCloneCertificate())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/ssl/certificates/{certId}/activate", s.handleActivateCert())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/ssl/certificates/{certId}/deactivate", s.handleDeactivateCert())
	s.mux.HandleFunc("DELETE /api/v1/sites/{id}/ssl/certificates/{certId}", s.handleDeleteCert())

	// Site databases
	s.mux.HandleFunc("GET /api/v1/sites/{id}/databases", s.handleListDatabases())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/databases", s.handleCreateDatabase())
	s.mux.HandleFunc("DELETE /api/v1/sites/{id}/databases/{db_id}", s.handleDeleteDatabase())

	// Deployments
	s.mux.HandleFunc("GET /api/v1/sites/{id}/deployments", s.handleListDeployments())
	s.mux.HandleFunc("GET /api/v1/sites/{id}/deployments/{depId}", s.handleGetDeployment())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/deploy", s.handleTriggerDeployment())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/deployments/{depId}/rollback", s.handleRollbackDeployment())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/deployments/{depId}/dismiss", s.handleDismissDeploymentFailure())

	s.mux.HandleFunc("POST /api/v1/sites/{id}/tinker/sessions", s.handleCreateTinker())
	s.mux.HandleFunc("DELETE /api/v1/sites/{id}/tinker/sessions/{session_id}", s.handleDeleteTinker())
	s.mux.HandleFunc("GET /api/v1/tinker/ws", s.handleTinkerSocket())

	// Web terminal commands
	s.mux.HandleFunc("GET /api/v1/sites/{id}/commands", s.handleListCommands())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/commands", s.handleExecuteCommand())
	s.mux.HandleFunc("GET /api/v1/sites/{id}/commands/{command_id}", s.handleGetCommand())
	s.mux.HandleFunc("DELETE /api/v1/sites/{id}/commands/{command_id}", s.handleDeleteCommand())

	// Features (Laravel-specific toggles)
	s.mux.HandleFunc("GET /api/v1/sites/{id}/features", s.handleGetFeatures())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/features/scheduler/enable", s.withRustFeature(s.withLaravelGoFeature(s.handleEnableScheduler(), s.setLaravelGoScheduler, true), "scheduler", true))
	s.mux.HandleFunc("POST /api/v1/sites/{id}/features/scheduler/disable", s.withRustFeature(s.withLaravelGoFeature(s.handleDisableScheduler(), s.setLaravelGoScheduler, false), "scheduler", false))
	s.mux.HandleFunc("POST /api/v1/sites/{id}/features/nightwatch/enable", s.withRustFeature(s.withLaravelGoFeature(s.handleEnableNightwatch(), rejectLaravelGoPHPFeature, false), "unsupported", true))
	s.mux.HandleFunc("POST /api/v1/sites/{id}/features/nightwatch/disable", s.withRustFeature(s.withLaravelGoFeature(s.handleDisableNightwatch(), rejectLaravelGoPHPFeature, false), "unsupported", false))
	s.mux.HandleFunc("POST /api/v1/sites/{id}/features/horizon/enable", s.withRustFeature(s.withLaravelGoFeature(s.handleEnableHorizon(), rejectLaravelGoPHPFeature, false), "unsupported", true))
	s.mux.HandleFunc("POST /api/v1/sites/{id}/features/horizon/disable", s.withRustFeature(s.withLaravelGoFeature(s.handleDisableHorizon(), rejectLaravelGoPHPFeature, false), "unsupported", false))
	s.mux.HandleFunc("POST /api/v1/sites/{id}/features/queue-worker/enable", s.withRustFeature(s.withLaravelGoFeature(s.handleEnableQueueWorker(), s.setLaravelGoWorker, true), "queue", true))
	s.mux.HandleFunc("POST /api/v1/sites/{id}/features/queue-worker/disable", s.withRustFeature(s.withLaravelGoFeature(s.handleDisableQueueWorker(), s.setLaravelGoWorker, false), "queue", false))
	s.mux.HandleFunc("POST /api/v1/sites/{id}/features/octane/enable", s.withRustFeature(s.withLaravelGoFeature(s.handleEnableOctane(), rejectLaravelGoPHPFeature, false), "unsupported", true))
	s.mux.HandleFunc("POST /api/v1/sites/{id}/features/octane/disable", s.withRustFeature(s.withLaravelGoFeature(s.handleDisableOctane(), rejectLaravelGoPHPFeature, false), "unsupported", false))
	s.mux.HandleFunc("POST /api/v1/sites/{id}/features/maintenance/enable", s.withRustFeature(s.withLaravelGoFeature(s.handleEnableMaintenance(), s.setLaravelGoMaintenance, true), "unsupported", true))
	s.mux.HandleFunc("POST /api/v1/sites/{id}/features/maintenance/disable", s.withRustFeature(s.withLaravelGoFeature(s.handleDisableMaintenance(), s.setLaravelGoMaintenance, false), "unsupported", false))

	// Site logs & domains
	s.mux.HandleFunc("GET /api/v1/sites/{id}/logs/list", s.handleSiteLogSources())
	s.mux.HandleFunc("GET /api/v1/sites/{id}/domains", s.handleListDomains())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/domains", s.handleAddDomain())
	s.mux.HandleFunc("PUT /api/v1/sites/{id}/domains/{domain_id}", s.handleUpdateDomainConfiguration())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/domains/{domain_id}/primary", s.handlePromoteDomain())
	s.mux.HandleFunc("DELETE /api/v1/sites/{id}/domains/{domain_id}", s.handleDeleteDomain())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/domains/{domain_id}/ssl/letsencrypt", s.handleDomainLetsEncrypt())
	s.mux.HandleFunc("POST /api/v1/sites/{id}/domains/{domain_id}/ssl/certificates/{certId}/activate", s.handleActivateDomainCert())
	s.mux.HandleFunc("DELETE /api/v1/sites/{id}/domains/{domain_id}/ssl", s.handleDeactivateDomainCert())

	// WebSocket for real-time deploy log streaming (bypasses auth)
	s.mux.HandleFunc("GET /api/v1/ws", s.handleWebSocket())

	// Database engines
	s.mux.HandleFunc("GET /api/v1/server/engines", s.handleGetEngines())
	s.mux.HandleFunc("POST /api/v1/server/engines/postgres/install", s.handleInstallPostgres())
	s.mux.HandleFunc("POST /api/v1/server/engines/mysql/install", s.handleInstallMySQL())
	s.mux.HandleFunc("POST /api/v1/server/engines/redis/install", s.handleInstallRedis())

	// System metrics & logs
	s.mux.HandleFunc("GET /api/v1/system/metrics", s.handleGetMetrics())
	s.mux.HandleFunc("GET /api/v1/system/logs", s.handleGetLogs())
	s.mux.HandleFunc("GET /api/v1/system/logs/list", s.handleGetLogList())
	s.mux.HandleFunc("POST /api/v1/system/logs/clear", s.handleClearLog())
	s.mux.HandleFunc("GET /api/v1/system/logs/download", s.handleDownloadLog())
	s.mux.HandleFunc("GET /api/v1/system/activity", s.handleGetActivity())

	// Global database management
	s.mux.HandleFunc("POST /api/v1/databases/{id}/exports", s.handleCreateDatabaseExport())
	s.mux.HandleFunc("GET /api/v1/databases/{id}/exports/{export_id}", s.handleDatabaseExport(false))
	s.mux.HandleFunc("GET /api/v1/databases/{id}/exports/{export_id}/download", s.handleDatabaseExport(true))
	s.mux.HandleFunc("GET /api/v1/databases", s.handleListAllDatabases())
	s.mux.HandleFunc("POST /api/v1/databases", s.handleCreateGlobalDatabase())
	s.mux.HandleFunc("GET /api/v1/databases/sizes", s.handleGetDatabaseSizes())
	s.mux.HandleFunc("GET /api/v1/databases/users", s.handleGetDatabaseUsers())
	s.mux.HandleFunc("POST /api/v1/databases/users", s.handleCreateDatabaseUser())
	s.mux.HandleFunc("GET /api/v1/databases/users/grants", s.handleGetUserGrants())
	s.mux.HandleFunc("POST /api/v1/databases/users/grants", s.handleUpdateUserGrants())
	s.mux.HandleFunc("POST /api/v1/databases/users/password", s.handleRotateDatabaseUserPassword())
	s.mux.HandleFunc("DELETE /api/v1/databases/users", s.handleDeleteDatabaseUser())
	s.mux.HandleFunc("DELETE /api/v1/databases/{db_id}", s.handleDeleteDatabase())

	// Optional phpMyAdmin database tool
	s.mux.HandleFunc("GET /api/v1/tools/phpmyadmin", s.handleGetPHPMyAdminStatus())
	s.mux.HandleFunc("POST /api/v1/tools/phpmyadmin/install", s.handleInstallPHPMyAdmin())
	s.mux.HandleFunc("POST /api/v1/tools/phpmyadmin/enable", s.handleEnablePHPMyAdmin())
	s.mux.HandleFunc("POST /api/v1/tools/phpmyadmin/disable", s.handleDisablePHPMyAdmin())
	s.mux.HandleFunc("POST /api/v1/tools/phpmyadmin/access", s.handleCreatePHPMyAdminAccess())
	s.mux.HandleFunc("DELETE /api/v1/tools/phpmyadmin", s.handleRemovePHPMyAdmin())
	s.mux.HandleFunc("GET /phpmyadmin", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/phpmyadmin/", http.StatusTemporaryRedirect)
	})
	s.mux.HandleFunc("GET /phpmyadmin/access/{token}", s.handleConsumePHPMyAdminAccess())
	s.mux.Handle("/phpmyadmin/", s.handlePHPMyAdminProxy())

	// Off-server backups
	s.mux.HandleFunc("GET /api/v1/backups/destinations", s.handleListBackupDestinations())
	s.mux.HandleFunc("POST /api/v1/backups/destinations", s.handleCreateBackupDestination())
	s.mux.HandleFunc("PUT /api/v1/backups/destinations/{id}", s.handleUpdateBackupDestination())
	s.mux.HandleFunc("POST /api/v1/backups/destinations/{id}/test", s.handleTestBackupDestination())
	s.mux.HandleFunc("DELETE /api/v1/backups/destinations/{id}", s.handleDeleteBackupDestination())
	s.mux.HandleFunc("GET /api/v1/backups/plans", s.handleListBackupPlans())
	s.mux.HandleFunc("POST /api/v1/backups/plans", s.handleCreateBackupPlan())
	s.mux.HandleFunc("PUT /api/v1/backups/plans/{id}", s.handleUpdateBackupPlan())
	s.mux.HandleFunc("DELETE /api/v1/backups/plans/{id}", s.handleDeleteBackupPlan())
	s.mux.HandleFunc("POST /api/v1/backups/plans/{id}/run", s.handleRunBackupPlan())
	s.mux.HandleFunc("GET /api/v1/backups/runs", s.handleListBackupRuns())
	s.mux.HandleFunc("POST /api/v1/backups/runs/{id}/artifacts/{artifact_id}/download", s.handleCreateBackupDownload())
	s.mux.HandleFunc("DELETE /api/v1/backups/runs/{id}", s.handleDeleteBackupRun())

	// PHP runtime management
	s.registerPHPUpdateRoutes()
	s.registerNodeUpdateRoutes()
	s.mux.HandleFunc("GET /api/v1/server/php/settings", s.handleGetPHPSettings())
	s.mux.HandleFunc("POST /api/v1/server/php/settings", s.handleUpdatePHPSettings())
	s.mux.HandleFunc("GET /api/v1/server/php/versions/available", s.handleGetPHPAvailableVersions())
	s.mux.HandleFunc("GET /api/v1/server/php/versions/{version}/details", s.handlePHPVersionDetails())
	s.mux.HandleFunc("POST /api/v1/server/php/versions/install", s.handleInstallPHPVersion())
	s.mux.HandleFunc("POST /api/v1/server/php/versions/remove", s.handleRemovePHPVersion())
	s.mux.HandleFunc("POST /api/v1/server/php/versions/default", s.handleSetDefaultPHP())
	s.mux.HandleFunc("GET /api/v1/server/php/cli-default", s.handleGetCLIDefaultPHP())

	// Nginx, application runtimes, and database runtime info
	s.mux.HandleFunc("GET /api/v1/server/nginx/info", s.handleGetNginxInfo())
	s.nginxUpdateRoutes()
	s.mux.HandleFunc("POST /api/v1/server/nginx/start", s.handleStartNginx())
	s.mux.HandleFunc("POST /api/v1/server/nginx/restart", s.handleRestartNginx())
	s.mux.HandleFunc("POST /api/v1/server/php/restart/{version}", s.handleRestartPHP())
	s.mux.HandleFunc("POST /api/v1/server/php/start/{version}", s.handleStartPHP())
	s.mux.HandleFunc("POST /api/v1/server/php/stop/{version}", s.handleStopPHP())
	s.mux.HandleFunc("GET /api/v1/server/go/info", s.handleGoToolchainInfo)
	s.goUpdateRoutes()
	s.rustUpdateRoutes()
	s.mux.HandleFunc("GET /api/v1/server/node/info", s.handleGetNodeInfo())
	s.mux.HandleFunc("POST /api/v1/server/node/restart", s.handleRestartNode())
	s.mux.HandleFunc("POST /api/v1/server/node/install", s.handleInstallNode())
	s.mux.HandleFunc("POST /api/v1/server/node/remove", s.handleRemoveNode())
	s.mux.HandleFunc("GET /api/v1/server/python/info", s.handleGetPythonInfo())
	s.mux.HandleFunc("POST /api/v1/server/python/restart", s.handleRestartPython())
	s.mux.HandleFunc("POST /api/v1/server/python/install", s.handleInstallPython())
	s.mux.HandleFunc("POST /api/v1/server/python/remove", s.handleRemovePythonTools())
	s.mux.HandleFunc("GET /api/v1/server/mysql/info", s.handleGetMySQLInfo())
	s.mux.HandleFunc("GET /api/v1/server/redis/info", s.handleGetRedisInfo())
	s.mux.HandleFunc("GET /api/v1/server/postgres/info", s.handleGetPostgresInfo())
	s.mux.HandleFunc("POST /api/v1/server/mysql/restart", s.systemdAction("mariadb", "restart", "MySQL"))
	s.mux.HandleFunc("POST /api/v1/server/mysql/start", s.systemdAction("mariadb", "start", "MySQL"))
	s.mux.HandleFunc("POST /api/v1/server/mysql/stop", s.systemdAction("mariadb", "stop", "MySQL"))
	s.mux.HandleFunc("POST /api/v1/server/redis/restart", s.systemdAction("redis-server", "restart", "Redis"))
	s.mux.HandleFunc("POST /api/v1/server/redis/start", s.systemdAction("redis-server", "start", "Redis"))
	s.mux.HandleFunc("POST /api/v1/server/redis/stop", s.systemdAction("redis-server", "stop", "Redis"))
	s.mux.HandleFunc("POST /api/v1/server/postgres/restart", s.systemdAction("postgresql", "restart", "PostgreSQL"))
	s.mux.HandleFunc("POST /api/v1/server/postgres/start", s.systemdAction("postgresql", "start", "PostgreSQL"))
	s.mux.HandleFunc("POST /api/v1/server/postgres/stop", s.systemdAction("postgresql", "stop", "PostgreSQL"))

	// Global daemons & crons
	s.mux.HandleFunc("GET /api/v1/daemons", s.handleListAllDaemons())
	s.mux.HandleFunc("POST /api/v1/daemons", s.handleCreateGlobalDaemon())
	s.mux.HandleFunc("DELETE /api/v1/daemons/{daemon_id}", s.handleDeleteDaemon())
	s.mux.HandleFunc("POST /api/v1/daemons/{daemon_id}/restart", s.handleRestartDaemon())
	s.mux.HandleFunc("POST /api/v1/daemons/{daemon_id}/start", s.handleStartDaemon())
	s.mux.HandleFunc("POST /api/v1/daemons/{daemon_id}/stop", s.handleStopDaemon())
	s.mux.HandleFunc("GET /api/v1/daemons/{daemon_id}/logs", s.handleGetDaemonLogs())
	s.mux.HandleFunc("GET /api/v1/scheduler/status", s.handleSchedulerStatus())
	s.mux.HandleFunc("GET /api/v1/crons", s.handleListAllCrons())
	s.mux.HandleFunc("POST /api/v1/crons", s.handleCreateGlobalCron())
	s.mux.HandleFunc("DELETE /api/v1/crons/{cron_id}", s.handleDeleteCron())
	s.mux.HandleFunc("POST /api/v1/crons/{cron_id}/run", s.handleRunCron())
	s.mux.HandleFunc("GET /api/v1/crons/{cron_id}/logs", s.handleGetCronLogs())

	// SSH keys
	s.mux.HandleFunc("GET /api/v1/ssh-keys", s.handleListSSHKeys())
	s.mux.HandleFunc("POST /api/v1/ssh-keys", s.handleCreateSSHKey())
	s.mux.HandleFunc("DELETE /api/v1/ssh-keys/{id}", s.handleDeleteSSHKey())
	s.mux.HandleFunc("GET /api/v1/ssh/security", s.handleGetSSHSecurity())
	s.mux.HandleFunc("POST /api/v1/ssh/security/harden", s.handleEnableSSHHardening())
	s.mux.HandleFunc("DELETE /api/v1/ssh/security/hardening", s.handleDisableSSHHardening())

	// Firewall rules
	s.mux.HandleFunc("GET /api/v1/firewall", s.handleListFirewallRules())
	s.mux.HandleFunc("POST /api/v1/firewall", s.handleCreateFirewallRule())
	s.mux.HandleFunc("DELETE /api/v1/firewall/{id}", s.handleDeleteFirewallRule())

	// SPA catch-all: serves the embedded Vue 3 frontend for all non-API routes.
	s.mux.HandleFunc("/", s.handleSPA())
}

// handleHealth is a minimal unauthenticated health-check endpoint.
func (s *Server) handleHealth() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	}
}

// handleVersion returns the current binary version (unauthenticated).
func (s *Server) handleVersion() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"version": Version})
	}
}

// handleUpdateStatus compares the installed version with the latest published
// release. It is informational only and never downloads or installs updates.
func (s *Server) handleUpdateStatus() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Query().Get("refresh") == "1" {
			json.NewEncoder(w).Encode(s.updateChecker.Refresh(r.Context()))
			return
		}
		json.NewEncoder(w).Encode(s.updateChecker.Status(r.Context()))
	}
}

// handleSPA serves the embedded Vue 3 SPA with History API fallback.
func (s *Server) handleSPA() http.HandlerFunc {
	spaHandler := ui.DistHandler()
	return func(w http.ResponseWriter, r *http.Request) {
		spaHandler.ServeHTTP(w, r)
	}
}

// ServeHTTP is the main HTTP entrypoint; logs requests, sets security headers, and runs AuthMiddleware.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	log.Printf("%s %s", r.Method, r.URL.Path)
	maxBodySize := int64(4 << 20)
	if strings.HasPrefix(r.URL.Path, "/phpmyadmin/") {
		maxBodySize = 64 << 20
	} else if strings.HasPrefix(r.URL.Path, "/api/v1/sites/") && strings.HasSuffix(r.URL.Path, "/files/upload") {
		maxBodySize = fileUploadRequestLimit
	} else if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/sites/") && strings.HasSuffix(r.URL.Path, "/files/content") {
		maxBodySize = fileTextRequestLimit
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodySize)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if strings.HasPrefix(r.URL.Path, "/phpmyadmin/") {
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	} else {
		w.Header().Set("X-Frame-Options", "DENY")
	}
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
	if r.URL.Path != "/api/v1/ws" && !strings.HasPrefix(r.URL.Path, "/phpmyadmin/") {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self' ws: wss:; img-src 'self' data:; font-src 'self'")
	}
	AuthMiddleware(s.panelUpdateGuard(s.phpMaintenanceGuard(SiteDeletionGuard(s.networkMutationGuard(s.tinkerMutationGuard(s.mux)))))).ServeHTTP(w, r)
}
