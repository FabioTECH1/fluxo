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
var observeRustWorker = daemon.ObserveRustWorker
var isRoleActive = daemon.IsActive
var enableAndStartRole = daemon.EnableAndStart
var waitRoleHealthy = daemon.WaitHealthy
var checkRustWorker = verifyRustWorker

func lookupRole(siteID int, kind string) (id, count int, err error) {
	err = database.DB.QueryRow("SELECT COUNT(*),COALESCE(MIN(id),0) FROM daemons WHERE site_id=? AND managed_kind=?", siteID, kind).Scan(&count, &id)
	return
}

var findRole = lookupRole

func deleteNewRustRole(id, siteID int, kind string, original error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if kind == laravelrust.QueueKind {
		var command, path, status string
		err := database.DB.QueryRowContext(ctx, "SELECT command,directory,status FROM daemons WHERE id=? AND site_id=? AND managed_kind=?", id, siteID, kind).
			Scan(&command, &path, &status)
		if err != nil || status != "rust_setup_pending" && status != "rust_setup_failed" {
			return errors.Join(original, err)
		}
		if _, _, _, err := observeRustWorker(ctx, id, command, path); err != nil {
			return errors.Join(original, err)
		}
	}
	if cleanup := removeRoleUnit(ctx, id); cleanup != nil {
		_, persistErr := database.DB.Exec("UPDATE daemons SET status='rust_setup_failed' WHERE id=? AND site_id=? AND managed_kind=?", id, siteID, kind)
		return errors.Join(original, cleanup, persistErr)
	}
	result, err := database.DB.Exec("DELETE FROM daemons WHERE id=? AND site_id=? AND managed_kind=? AND (managed_kind!='laravel_rust_queue' OR status IN ('rust_setup_pending','rust_setup_failed'))", id, siteID, kind)
	if err != nil {
		return errors.Join(original, err)
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return errors.Join(original, errors.New("Rust runtime ownership changed during cleanup"))
	}
	return original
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
	enabled, _ := RoleEnabled(siteID, kind)
	return enabled
}

