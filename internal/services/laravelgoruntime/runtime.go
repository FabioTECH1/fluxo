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
var stopRole = daemon.Stop
var startStoppedRole = daemon.Start
var observeRustWorker = daemon.ObserveLaravelService
var isRoleActive = daemon.IsActive
var enableAndStartRole = daemon.EnableAndStart
var waitRoleHealthy = daemon.WaitHealthy
var checkRustWorker = verifyRustWorker
var checkGoWorker = verifyGoWorker
var readQueueConnection = Site.QueueConnection
var goWorkerCapabilities = laravelgo.DetectCapabilities
var queuePreflight = RunCommand
var checkGoSSR = CheckGoSSR
var preflightGoSSR = PreflightGoSSRStart

func AsyncQueueConnection(connection string) bool {
	return connection == "database" || connection == "redis" || connection == "sqs"
}

func (s Site) QueueConnection() (string, error) {
	if s.AppType == laravelrust.AppType {
		return laravelrust.EnvValue(s.Path, "QUEUE_CONNECTION")
	}
	return laravelgo.QueueConnection(s.Path)
}

func lookupRole(siteID int, kind string) (id, count int, err error) {
	err = database.DB.QueryRow("SELECT COUNT(*),COALESCE(MIN(id),0) FROM daemons WHERE site_id=? AND managed_kind=?", siteID, kind).Scan(&count, &id)
	return
}

var findRole = lookupRole

