package goupdate

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fluxo/internal/database"
	"fluxo/internal/services/gotoolchain"
	"fluxo/internal/services/laravelgo"
	"github.com/google/uuid"
)

const removalVersion = "go1.27.2"

func removalManager(t *testing.T) *Manager {
	t.Helper()
	m, release := localManager(t)
	release.Version = removalVersion
	m.inspectRemoval = func(version string) (gotoolchain.Removal, error) {
		if version != removalVersion {
			return gotoolchain.Removal{}, errors.New("verified managed compiler is not installed")
		}
		return gotoolchain.Removal{Installed: gotoolchain.Installed{Release: release}, Device: 1, Inode: 2}, nil
	}
	m.lockBuild = func(context.Context) (func(), error) { return func() {}, nil }
	return m
}

func TestRemovalReviewBlocksAuthoritativeReferences(t *testing.T) {
	for _, tc := range []struct {
		name, statement, explanation string
	}{
		{"server default", "INSERT INTO go_toolchain_default(id,version) VALUES(1,'go1.27.2')", "server default"},
		{"server recovery", "INSERT INTO go_toolchain_default(id,version,previous) VALUES(1,'go1.27.4','go1.27.2')", "previous server default"},
		{"site pin", `UPDATE go_site_compilers SET selection='{"version":"go1.27.2","source":"managed"}'`, "selected by owned.test"},
		{"site recovery", `UPDATE go_site_compilers SET previous='{"version":"go1.27.2","source":"managed"}'`, "retained for recovery"},
		{"deleting site pin", `UPDATE go_site_compilers SET selection='{"version":"go1.27.2","source":"managed"}'; UPDATE sites SET deletion_status='pending'`, "still has a site"},
		{"pending build", "INSERT INTO deployments(site_id,status) VALUES(1,'pending')", "maintenance operation"},
		{"active build", "INSERT INTO deployments(site_id,status) VALUES(1,'running')", "maintenance operation"},
		{"active review", `INSERT INTO go_toolchain_plans(id,expires_at,payload) VALUES('active',strftime('%s','now')+300,'{"request":{"action":"select"},"candidate_version":"go1.27.2"}')`, "another active review"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := removalManager(t)
			insertTestSite(t, laravelgo.Selection{Source: "configured", Version: "go1.27.4"})
			if _, err := database.DB.Exec(tc.statement); err != nil {
				t.Fatal(err)
			}
			if _, err := m.Review(context.Background(), ReviewRequest{Action: "remove", Version: removalVersion}); err == nil || !strings.Contains(err.Error(), tc.explanation) {
				t.Fatalf("expected %q, got %v", tc.explanation, err)
			}
		})
	}
}

