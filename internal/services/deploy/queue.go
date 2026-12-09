package deploy

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/safeinput"
	"fluxo/internal/services/git"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/laravelgoruntime"
	"fluxo/internal/services/laravelrust"
	"fluxo/internal/services/packages"
	"fluxo/internal/services/site"
	"fluxo/internal/services/siteexecution"
	"fluxo/internal/syscmd"
)

// Broadcaster is a global interface hook set by server package to stream logs to WebSockets.
var Broadcaster LogBroadcaster

var queueLifecycle = packages.Lifecycle

type SiteQueue struct {
	mu      sync.Mutex
	ch      chan struct{}
	running bool
}

var (
	queues   = make(map[int]*SiteQueue)
	queuesMu sync.Mutex
)

var rustQueue = struct {
	sync.Mutex
	ctx    context.Context
	active sync.WaitGroup
}{ctx: context.Background()}

func SetServiceContext(ctx context.Context) {
	rustQueue.Lock()
	defer rustQueue.Unlock()
	rustQueue.ctx = ctx
}

// WaitForRustDeployments waits for bounded recovery during graceful shutdown.
// The service context must be cancelled before calling it.
func WaitForRustDeployments(ctx context.Context) error {
	done := make(chan struct{})
	rustQueue.Lock()
	stopped := rustQueue.ctx.Err() != nil
	rustQueue.Unlock()
	if !stopped {
		return errors.New("Rust deployment drain requires a stopped service context")
	}
	go func() {
		rustQueue.active.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func admitRustDeployment() (context.Context, func()) {
	rustQueue.Lock()
	defer rustQueue.Unlock()
	if rustQueue.ctx.Err() != nil {
		return rustQueue.ctx, func() {}
	}
	rustQueue.active.Add(1)
	return rustQueue.ctx, rustQueue.active.Done
}

func failDeployment(deployID int64, reason, output string) {
	finishedAt := time.Now().UTC()
	reason = strings.TrimSpace(reason)
	if strings.TrimSpace(output) == "" {
		output = reason
	}
	if err := recordDeploymentResult(deployID, deploymentResult{
		status: "failed", output: output, failureReason: reason,
	}, finishedAt); err != nil {
		log.Printf("Failed to record failure for deployment %d: %v", deployID, err)
	}
}

// Enqueue registers a site queue worker (if not already running) and signals it to process pending jobs.
func Enqueue(siteID int) {
	queuesMu.Lock()
	q, exists := queues[siteID]
	if !exists {
		q = &SiteQueue{
			ch: make(chan struct{}, 100),
		}
		queues[siteID] = q
	}
	queuesMu.Unlock()

	q.mu.Lock()
	if !q.running {
		q.running = true
		go q.workerLoop(siteID)
	}
	q.mu.Unlock()

	select {
	case q.ch <- struct{}{}:
	default:
	}
}

// workerLoop processes pending deployments for a site sequentially.
func (q *SiteQueue) workerLoop(siteID int) {
	for {
		// Try to grab the oldest pending deployment
		var deployID int64
		var appType string
		err := database.DB.QueryRow(`SELECT d.id,COALESCE(s.app_type,'') FROM deployments d
			JOIN sites s ON s.id = d.site_id
			WHERE d.site_id = ? AND d.status = 'pending' AND COALESCE(s.deletion_status, '') = ''
			ORDER BY d.id ASC LIMIT 1`, siteID).Scan(&deployID, &appType)
		if err == sql.ErrNoRows {
			// No pending deployments, stop worker
			q.mu.Lock()
			q.running = false
			q.mu.Unlock()
			return
		}
		if err != nil {
			log.Printf("Queue worker error querying deployments: %v", err)
			time.Sleep(1 * time.Second)
			continue
		}
		parent := context.Background()
		var finish func()
		if appType == laravelrust.AppType {
			parent, finish = admitRustDeployment()
			if parent.Err() != nil {
				finish()
				q.mu.Lock()
				q.running = false
				q.mu.Unlock()
				return
			}
		}

		// Process this deployment
		processDeploymentWithRunners(parent, deployID, siteID, RunScript, runProtectedGoBuild, runProtectedRustBuild)
		if finish != nil {
			finish()
		}
	}
}

// processDeployment runs a single deployment: updates status, executes script, records result.
func processDeployment(deployID int64, siteID int) {
	processDeploymentWithServiceContext(deployID, siteID, RunScript, runProtectedGoBuild, runProtectedRustBuild)
}

type deploymentScriptRunner func(context.Context, int, int64, string, string, string, map[string]string, LogBroadcaster) (string, error)

func processDeploymentWithRunner(deployID int64, siteID int, runScript deploymentScriptRunner) {
	processDeploymentWithServiceContext(deployID, siteID, runScript, runScript, runScript)
}

func processDeploymentWithServiceContext(deployID int64, siteID int, runScript, runGoBuild, runRustBuild deploymentScriptRunner) {
	parent := context.Background()
	var appType string
	if err := database.DB.QueryRow("SELECT COALESCE(app_type,'') FROM sites WHERE id=?", siteID).Scan(&appType); err != nil {
		return
	}
	if appType == laravelrust.AppType {
		var finish func()
		parent, finish = admitRustDeployment()
		defer finish()
	}
	processDeploymentWithRunners(parent, deployID, siteID, runScript, runGoBuild, runRustBuild)
}

func processDeploymentWithRunners(parent context.Context, deployID int64, siteID int, runScript, runGoBuild deploymentScriptRunner, rustBuild ...deploymentScriptRunner) {
	if parent.Err() != nil {
		return
	}
	releaseSite, admitted := siteexecution.Write(siteID)
	if !admitted {
		time.Sleep(time.Second)
		return
	}
	defer releaseSite()
	if os.Getenv("FLUXO_ENV") == "prod" {
		ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
		defer cancel()
		unlock, err := queueLifecycle(ctx, true)
		if err != nil {
			if parent.Err() == nil {
				time.Sleep(time.Second)
			}
			return
		}
		defer unlock()
	}
	// Recheck durable admission after obtaining the production lifecycle lock.
	// A failed maintenance operation can still own a pending generation or hold.
	if busy, err := database.PHPMaintenancePending(); err != nil || busy {
		time.Sleep(time.Second)
		return
	}
	// 1. Transition status to running. Pending Octane enable/cleanup owns this
	// site's runtime configuration; check atomically with the claim so queued
	// deployments cannot rewrite the files needed for safe cleanup.
	claimed, err := database.ClaimPendingDeploymentContext(parent, deployID, siteID)
	if err != nil {
		if parent.Err() == nil {
			log.Printf("Failed to update status to running for deployment %d: %v", deployID, err)
		}
		return
	}
	if !claimed {
		// A pending runtime cleanup can outlive this queue pass. Avoid spinning
		// while retaining the deployment for a later attempt.
		time.Sleep(time.Second)
		return
	}
	if Broadcaster != nil {
		Broadcaster.ClearLog(siteID, deployID)
	}

	// 2. Fetch site info
	var strategy, domain, sitePath, repo, branch, phpVer, appType, deployScript, scriptMode, webRoot string
	var nodePreset, nodeMode, pythonPreset, pythonEntrypoint, appDirectory, packageManager, buildCommand, startCommand, staticOutputDir, deletionStatus string
	var appPortValue sql.NullInt64
	var exposeEnv, hasDatabase bool
	err = database.DB.QueryRow(`SELECT deployment_strategy, domain, path, repository, branch, php_version,
		COALESCE(NULLIF(app_type,''),'php'), app_port, deploy_script, COALESCE(deploy_script_mode, 'legacy'), COALESCE(expose_env, 0),
		web_root, node_preset, node_mode, COALESCE(python_preset, ''), COALESCE(python_entrypoint, ''),
		COALESCE(app_directory, '.'), package_manager, build_command, start_command, static_output_dir,
		COALESCE(deletion_status, ''), EXISTS(SELECT 1 FROM databases d WHERE d.site_id = sites.id)
		FROM sites WHERE id = ?`, siteID).Scan(&strategy, &domain, &sitePath, &repo, &branch, &phpVer, &appType, &appPortValue, &deployScript, &scriptMode, &exposeEnv, &webRoot, &nodePreset, &nodeMode, &pythonPreset, &pythonEntrypoint, &appDirectory, &packageManager, &buildCommand, &startCommand, &staticOutputDir, &deletionStatus, &hasDatabase)
	if err != nil {
		log.Printf("Site not found in queue worker: %d", siteID)
		failDeployment(deployID, "Site not found.", "")
		return
	}
	if deletionStatus != "" {
		failDeployment(deployID, "Deployment cancelled because site deletion started.", "")
		return
	}
	repo = strings.TrimSpace(repo)
	branch = strings.TrimSpace(branch)
	if repo != "" && !safeinput.ValidateRepoFullName(repo) {
		failDeployment(deployID, "Invalid repository configuration.", "")
		return
	}
	if repo != "" && !safeinput.ValidateGitRef(branch) {
		failDeployment(deployID, "Invalid branch configuration.", "")
		return
	}
	if !site.IsValidAppType(appType) {
		appType = "php"
	}
	if site.UsesPHP(appType) {
		if !safeinput.ValidatePHPVersion(phpVer) {
			phpVer = "8.4"
		}
	} else {
		phpVer = ""
	}
	appPort := 0
	if appPortValue.Valid {
		appPort = int(appPortValue.Int64)
	}
	sitePath, err = safeinput.NormalizeManagedSitePath(sitePath)
	if err != nil {
		failDeployment(deployID, "Invalid site path configuration.", "")
		return
	}
	activeSitePath := site.ActiveSitePath(sitePath, strategy)
	resolvedWebRoot, err := safeinput.NormalizeWebRoot(sitePath, webRoot)
	if err != nil {
		failDeployment(deployID, "Invalid web root configuration.", "")
		return
	}
	if appType == "node" {
		nodePreset = site.NormalizeNodePreset(nodePreset)
		nodeMode = site.NormalizeNodeMode(nodeMode)
		packageManager = site.NormalizePackageManager(packageManager)
		staticOutputDir = site.NormalizeStaticOutputDir(nodePreset, staticOutputDir)
		if buildCommand == "" {
			buildCommand = site.DefaultNodeBuildCommand(nodePreset, packageManager)
		}
		if startCommand == "" {
			startCommand = site.DefaultNodeStartCommand(nodePreset, packageManager)
		}
	}
	if appType == "python" {
		pythonPreset = site.NormalizePythonPreset(pythonPreset)
		packageManager = site.NormalizePythonPackageManager(packageManager)
		appDirectory, err = site.NormalizeAppDirectory(appDirectory)
		if err != nil {
			failDeployment(deployID, "Invalid Python application directory.", "")
			return
		}
		if pythonEntrypoint == "" {
			pythonEntrypoint = site.DefaultPythonEntrypoint(pythonPreset)
		}
		if buildCommand == "" {
			buildCommand = site.DefaultPythonBuildCommand(pythonPreset)
		}
		if startCommand == "" {
			startCommand = site.DefaultPythonStartCommand(pythonPreset, pythonEntrypoint)
		}
		if startCommand == "" || !safeinput.ValidatePortNumber(appPort) {
			failDeployment(deployID, "Invalid Python runtime configuration.", "")
			return
		}
	}

	var targetCommitHash string
	var rustInputs rustDeploymentInputs
	var goInputs laravelgo.DeploymentTarget
	if appType == laravelrust.AppType {
		if parent.Err() != nil {
			failDeployment(deployID, "The panel stopped before the Rust deployment could start.", "")
			return
		}
		rustInputs, err = rustDeploymentTarget(database.DB, siteID, deployID)
		if err != nil {
			failDeployment(deployID, "Could not verify Laravel Rust deployment and rollback inputs: "+err.Error(), "")
			return
		}
		targetCommitHash = rustInputs.commit
		recovery, cancel := context.WithTimeout(parent, 45*time.Second)
		err = laravelgoruntime.ReconcileRustWorker(recovery, siteID)
		cancel()
		if err != nil {
			failDeployment(deployID, "Could not recover Laravel Rust queue worker: "+err.Error(), "")
			return
		}
	} else if appType == laravelgo.AppType {
		goInputs, err = laravelgo.ReadDeploymentTarget(parent, database.DB, siteID, deployID)
		if err != nil {
			failDeployment(deployID, "Could not verify Laravel Go deployment and rollback inputs: "+err.Error(), "")
			return
		}
		targetCommitHash = goInputs.Commit
	} else {
		database.DB.QueryRow("SELECT target_commit_hash FROM deployments WHERE id = ?", deployID).Scan(&targetCommitHash)
	}

	// Database configuration belongs to the site's environment file after
	// provisioning. Deployments deliberately do not infer or rewrite DB_* values.
	managed := scriptMode == ScriptModeManaged
	if appType == laravelgo.AppType && (!laravelgo.Enabled() || strategy != "standard" || !managed || !safeinput.ValidatePortNumber(appPort)) {
		failDeployment(deployID, "Laravel Go requires an enabled Go runtime, managed standard deployment and a valid loopback port.", "")
		return
	}
	if appType == laravelrust.AppType && (strategy != "standard" || !managed || !safeinput.ValidatePortNumber(appPort)) {
		failDeployment(deployID, "Laravel Rust requires managed standard deployment and a valid loopback port.", "")
		return
	}
	var goSelection laravelgo.Selection
	var goBuildPath string
	if appType == laravelgo.AppType {
		ctx, cancel := context.WithTimeout(context.Background(), 16*time.Second)
		if goInputs.Rollback {
			goSelection = goInputs.Compiler
		} else {
			goSelection, err = laravelgo.PinSite(ctx, database.DB, siteID, sitePath)
		}
		if err == nil {
			goBuildPath, err = goSelection.BuildPath(ctx)
		}
		cancel()
		if err != nil {
			failDeployment(deployID, err.Error(), "")
			return
		}
	}
	var script string
	if managed {
		script = GenerateManagedLifecycle(strategy)
	} else {
		if targetCommitHash != "" {
			script = GenerateRollbackScript(strategy, appType)
		} else if deployScript != "" {
			script = deployScript
		} else {
			script = GenerateDeployScript(strategy, appType)
		}
		if strings.TrimSpace(script) == "" {
			failDeployment(deployID, "No deployment script is configured for this site.", "")
			return
		}
		script = ApplyHorizonDeploymentHook(script, IsHorizonEnabled(siteID))
		script = ApplyQueueWorkerDeploymentHook(script, IsQueueWorkerEnabled(siteID))
	}
	privKeyPath := git.GetSSHKeyPath(siteID)
	repoURL := ""
	if repo != "" {
		repoURL = "git@github.com:" + repo + ".git"
	}
	releaseID := time.Now().Format("20060102150405") + "-" + strconv.FormatInt(deployID, 10)
	deployPath := sitePath
	if managed && strategy == "zero-downtime" {
		deployPath = filepath.Join(sitePath, "releases", releaseID)
		if relativeWebRoot, relErr := filepath.Rel(sitePath, resolvedWebRoot); relErr == nil {
			resolvedWebRoot = filepath.Join(deployPath, relativeWebRoot)
		}
	}

	envMap := map[string]string{
		"FLUXO_PHP_VERSION":      phpVer,
		"FLUXO_PHP":              "php" + phpVer,
		"FLUXO_COMPOSER":         "php" + phpVer + " /usr/local/bin/composer",
		"FLUXO_SITE_PATH":        sitePath,
		"FLUXO_ACTIVE_SITE_PATH": activeSitePath,
		"FLUXO_DEPLOY_PATH":      deployPath,
		"FLUXO_WEB_ROOT":         resolvedWebRoot,
		"FLUXO_BRANCH":           branch,
		"FLUXO_REPO":             repoURL,
		"FLUXO_DOMAIN":           domain,
		"FLUXO_APP_TYPE":         appType,
		"FLUXO_APP_PORT":         strconv.Itoa(appPort),
		"FLUXO_RELEASE_ID":       releaseID,
	}
	if managed {
		envMap["FLUXO_MANAGED_LIFECYCLE"] = "1"
	}
	if appType == laravelgo.AppType {
		helper, helperErr := os.Executable()
		if helperErr != nil {
			failDeployment(deployID, "Could not locate the Go deployment helper.", "")
			return
		}
		envMap["FLUXO_GO_HELPER"] = helper
		envMap["FLUXO_GO_COMPILER"] = goSelection.Compiler
		envMap["FLUXO_GO_VERSION"] = goSelection.Version
		envMap["PATH"] = goBuildPath
	}
	if managed && strategy == "zero-downtime" {
		envMap["FLUXO_RELEASE_DIRECTORY"] = deployPath
	}
	if appType == "node" {
		envMap["FLUXO_NODE_PRESET"] = nodePreset
		envMap["FLUXO_NODE_MODE"] = nodeMode
		envMap["FLUXO_PACKAGE_MANAGER"] = packageManager
		envMap["FLUXO_NODE_INSTALL_COMMAND"] = site.PackageInstallCommand(packageManager)
		envMap["FLUXO_NODE_BUILD_COMMAND"] = buildCommand
		envMap["FLUXO_NODE_START_COMMAND"] = site.RenderNodeStartCommand(startCommand, appPort)
		envMap["FLUXO_STATIC_OUTPUT_DIR"] = staticOutputDir
	}
	if appType == "python" {
		envMap["FLUXO_PYTHON_PRESET"] = pythonPreset
		envMap["FLUXO_PYTHON_ENTRYPOINT"] = pythonEntrypoint
		envMap["FLUXO_APP_DIRECTORY"] = appDirectory
		envMap["FLUXO_PACKAGE_MANAGER"] = packageManager
		envMap["FLUXO_PYTHON_INSTALL_COMMAND"] = site.PythonInstallCommand(packageManager)
		envMap["FLUXO_PYTHON_BUILD_COMMAND"] = buildCommand
		envMap["FLUXO_PYTHON_START_COMMAND"] = site.RenderPythonStartCommand(startCommand, appPort)
	}

	if targetCommitHash != "" {
		envMap["FLUXO_TARGET_COMMIT"] = targetCommitHash
	}
	if exposeEnv && appType != laravelrust.AppType {
		if envErr := exposeSiteEnvironment(filepath.Join(sitePath, ".env"), envMap); envErr != nil {
			reason := "Unable to expose the site environment: " + envErr.Error()
			failDeployment(deployID, reason, "")
			return
		}
	}

	if !managed && (appType == "php" || appType == "laravel" || appType == "wordpress") && phpVer != "" {
		script += "\n\nsudo systemctl reload php$FLUXO_PHP_VERSION-fpm\n"
	}
	if !managed {
		script += "\necho \"Deployment complete.\"\n"
	}

	previousCurrent := ""
	if managed && strategy == "zero-downtime" {
		previousCurrent, _ = currentReleaseTarget(sitePath)
	}

	// 4. Run deployment script and managed hooks within the documented limit.
	deadline := 10 * time.Minute
	switch appType {
	case laravelgo.AppType:
		deadline = goBuildDeadline
	case laravelrust.AppType:
		deadline = 10*time.Minute + rustBuildDeadline + 3*time.Minute
	}
	deployCtx, cancelDeployment := context.WithTimeout(parent, deadline)
	defer cancelDeployment()
	applicationCommands := ""
	if managed {
		applicationCommands = NormalizeApplicationCommands(appType, deployScript, hasDatabase)
		if applicationCommands != deployScript {
			// Persist only a recognized old platform default. User-edited scripts
			// never enter this branch and remain byte-for-byte unchanged.
			if _, updateErr := database.DB.Exec("UPDATE sites SET deploy_script = ? WHERE id = ? AND deploy_script = ? AND deploy_script_mode = ?", applicationCommands, siteID, deployScript, ScriptModeManaged); updateErr != nil {
				log.Printf("Failed to persist upgraded deployment commands for site %d: %v", siteID, updateErr)
			}
		}
	}
	var output string
	if appType == laravelrust.AppType {
		build := runProtectedRustBuild
		if len(rustBuild) != 0 {
			build = rustBuild[0]
		}
		output, err = buildLaravelRust(deployCtx, siteID, deployID, sitePath, rustInputs.compiler, privKeyPath, applicationCommands, envMap, runScript, build)
	} else if appType == laravelgo.AppType {
		// Inspect the confirmed checkout before any dependency, frontend or
		// compiler work, including after a repository-driven version change.
		output, err = runScript(deployCtx, siteID, deployID, managedStandardCheckout(laravelgo.VerifyCheckout), "", privKeyPath, envMap, Broadcaster)
		if err == nil {
			var requirements laravelgo.Requirements
			requirements, err = laravelgo.SourceRequirements(sitePath)
			if err == nil {
				err = requirements.Check(goSelection.Version)
			}
			if err == nil {
				envMap["GOWORK"] = "off"
				if requirements.Workspace {
					envMap["GOWORK"] = filepath.Join(sitePath, "go.work")
				}
				err = laravelgo.ValidateFrontendTools(deployCtx, sitePath, goBuildPath)
			}
			if err == nil {
				envMap["GOENV"], envMap["GOTOOLCHAIN"], envMap["GOROOT"], envMap["GOFLAGS"] = "off", "local", "", ""
				err = laravelgo.RecordCompilerSelection(deployCtx, database.DB, deployID, goSelection)
			}
		}
		if err == nil {
			stage := generateLaravelGoBuildPhase()
			var stagedOutput string
			stagedOutput, err = runGoBuild(deployCtx, siteID, deployID, stage, applicationCommands, privKeyPath, envMap, Broadcaster)
			output += stagedOutput
		}
	} else {
		output, err = runScript(deployCtx, siteID, deployID, script, applicationCommands, privKeyPath, envMap, Broadcaster)
	}

	// Read the attempted release before failure handling can restore current
	// or remove the candidate directory.
	var commitHash, commitMessage, commitAuthor string
	gitPath := sitePath
	if strategy == "zero-downtime" {
		switch {
		case managed:
			gitPath = deployPath
		case err == nil:
			gitPath = filepath.Join(sitePath, "current")
		default:
			gitPath = ""
		}
	}
	if repo != "" && gitPath != "" {
		if appType == laravelrust.AppType {
			probe := func(args ...string) (string, error) {
				return syscmd.RunApplicationProbeEnv(deployCtx, 5*time.Second, "fluxo", gitPath, []string{"GIT_CONFIG_NOSYSTEM=1"}, "/usr/bin/git", args...)
			}
			commitHash, commitMessage, commitAuthor = rustGitMetadata(probe)
		} else {
			commitLog, _ := syscmd.RunEnvAsUser(context.Background(), 5*time.Second, "fluxo", []string{"HOME=/home/fluxo"}, "git", "-C", gitPath, "log", "-1", "--format=%H|%s|%an")
			parts := strings.SplitN(strings.TrimSpace(commitLog), "|", 3)
			if len(parts) == 3 {
				commitHash = parts[0]
				commitMessage = parts[1]
				commitAuthor = parts[2]
			} else {
				commitHash = strings.TrimSpace(commitLog)
			}
		}
	}
	status := "success"
	failureReason := ""
	if err != nil {
		status = "failed"
		failureReason = err.Error()
		if managed && strategy == "zero-downtime" {
			if managedReleaseIsActive(sitePath, releaseID) {
				output += "\nThe deployment phase failed after activation; restoring the previous release.\n"
				if rollbackErr := rollbackManagedActivation(sitePath, previousCurrent, releaseID, deployID, siteID); rollbackErr != nil {
					output += "Rollback incomplete: " + rollbackErr.Error() + "\n"
				}
			} else {
				cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 30*time.Second)
				if cleanupErr := removeManagedRelease(cleanupCtx, sitePath, releaseID); cleanupErr != nil {
					output += "\nWarning: failed release cleanup was incomplete: " + cleanupErr.Error() + "\n"
				}
				cancelCleanup()
			}
		}
	} else if managed {
		hookCtx := deployCtx
		cancelHook := func() {}
		if appType == laravelrust.AppType {
			hookCtx, cancelHook = context.WithTimeout(deployCtx, 3*time.Minute)
		}
		hookOutput, hookErr := runManagedRuntimeHooks(hookCtx, siteID, deployID, strategy, appType, nodeMode, appPort, privKeyPath, envMap)
		cancelHook()
		output += hookOutput
		if hookErr == nil && deployCtx.Err() != nil {
			hookErr = fmt.Errorf("deployment deadline reached: %w", deployCtx.Err())
		}
		if hookErr != nil {
			status = "failed"
			failureReason = hookErr.Error()
			output += "\nManaged runtime hook failed: " + hookErr.Error() + "\n"
			if strategy == "zero-downtime" {
				if rollbackErr := rollbackManagedActivation(sitePath, previousCurrent, releaseID, deployID, siteID); rollbackErr != nil {
					output += "Rollback incomplete: " + rollbackErr.Error() + "\n"
				} else if previousCurrent == "" {
					output += "Deactivated the failed first release.\n"
				} else {
					output += "Restored the previous release after a runtime hook failure.\n"
				}
			}
		}
		if strategy == "zero-downtime" && status == "success" {
			cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 30*time.Second)
			cleanupErr := cleanupManagedReleases(cleanupCtx, sitePath, 5)
			cancelCleanup()
			if cleanupErr != nil {
				output += "\nWarning: unable to clean old releases: " + cleanupErr.Error() + "\n"
			}
		}
	} else if (appType == "node" && nodeMode == "server") || appType == "python" {
		daemonName := "Node.js"
		appLabel := "Node.js"
		if appType == "python" {
			daemonName = "Python"
			appLabel = "Python"
		}
		if restartErr := restartNamedDaemon(context.Background(), siteID, daemonName); restartErr != nil {
			status = "failed"
			failureReason = restartErr.Error()
			output += "\nFailed to restart " + appLabel + " daemon: " + restartErr.Error() + "\n"
		} else if healthErr := waitForTCP(context.Background(), appPort); healthErr != nil {
			status = "failed"
			failureReason = healthErr.Error()
			output += "\n" + appLabel + " application health check failed: " + healthErr.Error() + "\n"
		}
	}

	if appType == laravelrust.AppType {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := cleanLaravelRustRelease(cleanupCtx, sitePath, releaseID, status == "success"); err != nil {
			output += "\nWarning: Rust release cleanup was incomplete: " + err.Error() + "\n"
		}
		cancel()
	}

	if status == "failed" && failureReason != "" && !strings.Contains(output, failureReason) {
		output += "\nError: " + failureReason + "\n"
	}
	if managed {
		if status == "success" {
			output += "\nDeployment completed successfully.\n"
		} else {
			output += "\nDeployment finished with errors.\n"
		}
	}

	finishedAt := time.Now().UTC()
	if err := recordDeploymentResult(deployID, deploymentResult{
		status: status, output: output, failureReason: failureReason,
		metadata: &deploymentMetadata{commitHash: commitHash, commitMessage: commitMessage, commitAuthor: commitAuthor, branch: branch},
	}, finishedAt); err != nil {
		log.Printf("Failed to finalize deployment %d: %v", deployID, err)
	}
	if managed && Broadcaster != nil {
		if status == "success" {
			Broadcaster.BroadcastLog(siteID, deployID, "Deployment completed successfully.\n")
		} else {
			Broadcaster.BroadcastLog(siteID, deployID, "Deployment finished with errors.\n")
		}
	}
	scheduleDeploymentLogCleanup(siteID, deployID)

	// Logging activity
	database.DB.Exec("INSERT INTO activity (site_id, type, summary) VALUES (?, ?, ?)", siteID, "deployment", "Deployment #"+strconv.FormatInt(deployID, 10)+" "+status)
}

