package laravelrust

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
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
	m.Resolve.Root = "a-nonvirtual-workspace-root"
	m.Resolve.Nodes = []cargoNode{{ID: app, Deps: []cargoDependency{{Pkg: dependency, Kinds: []cargoDependencyKind{{Kind: "normal"}}}}}}
	run := func(db, want string) {
		t.Helper()
		s, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		var result bytes.Buffer
		err = BuildPlan(bytes.NewReader(s), &result, "1.100.1")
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
	m.Resolve.Nodes[0].Deps[0].Kinds[0].Kind = "dev"
	run("mysql", "no default Cargo application")
	m.Resolve.Nodes[0].Deps[0].Kinds[0].Kind = "normal"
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
	if err := CheckToolchainChannel(path, "1.100.1"); err != nil {
		t.Fatal(err)
	}
	if err := CheckToolchainChannel(path, "1.99.0"); err == nil || !strings.Contains(err.Error(), "requests Rust 1.100.1") {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := checkMinimum("1.99", "1.98.0"); err == nil || !strings.Contains(err.Error(), "requires Rust 1.99.0") {
		t.Fatalf("unexpected error: %v", err)
	}
	write("rust-toolchain.toml", "[toolchain]\nchannel='nightly'\n")
	if err := CheckToolchainChannel(path, "1.100.1"); err == nil {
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

func TestRustCargoUsesSelectedNormalTargetFeatures(t *testing.T) {
	cargo := os.Getenv("FLUXO_TEST_CARGO")
	if cargo == "" {
		t.Skip("set FLUXO_TEST_CARGO to an exact local Cargo executable")
	}
	root := t.TempDir()
	assetFile(t, root, "Cargo.toml", `[package]
name = "root-tool"
version = "0.1.0"
edition = "2021"
[workspace]
members = ["web", "other"]
default-members = ["web"]
resolver = "2"
`)
	assetFile(t, root, "src/main.rs", "fn main() {}")
	manifest := `[package]
name = "web"
version = "0.1.0"
edition = "2021"
[dependencies]
renamed = { package = "laravel-rust", version = "0.2", features = ["database-postgres"] }
[dev-dependencies]
renamed = { package = "laravel-rust", version = "0.2", features = ["database-mysql"] }
[build-dependencies]
renamed = { package = "laravel-rust", version = "0.2", features = ["database-sqlite"] }
[target.'cfg(windows)'.dependencies]
renamed = { package = "laravel-rust", version = "0.2", features = ["database-mysql"] }
`
	assetFile(t, root, "web/Cargo.toml", manifest)
	assetFile(t, root, "web/src/main.rs", "fn main() {}")
	assetFile(t, root, "other/Cargo.toml", `[package]
name = "other"
version = "0.1.0"
edition = "2021"
[dependencies]
laravel-rust = { version = "0.2", features = ["database-mysql"] }
`)
	assetFile(t, root, "other/src/main.rs", "fn main() {}")
	assetFile(t, root, "vendor/laravel-rust/Cargo.toml", `[package]
name = "laravel-rust"
version = "0.2.0"
edition = "2021"
[features]
database-mysql = []
database-postgres = []
database-sqlite = []
`)
	assetFile(t, root, "vendor/laravel-rust/src/lib.rs", "")
	assetFile(t, root, "vendor/laravel-rust/.cargo-checksum.json", `{"package":null,"files":{}}`)
	assetFile(t, root, ".cargo/config.toml", `[source.crates-io]
replace-with = "fixture"
[source.fixture]
directory = "vendor"
`)
	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), cargo, args...)
		cmd.Dir = root
		cmd.Env = []string{"HOME=" + root, "PATH=" + filepath.Dir(cargo) + ":/usr/bin:/bin", "CARGO_HOME=" + filepath.Join(root, "cargo-home")}
		data, err := cmd.Output()
		if err != nil {
			if failed, ok := err.(*exec.ExitError); ok {
				t.Fatalf("cargo %v: %s", args, failed.Stderr)
			}
			t.Fatal(err)
		}
		return data
	}
	run("generate-lockfile", "--offline")
	target, _, err := HostTarget()
	if err != nil {
		t.Skip(err)
	}
	metadata := run("metadata", "--format-version", "1", "--offline", "--locked", "--filter-platform", target)
	var plan bytes.Buffer
	if err := BuildPlan(bytes.NewReader(metadata), &plan, "1.100.1"); err != nil || plan.String() != "web\nweb\n0.2.0\nweb\n" {
		t.Fatalf("selected wrong nonvirtual workspace member: %q, %v", plan.String(), err)
	}
	tree := run("tree", "--locked", "--offline", "--quiet", "--target", target, "--package", "web", "--edges", "normal", "--depth", "1", "--prefix", "depth", "--format", "{p}|{f}")
	// Cargo's directory-source replacement annotates display paths. The
	// production parser requires the exact crates.io identity from metadata.
	lines := strings.ReplaceAll(string(tree), " ("+filepath.Join(root, "vendor/laravel-rust")+")", "")
	if err := ValidateSelectedFeatures(strings.NewReader(lines), "0.2.0", "postgres"); err != nil {
		t.Fatalf("%v: %s", err, lines)
	}
	for _, driver := range []string{"mysql", "sqlite"} {
		if err := ValidateSelectedFeatures(strings.NewReader(lines), "0.2.0", driver); err == nil {
			t.Fatalf("unselected %s feature accepted: %s", driver, lines)
		}
	}
	if !strings.Contains(PrepareRelease, `export RUSTC_WRAPPER="" RUSTC_WORKSPACE_WRAPPER=""`) {
		t.Fatal("managed Cargo wrappers were not disabled")
	}
}

