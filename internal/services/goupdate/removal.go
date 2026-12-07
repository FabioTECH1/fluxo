package goupdate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/gotoolchain"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/packages"
)

func checkRemovalReferences(ctx context.Context, target, current string, sites []Site) error {
	if target == current {
		return errors.New("this Go compiler is the default for new sites")
	}
	var active, previous string
	err := database.DB.QueryRowContext(ctx, "SELECT version,previous FROM go_toolchain_default WHERE id=1").Scan(&active, &previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	switch {
	case target == active:
		return errors.New("this Go compiler is the saved server default")
	case target == previous:
		return errors.New("this Go compiler is retained as the previous server default")
	case target == gotoolchain.BootstrapVersion && gotoolchain.BootstrapSelected():
		return errors.New("this Go compiler is retained for server bootstrap recovery")
	case laravelgo.ConfiguresCompiler(gotoolchain.Compiler(target)):
		return errors.New("this Go compiler is referenced by the server's Go configuration")
	}
	for _, site := range sites {
		if target == site.Version {
			return fmt.Errorf("this Go compiler is selected by %s", site.Domain)
		}
		if target == site.Previous {
			return fmt.Errorf("this Go compiler is retained for recovery by %s", site.Domain)
		}
	}
	// Pins also protect sites that are in the process of being deleted.
	var domain string
	err = database.DB.QueryRowContext(ctx, `SELECT s.domain FROM go_site_compilers c JOIN sites s ON s.id=c.site_id
		WHERE json_extract(c.selection,'$.version')=? OR json_extract(NULLIF(c.previous,''),'$.version')=? LIMIT 1`, target, target).Scan(&domain)
	if err == nil {
		return fmt.Errorf("this Go compiler still has a site or recovery selection for %s", domain)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if referenced, err := laravelgo.CompilerHasPendingRollback(ctx, database.DB, target); err != nil {
		return err
	} else if referenced {
		return errors.New("this Go compiler is retained by a pending or running rollback")
	}
	if referenced, err := laravelgo.CompilerHasAcceptedScheduler(ctx, database.DB, target); err != nil {
		return err
	} else if referenced {
		return errors.New("this Go compiler is retained by an accepted Scheduler release")
	}
	if err := checkBuilds(0); err != nil {
		return err
	}
	var reviewed bool
	err = database.DB.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM go_toolchain_plans p LEFT JOIN go_toolchain_operations o ON o.plan_id=p.id
		WHERE (o.status='running' OR (o.id IS NULL AND p.expires_at>?))
		AND json_extract(p.payload,'$.request.action') IN ('install','select','restore','default')
		AND (json_extract(p.payload,'$.candidate_version')=? OR json_extract(p.payload,'$.next_default_version')=?)
	)`, time.Now().Unix(), target, target).Scan(&reviewed)
	if err != nil {
		return err
	}
	if reviewed {
		return errors.New("this Go compiler is referenced by another active review")
	}
	return checkPendingRemoval(target)
}

func checkPendingRemoval(target string) error {
	pending, err := gotoolchain.PendingRemovals()
	if err != nil {
		return err
	}
	for _, item := range pending {
		if item.Version == target {
			return errors.New("a prior Go compiler removal is still being reconciled")
		}
	}
	return nil
}

func (m *Manager) applyRemoval(ctx context.Context, op Operation, p Plan) error {
	m.reviewMu.Lock()
	defer m.reviewMu.Unlock()
	lease, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	release, err := m.lockBuild(lease)
	if err != nil {
		return errors.Join(ErrBusy, err)
	}
	defer release()
	if err := packages.GoBuildIdle(); err != nil {
		return errors.Join(ErrBusy, err)
	}
	if p.removal == nil || p.removal.Installed.Release.Version != p.Candidate {
		return ErrChanged
	}
	if err := m.revalidate(ctx, p); err != nil {
		return err
	}
	if err := m.moveRemoval(op.ID, *p.removal); err != nil {
		// The directory may already have been moved if the root sync failed.
		// The journaled review stays available to the recovery loop.
		return errors.Join(err, m.finishRemoval(op.ID, *p.removal, false))
	}

	result, err := database.DB.ExecContext(ctx, `UPDATE go_toolchain_operations SET status='succeeded',completed_at=?
		 WHERE id=? AND plan_id=? AND status='running'`, time.Now().Unix(), op.ID, p.ID)
	if err == nil {
		var count int64
		count, err = result.RowsAffected()
		if err == nil && count != 1 {
			err = errors.New("Go compiler removal record changed")
		}
	}
	if err != nil {
		recorded, lookupErr := GetOperation(op.ID)
		if lookupErr != nil {
			return errors.Join(err, lookupErr)
		}
		if recorded.Status != "succeeded" {
			return errors.Join(err, m.finishRemoval(op.ID, *p.removal, false))
		}
	}
	if cleanupErr := m.finishRemoval(op.ID, *p.removal, true); cleanupErr != nil {
		log.Printf("Go %s removal committed, waiting for file cleanup: %v", strings.TrimPrefix(p.Candidate, "go"), cleanupErr)
	}
	return nil
}

// Recovery distinguishes an interrupted directory move from cleanup after the
// database committed the removal. It never overwrites an installed directory.
func (m *Manager) recoverRemovals(pending []gotoolchain.PendingRemoval) {
	for _, item := range pending {
		var status, raw string
		err := database.DB.QueryRow(`SELECT o.status,p.payload FROM go_toolchain_operations o
			JOIN go_toolchain_plans p ON p.id=o.plan_id WHERE o.id=?`, item.ID).Scan(&status, &raw)
		if err != nil || status == "running" {
			continue
		}
		plan, err := decodePlan(raw)
		if err != nil || plan.removal == nil || plan.Request.Action != "remove" ||
			plan.removal.Installed.Release.Version != item.Version {
			continue
		}
		if err := m.finishRemoval(item.ID, *plan.removal, status == "succeeded"); err != nil {
			log.Printf("Could not reconcile Go compiler removal %s: %v", item.ID, err)
		}
	}
}
