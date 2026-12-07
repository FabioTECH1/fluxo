package goupdate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/gotoolchain"
	"fluxo/internal/services/laravelgo"
)

func localManager(t *testing.T) (*Manager, gotoolchain.Release) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "fluxo.db"))
	if err != nil {
		t.Fatal(err)
	}
	previous := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = previous; db.Close() })
	if _, err := db.Exec(database.BaseSchema + database.GoToolchainSchema + database.GoDeploymentSchema); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLUXO_EXPERIMENTAL_LARAVEL_GO", "0")
	known, err := gotoolchain.BootstrapRelease()
	if err != nil {
		t.Fatal(err)
	}
	m := New()
	m.fetch = func(context.Context) ([]gotoolchain.Release, error) { return []gotoolchain.Release{known}, nil }
	m.admit = func(context.Context) (func(), error) { return func() {}, nil }
	return m, known
}

type testCompiler struct {
	fail      error
	published bool
	closed    bool
}

func (c *testCompiler) Publish(context.Context) (gotoolchain.Installed, error) {
	c.published = true
	return gotoolchain.Installed{}, c.fail
}

func (c *testCompiler) Close() { c.closed = true }

func insertTestSite(t *testing.T, pin laravelgo.Selection) {
	t.Helper()
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type) VALUES(1,'owned.test',?,'laravel-go')", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := laravelgo.SaveInitialSelection(database.DB, 1, pin); err != nil {
		t.Fatal(err)
	}
}

