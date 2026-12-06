package deploy

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/laravelgoruntime"
)

// The build phase runs separately from checkout. It must keep strict failure
// handling in its own shell so failed application commands cannot be hidden by
// a successful command-inventory capture or reach activation.
func generateLaravelGoBuildPhase() string {
	return "set -Eeuo pipefail\ncd \"$FLUXO_SITE_PATH\"\n" + managedApplicationPhase(laravelgo.PrepareRelease, laravelgo.CaptureCommands)
}

func runLaravelGoRuntimeHook(ctx context.Context, siteID int, deploymentID int64, key string, env map[string]string) (string, error) {
	config, err := laravelgoruntime.Load(siteID)
	if err != nil {
		return "", err
	}
	release := filepath.Join(config.Path, ".fluxo-go", "releases", env["FLUXO_RELEASE_ID"])
	capabilities, err := laravelgo.DetectCapabilities(release)
	if !capabilities.Detected {
		return "", errors.New("candidate is not a Go binary with an unreplaced go.laravel.com dependency")
	}
	if err != nil || !capabilities.InventoryRecorded {
		return "", errors.New("candidate did not produce a supported Laravel Go command inventory")
	}
	compiler := laravelgo.ArtifactCompiler(filepath.Join(release, "app"))
	if compiler != env["FLUXO_GO_VERSION"] {
		return "", errors.New("candidate was not built by the site's selected Go compiler")
	}
	if err := laravelgo.RecordVerifiedCompiler(database.DB, deploymentID, compiler); err != nil {
		return "", err
	}
	var schedulers int
	if err := database.DB.QueryRow("SELECT COUNT(*) FROM crons WHERE site_id=? AND name=?", siteID, laravelgo.SchedulerName).Scan(&schedulers); err != nil {
		return "", err
	}
	if (schedulers > 0 && !capabilities.Scheduler) ||
		(laravelgoruntime.HasRole(siteID, laravelgo.QueueKind) && !capabilities.QueueWorker) ||
		(laravelgo.InMaintenance(config.Path) && !capabilities.Maintenance) {
		return "", errors.New("candidate lacks a Laravel Go command required by an enabled feature")
	}
	previous, err := laravelgoruntime.Previous(config)
	if err != nil {
		return "", err
	}
	if err := laravelgoruntime.EnsureApp(ctx, siteID); err != nil {
		return "", err
	}
	if err := laravelgoruntime.StopRoles(ctx, siteID); err != nil {
		return "", fmt.Errorf("stop Laravel Go processes before activation: %w", err)
	}
	output := "\n[managed] Controlled Laravel Go restart; requests may be briefly unavailable.\n"
	activateOutput, activateErr := RunScript(ctx, siteID, deploymentID, laravelgo.ActivateRelease, "", key, env, Broadcaster)
	output += activateOutput
	if activateErr == nil {
		activateErr = laravelgoruntime.StartRoles(ctx, siteID)
	}
	if activateErr == nil {
		return output + "[managed] Laravel Go HTTP health check passed.\n", nil
	}

	// Recovery gets its own bound even if the failed deploy consumed its deadline.
	recovery, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := laravelgoruntime.StopRoles(recovery, siteID); err != nil {
		return output, errors.Join(activateErr, fmt.Errorf("stop failed Go runtime: %w", err))
	}
	recoveryEnv := make(map[string]string, len(env)+1)
	for k, v := range env {
		recoveryEnv[k] = v
	}
	recoveryEnv["FLUXO_GO_PREVIOUS_RELEASE"] = previous
	restoreOutput, restoreErr := RunScript(recovery, siteID, deploymentID, laravelgo.RestoreRelease, "", key, recoveryEnv, Broadcaster)
	output += restoreOutput
	if restoreErr == nil {
		if previous != "" {
			restoreErr = laravelgoruntime.StartRoles(recovery, siteID)
		} else {
			restoreErr = laravelgoruntime.DisableRoles(recovery, siteID)
		}
	}
	if restoreErr != nil {
		return output, errors.Join(activateErr, fmt.Errorf("Laravel Go runtime recovery incomplete: %w", restoreErr))
	}
	if previous == "" {
		return output + "[managed] Disabled the failed first Laravel Go release. Database migrations were not reversed.\n", activateErr
	}
	return output + "[managed] Restored the previous Laravel Go runtime artifact; database migrations were not reversed.\n", activateErr
}