func TestRustOfflineSelectionChecksDefaultMemberAndReviewDrift(t *testing.T) {
	cargo := os.Getenv("FLUXO_TEST_CARGO")
	if cargo == "" {
		t.Skip("set FLUXO_TEST_CARGO to an exact local Cargo executable")
	}
	root := t.TempDir()
	const header = `[package]
name = "root-tool"
version = "0.1.0"
edition = "2021"
rust-version = "1.110"
[workspace]
members = ["web", "other"]
default-members = ["web", "other"]
resolver = "2"
[workspace.package]
rust-version = "`
	const dependencies = `"
[workspace.dependencies]
backend = { package = "laravel-rust", version = "0.2.0" }
`
	assetFile(t, root, "Cargo.toml", header+"1.99"+dependencies)
	assetFile(t, root, "web/Cargo.toml", `[package]
name = "web"
version = "0.1.0"
edition = "2021"
rust-version.workspace = true
[target.'cfg(all(unix, target_os = "linux"))'.dependencies]
backend.workspace = true
`)
	assetFile(t, root, "other/Cargo.toml", `[package]
name = "other"
version = "0.1.0"
edition = "2021"
[target.'cfg(windows)'.dependencies]
backend.workspace = true
`)
	for _, path := range []string{"src/main.rs", "web/src/main.rs", "other/src/main.rs"} {
		assetFile(t, root, path, "fn main() {}")
	}
	assetFile(t, root, "web/build.rs", `compile_error!("this code may not run during selection");`)
	assetFile(t, root, "vendor/laravel-rust/Cargo.toml", "[package]\nname='laravel-rust'\nversion='0.2.0'\nedition='2021'\n")
	assetFile(t, root, "vendor/laravel-rust/src/lib.rs", "")
	assetFile(t, root, "vendor/laravel-rust/.cargo-checksum.json", `{"package":null,"files":{}}`)
	assetFile(t, root, ".cargo/config.toml", `[source.crates-io]
replace-with = "fixture"
[source.fixture]
directory = "vendor"
`)
	target, _, err := HostTarget()
	if err != nil {
		t.Skip(err)
	}
	rustc := filepath.Join(filepath.Dir(cargo), "rustc")
	generate := func() {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), cargo, "generate-lockfile", "--offline")
		cmd.Dir = root
		cmd.Env = []string{"CARGO_HOME=" + filepath.Join(root, ReleaseDirectory, "cargo"), "RUSTC=" + rustc, "PATH=/usr/bin:/bin"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("generate fixture lock: %v: %s", err, out)
		}
	}
	inspect := func() (string, error) { return inspectOfflineSelection(root, "1.100.1", target, cargo, rustc) }
	// The second default member declares the same framework, but it is inactive.
	const other = `[package]
name = "other"
version = "0.1.0"
edition = "2021"
[dependencies]
backend = { package = "laravel-rust", version = "0.2.0", optional = true }
[features]
default = []
`
	assetFile(t, root, "other/Cargo.toml", other)
	generate()
	lockfile, err := os.ReadFile(filepath.Join(root, "Cargo.lock"))
	if err != nil {
		t.Fatal(err)
	}
	before, err := inspect()
	if err != nil || before == "" {
		t.Fatalf("eligible web member incorrectly refused: %s %v", before, err)
	}
	assetFile(t, root, "other/Cargo.toml", other+"metadata-marker = []\n")
	after, err := inspect()
	if err != nil || before == after {
		t.Fatalf("workspace input change did not alter review identity: %v", err)
	}
	assetFile(t, root, "Cargo.toml", header+"1.101"+dependencies)
	if _, err := inspect(); err == nil || !strings.Contains(err.Error(), "requires Rust 1.101") {
		t.Fatalf("incompatible inherited default-member requirement was not refused: %v", err)
	}
	assetFile(t, root, "Cargo.toml", header+"1.99"+dependencies)
	assetFile(t, root, "other/Cargo.toml", strings.Replace(other, "default = []", "default = ['dep:backend']", 1))
	if _, err := inspect(); err == nil || !strings.Contains(err.Error(), "ambiguous Laravel Rust workspace") {
		t.Fatalf("active default member was excluded from review: %v", err)
	}
	if current, err := os.ReadFile(filepath.Join(root, "Cargo.lock")); err != nil || !bytes.Equal(current, lockfile) {
		t.Fatal("selection changed the repository lockfile")
	}
	// Only web is selected. Non-default other activates web's optional
	// framework in whole-workspace metadata, but not in web's actual build.
	assetFile(t, root, "Cargo.toml", strings.Replace(header+"1.99"+dependencies, `default-members = ["web", "other"]`, `default-members = ["web"]`, 1))
	assetFile(t, root, "web/Cargo.toml", `[package]
name = "web"
version = "0.1.0"
edition = "2021"
[dependencies]
backend = { package = "laravel-rust", version = "0.2", optional = true }
[features]
framework = ["dep:backend"]
`)
	assetFile(t, root, "other/Cargo.toml", `[package]
name = "other"
version = "0.1.0"
edition = "2021"
[dependencies]
web = { path = "../web", features = ["framework"] }
`)
	assetFile(t, root, "web/src/lib.rs", "")
	generate()
	if _, err := inspect(); err == nil || !strings.Contains(err.Error(), "no default Cargo application") {
		t.Fatalf("workspace-union framework activation passed selected-package review: %v", err)
	}
	web, err := os.ReadFile(filepath.Join(root, "web/Cargo.toml"))
	if err != nil {
		t.Fatal(err)
	}
	assetFile(t, root, "web/Cargo.toml", string(web)+"default = ['framework']\n")
	if _, err := inspect(); err != nil {
		t.Fatalf("web's native active framework refused: %v", err)
	}
	// Workspace framework metadata alone cannot make a selected binary's own
	// required feature active. Review must match the actual package build.
	assetFile(t, root, "web/Cargo.toml", string(web)+"default = ['framework']\nserve = []\n[[bin]]\nname = 'web'\npath = 'src/main.rs'\nrequired-features = ['serve']\n")
	if _, err := inspect(); err == nil || !strings.Contains(err.Error(), "inactive feature serve") {
		t.Fatalf("inactive bin feature passed review: %v", err)
	}
	assetFile(t, root, "web/Cargo.toml", string(web)+"default = ['framework', 'serve']\nserve = []\n[[bin]]\nname = 'web'\npath = 'src/main.rs'\nrequired-features = ['serve']\n")
	if _, err := inspect(); err != nil {
		t.Fatalf("default-enabled bin feature refused: %v", err)
	}
}

