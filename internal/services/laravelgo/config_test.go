package laravelgo

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

func TestDefaultBuildShowsStagesWithoutVerbosePackages(t *testing.T) {
	for _, scenario := range []string{"success", "compiler failure", "backend only", "frontend failure"} {
		t.Run(scenario, func(t *testing.T) {
			failed := scenario == "compiler failure"
			frontend := scenario != "backend only"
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
			compiler := `#!/bin/bash
case "$1" in
  env) echo go1.27.4 ;;
  mod) ;;
  list) echo v0.2.0 ;;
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
			for name, script := range map[string]string{"compiler": compiler, "npm": "#!/bin/sh\nif [ \"$FAIL_FRONTEND\" = 1 ]; then echo 'fixture frontend error' >&2; exit 17; fi\n"} {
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
			cmd := exec.Command("bash", "-euo", "pipefail", "-c", ApplicationCommands)
			cmd.Dir = root
			cmd.Env = []string{"PATH=" + root + ":/usr/bin:/bin", "FLUXO_SITE_PATH=" + root,
				"FLUXO_ARTIFACT_PATH=" + artifact, "FLUXO_GO_COMPILER=" + filepath.Join(root, "compiler"), "FAIL_COMPILE=" + fail, "FAIL_FRONTEND=" + frontendFail}
			output, err := cmd.CombinedOutput()
			log := string(output)
			if scenario == "frontend failure" {
				if err == nil || !strings.Contains(log, "fixture frontend error") || strings.Contains(log, "Compiling Go application") {
					t.Fatalf("frontend failure was hidden: %v\n%s", err, log)
				}
				return
			}
			if failed {
				if err == nil || !strings.Contains(log, "fixture compilation error") || strings.Contains(log, "Go compilation completed") || strings.Contains(log, "Copying release files") {
					t.Fatalf("compiler failure was hidden or continued: %v\n%s", err, log)
				}
				return
			}
			if err != nil {
				t.Fatalf("default commands: %v\n%s", err, log)
			}
			previous := -1
			for _, stage := range []string{"Downloading Go dependencies...", "Building frontend assets...", "Compiling Go application...", "Go compilation completed.", "Copying release files...", "Running database migrations..."} {
				if !frontend && stage == "Building frontend assets..." {
					if strings.Contains(log, stage) {
						t.Fatal("backend-only build tried frontend tools")
					}
					continue
				}
				position := strings.Index(log, stage)
				if position <= previous {
					t.Fatalf("stage missing or out of order: %q\n%s", stage, log)
				}
				previous = position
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

func TestSupportedArtifactRequiresActualPinnedUnreplacedBinary(t *testing.T) {
	for _, tc := range []struct {
		version string
		replace bool
		want    bool
	}{{"v0.2.0", false, true}, {"v0.1.1", false, false}, {"v0.2.0-rc1", false, false}, {"v0.2.0", true, false}} {
		module := &debug.Module{Path: "go.laravel.com", Version: tc.version}
		if tc.replace {
			module.Replace = &debug.Module{Path: "local/fork"}
		}
		if got := supportedBuild(&debug.BuildInfo{Deps: []*debug.Module{module}}); got != tc.want {
			t.Fatalf("%+v got %v", tc, got)
		}
	}
	root := t.TempDir()
	os.MkdirAll(RuntimePath(root), 0755)
	os.WriteFile(filepath.Join(RuntimePath(root), "go.mod"), []byte("require go.laravel.com v0.2.0"), 0644)
	os.WriteFile(filepath.Join(RuntimePath(root), "app"), []byte("not a Go executable"), 0755)
	if SupportedArtifact(root) {
		t.Fatal("manifest alone qualified an invalid runtime binary")
	}
}
