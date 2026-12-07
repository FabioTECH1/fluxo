package server

import (
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelgoruntime"
	sitepkg "fluxo/internal/services/site"
)

type testQueueEnvironment struct {
	steps       *[]string
	verifyErr   error
	rollbackErr error
}

func (e *testQueueEnvironment) Close() error { *e.steps = append(*e.steps, "close"); return nil }
func (e *testQueueEnvironment) Verify() error {
	*e.steps = append(*e.steps, "verify")
	return e.verifyErr
}
func (e *testQueueEnvironment) Rollback() error {
	*e.steps = append(*e.steps, "restore-env")
	return e.rollbackErr
}

func TestCompiledQueueActivationReloadsEnvironmentAndRecoversFailedStarts(t *testing.T) {
	oldDB := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	oldChange, oldSet := changeCompiledQueueEnvironment, setCompiledRuntimeWorker
	oldApp, oldRoles := restartCompiledApplication, restartCompiledRoles
	t.Cleanup(func() {
		database.DB.Close()
		database.DB = oldDB
		changeCompiledQueueEnvironment, setCompiledRuntimeWorker = oldChange, oldSet
		restartCompiledApplication, restartCompiledRoles = oldApp, oldRoles
	})
	for _, app := range []string{"laravel-go", "laravel-rust"} {
		if _, err := database.DB.Exec("DELETE FROM daemons"); err != nil {
			t.Fatal(err)
		}
		if _, err := database.DB.Exec("DELETE FROM sites"); err != nil {
			t.Fatal(err)
		}
		if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(1,'queue.test','/home/fluxo/queue.test',?,8080)", app); err != nil {
			t.Fatal(err)
		}
		for _, connection := range []string{"database", "redis", "sqs"} {
			for _, failure := range []string{"", "worker", "app", "newer-env"} {
				t.Run(app+"/"+connection+"/"+failure, func(t *testing.T) {
					var steps []string
					problem := errors.New("fixture startup failure")
					changeCompiledQueueEnvironment = func(config laravelgoruntime.Site, selected string) (compiledQueueEnvironment, error) {
						if config.AppType != app || selected != connection {
							t.Fatal("wrong app or connection")
						}
						steps = append(steps, "save-env")
						e := &testQueueEnvironment{steps: &steps}
						if failure == "newer-env" {
							e.verifyErr = sitepkg.ErrQueueEnvironmentChanged
							e.rollbackErr = sitepkg.ErrQueueEnvironmentChanged
						}
						return e, nil
					}
					setCompiledRuntimeWorker = func(_ context.Context, id int, enable bool, expected ...string) error {
						if id != 1 {
							t.Fatal("wrong worker site")
						}
						if enable {
							if len(expected) != 1 || expected[0] != connection {
								t.Fatal("connection choice was not bound")
							}
							steps = append(steps, "start-worker")
							if failure == "worker" {
								return problem
							}
						} else {
							steps = append(steps, "remove-new-worker")
						}
						return nil
					}
					appCalls := 0
					restartCompiledApplication = func(context.Context, int) error {
						appCalls++
						steps = append(steps, "restart-app")
						if failure == "app" && appCalls == 1 {
							return problem
						}
						return nil
					}
					restartCompiledRoles = func(context.Context, int) error { t.Fatal("a new worker restarted unrelated prior roles"); return nil }
					err := activateCompiledQueueWorker(t.Context(), 1, connection)
					want := []string{"save-env", "start-worker", "restart-app", "verify", "close"}
					switch failure {
					case "worker":
						want = []string{"save-env", "start-worker", "remove-new-worker", "restore-env", "close"}
					case "app":
						want = []string{"save-env", "start-worker", "restart-app", "remove-new-worker", "restore-env", "restart-app", "close"}
					case "newer-env":
						want = []string{"save-env", "start-worker", "restart-app", "verify", "remove-new-worker", "restore-env", "close"}
					}
					if (err == nil) != (failure == "") || !reflect.DeepEqual(steps, want) {
						t.Fatalf("error %v, steps %v; want %v", err, steps, want)
					}
				})
			}
		}
	}
}