func RoleEnabled(siteID int, kind string) (bool, error) {
	var count int
	err := database.DB.QueryRow("SELECT COUNT(*) FROM daemons WHERE site_id=? AND managed_kind=? AND (managed_kind!='laravel_rust_queue' OR status NOT IN ('rust_setup_reserved','rust_setup_pending','rust_setup_failed'))", siteID, kind).Scan(&count)
	return count > 0, err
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
	rows, err := database.DB.Query("SELECT id FROM daemons WHERE site_id=? AND managed_kind IN (?,?) AND (managed_kind!='laravel_rust_queue' OR status NOT IN ('rust_setup_reserved','rust_setup_pending','rust_setup_failed')) ORDER BY CASE managed_kind WHEN ? THEN 0 ELSE 1 END", siteID, app, worker, app)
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

func WorkerSetupState(siteID int) string {
	var status string
	err := database.DB.QueryRow("SELECT status FROM daemons WHERE site_id=? AND managed_kind=?", siteID, laravelrust.QueueKind).Scan(&status)
	if err != nil && !errors.Is(err, sql.ErrNoRows) || status == "rust_setup_failed" {
		return "needs_recovery"
	}
	if status == "rust_setup_pending" || status == "rust_setup_reserved" {
		return "pending"
	}
	return ""
}

// CheckRustWorkerUnit protects generic service controls from adopting a
// reserved or replaced systemd unit. Feature recovery owns transitional rows.
var ErrRustWorkerUnitAbsent = errors.New("the owned Rust queue worker unit is missing")

func CheckRustWorkerUnit(ctx context.Context, siteID, unitID int, status string) error {
	if status == "rust_setup_reserved" || status == "rust_setup_pending" || status == "rust_setup_failed" {
		return errors.New("Rust queue worker setup needs recovery from the feature control")
	}
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	if config.AppType != laravelrust.AppType {
		return errors.New("Rust queue worker has the wrong site owner")
	}
	var command, directory, user string
	if err := database.DB.QueryRowContext(ctx, "SELECT command,directory,user FROM daemons WHERE id=? AND site_id=? AND managed_kind=? AND status=?", unitID, siteID, laravelrust.QueueKind, status).Scan(&command, &directory, &user); err != nil {
		return err
	}
	if command != laravelrust.Command(config.Path, config.Port, true) || directory != config.ArtifactPath() || user != "fluxo" {
		return errors.New("Rust queue worker no longer matches its owned configuration")
	}
	present, _, _, err := observeRustWorker(ctx, unitID, command, directory)
	if err == nil && !present {
		return ErrRustWorkerUnitAbsent
	}
	return err
}

func ReconcileRustWorker(ctx context.Context, siteID int) error {
	runtimeMu.Lock()
	defer runtimeMu.Unlock()
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	return reconcileRustWorker(ctx, siteID, config)
}

func reconcileRustWorker(ctx context.Context, siteID int, config Site) error {
	if config.AppType != laravelrust.AppType {
		return nil
	}
	var id, count int
	var status, command, dir, user, signal string
	var instances, start, stop int
	err := database.DB.QueryRowContext(ctx, `SELECT id,status,command,directory,user,instances,start_seconds,stop_seconds,stop_signal,
		(SELECT count(*) FROM daemons WHERE site_id=? AND managed_kind=?)
		FROM daemons WHERE site_id=? AND managed_kind=? AND status IN ('rust_setup_reserved','rust_setup_pending','rust_setup_failed')`,
		siteID, laravelrust.QueueKind, siteID, laravelrust.QueueKind).Scan(&id, &status, &command, &dir, &user, &instances, &start, &stop, &signal, &count)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if count != 1 || command != laravelrust.Command(config.Path, config.Port, true) || dir != config.ArtifactPath() ||
		user != "fluxo" || instances != 1 || start != 1 || stop != 60 || signal != "SIGTERM" {
		return errors.New("Rust queue worker recovery requires its exact saved configuration")
	}
	present, active, enabled, err := observeRustWorker(ctx, id, command, dir)
	if err != nil {
		return err
	}
	if status == "rust_setup_reserved" {
		if present || active || enabled {
			return errors.New("Rust queue worker reservation conflicts with an existing unit")
		}
		_, err := database.DB.ExecContext(ctx, "DELETE FROM daemons WHERE id=? AND site_id=? AND managed_kind=? AND status='rust_setup_reserved'", id, siteID, laravelrust.QueueKind)
		return err
	}
	if status == "rust_setup_pending" && active && enabled {
		if err := waitRoleHealthy(ctx, id); err != nil {
			return err
		}
		return promoteRustWorker(ctx, id, siteID)
	}
	return deleteNewRustRole(id, siteID, laravelrust.QueueKind, nil)
}

func promoteRustWorker(ctx context.Context, id, siteID int) error {
	result, err := database.DB.ExecContext(ctx, "UPDATE daemons SET status='active' WHERE id=? AND site_id=? AND managed_kind=? AND status='rust_setup_pending'", id, siteID, laravelrust.QueueKind)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return errors.New("Rust queue worker state changed before activation")
	}
	return nil
}

