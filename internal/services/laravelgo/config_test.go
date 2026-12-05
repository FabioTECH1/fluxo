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
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "compiler failure"}[failed], func(t *testing.T) {
			root := t.TempDir()
			artifact := filepath.Join(root, "release")
			for _, dir := range []string{artifact, filepath.Join(root, "public")} {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("fixture"), 0644); err != nil {
				t.Fatal(err)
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
			for name, script := range map[string]string{"compiler": compiler, "npm": "#!/bin/sh\nexit 0\n"} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(script), 0755); err != nil {
					t.Fatal(err)
				}
			}
			fail := "0"
			if failed {
				fail = "1"
			}
			cmd := exec.Command("bash", "-euo", "pipefail", "-c", ApplicationCommands)
			cmd.Dir = root
			cmd.Env = []string{"PATH=" + root + ":/usr/bin:/bin", "FLUXO_SITE_PATH=" + root,
				"FLUXO_ARTIFACT_PATH=" + artifact, "FLUXO_GO_COMPILER=" + filepath.Join(root, "compiler"), "FAIL_COMPILE=" + fail}
			output, err := cmd.CombinedOutput()
			log := string(output)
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
				position := strings.Index(log, stage)
				if position <= previous {
					t.Fatalf("stage missing or out of order: %q\n%s", stage, log)
				}
				previous = position
			}
			if _, err := os.Stat(filepath.Join(artifact, "go.mod")); err != nil {
				t.Fatal(err)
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
