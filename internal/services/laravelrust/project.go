package laravelrust

import (
	"bufio"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"text/scanner"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/mod/semver"
)

var exactVersion = regexp.MustCompile(`^1\.(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})$`)
var minimumVersion = regexp.MustCompile(`^1\.(0|[1-9][0-9]{0,4})(\.(0|[1-9][0-9]{0,4}))?$`)
var targetName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,127}$`)

func ValidVersion(v string) bool { return exactVersion.MatchString(v) }

func CheckToolchainChannel(path, version string) error {
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	return checkToolchainChannel(root, version)
}

func checkToolchainChannel(root *os.Root, version string) error {
	data, err := readRegular(root, "rust-toolchain.toml", 64<<10)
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
	Dependencies              []cargoDeclaration
}
type cargoDeclaration struct{ Name, Source, Kind, Target string }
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
func BuildPlan(input io.Reader, output io.Writer, version string, checkout ...string) error {
	m, err := readCargoMetadata(input)
	if err != nil {
		return err
	}
	nodes := make(map[string]cargoNode, len(m.Resolve.Nodes))
	for _, node := range m.Resolve.Nodes {
		nodes[node.ID] = node
	}
	packages := make(map[string]cargoPackage, len(m.Packages))
	for _, p := range m.Packages {
		packages[p.ID] = p
	}
	candidate, bin, framework, err := selectCargoApplication(m, version, func(p cargoPackage) string {
		for _, edge := range nodes[p.ID].Deps {
			dependency := packages[edge.Pkg]
			if !frameworkDependency(dependency.Name, dependency.Source) {
				continue
			}
			for _, kind := range edge.Kinds {
				if kind.Kind == "" || kind.Kind == "normal" {
					return dependency.Version
				}
			}
		}
		return ""
	})
	if err != nil {
		return err
	}
	if !semver.IsValid("v" + framework) {
		return errors.New("invalid Laravel Rust dependency version")
	}
	dir, err := filepath.Rel(m.WorkspaceRoot, filepath.Dir(candidate.ManifestPath))
	if err != nil || !filepath.IsLocal(dir) || strings.ContainsAny(dir, "\r\n\t") {
		return errors.New("Cargo workspace application path is invalid")
	}
	if _, err = fmt.Fprintf(output, "%s\n%s\n%s\n%s\n", candidate.Name, bin, framework, dir); err != nil || len(checkout) == 0 {
		return err
	}
	digest, err := workspaceDigest(checkout[0], m, candidate, bin)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, digest)
	return err
}

func readCargoMetadata(input io.Reader) (cargoMetadata, error) {
	const limit = 24 << 20
	var m cargoMetadata
	body, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err != nil || len(body) > limit {
		return m, errors.New("Cargo metadata exceeded its read limit")
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return m, errors.New("could not read Cargo workspace metadata")
	}
	return m, nil
}

func frameworkDependency(name, source string) bool {
	return name == "laravel-rust" && source == "registry+https://github.com/rust-lang/crates.io-index"
}

func selectCargoApplication(m cargoMetadata, version string, dependency func(cargoPackage) string) (candidate cargoPackage, bin, framework string, err error) {
	eligible := map[string]bool{}
	for _, id := range m.WorkspaceDefaultMembers {
		eligible[id] = true
	}
	if len(eligible) == 0 && m.Resolve.Root != "" {
		eligible[m.Resolve.Root] = true
	}
	for _, p := range m.Packages {
		if !eligible[p.ID] || !strings.HasPrefix(filepath.Clean(p.ManifestPath), filepath.Clean(m.WorkspaceRoot)+"/") {
			continue
		}
		resolved := dependency(p)
		if resolved == "" {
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
		if candidate.ID != "" {
			return candidate, "", "", errors.New("ambiguous Laravel Rust workspace: select one Laravel application package using workspace.default-members")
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
			return candidate, "", "", errors.New("ambiguous or unsupported Cargo binary target: set package.default-run")
		}
		valid := false
		for _, b := range bins {
			valid = valid || b.Name == bin
		}
		if !valid {
			return candidate, "", "", errors.New("package.default-run must name a declared binary target")
		}
		candidate, framework = p, resolved
	}
	if candidate.ID == "" {
		return candidate, "", "", errors.New("no default Cargo application package depends on Laravel Rust from crates.io")
	}
	return candidate, bin, framework, checkMinimum(candidate.RustVersion, version)
}

// OfflineSelection is called only by the unprivileged inspection helper.
func OfflineSelection(path, version string) (string, error) {
	if os.Geteuid() == 0 || !ValidVersion(version) {
		return "", errors.New("invalid Rust workspace inspection")
	}
	if err := CheckToolchainChannel(path, version); err != nil {
		return "", err
	}
	target, _, err := HostTarget()
	if err != nil {
		return "", err
	}
	binDir := CompilerBin(version)
	rustc := filepath.Join(binDir, "rustc")
	cfg := exec.Command(rustc, "--print=cfg", "--target", target)
	cfg.Env = []string{"PATH=" + binDir + ":/usr/bin:/bin"}
	cfgData, err := cfg.Output()
	if err != nil || len(cfgData) > 64<<10 {
		return "", errors.New("could not read Rust native target settings")
	}
	flags := make(map[string]bool)
	for _, flag := range strings.Fields(string(cfgData)) {
		if flag == "unix" || strings.HasPrefix(flag, "target_") {
			flags[flag] = true
		}
	}
	cmd := exec.Command(filepath.Join(binDir, "cargo"), "metadata", "--offline", "--locked", "--no-deps", "--format-version", "1")
	cmd.Dir = path
	cmd.Env = []string{"HOME=/home/fluxo", "PATH=" + binDir + ":/usr/bin:/bin", "RUSTC=" + rustc,
		"RUSTC_WRAPPER=", "RUSTC_WORKSPACE_WRAPPER=", "CARGO_NET_OFFLINE=true"}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	m, parseErr := readCargoMetadata(out)
	out.Close()
	if err := errors.Join(parseErr, cmd.Wait()); err != nil {
		return "", fmt.Errorf("could not read the selected Cargo workspace offline: %w", err)
	}
	return offlineSelectionDigest(path, version, target, flags, m)
}

func offlineSelectionDigest(path, version, target string, flags map[string]bool, m cargoMetadata) (string, error) {
	var conditionError error
	member, bin, _, err := selectCargoApplication(m, version, func(p cargoPackage) string {
		for _, dep := range p.Dependencies {
			if dep.Kind != "" && dep.Kind != "normal" || !frameworkDependency(dep.Name, dep.Source) {
				continue
			}
			applies, err := cargoTargetApplies(dep.Target, target, flags)
			if err != nil {
				conditionError = err
				return ""
			}
			if applies {
				return dep.Name
			}
		}
		return ""
	})
	if conditionError != nil {
		return "", conditionError
	}
	if err != nil {
		return "", err
	}
	return workspaceDigest(path, m, member, bin)
}

func cargoTargetApplies(condition, target string, flags map[string]bool) (bool, error) {
	if !strings.HasPrefix(condition, "cfg(") {
		return condition == "" || condition == target, nil
	}
	if len(condition) > 4096 || !strings.HasSuffix(condition, ")") {
		return false, errors.New("invalid Cargo native target condition")
	}
	var parser scanner.Scanner
	parser.Init(strings.NewReader(condition[4 : len(condition)-1]))
	parser.Mode = scanner.ScanIdents | scanner.ScanStrings
	token := parser.Scan()
	advance := func() { token = parser.Scan() }
	invalid := errors.New("invalid Cargo native target condition")
	var expression func(int) (bool, error)
	expression = func(depth int) (bool, error) {
		if depth > 16 || token != scanner.Ident {
			return false, invalid
		}
		name := parser.TokenText()
		advance()
		switch token {
		case '=':
			advance()
			if token != scanner.String {
				return false, invalid
			}
			value := flags[name+"="+parser.TokenText()]
			advance()
			return value, nil
		case '(':
			if name != "all" && name != "any" && name != "not" {
				return false, invalid
			}
			advance()
			result := name == "all"
			count := 0
			for token != ')' {
				value, err := expression(depth + 1)
				if err != nil {
					return false, err
				}
				count++
				switch name {
				case "all":
					result = result && value
				case "any":
					result = result || value
				case "not":
					result = !value
				}
				if token != ',' {
					break
				}
				advance()
			}
			if token != ')' || name == "not" && count != 1 {
				return false, invalid
			}
			advance()
			return result, nil
		default:
			return flags[name], nil
		}
	}
	result, err := expression(0)
	if token != scanner.EOF || parser.ErrorCount != 0 {
		return false, invalid
	}
	return result, err
}

func workspaceDigest(path string, m cargoMetadata, member cargoPackage, bin string) (string, error) {
	if filepath.Clean(path) != filepath.Clean(m.WorkspaceRoot) {
		return "", errors.New("Cargo workspace must be rooted in the site checkout")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return "", err
	}
	defer root.Close()
	names := []string{"Cargo.toml", "Cargo.lock", "rust-toolchain", "rust-toolchain.toml", ".cargo/config", ".cargo/config.toml"}
	for _, item := range m.Packages {
		if item.Source != "" {
			continue
		}
		name, err := filepath.Rel(path, item.ManifestPath)
		if err != nil || !filepath.IsLocal(name) {
			return "", errors.New("Cargo project manifests must be inside the site checkout")
		}
		names = append(names, name)
	}
	if len(names) > 1024 {
		return "", errors.New("too many Cargo workspace manifests")
	}
	slices.Sort(names)
	hash := sha256.New()
	fmt.Fprintf(hash, "%q %q %q %q\n", member.Name, member.ManifestPath, bin, member.RustVersion)
	for _, name := range slices.Compact(names) {
		data, err := readRegular(root, name, 4<<20)
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(hash, "%q absent\n", name)
			continue
		}
		if err != nil {
			return "", err
		}
		fmt.Fprintf(hash, "%q %x\n", name, sha256.Sum256(data))
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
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

func ArtifactDigest(ctx context.Context, path string) (string, error) {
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
	n, err := io.Copy(hash, cancelReader{ctx, io.LimitReader(file, info.Size()+1)})
	if err != nil {
		return "", fmt.Errorf("could not read the candidate Rust binary: %w", err)
	}
	if n != info.Size() {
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
