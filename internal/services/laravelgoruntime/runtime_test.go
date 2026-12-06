package laravelgoruntime

import (
	"context"
	"errors"
	"fluxo/internal/database"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestHealthRequiresActualSuccessfulResponse(t *testing.T) {
	for _, status := range []int{200, 302, 503} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/up" {
					t.Error("wrong health path")
				}
				w.WriteHeader(status)
			}))
			defer server.Close()
			_, port, _ := net.SplitHostPort(server.Listener.Addr().String())
			n, _ := strconv.Atoi(port)
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			err := Health(ctx, Site{Port: n})
			if (err == nil) != (status == 200) {
				t.Fatalf("status %d: %v", status, err)
			}
		})
	}
}
func TestPreviousRejectsPointersOutsideReleaseTree(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".fluxo-go")
	os.MkdirAll(dir, 0755)
	for _, target := range []string{"releases/good", "/tmp/bad", "releases/../../bad", "releases/a/nested"} {
		path := filepath.Join(dir, "current")
		os.Remove(path)
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		got, err := Previous(Site{Path: root})
		if target == "releases/good" {
			if err != nil || got != target {
				t.Fatalf("valid pointer: %q %v", got, err)
			}
		} else if err == nil {
			t.Fatalf("accepted %q", target)
		}
	}
}

func TestNewRustWorkerRollsBackPartialRoleConfiguration(t *testing.T) {
	previous := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = previous })
	origGenerate, origReload, origRemove := generateRoleUnit, reloadRoleUnits, removeRoleUnit
	t.Cleanup(func() { generateRoleUnit, reloadRoleUnits, removeRoleUnit = origGenerate, origReload, origRemove })
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(1,'rust.test','/home/fluxo/rust.test','laravel-rust',8080)"); err != nil {
		t.Fatal(err)
	}
	config, err := Load(1)
	if err != nil {
		t.Fatal(err)
	}
	problem := errors.New("fixture systemd failure")
	for _, boundary := range []string{"generate", "reload"} {
		t.Run(boundary, func(t *testing.T) {
			removed := 0
			generateRoleUnit = func(int, string, string, string, int, int, string) error {
				if boundary == "generate" {
					return problem
				}
				return nil
			}
			reloadRoleUnits = func(context.Context) error { return problem }
			removeRoleUnit = func(context.Context, int) error { removed++; return nil }
			if _, err := ensureRole(t.Context(), 1, config, true); !errors.Is(err, problem) {
				t.Fatalf("expected failure, got %v", err)
			}
			var rows int
			if err := database.DB.QueryRow("SELECT count(*) FROM daemons WHERE site_id=1").Scan(&rows); err != nil || rows != 0 || removed != 1 {
				t.Fatalf("partial worker was retained: rows %d, removed %d, %v", rows, removed, err)
			}
		})
	}
	generateRoleUnit = func(int, string, string, string, int, int, string) error { return nil }
	reloadRoleUnits = func(context.Context) error { return nil }
	id, err := ensureRole(t.Context(), 1, config, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB.Exec("UPDATE daemons SET status='active' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	reloadRoleUnits = func(context.Context) error { return problem }
	removeRoleUnit = func(context.Context, int) error { t.Fatal("existing worker cleanup"); return nil }
	if _, err := ensureRole(t.Context(), 1, config, true); err == nil || !HasRole(1, "laravel_rust_queue") {
		t.Fatal("an existing worker did not survive configuration failure")
	}
}
