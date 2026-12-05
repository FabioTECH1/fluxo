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
	"fluxo/internal/syscmd"
)

var runtimeMu sync.Mutex

type Site struct {
	Path string
	Port int
}

func Load(siteID int) (Site, error) {
	var config Site
	var appType, strategy string
	if err := database.DB.QueryRow("SELECT path,app_type,deployment_strategy,app_port FROM sites WHERE id=?", siteID).
		Scan(&config.Path, &appType, &strategy, &config.Port); err != nil {
		return config, err
	}
	if appType != laravelgo.AppType || strategy != "standard" || !safeinput.ValidatePortNumber(config.Port) {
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
	return database.DB.QueryRow("SELECT COUNT(*) FROM daemons WHERE site_id=? AND managed_kind=?", siteID, kind).Scan(&count) == nil && count > 0
}

func roleIDs(siteID int) ([]int, error) {
	rows, err := database.DB.Query("SELECT id FROM daemons WHERE site_id=? AND managed_kind IN (?,?) ORDER BY CASE managed_kind WHEN ? THEN 0 ELSE 1 END", siteID, laravelgo.AppKind, laravelgo.QueueKind, laravelgo.AppKind)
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
	kind, name := laravelgo.AppKind, "Laravel Go"
	if worker {
		kind, name = laravelgo.QueueKind, "Laravel Go Queue"
	}
	var id, count int
	if err := database.DB.QueryRow("SELECT COUNT(*),COALESCE(MIN(id),0) FROM daemons WHERE site_id=? AND managed_kind=?", siteID, kind).Scan(&count, &id); err != nil {
		return 0, err
	}
	if count > 1 {
		return 0, errors.New("duplicate managed Laravel Go processes require reconciliation")
	}
	command := laravelgo.Command(config.Path, config.Port, worker)
	created := false
	if count == 0 {
		result, err := database.DB.Exec(`INSERT INTO daemons(site_id,name,managed_kind,command,directory,user,instances,status,start_seconds,stop_seconds,stop_signal,restart_on_deploy)
VALUES(?,?,?,?,?,'fluxo',1,'stopped',1,60,'SIGTERM',1)`, siteID, name, kind, command, config.Path)
		if err != nil {
			return 0, err
		}
		value, err := result.LastInsertId()
		if err != nil {
			return 0, err
		}
		id, created = int(value), true
	}
	if _, err := database.DB.Exec(`UPDATE daemons SET command=?,directory=?,user='fluxo',instances=1,
start_seconds=1,stop_seconds=60,stop_signal='SIGTERM',restart_on_deploy=1 WHERE id=?`, command, config.Path, id); err != nil {
		return 0, err
	}
	if err := daemon.GenerateServiceFile(id, command, config.Path, "fluxo", 1, 60, "SIGTERM"); err != nil {
		if created {
			_, _ = database.DB.Exec("DELETE FROM daemons WHERE id=?", id)
		}
		return 0, err
	}
	if err := daemon.Reload(ctx); err != nil {
		return 0, err
	}
	return id, nil
}

func StartRoles(ctx context.Context, siteID int) error {
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	var appID int
	if err := database.DB.QueryRow("SELECT id FROM daemons WHERE site_id=? AND managed_kind=?", siteID, laravelgo.AppKind).Scan(&appID); err != nil {
		return err
	}
	ids, err := roleIDs(siteID)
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
	ids, err := roleIDs(siteID)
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
	ids, err := roleIDs(siteID)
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
		var id int
		err := database.DB.QueryRow("SELECT id FROM daemons WHERE site_id=? AND managed_kind=?", siteID, laravelgo.QueueKind).Scan(&id)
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
	capabilities, err := laravelgo.DetectCapabilities(laravelgo.RuntimePath(config.Path))
	if err != nil || !capabilities.QueueWorker {
		return errors.New("deploy a Laravel Go app with a queue worker command first")
	}
	if _, err := RunCommand(ctx, config, "migrate:status"); err != nil {
		return errors.New("Laravel Go database preflight failed")
	}
	id, err := ensureRole(ctx, siteID, config, true)
	if err != nil {
		return err
	}
	if !daemon.IsActive(ctx, id) {
		if err := daemon.EnableAndStart(ctx, id); err != nil {
			return err
		}
	}
	if err := daemon.WaitHealthy(ctx, id); err != nil {
		return err
	}
	_, err = database.DB.Exec("UPDATE daemons SET status='active' WHERE id=?", id)
	return err
}

func RunCommand(ctx context.Context, config Site, args ...string) (string, error) {
	return syscmd.RunApplicationProbeEnv(ctx, 30*time.Second, "fluxo", config.Path,
		[]string{"APP_BASE_PATH=" + laravelgo.RuntimePath(config.Path)}, filepath.Join(laravelgo.RuntimePath(config.Path), "app"), args...)
}

func Previous(config Site) (string, error) {
	previous, err := os.Readlink(laravelgo.RuntimePath(config.Path))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(previous, "releases/") || filepath.Clean(previous) != previous || strings.Contains(strings.TrimPrefix(previous, "releases/"), "/") {
		return "", errors.New("Laravel Go runtime pointer is outside its release directory")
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
			return errors.New("Laravel Go HTTP /up health check did not return 200")
		case <-time.After(200 * time.Millisecond):
		}
	}
}
