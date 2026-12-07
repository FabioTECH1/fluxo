package laravelgo

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGoSSRConfigurationMatchesPinnedFrameworkAndSeparatesExternal(t *testing.T) {
	for _, tc := range []struct {
		env, mode, host string
		port            int
		valid           bool
	}{
		{"INERTIA_SSR=false\n", "disabled", "", 0, true},
		{"INERTIA_SSR=(null)\n", "disabled", "", 0, true},
		{"INERTIA_SSR=(true)\n", "local", "127.0.0.1", 13714, true},
		{"SSR=yes\nINERTIA_SSR=${SSR}\nINERTIA_SSR_URL=http://127.0.0.1:14001\n", "local", "127.0.0.1", 14001, true},
		{"INERTIA_SSR=ON\nINERTIA_SSR_URL=http://[::1]:14002/\n", "local", "::1", 14002, true},
		{"INERTIA_SSR=1\nINERTIA_SSR_URL=https://ssr.example.test\n", "external", "", 0, true},
		{"INERTIA_SSR=true\nINERTIA_SSR_URL=http://localhost:13714\n", "", "", 0, false},
		{"INERTIA_SSR=true\nINERTIA_SSR_URL=http://127.0.0.1:80\n", "", "", 0, false},
		{"INERTIA_SSR=true\nINERTIA_SSR_URL=http://0.0.0.0:13714\n", "", "", 0, false},
		{"INERTIA_SSR=true\nINERTIA_SSR_URL=https://127.0.0.1:13714\n", "", "", 0, false},
		{"INERTIA_SSR=true\nINERTIA_SSR_URL=http://user:pass@ssr.test\n", "", "", 0, false},
		{"INERTIA_SSR=invalid\n", "", "", 0, false},
	} {
		got, err := ParseSSRConfig([]byte(tc.env))
		if (err == nil) != tc.valid || err == nil && (got.Mode != tc.mode || got.Host != tc.host || got.Port != tc.port) {
			t.Fatalf("config %+v err %v; wanted %s/%s/%d, valid %v", got, err, tc.mode, tc.host, tc.port, tc.valid)
		}
	}
}
func ssrFixture(t *testing.T, mode string) (string, string) {
	t.Helper()
	root := t.TempDir()
	release := filepath.Join(root, ".fluxo-go/releases/20261207123456-1")
	for _, dir := range []string{release, filepath.Join(root, "bootstrap/ssr")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	env := "INERTIA_SSR=" + mode + "\nINERTIA_SSR_URL=http://127.0.0.1:14567\n"
	for name, body := range map[string]string{".env": env, "package.json": "{\"type\":\"module\"}\n", "package-lock.json": "{}\n", "bootstrap/ssr/app.js": "export default 'fresh';\n", "bootstrap/ssr/chunk.js": "export const value=1;\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0640); err != nil {
			t.Fatal(err)
		}
	}
	return root, release
}
func ssrInstallInertDependencies(t *testing.T, release string) {
	t.Helper()
	dir := filepath.Join(release, "node_modules/example")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte("export default 1;\n"), 0640); err != nil {
		t.Fatal(err)
	}
}
func TestGoSSRStagesRuntimeSnapshotAndDetectsChanges(t *testing.T) {
	root, release := ssrFixture(t, "true")
	if err := StageSSRAssets(root, release); err != nil {
		t.Fatal(err)
	}
	ssrInstallInertDependencies(t, release)
	if err := CaptureSSRAssets(t.Context(), root, release); err != nil {
		t.Fatal(err)
	}
	config, err := ReadSSRConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifySSRRelease(t.Context(), root, release, config); err != nil {
		t.Fatal(err)
	}
	config.Port = 14568
	if err := VerifySSRRelease(t.Context(), root, release, config); err != nil {
		t.Fatal("runtime URL-only change requires no bundle rebuild", err)
	}
	dependency := filepath.Join(release, "node_modules/example/index.js")
	if err := os.WriteFile(dependency, []byte("changed"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := VerifySSRRelease(t.Context(), root, release, config); err == nil {
		t.Fatal("changed runtime dependency accepted")
	}
}
func TestGoSSRRequiresFreshBundleAndRefusesLinkedBoundaries(t *testing.T) {
	for _, kind := range []string{"stale", "directory", "source-link", "destination-link", "hardlink", "no-dependencies"} {
		t.Run(kind, func(t *testing.T) {
			root, release := ssrFixture(t, "true")
			bundle := filepath.Join(root, "bootstrap/ssr/app.js")
			switch kind {
			case "stale":
				if err := PrepareSSRAssets(root); err != nil {
					t.Fatal(err)
				}
			case "directory":
				os.Remove(bundle)
				os.Mkdir(bundle, 0755)
			case "source-link":
				os.Remove(bundle)
				os.Symlink(filepath.Join(root, "package.json"), bundle)
			case "destination-link":
				os.RemoveAll(filepath.Join(root, ".fluxo-go/releases"))
				os.Symlink(t.TempDir(), filepath.Join(root, ".fluxo-go/releases"))
			case "hardlink":
				if err := os.Link(bundle, bundle+".extra"); err != nil {
					t.Fatal(err)
				}
			}
			err := StageSSRAssets(root, release)
			if kind == "no-dependencies" {
				if err != nil {
					t.Fatal(err)
				}
				if err := CaptureSSRAssets(t.Context(), root, release); err == nil {
					t.Fatal("absent runtime dependencies accepted")
				}
				return
			}
			if err == nil {
				t.Fatal("unsafe or stale SSR staging succeeded")
			}
		})
	}
}
func TestGoSSRFinalCaptureUsesCurrentSettingsAndSourceManifests(t *testing.T) {
	for _, kind := range []string{"config", "source-package", "source-lock", "release-lock", "adapter"} {
		t.Run(kind, func(t *testing.T) {
			root, release := ssrFixture(t, "true")
			if err := StageSSRAssets(root, release); err != nil {
				t.Fatal(err)
			}
			ssrInstallInertDependencies(t, release)
			name, body := filepath.Join(root, ".env"), "INERTIA_SSR=false\n"
			switch kind {
			case "source-package":
				name, body = filepath.Join(root, "package.json"), "{}"
			case "source-lock":
				name, body = filepath.Join(root, "package-lock.json"), "{ }"
			case "release-lock":
				name, body = filepath.Join(release, "package-lock.json"), "{ }"
			case "adapter":
				name, body = filepath.Join(release, SSRListenerFile), "throw new Error('changed')"
			}
			if err := os.WriteFile(name, []byte(body), 0640); err != nil {
				t.Fatal(err)
			}
			if err := CaptureSSRAssets(t.Context(), root, release); err == nil {
				t.Fatal("changed reviewed SSR input accepted")
			}
		})
	}
}
func TestGoSSRDisabledAndExternalNeedNoFrontend(t *testing.T) {
	for _, value := range []string{"false", "true"} {
		root, release := ssrFixture(t, value)
		if value == "true" {
			if err := os.WriteFile(filepath.Join(root, ".env"), []byte("INERTIA_SSR=true\nINERTIA_SSR_URL=https://external.example.test\n"), 0640); err != nil {
				t.Fatal(err)
			}
		}
		os.Remove(filepath.Join(root, "package.json"))
		os.RemoveAll(filepath.Join(root, "bootstrap"))
		if err := PrepareSSRAssets(root); err != nil {
			t.Fatal(err)
		}
		if err := StageSSRAssets(root, release); err != nil {
			t.Fatal(err)
		}
		if err := CaptureSSRAssets(t.Context(), root, release); err != nil {
			t.Fatal(err)
		}
	}
}
func TestGoSSRPayloadCancellation(t *testing.T) {
	root, release := ssrFixture(t, "true")
	if err := StageSSRAssets(root, release); err != nil {
		t.Fatal(err)
	}
	ssrInstallInertDependencies(t, release)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := CaptureSSRAssets(ctx, root, release); err == nil {
		t.Fatal("cancelled SSR hash completed")
	}
}
func TestGoSSRListenerAdapterControlsStockListenShape(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("local Node executable unavailable")
	}
	dir := t.TempDir()
	adapter := filepath.Join(dir, "adapter.mjs")
	if err := os.WriteFile(adapter, []byte(SSRListener), 0640); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	entry := filepath.Join(dir, "app.mjs")
	body := `import {createServer} from 'node:http';createServer((req,res)=>{res.end('inert-ready')}).listen({port:13714,host:'0.0.0.0'});`
	if err := os.WriteFile(entry, []byte(body), 0640); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--import", adapter, entry)
	cmd.Env = append(os.Environ(), "FLUXO_GO_SSR_HOST=127.0.0.1", fmtInt("FLUXO_GO_SSR_PORT=", port))
	var output strings.Builder
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	client := &http.Client{Timeout: 100 * time.Millisecond}
	deadline := time.Now().Add(3 * time.Second)
	for {
		response, err := client.Get("http://127.0.0.1:" + fmtInt("", port))
		if err == nil {
			raw, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if string(raw) != "inert-ready" {
				t.Fatal("wrong server response")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("listener did not start", output.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}
func fmtInt(prefix string, value int) string { return prefix + strconv.Itoa(value) }

func TestGoSSRListenerAdapterWithRetainedInertia(t *testing.T) {
	stock := os.Getenv("FLUXO_GO_SSR_TEST_INERTIA")
	if stock == "" {
		t.Skip("set FLUXO_GO_SSR_TEST_INERTIA to retained @inertiajs/core package directory")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	module := filepath.Join(stock, "dist/server.js")
	if _, err := os.Stat(module); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	adapter := filepath.Join(dir, "adapter.mjs")
	if err := os.WriteFile(adapter, []byte(SSRListener), 0640); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	entry := filepath.Join(dir, "app.mjs")
	body := "import createServer from 'file://" + module + "';createServer(() => ({head:[],body:'inert-stock'}));"
	if err := os.WriteFile(entry, []byte(body), 0640); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--import", adapter, entry)
	cmd.Env = append(os.Environ(), "FLUXO_GO_SSR_HOST=127.0.0.1", fmtInt("FLUXO_GO_SSR_PORT=", port))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	client := &http.Client{Timeout: 100 * time.Millisecond}
	deadline := time.Now().Add(3 * time.Second)
	for {
		response, err := client.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/health")
		if err == nil {
			raw, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if !strings.Contains(string(raw), `"status":"OK"`) {
				t.Fatalf("stock health %s", raw)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stock Inertia server did not bind the configured loopback port", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestGoSSRListenerAdapterRejectsAdditionalAndUnsupportedListeners(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("local Node unavailable")
	}
	for _, body := range []string{
		`import net from 'node:net';net.createServer().listen({fd:3});`,
		`import net from 'node:net';net.createServer().listen('/tmp/unsupported-ssr.sock');`,
		`import net from 'node:net';net.createServer().listen({port:13714,reusePort:true});`,
		`import net from 'node:net';net.createServer().listen(13714);net.createServer().listen(13715);`,
	} {
		dir := t.TempDir()
		adapter := filepath.Join(dir, "adapter.mjs")
		entry := filepath.Join(dir, "app.mjs")
		os.WriteFile(adapter, []byte(SSRListener), 0640)
		os.WriteFile(entry, []byte(body), 0640)
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := listener.Addr().(*net.TCPAddr).Port
		listener.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		cmd := exec.CommandContext(ctx, node, "--import", adapter, entry)
		cmd.Env = append(os.Environ(), "FLUXO_GO_SSR_HOST=127.0.0.1", fmtInt("FLUXO_GO_SSR_PORT=", port))
		output, err := cmd.CombinedOutput()
		cancel()
		if err == nil || !strings.Contains(string(output), "SSR") {
			t.Fatalf("unsupported listen succeeded: %s", output)
		}
	}
}

func TestGoSSRCaptureKeepsSavedNonSSRBuildScriptsCompatible(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		root, release := ssrFixture(t, "false")
		if enabled {
			os.WriteFile(filepath.Join(root, ".env"), []byte("INERTIA_SSR=true\nINERTIA_SSR_URL=https://external.example.test\n"), 0640)
		}
		// Old saved commands produce app/public without the new stage helper.
		if err := CaptureSSRAssets(t.Context(), root, release); err != nil {
			t.Fatal("legacy non-local SSR script rejected", err)
		}
		config, err := ReadSSRConfig(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := VerifySSRRelease(t.Context(), root, release, config); err != nil {
			t.Fatal(err)
		}
	}
	root, release := ssrFixture(t, "true")
	if err := CaptureSSRAssets(t.Context(), root, release); err == nil {
		t.Fatal("local SSR script silently adopted an unstaged bundle")
	}
}
