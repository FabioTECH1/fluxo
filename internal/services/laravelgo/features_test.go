package laravelgo

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompilerReadinessIsIndependentOfFrontendTools(t *testing.T) {
	status := ToolchainStatus{Enabled: true, GoVersion: "go1.27.4"}
	if err := status.compilerProblem(); err != nil {
		t.Fatal(err)
	}
	if status.problem() == nil {
		t.Fatal("full starter readiness lost its frontend check")
	}
	if err := ValidateFrontendTools(context.Background(), t.TempDir(), "/nonexistent"); err != nil {
		t.Fatalf("backend-only project needs frontend tools: %v", err)
	}
	status.GoVersion = "go1.26.3"
	if status.compilerProblem() == nil {
		t.Fatal("accepted an unsupported compiler")
	}
	status = ToolchainStatus{NodeVersion: "v24.11.0", NPMVersion: "11.6.1"}
	if err := status.frontendProblem(); err != nil {
		t.Fatal(err)
	}
	status.NPMVersion = "8.0.0"
	if status.frontendProblem() == nil {
		t.Fatal("accepted incompatible frontend tools")
	}
}

func TestParseConsoleInventoryUsesExactListedCommands(t *testing.T) {
	output := "Laravel for Go\n\nUsage: app [OPTIONS] <COMMAND>\n\nOptions:\n  --test  queue:work\n\nCommands:\n  down      Put the application into maintenance mode\n  up        Bring the application out of maintenance mode\n\n queue\n  queue:work-alike  queue:work\n\n schedule\n  schedule:run  Run the scheduled tasks\n"
	commands, err := parseCommandList(strings.NewReader(output))
	if err != nil {
		t.Fatal(err)
	}
	if !commands["down"] || !commands["up"] || !commands["schedule:run"] || commands["queue:work"] {
		t.Fatalf("unexpected detected commands: %v", commands)
	}
	for _, invalid := range []string{"Welcome to an unrelated app\nCommands:", "Laravel for Go\nCommands:"} {
		if _, err := parseCommandList(strings.NewReader(invalid)); err == nil {
			t.Fatalf("accepted invalid console inventory %q", invalid)
		}
	}
}

func TestToolchainPathsRejectWritableDirectoriesAndSymlinks(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0775); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(directory, "laravel-go-toolchain.json")
	if err := os.WriteFile(config, []byte(`{"go":"/usr/bin/env","node_bin":"/usr/bin"}`), 0644); err != nil {
		t.Fatal(err)
	}
	if actual := readToolchainConfig(config); actual.Compiler != "" {
		t.Fatalf("loaded Go configuration through writable directory: %+v", actual)
	}
	link := filepath.Join(directory, "tools")
	if err := os.Symlink("/usr/bin", link); err != nil {
		t.Fatal(err)
	}
	if protectedPath(link, true) || protectedPath("relative/bin", true) {
		t.Fatal("accepted an indirect tool directory")
	}
}

func TestStarterNodeCompatibility(t *testing.T) {
	for version, expected := range map[string]bool{
		"v22.17.9": false, "v22.18.0": true, "v23.12.0": false, "v24.10.9": false,
		"v24.11.0": true, "v25.0.0": false, "v26.0.0": true, "v24.11.0-rc.1": false,
	} {
		if actual := compatibleNode(version); actual != expected {
			t.Errorf("Node %s readiness is %t, want %t", version, actual, expected)
		}
	}
}
