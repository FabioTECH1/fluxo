package deploy

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelrust"
	"golang.org/x/sys/unix"
)

func TestDefaultRustCommandsFromManagedShell(t *testing.T) {
	for _, scenario := range []struct {
		name        string
		ssr         bool
		frontend    bool
		compileFail bool
		wantExit    int
	}{
		{name: "backend only"},
		{name: "workspace frontend with SSR", ssr: true, frontend: true},
		{name: "SSR without frontend", ssr: true, wantExit: 1},
		{name: "failed compiler", compileFail: true, wantExit: 23},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "site checkout")
			project := filepath.Join(root, "web member")
			bin := filepath.Join(root, "bin")
			for _, dir := range []string{project, bin} {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			write := func(path, body string, mode os.FileMode) {
				t.Helper()
				if err := os.WriteFile(path, []byte(body), mode); err != nil {
					t.Fatal(err)
				}
			}
			if scenario.frontend {
				write(filepath.Join(project, "package.json"), "{}", 0644)
				write(filepath.Join(project, "package-lock.json"), "{}", 0644)
			}
			write(filepath.Join(root, ".env"), "", 0600)
			commands := filepath.Join(root, "commands.sh")
			write(commands, GenerateApplicationCommands(laravelrust.AppType, true), 0600)
			write(filepath.Join(bin, "npm"), `#!/bin/bash
set -eu
test "$PWD" = "$FLUXO_RUST_PROJECT"
printf 'npm %s\n' "$*"
`, 0700)
			write(filepath.Join(bin, "cargo"), `#!/bin/bash
set -eu
test "$PWD" = "$FLUXO_SITE_PATH"
case "$1" in
  tree) echo fixture ;;
  build)
    test "$2 $3 $4" = '--release --locked --quiet'
    if [ "$FAIL_COMPILE" = true ]; then echo 'fixture compiler failed' >&2; exit 23; fi
    target="$CARGO_TARGET_DIR/$FLUXO_RUST_TARGET/release"
    mkdir -p "$target"
    printf '#!/bin/sh\nprintf "app %%s\\n" "$*"\n' > "$target/$FLUXO_RUST_BINARY" ;;
  *) exit 90 ;;
esac
`, 0700)
			write(filepath.Join(bin, "helper"), `#!/bin/bash
set -eu
case "$1" in
  laravel-rust-build-plan) printf 'web\nweb\n0.2.0\n%s\nfixture\n' "$FLUXO_SITE_PATH/web member" ;;
  laravel-rust-validate-features) grep -Fxq fixture ;;
  laravel-rust-prepare-assets) test "$PWD" = "$FLUXO_RUST_PROJECT"; echo 'prepare SSR' ;;
  laravel-rust-copy-assets) test -x "$3/app"; test -d "$3/public"; echo 'copy assets' ;;
  laravel-rust-verify-assets) test -x "$3/app" ;;
  *) exit 91 ;;
esac
`, 0700)
			phase := compiledApplicationPhase(laravelrust.PrepareRelease, laravelrust.ApplicationHelpers, laravelrust.CaptureCommands)
			cmd := exec.CommandContext(t.Context(), "bash", "-c", phase)
			cmd.Env = append(os.Environ(), "FLUXO_SITE_PATH="+root, "FLUXO_DEPLOY_PATH="+root,
				"FLUXO_APPLICATION_SCRIPT="+commands, "FLUXO_RELEASE_ID=candidate", "FLUXO_RUST_BIN="+bin,
				"FLUXO_RUST_HELPER="+filepath.Join(bin, "helper"), "FLUXO_RUST_VERSION=1.100.1",
				"FLUXO_RUST_TARGET=native", "FLUXO_RUST_DATABASE_FEATURE=", "FLUXO_RUST_SSR="+strconv.FormatBool(scenario.ssr),
				"FAIL_COMPILE="+strconv.FormatBool(scenario.compileFail))
			output, err := cmd.CombinedOutput()
			log := string(output)
			if scenario.wantExit != 0 {
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != scenario.wantExit ||
					strings.Contains(log, "Rust compilation completed.") || strings.Contains(log, "Staging release files...") {
					t.Fatalf("managed script did not stop: %v\n%s", err, log)
				}
				return
			}
			if err != nil {
				t.Fatalf("managed script failed: %v\n%s", err, log)
			}
			if got := strings.Contains(log, "Building frontend...\nnpm ci --no-audit --no-fund\nprepare SSR\nnpm run build:ssr\n"); got != scenario.frontend {
				t.Fatalf("unexpected frontend commands:\n%s", log)
			}
			if !strings.Contains(log, "Compiling Rust application...\nRust compilation completed.\n\nStaging release files...\ncopy assets\napp migrate --force\n") {
				t.Fatalf("compile, stage or migration out of order:\n%s", log)
			}
		})
	}
}

