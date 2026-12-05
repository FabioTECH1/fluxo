package laravelgo

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fluxo/internal/services/gotoolchain"
	"fluxo/internal/syscmd"
)

const ManagedCompiler = "/opt/fluxo/go-toolchain/go1.27.4/bin/go"
const ToolchainConfigPath = "/etc/fluxo/laravel-go-toolchain.json"

func Enabled() bool {
	if value, explicit := os.LookupEnv("FLUXO_EXPERIMENTAL_LARAVEL_GO"); explicit {
		return value == "1"
	}
	if buildTools().Enabled {
		return true
	}
	installed, err := gotoolchain.InstalledVersions()
	return err == nil && len(installed) > 0
}

// The installed panel must keep its qualified service environment. This
// root-owned file changes only how Laravel Go resolves its build tools.
type toolchainConfig struct {
	Compiler string `json:"go"`
	NodeBin  string `json:"node_bin"`
}

func protectedPath(path string, wantDirectory bool) bool {
	return gotoolchain.Protected(path, wantDirectory)
}

func readToolchainConfig(path string) toolchainConfig {
	if !protectedPath(path, false) {
		return toolchainConfig{}
	}
	file, err := os.Open(path)
	if err != nil {
		return toolchainConfig{}
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil || len(raw) > 4096 {
		return toolchainConfig{}
	}
	var configured toolchainConfig
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&configured); err != nil || decoder.Decode(new(any)) != io.EOF {
		return toolchainConfig{}
	}
	if (configured.Compiler != "" && !protectedPath(configured.Compiler, false)) ||
		(configured.NodeBin != "" && !protectedPath(configured.NodeBin, true)) {
		return toolchainConfig{}
	}
	return configured
}

type toolsSettings struct {
	Enabled  bool
	Compiler string
	Path     string
	Source   string
}

func buildTools() toolsSettings {
	tools := toolsSettings{Compiler: "go", Path: os.Getenv("PATH"), Source: "path"}
	if tools.Path == "" {
		tools.Path = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	if protectedPath(ManagedCompiler, false) && protectedPath("/opt/fluxo/go-toolchain/go1.27.4/.fluxo-archive-sha256", false) {
		tools.Compiler, tools.Source, tools.Enabled = ManagedCompiler, "configured", true
	}
	if gotoolchain.BootstrapSelected() {
		tools.Compiler, tools.Source, tools.Enabled = ManagedCompiler, "managed", true
	}
	configured := readToolchainConfig(ToolchainConfigPath)
	if configured.Compiler != "" {
		tools.Compiler, tools.Source, tools.Enabled = configured.Compiler, "configured", true
	}
	if configured.NodeBin != "" {
		tools.Path = configured.NodeBin + string(os.PathListSeparator) + tools.Path
	}
	if value, set := os.LookupEnv("FLUXO_EXPERIMENTAL_LARAVEL_GO"); set {
		tools.Enabled = value == "1"
		if path := os.Getenv("FLUXO_GO_COMPILER"); tools.Enabled && path != "" {
			tools.Compiler, tools.Source = path, "configured"
		}
	}
	return tools
}

type ToolchainStatus struct {
	Enabled        bool   `json:"enabled"`
	ToolchainReady bool   `json:"toolchain_ready"`
	CompilerReady  bool   `json:"compiler_ready"`
	FrontendReady  bool   `json:"frontend_ready"`
	GoVersion      string `json:"go_version"`
	NodeVersion    string `json:"node_version"`
	NPMVersion     string `json:"npm_version"`
	GoSource       string `json:"go_source"`
}

func inspectTools(ctx context.Context, tools toolsSettings) ToolchainStatus {
	status := ToolchainStatus{Enabled: tools.Enabled, GoSource: tools.Source}
	if !status.Enabled {
		return status
	}
	run := func(name string, args ...string) string {
		// Use the same PATH as deployment scripts and run only as the app user.
		return probeTool(ctx, tools.Path, name, args...)
	}
	if parts := strings.Fields(run(tools.Compiler, "version")); len(parts) >= 3 && parts[0] == "go" && parts[1] == "version" {
		status.GoVersion = parts[2]
	}
	status.NodeVersion = run("node", "--version")
	status.NPMVersion = run("npm", "--version")
	status.CompilerReady = status.Enabled && status.compilerProblem() == nil
	status.FrontendReady = status.frontendProblem() == nil
	status.ToolchainReady = status.Enabled && status.problem() == nil
	return status
}

func probeTool(ctx context.Context, searchPath, name string, args ...string) string {
	output, err := syscmd.RunApplicationProbeEnv(ctx, 5*time.Second, "fluxo", "/home/fluxo",
		[]string{"PATH=" + searchPath, "GOTOOLCHAIN=local", "GOENV=off"}, "/usr/bin/env", append([]string{"--", name}, args...)...)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(output)
}

func (s ToolchainStatus) problem() error {
	if err := s.compilerProblem(); err != nil {
		return err
	}
	return s.frontendProblem()
}

func (s ToolchainStatus) compilerProblem() error {
	goVersion := strings.TrimPrefix(s.GoVersion, "go1.27.")
	if _, err := strconv.ParseUint(goVersion, 10, 32); err != nil || !strings.HasPrefix(s.GoVersion, "go1.27.") {
		return errors.New("Laravel Go requires Go 1.27.x")
	}
	return nil
}

func (s ToolchainStatus) frontendProblem() error {
	if !compatibleNode(s.NodeVersion) {
		return errors.New("Laravel Go requires Node.js 22.18+, 24.11+, or 26+")
	}
	if major, _, ok := versionParts(s.NPMVersion); !ok || major < 9 {
		return errors.New("Laravel Go requires npm 9 or newer")
	}
	return nil
}

// Frontend tools are required only when the checked-out project declares a
// package.json. The compiler gate remains independent for backend-only apps.
func ValidateFrontendTools(ctx context.Context, sitePath, searchPath string) error {
	info, err := os.Stat(filepath.Join(sitePath, "package.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("could not read the project's package.json")
	}
	status := ToolchainStatus{
		NodeVersion: probeTool(ctx, searchPath, "node", "--version"),
		NPMVersion:  probeTool(ctx, searchPath, "npm", "--version"),
	}
	return status.frontendProblem()
}

func compatibleNode(version string) bool {
	major, minor, ok := versionParts(strings.TrimPrefix(version, "v"))
	return ok && (major == 22 && minor >= 18 || major == 24 && minor >= 11 || major >= 26)
}

func versionParts(version string) (major uint64, minor uint64, ok bool) {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return 0, 0, false
	}
	major, majorErr := strconv.ParseUint(parts[0], 10, 32)
	minor, minorErr := strconv.ParseUint(parts[1], 10, 32)
	_, patchErr := strconv.ParseUint(parts[2], 10, 32)
	return major, minor, majorErr == nil && minorErr == nil && patchErr == nil
}
