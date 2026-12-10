package laravelgoruntime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/daemon"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/nodetoolchain"
	"fluxo/internal/syscmd"
)

var ssrRuntimeMu sync.Mutex
var inspectSSRNode = nodetoolchain.InspectOwnedNode
var observeSSRUnit = daemon.ObserveLaravelService
var generateSSRUnit = daemon.GenerateServiceFile
var reloadSSRUnits = daemon.Reload
var restartSSRUnit = daemon.RestartAndWait
var enableSSRUnit = daemon.Enable
var stopSSRUnit = daemon.Stop
var disableSSRUnit = daemon.Disable
var deleteSSRUnit = daemon.Delete
var checkSSRListener = verifyGoSSRListener
var ssrRun = syscmd.Run

// goSSRRole keeps the immutable unit contract separate from the next env value.
// A changed URL may replace an owned unit only after this saved contract passes.
type goSSRRole struct {
	id                                       int
	command, directory, user, status, signal string
	instances, start, stop, restart          int
	present, active, enabled                 bool
}

func readGoSSRRoleContract(ctx context.Context, siteID int, config Site) (*goSSRRole, error) {
	rows, err := database.DB.QueryContext(ctx, `SELECT id,command,directory,user,status,instances,start_seconds,stop_seconds,stop_signal,restart_on_deploy FROM daemons WHERE site_id=? AND managed_kind=? ORDER BY id`, siteID, laravelgo.SSRKind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var role *goSSRRole
	for rows.Next() {
		if role != nil {
			return nil, errors.New("duplicate Go SSR services require review")
		}
		role = &goSSRRole{}
		if err := rows.Scan(&role.id, &role.command, &role.directory, &role.user, &role.status, &role.instances, &role.start, &role.stop, &role.signal, &role.restart); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if role == nil {
		return nil, nil
	}
	if role.directory != config.ArtifactPath() || role.user != "fluxo" || role.instances != 1 || role.start != 1 || role.stop != 60 || role.signal != "SIGTERM" || role.restart != 1 {
		return nil, errors.New("Go SSR service no longer matches its owned settings")
	}
	if _, _, _, err := parseGoSSRCommand(role.command, config); err != nil {
		return nil, err
	}
	return role, nil
}

func readGoSSRRole(ctx context.Context, siteID int, config Site) (*goSSRRole, error) {
	role, err := readGoSSRRoleContract(ctx, siteID, config)
	if err != nil || role == nil {
		return role, err
	}
	role.present, role.active, role.enabled, err = observeSSRUnit(ctx, role.id, role.command, role.directory)
	if err != nil {
		return nil, fmt.Errorf("Go SSR service needs ownership review: %w", err)
	}
	if role.status == "go_ssr_setup_reserved" && (role.present || role.active || role.enabled) {
		return nil, errors.New("Go SSR reservation conflicts with an existing unit")
	}
	if !role.present && role.status != "go_ssr_setup_pending" && role.status != "go_ssr_setup_reserved" {
		return nil, errors.New("Go SSR service unit is missing; restore its owned unit before continuing")
	}
	return role, nil
}

// GoSSRService is the saved contract of a local SSR service. Runtime
// maintenance checks its installed unit separately under the Node start hold.
type GoSSRService struct {
	Command, Directory, Release, Host string
	Port                              int
}

func InspectGoSSRService(ctx context.Context, siteID, unitID int) (GoSSRService, error) {
	var result GoSSRService
	config, err := Load(siteID)
	if err != nil {
		return result, err
	}
	if config.AppType != laravelgo.AppType || siteID <= 0 || unitID <= 0 {
		return result, errors.New("Go SSR service has the wrong site")
	}
	role, err := readGoSSRRoleContract(ctx, siteID, config)
	if err != nil {
		return result, err
	}
	if role == nil || role.id != unitID || role.status == "go_ssr_setup_pending" || role.status == "go_ssr_setup_reserved" {
		return result, errors.New("Go SSR needs deployment recovery before updating Node.js")
	}
	_, host, port, err := parseGoSSRCommand(role.command, config)
	if err != nil {
		return result, err
	}
	release, err := activeGoSSRRelease(config)
	if err != nil {
		return result, err
	}
	if err := laravelgo.VerifySSRRelease(ctx, config.Path, release, laravelgo.SSRConfig{Mode: "local", Host: host, Port: port}); err != nil {
		return result, err
	}
	return GoSSRService{Command: role.command, Directory: role.directory, Release: release, Host: host, Port: port}, nil
}

// GoSSRCommand renders the owned local SSR launcher for an exact Node binary.
func GoSSRCommand(sitePath, host string, port int, node string) (string, error) {
	return goSSRCommand(Site{Path: sitePath, AppType: laravelgo.AppType}, laravelgo.SSRConfig{Mode: "local", Host: host, Port: port}, node)
}

func goSSRCommand(config Site, ssr laravelgo.SSRConfig, node string) (string, error) {
	if ssr.Mode != "local" || (ssr.Host != "127.0.0.1" && ssr.Host != "::1") || ssr.Port < 1024 || ssr.Port > 65535 {
		return "", errors.New("invalid local Go SSR listener")
	}
	native := filepath.Clean(node)
	root := filepath.Clean(nodetoolchain.NodeRoot())
	if !filepath.IsAbs(native) || !strings.HasPrefix(native, root+"/v") || filepath.Base(native) != "node" || filepath.Base(filepath.Dir(native)) != "bin" || filepath.Dir(filepath.Dir(filepath.Dir(native))) != root || strings.ContainsAny(native, " \t\r\n") {
		return "", errors.New("Go SSR requires a verified Fluxo-managed Node executable")
	}
	release := config.ArtifactPath()
	return fmt.Sprintf("/usr/bin/env FLUXO_GO_SSR_HOST=%s FLUXO_GO_SSR_PORT=%d %s --import %s %s", ssr.Host, ssr.Port, native, filepath.Join(release, laravelgo.SSRListenerFile), filepath.Join(release, "bootstrap/ssr/app.js")), nil
}

func parseGoSSRCommand(command string, config Site) (string, string, int, error) {
	fields := strings.Fields(command)
	if len(fields) != 7 || fields[0] != "/usr/bin/env" || fields[4] != "--import" {
		return "", "", 0, errors.New("Go SSR command changed")
	}
	host, ok := strings.CutPrefix(fields[1], "FLUXO_GO_SSR_HOST=")
	if !ok {
		return "", "", 0, errors.New("Go SSR host changed")
	}
	raw, ok := strings.CutPrefix(fields[2], "FLUXO_GO_SSR_PORT=")
	if !ok {
		return "", "", 0, errors.New("Go SSR port changed")
	}
	port, err := strconv.Atoi(raw)
	if err != nil {
		return "", "", 0, err
	}
	wanted, err := goSSRCommand(config, laravelgo.SSRConfig{Mode: "local", Host: host, Port: port}, fields[3])
	if err != nil || wanted != command {
		return "", "", 0, errors.New("Go SSR command changed")
	}
	return fields[3], host, port, nil
}

// CheckGoSSR is a read-only sibling preflight; it never creates or repairs units.
func CheckGoSSR(ctx context.Context, siteID int, config Site) error {
	if config.AppType != laravelgo.AppType {
		return nil
	}
	ssrRuntimeMu.Lock()
	defer ssrRuntimeMu.Unlock()
	_, err := readGoSSRRole(ctx, siteID, config)
	return err
}

// PreflightGoSSRStart checks the intended new listener before another managed
// role is disrupted. Stop/disable use ownership-only CheckGoSSR so an unhealthy
// listener never prevents stopping the exact service which failed readiness.
func PreflightGoSSRStart(ctx context.Context, siteID int, config Site) error {
	if config.AppType != laravelgo.AppType {
		return nil
	}
	ssrRuntimeMu.Lock()
	defer ssrRuntimeMu.Unlock()
	role, err := readGoSSRRole(ctx, siteID, config)
	if err != nil {
		return err
	}
	desired, err := laravelgo.ReadSSRConfig(config.Path)
	if err != nil {
		return err
	}
	if desired.Mode != "local" {
		return nil
	}
	if err := goSSRPortAvailable(ctx, siteID, config, desired, role); err != nil {
		return err
	}
	node, err := inspectSSRNode(ctx)
	if err != nil {
		return fmt.Errorf("check Runtime > Node.js before starting local Go SSR: %w", err)
	}
	_, err = goSSRCommand(config, desired, filepath.Join(node.Root, "bin/node"))
	return err
}

func CheckGoSSRRoleUnit(ctx context.Context, siteID, unitID int, kind string) error {
	if kind != laravelgo.SSRKind {
		return nil
	}
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	if config.AppType != laravelgo.AppType {
		return errors.New("Go SSR service has the wrong site")
	}
	ssrRuntimeMu.Lock()
	defer ssrRuntimeMu.Unlock()
	role, err := readGoSSRRole(ctx, siteID, config)
	if err != nil {
		return err
	}
	if role == nil || role.id != unitID || !role.present || (role.status == "go_ssr_setup_pending" || role.status == "go_ssr_setup_reserved") {
		return errors.New("Go SSR service needs deployment recovery before controlling it")
	}
	return nil
}

func goSSRPortAvailable(ctx context.Context, siteID int, config Site, ssr laravelgo.SSRConfig, role *goSSRRole) error {
	if ssr.Port == config.Port {
		return errors.New("the Go app and its SSR server need different ports")
	}
	var sites int
	if err := database.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM sites WHERE id!=? AND app_port=?", siteID, ssr.Port).Scan(&sites); err != nil {
		return err
	}
	if sites != 0 {
		return errors.New("the local SSR port is assigned to another application; choose a unique INERTIA_SSR_URL")
	}
	rows, err := database.DB.QueryContext(ctx, "SELECT id,site_id,command,directory FROM daemons WHERE managed_kind=? AND site_id!=?", laravelgo.SSRKind, siteID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, otherSite int
		var command, directory string
		if err := rows.Scan(&id, &otherSite, &command, &directory); err != nil {
			return err
		}
		other := Site{Path: filepath.Dir(filepath.Dir(directory)), AppType: laravelgo.AppType}
		_, _, port, err := parseGoSSRCommand(command, other)
		if err != nil {
			return errors.New("another Go SSR service needs review before reserving a port")
		}
		if port == ssr.Port {
			return errors.New("the local SSR port is reserved by another site; choose a unique INERTIA_SSR_URL")
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	// Existing owned listeners are allowed; all others refuse before replacement.
	connection, err := net.DialTimeout("tcp", net.JoinHostPort(ssr.Host, strconv.Itoa(ssr.Port)), 300*time.Millisecond)
	if err != nil {
		available, bindErr := net.Listen("tcp", net.JoinHostPort(ssr.Host, strconv.Itoa(ssr.Port)))
		if bindErr != nil {
			return errors.New("the local SSR address cannot be reserved; choose an available loopback INERTIA_SSR_URL")
		}
		return available.Close()
	}
	connection.Close()
	if role == nil || !role.active {
		return errors.New("the local SSR port is already in use")
	}
	_, oldHost, oldPort, err := parseGoSSRCommand(role.command, config)
	if err != nil || oldHost != ssr.Host || oldPort != ssr.Port {
		return errors.New("the new local SSR port is already in use")
	}
	return checkSSRListener(ctx, role.id, role.command, config, false)
}

func activeGoSSRRelease(config Site) (string, error) {
	target, err := os.Readlink(config.ArtifactPath())
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(target, "releases/") || filepath.Dir(target) != "releases" || filepath.Clean(target) != target {
		return "", errors.New("invalid Go SSR runtime release pointer")
	}
	return filepath.Join(config.Path, ".fluxo-go", target), nil
}

func StartGoSSR(ctx context.Context, siteID int, config Site) (err error) {
	if config.AppType != laravelgo.AppType {
		return nil
	}
	ssrRuntimeMu.Lock()
	defer ssrRuntimeMu.Unlock()
	role, err := readGoSSRRole(ctx, siteID, config)
	if err != nil {
		return err
	}
	ssr, err := laravelgo.ReadSSRConfig(config.Path)
	if err != nil {
		return err
	}
	if ssr.Mode != "local" {
		if role == nil {
			return nil
		}
		if err := deleteSSRUnit(ctx, role.id); err != nil {
			return err
		}
		result, err := database.DB.ExecContext(ctx, "DELETE FROM daemons WHERE id=? AND site_id=? AND managed_kind=? AND command=?", role.id, siteID, laravelgo.SSRKind, role.command)
		return oneGoSSRRole(result, err)
	}
	release, err := activeGoSSRRelease(config)
	if err != nil {
		return err
	}
	if err := laravelgo.VerifySSRRelease(ctx, config.Path, release, ssr); err != nil {
		return err
	}
	if err := goSSRPortAvailable(ctx, siteID, config, ssr, role); err != nil {
		return err
	}
	node, err := inspectSSRNode(ctx)
	if err != nil {
		return fmt.Errorf("check Runtime > Node.js before starting local Go SSR: %w", err)
	}
	command, err := goSSRCommand(config, ssr, filepath.Join(node.Root, "bin/node"))
	if err != nil {
		return err
	}
	created := false
	if role == nil {
		result, err := database.DB.ExecContext(ctx, `INSERT INTO daemons(site_id,name,managed_kind,command,directory,user,instances,status,start_seconds,stop_seconds,stop_signal,restart_on_deploy) VALUES(?,'Laravel Go SSR',?,?,?,'fluxo',1,'go_ssr_setup_reserved',1,60,'SIGTERM',1)`, siteID, laravelgo.SSRKind, command, config.ArtifactPath())
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		role = &goSSRRole{id: int(id), command: command, directory: config.ArtifactPath(), status: "go_ssr_setup_reserved"}
		created = true
		present, active, enabled, err := observeSSRUnit(ctx, role.id, command, config.ArtifactPath())
		if err != nil {
			return err
		}
		if present || active || enabled {
			return errors.New("Go SSR reservation conflicts with an existing unit")
		}
	}
	// Keep a conflicting or partially-created identity for explicit recovery.
	if role.status == "go_ssr_setup_reserved" {
		result, err := database.DB.ExecContext(ctx, "UPDATE daemons SET status='go_ssr_setup_pending' WHERE id=? AND site_id=? AND managed_kind=? AND status='go_ssr_setup_reserved'", role.id, siteID, laravelgo.SSRKind)
		if err := oneGoSSRRole(result, err); err != nil {
			return err
		}
		role.status = "go_ssr_setup_pending"
	}
	if !role.present || role.command != command {
		if role.present {
			if err := stopSSRUnit(ctx, role.id); err != nil {
				return err
			}
		}
		if err := generateSSRUnit(role.id, command, config.ArtifactPath(), "fluxo", 1, 60, "SIGTERM"); err != nil {
			return err
		}
		if err := reloadSSRUnits(ctx); err != nil {
			return err
		}
		if _, err := database.DB.ExecContext(ctx, "UPDATE daemons SET command=?,status='go_ssr_setup_pending' WHERE id=? AND site_id=? AND managed_kind=?", command, role.id, siteID, laravelgo.SSRKind); err != nil {
			return err
		}
		role.command = command
	}
	present, _, _, inspectErr := observeSSRUnit(ctx, role.id, command, config.ArtifactPath())
	if inspectErr != nil {
		return inspectErr
	}
	if !present {
		return errors.New("Go SSR generated unit is missing before startup")
	}
	if err := enableSSRUnit(ctx, role.id); err != nil {
		return err
	}
	if err := restartSSRUnit(ctx, role.id); err != nil {
		return err
	}
	if err := checkSSRListener(ctx, role.id, command, config, true); err != nil {
		if created {
			stopCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err = errors.Join(err, stopSSRUnit(stopCtx, role.id))
		}
		return err
	}
	result, err := database.DB.ExecContext(ctx, "UPDATE daemons SET status='active' WHERE id=? AND site_id=? AND managed_kind=? AND command=?", role.id, siteID, laravelgo.SSRKind, command)
	return oneGoSSRRole(result, err)
}

func oneGoSSRRole(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("Go SSR identity changed during the operation")
	}
	return nil
}

func StopGoSSR(ctx context.Context, siteID int, config Site) error {
	if config.AppType != laravelgo.AppType {
		return nil
	}
	ssrRuntimeMu.Lock()
	defer ssrRuntimeMu.Unlock()
	role, err := readGoSSRRole(ctx, siteID, config)
	if err != nil || role == nil {
		return err
	}
	if !role.present {
		return nil
	}
	if err := stopSSRUnit(ctx, role.id); err != nil {
		return err
	}
	_, err = database.DB.ExecContext(ctx, "UPDATE daemons SET status='stopped' WHERE id=? AND site_id=? AND managed_kind=?", role.id, siteID, laravelgo.SSRKind)
	return err
}
func DisableGoSSR(ctx context.Context, siteID int, config Site) error {
	if config.AppType != laravelgo.AppType {
		return nil
	}
	ssrRuntimeMu.Lock()
	defer ssrRuntimeMu.Unlock()
	role, err := readGoSSRRole(ctx, siteID, config)
	if err != nil || role == nil {
		return err
	}
	if !role.present {
		return nil
	}
	return disableSSRUnit(ctx, role.id)
}

var ssrPIDPattern = regexp.MustCompile(`pid=([1-9][0-9]*)`)

func verifyGoSSRListener(ctx context.Context, id int, command string, config Site, wait bool) error {
	node, host, port, err := parseGoSSRCommand(command, config)
	if err != nil {
		return err
	}
	verifyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for {
		err = inspectGoSSRListener(verifyCtx, id, node, host, port)
		if err == nil && wait {
			err = probeGoSSR(verifyCtx, host, port)
		}
		if err == nil || !wait {
			return err
		}
		select {
		case <-verifyCtx.Done():
			return fmt.Errorf("Go SSR did not become healthy: %w", err)
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// VerifyGoSSRHealth checks the loopback listener and the SSR adapter's
// readiness endpoint once. The maintenance worker owns the retry deadline.
func VerifyGoSSRHealth(ctx context.Context, id int, node, host string, port int) error {
	if err := inspectGoSSRListener(ctx, id, node, host, port); err != nil {
		return err
	}
	return probeGoSSR(ctx, host, port)
}
func inspectGoSSRListener(ctx context.Context, id int, node, host string, port int) error {
	out, err := ssrRun(ctx, 3*time.Second, "/usr/bin/ss", "-H", "-lntp", "sport = :"+strconv.Itoa(port))
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 1 || lines[0] == "" {
		return errors.New("Go SSR must own exactly one local HTTP listener")
	}
	fields := strings.Fields(lines[0])
	if len(fields) < 5 {
		return errors.New("unrecognized SSR listener observation")
	}
	address := fields[3]
	wanted := net.JoinHostPort(host, strconv.Itoa(port))
	if address != wanted {
		return errors.New("Go SSR listener is not restricted to its configured loopback address")
	}
	pids := ssrPIDPattern.FindAllStringSubmatch(lines[0], -1)
	if len(pids) == 0 {
		return errors.New("could not identify the Go SSR listener owner")
	}
	for _, pid := range pids {
		executable, err := os.Readlink("/proc/" + pid[1] + "/exe")
		if err != nil || executable != node {
			return errors.New("Go SSR listener uses a different Node executable")
		}
		raw, err := os.ReadFile("/proc/" + pid[1] + "/cgroup")
		if err != nil {
			return err
		}
		expected := "0::/system.slice/fluxo-daemon-" + strconv.Itoa(id) + ".service"
		if strings.TrimSpace(string(raw)) != expected {
			return errors.New("Go SSR listener belongs to a different service")
		}
	}
	return nil
}
func probeGoSSR(ctx context.Context, host string, port int) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, strconv.Itoa(port))+"/health", nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	var body struct {
		Status string `json:"status"`
	}
	if response.StatusCode != 200 || json.NewDecoder(io.LimitReader(response.Body, 1025)).Decode(&body) != nil || body.Status != "OK" {
		return errors.New("Go SSR /health did not report ready")
	}
	return nil
}
