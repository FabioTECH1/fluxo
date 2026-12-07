package laravelgo

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"fluxo/internal/services/gotoolchain"
	"fluxo/internal/services/packages"
)

type DeploymentTarget struct {
	Commit   string
	Compiler Selection
	Rollback bool
}

var errRollbackCompilerIdentity = errors.New("this Go deployment has no exact saved compiler identity; deploy its commit with a verified compiler, then select the new deployment for rollback")

func validDeploymentCommit(hash string) bool {
	if len(hash) != 40 && len(hash) != 64 {
		return false
	}
	_, err := hex.DecodeString(hash)
	return err == nil && strings.ToLower(hash) == hash
}

func decodeDeploymentSelection(raw string) (Selection, error) {
	var selection Selection
	if err := json.Unmarshal([]byte(raw), &selection); err != nil {
		return selection, err
	}
	digest, err := hex.DecodeString(selection.SHA256)
	if err != nil || len(digest) != 32 || strings.ToLower(selection.SHA256) != selection.SHA256 ||
		!gotoolchain.CompatibleVersion(selection.Version) || !filepath.IsAbs(selection.Compiler) || filepath.Clean(selection.Compiler) != selection.Compiler {
		return Selection{}, errRollbackCompilerIdentity
	}
	switch selection.Source {
	case "managed":
		if selection.Compiler != gotoolchain.Compiler(selection.Version) {
			return Selection{}, errors.New("the deployment's managed Go compiler identity is inconsistent")
		}
	case "configured", "path":
	default:
		return Selection{}, errors.New("the deployment has an unsupported Go compiler source")
	}
	return selection, nil
}

// ReadDeploymentTarget must succeed before checkout. A rollback never falls
// through to the current branch or current site compiler when its binding is
// absent, unreadable or no longer describes the selected successful build.
func ReadDeploymentTarget(ctx context.Context, db *sql.DB, siteID int, deploymentID int64) (DeploymentTarget, error) {
	var target DeploymentTarget
	var trigger, sourceHash, sourceStatus, selected, version string
	var sourceID, sourceSite, verified int
	err := db.QueryRowContext(ctx, `SELECT COALESCE(d.trigger_source,'manual'),COALESCE(d.target_commit_hash,''),
		COALESCE(t.target_id,0),COALESCE(src.site_id,0),COALESCE(src.commit_hash,''),COALESCE(src.status,''),
		COALESCE(c.version,''),COALESCE(c.verified,0),COALESCE(pin.selection,'')
		FROM deployments d
		LEFT JOIN go_rollback_targets t ON t.deployment_id=d.id
		LEFT JOIN deployments src ON src.id=t.target_id
		LEFT JOIN go_deployment_compilers c ON c.deployment_id=src.id
		LEFT JOIN go_deployment_selections pin ON pin.deployment_id=src.id
		WHERE d.id=? AND d.site_id=?`, deploymentID, siteID).
		Scan(&trigger, &target.Commit, &sourceID, &sourceSite, &sourceHash, &sourceStatus, &version, &verified, &selected)
	if err != nil {
		return target, err
	}
	if trigger == "rollback" {
		if sourceID == 0 || sourceSite != siteID || sourceStatus != "success" || verified != 1 || !validDeploymentCommit(target.Commit) || target.Commit != sourceHash {
			return target, errors.New("Go rollback requires an exact retained successful deployment and compiler")
		}
		target.Compiler, err = decodeDeploymentSelection(selected)
		if err != nil {
			return target, err
		}
		if target.Compiler.Version != version {
			return target, errors.New("Go rollback compiler records disagree")
		}
		target.Rollback = true
		return target, nil
	}
	if trigger != "manual" && trigger != "github_webhook" {
		return target, errors.New("unknown Laravel Go deployment trigger")
	}
	if sourceID != 0 || target.Commit != "" {
		return target, errors.New("ordinary Go deployment unexpectedly has a rollback target")
	}
	return target, nil
}

// RecordCompilerSelection stores the full selected executable identity next to
// the pre-existing version observation in a single transaction. Older version-
// only history remains readable but cannot authorize an exact rollback.
func RecordCompilerSelection(ctx context.Context, db *sql.DB, deploymentID int64, selected Selection) error {
	raw, err := json.Marshal(selected)
	if err != nil {
		return err
	}
	if _, err := decodeDeploymentSelection(string(raw)); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO go_deployment_compilers(deployment_id,version) VALUES(?,?)", deploymentID, selected.Version); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO go_deployment_selections(deployment_id,selection) VALUES(?,?)", deploymentID, string(raw)); err != nil {
		return err
	}
	return tx.Commit()
}

func EnqueueRollback(ctx context.Context, db *sql.DB, siteID, targetID int) error {
	unlock, err := packages.GoBuild(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	return enqueueRollback(ctx, db, siteID, targetID, Selection.Validate)
}

func enqueueRollback(ctx context.Context, db *sql.DB, siteID, targetID int, ready func(Selection) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var hash, branch, raw, version string
	err = tx.QueryRowContext(ctx, `SELECT d.commit_hash,COALESCE(d.branch,''),pin.selection,c.version
		FROM deployments d JOIN sites s ON s.id=d.site_id
		JOIN go_deployment_compilers c ON c.deployment_id=d.id AND c.verified=1
		JOIN go_deployment_selections pin ON pin.deployment_id=d.id
		WHERE d.id=? AND d.site_id=? AND d.status='success' AND s.app_type='laravel-go'
		AND COALESCE(s.deletion_status,'')=''`, targetID, siteID).Scan(&hash, &branch, &raw, &version)
	if err != nil {
		return errors.Join(errRollbackCompilerIdentity, err)
	}
	selected, err := decodeDeploymentSelection(raw)
	if err != nil {
		return err
	}
	if !validDeploymentCommit(hash) || selected.Version != version {
		return errors.New("the selected Go deployment identity is inconsistent")
	}
	if err := ready(selected); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO deployments(site_id,status,trigger_source,target_commit_hash,branch) VALUES(?,'pending','rollback',?,?)", siteID, hash, branch)
	if err != nil {
		return err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO go_rollback_targets(deployment_id,target_id) VALUES(?,?)", id, targetID); err != nil {
		return err
	}
	return tx.Commit()
}

func CompilerHasPendingRollback(ctx context.Context, db *sql.DB, version string) (bool, error) {
	var referenced bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM go_rollback_targets t JOIN deployments d ON d.id=t.deployment_id
		JOIN go_deployment_compilers c ON c.deployment_id=t.target_id
		WHERE d.status IN ('pending','running') AND c.version=?)`, version).Scan(&referenced)
	return referenced, err
}
