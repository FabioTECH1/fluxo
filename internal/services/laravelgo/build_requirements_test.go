package laravelgo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMainModuleToolchainRequirements(t *testing.T) {
	for _, tc := range []struct {
		name, directive, suggested string
		invalid                    bool
	}{
		{"newer patch", "toolchain go1.27.5", "go1.27.5", false},
		{"default", "toolchain default", "", false},
		{"malformed", "toolchain", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.test/app\ngo 1.27.0\n"+tc.directive+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
			req, err := SourceRequirements(dir)
			if tc.invalid {
				if err == nil {
					t.Fatal("accepted malformed main-module toolchain")
				}
				return
			}
			if err != nil || req.Suggested != tc.suggested {
				t.Fatalf("requirements: %+v %v", req, err)
			}
			if tc.suggested != "" && req.Check("go1.27.4") == nil {
				t.Fatal("accepted a compiler older than the requested toolchain")
			}
			if err := req.Check("go1.27.5"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestToolchainRequirementsKeepStrongerModuleOrWorkspace(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.test/app\ngo 1.27.0\ntoolchain go1.27.5\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, suggested := range []string{"go1.27.3", "go1.27.6"} {
		if err := os.WriteFile(filepath.Join(dir, "go.work"), []byte("go 1.27.1\ntoolchain "+suggested+"\nuse .\n"), 0644); err != nil {
			t.Fatal(err)
		}
		req, err := SourceRequirements(dir)
		want := "go1.27.5"
		if suggested == "go1.27.6" {
			want = suggested
		}
		if err != nil || req.Minimum != "go1.27.1" || req.Suggested != want || !req.Workspace {
			t.Fatalf("requirements: %+v %v", req, err)
		}
	}
}
