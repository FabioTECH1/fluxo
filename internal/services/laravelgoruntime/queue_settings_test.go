package laravelgoruntime

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/laravelrust"
)

func TestNativeQueueSettingsCommandsKeepDefaultsAndValidateSupportedOptions(t *testing.T) {
	for _, app := range []string{laravelgo.AppType, laravelrust.AppType} {
		t.Run(app, func(t *testing.T) {
			site := Site{Path: "/home/fluxo/queue.test", Port: 8080, AppType: app}
			original := laravelrust.Command(site.Path, site.Port, true)
			if app == laravelgo.AppType {
				original = laravelgo.Command(site.Path, site.Port, true)
			}
			command, err := WorkerCommand(site, "database", DefaultQueueSettings())
			if err != nil || command != original {
				t.Fatalf("default changed: %q, %v", command, err)
			}
			settings := QueueSettings{Queues: "high,default", Concurrency: 4, SleepSeconds: 1, MaxJobs: 500, MaxTimeSeconds: 3600}
			command, err = WorkerCommand(site, "redis", settings)
			if err != nil {
				t.Fatal(err)
			}
			for _, flag := range []string{"--queue=high,default", "--concurrency=4", "--sleep=1", "--max-jobs=500", "--max-time=3600"} {
				if !strings.Contains(command, flag) {
					t.Fatalf("missing %s", flag)
				}
			}
			parsed, connection, err := ParseWorkerCommand(site, command)
			if err != nil || parsed != settings || app == laravelgo.AppType && connection != "redis" {
				t.Fatal("canonical settings did not round-trip")
			}
			for _, changed := range []string{command + " --tries=3", strings.Replace(command, "--queue=high,default", "--queue=high;id", 1), strings.Replace(command, "--concurrency=4", "--concurrency=0", 1), strings.Replace(command, "--sleep=1", "--sleep=01", 1), strings.Replace(command, "/home/fluxo/queue.test", "/home/fluxo/other.test", 1)} {
				if _, _, err := ParseWorkerCommand(site, changed); err == nil {
					t.Fatalf("accepted changed command %q", changed)
				}
			}
		})
	}
	for _, queues := range []string{"high;id", "default,default", "high,,default", "$(id)", strings.Repeat("x", 65)} {
		settings := DefaultQueueSettings()
		settings.Queues = queues
		if _, err := ValidateQueueSettings(settings); err == nil {
			t.Fatalf("accepted %q", queues)
		}
	}
}

func nativeQueueDB(t *testing.T) {
	t.Helper()
	old := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = old })
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(1,'queue.test','/home/fluxo/queue.test','laravel-go',8080)"); err != nil {
		t.Fatal(err)
	}
}

func TestNativeQueueSettingsPersistAndPreserveNewerSavedOptions(t *testing.T) {
	nativeQueueDB(t)
	before, err := LoadQueueSettings(1)
	if err != nil || before != DefaultQueueSettings() {
		t.Fatal("legacy worker defaults changed")
	}
	selected := QueueSettings{Queues: "high,default", Concurrency: 3, SleepSeconds: 2, MaxJobs: 400, MaxTimeSeconds: 1200}
	if err := SaveQueueSettings(t.Context(), 1, selected); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadQueueSettings(1); err != nil || got != selected {
		t.Fatal("worker settings were not retained")
	}
	newer := selected
	newer.Concurrency = 5
	if err := SaveQueueSettings(t.Context(), 1, newer); err != nil {
		t.Fatal(err)
	}
	if err := RestoreQueueSettings(t.Context(), 1, selected, before); err == nil {
		t.Fatal("rollback overwrote newer worker settings")
	}
	if got, _ := LoadQueueSettings(1); got != newer {
		t.Fatal("newer worker settings lost")
	}
	if err := RestoreQueueSettings(t.Context(), 1, newer, before); err != nil {
		t.Fatal(err)
	}
	if got, _ := LoadQueueSettings(1); got != before {
		t.Fatal("prior settings were not restored")
	}
}