func ensureRole(ctx context.Context, siteID int, config Site, worker bool) (int, bool, error) {
	appKind, workerKind := config.Kinds()
	kind, name := appKind, config.Label()
	if worker {
		kind, name = workerKind, name+" Queue"
	}
	id, count, err := findRole(siteID, kind)
	if err != nil {
		return 0, false, err
	}
	if count > 1 {
		return 0, false, fmt.Errorf("duplicate managed %s processes require reconciliation", config.Label())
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
			status = "rust_setup_reserved"
		}
		result, err := database.DB.Exec(`INSERT INTO daemons(site_id,name,managed_kind,command,directory,user,instances,status,start_seconds,stop_seconds,stop_signal,restart_on_deploy)
VALUES(?,?,?,?,?,'fluxo',1,?,1,60,'SIGTERM',1)`, siteID, name, kind, command, directory, status)
		if err != nil {
			return 0, false, err
		}
		value, err := result.LastInsertId()
		if err != nil {
			return 0, false, err
		}
		id, created = int(value), true
	}
	fail := func(err error) (int, bool, error) {
		if created && config.AppType == laravelrust.AppType {
			return 0, false, deleteNewRustRole(id, siteID, kind, err)
		}
		return 0, false, err
	}
	if kind == laravelrust.QueueKind {
		present, _, _, err := observeRustWorker(ctx, id, command, directory)
		if err != nil {
			return 0, false, err
		}
		if created {
			if present {
				return 0, false, errors.New("Rust queue worker reservation conflicts with an existing unit")
			}
			result, err := database.DB.ExecContext(ctx, "UPDATE daemons SET status='rust_setup_pending' WHERE id=? AND site_id=? AND managed_kind=? AND status='rust_setup_reserved'", id, siteID, kind)
			if err != nil {
				return 0, false, err
			}
			if affected, err := result.RowsAffected(); err != nil || affected != 1 {
				return 0, false, errors.New("Rust queue worker reservation changed")
			}
		}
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

	return id, created, nil
}

func StartRoles(ctx context.Context, siteID int) error {
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	if config.AppType == laravelrust.AppType {
		if err := ReconcileRustWorker(ctx, siteID); err != nil {
			return err
		}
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
	if config.AppType == laravelrust.AppType {
		if err := ReconcileRustWorker(ctx, siteID); err != nil {
			return err
		}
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
	if config.AppType == laravelrust.AppType {
		if err := ReconcileRustWorker(ctx, siteID); err != nil {
			return err
		}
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
	if err := reconcileRustWorker(ctx, siteID, config); err != nil {
		return err
	}
	_, _, err = ensureRole(ctx, siteID, config, false)
	return err
}

func SetWorker(ctx context.Context, siteID int, enabled bool) error {
	runtimeMu.Lock()
	defer runtimeMu.Unlock()
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	if err := reconcileRustWorker(ctx, siteID, config); err != nil {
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
		if config.AppType == laravelrust.AppType {
			if _, _, _, err := observeRustWorker(ctx, id, laravelrust.Command(config.Path, config.Port, true), config.ArtifactPath()); err != nil {
				return err
			}
		}
		if err := removeRoleUnit(ctx, id); err != nil {
			return err
		}
		_, err = database.DB.Exec("DELETE FROM daemons WHERE id=?", id)
		return err
	}
	if config.AppType == laravelrust.AppType {
		if err := checkRustWorker(ctx, config); err != nil {
			return err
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
	return startWorker(ctx, siteID, config)
}

func verifyRustWorker(ctx context.Context, config Site) error {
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
	return nil
}

func startWorker(ctx context.Context, siteID int, config Site) error {
	id, created, err := ensureRole(ctx, siteID, config, true)
	if err != nil {
		return err
	}
	_, workerKind := config.Kinds()
	createdRustWorker := config.AppType == laravelrust.AppType && created
	rollbackWorker := func(id int, startup error) error {
		if !createdRustWorker {
			return startup
		}
		return deleteNewRustRole(id, siteID, workerKind, startup)
	}
	if !isRoleActive(ctx, id) {
		if err := enableAndStartRole(ctx, id); err != nil {
			return rollbackWorker(id, err)
		}
	}
	if err := waitRoleHealthy(ctx, id); err != nil {
		return rollbackWorker(id, err)
	}
	if createdRustWorker {
		// A failed or interrupted promotion leaves an exact pending row to
		// reconcile against systemd before the next lifecycle operation.
		return promoteRustWorker(ctx, id, siteID)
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
