package laravelgoruntime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/safeinput"
	"fluxo/internal/services/daemon"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/laravelrust"
	"fluxo/internal/syscmd"
)

var runtimeMu sync.Mutex

var generateRoleUnit = daemon.GenerateServiceFile
var reloadRoleUnits = daemon.Reload
var removeRoleUnit = daemon.Delete

func deleteNewRustRole(id, siteID int, kind string, original error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if cleanup := removeRoleUnit(ctx, id); cleanup != nil {
		_, persistErr := database.DB.Exec("UPDATE daemons SET status='rust_setup_failed' WHERE id=? AND site_id=? AND managed_kind=?", id, siteID, kind)
		return errors.Join(original, cleanup, persistErr)
	}
	_, err := database.DB.Exec("DELETE FROM daemons WHERE id=? AND site_id=? AND managed_kind=?", id, siteID, kind)
	return errors.Join(original, err)
}

type Site struct {
	Path    string
	Port    int
	AppType string
}

func Load(siteID int) (Site, error) {
	var config Site
	var strategy string
	if err := database.DB.QueryRow("SELECT path,app_type,deployment_strategy,app_port FROM sites WHERE id=?", siteID).
		Scan(&config.Path, &config.AppType, &strategy, &config.Port); err != nil {
		return config, err
	}
	if (config.AppType != laravelgo.AppType && config.AppType != laravelrust.AppType) || strategy != "standard" || !safeinput.ValidatePortNumber(config.Port) {
		return config, errors.New("invalid Laravel Go runtime configuration")
	}
	path, err := safeinput.NormalizeManagedSitePath(config.Path)
	if err != nil {
		return config, err
	}
	config.Path = path
	return config, nil
}

func HasRole(siteID int, kind string) bool {
	var count int
	return database.DB.QueryRow("SELECT COUNT(*) FROM daemons WHERE site_id=? AND managed_kind=? AND (managed_kind!='laravel_rust_queue' OR status NOT IN ('rust_setup_pending','rust_setup_failed'))", siteID, kind).Scan(&count) == nil && count > 0
}

func (s Site) Kinds() (app, queue string) {
	if s.AppType == laravelrust.AppType {
		return laravelrust.AppKind, laravelrust.QueueKind
	}
	return laravelgo.AppKind, laravelgo.QueueKind
}

func (s Site) Label() string {
	if s.AppType == laravelrust.AppType {
		return "Laravel Rust"
	}
	return "Laravel Go"
}

func (s Site) ArtifactPath() string {
	if s.AppType == laravelrust.AppType {
		return laravelrust.RuntimePath(s.Path)
	}
	return laravelgo.RuntimePath(s.Path)
}

