package laravelgoruntime

import (
	"context"
	"errors"
	"fluxo/internal/database"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/laravelrust"
)

func TestCheckCompiledRoleUnitRequiresGeneratedSiteAndService(t *testing.T) {
	oldDB, oldObserve := database.DB, observeRustWorker
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		database.DB.Close()
		database.DB, observeRustWorker = oldDB, oldObserve
	})
	const goPath, rustPath = "/home/fluxo/go.test", "/home/fluxo/rust.test"
	if _, err := database.DB.Exec(`INSERT INTO sites(id,domain,path,app_type,app_port) VALUES
		(1,'go.test',?,'laravel-go',8080),(2,'rust.test',?,'laravel-rust',8081)`, goPath, rustPath); err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		siteID                 int
		kind, command, workDir string
	}{
		{1, laravelgo.AppKind, laravelgo.Command(goPath, 8080, false), goPath},
		{1, laravelgo.QueueKind, laravelgo.Command(goPath, 8080, true), goPath},
		{2, laravelrust.AppKind, laravelrust.Command(rustPath, 8081, false), laravelrust.RuntimePath(rustPath)},
		{2, laravelrust.QueueKind, laravelrust.Command(rustPath, 8081, true), laravelrust.RuntimePath(rustPath)},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			id := 30 + i
			if _, err := database.DB.Exec(`INSERT INTO daemons(id,site_id,managed_kind,command,directory,user,instances,status,start_seconds,stop_seconds,stop_signal,restart_on_deploy)
				VALUES(?,?,?,?,?,'fluxo',1,'active',1,60,'SIGTERM',1)`, id, tc.siteID, tc.kind, tc.command, tc.workDir); err != nil {
				t.Fatal(err)
			}
			missing := false
			observed := 0
			observeRustWorker = func(_ context.Context, unitID int, command, directory string) (bool, bool, bool, error) {
				if unitID != id || command != tc.command || directory != tc.workDir {
					t.Fatal("inspection received a different service contract")
				}
				observed++
				return !missing, !missing, !missing, nil
			}
			if err := CheckCompiledRoleUnit(t.Context(), tc.siteID, id, tc.kind); err != nil {
				t.Fatal(err)
			}
			missing = true
			if err := CheckCompiledRoleUnit(t.Context(), tc.siteID, id, tc.kind); err == nil {
				t.Fatal("allowed a missing unit")
			}
			if _, err := database.DB.Exec("UPDATE daemons SET command='node custom.js' WHERE id=?", id); err != nil {
				t.Fatal(err)
			}
			if err := CheckCompiledRoleUnit(t.Context(), tc.siteID, id, tc.kind); err == nil || observed != 2 {
				t.Fatal("accepted a custom command based on its managed label", err, observed)
			}
		})
	}
}

func TestRustEstablishedRolesAreVerifiedTogetherBeforeControl(t *testing.T) {
	oldDB := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	oldObserve := observeRustWorker
	t.Cleanup(func() {
		database.DB.Close()
		database.DB, observeRustWorker = oldDB, oldObserve
	})
	const path = "/home/fluxo/rust.test"
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(1,'rust.test',?,'laravel-rust',8081)", path); err != nil {
		t.Fatal(err)
	}
	for i, kind := range []string{laravelrust.AppKind, laravelrust.QueueKind} {
		if _, err := database.DB.Exec(`INSERT INTO daemons(id,site_id,managed_kind,command,directory,user,instances,status,start_seconds,stop_seconds,stop_signal,restart_on_deploy)
			VALUES(?,1,?,?,?,'fluxo',1,'active',1,60,'SIGTERM',1)`, i+31, kind, laravelrust.Command(path, 8081, i == 1), laravelrust.RuntimePath(path)); err != nil {
			t.Fatal(err)
		}
	}
	unknown := errors.New("unit bytes do not match the managed Rust role")
	for _, replaced := range []int{31, 32} {
		observeRustWorker = func(_ context.Context, id int, _, _ string) (bool, bool, bool, error) {
			if id == replaced {
				return false, false, false, unknown
			}
			return true, true, true, nil
		}
		for name, mutate := range map[string]func(context.Context, int) error{
			"start": StartRoles, "stop": StopRoles, "disable": DisableRoles, "ensure application": EnsureApp,
		} {
			if err := mutate(t.Context(), 1); !errors.Is(err, unknown) {
				t.Errorf("%s reached mutation with replaced role %d: %v", name, replaced, err)
			}
		}
		for i, kind := range []string{laravelrust.AppKind, laravelrust.QueueKind} {
			if err := CheckRustRoleUnit(t.Context(), 1, i+31, kind, "active"); !errors.Is(err, unknown) {
				t.Errorf("generic role control ignored replaced sibling %d: %v", replaced, err)
			}
		}
	}
	observeRustWorker = func(context.Context, int, string, string) (bool, bool, bool, error) { return true, true, true, nil }
	for i, kind := range []string{laravelrust.AppKind, laravelrust.QueueKind} {
		if err := CheckRustRoleUnit(t.Context(), 1, i+31, kind, "active"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHealthRequiresActualSuccessfulResponse(t *testing.T) {
	for _, status := range []int{200, 302, 503} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/up" {
					t.Error("wrong health path")
				}
				w.WriteHeader(status)
			}))
			defer server.Close()
			_, port, _ := net.SplitHostPort(server.Listener.Addr().String())
			n, _ := strconv.Atoi(port)
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			err := Health(ctx, Site{Port: n})
			if (err == nil) != (status == 200) {
				t.Fatalf("status %d: %v", status, err)
			}
		})
	}
}
func TestPreviousRejectsPointersOutsideReleaseTree(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".fluxo-go")
	os.MkdirAll(dir, 0755)
	for _, target := range []string{"releases/good", "/tmp/bad", "releases/../../bad", "releases/a/nested"} {
		path := filepath.Join(dir, "current")
		os.Remove(path)
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		got, err := Previous(Site{Path: root})
		if target == "releases/good" {
			if err != nil || got != target {
				t.Fatalf("valid pointer: %q %v", got, err)
			}
		} else if err == nil {
			t.Fatalf("accepted %q", target)
		}
	}
}

