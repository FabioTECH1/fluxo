package laravelrust

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildPlanSelectsWorkspaceDefaultAndDeclaredBinary(t *testing.T) {
	const app = "path+file:///app/service#myapp@0.1.0"
	const dependency = "registry+https://github.com/rust-lang/crates.io-index#laravel-rust@0.2.0"
	m := cargoMetadata{
		WorkspaceRoot:           "/app",
		WorkspaceDefaultMembers: []string{app},
		Packages: []cargoPackage{
			{ID: app, Name: "myapp", ManifestPath: "/app/service/Cargo.toml", DefaultRun: "web", RustVersion: "1.99",
				Targets: []cargoTarget{{Name: "myapp", Kind: []string{"bin"}, SrcPath: "/app/service/src/main.rs"}, {Name: "web", Kind: []string{"bin"}, SrcPath: "/app/service/web.rs"}}},
			{ID: dependency, Name: "laravel-rust", Version: "0.2.0", Source: "registry+https://github.com/rust-lang/crates.io-index"},
		},
	}
	m.Resolve.Nodes = []cargoNode{{ID: app, Dependencies: []string{dependency}}, {ID: dependency, Features: []string{"database-mysql", "database-postgres", "database-sqlite"}}}
	run := func(db, want string) {
		t.Helper()
		s, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		var result bytes.Buffer
		err = BuildPlan(bytes.NewReader(s), &result, "1.100.1", db)
		if want != "" {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("BuildPlan(%s) = %q, %v", db, result.String(), err)
			}
			return
		}
		if err != nil || result.String() != "myapp\nweb\n0.2.0\nservice\n" {
			t.Fatalf("BuildPlan(%s) = %q, %v", db, result.String(), err)
		}
	}
	for _, driver := range []string{"", "postgres", "mysql", "sqlite"} {
		run(driver, "")
	}
	m.Resolve.Nodes[1].Features = []string{"database-postgres"}
	run("mysql", "database-mysql")
	m.Packages[0].DefaultRun = "unknown"
	run("", "default-run must name")
	m.Packages[0].DefaultRun = ""
	m.Packages[0].Targets[0].SrcPath = "/app/service/one.rs"
	run("", "ambiguous")
}

func TestProjectRustVersionAndToolchainAreIndependent(t *testing.T) {
	path := t.TempDir()
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(path, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("Cargo.toml", "[package]\nname='sample'\nrust-version='1.99'\n")
	write("rust-toolchain.toml", "# The deployment uses a tested compiler.\n[toolchain]\nchannel='1.100.1'\nprofile='minimal'\n")
	if err := CheckToolchain(path, "1.100.1"); err != nil {
		t.Fatal(err)
	}
	if err := CheckToolchain(path, "1.99.0"); err == nil || !strings.Contains(err.Error(), "requests Rust 1.100.1") {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := CheckToolchain(path, "1.98.0"); err == nil || !strings.Contains(err.Error(), "requires Rust 1.99.0") {
		t.Fatalf("unexpected error: %v", err)
	}
	write("rust-toolchain.toml", "[toolchain]\nchannel='nightly'\n")
	if err := CheckToolchain(path, "1.100.1"); err == nil {
		t.Fatal("nightly was accepted")
	}
}

func TestDBFeatureUsesRustConnectionSchemes(t *testing.T) {
	for url, want := range map[string]string{"": "", "mysql://app@127.0.0.1/app": "mysql", "postgresql://app@127.0.0.1/app": "postgres", "sqlite://storage/app/site.sqlite?mode=rwc": "sqlite"} {
		driver, err := DatabaseFeature(url)
		if err != nil || driver != want {
			t.Errorf("DatabaseFeature(%q) = %q, %v", url, driver, err)
		}
	}
	if _, err := DatabaseFeature("https://example.test"); err == nil {
		t.Fatal("unsupported database scheme accepted")
	}
}
