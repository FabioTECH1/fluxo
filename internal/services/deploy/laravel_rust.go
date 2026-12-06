package deploy

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelgoruntime"
	"fluxo/internal/services/laravelrust"
)

type rustDeploymentInputs struct {
	commit   string
	compiler string
}

func rustDeploymentTarget(db *sql.DB, siteID int, deploymentID int64) (rustDeploymentInputs, error) {
	var target rustDeploymentInputs
	var trigger, sourceHash, status, rollbackCompiler, siteCompiler string
	var sourceID, sourceSite int
	err := db.QueryRow(`SELECT COALESCE(d.trigger_source,'manual'),COALESCE(d.target_commit_hash,''),
		COALESCE(t.target_id,0),COALESCE(src.site_id,0),COALESCE(src.commit_hash,''),COALESCE(src.status,''),COALESCE(c.version,''),COALESCE(pin.version,'')
		FROM deployments d
		LEFT JOIN rust_rollback_targets t ON t.deployment_id=d.id
		LEFT JOIN deployments src ON src.id=t.target_id
		LEFT JOIN rust_deployment_compilers c ON c.deployment_id=src.id
		LEFT JOIN rust_site_compilers pin ON pin.site_id=d.site_id
		WHERE d.id=? AND d.site_id=?`, deploymentID, siteID).
		Scan(&trigger, &target.commit, &sourceID, &sourceSite, &sourceHash, &status, &rollbackCompiler, &siteCompiler)
	if err != nil {
		return target, err
	}
	if trigger == "rollback" {
		if sourceID == 0 || sourceSite != siteID || status != "success" || !validRustCommit(target.commit) || target.commit != sourceHash || !laravelrust.ValidVersion(rollbackCompiler) {
			return target, errors.New("rollback requires an exact retained deployment and compiler")
		}
		target.compiler = rollbackCompiler
		return target, nil
	}
	if trigger != "manual" && trigger != "github_webhook" {
		return target, errors.New("unknown Laravel Rust deployment trigger")
	}
	if sourceID != 0 || target.commit != "" {
		return target, errors.New("ordinary Rust deployment unexpectedly has a rollback target")
	}
	if !laravelrust.ValidVersion(siteCompiler) {
		return target, errors.New("select a Rust compiler in site settings")
	}
	target.compiler = siteCompiler
	return target, nil
}

func validRustCommit(hash string) bool {
	if len(hash) != 40 && len(hash) != 64 {
		return false
	}
	_, err := hex.DecodeString(hash)
	return err == nil && strings.ToLower(hash) == hash
}

func rustGitMetadata(probe func(...string) (string, error)) (hash, message, author string) {
	id, err := probe("rev-parse", "--verify", "HEAD")
	if err != nil || !validRustCommit(strings.TrimSpace(id)) {
		return "", "", ""
	}
	hash = strings.TrimSpace(id)
	metadata, err := probe("log", "--no-notes", "--no-show-signature", "-1", "--format=%s%x00%an", hash)
	if err == nil {
		message, author, _ = strings.Cut(strings.TrimSpace(metadata), "\x00")
	}
	return hash, message, author
}

func buildLaravelRust(ctx context.Context, siteID int, deploymentID int64, path, version, key, commands string, env map[string]string, checkout, build deploymentScriptRunner) (string, error) {
	if !laravelrust.ValidVersion(version) {
		return "", errors.New("Rust deployment lacks an admitted compiler")
	}
	checkoutCtx, cancelCheckout := context.WithTimeout(ctx, 10*time.Minute)
	output, err := checkout(checkoutCtx, siteID, deploymentID, managedStandardCheckout(laravelrust.VerifyCheckout()), "", key, env, Broadcaster)
	cancelCheckout()
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return output, err
	}
	if err := laravelrust.NativeLinkerReady(ctx); err != nil {
		return output, err
	}
	if err := laravelrust.Ready(ctx, version); err != nil {
		if ctx.Err() != nil {
			return output, ctx.Err()
		}
		return output, laravelrust.ToolchainConflict(version)
	}
	if err := laravelrust.CheckToolchainChannel(path, version); err != nil {
		return output, err
	}
	url, err := laravelrust.EnvValue(path, "DATABASE_URL")
	if err != nil {
		return output, errors.New("could not read Laravel Rust environment")
	}
	driver, err := laravelrust.DatabaseFeature(url)
	if err != nil {
		return output, err
	}
	ssr, err := laravelrust.EnvValue(path, "INERTIA_SSR")
	if err != nil {
		return output, err
	}
	target, _, err := laravelrust.HostTarget()
	if err != nil {
		return output, err
	}
	helper, err := os.Executable()
	if err != nil {
		return output, err
	}
	env["FLUXO_RUST_HELPER"] = helper
	env["FLUXO_RUST_BIN"] = laravelrust.CompilerBin(version)
	env["FLUXO_RUST_VERSION"] = version
	env["FLUXO_RUST_TARGET"] = target
	env["FLUXO_RUST_DATABASE_FEATURE"] = driver
	enabled, err := laravelrust.SSREnabled(ssr)
	if err != nil {
		return output, err
	}
	env["FLUXO_RUST_SSR"] = strconv.FormatBool(enabled)
	buildCtx, cancel := context.WithTimeout(ctx, rustBuildDeadline)
	defer cancel()
	stage := "set -Eeuo pipefail\ncd \"$FLUXO_SITE_PATH\"\n" + managedApplicationPhase(laravelrust.PrepareRelease, laravelrust.CaptureCommands)
	staged, err := build(buildCtx, siteID, deploymentID, stage, commands, key, env, Broadcaster)
	return output + staged, err
}

