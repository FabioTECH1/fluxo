package deploy

import (
	"errors"
	"fluxo/internal/services/laravelgo"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
