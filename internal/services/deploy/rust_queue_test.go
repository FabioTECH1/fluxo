package deploy

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"fluxo/internal/database"
)

func TestLegacyNullSiteTypeReachesPHPDeploymentRunner(t *testing.T) {
	old := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = old })
	t.Setenv("FLUXO_ENV", "dev")
	if _, err := database.DB.Exec(`INSERT INTO sites(id,domain,path,app_type,repository,branch,php_version,deployment_strategy,web_root,deploy_script,deploy_script_mode,node_preset,node_mode,package_manager,build_command,start_command,static_output_dir)
VALUES(1,'legacy.test','/home/fluxo/legacy.test',NULL,'','main','8.4','standard','/public','true','legacy','','','','','','');
INSERT INTO deployments(id,site_id,status) VALUES(1,1,'pending');`); err != nil {
		t.Fatal(err)
	}
	calls := 0
	run := func(_ context.Context, _ int, _ int64, _ string, _ string, _ string, env map[string]string, _ LogBroadcaster) (string, error) {
		calls++
		if env["FLUXO_APP_TYPE"] != "php" {
			t.Error("legacy site did not resolve to PHP")
		}
		return "", errors.New("inert legacy deployment stop")
	}
	processDeploymentWithRunner(1, 1, run)
	if calls != 1 {
		var reason string
		database.DB.QueryRow("SELECT failure_reason FROM deployments WHERE id=1").Scan(&reason)
		t.Fatalf("legacy deployment never reached runner: %d %s", calls, reason)
	}
}

func TestRustQueueShutdownDrainsBlockedAdmissionWithoutClaim(t *testing.T) {
	oldDB := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = oldDB })
	if _, err := database.DB.Exec(`INSERT INTO sites(id,domain,path,app_type,app_port)
		VALUES(1,'queue.test','/home/fluxo/queue.test','laravel-rust',8081);
		INSERT INTO deployments(id,site_id,status) VALUES(1,1,'pending')`); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLUXO_ENV", "prod")
	service, stop := context.WithCancel(t.Context())
	defer stop()
	rustQueue.Lock()
	oldContext := rustQueue.ctx
	rustQueue.Unlock()
	oldAcquire := queueLifecycle
	t.Cleanup(func() {
		SetServiceContext(oldContext)
		queueLifecycle = oldAcquire
	})
	SetServiceContext(service)

	entered, cancelled, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	queueLifecycle = func(ctx context.Context, _ bool) (func(), error) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-release
		// Even a lock successfully handed back during shutdown cannot
		// authorize a new running row after the service is cancelled.
		return func() {}, nil
	}
	go func() {
		(&SiteQueue{running: true}).workerLoop(1)
		close(done)
	}()
	defer func() {
		stop()
		close(release)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("Rust queue did not exit")
		}
		var status string
		if err := database.DB.QueryRow("SELECT status FROM deployments WHERE id=1").Scan(&status); err != nil || status != "pending" {
			t.Errorf("shutdown changed the pending row: %q %v", status, err)
		}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("queue did not reach lifecycle admission")
	}
	stop()
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("blocked lifecycle admission did not receive service cancellation")
	}
	drain, cancelDrain := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancelDrain()
	if err := WaitForRustDeployments(drain); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown reported a complete drain while admission still owned work: %v", err)
	}
}

func TestQueueProcessesLegacyNullAppType(t *testing.T) {
	t.Setenv("FLUXO_ENV", "dev")
	oldDB := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = oldDB })
	if _, err := database.DB.Exec(`INSERT INTO sites(id,domain,path,app_type)
		VALUES(1,'old.test','/home/fluxo/old.test',NULL);
		INSERT INTO deployments(id,site_id,status) VALUES(1,1,'pending'),(2,1,'pending')`); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		(&SiteQueue{running: true}).workerLoop(1)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("legacy nullable app type blocked the deployment queue")
	}
	var count int
	if err := database.DB.QueryRow("SELECT count(*) FROM deployments WHERE status='failed'").Scan(&count); err != nil || count != 2 {
		t.Fatalf("queue failed to reach normal per-job failure handling: %d %v", count, err)
	}
}