func deleteNewRustRole(id, siteID int, kind string, original error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if laravelrust.IsRole(kind) {
		var status string
		err := database.DB.QueryRowContext(ctx, "SELECT status FROM daemons WHERE id=? AND site_id=? AND managed_kind=?", id, siteID, kind).Scan(&status)
		if err != nil || status != "rust_setup_pending" && status != "rust_setup_failed" {
			return errors.Join(original, errors.New("Rust service cleanup requires an owned pending setup"), err)
		}
		config, err := Load(siteID)
		if err != nil {
			return errors.Join(original, err)
		}
		if _, _, _, err := checkRustRole(ctx, siteID, config, id, kind, status, true); err != nil {
			return errors.Join(original, err)
		}
	}
	if cleanup := removeRoleUnit(ctx, id); cleanup != nil {
		_, persistErr := database.DB.Exec("UPDATE daemons SET status='rust_setup_failed' WHERE id=? AND site_id=? AND managed_kind=?", id, siteID, kind)
		return errors.Join(original, cleanup, persistErr)
	}
	result, err := database.DB.Exec("DELETE FROM daemons WHERE id=? AND site_id=? AND managed_kind=? AND status IN ('rust_setup_pending','rust_setup_failed')", id, siteID, kind)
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
	rows, err := database.DB.Query("SELECT id FROM daemons WHERE site_id=? AND managed_kind IN (?,?) AND (managed_kind NOT IN ('laravel_rust_app','laravel_rust_queue') OR status NOT IN ('rust_setup_reserved','rust_setup_pending','rust_setup_failed')) ORDER BY CASE managed_kind WHEN ? THEN 0 ELSE 1 END", siteID, app, worker, app)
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

var ErrRustWorkerUnitAbsent = errors.New("the owned Rust service unit is missing")

// CheckRustRoleUnit protects generic controls from adopting a reserved or
// replaced unit. Feature recovery owns transitional rows.
func CheckRustRoleUnit(ctx context.Context, siteID, unitID int, kind, status string) error {
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	if config.AppType != laravelrust.AppType || !laravelrust.IsRole(kind) {
		return errors.New("Rust service has the wrong site owner")
	}
	roles, err := checkedRustRoles(ctx, siteID, config)
	if err != nil {
		return err
	}
	for _, role := range roles {
		if !role.present || rustRolePending(role.status) {
			return errors.New("Rust service setup needs recovery before controlling this site")
		}
	}
	present, _, _, err := checkRustRole(ctx, siteID, config, unitID, kind, status, false)
	if err == nil && !present {
		return ErrRustWorkerUnitAbsent
	}
	return err
}

func rustRolePending(status string) bool {
	return status == "rust_setup_reserved" || status == "rust_setup_pending" || status == "rust_setup_failed"
}

func checkRustRole(ctx context.Context, siteID int, config Site, id int, kind, status string, recovery bool) (bool, bool, bool, error) {
	if rustRolePending(status) && !recovery {
		return false, false, false, errors.New("Rust service setup needs recovery from the feature control")
	}
	return observeCompiledRole(ctx, siteID, config, id, kind, status)
}

// CheckCompiledRoleUnit verifies a generated Go or Rust service by its
// site, command and installed unit. Callers still need to inspect live
// processes for additional runtimes launched by application code.
func CheckCompiledRoleUnit(ctx context.Context, siteID, id int, kind string) error {
	if siteID <= 0 || id <= 0 {
		return errors.New("service is missing its site or process record")
	}
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	app, queue := config.Kinds()
	if kind != app && kind != queue {
		return errors.New("service has the wrong application owner")
	}
	var status string
	if err := database.DB.QueryRowContext(ctx, "SELECT status FROM daemons WHERE id=? AND site_id=? AND managed_kind=?", id, siteID, kind).Scan(&status); err != nil {
		return err
	}
	if rustRolePending(status) {
		return errors.New("service setup needs recovery")
	}
	present, _, _, err := observeCompiledRole(ctx, siteID, config, id, kind, status)
	if err == nil && !present {
		return errors.New("managed service unit is missing")
	}
	return err
}

func observeCompiledRole(ctx context.Context, siteID int, config Site, id int, kind, status string) (bool, bool, bool, error) {
	var command, directory, user, signal string
	var instances, start, stop, restart, count int
	if err := database.DB.QueryRowContext(ctx, `SELECT command,directory,user,instances,start_seconds,stop_seconds,stop_signal,restart_on_deploy,
		(SELECT count(*) FROM daemons WHERE site_id=? AND managed_kind=?)
		FROM daemons WHERE id=? AND site_id=? AND managed_kind=? AND status=?`,
		siteID, kind, id, siteID, kind, status).Scan(&command, &directory, &user, &instances, &start, &stop, &signal, &restart, &count); err != nil {
		return false, false, false, err
	}
	expected, workDir := laravelgo.Command(config.Path, config.Port, false), config.Path
	if config.AppType == laravelrust.AppType {
		expected, workDir = laravelrust.Command(config.Path, config.Port, false), config.ArtifactPath()
	}
	_, queueKind := config.Kinds()
	if kind == queueKind {
		if _, _, err := ParseWorkerCommand(config, command); err != nil {
			return false, false, false, err
		}
		expected = command
	}
	if count != 1 || command != expected ||
		directory != workDir || user != "fluxo" || instances != 1 || start != 1 || stop != 60 || signal != "SIGTERM" || restart != 1 {
		return false, false, false, fmt.Errorf("%s service no longer matches its owned configuration", config.Label())
	}
	return observeRustWorker(ctx, id, command, directory)
}

type rustRole struct {
	id                       int
	kind, status             string
	present, active, enabled bool
}

func checkedRustRoles(ctx context.Context, siteID int, config Site) ([]rustRole, error) {
	rows, err := database.DB.QueryContext(ctx, "SELECT id,managed_kind,status FROM daemons WHERE site_id=? AND managed_kind IN (?,?) ORDER BY managed_kind", siteID, laravelrust.AppKind, laravelrust.QueueKind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var roles []rustRole
	for rows.Next() {
		var role rustRole
		if err := rows.Scan(&role.id, &role.kind, &role.status); err != nil {
			return nil, err
		}
		roles = append(roles, role)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range roles {
		role := &roles[i]
		role.present, role.active, role.enabled, err = checkRustRole(ctx, siteID, config, role.id, role.kind, role.status, true)
		if err != nil {
			return nil, err
		}
		if role.status == "rust_setup_reserved" && (role.present || role.active || role.enabled) {
			return nil, errors.New("Rust service reservation conflicts with an existing unit")
		}
	}
	return roles, nil
}

func groupRoleIDs(ctx context.Context, siteID int, config Site) ([]int, error) {
	if config.AppType != laravelrust.AppType {
		return roleIDs(siteID, config)
	}
	roles, err := checkedRustRoles(ctx, siteID, config)
	if err != nil {
		return nil, err
	}
	var ids []int
	for _, role := range roles {
		if !role.present || rustRolePending(role.status) {
			return nil, errors.New("Rust service group needs ownership recovery before it can be controlled")
		}
		ids = append(ids, role.id)
	}
	return ids, nil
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
	roles, err := checkedRustRoles(ctx, siteID, config)
	if err != nil {
		return err
	}
	for _, role := range roles {
		switch {
		case role.status == "rust_setup_reserved":
			result, err := database.DB.ExecContext(ctx, "DELETE FROM daemons WHERE id=? AND site_id=? AND managed_kind=? AND status='rust_setup_reserved'", role.id, siteID, role.kind)
			if err := oneRustRole(result, err); err != nil {
				return err
			}
		case role.kind == laravelrust.QueueKind && role.status == "rust_setup_pending" && role.active && role.enabled:
			if err := waitRoleHealthy(ctx, role.id); err != nil {
				return err
			}
			if err := promoteRustWorker(ctx, role.id, siteID); err != nil {
				return err
			}
		case rustRolePending(role.status):
			if err := deleteNewRustRole(role.id, siteID, role.kind, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func oneRustRole(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return errors.Join(errors.New("Rust service ownership changed"), err)
	}
	return nil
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
	command := laravelgo.Command(config.Path, config.Port, false)
	directory := config.Path
	if config.AppType == laravelrust.AppType {
		command = laravelrust.Command(config.Path, config.Port, false)
		directory = config.ArtifactPath()
	}
	if worker {
		settings, err := LoadQueueSettings(siteID)
		if err != nil {
			return 0, false, err
		}
		connection := ""
		if config.AppType == laravelgo.AppType {
			connection, err = readQueueConnection(config)
			if err != nil {
				return 0, false, err
			}
		}
		command, err = WorkerCommand(config, connection, settings)
		if err != nil {
			return 0, false, err
		}
	}
	created := false
	if count == 0 {
		status := "stopped"
		if laravelrust.IsRole(kind) {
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
	if laravelrust.IsRole(kind) {
		var status string
		if err := database.DB.QueryRowContext(ctx, "SELECT status FROM daemons WHERE id=?", id).Scan(&status); err != nil {
			return 0, false, err
		}
		present, active, enabled, err := checkRustRole(ctx, siteID, config, id, kind, status, created)
		if err != nil {
			return 0, false, err
		}
		if created {
			if present || active || enabled {
				return 0, false, errors.New("Rust service reservation conflicts with an existing unit")
			}
			result, err := database.DB.ExecContext(ctx, "UPDATE daemons SET status='rust_setup_pending' WHERE id=? AND site_id=? AND managed_kind=? AND status='rust_setup_reserved'", id, siteID, kind)
			if err := oneRustRole(result, err); err != nil {
				return 0, false, err
			}
		} else if present {
			if worker {
				var current string
				if err := database.DB.QueryRowContext(ctx, "SELECT command FROM daemons WHERE id=?", id).Scan(&current); err != nil {
					return 0, false, err
				}
				if current != command {
					return reconfigureWorkerRole(ctx, siteID, config, id, current, command, status, active)
				}
			}
			return id, false, nil
		}
	}
	if worker && !created && config.AppType == laravelgo.AppType {
		var current, status string
		if err := database.DB.QueryRowContext(ctx, "SELECT command,status FROM daemons WHERE id=?", id).Scan(&current, &status); err != nil {
			return 0, false, err
		}
		if current != command {
			return reconfigureWorkerRole(ctx, siteID, config, id, current, command, status, isRoleActive(ctx, id))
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
	if created && kind == laravelrust.AppKind {
		result, err := database.DB.ExecContext(ctx, "UPDATE daemons SET status='stopped' WHERE id=? AND site_id=? AND managed_kind=? AND status='rust_setup_pending'", id, siteID, kind)
		if err := oneRustRole(result, err); err != nil {
			return fail(err)
		}
	}

	return id, created, nil
}

func StartRoles(ctx context.Context, siteID int) error {
	return restartRoles(ctx, siteID, true)
}

func RestartApplication(ctx context.Context, siteID int) error {
	return restartRoles(ctx, siteID, false)
}

func refreshGoWorkerConnection(ctx context.Context, siteID int, config Site) error {
	id, count, err := findRole(siteID, laravelgo.QueueKind)
	if err != nil || count == 0 {
		return err
	}
	if count != 1 {
		return errors.New("duplicate managed Laravel Go processes require reconciliation")
	}
	connection, err := readQueueConnection(config)
	if err != nil {
		return err
	}
	settings, err := LoadQueueSettings(siteID)
	if err != nil {
		return err
	}
	wanted, err := WorkerCommand(config, connection, settings)
	if err != nil {
		return err
	}
	var current string
	if err := database.DB.QueryRowContext(ctx, "SELECT command FROM daemons WHERE id=? AND site_id=? AND managed_kind=?", id, siteID, laravelgo.QueueKind).Scan(&current); err != nil {
		return err
	}
	if current == wanted {
		return nil
	}
	_, _, err = ensureRole(ctx, siteID, config, true)
	return err
}

func restartRoles(ctx context.Context, siteID int, includeWorker bool) error {
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	if err := preflightGoSSR(ctx, siteID, config); err != nil {
		return err
	}
	if config.AppType == laravelrust.AppType {
		runtimeMu.Lock()
		defer runtimeMu.Unlock()
		if err := reconcileRustWorker(ctx, siteID, config); err != nil {
			return err
		}
	}
	if includeWorker && config.AppType == laravelgo.AppType {
		if err := refreshGoWorkerConnection(ctx, siteID, config); err != nil {
			return err
		}
	}
	if includeWorker && config.AppType == laravelrust.AppType {
		enabled, err := RoleEnabled(siteID, laravelrust.QueueKind)
		if err != nil {
			return err
		}
		if enabled {
			if _, _, err := ensureRole(ctx, siteID, config, true); err != nil {
				return err
			}
		}
	}
	app, _ := config.Kinds()
	var appID int
	if err := database.DB.QueryRow("SELECT id FROM daemons WHERE site_id=? AND managed_kind=?", siteID, app).Scan(&appID); err != nil {
		return err
	}
	ids, err := groupRoleIDs(ctx, siteID, config)
	if err != nil {
		return err
	}
	if err := StartGoSSR(ctx, siteID, config); err != nil {
		return err
	}
	for _, id := range ids {
		if !includeWorker && id != appID {
			continue
		}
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
	if err := checkGoSSR(ctx, siteID, config); err != nil {
		return err
	}
	if config.AppType == laravelrust.AppType {
		runtimeMu.Lock()
		defer runtimeMu.Unlock()
		if err := reconcileRustWorker(ctx, siteID, config); err != nil {
			return err
		}
	}
	ids, err := groupRoleIDs(ctx, siteID, config)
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
	return StopGoSSR(ctx, siteID, config)
}

func DisableRoles(ctx context.Context, siteID int) error {
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	if err := checkGoSSR(ctx, siteID, config); err != nil {
		return err
	}
	if config.AppType == laravelrust.AppType {
		runtimeMu.Lock()
		defer runtimeMu.Unlock()
		if err := reconcileRustWorker(ctx, siteID, config); err != nil {
			return err
		}
	}
	ids, err := groupRoleIDs(ctx, siteID, config)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := daemon.Disable(ctx, id); err != nil {
			return err
		}
	}
	return DisableGoSSR(ctx, siteID, config)
}

func EnsureApp(ctx context.Context, siteID int) error {
	runtimeMu.Lock()
	defer runtimeMu.Unlock()
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	if err := preflightGoSSR(ctx, siteID, config); err != nil {
		return err
	}
	if err := reconcileRustWorker(ctx, siteID, config); err != nil {
		return err
	}
	_, _, err = ensureRole(ctx, siteID, config, false)
	return err
}

func SetWorker(ctx context.Context, siteID int, enabled bool, expectedConnection ...string) error {
	runtimeMu.Lock()
	defer runtimeMu.Unlock()
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	if err := preflightGoSSR(ctx, siteID, config); err != nil {
		return err
	}
	if enabled && len(expectedConnection) > 0 && expectedConnection[0] != "" {
		connection, err := readQueueConnection(config)
		if err != nil || !AsyncQueueConnection(connection) || connection != expectedConnection[0] {
			return errors.New("the queue connection changed; review the app environment before starting the worker")
		}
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
			var command string
			if err := database.DB.QueryRowContext(ctx, "SELECT command FROM daemons WHERE id=?", id).Scan(&command); err != nil {
				return err
			}
			if _, _, err := ParseWorkerCommand(config, command); err != nil {
				return err
			}
			if _, _, _, err := observeRustWorker(ctx, id, command, config.ArtifactPath()); err != nil {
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
	} else if err := checkGoWorker(ctx, config); err != nil {
		return err
	}
	return startWorker(ctx, siteID, config)
}

func verifyGoWorker(ctx context.Context, config Site) error {
	capabilities, err := goWorkerCapabilities(laravelgo.RuntimePath(config.Path))
	if err != nil || !capabilities.QueueWorker {
		return errors.New("deploy a Laravel Go app with a queue worker command first")
	}
	connection, err := readQueueConnection(config)
	if err != nil || !AsyncQueueConnection(connection) {
		return errors.New("configure database, redis or sqs before enabling the Go queue worker")
	}
	if connection == "database" {
		if _, err := queuePreflight(ctx, config, "migrate:status"); err != nil {
			return errors.New("Laravel Go database preflight failed")
		}
	}
	return nil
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
	if err != nil || !AsyncQueueConnection(connection) {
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