func TestRustSchedulerRetainsTheAcceptedReleaseDuringFailedActivation(t *testing.T) {
	path := t.TempDir()
	managed := filepath.Join(path, ".fluxo-rust")
	earlier, newer := "20261206000000-1", "20261206000001-2"
	for _, id := range []string{earlier, newer} {
		root := filepath.Join(managed, "releases", id)
		if err := os.MkdirAll(filepath.Join(root, "public"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "app"), []byte("#!/bin/sh\nprintf '%s\\n' "+id+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	run := func(script, id, previous string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "/usr/bin/bash", "-c", script)
		cmd.Env = append(os.Environ(), "FLUXO_SITE_PATH="+path, "FLUXO_RELEASE_ID="+id, "FLUXO_RUST_PREVIOUS_RELEASE="+previous, "FLUXO_RUST_PREVIOUS_SCHEDULER="+previous)
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("activation fixture: %v %s", err, data)
		}
		return strings.TrimSpace(string(data))
	}
	run(laravelrust.ActivateRelease(), earlier, "")
	run(laravelrust.AcceptSchedulerRelease, earlier, "")
	run(laravelrust.ActivateRelease(), newer, "")
	if got := run(laravelrust.SchedulerCommand(path), "", ""); got != earlier {
		t.Fatalf("Scheduler used rejected candidate %s", got)
	}
	run(laravelrust.RestoreRelease(), newer, "releases/"+earlier)
	if got := run(laravelrust.SchedulerCommand(path), "", ""); got != earlier {
		t.Fatalf("Scheduler moved on recovery to %s", got)
	}
}

func TestRustCheckoutReceivesCancellationFromOuterDeployment(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	run := func(ctx context.Context, _ int, _ int64, _ string, _ string, _ string, _ map[string]string, _ LogBroadcaster) (string, error) {
		cancel()
		<-ctx.Done()
		return "", ctx.Err()
	}
	build := func(context.Context, int, int64, string, string, string, map[string]string, LogBroadcaster) (string, error) {
		t.Fatal("entered build after cancellation")
		return "", nil
	}
	_, err := buildLaravelRust(ctx, 1, 1, t.TempDir(), "1.100.1", "", "", nil, run, build)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("checkout did not carry cancellation: %v", err)
	}
}

func TestRustCheckoutBoundsDrainingDetachedPipe(t *testing.T) {
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip(err)
	}
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	defer unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 0, 0, 0, 0)
	pidFile := filepath.Join(t.TempDir(), "detached-pid")
	cmd := exec.Command("/usr/bin/python3", "-I", "-c", `
import os, sys, time
if os.fork() == 0:
    os.setsid()
    with open(sys.argv[1], 'w') as f: f.write(str(os.getpid()))
    time.sleep(25)
    os._exit(0)
os._exit(0)
`, pidFile)
	boundRustPipeDrain(cmd)
	cmd.Stdout = new(bytes.Buffer)
	start := time.Now()
	err := cmd.Run()
	pid, pidErr := os.ReadFile(pidFile)
	child, parseErr := strconv.Atoi(string(pid))
	if pidErr != nil || parseErr != nil || child <= 1 {
		t.Fatalf("inert detached child not recorded: %v %v", pidErr, parseErr)
	}
	defer func() {
		_ = unix.Kill(child, unix.SIGKILL)
		_, err := unix.Wait4(child, nil, 0, nil)
		if err != nil {
			t.Errorf("detached fixture was not reaped: %v", err)
		}
	}()
	if !errors.Is(err, exec.ErrWaitDelay) || time.Since(start) > 5*time.Second {
		t.Fatalf("inert detached pipe did not drain within its bound: %v (%s)", err, time.Since(start))
	}
}

