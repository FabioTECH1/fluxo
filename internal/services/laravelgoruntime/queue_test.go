package laravelgoruntime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelgo"
)

func TestGoQueuePreflightRequiresDatabaseOnlyForDatabaseDriver(t *testing.T) {
	oldRead, oldCaps, oldPreflight := readQueueConnection, goWorkerCapabilities, queuePreflight
	t.Cleanup(func() { readQueueConnection, goWorkerCapabilities, queuePreflight = oldRead, oldCaps, oldPreflight })
	goWorkerCapabilities = func(string) (laravelgo.Capabilities, error) { return laravelgo.Capabilities{QueueWorker: true}, nil }
	for _, connection := range []string{"database", "redis", "sqs", "sync", "discard", ""} {
		t.Run(connection, func(t *testing.T) {
			readQueueConnection = func(Site) (string, error) { return connection, nil }
			checks := 0
			queuePreflight = func(_ context.Context, _ Site, args ...string) (string, error) {
				checks++
				if len(args) != 1 || args[0] != "migrate:status" {
					t.Fatal("unexpected preflight command")
				}
				return "", nil
			}
			err := verifyGoWorker(t.Context(), Site{AppType: laravelgo.AppType, Path: "/home/fluxo/queue.test"})
			if (err == nil) != AsyncQueueConnection(connection) || (checks == 1) != (connection == "database") {
				t.Fatalf("connection %q: %v, database checks %d", connection, err, checks)
			}
		})
	}
}

func TestGoWorkerUsesSelectedConnectionAndRefusesDriftBeforeMutation(t *testing.T) {
	oldDB := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	oldRead, oldCheck, oldSSR, oldPreflight := readQueueConnection, checkGoWorker, checkGoSSR, preflightGoSSR
	checkGoSSR = func(context.Context, int, Site) error { return nil }
	preflightGoSSR = checkGoSSR
	oldGenerate, oldReload := generateRoleUnit, reloadRoleUnits
	oldActive, oldStart, oldHealthy := isRoleActive, enableAndStartRole, waitRoleHealthy
	t.Cleanup(func() {
		database.DB.Close()
		database.DB = oldDB
		readQueueConnection, checkGoWorker, checkGoSSR, preflightGoSSR = oldRead, oldCheck, oldSSR, oldPreflight
		generateRoleUnit, reloadRoleUnits = oldGenerate, oldReload
		isRoleActive, enableAndStartRole, waitRoleHealthy = oldActive, oldStart, oldHealthy
	})
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(1,'queue.test','/home/fluxo/queue.test','laravel-go',8080)"); err != nil {
		t.Fatal(err)
	}
	environment := t.TempDir()
	readQueueConnection = func(Site) (string, error) { return laravelgo.QueueConnection(environment) }
	checkGoWorker = func(context.Context, Site) error { return nil }
	generated, started := 0, 0
	generateRoleUnit = func(_ int, command, _, _ string, _, _ int, _ string) error {
		generated++
		if !strings.Contains(command, "queue:work --concurrency=1 ") {
			t.Fatal("the native worker lost its fixed concurrency")
		}
		return nil
	}
	reloadRoleUnits = func(context.Context) error { return nil }
	isRoleActive = func(context.Context, int) bool { return false }
	enableAndStartRole = func(context.Context, int) error { started++; return nil }
	waitRoleHealthy = func(context.Context, int) error { return nil }
	for _, connection := range []string{"database", "redis", "sqs"} {
		if err := os.WriteFile(filepath.Join(environment, ".env"), []byte("QUEUE_CONNECTION="+connection+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		before, _ := os.ReadFile(filepath.Join(environment, ".env"))
		if err := SetWorker(t.Context(), 1, true, connection); err != nil {
			t.Fatal(err)
		}
		var count int
		var command string
		if err := database.DB.QueryRow("SELECT COUNT(*),command FROM daemons WHERE site_id=1 AND managed_kind=?", laravelgo.QueueKind).Scan(&count, &command); err != nil || count != 1 || !strings.HasSuffix(command, " "+connection) {
			t.Fatalf("%s: worker count %d, command %q, %v", connection, count, command, err)
		}
		after, _ := os.ReadFile(filepath.Join(environment, ".env"))
		if string(before) != string(after) {
			t.Fatal("worker enable changed the application's environment")
		}
	}
	if generated != 3 || started != 3 {
		t.Fatal("the three requested connections were not started")
	}
	if err := SetWorker(t.Context(), 1, true, "redis"); err == nil {
		t.Fatal("a stale Redis choice started an SQS worker")
	}
	if generated != 3 || started != 3 {
		t.Fatal("connection drift reached unit mutation")
	}
}

func TestGoWorkerRefreshKeepsExistingDatabaseUnitUntilConnectionChanges(t *testing.T) {
	oldDB := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	oldRead, oldGenerate, oldReload := readQueueConnection, generateRoleUnit, reloadRoleUnits
	t.Cleanup(func() {
		database.DB.Close()
		database.DB = oldDB
		readQueueConnection = oldRead
		generateRoleUnit = oldGenerate
		reloadRoleUnits = oldReload
	})
	config := Site{AppType: laravelgo.AppType, Path: "/home/fluxo/queue.test", Port: 8080}
	original := laravelgo.Command(config.Path, config.Port, true)
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(1,'queue.test',?,'laravel-go',8080)", config.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB.Exec("INSERT INTO daemons(id,site_id,name,managed_kind,command,directory,status) VALUES(1,1,'Queue',?,?,?,'active')", laravelgo.QueueKind, original, config.Path); err != nil {
		t.Fatal(err)
	}
	connection := "database"
	readQueueConnection = func(Site) (string, error) { return connection, nil }
	generated, reloaded := 0, 0
	generateRoleUnit = func(_ int, command, _, _ string, _, _ int, _ string) error {
		generated++
		if !strings.HasSuffix(command, " redis") {
			t.Fatal("wrong updated driver")
		}
		return nil
	}
	reloadRoleUnits = func(context.Context) error { reloaded++; return nil }
	if err := refreshGoWorkerConnection(t.Context(), 1, config); err != nil {
		t.Fatal(err)
	}
	if generated != 0 || reloaded != 0 {
		t.Fatal("unchanged database worker unit was rewritten")
	}
	connection = "redis"
	if err := refreshGoWorkerConnection(t.Context(), 1, config); err != nil {
		t.Fatal(err)
	}
	if generated != 1 || reloaded != 1 {
		t.Fatal("changed connection did not refresh its unit")
	}
	if err := refreshGoWorkerConnection(t.Context(), 1, config); err != nil {
		t.Fatal(err)
	}
	if generated != 1 || reloaded != 1 {
		t.Fatal("unchanged Redis unit was rewritten")
	}
	var command string
	if err := database.DB.QueryRow("SELECT command FROM daemons WHERE id=1").Scan(&command); err != nil || !strings.HasSuffix(command, " redis") {
		t.Fatal("updated connection was not saved")
	}
}
