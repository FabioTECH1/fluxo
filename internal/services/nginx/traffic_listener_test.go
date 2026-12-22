package nginx

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func legacyTrafficFixture(t *testing.T, active bool) (trafficEnvironment, trafficState, []byte) {
	t.Helper()
	env, site, _, _ := trafficFixture(t)
	if err := trafficEnsurePrivateDirectory(env.stateDir, false); err != nil {
		t.Fatal(err)
	}
	state := trafficState{Operation: "abcdef0123456789"}
	if active {
		state.Sites = []TrafficSite{site}
	}
	if err := writeTrafficJSON(env, "state.json", state); err != nil {
		t.Fatal(err)
	}
	raw := []byte(trafficHTTPBase(state.Sites) + trafficProbeServer(filepath.Join(env.stateDir, "control.sock"), state.Operation))
	if err := os.WriteFile(env.httpPath, raw, 0640); err != nil {
		t.Fatal(err)
	}
	return env, state, raw
}

func TestTrafficLegacyMigration(t *testing.T) {
	for _, active := range []bool{false, true} {
		env, state, _ := legacyTrafficFixture(t, active)
		sock := filepath.Join(env.stateDir, "control.sock")
		if err := os.WriteFile(sock, []byte("leave untouched"), 0600); err != nil {
			t.Fatal(err)
		}
		env.reload = func(context.Context) error { t.Fatal("startup restarted or reloaded Nginx"); return nil }
		for range 2 {
			if err := migrateTrafficOnStartup(t.Context(), env); err != nil {
				t.Fatal(err)
			}
		}
		raw, mode, err := readTrafficFile(env.httpPath, false, true)
		if err != nil || mode != 0640 || string(raw) != renderTrafficHTTP(state.Sites, env.probeDirectory(), state.Operation) || bytes.Contains(raw, []byte("listen unix:")) {
			t.Fatalf("migration: %s %v %v", raw, mode, err)
		}
		if raw, err := os.ReadFile(sock); err != nil || string(raw) != "leave untouched" {
			t.Fatal("touched old socket path")
		}
	}
}

func TestTrafficMigrationRefusesUnsafeChanges(t *testing.T) {
	for _, scenario := range []string{"custom", "pending", "invalid", "symlink", "busy"} {
		t.Run(scenario, func(t *testing.T) {
			env, _, before := legacyTrafficFixture(t, true)
			ctx := t.Context()
			switch scenario {
			case "custom":
				before = append(before, []byte("# local changes\n")...)
				if err := os.WriteFile(env.httpPath, before, 0640); err != nil {
					t.Fatal(err)
				}
			case "pending":
				if err := writeTrafficJSON(env, "intent.json", trafficIntent{}); err != nil {
					t.Fatal(err)
				}
			case "invalid":
				env.validate = func(context.Context) error { return errors.New("validation failed") }
			case "symlink":
				if err := os.Symlink(t.TempDir(), env.socketDirectory()); err != nil {
					t.Fatal(err)
				}
			case "busy":
				f, err := lockTrafficState(ctx, env)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			if err := migrateTrafficOnStartup(ctx, env); err == nil {
				t.Fatal("unsafe migration succeeded")
			}
			if got, err := os.ReadFile(env.httpPath); err != nil || !bytes.Equal(got, before) {
				t.Fatal("existing config was changed")
			}
		})
	}
}

func TestTrafficTemporaryProbeRollback(t *testing.T) {
	env, site, _, _ := trafficFixture(t)
	var sockets, markers []string
	env.probe = func(_ context.Context, socket, op string) error {
		if filepath.Dir(socket) == env.probeDirectory() {
			t.Fatal("renewal would track ephemeral sockets")
		}
		raw, err := os.ReadFile(filepath.Join(env.probeDirectory(), op+".conf"))
		if err != nil || string(raw) != trafficProbeServer(socket, op) {
			t.Fatal("wrong activation probe")
		}
		sockets = append(sockets, socket)
		markers = append(markers, op)
		if len(markers) == 2 {
			return errors.New("forced failure")
		}
		return nil
	}
	if _, err := applyTraffic(t.Context(), env, []TrafficSite{site}); err != nil {
		t.Fatal(err)
	}
	if _, err := applyTraffic(t.Context(), env, nil); err == nil || err.Error() != "forced failure" {
		t.Fatalf("rollback failed: %v", err)
	}
	if len(markers) != 3 || markers[0] != markers[2] || sockets[0] == sockets[2] {
		t.Fatalf("rollback reused old listener: %v %v", markers, sockets)
	}
	if files, err := os.ReadDir(env.probeDirectory()); err != nil || len(files) != 0 {
		t.Fatalf("temporary configuration left behind: %v %v", files, err)
	}
	raw, err := os.ReadFile(env.httpPath)
	if err != nil || !strings.Contains(string(raw), markers[0]) || bytes.Contains(raw, []byte("listen unix:")) {
		t.Fatal("unsafe durable config")
	}
}

func TestDisabledTrafficBootRestoresRenewalIncludeDirectory(t *testing.T) {
	env, site, _, _ := trafficFixture(t)
	if _, err := applyTraffic(t.Context(), env, []TrafficSite{site}); err != nil {
		t.Fatal(err)
	}
	if _, err := applyTraffic(t.Context(), env, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(env.socketDirectory()); err != nil {
		t.Fatal(err)
	}
	if err := migrateTrafficOnStartup(t.Context(), env); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(env.probeDirectory()); err != nil || len(entries) != 0 {
		t.Fatalf("renewal include directory %v: %v", entries, err)
	}
}
