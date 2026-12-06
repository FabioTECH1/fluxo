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
	"time"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/mod/semver"
)

var exactVersion = regexp.MustCompile(`^1\.(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})$`)
var minimumVersion = regexp.MustCompile(`^1\.(0|[1-9][0-9]{0,4})(\.(0|[1-9][0-9]{0,4}))?$`)
var targetName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,127}$`)

const BuildTimeout = 50 * time.Minute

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
	Name             string
	Kind             []string
	SrcPath          string   `json:"src_path"`
	RequiredFeatures []string `json:"required-features"`
}
type cargoPackage struct {
	ID, Name, Version, Source string
	ManifestPath              string `json:"manifest_path"`
	DefaultRun                string `json:"default_run"`
	RustVersion               string `json:"rust_version"`
	Targets                   []cargoTarget
	Dependencies              []cargoManifestDependency
}
type cargoManifestDependency struct{ Name, Rename, Kind, Target string }
type cargoDependency struct {
	Name  string
	Pkg   string
	Kinds []cargoDependencyKind `json:"dep_kinds"`
}
type cargoDependencyKind struct{ Kind, Target string }
type cargoNode struct {
	ID       string
	Deps     []cargoDependency
	Features []string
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
	return writeBuildPlan(m, output, version, nil, checkout...)
}

func writeBuildPlan(m cargoMetadata, output io.Writer, version string, active func(string) (cargoFeatureTree, error), checkout ...string) error {
	nodes := make(map[string]cargoNode, len(m.Resolve.Nodes))
	for _, node := range m.Resolve.Nodes {
		nodes[node.ID] = node
	}
	packages := make(map[string]cargoPackage, len(m.Packages))
	for _, p := range m.Packages {
		packages[p.ID] = p
	}
	var graphErr error
	trees := make(map[string]cargoFeatureTree)
	candidate, bin, framework, err := selectCargoApplication(m, version, func(p cargoPackage) string {
		if graphErr != nil {
			return ""
		}
		for _, edge := range nodes[p.ID].Deps {
			dependency := packages[edge.Pkg]
			if !frameworkDependency(dependency.Name, dependency.Source) {
				continue
			}
			if !edge.normal() {
				continue
			}
			if active == nil {
				return dependency.Version
			}
			tree, loaded := trees[p.ID]
			if !loaded {
				tree, graphErr = active(p.Name)
				if graphErr != nil {
					return ""
				}
				trees[p.ID] = tree
			}
			// A tree display name cannot attest two different package IDs.
			if !uniqueCargoDisplay(dependency, nodes[p.ID], packages) {
				graphErr = errors.New("ambiguous Cargo framework package identity")
				return ""
			}
			if features, present := tree.direct[dependency.display()]; present {
				if features == nil {
					graphErr = errors.New("ambiguous native Cargo framework dependency")
					return ""
				}
				return dependency.Version
			}
		}
		return ""
	})
	if graphErr != nil {
		return graphErr
	}
	if err != nil {
		return err
	}
	for _, target := range candidate.Targets {
		if !target.binary() || target.Name != bin || len(target.RequiredFeatures) == 0 {
			continue
		}
		tree := trees[candidate.ID]
		if active == nil {
			tree = cargoFeatureTree{root: nodes[candidate.ID].Features, direct: make(map[string][]string)}
			for _, edge := range nodes[candidate.ID].Deps {
				if edge.normal() {
					tree.direct[packages[edge.Pkg].display()] = nodes[edge.Pkg].Features
				}
			}
		}
		if err := requireCargoBinFeatures(candidate, nodes[candidate.ID], packages, tree, target.RequiredFeatures); err != nil {
			return err
		}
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
			if target.binary() {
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
	return inspectOfflineSelection(path, version, target, filepath.Join(binDir, "cargo"), filepath.Join(binDir, "rustc"))
}

func inspectOfflineSelection(path, version, target, cargo, rustc string) (string, error) {
	env := []string{"HOME=/home/fluxo", "PATH=" + filepath.Dir(cargo) + ":/usr/bin:/bin", "RUSTC=" + rustc,
		"CARGO_HOME=" + filepath.Join(path, ReleaseDirectory, "cargo"),
		"RUSTC_WRAPPER=", "RUSTC_WORKSPACE_WRAPPER=", "CARGO_NET_OFFLINE=true"}
	var plan strings.Builder
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := resolvedBuildPlan(ctx, path, version, target, cargo, env, true, &plan); err != nil {
		return "", fmt.Errorf("could not resolve the selected Cargo workspace from its locked offline cache: %w", err)
	}
	lines := strings.Split(strings.TrimSuffix(plan.String(), "\n"), "\n")
	return lines[4], nil
}

// ManagedBuildPlan uses the same selected native Cargo graph as offline
// compiler review. Its caller is the unprivileged deployment helper.
func ManagedBuildPlan(path, version string, output io.Writer) error {
	if os.Geteuid() == 0 || !ValidVersion(version) {
		return errors.New("invalid Rust workspace inspection")
	}
	target, _, err := HostTarget()
	if err != nil {
		return err
	}
	bin := CompilerBin(version)
	env := append(os.Environ(), "RUSTC="+filepath.Join(bin, "rustc"), "RUSTC_WRAPPER=", "RUSTC_WORKSPACE_WRAPPER=")
	// The protected deployment scope already owns the build deadline and
	// process tree. This local bound also applies to direct helper calls.
	ctx, cancel := context.WithTimeout(context.Background(), BuildTimeout)
	defer cancel()
	return resolvedBuildPlan(ctx, path, version, target, filepath.Join(bin, "cargo"), env, false, output)
}

func resolvedBuildPlan(ctx context.Context, path, version, target, cargo string, env []string, offline bool, output io.Writer) error {
	run := func(read func(io.Reader) error, args ...string) error {
		args = append(args, "--locked", "--quiet")
		if offline {
			args = append(args, "--offline")
		}
		cmd := exec.CommandContext(ctx, cargo, args...)
		cmd.Dir, cmd.Env, cmd.WaitDelay = path, env, time.Second
		out, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		defer out.Close()
		if err := cmd.Start(); err != nil {
			return err
		}
		stop := context.AfterFunc(ctx, func() { out.Close() })
		defer stop()
		parseErr := read(out)
		out.Close()
		return errors.Join(parseErr, cmd.Wait())
	}
	var m cargoMetadata
	if err := run(func(input io.Reader) error {
		var err error
		m, err = readCargoMetadata(input)
		return err
	}, "metadata", "--format-version", "1", "--filter-platform", target); err != nil {
		return err
	}
	return writeBuildPlan(m, output, version, func(name string) (cargoFeatureTree, error) {
		if !targetName.MatchString(name) {
			return cargoFeatureTree{}, errors.New("unsupported Cargo application package name")
		}
		var tree cargoFeatureTree
		err := run(func(input io.Reader) error {
			var err error
			tree, err = readCargoFeatureTree(input, name)
			return err
		}, "tree", "--target", target, "--package", name, "--edges", "normal", "--depth", "1", "--prefix", "depth", "--format", "{p}|{f}")
		return tree, err
	}, path)
}

func (t cargoTarget) binary() bool     { return len(t.Kind) == 1 && t.Kind[0] == "bin" }
func (p cargoPackage) display() string { return p.Name + " v" + p.Version }

func (d cargoDependency) normal() bool {
	return slices.ContainsFunc(d.Kinds, func(k cargoDependencyKind) bool { return k.Kind == "" || k.Kind == "normal" })
}

func uniqueCargoDisplay(p cargoPackage, root cargoNode, packages map[string]cargoPackage) bool {
	for _, edge := range root.Deps {
		if other := packages[edge.Pkg]; other.ID != p.ID && other.display() == p.display() {
			return false
		}
	}
	return true
}

type cargoFeatureTree struct {
	root   []string
	direct map[string][]string
}

func readCargoFeatureTree(input io.Reader, name string) (cargoFeatureTree, error) {
	const limit = 1 << 20
	bounded := &io.LimitedReader{R: input, N: limit + 1}
	scanner := bufio.NewScanner(bounded)
	tree := cargoFeatureTree{direct: make(map[string][]string)}
	if !scanner.Scan() {
		return tree, errors.Join(errors.New("could not identify the selected Cargo package features"), scanner.Err())
	}
	root, features, ok := strings.Cut(scanner.Text(), "|")
	if !ok || !strings.HasPrefix(root, "0"+name+" v") {
		return tree, errors.New("could not identify the selected Cargo package features")
	}
	tree.root = strings.Split(features, ",")
	for scanner.Scan() {
		entry, features, ok := strings.Cut(scanner.Text(), "|")
		if !ok || !strings.HasPrefix(entry, "1") {
			return tree, errors.New("invalid selected Cargo dependency tree")
		}
		display, _, _ := strings.Cut(entry[1:], " (")
		enabled := strings.Split(strings.TrimSuffix(features, " (*)"), ",")
		if previous, exists := tree.direct[display]; exists && !slices.Equal(previous, enabled) {
			// Keep unrelated duplicate display labels from making a valid
			// binary ineligible. An ambiguous match grants no feature proof.
			tree.direct[display] = nil
			continue
		}
		tree.direct[display] = enabled
	}
	if bounded.N == 0 {
		return tree, errors.New("Cargo dependency tree exceeded its read limit")
	}
	return tree, scanner.Err()
}

func requireCargoBinFeatures(candidate cargoPackage, node cargoNode, packages map[string]cargoPackage, tree cargoFeatureTree, required []string) error {
	for _, feature := range required {
		alias, dependencyFeature, qualified := strings.Cut(feature, "/")
		if !qualified && slices.Contains(tree.root, feature) {
			continue
		}
		if qualified && selectedDependencyFeature(candidate, node, packages, tree, alias, dependencyFeature) {
			continue
		}
		return fmt.Errorf("the selected Cargo binary requires inactive feature %s", feature)
	}
	return nil
}

func selectedDependencyFeature(candidate cargoPackage, node cargoNode, packages map[string]cargoPackage, tree cargoFeatureTree, alias, feature string) bool {
	for _, declared := range candidate.Dependencies {
		if declared.Kind != "" && declared.Kind != "normal" {
			continue
		}
		if declared.Rename != alias && (declared.Rename != "" || declared.Name != alias) {
			continue
		}
		for _, edge := range node.Deps {
			dep := packages[edge.Pkg]
			normalTarget := slices.ContainsFunc(edge.Kinds, func(k cargoDependencyKind) bool {
				return (k.Kind == "" || k.Kind == "normal") && k.Target == declared.Target
			})
			if dep.Name != declared.Name || !normalTarget || !uniqueCargoDisplay(dep, node, packages) {
				continue
			}
			if declared.Rename != "" && edge.Name != strings.ReplaceAll(alias, "-", "_") {
				continue
			}
			// For an unrenamed dependency Cargo can report a custom library
			// crate name rather than the package's manifest name.
			if declared.Rename == "" && !cargoUsesUnrenamedEdge(dep, edge.Name) {
				continue
			}
			if slices.Contains(tree.direct[dep.display()], feature) {
				return true
			}
		}
	}
	return false
}

func cargoUsesUnrenamedEdge(dep cargoPackage, edge string) bool {
	if edge == strings.ReplaceAll(dep.Name, "-", "_") {
		return true
	}
	return slices.ContainsFunc(dep.Targets, func(target cargoTarget) bool {
		return target.Name == edge && slices.ContainsFunc(target.Kind, func(kind string) bool {
			switch kind {
			case "lib", "rlib", "dylib", "cdylib", "staticlib", "proc-macro":
				return true
			}
			return false
		})
	})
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
	found, err := selectedFramework(input, framework, driver)
	if err != nil {
		return err
	}
	if !found {
		return errors.New("the selected application has no native Laravel Rust runtime dependency")
	}
	return nil
}

func selectedFramework(input io.Reader, framework, driver string) (bool, error) {
	const limit = 1 << 20
	bounded := &io.LimitedReader{R: input, N: limit + 1}
	scanner := bufio.NewScanner(bounded)
	var found, driverFound bool
	for scanner.Scan() {
		name, features, ok := strings.Cut(scanner.Text(), "|")
		if !ok || !strings.HasPrefix(name, "1") {
			continue
		}
		display, _, _ := strings.Cut(name[1:], " (")
		if display != "laravel-rust v"+framework {
			continue
		}
		found = true
		for _, feature := range strings.Split(features, ",") {
			if feature == "database-"+driver {
				driverFound = true
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return false, err
	}
	if bounded.N == 0 {
		return false, errors.New("Cargo dependency tree exceeded its read limit")
	}
	if found && driver != "" && !driverFound {
		return false, fmt.Errorf("the selected Rust application needs Cargo feature database-%s for its DATABASE_URL", driver)
	}
	return found, nil
}