func runLaravelRustRuntimeHook(ctx context.Context, siteID int, deploymentID int64, key string, env map[string]string) (string, error) {
	config, err := laravelgoruntime.Load(siteID)
	if err != nil {
		return "", err
	}
	path, err := laravelrust.CandidateRelease(config.Path, env["FLUXO_RELEASE_ID"])
	if err != nil {
		return "", err
	}
	capabilities, err := laravelrust.InspectRelease(path)
	if err != nil {
		return "", err
	}
	var schedulers int
	if err := database.DB.QueryRow("SELECT COUNT(*) FROM rust_site_schedulers WHERE site_id=?", siteID).Scan(&schedulers); err != nil {
		return "", err
	}
	worker, err := laravelgoruntime.RoleEnabled(siteID, laravelrust.QueueKind)
	if err != nil {
		return "", err
	}
	if (schedulers > 0 && !capabilities.Scheduler) || (worker && !capabilities.QueueWorker) {
		return "", errors.New("candidate lacks a Laravel Rust command required by an enabled feature")
	}
	digest, err := laravelrust.ArtifactDigest(ctx, path)
	if err != nil {
		return "", err
	}
	if err := laravelrust.RecordDeployment(database.DB, deploymentID, env["FLUXO_RUST_VERSION"], digest, capabilities.Version); err != nil {
		return "", err
	}
	previous, err := laravelgoruntime.Previous(config)
	if err != nil {
		return "", err
	}
	schedulerPrevious, schedulerErr := os.Readlink(filepath.Join(config.Path, laravelrust.ReleaseDirectory, "scheduler-current"))
	if schedulerErr != nil && !os.IsNotExist(schedulerErr) {
		return "", schedulerErr
	}
	if schedulerPrevious != "" {
		id, ok := strings.CutPrefix(schedulerPrevious, "releases/")
		if !ok {
			return "", errors.New("invalid accepted Rust Scheduler release")
		}
		if _, err := laravelrust.CandidateRelease(config.Path, id); err != nil {
			return "", err
		}
	}
	if previous != "" {
		if _, err := laravelrust.ActiveRelease(config.Path); err != nil {
			return "", err
		}
	}
	if err := laravelgoruntime.EnsureApp(ctx, siteID); err != nil {
		return "", err
	}
	if err := laravelgoruntime.StopRoles(ctx, siteID); err != nil {
		recovery, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if previous != "" {
			err = errors.Join(err, laravelgoruntime.StartRoles(recovery, siteID))
		}
		return "", fmt.Errorf("stop Laravel Rust processes: %w", err)
	}
	output := "\n[managed] Controlled Laravel Rust restart. Requests may be briefly unavailable.\n"
	activate, failed := RunScript(ctx, siteID, deploymentID, laravelrust.ActivateRelease(), "", key, env, Broadcaster)
	output += activate
	if failed == nil {
		failed = laravelgoruntime.StartRoles(ctx, siteID)
	}
	if failed == nil {
		schedulerOutput, err := RunScript(ctx, siteID, deploymentID, laravelrust.AcceptSchedulerRelease, "", key, env, Broadcaster)
		output += schedulerOutput
		if err == nil {
			return output + "[managed] Laravel Rust HTTP health check passed.\n", nil
		}
		failed = err
	}

	recovery, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := laravelgoruntime.StopRoles(recovery, siteID); err != nil {
		return output, errors.Join(failed, err)
	}
	env["FLUXO_RUST_PREVIOUS_RELEASE"] = previous
	env["FLUXO_RUST_PREVIOUS_SCHEDULER"] = schedulerPrevious
	restore, restoreErr := RunScript(recovery, siteID, deploymentID, laravelrust.RestoreRelease(), "", key, env, Broadcaster)
	output += restore
	if restoreErr == nil {
		if previous != "" {
			restoreErr = laravelgoruntime.StartRoles(recovery, siteID)
		} else {
			restoreErr = laravelgoruntime.DisableRoles(recovery, siteID)
		}
	}
	if restoreErr != nil {
		return output, errors.Join(failed, fmt.Errorf("Laravel Rust runtime recovery incomplete: %w", restoreErr))
	}
	return output + "[managed] Restored the previous runtime state. Database migrations were not reversed.\n", failed
}

func cleanLaravelRustRelease(ctx context.Context, sitePath, release string, successful bool) error {
	root := filepath.Join(sitePath, laravelrust.ReleaseDirectory)
	if successful {
		return cleanupManagedReleases(ctx, root, 5)
	}
	if _, err := laravelrust.CandidateRelease(sitePath, release); err != nil {
		return nil
	}
	active, err := os.Readlink(laravelrust.RuntimePath(sitePath))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if active == "releases/"+release {
		return nil
	}
	return removeManagedRelease(ctx, root, release)
}