func TestNewRustWorkerRollsBackPartialRoleConfiguration(t *testing.T) {
	previous := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = previous })
	origGenerate, origReload, origRemove, origObserve := generateRoleUnit, reloadRoleUnits, removeRoleUnit, observeRustWorker
	t.Cleanup(func() {
		generateRoleUnit, reloadRoleUnits, removeRoleUnit, observeRustWorker = origGenerate, origReload, origRemove, origObserve
	})
	observeRustWorker = func(context.Context, int, string, string) (bool, bool, bool, error) { return false, false, false, nil }
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(1,'rust.test','/home/fluxo/rust.test','laravel-rust',8080)"); err != nil {
		t.Fatal(err)
	}
	config, err := Load(1)
	if err != nil {
		t.Fatal(err)
	}
	problem := errors.New("fixture systemd failure")
	for _, boundary := range []string{"generate", "reload"} {
		t.Run(boundary, func(t *testing.T) {
			removed := 0
			generateRoleUnit = func(int, string, string, string, int, int, string) error {
				if boundary == "generate" {
					return problem
				}
				return nil
			}
			reloadRoleUnits = func(context.Context) error { return problem }
			removeRoleUnit = func(context.Context, int) error { removed++; return nil }
			if _, _, err := ensureRole(t.Context(), 1, config, true); !errors.Is(err, problem) {
				t.Fatalf("expected failure, got %v", err)
			}
			var rows int
			if err := database.DB.QueryRow("SELECT count(*) FROM daemons WHERE site_id=1").Scan(&rows); err != nil || rows != 0 || removed != 1 {
				t.Fatalf("partial worker was retained: rows %d, removed %d, %v", rows, removed, err)
			}
		})
	}
	generateRoleUnit = func(int, string, string, string, int, int, string) error { return nil }
	reloadRoleUnits = func(context.Context) error { return nil }
	id, _, err := ensureRole(t.Context(), 1, config, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB.Exec("UPDATE daemons SET status='active' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	reloadRoleUnits = func(context.Context) error { return problem }
	removeRoleUnit = func(context.Context, int) error { t.Fatal("existing worker cleanup"); return nil }
	if _, _, err := ensureRole(t.Context(), 1, config, true); err == nil || !HasRole(1, "laravel_rust_queue") {
		t.Fatal("an existing worker did not survive configuration failure")
	}
}

func TestRustWorkerEnableAndReconcileOwnsOnlyItsNewUnit(t *testing.T) {
	oldDB := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = oldDB })
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(1,'rust.test','/home/fluxo/rust.test','laravel-rust',8080)"); err != nil {
		t.Fatal(err)
	}
	oldCheck, oldFind, oldObserve := checkRustWorker, findRole, observeRustWorker
	oldGenerate, oldReload, oldRemove := generateRoleUnit, reloadRoleUnits, removeRoleUnit
	oldActive, oldEnable, oldHealthy := isRoleActive, enableAndStartRole, waitRoleHealthy
	t.Cleanup(func() {
		checkRustWorker, findRole, observeRustWorker = oldCheck, oldFind, oldObserve
		generateRoleUnit, reloadRoleUnits, removeRoleUnit = oldGenerate, oldReload, oldRemove
		isRoleActive, enableAndStartRole, waitRoleHealthy = oldActive, oldEnable, oldHealthy
	})
	var present, active, enabled bool
	var additions, removals int
	checkRustWorker = func(context.Context, Site) error { return nil }
	observeRustWorker = func(context.Context, int, string, string) (bool, bool, bool, error) {
		return present, active, enabled, nil
	}
	generateRoleUnit = func(int, string, string, string, int, int, string) error {
		present = true
		additions++
		return nil
	}
	reloadRoleUnits = func(context.Context) error { return nil }
	isRoleActive = func(context.Context, int) bool { return active }
	enableAndStartRole = func(context.Context, int) error { active, enabled = true, true; return nil }
	waitRoleHealthy = func(context.Context, int) error { return nil }
	removeRoleUnit = func(context.Context, int) error {
		removals++
		present, active, enabled = false, false, false
		return nil
	}
	if _, err := database.DB.Exec(`CREATE TRIGGER fail_promotion BEFORE UPDATE OF status ON daemons
		WHEN old.status='rust_setup_pending' AND new.status='active'
		BEGIN SELECT raise(ABORT,'injected promotion failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := SetWorker(t.Context(), 1, true); err == nil || !active || removals != 0 || WorkerSetupState(1) != "pending" {
		t.Fatalf("worker start with interrupted promotion lost evidence: %v", err)
	}
	if _, err := database.DB.Exec("DROP TRIGGER fail_promotion"); err != nil {
		t.Fatal(err)
	}
	if err := ReconcileRustWorker(t.Context(), 1); err != nil || !HasRole(1, "laravel_rust_queue") || removals != 0 {
		t.Fatalf("healthy worker was not promoted: %v", err)
	}
	problem := errors.New("fixture transient role lookup")
	findRole = func(int, string) (int, int, error) { return 0, 0, problem }
	if err := SetWorker(t.Context(), 1, true); !errors.Is(err, problem) || additions != 1 || removals != 0 {
		t.Fatalf("role lookup error reached generation or cleanup: %v", err)
	}
	findRole = oldFind
	waitRoleHealthy = func(context.Context, int) error { return problem }
	if err := SetWorker(t.Context(), 1, true); !errors.Is(err, problem) || !active || removals != 0 || !HasRole(1, "laravel_rust_queue") {
		t.Fatalf("reused worker failed health and was removed: %v", err)
	}
}

func TestRustWorkerCleanupFailureStaysRecoverable(t *testing.T) {
	oldDB := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = oldDB })
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(1,'rust.test','/home/fluxo/rust.test','laravel-rust',8080)"); err != nil {
		t.Fatal(err)
	}
	oldCheck, oldObserve := checkRustWorker, observeRustWorker
	oldGenerate, oldReload, oldRemove := generateRoleUnit, reloadRoleUnits, removeRoleUnit
	oldActive, oldEnable := isRoleActive, enableAndStartRole
	t.Cleanup(func() {
		checkRustWorker, observeRustWorker = oldCheck, oldObserve
		generateRoleUnit, reloadRoleUnits, removeRoleUnit = oldGenerate, oldReload, oldRemove
		isRoleActive, enableAndStartRole = oldActive, oldEnable
	})
	checkRustWorker = func(context.Context, Site) error { return nil }
	observeRustWorker = func(context.Context, int, string, string) (bool, bool, bool, error) { return false, false, false, nil }
	generateRoleUnit = func(int, string, string, string, int, int, string) error { return nil }
	reloadRoleUnits = func(context.Context) error { return nil }
	isRoleActive = func(context.Context, int) bool { return false }
	startErr := errors.New("injected partial start")
	cleanupErr := errors.New("injected failed cleanup")
	enableAndStartRole = func(context.Context, int) error { return startErr }
	removeRoleUnit = func(context.Context, int) error { return cleanupErr }
	if err := SetWorker(t.Context(), 1, true); !errors.Is(err, startErr) || !errors.Is(err, cleanupErr) || WorkerSetupState(1) != "needs_recovery" {
		t.Fatalf("partial worker state was hidden: %v", err)
	}
	removeRoleUnit = func(context.Context, int) error { return nil }
	if err := ReconcileRustWorker(t.Context(), 1); err != nil || WorkerSetupState(1) != "" {
		t.Fatalf("could not settle the owned failed setup: %v", err)
	}
}
