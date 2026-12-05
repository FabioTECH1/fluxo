package laravelgo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseConsoleInventoryUsesExactListedCommands(t *testing.T) {
	output := "Laravel for Go\n\nUsage: app [OPTIONS] <COMMAND>\n\nOptions:\n  --test  queue:work\n\nCommands:\n  down      Put the application into maintenance mode\n  up        Bring the application out of maintenance mode\n\n queue\n  queue:work-alike  queue:work\n\n schedule\n  schedule:run  Run the scheduled tasks\n"
	commands, err := parseCommandList(strings.NewReader(output))
	if err != nil {
		t.Fatal(err)
	}
	if !commands["down"] || !commands["up"] || !commands["schedule:run"] || commands["queue:work"] {
		t.Fatalf("unexpected detected commands: %v", commands)
	}
	if _, err := parseCommandList(strings.NewReader("Welcome to an unrelated app\nCommands:")); err == nil {
		t.Fatal("accepted unrelated console output")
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