func roleIDs(siteID int, config Site) ([]int, error) {
	app, worker := config.Kinds()
	rows, err := database.DB.Query("SELECT id FROM daemons WHERE site_id=? AND managed_kind IN (?,?) AND (managed_kind!='laravel_rust_queue' OR status NOT IN ('rust_setup_pending','rust_setup_failed')) ORDER BY CASE managed_kind WHEN ? THEN 0 ELSE 1 END", siteID, app, worker, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func ensureRole(ctx context.Context, siteID int, config Site, worker bool) (int, error) {
	appKind, workerKind := config.Kinds()
	kind, name := appKind, config.Label()
	if worker {
		kind, name = workerKind, name+" Queue"
	}
	var id, count int
	if err := database.DB.QueryRow("SELECT COUNT(*),COALESCE(MIN(id),0) FROM daemons WHERE site_id=? AND managed_kind=?", siteID, kind).Scan(&count, &id); err != nil {
		return 0, err
	}
	if count > 1 {
		return 0, fmt.Errorf("duplicate managed %s processes require reconciliation", config.Label())
	}
	command := laravelgo.Command(config.Path, config.Port, worker)
	directory := config.Path
	if config.AppType == laravelrust.AppType {
		command = laravelrust.Command(config.Path, config.Port, worker)
		// The pointer is created before the service is started.
		directory = config.ArtifactPath()
	}
	created := false
	if count == 0 {
		status := "stopped"
		if kind == laravelrust.QueueKind {
			status = "rust_setup_pending"
		}
		result, err := database.DB.Exec(`INSERT INTO daemons(site_id,name,managed_kind,command,directory,user,instances,status,start_seconds,stop_seconds,stop_signal,restart_on_deploy)
VALUES(?,?,?,?,?,'fluxo',1,?,1,60,'SIGTERM',1)`, siteID, name, kind, command, directory, status)
		if err != nil {
			return 0, err
		}
		value, err := result.LastInsertId()
		if err != nil {
			return 0, err
		}
		id, created = int(value), true
	}
	fail := func(err error) (int, error) {
		if created && config.AppType == laravelrust.AppType {
			return 0, deleteNewRustRole(id, siteID, kind, err)
		}
		return 0, err
	}
	if _, err := database.DB.Exec(`UPDATE daemons SET command=?,directory=?,user='fluxo',instances=1,
start_seconds=1,stop_seconds=60,stop_signal='SIGTERM',restart_on_deploy=1 WHERE id=?`, command, directory, id); err != nil {
		return fail(err)
	}
	if err := generateRoleUnit(id, command, directory, "fluxo", 1, 60, "SIGTERM"); err != nil {
		if created && config.AppType != laravelrust.AppType {
			_, _ = database.DB.Exec("DELETE FROM daemons WHERE id=?", id)
		}
		return fail(err)
	}
	if err := reloadRoleUnits(ctx); err != nil {
		return fail(err)
	}

	return id, nil
}

func StartRoles(ctx context.Context, siteID int) error {
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	app, _ := config.Kinds()
	var appID int
	if err := database.DB.QueryRow("SELECT id FROM daemons WHERE site_id=? AND managed_kind=?", siteID, app).Scan(&appID); err != nil {
		return err
	}
	ids, err := roleIDs(siteID, config)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := daemon.Enable(ctx, id); err != nil {
			return err
		}
		if err := daemon.RestartAndWait(ctx, id); err != nil {
			return err
		}
		if _, err := database.DB.Exec("UPDATE daemons SET status='active' WHERE id=?", id); err != nil {
			return err
		}
		if id == appID {
			if err := Health(ctx, config); err != nil {
				return err
			}
		}
	}
	return nil
}

func StopRoles(ctx context.Context, siteID int) error {
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	ids, err := roleIDs(siteID, config)
	if err != nil {
		return err
	}
	for i := len(ids) - 1; i >= 0; i-- {
		id := ids[i]
		if err := daemon.Stop(ctx, id); err != nil {
			return err
		}
		if _, err := database.DB.Exec("UPDATE daemons SET status='stopped' WHERE id=?", id); err != nil {
			return err
		}
	}
	return nil
}

func DisableRoles(ctx context.Context, siteID int) error {
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	ids, err := roleIDs(siteID, config)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := daemon.Disable(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func EnsureApp(ctx context.Context, siteID int) error {
	runtimeMu.Lock()
	defer runtimeMu.Unlock()
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	_, err = ensureRole(ctx, siteID, config, false)
	return err
}

func SetWorker(ctx context.Context, siteID int, enabled bool) error {
	runtimeMu.Lock()
	defer runtimeMu.Unlock()
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	if !enabled {
		_, worker := config.Kinds()
		var id int
		err := database.DB.QueryRow("SELECT id FROM daemons WHERE site_id=? AND managed_kind=?", siteID, worker).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := daemon.Delete(ctx, id); err != nil {
			return err
		}
		_, err = database.DB.Exec("DELETE FROM daemons WHERE id=?", id)
		return err
	}
	if config.AppType == laravelrust.AppType {
		release, err := laravelrust.ActiveRelease(config.Path)
		if err != nil {
			return errors.New("deploy a Laravel Rust application first")
		}
		capabilities, err := laravelrust.InspectRelease(release)
		if err != nil || !capabilities.QueueWorker {
			return errors.New("deploy a Laravel Rust app with a queue worker command first")
		}
		connection, err := laravelrust.EnvValue(config.Path, "QUEUE_CONNECTION")
		if err != nil || (connection != "database" && connection != "redis" && connection != "sqs") {
			return errors.New("configure an asynchronous Rust queue connection before enabling the worker")
		}
		if connection == "database" {
			if _, err := RunCommand(ctx, config, "migrate:status"); err != nil {
				return errors.New("Laravel Rust database preflight failed")
			}
		}
	} else {
		capabilities, err := laravelgo.DetectCapabilities(laravelgo.RuntimePath(config.Path))
		if err != nil || !capabilities.QueueWorker {
			return errors.New("deploy a Laravel Go app with a queue worker command first")
		}
		if _, err := RunCommand(ctx, config, "migrate:status"); err != nil {
			return errors.New("Laravel Go database preflight failed")
		}
	}
	_, workerKind := config.Kinds()
	createdRustWorker := config.AppType == laravelrust.AppType && !HasRole(siteID, workerKind)
	rollbackWorker := func(id int, startup error) error {
		if !createdRustWorker {
			return startup
		}
		return deleteNewRustRole(id, siteID, workerKind, startup)
	}
	id, err := ensureRole(ctx, siteID, config, true)
	if err != nil {
		return err
	}
	if !daemon.IsActive(ctx, id) {
		if err := daemon.EnableAndStart(ctx, id); err != nil {
			return rollbackWorker(id, err)
		}
	}
	if err := daemon.WaitHealthy(ctx, id); err != nil {
		return rollbackWorker(id, err)
	}
	_, err = database.DB.Exec("UPDATE daemons SET status='active' WHERE id=?", id)
	if err != nil {
		return rollbackWorker(id, err)
	}
	return nil
}

func RunCommand(ctx context.Context, config Site, args ...string) (string, error) {
	directory := config.Path
	artifact := config.ArtifactPath()
	if config.AppType == laravelrust.AppType {
		var err error
		artifact, err = laravelrust.ActiveRelease(config.Path)
		if err != nil {
			return "", err
		}
		directory = artifact
	}
	return syscmd.RunApplicationProbeEnv(ctx, 30*time.Second, "fluxo", directory,
		[]string{"APP_BASE_PATH=" + artifact}, filepath.Join(artifact, "app"), args...)
}

func Previous(config Site) (string, error) {
	previous, err := os.Readlink(config.ArtifactPath())
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(previous, "releases/") || filepath.Clean(previous) != previous || strings.Contains(strings.TrimPrefix(previous, "releases/"), "/") {
		return "", fmt.Errorf("%s runtime pointer is outside its release directory", config.Label())
	}
	return previous, nil
}

func Health(ctx context.Context, config Site) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/up", config.Port), nil)
		if err != nil {
			return err
		}
		response, err := client.Do(req)
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s HTTP /up health check did not return 200", config.Label())
		case <-time.After(200 * time.Millisecond):
		}
	}
}
