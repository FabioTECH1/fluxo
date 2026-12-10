package nodeupdate

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/daemon"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/laravelgoruntime"
	"fluxo/internal/services/nodetoolchain"
	"fluxo/internal/syscmd"
	"github.com/google/uuid"
)

// Exercise the live systemd transition without changing the VM's selected
// Node runtime, panel database, packages, or any existing application unit.
func TestVMGoSSRNodeSwitchAndRollback(t *testing.T) {
	host, _ := os.Hostname()
	beforeFile, afterFile := os.Getenv("FLUXO_SSR_TEST_NODE_BEFORE"), os.Getenv("FLUXO_SSR_TEST_NODE_AFTER")
	if host != "fluxo-php-patch-test" || os.Geteuid() != 0 || os.Getenv("FLUXO_PHP_UPDATE_VM_TEST") != "1" || beforeFile == "" || afterFile == "" {
		t.Skip("explicit root acceptance VM and two fixture Node executables required")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	run := func(ctx context.Context, args ...string) string {
		t.Helper()
		out, err := syscmd.Run(ctx, 10*time.Second, "/usr/bin/systemctl", args...)
		must(err)
		return out
	}
	m := testManager(t)
	ctx := t.Context()
	cache := nodetoolchain.NodeRoot()
	for _, dir := range []string{filepath.Dir(cache), cache} {
		if err := os.Mkdir(dir, 0755); err == nil {
			t.Cleanup(func() { _ = os.Remove(dir) })
		} else if !os.IsExist(err) {
			t.Fatal(err)
		}
	}
	makeNode := func(source string) string {
		dir, err := os.MkdirTemp(cache, "v-ssr-test-")
		must(err)
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		must(os.Chmod(dir, 0755))
		must(os.Mkdir(filepath.Join(dir, "bin"), 0755))
		in, err := os.Open(source)
		must(err)
		defer in.Close()
		out, err := os.OpenFile(filepath.Join(dir, "bin/node"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0755)
		must(err)
		_, err = io.Copy(out, in)
		must(err)
		must(out.Close())
		return dir
	}
	before, after := makeNode(beforeFile), makeNode(afterFile)
	executables := officialExecutables([]string{before, after})
	for _, exe := range executables {
		version, err := syscmd.Run(ctx, 5*time.Second, exe.Path, "--version")
		must(err)
		t.Log("Using Node.js", strings.TrimSpace(version))
	}
	var impact Impact
	for i := 1; i <= 2; i++ {
		root, err := os.MkdirTemp("/home/fluxo", "go-ssr-node-test-*.test")
		must(err)
		t.Cleanup(func() { _ = os.RemoveAll(root) })
		must(os.Chmod(root, 0755))
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		must(err)
		port := listener.Addr().(*net.TCPAddr).Port
		must(listener.Close())
		release := filepath.Join(root, ".fluxo-go/releases/20261210123456-1")
		for _, dir := range []string{filepath.Join(root, "bootstrap/ssr"), filepath.Join(release, "node_modules/inert")} {
			must(os.MkdirAll(dir, 0755))
		}
		must(os.WriteFile(filepath.Join(root, ".env"), []byte(fmt.Sprintf("INERTIA_SSR=true\nINERTIA_SSR_URL=http://127.0.0.1:%d\n", port)), 0644))
		must(os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"type":"module"}`), 0644))
		must(os.WriteFile(filepath.Join(root, "bootstrap/ssr/app.js"), []byte(`
import {createServer} from 'node:http';
createServer((request, response) => {
  response.end(JSON.stringify({status: "OK", version: process.version}));
}).listen({port: 13714, host: "0.0.0.0"});
`), 0644))
		must(laravelgo.StageSSRAssets(root, release))
		must(laravelgo.CaptureSSRAssets(ctx, root, release))
		_, err = syscmd.Run(ctx, 10*time.Second, "/usr/bin/chown", "-R", "fluxo:fluxo", "--", root)
		must(err)
		workDir := laravelgo.RuntimePath(root)
		must(os.Symlink("releases/20261210123456-1", workDir))
		id := 1600000000 + int(time.Now().UnixNano()%80000000)
		u := Unit{ID: id, SiteID: i, Domain: filepath.Base(root), Name: fmt.Sprintf("fluxo-daemon-%d.service", id),
			Directory: workDir, Port: port, GoSSR: &GoSSRBinding{Host: "127.0.0.1", Release: release}}
		u.Command, err = goSSRCommandAt(u, executables[0])
		must(err)
		file := filepath.Join("/etc/systemd/system", u.Name)
		log := filepath.Join("/var/log/fluxo", fmt.Sprintf("fluxo-daemon-%d.log", id))
		for _, path := range []string{file, filepath.Dir(barrierPath(u)), log} {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatalf("preserving existing unit path %s", path)
			}
		}
		t.Cleanup(func() {
			clean, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			run(clean, "stop", u.Name)
			_ = os.Remove(barrierPath(u))
			_ = os.Remove(filepath.Dir(barrierPath(u)))
			must(os.Remove(file))
			_ = os.Remove(log)
			run(clean, "daemon-reload")
		})
		must(durableWrite(file, []byte(daemon.LaravelServiceDefinition(id, u.Command, workDir)), 0644, true))
		run(ctx, "daemon-reload")
		_, err = database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(?,?,?,'laravel-go',?)", i, u.Domain, root, 8080+i)
		must(err)
		_, err = database.DB.Exec(`INSERT INTO daemons(id,site_id,name,managed_kind,command,directory,user,instances,status,start_seconds,stop_seconds,stop_signal,restart_on_deploy)
			VALUES(?,?,'Laravel Go SSR',?,?,?,'fluxo',1,'stopped',1,60,'SIGTERM',1)`,
			id, i, laravelgo.SSRKind, u.Command, workDir)
		must(err)
		if i == 1 {
			run(ctx, "start", u.Name)
			verifyCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			var lastErr error
			for verifyCtx.Err() == nil {
				err := laravelgoruntime.VerifyGoSSRHealth(verifyCtx, u.ID, executables[0].Path, u.GoSSR.Host, port)
				if err == nil {
					lastErr = nil
					break
				}
				if verifyCtx.Err() == nil {
					lastErr = err
				}
				time.Sleep(100 * time.Millisecond)
			}
			if lastErr != nil {
				output, _ := os.ReadFile(log)
				t.Fatalf("fixture SSR did not become healthy: %v\n%s", lastErr, output)
			}
		}
	}
	must(inspectBackgroundConsumersAt(ctx, executables[:1], "", nil, &impact))
	if len(impact.Units) != 2 || len(impact.BlockedReasons) != 0 {
		t.Fatalf("unexpected SSR maintenance review: %+v", impact)
	}
	var first Unit
	for _, unit := range impact.Units {
		if unit.Active != (unit.SiteID == 1) {
			t.Fatalf("unexpected initial SSR service state: %+v", unit)
		}
		if unit.Active {
			first = unit
		}
	}
	g := Generation{ID: uuid.NewString(), Plan: Plan{Before: nodetoolchain.OwnedRuntime{Root: before}, After: nodetoolchain.Release{Version: strings.TrimPrefix(filepath.Base(after), "v")}, Impact: impact}}
	g.Coordination = &impact
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Join("/run/fluxo-node-updates", g.ID)) })
	must(m.hold(ctx, g))
	must(m.stopConsumers(ctx, g))
	// Simulate the exact interruption after replacing the unit file, before
	// updating its SQL command or reloading systemd.
	command, err := goSSRCommandAt(first, executables[1])
	must(err)
	must(durableWrite(filepath.Join("/etc/systemd/system", first.Name), []byte(daemon.LaravelServiceDefinition(first.ID, command, first.Directory)), 0644, false))
	_, err = inspectGoSSRConsumer(ctx, first, executables, g.ID, &impact)
	must(err)
	for i := 1; i >= 0; i-- {
		must(rebindGoSSR(ctx, g, executables[i]))
		must(m.startConsumers(ctx, g))
		must(m.verifyConsumers(ctx, g, executables[i]))
		must(m.release(ctx, g))
		t.Log("Verified both SSR services against", executables[i].Path)
		if i == 1 {
			must(m.hold(ctx, g))
			must(m.stopConsumers(ctx, g))
		}
	}
}