func TestNativeWorkerReconfiguresOnlyOwnedUnitAndRestoresFailedGeneration(t *testing.T) {
	for _, app := range []string{laravelgo.AppType, laravelrust.AppType} {
		for _, fail := range []bool{false, true} {
			t.Run(app+map[bool]string{false: "/success", true: "/failed-unit"}[fail], func(t *testing.T) {
				nativeQueueDB(t)
				if _, err := database.DB.Exec("UPDATE sites SET app_type=? WHERE id=1", app); err != nil {
					t.Fatal(err)
				}
				site := Site{Path: "/home/fluxo/queue.test", Port: 8080, AppType: app}
				original, _ := WorkerCommand(site, "redis", DefaultQueueSettings())
				_, kind := site.Kinds()
				directory := site.Path
				if app == laravelrust.AppType {
					directory = site.ArtifactPath()
				}
				if _, err := database.DB.Exec(`INSERT INTO daemons(id,site_id,name,managed_kind,command,directory,user,instances,status,start_seconds,stop_seconds,stop_signal,restart_on_deploy) VALUES(11,1,'Queue',?,?,?,'fluxo',1,'active',1,60,'SIGTERM',1)`, kind, original, directory); err != nil {
					t.Fatal(err)
				}
				desired := QueueSettings{Queues: "high,default", Concurrency: 4, SleepSeconds: 1, MaxJobs: 100, MaxTimeSeconds: 300}
				if err := SaveQueueSettings(t.Context(), 1, desired); err != nil {
					t.Fatal(err)
				}
				oldSSR, oldPreflight := checkGoSSR, preflightGoSSR
				checkGoSSR = func(context.Context, int, Site) error { return nil }
				preflightGoSSR = checkGoSSR
				oldRead, oldGo, oldRust := readQueueConnection, checkGoWorker, checkRustWorker
				oldObserve, oldGenerate, oldReload := observeRustWorker, generateRoleUnit, reloadRoleUnits
				oldActive, oldStop, oldStart, oldRecoverStart, oldHealthy := isRoleActive, stopRole, enableAndStartRole, startStoppedRole, waitRoleHealthy
				t.Cleanup(func() {
					checkGoSSR, preflightGoSSR = oldSSR, oldPreflight
					readQueueConnection, checkGoWorker, checkRustWorker = oldRead, oldGo, oldRust
					observeRustWorker, generateRoleUnit, reloadRoleUnits = oldObserve, oldGenerate, oldReload
					isRoleActive, stopRole, enableAndStartRole, startStoppedRole, waitRoleHealthy = oldActive, oldStop, oldStart, oldRecoverStart, oldHealthy
				})
				readQueueConnection = func(Site) (string, error) { return "redis", nil }
				checkGoWorker = func(context.Context, Site) error { return nil }
				checkRustWorker = checkGoWorker
				unit := original
				active := true
				var steps []string
				observeRustWorker = func(_ context.Context, id int, command, dir string) (bool, bool, bool, error) {
					if id != 11 || dir != directory || command != unit {
						return false, false, false, errors.New("unowned unit")
					}
					return true, active, true, nil
				}
				generateRoleUnit = func(id int, command, dir, _ string, _, _ int, _ string) error {
					if id != 11 || dir != directory {
						t.Fatal("replaced another identity")
					}
					steps = append(steps, "generate")
					if fail && len(steps) == 2 {
						return errors.New("fixture unit failure")
					}
					unit = command
					return nil
				}
				reloadRoleUnits = func(context.Context) error { return nil }
				isRoleActive = func(context.Context, int) bool { return active }
				stopRole = func(context.Context, int) error { steps = append(steps, "stop"); active = false; return nil }
				enableAndStartRole = func(context.Context, int) error { active = true; return nil }
				startStoppedRole = enableAndStartRole
				waitRoleHealthy = func(context.Context, int) error { return nil }
				err := SetWorker(t.Context(), 1, true, "redis")
				if (err != nil) != fail {
					t.Fatalf("result %v", err)
				}
				var saved string
				var count int
				if err := database.DB.QueryRow("SELECT COUNT(*),command FROM daemons WHERE site_id=1 AND managed_kind=?", kind).Scan(&count, &saved); err != nil || count != 1 {
					t.Fatal("existing worker identity was removed")
				}
				expected, _ := WorkerCommand(site, "redis", desired)
				if fail {
					expected = original
				}
				if saved != expected || unit != expected || !active {
					t.Fatal("worker settings/unit were not applied or restored consistently")
				}
				if !reflect.DeepEqual(steps[:1], []string{"stop"}) {
					t.Fatal("old worker was not stopped before a unit change")
				}
			})
		}
	}
}

func TestRuntimeSSRPreflightSeparatesStartupFromRecoveryStops(t *testing.T) {
	nativeQueueDB(t)
	oldCheck, oldPreflight := checkGoSSR, preflightGoSSR
	t.Cleanup(func() { checkGoSSR, preflightGoSSR = oldCheck, oldPreflight })
	startupErr := errors.New("inert desired SSR listener unavailable")
	ownershipErr := errors.New("inert SSR ownership mismatch")
	starts, stops := 0, 0
	preflightGoSSR = func(context.Context, int, Site) error { starts++; return startupErr }
	checkGoSSR = func(context.Context, int, Site) error { stops++; return ownershipErr }
	for _, start := range []func(context.Context, int) error{StartRoles, EnsureApp, func(ctx context.Context, id int) error { return SetWorker(ctx, id, true) }} {
		if err := start(t.Context(), 1); !errors.Is(err, startupErr) {
			t.Fatalf("startup did not check desired SSR configuration before mutation: %v", err)
		}
	}
	for _, stop := range []func(context.Context, int) error{StopRoles, DisableRoles} {
		if err := stop(t.Context(), 1); !errors.Is(err, ownershipErr) {
			t.Fatalf("recovery stop used desired listener readiness instead of ownership: %v", err)
		}
	}
	if starts != 3 || stops != 2 {
		t.Fatalf("startup checks %d, ownership stop checks %d", starts, stops)
	}
}