func TestMetadataCheckAndReviewDoNotStageOrSelect(t *testing.T) {
	m, r := localManager(t)
	insertTestSite(t, laravelgo.Selection{Version: "go1.27.3", Source: "configured"})
	m.stage = func(context.Context, gotoolchain.Release) (preparedCompiler, error) {
		t.Fatal("metadata operation staged files")
		return nil, nil
	}
	if s, err := m.Check(context.Background()); err != nil || s.CheckedAt == 0 || s.Error != "" {
		t.Fatalf("check failed: %+v %v", s, err)
	}
	plan, err := m.Review(context.Background(), ReviewRequest{Action: "install", Version: r.Version})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Candidate != r.Version || plan.NextDefault != r.Version || len(plan.Sites) != 1 || plan.Sites[0].Version != "go1.27.3" {
		t.Fatalf("incomplete review: %+v", plan)
	}
	if _, err = m.Review(context.Background(), ReviewRequest{Action: "install", Version: "go1.28.0"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted a different Go branch: %v", err)
	}
	assertDefault(t, "")
}

func assertDefault(t *testing.T, expected string) {
	t.Helper()
	var chosen string
	err := database.DB.QueryRow("SELECT version FROM go_toolchain_default WHERE id=1").Scan(&chosen)
	if expected == "" && errors.Is(err, sql.ErrNoRows) {
		return
	}
	if err != nil || chosen != expected {
		t.Fatalf("default compiler %q, want %q: %v", chosen, expected, err)
	}
}

func TestInstallationFailureAndLockConflictPreserveExistingPin(t *testing.T) {
	for _, reason := range []string{"stage", "activation", "lock", "stale"} {
		t.Run(reason, func(t *testing.T) {
			m, r := localManager(t)
			pin := laravelgo.Selection{Version: "go1.27.3", Source: "configured"}
			insertTestSite(t, pin)
			if _, err := m.Check(context.Background()); err != nil {
				t.Fatal(err)
			}
			p, err := m.Review(context.Background(), ReviewRequest{Action: "install", Version: r.Version})
			if err != nil {
				t.Fatal(err)
			}
			fake := &testCompiler{}
			m.stage = func(context.Context, gotoolchain.Release) (preparedCompiler, error) {
				if reason == "stage" {
					return nil, errors.New("archive verification failed")
				}
				if reason == "activation" {
					fake.fail = errors.New("atomic publication failed")
				}
				if reason == "stale" {
					if _, err := database.DB.Exec("UPDATE sites SET domain='renamed.test' WHERE id=1"); err != nil {
						return nil, err
					}
				}
				return fake, nil
			}
			if reason == "lock" {
				m.admit = func(context.Context) (func(), error) { return nil, ErrBusy }
			}
			if err := m.applyPlan(context.Background(), Operation{}, p); err == nil {
				t.Fatal("operation unexpectedly succeeded")
			}
			if fake.published != (reason == "activation") || fake.closed != (reason != "stage") {
				t.Fatalf("unexpected staged files state: %+v", fake)
			}
			assertDefault(t, "")
			selected, _, err := laravelgo.ReadSiteSelection(database.DB, 1)
			if err != nil || selected != pin {
				t.Fatalf("site selection changed: %+v %v", selected, err)
			}
		})
	}
}

func TestInUseBuildsBlockCompilerPublication(t *testing.T) {
	m, r := localManager(t)
	insertTestSite(t, laravelgo.Selection{Version: "go1.27.3", Source: "configured"})
	if _, err := m.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	p, err := m.Review(context.Background(), ReviewRequest{Action: "install", Version: r.Version})
	if err != nil {
		t.Fatal(err)
	}
	staged := &testCompiler{}
	m.stage = func(context.Context, gotoolchain.Release) (preparedCompiler, error) {
		_, err := database.DB.Exec("INSERT INTO deployments(site_id,status) VALUES(1,'running')")
		return staged, err
	}
	if err := m.applyPlan(context.Background(), Operation{}, p); !errors.Is(err, ErrBusy) {
		t.Fatalf("expected a build conflict: %v", err)
	}
	if staged.published || !staged.closed {
		t.Fatalf("staged compiler was published while already building: %+v", staged)
	}
	assertDefault(t, "")
}

func TestDefaultAndOperationCommitTogetherWhileExistingSiteStaysPinned(t *testing.T) {
	m, r := localManager(t)
	pin := laravelgo.Selection{Version: "go1.27.3", Source: "configured"}
	insertTestSite(t, pin)
	if _, err := m.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	p, err := m.Review(context.Background(), ReviewRequest{Action: "install", Version: r.Version})
	if err != nil {
		t.Fatal(err)
	}
	staged := &testCompiler{}
	m.stage = func(context.Context, gotoolchain.Release) (preparedCompiler, error) { return staged, nil }
	op := Operation{ID: "op", PlanID: p.ID, RequestID: "test", Status: "running", CreatedAt: time.Now().Unix()}
	if _, err := database.DB.Exec("INSERT INTO go_toolchain_operations(id,plan_id,request_id,status,created_at) VALUES(?,?,?,?,?)", op.ID, op.PlanID, op.RequestID, op.Status, op.CreatedAt); err != nil {
		t.Fatal(err)
	}
	if err := m.applyPlan(context.Background(), op, p); err != nil {
		t.Fatal(err)
	}
	assertDefault(t, r.Version)
	done, err := GetOperation(op.ID)
	if err != nil || done.Status != "succeeded" {
		t.Fatalf("operation did not complete: %+v %v", done, err)
	}
	selected, _, err := laravelgo.ReadSiteSelection(database.DB, 1)
	if err != nil || selected != pin {
		t.Fatalf("site compiler changed: %+v %v", selected, err)
	}
}

func TestSourceRequirementsTreatMinimumAsFloorAndApplyWorkspace(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.org/app\n\ngo 1.27.1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	only, err := laravelgo.SourceRequirements(dir)
	if err != nil || only.Check("go1.27.4") != nil || only.Check("go1.27.0") == nil {
		t.Fatalf("incorrect module floor: %+v %v", only, err)
	}
	if err = os.WriteFile(filepath.Join(dir, "go.work"), []byte("go 1.27.2\n\ntoolchain go1.27.3\n\nuse .\n"), 0644); err != nil {
		t.Fatal(err)
	}
	workspace, err := laravelgo.SourceRequirements(dir)
	if err != nil || !workspace.Workspace || workspace.Minimum != "go1.27.2" || workspace.Suggested != "go1.27.3" ||
		workspace.Check("go1.27.2") == nil || workspace.Check("go1.27.4") != nil {
		t.Fatalf("incorrect workspace requirement: %+v %v", workspace, err)
	}
}

func TestReviewedDefaultChangeSkipsDownloadAndPinsExistingSites(t *testing.T) {
	m, _ := localManager(t)
	pin := laravelgo.Selection{Version: "go1.27.4", Source: "configured"}
	insertTestSite(t, pin)
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type) VALUES(2,'other.test',?,'laravel-go')", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	m.fetch = func(context.Context) ([]gotoolchain.Release, error) {
		t.Fatal("default selection fetched release metadata")
		return nil, nil
	}
	m.stage = func(context.Context, gotoolchain.Release) (preparedCompiler, error) {
		t.Fatal("default selection tried to download a compiler")
		return nil, nil
	}
	m.resolve = func(version string) (laravelgo.Selection, error) {
		if version != "go1.27.3" {
			return laravelgo.Selection{}, errors.New("not installed")
		}
		return laravelgo.Selection{Version: version, Source: "managed"}, nil
	}
	if _, err := m.Review(context.Background(), ReviewRequest{Action: "default", Version: "go1.27.2"}); err == nil {
		t.Fatal("default review accepted an uninstalled version")
	}
	plan, err := m.Review(context.Background(), ReviewRequest{Action: "default", Version: "go1.27.3"})
	if err != nil || plan.NextDefault != "go1.27.3" || len(plan.Sites) != 2 || plan.Release != nil {
		t.Fatalf("incorrect server default review: %+v %v", plan, err)
	}
	op := Operation{ID: "default-op", PlanID: plan.ID, RequestID: "default-request", Status: "running", CreatedAt: time.Now().Unix()}
	if _, err = database.DB.Exec("INSERT INTO go_toolchain_operations(id,plan_id,request_id,status,created_at) VALUES(?,?,?,?,?)", op.ID, op.PlanID, op.RequestID, op.Status, op.CreatedAt); err != nil {
		t.Fatal(err)
	}
	if err = m.applyPlan(context.Background(), op, plan); err != nil {
		t.Fatal(err)
	}
	assertDefault(t, "go1.27.3")
	selected, _, err := laravelgo.ReadSiteSelection(database.DB, 1)
	if err != nil || selected != pin {
		t.Fatalf("existing pin changed: %+v %v", selected, err)
	}
	selected, _, err = laravelgo.ReadSiteSelection(database.DB, 2)
	if err != nil || selected != laravelgo.Unconfigured {
		t.Fatalf("legacy site adopted the new server default: %+v %v", selected, err)
	}
}

