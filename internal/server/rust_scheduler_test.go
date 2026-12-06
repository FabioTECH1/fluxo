package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelrust"
	"fluxo/internal/services/maintenancetask"
	"github.com/google/uuid"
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
	intent, err := reserveRustScheduler(t.Context(), 1, path)
	if err != nil || intent.contract.ID == 5 {
		t.Fatalf("reserved wrong job: %v %v", intent.contract, err)
	}
	if second, err := reserveRustScheduler(t.Context(), 1, path); err != nil || second != intent {
		t.Fatal("reservation is not idempotent")
	}
	oldObserve := observeRustSchedule
	t.Cleanup(func() { observeRustSchedule = oldObserve })
	state := "pending_publication"
	observeRustSchedule = func(_ context.Context, c maintenancetask.Contract, _ string, identity string) string {
		if c != intent.contract || identity != intent.identity {
			t.Fatal("lookup did not bind the owned cron identity")
		}
		return state
	}
	for _, observation := range []string{"pending_publication", "pending_loader", "needs_review", "ready"} {
		state = observation
		if intent, got := rustSchedulerStatus(t.Context(), 1, path); !intent || got != state {
			t.Fatalf("incorrect scheduler state without SQL publication bit: %v, %s", intent, got)
		}
	}
	var cmd string
	if err := database.DB.QueryRow("SELECT command FROM crons WHERE id=5").Scan(&cmd); err != nil || cmd != "echo independent" {
		t.Fatal("same-named independent cron changed")
	}
}

func TestRustSchedulerMispairRefusesBeforeExternalRetirement(t *testing.T) {
	old := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = old })
	const first = "/home/fluxo/first.test"
	const second = "/home/fluxo/second.test"
	if _, err := database.DB.Exec(`INSERT INTO sites(id,domain,path,app_type,app_port)
		VALUES(1,'first.test',?,'laravel-rust',8081),(2,'second.test',?,'laravel-rust',8082)`, first, second); err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB.Exec(`INSERT INTO crons(id,site_id,name,expression,command,user)
		VALUES(11,1,?,'* * * * *',?,'fluxo'),(22,2,?,'* * * * *',?,'fluxo')`,
		laravelrust.SchedulerName, laravelrust.SchedulerCommand(first), laravelrust.SchedulerName, laravelrust.SchedulerCommand(second)); err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB.Exec("INSERT INTO rust_site_schedulers(site_id,cron_id,registration_id) VALUES(1,22,?)", uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	oldRetire := retireRustSchedule
	t.Cleanup(func() { retireRustSchedule = oldRetire })
	retireRustSchedule = func(context.Context, maintenancetask.Contract, string, func() error, func() error) error {
		t.Fatal("invalid pair reached external retirement")
		return nil
	}
	w := httptest.NewRecorder()
	(&Server{}).setRustScheduler(w, httptest.NewRequest(http.MethodDelete, "/", nil), 1, false)
	if w.Code != http.StatusConflict {
		t.Fatalf("unverified ownership gave %d %s", w.Code, w.Body)
	}
	var count int
	if err := database.DB.QueryRow("SELECT count(*) FROM crons").Scan(&count); err != nil || count != 2 {
		t.Fatalf("unrelated cron changed: count %d / %v", count, err)
	}
	s := &Server{}
	for _, path := range []struct {
		site, status string
		want         int
	}{{"", "global delete", 409}, {"2", "own-path delete with mispaired intent", 409}, {"1", "wrong-path delete", 404}} {
		t.Run(path.status, func(t *testing.T) {
			req := httptest.NewRequest("DELETE", "/", nil)
			req.SetPathValue("cron_id", "22")
			req.SetPathValue("id", path.site)
			w := httptest.NewRecorder()
			s.handleDeleteCron()(w, req)
			if w.Code != path.want {
				t.Fatalf("generic delete returned %d %s", w.Code, w.Body)
			}
		})
	}
	req := httptest.NewRequest("POST", "/", nil)
	req.SetPathValue("cron_id", "22")
	w = httptest.NewRecorder()
	s.handleRunCron()(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("generic run changed the owned cron: %d %s", w.Code, w.Body)
	}
	for _, site := range []string{"1", "2"} {
		req := httptest.NewRequest("DELETE", "/", nil)
		req.SetPathValue("id", site)
		w := httptest.NewRecorder()
		s.handleDeleteSite()(w, req)
		if w.Code != http.StatusConflict {
			t.Fatalf("teardown of inconsistent pair (%s) returned %d %s", site, w.Code, w.Body)
		}
	}
	if err := database.DB.QueryRow("SELECT count(*) FROM crons").Scan(&count); err != nil || count != 2 {
		t.Fatalf("generic route changed a cron row: count %d / %v", count, err)
	}
}

func TestRustWorkerReservationRefusesGenericControlAndSiteTeardown(t *testing.T) {
	old := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = old })
	if _, err := database.DB.Exec(`INSERT INTO sites(id,domain,path,app_type,app_port)
		VALUES(1,'rust.test','/home/fluxo/rust.test','laravel-rust',8081);
		INSERT INTO daemons(id,site_id,managed_kind,command,directory,status)
		VALUES(73,1,'laravel_rust_queue','do not act on this unit','/home/fluxo/rust.test','rust_setup_reserved');`); err != nil {
		t.Fatal(err)
	}
	s := &Server{}
	for _, control := range []http.HandlerFunc{s.handleStartDaemon(), s.handleStopDaemon(), s.handleRestartDaemon()} {
		for _, site := range []string{"", "1"} {
			req := httptest.NewRequest("POST", "/", nil)
			req.SetPathValue("id", site)
			req.SetPathValue("daemon_id", "73")
			w := httptest.NewRecorder()
			control(w, req)
			if w.Code != http.StatusConflict {
				t.Fatalf("generic control reached the conflicted reservation: %d %s", w.Code, w.Body)
			}
		}
	}
	req := httptest.NewRequest("DELETE", "/", nil)
	req.SetPathValue("id", "1")
	w := httptest.NewRecorder()
	s.handleDeleteSite()(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("teardown reached the conflicted reservation: %d %s", w.Code, w.Body)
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
