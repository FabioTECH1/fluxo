package deploy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelgo"
)

func TestGoSchedulerUsesAcceptedReleaseThroughProvisionalActivationAndRestore(t *testing.T) {
	root := t.TempDir()
	managed := filepath.Join(root, ".fluxo-go")
	earlier, newer := "20261206000000-1", "20261206000001-2"
	for _, id := range []string{earlier, newer} {
		dir := filepath.Join(managed, "releases", id)
		if err := os.MkdirAll(filepath.Join(dir, "public"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "app"), []byte("#!/bin/sh\nprintf '%s\\n' '"+id+"'\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	run := func(script, id, previous string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "/usr/bin/bash", "-c", script)
		cmd.Env = append(os.Environ(), "FLUXO_SITE_PATH="+root, "FLUXO_RELEASE_ID="+id, "FLUXO_GO_PREVIOUS_RELEASE="+previous, "FLUXO_GO_SCHEDULER_PREVIOUS_RELEASE="+previous)
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("script: %v %s", err, data)
		}
		return strings.TrimSpace(string(data))
	}
	run(laravelgo.ActivateRelease, earlier, "")
	run(laravelgo.AcceptSchedulerRelease, earlier, "")
	if got := run(laravelgo.SchedulerCommand(root), "", ""); got != earlier {
		t.Fatal("initial scheduler release", got)
	}
	run(laravelgo.ActivateRelease, newer, "")
	if got := run(laravelgo.SchedulerCommand(root), "", ""); got != earlier {
		t.Fatal("scheduler ran a provisional release", got)
	}
	run(laravelgo.RestoreRelease, newer, "releases/"+earlier)
	run(laravelgo.RestoreSchedulerRelease, newer, "releases/"+earlier)
	if got := run(laravelgo.SchedulerCommand(root), "", ""); got != earlier {
		t.Fatal("scheduler restoration", got)
	}
	run(laravelgo.ActivateRelease, newer, "")
	run(laravelgo.AcceptSchedulerRelease, newer, "")
	if got := run(laravelgo.SchedulerCommand(root), "", ""); got != newer {
		t.Fatal("accepted scheduler never advanced", got)
	}
	if target, err := laravelgo.AcceptedSchedulerRelease(root); err != nil || target != "releases/"+newer {
		t.Fatalf("accepted pointer validation %q %v", target, err)
	}
}

func TestGoSchedulerLegacyContractRefusesWithoutChangingTheJob(t *testing.T) {
	old := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = old })
	path := "/home/fluxo/go.test"
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type) VALUES(1,'go.test',?,'laravel-go')", path); err != nil {
		t.Fatal(err)
	}
	oldCommand := laravelgo.LegacySchedulerCommand(path)
	if _, err := database.DB.Exec("INSERT INTO crons(id,site_id,name,expression,command,user) VALUES(1,1,?,'* * * * *',?,'fluxo')", laravelgo.SchedulerName, oldCommand); err != nil {
		t.Fatal(err)
	}
	if _, err := goSchedulerContracts(t.Context(), 1, path); err == nil || !strings.Contains(err.Error(), "disable") {
		t.Fatal("legacy guarded command was admitted", err)
	}
	var saved string
	if err := database.DB.QueryRow("SELECT command FROM crons WHERE id=1").Scan(&saved); err != nil || saved != oldCommand {
		t.Fatal("retained job was rewritten")
	}
	if _, err := database.DB.Exec("UPDATE crons SET command=? WHERE id=1", laravelgo.SchedulerCommand(path)); err != nil {
		t.Fatal(err)
	}
	if count, err := goSchedulerContracts(t.Context(), 1, path); err != nil || count != 1 {
		t.Fatalf("new exact contract refused %d %v", count, err)
	}
}

func TestGoRollbackIdentityFailureNeverReachesCheckout(t *testing.T) {
	for _, failure := range []string{"missing binding", "unreadable binding", "unknown trigger"} {
		t.Run(failure, func(t *testing.T) {
			old := database.DB
			if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { database.DB.Close(); database.DB = old })
			t.Setenv("FLUXO_ENV", "dev")
			if _, err := database.DB.Exec(`INSERT INTO sites(id,domain,path,app_type,app_port,repository,branch,php_version,deployment_strategy,web_root,deploy_script,deploy_script_mode,node_preset,node_mode,package_manager,build_command,start_command,static_output_dir)
    VALUES(1,'go.test','/home/fluxo/go.test','laravel-go',8080,'','main','','standard','/public','true','managed','','','','','','');
    INSERT INTO deployments(id,site_id,status,trigger_source,target_commit_hash) VALUES(1,1,'pending','rollback','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa')`); err != nil {
				t.Fatal(err)
			}
			if failure == "unreadable binding" {
				if _, err := database.DB.Exec("DROP TABLE go_rollback_targets"); err != nil {
					t.Fatal(err)
				}
			}
			if failure == "unknown trigger" {
				if _, err := database.DB.Exec("UPDATE deployments SET trigger_source='unknown',target_commit_hash='' WHERE id=1"); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			run := func(context.Context, int, int64, string, string, string, map[string]string, LogBroadcaster) (string, error) {
				calls++
				return "", nil
			}
			processDeploymentWithRunner(1, 1, run)
			if calls != 0 {
				t.Fatal("identity failure reached checkout")
			}
			var reason string
			if err := database.DB.QueryRow("SELECT failure_reason FROM deployments WHERE id=1").Scan(&reason); err != nil || !strings.Contains(reason, "Go deployment and rollback inputs") {
				t.Fatalf("wrong refusal %q %v", reason, err)
			}
		})
	}
}
