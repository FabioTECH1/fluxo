package laravelrust

import (
	"bufio"
	"crypto/sha256"
	"debug/elf"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/mod/semver"
)

var exactVersion = regexp.MustCompile(`^1\.(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})$`)
var minimumVersion = regexp.MustCompile(`^1\.(0|[1-9][0-9]{0,4})(\.(0|[1-9][0-9]{0,4}))?$`)
var targetName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,127}$`)

func ValidVersion(v string) bool { return exactVersion.MatchString(v) }

// CheckToolchain reads source requirements without executing repository code.
func CheckToolchain(path, version string) error {
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	data, err := readRegular(root, "Cargo.toml", 1<<20)
	if err != nil {
		return fmt.Errorf("read Cargo.toml: %w", err)
	}
	var manifest struct {
		Package struct {
			Minimum any `toml:"rust-version"`
		}
		Workspace struct {
			Package struct {
				Minimum string `toml:"rust-version"`
			}
		}
	}
	if err := toml.Unmarshal(data, &manifest); err != nil {
		return errors.New("Cargo.toml is invalid")
	}
	requirement, _ := manifest.Package.Minimum.(string)
	if requirement == "" {
		requirement = manifest.Workspace.Package.Minimum
	}
	if err := checkMinimum(requirement, version); err != nil {
		return err
	}
	data, err = readRegular(root, "rust-toolchain.toml", 64<<10)
	if errors.Is(err, os.ErrNotExist) {
		data, err = readRegular(root, "rust-toolchain", 64<<10)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	channel := strings.TrimSpace(string(data))
	if channel != "stable" && !minimumVersion.MatchString(channel) {
		var manifest struct {
			Toolchain struct {
				Channel, Path       string
				Components, Targets []string
			}
		}
		if err := toml.Unmarshal(data, &manifest); err != nil || manifest.Toolchain.Path != "" {
			return errors.New("rust-toolchain must name stable Rust or an exact installed compiler")
		}
		if len(manifest.Toolchain.Targets) > 0 {
			return errors.New("Fluxo Rust deploys use the server's native target")
		}
		if len(manifest.Toolchain.Components) > 0 {
			return errors.New("Fluxo Rust toolchains include rustc, Cargo and the native standard library only")
		}
		channel = manifest.Toolchain.Channel
	}
	if channel == "stable" || channel == version {
		return nil
	}
	if minimumVersion.MatchString(channel) && strings.Count(channel, ".") == 1 && strings.HasPrefix(version, channel+".") {
		return nil
	}
	if minimumVersion.MatchString(channel) {
		return fmt.Errorf("this checkout requests Rust %s, but the site is pinned to %s", channel, version)
	}
	return errors.New("the repository must use stable Rust or an exact managed stable compiler")
}

func checkMinimum(requirement, version string) error {
	if requirement == "" {
		return nil
	}
	if !minimumVersion.MatchString(requirement) {
		return errors.New("unsupported Cargo rust-version requirement")
	}
	if strings.Count(requirement, ".") == 1 {
		requirement += ".0"
	}
	if semver.Compare("v"+version, "v"+requirement) < 0 {
		return fmt.Errorf("Cargo requires Rust %s or newer, but this site selects %s", requirement, version)
	}
	return nil
}

type cargoTarget struct {
	Name    string
	Kind    []string
	SrcPath string `json:"src_path"`
}
type cargoPackage struct {
	ID, Name, Version, Source string
	ManifestPath              string `json:"manifest_path"`
	DefaultRun                string `json:"default_run"`
	RustVersion               string `json:"rust_version"`
	Targets                   []cargoTarget
}
type cargoDependency struct {
	Pkg   string
	Kinds []cargoDependencyKind `json:"dep_kinds"`
}
type cargoDependencyKind struct{ Kind string }
type cargoNode struct {
	ID   string
	Deps []cargoDependency
}
type cargoMetadata struct {
	Packages                []cargoPackage
	WorkspaceRoot           string   `json:"workspace_root"`
	WorkspaceDefaultMembers []string `json:"workspace_default_members"`
	Resolve                 struct {
		Root  string
		Nodes []cargoNode
	}
}

// BuildPlan uses Cargo's resolved workspace and feature graph. It is invoked
// by the unprivileged build process, never by a privileged package operation.
func BuildPlan(input io.Reader, output io.Writer, version string) error {
	const limit = 24 << 20
	body, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err != nil || len(body) > limit {
		return errors.New("Cargo metadata exceeded its read limit")
	}
	var m cargoMetadata
	if err := json.Unmarshal(body, &m); err != nil {
		return errors.New("could not read Cargo workspace metadata")
	}
	eligible := map[string]bool{}
	for _, id := range m.WorkspaceDefaultMembers {
		eligible[id] = true
	}
	if len(eligible) == 0 && m.Resolve.Root != "" {
		eligible[m.Resolve.Root] = true
	}
	nodes := make(map[string]cargoNode, len(m.Resolve.Nodes))
	for _, node := range m.Resolve.Nodes {
		nodes[node.ID] = node
	}
	packages := make(map[string]cargoPackage, len(m.Packages))
	for _, p := range m.Packages {
		packages[p.ID] = p
	}
	var candidate cargoPackage
	var bin, framework string
	for _, p := range m.Packages {
		if !eligible[p.ID] || !strings.HasPrefix(filepath.Clean(p.ManifestPath), filepath.Clean(m.WorkspaceRoot)+"/") {
			continue
		}
		var bins []cargoTarget
		for _, target := range p.Targets {
			if len(target.Kind) == 1 && target.Kind[0] == "bin" {
				bins = append(bins, target)
			}
		}
		if len(bins) == 0 {
			continue
		}
		resolved := ""
		for _, edge := range nodes[p.ID].Deps {
			dependency := packages[edge.Pkg]
			if dependency.Name != "laravel-rust" || dependency.Source != "registry+https://github.com/rust-lang/crates.io-index" {
				continue
			}
			for _, kind := range edge.Kinds {
				if kind.Kind == "" || kind.Kind == "normal" {
					resolved = dependency.Version
					break
				}
			}
		}
		if resolved == "" {
			continue
		}
		if candidate.ID != "" {
			return errors.New("ambiguous Laravel Rust workspace: select one Laravel application package using workspace.default-members")
		}
		bin = p.DefaultRun
		if bin == "" {
			if len(bins) == 1 {
				bin = bins[0].Name
			} else {
				for _, b := range bins {
					if b.SrcPath == filepath.Join(filepath.Dir(p.ManifestPath), "src", "main.rs") {
						bin = b.Name
						break
					}
				}
			}
		}
		if !targetName.MatchString(bin) || !targetName.MatchString(p.Name) {
			return errors.New("ambiguous or unsupported Cargo binary target: set package.default-run")
		}
		valid := false
		for _, b := range bins {
			valid = valid || b.Name == bin
		}
		if !valid {
			return errors.New("package.default-run must name a declared binary target")
		}
		candidate, framework = p, resolved
	}
	if candidate.ID == "" {
		return errors.New("no default Cargo application package depends on Laravel Rust from crates.io")
	}
	if err := checkMinimum(candidate.RustVersion, version); err != nil {
		return err
	}
	if !semver.IsValid("v" + framework) {
		return errors.New("invalid Laravel Rust dependency version")
	}
	dir, err := filepath.Rel(m.WorkspaceRoot, filepath.Dir(candidate.ManifestPath))
	if err != nil || !filepath.IsLocal(dir) || strings.ContainsAny(dir, "\r\n\t") {
		return errors.New("Cargo workspace application path is invalid")
	}
	_, err = fmt.Fprintf(output, "%s\n%s\n%s\n%s\n", candidate.Name, bin, framework, dir)
	return err
}

func DatabaseFeature(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	scheme, _, found := strings.Cut(value, ":")
	if found {
		switch strings.ToLower(scheme) {
		case "mysql":
			return "mysql", nil
		case "postgres", "postgresql":
			return "postgres", nil
		case "sqlite":
			return "sqlite", nil
		}
	}
	return "", errors.New("DATABASE_URL must use PostgreSQL, MySQL/MariaDB (mysql:), or SQLite")
}

type Capabilities struct {
	Version                                    string
	Serve, Maintenance, QueueWorker, Scheduler bool
}

// InspectRelease never runs repository code in the panel. The inventory is
// captured from the candidate executable by the build's unprivileged runner.
func InspectRelease(path string) (Capabilities, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return Capabilities{}, err
	}
	defer root.Close()
	app, err := root.OpenFile("app", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Capabilities{}, err
	}
	defer app.Close()
	info, err := app.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0100 == 0 {
		return Capabilities{}, errors.New("Laravel Rust candidate must be a regular executable")
	}
	// Only the fixed ELF header is needed. Do not parse repository-controlled
	// section tables or allocate sizes taken from an executable.
	header := make([]byte, 20)
	if _, err := io.ReadFull(app, header); err != nil || string(header[:4]) != elf.ELFMAG || header[4] != byte(elf.ELFCLASS64) || header[5] != byte(elf.ELFDATA2LSB) || header[19] != 0 {
		return Capabilities{}, errors.New("Laravel Rust candidate is not a native ELF executable")
	}
	if _, arch, err := HostTarget(); err != nil || (arch == "amd64" && header[18] != byte(elf.EM_X86_64)) || (arch == "arm64" && header[18] != byte(elf.EM_AARCH64)) {
		return Capabilities{}, errors.New("Laravel Rust candidate has the wrong host architecture")
	}
	record, err := readRegular(root, ".fluxo-framework", 1024)
	if err != nil || !semver.IsValid("v"+strings.TrimSpace(string(record))) {
		return Capabilities{}, errors.New("Laravel Rust candidate is missing a framework version")
	}
	data, err := readRegular(root, ".fluxo-commands", 64<<10)
	if err != nil {
		return Capabilities{}, errors.New("Laravel Rust candidate did not produce a console inventory")
	}
	commands := map[string]bool{}
	inCommands := false
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "Commands:" {
			inCommands = true
			continue
		}
		if inCommands && strings.HasPrefix(line, "  ") {
			if fields := strings.Fields(line); len(fields) > 0 {
				commands[fields[0]] = true
			}
		}
		if line != "" && !strings.HasPrefix(line, " ") {
			inCommands = false
		}
	}
	if !commands["serve"] || !commands["list"] {
		return Capabilities{}, errors.New("Laravel Rust candidate did not expose the expected serve and list commands")
	}
	return Capabilities{Version: strings.TrimSpace(string(record)), Serve: true,
		QueueWorker: commands["queue:work"], Scheduler: commands["schedule:run"]}, nil
}

func ArtifactDigest(path string) (string, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return "", err
	}
	defer root.Close()
	file, err := root.OpenFile("app", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 512<<20 {
		return "", errors.New("Rust binary must be a regular file no larger than 512 MiB")
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(file, (512<<20)+1))
	if err != nil || n != info.Size() {
		return "", errors.New("could not read the candidate Rust binary")
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func ValidateSelectedFeatures(input io.Reader, framework, driver string) error {
	scanner := bufio.NewScanner(io.LimitReader(input, 1<<20))
	for scanner.Scan() {
		name, features, found := strings.Cut(scanner.Text(), "|")
		if !found || name != "laravel-rust v"+framework {
			continue
		}
		if driver == "" {
			return nil
		}
		for _, feature := range strings.Split(features, ",") {
			if feature == "database-"+driver {
				return nil
			}
		}
		return fmt.Errorf("the selected Rust application needs Cargo feature database-%s for its DATABASE_URL", driver)
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return errors.New("the selected application has no native Laravel Rust runtime dependency")
}
