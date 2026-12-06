package server

import (
	"path/filepath"
	"testing"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelrust"
)

func TestRustSchedulerOwnsIDAndLeavesSameNamedCron(t *testing.T) {
	old := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = old })
	const path = "/home/fluxo/rust.test"
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type) VALUES(1,'rust.test',?,'laravel-rust')", path); err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB.Exec("INSERT INTO crons(id,site_id,name,command,expression,user) VALUES(5,1,?,'echo independent','* * * * *','fluxo')", laravelrust.SchedulerName); err != nil {
		t.Fatal(err)
	}
	id, err := reserveRustScheduler(t.Context(), 1, laravelrust.SchedulerCommand(path))
	if err != nil || id == 5 {
		t.Fatalf("reserved wrong job: %d %v", id, err)
	}
	if second, err := reserveRustScheduler(t.Context(), 1, "unused"); err != nil || second != id {
		t.Fatal("reservation is not idempotent")
	}
	if enabled, pending := rustSchedulerStatus(t.Context(), 1, path); enabled || !pending {
		t.Fatal("pending job reported operational")
	}
	var cmd string
	if err := database.DB.QueryRow("SELECT command FROM crons WHERE id=5").Scan(&cmd); err != nil || cmd != "echo independent" {
		t.Fatal("same-named independent cron changed")
	}
}

func TestRustRollbackBindsExplicitDeploymentRatherThanCommit(t *testing.T) {
	old := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = old })
	if _, err := database.DB.Exec(`
		INSERT INTO sites(id,domain,path,app_type) VALUES(1,'rust.test','/home/fluxo/rust.test','laravel-rust');
		INSERT INTO deployments(id,site_id,status,commit_hash) VALUES(11,1,'success','shared'),(12,1,'success','shared');
		INSERT INTO rust_deployment_compilers(deployment_id,version,artifact_sha256,framework_version)
		VALUES(11,'1.100.0','digest1','0.2.0'),(12,'1.100.1','digest2','0.2.0');`); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		id      int
		version string
	}{{11, "1.100.0"}, {12, "1.100.1"}} {
		if err := enqueueRustRollback(t.Context(), 1, test.id); err != nil {
			t.Fatal(err)
		}
		var queued int64
		if err := database.DB.QueryRow("SELECT MAX(id) FROM deployments").Scan(&queued); err != nil {
			t.Fatal(err)
		}
		if actual, err := laravelrust.RollbackVersion(database.DB, 1, queued, "shared"); err != nil || actual != test.version {
			t.Fatalf("rollback selected %s / %v", actual, err)
		}
	}
	if _, err := database.DB.Exec("DELETE FROM deployments WHERE id=11"); err == nil {
		t.Fatal("selected rollback history could be deleted")
	}
}
