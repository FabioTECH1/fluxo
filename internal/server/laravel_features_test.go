package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"fluxo/internal/database"
)

func TestLaravelFeatureReadContractAndMissingPackageCleanup(t *testing.T) {
	original := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "fluxo.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = original })
	root := t.TempDir()
	active := filepath.Join(root, "current")
	if err := os.MkdirAll(filepath.Join(active, "storage", "framework"), 0755); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(active, "composer.lock")
	if err := os.WriteFile(lockPath, []byte(`{"packages":[{"name":"laravel/framework","version":"v12.2.0"},{"name":"laravel/horizon","version":"v5.1.0"},{"name":"laravel/nightwatch","version":"v1.2.0"},{"name":"laravel/octane","version":"v2.0.0"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,php_version,app_type,deployment_strategy) VALUES(1,'laravel.test',?,'8.4','laravel','zero-downtime')", root); err != nil {
		t.Fatal(err)
	}
	get := func() map[string]any {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/sites/1/features", nil)
		r.SetPathValue("id", "1")
		w := httptest.NewRecorder()
		(&Server{}).handleGetFeatures()(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET features: %d %s", w.Code, w.Body.String())
		}
		var data map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	data := get()
	keys := []string{}
	for key := range data {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	wantKeys := []string{"app_type", "composer_lock_found", "custom_queue_workers", "deployment_strategy", "horizon_available", "horizon_enabled", "horizon_installed", "horizon_version", "in_maintenance", "laravel_detected", "laravel_version", "maintenance_available", "next_nightwatch_port", "nightwatch_available", "nightwatch_enabled", "nightwatch_installed", "nightwatch_version", "octane_available", "octane_enabled", "octane_installed", "octane_version", "queue_connection", "queue_worker_available", "queue_worker_config", "queue_worker_enabled", "scheduler_available", "scheduler_enabled"}
	if len(keys) != len(wantKeys) {
		t.Fatalf("feature response fields changed: %v", keys)
	}
	for i := range keys {
		if keys[i] != wantKeys[i] {
			t.Fatalf("feature response fields changed: %v", keys)
		}
	}
	for key, want := range map[string]any{"composer_lock_found": true, "laravel_detected": true, "laravel_version": "v12.2.0", "scheduler_available": true, "queue_worker_available": true, "maintenance_available": true, "nightwatch_available": true, "nightwatch_version": "v1.2.0", "horizon_available": true, "horizon_version": "v5.1.0", "octane_installed": true, "octane_available": false, "octane_version": "v2.0.0", "in_maintenance": false} {
		if data[key] != want {
			t.Errorf("%s = %#v, want %#v", key, data[key], want)
		}
	}
	// Existing processes and maintenance must remain visible if inspection fails.
	if _, err := database.DB.Exec("INSERT INTO crons(site_id,name,expression,command,user) VALUES(1,'Laravel Scheduler','* * * * *','php8.4 artisan schedule:run','fluxo')"); err != nil {
		t.Fatal(err)
	}
	for _, item := range [][3]string{{"Nightwatch", "", "php8.4 artisan nightwatch:agent"}, {horizonDaemonName, "laravel_horizon", "php8.4 artisan horizon"}, {"Laravel Queue Worker", queueWorkerManagedKind, "php8.4 artisan queue:work"}} {
		if _, err := database.DB.Exec("INSERT INTO daemons(site_id,name,managed_kind,command,directory,status) VALUES(1,?,?,?,?, 'active')", item[0], item[1], item[2], active); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(active, "storage", "framework", "down"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, broken := range []bool{true, false} {
		if broken {
			if err := os.WriteFile(lockPath, []byte("broken lock"), 0600); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Remove(lockPath); err != nil {
			t.Fatal(err)
		}
		data = get()
		for _, key := range []string{"scheduler_enabled", "nightwatch_enabled", "horizon_enabled", "queue_worker_enabled", "in_maintenance"} {
			if data[key] != true {
				t.Errorf("enabled state lost when package absent/unreadable: %s=%v", key, data[key])
			}
		}
		for _, key := range []string{"laravel_detected", "scheduler_available", "nightwatch_available", "horizon_available", "queue_worker_available", "octane_available", "maintenance_available"} {
			if data[key] != false {
				t.Errorf("unavailable feature advertised: %s=%v", key, data[key])
			}
		}
	}
}