func TestRustArtifactDigestObservesCancelledDeployment(t *testing.T) {
	path := t.TempDir()
	assetFile(t, path, "app", strings.Repeat("data", 1024))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ArtifactDigest(ctx, path); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled deployment still hashed its candidate: %v", err)
	}
}

func TestRustOfflineSelectionMatchesCargoBinaryRequiredFeatures(t *testing.T) {
	cargo := os.Getenv("FLUXO_TEST_CARGO")
	if cargo == "" {
		t.Skip("set FLUXO_TEST_CARGO to an exact local Cargo executable")
	}
	root := t.TempDir()
	const header = `[package]
name = "root-tool"
version = "0.1.0"
edition = "2021"
rust-version = "1.110"
[workspace]
members = ["web", "other"]
default-members = ["web", "other"]
resolver = "2"
[workspace.package]
rust-version = "`
	const dependencies = `"
[workspace.dependencies]
backend = { package = "laravel-rust", version = "0.2.0" }
`
	assetFile(t, root, "Cargo.toml", header+"1.99"+dependencies)
	assetFile(t, root, "src/main.rs", "fn main() {}")
	assetFile(t, root, "vendor/laravel-rust/Cargo.toml", "[package]\nname='laravel-rust'\nversion='0.2.0'\nedition='2021'\n")
	assetFile(t, root, "vendor/laravel-rust/src/lib.rs", "")
	assetFile(t, root, "vendor/laravel-rust/.cargo-checksum.json", `{"package":null,"files":{}}`)
	assetFile(t, root, ".cargo/config.toml", `[source.crates-io]
replace-with = "fixture"
[source.fixture]
directory = "vendor"
`)
	target, _, err := HostTarget()
	if err != nil {
		t.Skip(err)
	}
	rustc := filepath.Join(filepath.Dir(cargo), "rustc")
	generate := func(t *testing.T) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), cargo, "generate-lockfile", "--offline")
		cmd.Dir = root
		cmd.Env = []string{"CARGO_HOME=" + filepath.Join(root, ReleaseDirectory, "cargo"), "RUSTC=" + rustc, "PATH=/usr/bin:/bin"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("generate fixture lock: %v: %s", err, out)
		}
	}
	inspect := func() (string, error) { return inspectOfflineSelection(root, "1.100.1", target, cargo, rustc) }
	assetFile(t, root, "web/Cargo.toml", `[package]
name="web"
version="0.1.0"
edition="2021"
default-run="web"
[dependencies]
laravel-rust="0.2"
[features]
serve=[]
[[bin]]
name="web"
path="src/main.rs"
required-features=["serve"]
`)

	manifest, err := os.ReadFile(filepath.Join(root, "web/Cargo.toml"))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"sibling example":     strings.Replace(string(manifest), "required-features=[\"serve\"]", "[[example]]\nname='web'\npath='examples/web.rs'\nrequired-features=['serve']", 1),
		"dependency feature":  strings.Replace(strings.Replace(string(manifest), "laravel-rust=\"0.2\"", "laravel-rust={version='0.2',features=['serve']}", 1), "required-features=[\"serve\"]", "required-features=['laravel-rust/serve']", 1),
		"active root feature": strings.Replace(string(manifest), "serve=[]", "default=['serve']\nserve=[]", 1),
	}
	cases["renamed normal dependency"] = strings.Replace(strings.Replace(string(manifest), "laravel-rust=\"0.2\"", "rust-backend={package='laravel-rust',version='0.2',features=['serve']}", 1), "required-features=[\"serve\"]", "required-features=['rust-backend/serve']", 1)
	qualified := strings.Replace(cases["renamed normal dependency"], ",features=['serve']", "", 1)
	qualified = strings.Replace(qualified, "serve=[]", "serve=['rust-backend/serve']", 1)
	cases["renamed sibling only"] = qualified
	cases["renamed dev only"] = qualified + "\n[dev-dependencies]\nother={path='../other'}\n"
	assetFile(t, root, "web/src/main.rs", "fn main() {}")
	assetFile(t, root, "other/src/main.rs", "fn main() {}")
	assetFile(t, root, "web/examples/web.rs", "fn main() {}")
	assetFile(t, root, "vendor/laravel-rust/Cargo.toml", "[package]\nname='laravel-rust'\nversion='0.2.0'\nedition='2021'\n[features]\nserve=[]\n")
	assetFile(t, root, "web/src/lib.rs", "")
	assetFile(t, root, "other/src/lib.rs", "")
	assetFile(t, root, "other/Cargo.toml", "[package]\nname='other'\nversion='0.1.0'\nedition='2021'\n[dependencies]\nweb={path='../web',features=['serve']}\n")
	cases["sibling only"] = string(manifest)
	cases["dev only"] = string(manifest) + "\n[dev-dependencies]\nother={path='../other'}\n"
	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			assetFile(t, root, "web/Cargo.toml", m)
			generate(t)
			_, review := inspect()
			cmd := exec.CommandContext(t.Context(), cargo, "build", "--offline", "--locked", "--release", "--target", target, "--package", "web", "--bin", "web")
			cmd.Dir = root
			cmd.Env = []string{"RUSTC=" + rustc, "CARGO_HOME=" + filepath.Join(root, ReleaseDirectory, "cargo"), "PATH=/usr/bin:/bin"}
			output, e := cmd.CombinedOutput()
			if strings.HasSuffix(name, " only") {
				if review == nil || e == nil || !strings.Contains(string(output), "requires the features") {
					t.Fatalf("inspection=%v; build=%v: %s", review, e, output)
				}
				t.Log("both native release build and inspection refused the inactive feature")
				return
			}
			if e != nil {
				t.Fatal(string(output))
			}
			t.Logf("selected native bin built; inspection=%v", review)
			if review != nil {
				t.Fatalf("valid selected binary was refused: %v", review)
			}
		})
	}
}