func TestNoopSelectionPreservesRecoveryAndCompareAndSwap(t *testing.T) {
	m, _ := localManager(t)
	compiler, err := filepath.EvalSymlinks("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	if !gotoolchain.Protected(compiler, false) {
		t.Fatalf("resolved system test executable is not protected: %s", compiler)
	}
	hash, err := gotoolchain.CompilerHash(compiler)
	if err != nil {
		t.Fatal(err)
	}
	current := laravelgo.Selection{Version: "go1.27.4", Source: "configured", Compiler: compiler, SHA256: hash}
	previous := current
	previous.Version = "go1.27.3"
	insertTestSite(t, current)
	raw, _ := json.Marshal(previous)
	if _, err := database.DB.Exec("UPDATE go_site_compilers SET previous=? WHERE site_id=1", string(raw)); err != nil {
		t.Fatal(err)
	}
	m.resolve = func(string) (laravelgo.Selection, error) { return current, nil }
	if _, err := m.Review(context.Background(), ReviewRequest{Action: "select", SiteID: 1, Version: current.Version}); err == nil || !strings.Contains(err.Error(), "already uses") {
		t.Fatalf("no-op review was not refused: %v", err)
	}
	if err := laravelgo.SwitchSelection(database.DB, 1, current, current); err != nil {
		t.Fatal(err)
	}
	got, retained, err := laravelgo.ReadSiteSelection(database.DB, 1)
	if err != nil || got != current || retained != previous {
		t.Fatalf("history changed: %+v %+v %v", got, retained, err)
	}
	if err := laravelgo.SwitchSelection(database.DB, 1, previous, previous); err == nil {
		t.Fatal("no-op bypassed stale-selection compare-and-swap")
	}
}

func TestNoopDefaultCompletionPreservesRecovery(t *testing.T) {
	m, _ := localManager(t)
	if _, err := database.DB.Exec("INSERT INTO go_toolchain_default(id,version,previous) VALUES(1,'go1.27.4','go1.27.3')"); err != nil {
		t.Fatal(err)
	}
	op := Operation{ID: "no-op", PlanID: "no-op-plan", RequestID: "no-op-request", Status: "running", CreatedAt: time.Now().Unix()}
	if _, err := database.DB.Exec("INSERT INTO go_toolchain_operations(id,plan_id,request_id,status,created_at) VALUES(?,?,?,?,?)", op.ID, op.PlanID, op.RequestID, op.Status, op.CreatedAt); err != nil {
		t.Fatal(err)
	}
	plan := Plan{Request: ReviewRequest{Action: "default", Version: "go1.27.4"}, Current: "go1.27.4", NextDefault: "go1.27.4"}
	if err := m.finishOperation(context.Background(), op, plan, nil); err != nil {
		t.Fatal(err)
	}
	var retained string
	if err := database.DB.QueryRow("SELECT previous FROM go_toolchain_default WHERE id=1").Scan(&retained); err != nil || retained != "go1.27.3" {
		t.Fatalf("recovery=%q err=%v", retained, err)
	}
}
