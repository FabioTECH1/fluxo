package laravelrust

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCargoCustomLibraryTargetKinds(t *testing.T) {
	for _, kind := range []string{"lib", "rlib", "dylib", "cdylib", "staticlib", "proc-macro"} {
		p := cargoPackage{Name: "metrics-adapter", Targets: []cargoTarget{{Name: "metrics_core", Kind: []string{kind}}}}
		if !cargoUsesUnrenamedEdge(p, "metrics_core") {
			t.Fatalf("custom library kind %s refused", kind)
		}
		if cargoUsesUnrenamedEdge(p, "unrelated_crate") {
			t.Fatal("wrong target name admitted")
		}
	}
	for _, kind := range []string{"bin", "example", "test", "bench", "unknown"} {
		p := cargoPackage{Name: "metrics-adapter", Targets: []cargoTarget{{Name: "metrics_core", Kind: []string{kind}}}}
		if cargoUsesUnrenamedEdge(p, "metrics_core") {
			t.Fatalf("nonlibrary kind %s admitted", kind)
		}
	}
}
func TestRustOfflineSelectionMatchesCustomRlibBuild(t *testing.T) {
	cargo := os.Getenv("FLUXO_TEST_CARGO")
	if cargo == "" {
		t.Skip("set FLUXO_TEST_CARGO to the cached exact Cargo executable")
	}
	root := t.TempDir()
	rustc := filepath.Join(filepath.Dir(cargo), "rustc")
	target, _, err := HostTarget()
	if err != nil {
		t.Fatal(err)
	}
	assetFile(t, root, "Cargo.toml", `[package]
name="web"
version="0.1.0"
edition="2021"
[workspace]
members=["metrics"]
default-members=["."]
resolver="2"
[dependencies]
laravel-rust="0.2.0"
metrics-adapter={path="metrics",features=["serve"]}
[[bin]]
name="web"
path="src/main.rs"
required-features=["metrics-adapter/serve"]
`)
	assetFile(t, root, "src/main.rs", "fn main(){metrics_core::metric();}")
	assetFile(t, root, "metrics/src/lib.rs", "pub fn metric(){}")
	assetFile(t, root, "vendor/laravel-rust/Cargo.toml", "[package]\nname='laravel-rust'\nversion='0.2.0'\nedition='2021'\n")
	assetFile(t, root, "vendor/laravel-rust/src/lib.rs", "")
	assetFile(t, root, "vendor/laravel-rust/.cargo-checksum.json", `{"package":null,"files":{}}`)
	assetFile(t, root, ".cargo/config.toml", "[source.crates-io]\nreplace-with='fixture'\n[source.fixture]\ndirectory='vendor'\n")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), cargo, args...)
		cmd.Dir = root
		cmd.Env = []string{"RUSTC=" + rustc, "CARGO_HOME=" + filepath.Join(root, ReleaseDirectory, "cargo"), "PATH=/usr/bin:/bin", "RUSTC_WRAPPER=", "RUSTC_WORKSPACE_WRAPPER="}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture Cargo: %v: %s", err, out)
		}
	}
	for _, kind := range []string{"lib", "rlib"} {
		t.Run(kind, func(t *testing.T) {
			assetFile(t, root, "metrics/Cargo.toml", "[package]\nname='metrics-adapter'\nversion='0.1.0'\nedition='2021'\n[lib]\nname='metrics_core'\ncrate-type=['"+kind+"']\n[features]\nserve=[]\n")
			run("generate-lockfile", "--offline")
			if _, err := inspectOfflineSelection(root, "1.100.1", target, cargo, rustc); err != nil {
				t.Fatal(err)
			}
			run("build", "--offline", "--locked", "--release", "--target", target, "--package", "web", "--bin", "web")
		})
	}
}
