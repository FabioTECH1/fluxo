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
	schedulers, err := goSchedulerContracts(ctx, siteID, config.Path)
	if err != nil {
		return "", err
	}
	previousScheduler, err := laravelgo.AcceptedSchedulerRelease(config.Path)
	if err != nil {
		return "", err
	}
	if schedulers > 0 && previousScheduler == "" {
		return "", errors.New("disable the Go Scheduler, deploy once, then enable Scheduler again to finish upgrading its release selection")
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
		var schedulerOutput string
		schedulerOutput, activateErr = RunScript(ctx, siteID, deploymentID, laravelgo.AcceptSchedulerRelease, "", key, env, Broadcaster)
		output += schedulerOutput
		if activateErr == nil {
			return output + "[managed] Laravel Go HTTP health check passed.\n", nil
		}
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
	recoveryEnv["FLUXO_GO_SCHEDULER_PREVIOUS_RELEASE"] = previousScheduler
	restoreOutput, restoreErr := RunScript(recovery, siteID, deploymentID, laravelgo.RestoreRelease, "", key, recoveryEnv, Broadcaster)
	output += restoreOutput
	if restoreErr == nil {
		var schedulerOutput string
		schedulerOutput, restoreErr = RunScript(recovery, siteID, deploymentID, laravelgo.RestoreSchedulerRelease, "", key, recoveryEnv, Broadcaster)
		output += schedulerOutput
	}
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

// A retained guarded job carries its exact command. Never silently republish a
// predecessor pointing at provisional current or retire a same-named custom
// job. Its owner can disable it, deploy once, and enable the new contract.
func goSchedulerContracts(ctx context.Context, siteID int, path string) (int, error) {
	current, previous := laravelgo.SchedulerCommand(path), laravelgo.LegacySchedulerCommand(path)
	rows, err := database.DB.QueryContext(ctx, `SELECT command,expression,user FROM crons
		WHERE site_id=? AND (name=? OR command IN (?,?))`, siteID, laravelgo.SchedulerName, current, previous)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var command, expression, user string
		if err := rows.Scan(&command, &expression, &user); err != nil {
			return 0, err
		}
		if command == previous {
			return 0, errors.New("disable the Go Scheduler, deploy once, then enable Scheduler again to finish upgrading its release selection")
		}
		if command != current || expression != "* * * * *" || user != "fluxo" {
			return 0, errors.New("the Go Scheduler entry was changed; review its scheduled job before deploying")
		}
		count++
	}
	return count, rows.Err()
}
