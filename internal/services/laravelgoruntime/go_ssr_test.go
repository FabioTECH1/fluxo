package laravelgoruntime

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/nodetoolchain"
)

type ssrUnitFixture struct {
	command         string
	active, enabled bool
}
type ssrRuntimeFixture struct {
	config  Site
	port    int
	units   map[int]*ssrUnitFixture
	calls   []string
	failure string
}

func newSSRRuntimeFixture(t *testing.T) *ssrRuntimeFixture {
	t.Helper()
	oldDB := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	oldInspect, oldObserve, oldGenerate, oldReload := inspectSSRNode, observeSSRUnit, generateSSRUnit, reloadSSRUnits
	oldRestart, oldEnable, oldStop, oldDisable, oldDelete, oldCheck := restartSSRUnit, enableSSRUnit, stopSSRUnit, disableSSRUnit, deleteSSRUnit, checkSSRListener
	t.Cleanup(func() {
		database.DB.Close()
		database.DB = oldDB
		inspectSSRNode, observeSSRUnit, generateSSRUnit, reloadSSRUnits = oldInspect, oldObserve, oldGenerate, oldReload
		restartSSRUnit, enableSSRUnit, stopSSRUnit, disableSSRUnit, deleteSSRUnit, checkSSRListener = oldRestart, oldEnable, oldStop, oldDisable, oldDelete, oldCheck
	})
	root := t.TempDir()
	config := Site{Path: root, AppType: laravelgo.AppType, Port: 8080}
	release := filepath.Join(root, ".fluxo-go/releases/20261207123456-1")
	for _, dir := range []string{release, filepath.Join(root, "bootstrap/ssr"), filepath.Join(release, "node_modules/example")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	for name, body := range map[string]string{".env": "INERTIA_SSR=true\nINERTIA_SSR_URL=http://127.0.0.1:" + strconv.Itoa(port) + "\n", "package.json": "{\"type\":\"module\"}", "package-lock.json": "{}", "bootstrap/ssr/app.js": "console.log('inert');"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0640); err != nil {
			t.Fatal(err)
		}
	}
	if err := laravelgo.StageSSRAssets(root, release); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(release, "node_modules/example/index.js"), []byte("export default 1"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := laravelgo.CaptureSSRAssets(t.Context(), root, release); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("releases/20261207123456-1", config.ArtifactPath()); err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(1,'ssr.test',?,'laravel-go',8080)", root); err != nil {
		t.Fatal(err)
	}
	f := &ssrRuntimeFixture{config: config, port: port, units: map[int]*ssrUnitFixture{}}
	inspectSSRNode = func(context.Context) (nodetoolchain.OwnedRuntime, error) {
		if f.failure == "node" {
			return nodetoolchain.OwnedRuntime{}, errors.New("fixture unavailable")
		}
		return nodetoolchain.OwnedRuntime{Root: "/opt/fluxo/node/v24.11.0"}, nil
	}
	observeSSRUnit = func(_ context.Context, id int, command, _ string) (bool, bool, bool, error) {
		unit := f.units[id]
		if unit == nil {
			return false, false, false, nil
		}
		if unit.command != command {
			return false, false, false, errors.New("fixture foreign unit")
		}
		return true, unit.active, unit.enabled, nil
	}
	generateSSRUnit = func(id int, command, _, _ string, _, _ int, _ string) error {
		f.calls = append(f.calls, "generate")
		if f.failure == "generate" {
			return errors.New("fixture generation failure")
		}
		f.units[id] = &ssrUnitFixture{command: command}
		return nil
	}
	reloadSSRUnits = func(context.Context) error { f.calls = append(f.calls, "reload"); return nil }
	enableSSRUnit = func(_ context.Context, id int) error {
		f.calls = append(f.calls, "enable")
		f.units[id].enabled = true
		return nil
	}
	restartSSRUnit = func(_ context.Context, id int) error {
		f.calls = append(f.calls, "restart")
		f.units[id].active = true
		return nil
	}
	stopSSRUnit = func(_ context.Context, id int) error {
		f.calls = append(f.calls, "stop")
		if f.units[id] != nil {
			f.units[id].active = false
		}
		return nil
	}
	disableSSRUnit = func(_ context.Context, id int) error {
		f.calls = append(f.calls, "disable")
		f.units[id].enabled = false
		return nil
	}
	deleteSSRUnit = func(_ context.Context, id int) error {
		f.calls = append(f.calls, "delete")
		delete(f.units, id)
		return nil
	}
	checkSSRListener = func(context.Context, int, string, Site, bool) error {
		f.calls = append(f.calls, "listener")
		if f.failure == "listener" {
			return errors.New("fixture wrong listener")
		}
		return nil
	}
	return f
}
func TestGoSSRManagedLifecycleReusesExactUnitAndRetiresWhenExternal(t *testing.T) {
	f := newSSRRuntimeFixture(t)
	if err := CheckGoSSR(t.Context(), 1, f.config); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 0 {
		t.Fatal("preflight mutated a unit")
	}
	if err := StartGoSSR(t.Context(), 1, f.config); err != nil {
		t.Fatal(err)
	}
	var id int
	var command, status string
	if err := database.DB.QueryRow("SELECT id,command,status FROM daemons WHERE managed_kind=?", laravelgo.SSRKind).Scan(&id, &command, &status); err != nil {
		t.Fatal(err)
	}
	if status != "active" || !strings.Contains(command, "/opt/fluxo/node/v24.11.0/bin/node --import ") || !strings.Contains(command, "FLUXO_GO_SSR_PORT="+strconv.Itoa(f.port)) {
		t.Fatal("incorrect managed SSR definition")
	}
	if err := StartGoSSR(t.Context(), 1, f.config); err != nil {
		t.Fatal(err)
	}
	generated := 0
	for _, call := range f.calls {
		if call == "generate" {
			generated++
		}
	}
	if generated != 1 {
		t.Fatal("repeat start rewrote an unchanged unit")
	}
	if err := StopGoSSR(t.Context(), 1, f.config); err != nil {
		t.Fatal(err)
	}
	if err := DisableGoSSR(t.Context(), 1, f.config); err != nil {
		t.Fatal(err)
	}
	if f.units[id].active || f.units[id].enabled {
		t.Fatal("SSR remained running or enabled")
	}
	os.WriteFile(filepath.Join(f.config.Path, ".env"), []byte("INERTIA_SSR=true\nINERTIA_SSR_URL=https://external.example.test\n"), 0640)
	if err := StartGoSSR(t.Context(), 1, f.config); err != nil {
		t.Fatal(err)
	}
	var count int
	database.DB.QueryRow("SELECT COUNT(*) FROM daemons WHERE managed_kind=?", laravelgo.SSRKind).Scan(&count)
	if count != 0 || len(f.units) != 0 {
		t.Fatal("external SSR kept a local daemon")
	}
}
func TestGoSSRPreflightRefusesPortsAndMissingNodeBeforeMutation(t *testing.T) {
	for _, kind := range []string{"own-app", "other-app", "other-ssr", "foreign-listener", "missing-node"} {
		t.Run(kind, func(t *testing.T) {
			f := newSSRRuntimeFixture(t)
			switch kind {
			case "own-app":
				f.config.Port = f.port
			case "other-app":
				if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(2,'other.test','/home/fluxo/other.test','node',?)", f.port); err != nil {
					t.Fatal(err)
				}
			case "other-ssr":
				if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(2,'other.test','/home/fluxo/other.test','laravel-go',8081)"); err != nil {
					t.Fatal(err)
				}
				other := Site{AppType: laravelgo.AppType, Path: "/home/fluxo/other.test", Port: 8081}
				command, err := goSSRCommand(other, laravelgo.SSRConfig{Mode: "local", Host: "127.0.0.1", Port: f.port}, "/opt/fluxo/node/v24.11.0/bin/node")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := database.DB.Exec("INSERT INTO daemons(site_id,name,managed_kind,command,directory) VALUES(2,'SSR',?,?,?)", laravelgo.SSRKind, command, other.ArtifactPath()); err != nil {
					t.Fatal(err)
				}
			case "foreign-listener":
				listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(f.port)))
				if err != nil {
					t.Fatal(err)
				}
				defer listener.Close()
			case "missing-node":
				f.failure = "node"
			}
			if err := PreflightGoSSRStart(t.Context(), 1, f.config); err == nil {
				t.Fatal("unsafe startup preflight succeeded")
			}
			if len(f.calls) != 0 {
				t.Fatal("preflight failure controlled a unit")
			}
		})
	}
}
func TestGoSSRForeignUnitAndReservedCollisionRemainUntouched(t *testing.T) {
	for _, reserved := range []bool{false, true} {
		t.Run(strconv.FormatBool(reserved), func(t *testing.T) {
			f := newSSRRuntimeFixture(t)
			command, err := goSSRCommand(f.config, laravelgo.SSRConfig{Mode: "local", Host: "127.0.0.1", Port: f.port}, "/opt/fluxo/node/v24.11.0/bin/node")
			if err != nil {
				t.Fatal(err)
			}
			status := "active"
			unitCommand := "foreign unapproved command"
			if reserved {
				status = "go_ssr_setup_reserved"
				unitCommand = command
			}
			result, err := database.DB.Exec(`INSERT INTO daemons(site_id,name,managed_kind,command,directory,user,instances,status,start_seconds,stop_seconds,stop_signal,restart_on_deploy) VALUES(1,'SSR',?,?,?,'fluxo',1,?,1,60,'SIGTERM',1)`, laravelgo.SSRKind, command, f.config.ArtifactPath(), status)
			if err != nil {
				t.Fatal(err)
			}
			value, _ := result.LastInsertId()
			id := int(value)
			f.units[id] = &ssrUnitFixture{command: unitCommand, active: true, enabled: true}
			for _, action := range []func(context.Context, int, Site) error{CheckGoSSR, StartGoSSR, StopGoSSR, DisableGoSSR} {
				if err := action(t.Context(), 1, f.config); err == nil {
					t.Fatal("foreign unit controlled")
				}
			}
			if len(f.calls) != 0 {
				t.Fatal("foreign unit mutated", f.calls)
			}
			if !f.units[id].active || !f.units[id].enabled {
				t.Fatal("foreign unit was stopped or disabled")
			}
		})
	}
}
func TestGoSSRFailedGenerationAndHealthRetainOwnedRecovery(t *testing.T) {
	for _, failure := range []string{"generate", "listener"} {
		t.Run(failure, func(t *testing.T) {
			f := newSSRRuntimeFixture(t)
			f.failure = failure
			if err := StartGoSSR(t.Context(), 1, f.config); err == nil {
				t.Fatal("failed startup reported success")
			}
			var status string
			if err := database.DB.QueryRow("SELECT status FROM daemons WHERE managed_kind=?", laravelgo.SSRKind).Scan(&status); err != nil {
				t.Fatal(err)
			}
			if status != "go_ssr_setup_pending" {
				t.Fatalf("lost recovery state %s", status)
			}
			f.failure = ""
			if err := StartGoSSR(t.Context(), 1, f.config); err != nil {
				t.Fatal("exact owned recovery failed", err)
			}
			if err := database.DB.QueryRow("SELECT status FROM daemons WHERE managed_kind=?", laravelgo.SSRKind).Scan(&status); err != nil || status != "active" {
				t.Fatal("recovery not promoted")
			}
		})
	}
}
func TestGoSSRCommandRejectsUnmanagedNodeAndChangedSettings(t *testing.T) {
	config := Site{AppType: laravelgo.AppType, Path: "/home/fluxo/ssr.test", Port: 8080}
	ssr := laravelgo.SSRConfig{Mode: "local", Host: "127.0.0.1", Port: 13714}
	if _, err := goSSRCommand(config, ssr, "/usr/bin/node"); err == nil {
		t.Fatal("unverified PATH node accepted")
	}
	command, err := goSSRCommand(config, ssr, "/opt/fluxo/node/v24.11.0/bin/node")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := parseGoSSRCommand(command+" --extra", config); err == nil {
		t.Fatal("extra argument accepted")
	}
	if _, _, _, err := parseGoSSRCommand(strings.Replace(command, "127.0.0.1", "0.0.0.0", 1), config); err == nil {
		t.Fatal("public bind accepted")
	}
}

func TestGoSSROwnedFailureCanStillBeStoppedAndDisabled(t *testing.T) {
	f := newSSRRuntimeFixture(t)
	if err := StartGoSSR(t.Context(), 1, f.config); err != nil {
		t.Fatal(err)
	}
	f.failure = "node"
	if err := PreflightGoSSRStart(t.Context(), 1, f.config); err == nil {
		t.Fatal("missing Node authority did not block starting")
	}
	if err := StopGoSSR(t.Context(), 1, f.config); err != nil {
		t.Fatal("readiness failure blocked stopping exact owned unit", err)
	}
	if err := DisableGoSSR(t.Context(), 1, f.config); err != nil {
		t.Fatal("readiness failure blocked disabling exact owned unit", err)
	}
}
