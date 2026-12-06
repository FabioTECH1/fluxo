package deploy

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fluxo/internal/services/laravelgo"
)

func TestLaravelGoStagingActivationAndRestoreKeepPersistentData(t *testing.T) {
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "storage"), 0755)
	os.WriteFile(filepath.Join(root, ".env"), []byte("private-config"), 0600)
	os.WriteFile(filepath.Join(root, "storage", "retained"), []byte("persistent-data"), 0600)
	application := filepath.Join(t.TempDir(), "application.sh")
	if err := os.WriteFile(application, []byte(`
mkdir -p "$FLUXO_ARTIFACT_PATH/public"
printf '#!/bin/sh\nprintf "Laravel for Go\\n\\nCommands:\\n  up  Restore traffic\\n"\n# %s\n' "$FLUXO_RELEASE_ID" > "$FLUXO_ARTIFACT_PATH/app"
chmod +x "$FLUXO_ARTIFACT_PATH/app"
`), 0600); err != nil {
		t.Fatal(err)
	}

	run := func(script, id, previous string) {
		t.Helper()
		c := exec.Command("bash", "-c", script)
		c.Env = append(os.Environ(), "FLUXO_SITE_PATH="+root, "FLUXO_DOMAIN=go.example.test", "FLUXO_REPO=", "FLUXO_RELEASE_ID="+id, "FLUXO_APPLICATION_SCRIPT="+application, "FLUXO_GO_PREVIOUS_RELEASE="+previous)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("script: %v %s", err, out)
		}
	}
	for _, id := range []string{"baseline", "changed"} {
		run(GenerateLaravelGoLifecycle(), id, "")
		if id == "changed" {
			v, _ := os.ReadFile(filepath.Join(root, ".fluxo-go/current/app"))
			if !strings.Contains(string(v), "# baseline") {
				t.Fatal("build activated prematurely")
			}
		}
		run(laravelgo.ActivateRelease, id, "")
	}
	run(laravelgo.RestoreRelease, "changed", "releases/baseline")
	for path, want := range map[string]string{".fluxo-go/current/.fluxo-commands": "Laravel for Go\n\nCommands:\n  up  Restore traffic\n", ".fluxo-go/current/.env": "private-config", ".fluxo-go/current/storage/retained": "persistent-data"} {
		v, err := os.ReadFile(filepath.Join(root, path))
		if err != nil || string(v) != want {
			t.Fatalf("%s: wrong content or read failure: %v", path, err)
		}
	}
}

func TestLaravelGoCheckoutProtectsExistingEnvironment(t *testing.T) {
	root := t.TempDir()
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	source, checkout := filepath.Join(root, "source"), filepath.Join(root, "site")
	if err := os.Mkdir(source, 0755); err != nil {
		t.Fatal(err)
	}
	git(source, "init", "-b", "main")
	git(source, "-c", "user.name=Fixture", "-c", "user.email=fixture@localhost", "commit", "--allow-empty", "-m", "baseline")
	git(root, "clone", source, checkout)
	if err := os.WriteFile(filepath.Join(checkout, ".env"), []byte("retained"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, ".env"), []byte("incoming"), 0600); err != nil {
		t.Fatal(err)
	}
	git(source, "add", ".env")
	git(source, "-c", "user.name=Fixture", "-c", "user.email=fixture@localhost", "commit", "-m", "tracked environment")

	cmd := exec.Command("bash", "-c", GenerateLaravelGoLifecycle())
	cmd.Env = append(os.Environ(), "FLUXO_SITE_PATH="+checkout, "FLUXO_REPO="+source, "FLUXO_DOMAIN=go.example.test", "FLUXO_BRANCH=main")
	if output, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(output), "The repository must not track .env") {
		t.Fatalf("expected unsafe checkout refusal: %v: %s", err, output)
	}
	env, err := os.ReadFile(filepath.Join(checkout, ".env"))
	if err != nil || string(env) != "retained" {
		t.Fatalf("environment did not survive refused checkout: %s: %v", env, err)
	}
}