func TestCompiledQueueRequestBindsOnlySupportedConnectionChoices(t *testing.T) {
	for _, tc := range []struct {
		body, connection string
		valid            bool
	}{
		{`{}`, "", true},
		{`{"connection":"database"}`, "database", true},
		{`{"connection":"redis"}`, "redis", true},
		{`{"connection":"sqs"}`, "sqs", true},
		{`null`, "", false},
		{`{"connection":null}`, "", false},
		{`{"connection":false}`, "", false},
		{`{"connection":""}`, "", false},
		{`{"connection":"sync"}`, "", false},
		{`{"connection":"redis "}`, "", false},
		{`{"connection":"redis; id"}`, "", false},
		{`{"connection":"redis","processes":2}`, "", false},
		{`{} {}`, "", false},
		{`{"connection":"` + strings.Repeat("x", 1024) + `"}`, "", false},
	} {
		t.Run(tc.body[:min(len(tc.body), 60)], func(t *testing.T) {
			response := httptest.NewRecorder()
			request := httptest.NewRequest("POST", "/api/v1/sites/1/features/queue-worker/enable", strings.NewReader(tc.body))
			connection, valid := compiledQueueRequest(response, request)
			if valid != tc.valid || connection != tc.connection || !valid && response.Code != 400 {
				t.Fatalf("connection %q, valid %v, HTTP %d", connection, valid, response.Code)
			}
		})
	}
}

func TestCompiledQueueExistingWorkerSurvivesFailedReconfiguration(t *testing.T) {
	oldDB := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	oldChange, oldSet := changeCompiledQueueEnvironment, setCompiledRuntimeWorker
	oldApp, oldRoles := restartCompiledApplication, restartCompiledRoles
	t.Cleanup(func() {
		database.DB.Close()
		database.DB = oldDB
		changeCompiledQueueEnvironment, setCompiledRuntimeWorker = oldChange, oldSet
		restartCompiledApplication, restartCompiledRoles = oldApp, oldRoles
	})
	for _, app := range []string{"laravel-go", "laravel-rust"} {
		t.Run(app, func(t *testing.T) {
			if _, err := database.DB.Exec("DELETE FROM daemons"); err != nil {
				t.Fatal(err)
			}
			if _, err := database.DB.Exec("DELETE FROM sites"); err != nil {
				t.Fatal(err)
			}
			if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(1,'queue.test','/home/fluxo/queue.test',?,8080)", app); err != nil {
				t.Fatal(err)
			}
			kind := "laravel_go_queue"
			if app == "laravel-rust" {
				kind = "laravel_rust_queue"
			}
			if _, err := database.DB.Exec("INSERT INTO daemons(id,site_id,name,managed_kind,command,directory,status) VALUES(10,1,'Queue',?,'existing','/home/fluxo/queue.test','active')", kind); err != nil {
				t.Fatal(err)
			}
			var steps []string
			changeCompiledQueueEnvironment = func(laravelgoruntime.Site, string) (compiledQueueEnvironment, error) {
				steps = append(steps, "save-env")
				return &testQueueEnvironment{steps: &steps}, nil
			}
			setCompiledRuntimeWorker = func(_ context.Context, _ int, enabled bool, _ ...string) error {
				if !enabled {
					t.Fatal("the pre-existing worker was removed")
				}
				steps = append(steps, "start-worker")
				return nil
			}
			restartCompiledApplication = func(context.Context, int) error { t.Fatal("existing worker must reload its driver too"); return nil }
			calls := 0
			restartCompiledRoles = func(context.Context, int) error {
				steps = append(steps, "restart-roles")
				calls++
				if calls == 1 {
					return errors.New("fixture health failure")
				}
				return nil
			}
			if err := activateCompiledQueueWorker(t.Context(), 1, "sqs"); err == nil {
				t.Fatal("failed reconfiguration reported success")
			}
			want := []string{"save-env", "start-worker", "restart-roles", "restore-env", "restart-roles", "close"}
			if !reflect.DeepEqual(steps, want) {
				t.Fatalf("steps %v; want %v", steps, want)
			}
			var count int
			if err := database.DB.QueryRow("SELECT COUNT(*) FROM daemons WHERE id=10").Scan(&count); err != nil || count != 1 {
				t.Fatal("existing identity was removed")
			}
		})
	}
}

