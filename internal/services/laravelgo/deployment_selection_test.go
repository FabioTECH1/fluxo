package laravelgo

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func deploymentFixture(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "history.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE sites(id INTEGER PRIMARY KEY,domain TEXT,path TEXT,app_type TEXT,deletion_status TEXT);
CREATE TABLE deployments(id INTEGER PRIMARY KEY,site_id INTEGER REFERENCES sites(id),status TEXT,commit_hash TEXT,branch TEXT,trigger_source TEXT DEFAULT 'manual',target_commit_hash TEXT);
CREATE TABLE go_site_compilers(site_id INTEGER PRIMARY KEY REFERENCES sites(id),selection TEXT,previous TEXT DEFAULT '');
CREATE TABLE go_deployment_compilers(deployment_id INTEGER PRIMARY KEY REFERENCES deployments(id) ON DELETE CASCADE,version TEXT,verified INTEGER DEFAULT 0);
CREATE TABLE go_deployment_selections(deployment_id INTEGER PRIMARY KEY REFERENCES deployments(id) ON DELETE CASCADE,selection TEXT);
CREATE TABLE go_rollback_targets(deployment_id INTEGER PRIMARY KEY REFERENCES deployments(id) ON DELETE CASCADE,target_id INTEGER REFERENCES deployments(id) DEFERRABLE INITIALLY DEFERRED);`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO sites(id,domain,path,app_type) VALUES(1,'go.test','/home/fluxo/go.test','laravel-go'),(2,'other.test','/home/fluxo/other.test','laravel-go')"); err != nil {
		t.Fatal(err)
	}
	return db
}

func testDeploymentSelection(version, digest string) Selection {
	return Selection{Version: version, Source: "configured", Compiler: "/opt/fixture/" + version + "/bin/go", SHA256: strings.Repeat(digest, 64)}
}

func addDeployment(t *testing.T, db *sql.DB, id int, selected Selection) {
	t.Helper()
	if _, err := db.Exec("INSERT INTO deployments(id,site_id,status,commit_hash,branch) VALUES(?,1,'success',?,'main')", id, strings.Repeat("a", 40)); err != nil {
		t.Fatal(err)
	}
	if err := RecordCompilerSelection(t.Context(), db, int64(id), selected); err != nil {
		t.Fatal(err)
	}
	if err := RecordVerifiedCompiler(db, int64(id), selected.Version); err != nil {
		t.Fatal(err)
	}
}

func TestGoRollbackRetainsExactDeploymentCompilerForIdenticalCommits(t *testing.T) {
	db := deploymentFixture(t)
	first, second := testDeploymentSelection("go1.27.3", "a"), testDeploymentSelection("go1.27.4", "b")
	addDeployment(t, db, 11, first)
	addDeployment(t, db, 12, second)
	current, _ := json.Marshal(second)
	if _, err := db.Exec("INSERT INTO go_site_compilers(site_id,selection) VALUES(1,?)", string(current)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id       int
		selected Selection
	}{{11, first}, {12, second}} {
		validated := false
		if err := enqueueRollback(t.Context(), db, 1, tc.id, func(selected Selection) error {
			validated = true
			if selected != tc.selected {
				t.Fatal("wrong compiler was validated")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if !validated {
			t.Fatal("rollback did not check compiler readiness")
		}
		var id int64
		if err := db.QueryRow("SELECT MAX(id) FROM deployments").Scan(&id); err != nil {
			t.Fatal(err)
		}
		actual, err := ReadDeploymentTarget(t.Context(), db, 1, id)
		if err != nil || !actual.Rollback || actual.Compiler != tc.selected || actual.Commit != strings.Repeat("a", 40) {
			t.Fatalf("wrong rollback target: %+v, %v", actual, err)
		}
	}
	if _, err := db.Exec("DELETE FROM deployments WHERE id=11"); err == nil {
		t.Fatal("retained rollback source was deleted")
	}
}

func TestGoRollbackRefusesMissingOldIdentityAndDoesNotPartiallyEnqueue(t *testing.T) {
	for _, failure := range []string{"missing identity", "unverified", "unavailable", "insert failure", "different site"} {
		t.Run(failure, func(t *testing.T) {
			db := deploymentFixture(t)
			selected := testDeploymentSelection("go1.27.3", "a")
			addDeployment(t, db, 11, selected)
			site := 1
			switch failure {
			case "missing identity":
				_, _ = db.Exec("DELETE FROM go_deployment_selections WHERE deployment_id=11")
			case "unverified":
				_, _ = db.Exec("UPDATE go_deployment_compilers SET verified=0 WHERE deployment_id=11")
			case "insert failure":
				_, _ = db.Exec("DROP TABLE go_rollback_targets")
			case "different site":
				site = 2
			}
			ready := func(Selection) error {
				if failure == "unavailable" {
					return errors.New("compiler unavailable")
				}
				return nil
			}
			if err := enqueueRollback(t.Context(), db, site, 11, ready); err == nil {
				t.Fatal("incomplete rollback was queued")
			}
			var count int
			if err := db.QueryRow("SELECT COUNT(*) FROM deployments").Scan(&count); err != nil || count != 1 {
				t.Fatalf("failed enqueue left deployment rows: %d %v", count, err)
			}
		})
	}
}

func TestGoDeploymentTargetFailsClosedAndRetainsPendingCompiler(t *testing.T) {
	db := deploymentFixture(t)
	selected := testDeploymentSelection("go1.27.3", "a")
	addDeployment(t, db, 11, selected)
	if err := enqueueRollback(t.Context(), db, 1, 11, func(Selection) error { return nil }); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"pending", "running", "success", "failed"} {
		if _, err := db.Exec("UPDATE deployments SET status=? WHERE trigger_source='rollback'", status); err != nil {
			t.Fatal(err)
		}
		got, err := CompilerHasPendingRollback(t.Context(), db, selected.Version)
		if err != nil || got != (status == "pending" || status == "running") {
			t.Fatalf("%s retained=%v %v", status, got, err)
		}
	}
	var id int64
	db.QueryRow("SELECT MAX(id) FROM deployments").Scan(&id)
	for _, mutation := range []string{"UPDATE deployments SET trigger_source='unknown',target_commit_hash='' WHERE id=?", "UPDATE deployments SET trigger_source='rollback',target_commit_hash='' WHERE id=?"} {
		if _, err := db.Exec(mutation, id); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadDeploymentTarget(t.Context(), db, 1, id); err == nil {
			t.Fatal("malformed target fell through to ordinary deployment")
		}
	}
}

func TestGoCompilerSelectionRecordIsAtomic(t *testing.T) {
	db := deploymentFixture(t)
	if _, err := db.Exec("INSERT INTO deployments(id,site_id,status) VALUES(1,1,'running'); DROP TABLE go_deployment_selections"); err != nil {
		t.Fatal(err)
	}
	if err := RecordCompilerSelection(t.Context(), db, 1, testDeploymentSelection("go1.27.3", "a")); err == nil {
		t.Fatal("missing identity storage accepted")
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM go_deployment_compilers").Scan(&count); err != nil || count != 0 {
		t.Fatal("version was recorded without exact identity")
	}
}

func TestGoAcceptedSchedulerRetainsCompilerAndRefusesLostHistory(t *testing.T) {
	db := deploymentFixture(t)
	selected := testDeploymentSelection("go1.27.3", "a")
	addDeployment(t, db, 11, selected)
	root := t.TempDir()
	release := filepath.Join(root, ".fluxo-go", "releases", "20261206000000-11")
	if err := os.MkdirAll(release, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(release, "app"), []byte("inert app fixture"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE sites SET path=? WHERE id=1", root); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("releases/20261206000000-11", SchedulerPath(root)); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"go1.27.3", "go1.27.4"} {
		retained, err := CompilerHasAcceptedScheduler(t.Context(), db, version)
		if err != nil || retained != (version == selected.Version) {
			t.Fatalf("retention %s %v %v", version, retained, err)
		}
	}
	if _, err := db.Exec("DELETE FROM go_deployment_compilers WHERE deployment_id=11"); err != nil {
		t.Fatal(err)
	}
	if _, err := CompilerHasAcceptedScheduler(t.Context(), db, selected.Version); err == nil {
		t.Fatal("lost accepted compiler history was treated as unreferenced")
	}
}