func scheduleDeploymentLogCleanup(siteID int, deployID int64) {
	broadcaster := Broadcaster
	if broadcaster == nil {
		return
	}
	time.AfterFunc(10*time.Minute, func() {
		broadcaster.ClearLog(siteID, deployID)
	})
}

func rollbackManagedActivation(sitePath, previousCurrent, releaseID string, deployID int64, siteID int) error {
	if previousCurrent != "" {
		if err := restoreCurrentRelease(sitePath, previousCurrent, deployID); err != nil {
			return err
		}
	} else {
		currentPath := filepath.Join(sitePath, "current")
		target, err := os.Readlink(currentPath)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(sitePath, target)
		}
		expected := filepath.Join(sitePath, "releases", releaseID)
		if filepath.Clean(target) != filepath.Clean(expected) {
			return fmt.Errorf("current does not point to the failed release")
		}
		if err := os.Remove(currentPath); err != nil {
			return err
		}
	}

	rollbackCtx, cancelRollback := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancelRollback()
	if previousCurrent != "" {
		if err := restartSiteDaemonsAfterRollback(rollbackCtx, siteID); err != nil {
			return fmt.Errorf("release restored, but a background process failed to restart: %w", err)
		}
	} else if err := stopSiteDaemonsAfterFailedFirstRelease(rollbackCtx, siteID); err != nil {
		return fmt.Errorf("failed first release was deactivated, but a background process failed to stop: %w", err)
	}
	if err := removeManagedRelease(rollbackCtx, sitePath, releaseID); err != nil {
		return fmt.Errorf("release restored, but failed release cleanup failed: %w", err)
	}
	return nil
}

func managedReleaseIsActive(sitePath, releaseID string) bool {
	target, err := os.Readlink(filepath.Join(sitePath, "current"))
	if err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(sitePath, target)
	}
	expected := filepath.Join(sitePath, "releases", releaseID)
	return filepath.Clean(target) == filepath.Clean(expected)
}

// RemoveQueue deletes the queue entry for a site. Safe to call after site deletion.
func RemoveQueue(siteID int) {
	queuesMu.Lock()
	delete(queues, siteID)
	queuesMu.Unlock()
}