func TestLaravelGoCheckoutExcludesManagedArtifactsWithoutChangingTrackedSources(t *testing.T) {
	root := t.TempDir()
	run := func(name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "FLUXO_TARGET_COMMIT=HEAD")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v: %s", name, args, err, out)
		}
		return string(out)
	}
	run("git", "init")
	run("git", "-c", "user.name=Fixture", "-c", "user.email=fixture@localhost", "commit", "--allow-empty", "-m", "baseline")
	exclude := filepath.Join(root, ".git/info/exclude")
	if err := os.WriteFile(exclude, []byte("/operator.conf"), 0644); err != nil {
		t.Fatal(err)
	}
	run("bash", "-ec", laravelgo.VerifyCheckout)
	run("bash", "-ec", laravelgo.VerifyCheckout)
	if out := run("git", "check-ignore", ".fluxo-go/cache/file-d", "operator.conf"); out != ".fluxo-go/cache/file-d\noperator.conf\n" {
		t.Fatalf("unexpected ignores: %q", out)
	}
	body, err := os.ReadFile(exclude)
	if err != nil || string(body) != "/operator.conf\n/.fluxo-go/\n" {
		t.Fatalf("exclude file was not preserved and extended once: %q, %v", body, err)
	}
	if out := run("git", "status", "--porcelain"); out != "" {
		t.Fatalf("checkout sources changed: %s", out)
	}
}

func TestSplitGoBuildStopsAfterApplicationFailure(t *testing.T) {
	for _, tc := range []struct {
		name, failure string
		exit          int
	}{
		{"migration", "echo 'migration failed' >&2\nexit 23\n", 23},
		{"pipeline", "false | true\necho must-not-continue\n", 1},
		{"success", "true\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("APP_ENV=testing\n"), 0600); err != nil {
				t.Fatal(err)
			}
			commands := filepath.Join(dir, "commands.sh")
			body := `mkdir -p "$FLUXO_ARTIFACT_PATH/public"
printf '#!/bin/sh\nprintf "Laravel for Go\\nCommands:\\n  up  Resume\\n"\n' > "$FLUXO_ARTIFACT_PATH/app"
chmod +x "$FLUXO_ARTIFACT_PATH/app"
` + tc.failure
			if err := os.WriteFile(commands, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", generateLaravelGoBuildPhase())
			cmd.Env = append(os.Environ(), "FLUXO_SITE_PATH="+dir, "FLUXO_DEPLOY_PATH="+dir, "FLUXO_RELEASE_ID=failed", "FLUXO_APPLICATION_SCRIPT="+commands)
			output, err := cmd.CombinedOutput()
			inventory := filepath.Join(dir, ".fluxo-go/releases/failed/.fluxo-commands")
			if tc.exit == 0 {
				if err != nil {
					t.Fatalf("successful commands failed: %v: %s", err, output)
				}
				if _, err := os.Stat(inventory); err != nil {
					t.Fatalf("successful commands did not capture inventory: %v", err)
				}
				return
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != tc.exit {
				t.Fatalf("exit=%v output=%s", err, output)
			}
			if strings.Contains(string(output), "Application commands completed.") || strings.Contains(string(output), "must-not-continue") {
				t.Fatalf("continued after failure: %s", output)
			}
			if _, err := os.Stat(inventory); !os.IsNotExist(err) {
				t.Fatal("captured commands after application failure")
			}
		})
	}
}