func TestRustDeploymentLogBoundsOutputRetainedOutsideBuildScope(t *testing.T) {
	writer := &broadcasterWriter{limit: 256 << 10, broadcaster: &noOpBroadcaster{}}
	chunk := []byte(strings.Repeat("a", 300<<10))
	for range 40 {
		if _, err := writer.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := writer.Write([]byte("end of output\n")); err != nil {
		t.Fatal(err)
	}
	if log := writer.FullLog(); len(log) > 257<<10 || !strings.HasPrefix(log, "[managed] Earlier output") || !strings.HasSuffix(log, "end of output\n") {
		t.Fatal("Rust log did not cap and disclose truncation")
	}
}

func TestRustRollbackDoesNotFallBackToBranchOnMissingBindingOrReadFailure(t *testing.T) {
	old := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = old })
	db := database.DB
	hash := strings.Repeat("a", 40)
	if _, err := db.Exec(`INSERT INTO sites(id,domain,path,app_type,repository,branch,php_version)
		VALUES(1,'rust.test','/home/fluxo/rust.test','laravel-rust','','main','')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO deployments(id,site_id,trigger_source,status,commit_hash,target_commit_hash)
		VALUES(1,1,'manual','success',?,NULL),(2,1,'rollback','pending',NULL,?),(3,1,'manual','pending',NULL,NULL)`, hash, hash); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO rust_deployment_compilers(deployment_id,version,artifact_sha256,framework_version) VALUES(1,'1.100.1','digest','0.2.0')"); err != nil {
		t.Fatal(err)
	}
	if _, err := rustDeploymentTarget(db, 1, 2); err == nil {
		t.Fatal("unbound queued rollback was interpreted as a branch deployment")
	}
	if _, err := db.Exec("INSERT INTO rust_rollback_targets(deployment_id,target_id) VALUES(2,1)"); err != nil {
		t.Fatal(err)
	}
	if target, err := rustDeploymentTarget(db, 1, 2); target.commit != hash || target.compiler != "1.100.1" || err != nil {
		t.Fatalf("bound rollback = %+v, %v", target, err)
	}
	if _, err := rustDeploymentTarget(db, 1, 3); err == nil {
		t.Fatal("ordinary deploy must have an admitted pin")
	}
	if _, err := db.Exec("INSERT INTO rust_site_compilers(site_id,version) VALUES(1,'1.101.0')"); err != nil {
		t.Fatal(err)
	}
	if target, err := rustDeploymentTarget(db, 1, 3); target.commit != "" || target.compiler != "1.101.0" || err != nil {
		t.Fatalf("ordinary deploy = %+v, %v", target, err)
	}
	if _, err := db.Exec("INSERT INTO deployments(id,site_id,trigger_source,status) VALUES(4,1,'unexpected','pending')"); err != nil {
		t.Fatal(err)
	}
	processDeploymentWithRunner(4, 1, func(context.Context, int, int64, string, string, string, map[string]string, LogBroadcaster) (string, error) {
		t.Fatal("an unknown trigger started checkout")
		return "", nil
	})
	var invalidReason string
	if err := db.QueryRow("SELECT failure_reason FROM deployments WHERE id=4 AND status='failed'").Scan(&invalidReason); err != nil ||
		!strings.Contains(invalidReason, "unknown Laravel Rust deployment trigger") {
		t.Fatalf("unknown trigger was not refused before checkout: %q %v", invalidReason, err)
	}
	if _, err := db.Exec("DROP TABLE rust_rollback_targets"); err != nil {
		t.Fatal(err)
	}
	if _, err := rustDeploymentTarget(db, 1, 2); err == nil {
		t.Fatal("database read error was interpreted as a branch deploy")
	}
	for _, id := range []int64{2, 3} {
		processDeploymentWithRunner(id, 1, func(context.Context, int, int64, string, string, string, map[string]string, LogBroadcaster) (string, error) {
			t.Fatal("checkout was started without a checked Rust deployment binding")
			return "", nil
		})
		var status, reason string
		if err := db.QueryRow("SELECT status,COALESCE(failure_reason,'') FROM deployments WHERE id=?", id).Scan(&status, &reason); err != nil ||
			status != "failed" || !strings.Contains(reason, "verify Laravel Rust deployment") {
			t.Fatalf("deployment %d did not fail at Rust input admission: %s %q %v", id, status, reason, err)
		}
	}
}

func TestRustMetadataKeepsExactHashWhenLogExceedsProbeLimit(t *testing.T) {
	hash := strings.Repeat("a", 40)
	probe := func(args ...string) (string, error) {
		if args[0] == "rev-parse" {
			return hash + "\n", nil
		}
		return "", errors.New("injected Git output exceeded the probe limit")
	}
	got, message, author := rustGitMetadata(probe)
	if got != hash || message != "" || author != "" {
		t.Fatalf("large metadata erased or changed the observed commit: %q %q %q", got, message, author)
	}
}