func TestRemovalReviewRejectsOperatorCompilerAndInvalidScope(t *testing.T) {
	m := removalManager(t)
	if _, err := m.Review(context.Background(), ReviewRequest{Action: "remove", Version: "go1.27.3"}); err == nil || !strings.Contains(err.Error(), "managed compiler") {
		t.Fatalf("operator compiler passed the managed receipt check: %v", err)
	}
	if _, err := m.Review(context.Background(), ReviewRequest{Action: "remove", Version: removalVersion, SiteID: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted a site-scoped compiler removal: %v", err)
	}
}

func TestRemovalCommitsOnlyAfterMoveAndKeepsSelections(t *testing.T) {
	m := removalManager(t)
	pin := laravelgo.Selection{Source: "configured", Version: "go1.27.4"}
	insertTestSite(t, pin)
	if _, err := database.DB.Exec("INSERT INTO go_toolchain_default(id,version,previous) VALUES(1,'go1.27.4','go1.27.3')"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p, err := m.Review(ctx, ReviewRequest{Action: "remove", Version: removalVersion})
	if err != nil {
		t.Fatal(err)
	}
	exposed, _ := json.Marshal(p)
	if strings.Contains(string(exposed), "\"inode\"") {
		t.Fatal("server directory identity leaked into the review response")
	}
	p, err = getPlan(p.ID)
	if err != nil || p.removal == nil || p.Candidate != removalVersion {
		t.Fatalf("review did not retain the removal identity: %+v %v", p, err)
	}
	op := Operation{ID: uuid.NewString(), RequestID: uuid.NewString(), PlanID: p.ID}
	if _, err = database.DB.Exec("INSERT INTO go_toolchain_operations(id,request_id,plan_id,status,created_at) VALUES(?,?,?,'running',1)", op.ID, op.RequestID, op.PlanID); err != nil {
		t.Fatal(err)
	}
	moved, cleaned := false, false
	m.moveRemoval = func(id string, r gotoolchain.Removal) error {
		got, e := GetOperation(id)
		if e != nil || got.Status != "running" || r != *p.removal {
			t.Fatalf("wrong journal or artifact during move: %+v %+v %v", got, r, e)
		}
		moved = true
		return nil
	}
	m.finishRemoval = func(id string, r gotoolchain.Removal, committed bool) error {
		got, e := GetOperation(id)
		if !moved || !committed || e != nil || got.Status != "succeeded" || r != *p.removal {
			t.Fatalf("cleanup ran before the durable operation commit: %+v %v", got, e)
		}
		cleaned = true
		return nil
	}
	if err = m.applyPlan(ctx, op, p); err != nil || !cleaned {
		t.Fatalf("removal did not commit and clean up: %v", err)
	}
	assertDefault(t, "go1.27.4")
	selected, _, err := laravelgo.ReadSiteSelection(database.DB, 1)
	if err != nil || selected != pin {
		t.Fatalf("site pin changed: %+v %v", selected, err)
	}
}

func TestRemovalRefusesChangesAfterAcquiringLifecycleLease(t *testing.T) {
	for _, change := range []string{"site pin", "inode", "build lock", "other review"} {
		t.Run(change, func(t *testing.T) {
			m := removalManager(t)
			insertTestSite(t, laravelgo.Selection{Source: "configured", Version: "go1.27.4"})
			ctx := context.Background()
			p, err := m.Review(ctx, ReviewRequest{Action: "remove", Version: removalVersion})
			if err != nil {
				t.Fatal(err)
			}
			m.admit = func(context.Context) (func(), error) {
				switch change {
				case "site pin":
					_, err = database.DB.Exec(`UPDATE go_site_compilers SET previous='{"version":"go1.27.2","source":"managed"}'`)
				case "inode":
					old := m.inspectRemoval
					m.inspectRemoval = func(version string) (gotoolchain.Removal, error) {
						target, e := old(version)
						target.Inode++
						return target, e
					}
				case "build lock":
					m.lockBuild = func(context.Context) (func(), error) { return nil, ErrBusy }
				case "other review":
					_, err = database.DB.Exec(`INSERT INTO go_toolchain_plans(id,expires_at,payload) VALUES('other',strftime('%s','now')+300,'{"request":{"action":"default"},"candidate_version":"go1.27.2"}')`)
				}
				return func() {}, err
			}
			m.moveRemoval = func(string, gotoolchain.Removal) error {
				t.Fatal("moved a managed compiler after a race")
				return nil
			}
			if err := m.applyPlan(ctx, Operation{}, p); err == nil {
				t.Fatal("stale removal succeeded")
			}
		})
	}
}

func TestRemovalRecoveryUsesPersistedCommitStatus(t *testing.T) {
	m := removalManager(t)
	p, err := m.Review(context.Background(), ReviewRequest{Action: "remove", Version: removalVersion})
	if err != nil {
		t.Fatal(err)
	}
	operation := uuid.NewString()
	if _, err = database.DB.Exec("INSERT INTO go_toolchain_operations(id,request_id,plan_id,status,created_at) VALUES(?,?,?,'running',1)", operation, uuid.NewString(), p.ID); err != nil {
		t.Fatal(err)
	}
	called := []bool{}
	m.finishRemoval = func(id string, r gotoolchain.Removal, committed bool) error {
		if id != operation || r != *p.removal {
			t.Fatalf("reconciled wrong version: %+v", r)
		}
		called = append(called, committed)
		return nil
	}
	pending := []gotoolchain.PendingRemoval{{ID: operation, Version: removalVersion}}
	m.recoverRemovals(pending)
	if len(called) != 0 {
		t.Fatal("recovered a running removal")
	}
	for _, status := range []string{"interrupted", "succeeded"} {
		if _, err = database.DB.Exec("UPDATE go_toolchain_operations SET status=? WHERE id=?", status, operation); err != nil {
			t.Fatal(err)
		}
		m.recoverRemovals(pending)
	}
	if len(called) != 2 || called[0] || !called[1] {
		t.Fatalf("expected rollback then committed cleanup: %v", called)
	}
}

func TestRemovalRestoresDirectoryWhenOperationCommitFails(t *testing.T) {
	m := removalManager(t)
	ctx := context.Background()
	p, err := m.Review(ctx, ReviewRequest{Action: "remove", Version: removalVersion})
	if err != nil {
		t.Fatal(err)
	}
	op := Operation{ID: uuid.NewString(), RequestID: uuid.NewString(), PlanID: p.ID}
	if _, err = database.DB.Exec(
		"INSERT INTO go_toolchain_operations(id,request_id,plan_id,status,created_at) VALUES(?,?,?,'running',1)", op.ID, op.RequestID, op.PlanID,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB.Exec(`CREATE TRIGGER refuse_removal_commit BEFORE UPDATE OF status ON go_toolchain_operations
		WHEN NEW.status='succeeded' BEGIN SELECT RAISE(ABORT,'commit interrupted'); END`); err != nil {
		t.Fatal(err)
	}
	moved, restored := false, false
	m.moveRemoval = func(string, gotoolchain.Removal) error {
		moved = true
		return nil
	}
	m.finishRemoval = func(_ string, _ gotoolchain.Removal, committed bool) error {
		if !moved || committed {
			t.Fatal("the uncommitted compiler directory must be restored")
		}
		restored = true
		return nil
	}
	if err := m.applyPlan(ctx, op, p); err == nil || !restored {
		t.Fatalf("expected removal commit failure and a restoration: %v", err)
	}
}

func TestRemovalReviewRetainsPendingRollbackAndAcceptedScheduler(t *testing.T) {
	for _, kind := range []string{"rollback", "scheduler"} {
		t.Run(kind, func(t *testing.T) {
			m := removalManager(t)
			insertTestSite(t, laravelgo.Selection{Source: "configured", Version: "go1.27.4"})
			if _, err := database.DB.Exec(`INSERT INTO deployments(id,site_id,status,commit_hash) VALUES(11,1,'success','retained');INSERT INTO go_deployment_compilers(deployment_id,version,verified) VALUES(11,'go1.27.2',1)`); err != nil {
				t.Fatal(err)
			}
			explanation := "pending or running rollback"
			if kind == "rollback" {
				if _, err := database.DB.Exec(`INSERT INTO deployments(id,site_id,status,trigger_source) VALUES(12,1,'pending','rollback');INSERT INTO go_rollback_targets(deployment_id,target_id) VALUES(12,11)`); err != nil {
					t.Fatal(err)
				}
			} else {
				var path string
				if err := database.DB.QueryRow("SELECT path FROM sites WHERE id=1").Scan(&path); err != nil {
					t.Fatal(err)
				}
				release := filepath.Join(path, ".fluxo-go/releases/20261206000000-11")
				if err := os.MkdirAll(release, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(release, "app"), []byte("inert accepted fixture"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("releases/20261206000000-11", laravelgo.SchedulerPath(path)); err != nil {
					t.Fatal(err)
				}
				explanation = "accepted Scheduler release"
			}
			if _, err := m.Review(t.Context(), ReviewRequest{Action: "remove", Version: removalVersion}); err == nil || !strings.Contains(err.Error(), explanation) {
				t.Fatalf("wrong retention refusal: %v", err)
			}
		})
	}
}
