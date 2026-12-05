package laravelgo

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
)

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
