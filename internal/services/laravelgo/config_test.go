package laravelgo

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

func TestManagedWorkerConnectionKeepsDatabaseAndSupportsRedisAndSQS(t *testing.T) {
	const site = "/home/fluxo/queue.test"
	for _, connection := range []string{"database", "redis", "sqs"} {
		command, err := WorkerCommand(site, 8080, connection)
		if err != nil || !strings.HasSuffix(command, " queue:work --concurrency=1 "+connection) {
			t.Fatalf("%s worker: %q, %v", connection, command, err)
		}
		if connection == "database" && command != Command(site, 8080, true) {
			t.Fatal("existing database worker command changed")
		}
	}
	for _, connection := range []string{"", "sync", "discard", "custom", "redis ", "redis; id", "$(id)"} {
		if command, err := WorkerCommand(site, 8080, connection); err == nil || command != "" {
			t.Fatalf("accepted unsupported connection %q", connection)
		}
	}
}

func TestDefaultBuildShowsStagesWithoutVerbosePackages(t *testing.T) {
	for _, scenario := range []string{"package-lock.json", "npm-shrinkwrap.json", "no lockfile", "local SSR", "compiler failure", "backend only", "frontend failure"} {
		t.Run(scenario, func(t *testing.T) {
			failed := scenario == "compiler failure"
			frontend := scenario != "backend only"
			mode := "disabled"
			if scenario == "local SSR" {
				mode = "local"
			}
			root := t.TempDir()
			artifact := filepath.Join(root, "release")
			directories := []string{artifact}
			if frontend {
				directories = append(directories, filepath.Join(root, "public"))
			}
			for _, dir := range directories {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if frontend {
				if err := os.WriteFile(filepath.Join(root, "public", "app.js"), []byte("fixture asset"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("fixture"), 0644); err != nil {
				t.Fatal(err)
			}
			if frontend {
				if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"build":"fixture"}}`), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if strings.HasSuffix(scenario, ".json") {
				if err := os.WriteFile(filepath.Join(root, scenario), nil, 0644); err != nil {
					t.Fatal(err)
				}
			}
			compiler := `#!/bin/bash
case "$1" in
  mod) test "$2" = download ;;
  build)
    for arg in "$@"; do
      case "$arg" in -v|-x) echo "Unexpected verbose flag" >&2; exit 90 ;; esac
    done
    if [ "$FAIL_COMPILE" = 1 ]; then echo 'fixture compilation error' >&2; exit 23; fi
    printf '#!/bin/sh\nexit 0\n' > "$FLUXO_ARTIFACT_PATH/app"
    chmod +x "$FLUXO_ARTIFACT_PATH/app" ;;
  *) exit 91 ;;
esac
`
			for name, script := range map[string]string{"compiler": compiler, "helper": `#!/bin/sh
set -eu
case "$1" in
  laravel-go-prepare-ssr) printf 'prepare SSR\n' ;;
  laravel-go-stage-ssr) touch "$FLUXO_ARTIFACT_PATH/package-lock.json" ;;
  *) exit 92 ;;
esac
`, "npm": `#!/bin/sh
printf 'npm %s\n' "$*"
if [ "$FAIL_FRONTEND" = 1 ] && [ "$1" = run ]; then echo 'fixture frontend error' >&2; exit 17; fi
case " $* " in
  *' --omit=dev '*) test "$PWD" = "$FLUXO_ARTIFACT_PATH" ;;
  *) test "$PWD" = "$FLUXO_SITE_PATH" ;;