func TestDefaultGoDeploymentEnvironmentIsScopedToTheCandidate(t *testing.T) {
	for _, tc := range []struct {
		name, override, cpu string
		migrate, fail       bool
	}{
		{name: "default without database", cpu: "2"},
		{name: "migrate with override", override: "export GOMAXPROCS=3\n", cpu: "3", migrate: true},
		{name: "failed migration", cpu: "2", migrate: true, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			candidate := filepath.Join(root, ".fluxo-go/releases/candidate")
			oldRelease := filepath.Join(root, ".fluxo-go/current")
			if err := os.MkdirAll(oldRelease, 0755); err != nil {
				t.Fatal(err)
			}
			files := map[string]string{
				".env":   "APP_BASE_PATH=" + oldRelease + "\nAPP_NAME=Retained\n",
				"go.mod": "module fixture.example/test\n",
				"compiler": `#!/bin/bash
set -eu
test "$GOTOOLCHAIN" = local
test "$GOCACHE" = "$FLUXO_SITE_PATH/.fluxo-go/cache"
test "$GOMAXPROCS" = "$EXPECTED_CPU"
test "$APP_BASE_PATH" = "$FLUXO_ARTIFACT_PATH"
case "$1" in
  mod) test "$2" = download ;;
  build)
    test "$2 $3" = '-mod=readonly -p=1'
    install "$FLUXO_SITE_PATH/fixture-app" "$FLUXO_ARTIFACT_PATH/app"
    ;;
  *) exit 90 ;;
esac
`,
				"fixture-app": `#!/bin/bash
set -eu
test "$PWD" = "$FLUXO_ARTIFACT_PATH"
test "$APP_BASE_PATH" = "$PWD"
test -f .env && test -f go.mod && test -d public
grep -Fxq "APP_BASE_PATH=$FLUXO_SITE_PATH/.fluxo-go/current" .env
case "$1" in
  migrate)
    test "$2" = --force
    if [ "$FAIL_MIGRATION" = true ]; then exit 23; fi
    touch storage/migrated
    ;;
  list) printf 'Laravel for Go\nCommands:\n  migrate  Run migrations\n' ;;
  *) exit 91 ;;
esac
`,
				"commands.sh": tc.override + GenerateApplicationCommands(laravelgo.AppType, tc.migrate),
			}
			for name, content := range files {
				if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("GOMAXPROCS", "7")
			cmd := exec.Command("bash", "-c", generateLaravelGoBuildPhase())
			cmd.Env = append(os.Environ(), "FLUXO_SITE_PATH="+root, "FLUXO_DEPLOY_PATH="+root,
				"FLUXO_RELEASE_ID=candidate", "FLUXO_APPLICATION_SCRIPT="+filepath.Join(root, "commands.sh"),
				"FLUXO_GO_COMPILER="+filepath.Join(root, "compiler"), "APP_BASE_PATH="+oldRelease,
				"GOTOOLCHAIN=auto", "GOCACHE=/unrelated-cache", "EXPECTED_CPU="+tc.cpu,
				fmt.Sprintf("FAIL_MIGRATION=%t", tc.fail))
			out, err := cmd.CombinedOutput()
			if tc.fail {
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 23 {
					t.Fatalf("failed migration did not stop deployment: %v: %s", err, out)
				}
			} else if err != nil {
				t.Fatalf("build failed: %v: %s", err, out)
			}
			for _, check := range []struct {
				path string
				want bool
			}{
				{filepath.Join(candidate, ".fluxo-commands"), !tc.fail},
				{filepath.Join(root, "storage/migrated"), tc.migrate && !tc.fail},
				{filepath.Join(oldRelease, "app"), false},
			} {
				_, err := os.Stat(check.path)
				if (check.want && err != nil) || (!check.want && !os.IsNotExist(err)) {
					t.Errorf("%s: expected existence %t, got %v", check.path, check.want, err)
				}
			}
			if env, err := os.ReadFile(filepath.Join(root, ".env")); err != nil || string(env) != files[".env"] {
				t.Errorf("changed saved .env: %q, %v", env, err)
			}
			if os.Getenv("GOMAXPROCS") != "7" || strings.Contains(laravelgo.Command(root, 18746, true), "GOMAXPROCS") {
				t.Error("build CPU setting leaked into the parent or runtime command")
			}
		})
	}
}
