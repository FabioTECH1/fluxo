package backup

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func compiledBackupFixture(t *testing.T, runtime string) (*os.File, string) {
	t.Helper()
	path := t.TempDir()
	for name, content := range map[string]string{
		".env":                             "APP_KEY=synthetic-review-key\n",
		"source/main.txt":                  "source",
		"storage/uploads/photo.txt":        "upload",
		"node_modules/build-tool/index.js": "rebuildable checkout dependency",
		runtime + "/cache/entry":           "build cache",
		runtime + "/cargo/registry/entry":  "Cargo cache",
		runtime + "/target/debug/app":      "build output",
		runtime + "/releases/live/app":     "live binary",
		runtime + "/releases/live/node_modules/ssr-runtime/index.js": "SSR runtime dependency",
		runtime + "/releases/scheduled/app":                          "accepted scheduler binary",
		runtime + "/releases/old/app":                                "old binary",
	} {
		file := filepath.Join(path, name)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{"current": "releases/live", "scheduler-current": "releases/scheduled"} {
		if err := os.Symlink(target, filepath.Join(path, runtime, name)); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root, path
}

func TestCompiledBackupKeepsSelectedAppsAndPersistentFiles(t *testing.T) {
	for _, app := range []struct{ kind, runtime string }{{"laravel-go", ".fluxo-go"}, {"laravel-rust", ".fluxo-rust"}, {"laravel", ".fluxo-go"}} {
		t.Run(app.kind, func(t *testing.T) {
			root, path := compiledBackupFixture(t, app.runtime)
			plan, err := planCompiledBackup(root, app.kind)
			if err != nil {
				t.Fatal(err)
			}
			if plan != nil {
				defer plan.Close()
			}
			var archive bytes.Buffer
			writer := tar.NewWriter(&archive)
			if err := archiveDirectory(t.Context(), root, writer, "site", "", false, plan); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			if plan != nil {
				if err := plan.Verify(root); err != nil {
					t.Fatal(err)
				}
			}
			files, links := map[string]string{}, map[string]string{}
			reader := tar.NewReader(&archive)
			for {
				header, err := reader.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if header.Typeflag == tar.TypeSymlink {
					links[header.Name] = header.Linkname
				}
				if header.Typeflag == tar.TypeReg {
					content, err := io.ReadAll(reader)
					if err != nil {
						t.Fatal(err)
					}
					files[header.Name] = string(content)
				}
			}
			for name, expected := range map[string]string{"site/.env": "APP_KEY=synthetic-review-key\n", "site/source/main.txt": "source", "site/storage/uploads/photo.txt": "upload", "site/" + app.runtime + "/releases/live/app": "live binary", "site/" + app.runtime + "/releases/scheduled/app": "accepted scheduler binary"} {
				if files[name] != expected {
					t.Fatalf("missing backup content %s", name)
				}
			}
			if links["site/"+app.runtime+"/current"] != "releases/live" || links["site/"+app.runtime+"/scheduler-current"] != "releases/scheduled" {
				t.Fatal("active pointers were not archived")
			}
			_, runtimeDependencies := files["site/"+app.runtime+"/releases/live/node_modules/ssr-runtime/index.js"]
			if runtimeDependencies != (app.kind != "laravel") {
				t.Fatal("compiled runtime dependencies were lost, or PHP backup behavior changed")
			}
			if _, checkoutDependencies := files["site/node_modules/build-tool/index.js"]; checkoutDependencies {
				t.Fatal("rebuildable checkout dependencies were archived")
			}
			excluded := []string{app.runtime + "/releases/old/app"}
			if app.kind == "laravel-go" {
				excluded = append(excluded, app.runtime+"/cache/entry")
			}
			if app.kind == "laravel-rust" {
				excluded = append(excluded, app.runtime+"/cargo/registry/entry", app.runtime+"/target/debug/app")
			}
			for _, name := range excluded {
				_, present := files["site/"+name]
				if present != (app.kind == "laravel") {
					t.Fatalf("wrong compiled exclusion for %s", name)
				}
				if _, err := os.Stat(filepath.Join(path, name)); err != nil {
					t.Fatal("backup modified its source")
				}
			}
		})
	}
}

func TestCompiledBackupRefusesPointerDriftAndEscapingReleases(t *testing.T) {
	for _, target := range []string{"releases/../old", "../outside", "/tmp/outside", "releases/missing", "releases/linked"} {
		t.Run(strings.ReplaceAll(target, "/", "_"), func(t *testing.T) {
			root, path := compiledBackupFixture(t, ".fluxo-rust")
			if err := os.Symlink("live", filepath.Join(path, ".fluxo-rust/releases/linked")); err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(path, ".fluxo-rust/current")
			if err := os.Remove(name); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, name); err != nil {
				t.Fatal(err)
			}
			if plan, err := planCompiledBackup(root, "laravel-rust"); err == nil {
				plan.Close()
				t.Fatal("accepted unsafe or missing selected release")
			}
		})
	}
	root, path := compiledBackupFixture(t, ".fluxo-go")
	plan, err := planCompiledBackup(root, "laravel-go")
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	name := filepath.Join(path, ".fluxo-go/current")
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("releases/old", name); err != nil {
		t.Fatal(err)
	}
	if err := plan.Verify(root); err == nil {
		t.Fatal("backup accepted a changed active release")
	}
}

func TestCompiledBackupBeforeFirstDeploymentPreservesSource(t *testing.T) {
	path := t.TempDir()
	root, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	plan, err := planCompiledBackup(root, "laravel-go")
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if err := plan.Verify(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(path, ".fluxo-go"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := plan.Verify(root); err == nil {
		t.Fatal("new runtime files appeared without retry")
	}
}