func TestCompiledQueueSettingsPreserveOmittedFieldsAndRejectPHPFlags(t *testing.T) {
	previous := laravelgoruntime.QueueSettings{Queues: "high,default", Concurrency: 4, SleepSeconds: 2, MaxJobs: 100, MaxTimeSeconds: 1200}
	for _, tc := range []struct {
		body  string
		valid bool
	}{
		{`{}`, true}, {`{"connection":"redis","queues":"high,default","concurrency":3,"sleep_seconds":1,"max_jobs":200,"max_time_seconds":300}`, true},
		{`{"concurrency":2}`, true}, {`{"queues":""}`, true}, {`{"concurrency":0}`, false}, {`{"concurrency":65}`, false}, {`{"concurrency":1.5}`, false},
		{`{"queues":null}`, false}, {`{"sleep_seconds":null}`, false}, {`{"queues":"high;id"}`, false}, {`{"queues":"default,default"}`, false},
		{`{"max_jobs":1000001}`, false}, {`{"max_time_seconds":86401}`, false}, {`{"tries":3}`, false}, {`{"timeout_seconds":60}`, false}, {`{"force":true}`, false}, {`{"processes":2}`, false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			response := httptest.NewRecorder()
			request := httptest.NewRequest("POST", "/sites/1/features/queue-worker/enable", strings.NewReader(tc.body))
			selected, ok := compiledQueueSettingsRequest(response, request)
			if ok != tc.valid || !ok && response.Code != 400 {
				t.Fatalf("valid %v HTTP%d", ok, response.Code)
			}
			if ok {
				settings, err := selected.apply(previous)
				if err != nil {
					t.Fatal(err)
				}
				if tc.body == `{"concurrency":2}` {
					want := previous
					want.Concurrency = 2
					if settings != want {
						t.Fatal("omitted options did not preserve saved values")
					}
				}
			}
		})
	}
}

func TestCompiledQueueFailedStartRestoresSavedNativeSettings(t *testing.T) {
	oldDB := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	oldChange, oldSet, oldApp := changeCompiledQueueEnvironment, setCompiledRuntimeWorker, restartCompiledApplication
	t.Cleanup(func() {
		database.DB.Close()
		database.DB = oldDB
		changeCompiledQueueEnvironment, setCompiledRuntimeWorker, restartCompiledApplication = oldChange, oldSet, oldApp
	})
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(1,'queue.test','/home/fluxo/queue.test','laravel-go',8080)"); err != nil {
		t.Fatal(err)
	}
	before := laravelgoruntime.DefaultQueueSettings()
	before.Concurrency = 2
	if err := laravelgoruntime.SaveQueueSettings(t.Context(), 1, before); err != nil {
		t.Fatal(err)
	}
	after := before
	after.Concurrency = 5
	after.Queues = "high,default"
	var steps []string
	changeCompiledQueueEnvironment = func(laravelgoruntime.Site, string) (compiledQueueEnvironment, error) {
		return &testQueueEnvironment{steps: &steps}, nil
	}
	setCompiledRuntimeWorker = func(_ context.Context, _ int, enabled bool, _ ...string) error {
		if enabled {
			got, err := laravelgoruntime.LoadQueueSettings(1)
			if err != nil || got != after {
				t.Fatal("worker did not see selected settings")
			}
			return errors.New("fixture start failure")
		}
		return nil
	}
	restartCompiledApplication = func(context.Context, int) error {
		t.Fatal("a rejected new worker should not restart the app")
		return nil
	}
	if err := activateCompiledQueueWorker(t.Context(), 1, "redis", after); err == nil {
		t.Fatal("failed startup reported success")
	}
	if got, err := laravelgoruntime.LoadQueueSettings(1); err != nil || got != before {
		t.Fatal("failed startup left changed worker settings")
	}
}

func TestSharedCompiledRestartDispatchesGoAndKeepsRustAliasRestricted(t *testing.T) {
	oldDB := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	oldRestart := restartCompiledRoles
	t.Cleanup(func() { database.DB.Close(); database.DB = oldDB; restartCompiledRoles = oldRestart })
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(1,'queue.test','/home/fluxo/queue.test','laravel-go',8080)"); err != nil {
		t.Fatal(err)
	}
	calls := 0
	restartCompiledRoles = func(_ context.Context, id int) error {
		if id != 1 {
			t.Fatal("wrong restart site")
		}
		calls++
		return nil
	}
	server := &Server{}
	request := httptest.NewRequest("POST", "/api/v1/sites/1/runtime/restart", strings.NewReader(`{}`))
	request.SetPathValue("id", "1")
	response := httptest.NewRecorder()
	server.restartCompiledApplicationSite(response, request)
	if response.Code != 204 || calls != 1 {
		t.Fatalf("restart HTTP%d, calls%d", response.Code, calls)
	}
	response = httptest.NewRecorder()
	server.restartRustSite(response, request)
	if response.Code != 404 || calls != 1 {
		t.Fatal("Rust-specific alias accepted a Go application")
	}
}