esac
`} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(script), 0755); err != nil {
					t.Fatal(err)
				}
			}
			fail := "0"
			if failed {
				fail = "1"
			}
			frontendFail := "0"
			if !frontend || scenario == "frontend failure" {
				frontendFail = "1"
			}
			cmd := exec.Command("bash", "-euo", "pipefail", "-c", CompileHelper+"\n"+ApplicationHelpers+"\n"+ApplicationBuildCommands)
			cmd.Dir = root
			cmd.Env = []string{"PATH=" + root + ":/usr/bin:/bin", "FLUXO_SITE_PATH=" + root,
				"FLUXO_ARTIFACT_PATH=" + artifact, "FLUXO_GO_COMPILER=" + filepath.Join(root, "compiler"), "FAIL_COMPILE=" + fail, "FAIL_FRONTEND=" + frontendFail,
				"FLUXO_GO_HELPER=" + filepath.Join(root, "helper"), "FLUXO_GO_SSR_MODE=" + mode}
			output, err := cmd.CombinedOutput()
			log := string(output)
			if scenario == "frontend failure" {
				if err == nil || !strings.Contains(log, "fixture frontend error") || strings.Contains(log, "Compiling Go application") {
					t.Fatalf("frontend failure was hidden: %v\n%s", err, log)
				}
				return
			}
			if failed {
				if err == nil || !strings.Contains(log, "fixture compilation error") || strings.Contains(log, "Go compilation completed") || strings.Contains(log, "Staging release files") {
					t.Fatalf("compiler failure was hidden or continued: %v\n%s", err, log)
				}
				return
			}
			if err != nil {
				t.Fatalf("default commands: %v\n%s", err, log)
			}
			previous := -1
			for _, stage := range []string{"Compiling Go application...", "Go compilation completed.", "Staging release files..."} {
				position := strings.Index(log, stage)
				if position <= previous {
					t.Fatalf("stage missing or out of order: %q\n%s", stage, log)
				}
				previous = position
			}
			wantFrontend := ""
			if frontend {
				install := "install"
				if strings.HasSuffix(scenario, ".json") {
					install = "ci"
				}
				wantFrontend = "\nBuilding frontend...\nnpm " + install + " --no-audit --no-fund\n"
				if mode == "local" {
					wantFrontend += "prepare SSR\nnpm run build:ssr\n"
				} else {
					wantFrontend += "npm run --if-present build\n"
				}
			}
			if got := strings.Contains(log, "Staging release files...\nnpm ci --omit=dev --no-audit --no-fund\n"); got != (mode == "local") {
				t.Fatalf("unexpected release npm install: %s", log)
			}
			if got := strings.SplitN(log, "\nCompiling Go application...", 2)[0]; got != wantFrontend {
				t.Fatalf("unexpected frontend output: %q, want %q", got, wantFrontend)
			}
			if _, err := os.Stat(filepath.Join(artifact, "go.mod")); err != nil {
				t.Fatal(err)
			}
			if info, err := os.Stat(filepath.Join(artifact, "public")); err != nil || !info.IsDir() {
				t.Fatal("artifact has no public directory for activation")
			}
			if frontend {
				asset, err := os.ReadFile(filepath.Join(artifact, "public", "app.js"))
				if err != nil || string(asset) != "fixture asset" {
					t.Fatal("frontend asset was not copied into the release")
				}
			}
		})
	}
}

func TestFrameworkVersionRequiresUnreplacedLaravelModule(t *testing.T) {
	for _, tc := range []struct {
		path, version string
		replace       bool
		want          string
	}{
		{"go.laravel.com", "v0.2.0", false, "0.2.0"},
		{"go.laravel.com", "v0.3.1", false, "0.3.1"},
		{"go.laravel.com", "v0.3.1-rc.1", false, "0.3.1-rc.1"},
		{"go.laravel.com", "v0.2.0", true, ""},
		{"go.laravel.com", "(devel)", false, ""},
		{"example.test/laravel", "v0.2.0", false, ""},
	} {
		module := &debug.Module{Path: tc.path, Version: tc.version}
		if tc.replace {
			module.Replace = &debug.Module{Path: "local/fork"}
		}
		if got := frameworkVersion(&debug.BuildInfo{Deps: []*debug.Module{module}}); got != tc.want {
			t.Fatalf("%+v got %q", tc, got)
		}
	}
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("require go.laravel.com v0.2.0"), 0644)
	os.WriteFile(filepath.Join(root, "app"), []byte("not a Go executable"), 0755)
	if got, err := DetectCapabilities(root); err != nil || got.Detected {
		t.Fatalf("manifest alone qualified an invalid runtime binary: %+v, %v", got, err)
	}
}
