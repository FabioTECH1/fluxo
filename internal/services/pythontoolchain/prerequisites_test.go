package pythontoolchain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPythonPrerequisiteQueryReadsRealPackageInventory(t *testing.T) {
	if _, err := os.Stat("/usr/bin/dpkg-query"); err != nil {
		t.Skip("read-only dpkg fixture requires a Debian-family host")
	}
	output, err := inspectPrerequisites(t.Context())
	if err != nil || !strings.Contains(output, "\t") || !strings.Contains(output, "\n") {
		t.Fatalf("package query did not return physical tab/newline separators: %v", err)
	}
}

func installedPrerequisites(except ...string) string {
	var result strings.Builder
	for _, name := range prerequisitePackages {
		missing := false
		for _, skip := range except {
			missing = missing || name == skip
		}
		if !missing {
			result.WriteString(name + ":amd64\tii \n")
		}
	}
	return result.String()
}

func TestPythonPrerequisitesAlreadyInstalledSkipAPT(t *testing.T) {
	reads := 0
	err := ensurePrerequisites(t.Context(), func(context.Context) (string, error) {
		reads++
		return installedPrerequisites(), nil
	}, func(context.Context, time.Duration, ...string) (string, error) {
		t.Fatal("ready prerequisites must not refresh or install packages")
		return "", nil
	})
	if err != nil || reads != 1 {
		t.Fatalf("existing support: reads=%d, err=%v", reads, err)
	}
}

func TestPythonPrerequisitesInstallOnlyMissingComponents(t *testing.T) {
	reads := 0
	var calls [][]string
	err := ensurePrerequisites(t.Context(), func(context.Context) (string, error) {
		reads++
		return installedPrerequisites("python3-venv"), nil
	}, func(_ context.Context, budget time.Duration, args ...string) (string, error) {
		calls = append(calls, append([]string(nil), args...))
		if (len(calls) == 1 && budget != 5*time.Minute) || (len(calls) == 2 && budget != 10*time.Minute) {
			t.Fatal("native command budget changed")
		}
		return "", nil
	})
	want := [][]string{{"update"}, {"install", "-y", "--no-install-recommends", "--no-upgrade", "python3-venv"}}
	if err != nil || reads != 2 || !reflect.DeepEqual(calls, want) {
		t.Fatalf("missing venv: reads=%d calls=%v err=%v", reads, calls, err)
	}
	output := installedPrerequisites("python3-dev") + "python3-dev\tiU \npython3\trc \n"
	if got := missingPrerequisites(output); !reflect.DeepEqual(got, []string{"python3-dev"}) {
		t.Fatalf("partial package treated as installed: %v", got)
	}
}

func TestPythonPrerequisitesRecheckAfterRefreshAndRefuseReadFailures(t *testing.T) {
	for _, scenario := range []string{"installed during refresh", "empty inventory", "first read fails", "second read fails", "refresh fails", "install fails", "cancelled during refresh"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reads, calls := 0, 0
			failure := errors.New("fixture unavailable")
			err := ensurePrerequisites(ctx, func(context.Context) (string, error) {
				reads++
				if scenario == "empty inventory" {
					return "", nil
				}
				if scenario == "first read fails" || (scenario == "second read fails" && reads == 2) {
					return "", failure
				}
				if scenario == "installed during refresh" && reads == 2 {
					return installedPrerequisites(), nil
				}
				return installedPrerequisites("python3-venv"), nil
			}, func(_ context.Context, _ time.Duration, args ...string) (string, error) {
				calls++
				if (scenario == "refresh fails" && args[0] == "update") || (scenario == "install fails" && args[0] == "install") {
					return "", failure
				}
				if scenario == "cancelled during refresh" {
					cancel()
				}
				return "", nil
			})
			wantCalls := 1
			if scenario == "first read fails" || scenario == "empty inventory" {
				wantCalls = 0
			} else if scenario == "install fails" {
				wantCalls = 2
			}
			if calls != wantCalls || (err == nil) != (scenario == "installed during refresh") {
				t.Fatalf("reads=%d calls=%d err=%v", reads, calls, err)
			}
		})
	}
}

func TestPythonSupportPreservesExternallyInstalledUV(t *testing.T) {
	for _, valid := range []bool{true, false} {
		t.Run(map[bool]string{true: "usable", false: "unusable"}[valid], func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "uv")
			output := "uv 0.12.9"
			if !valid {
				output = "unrecognized output"
			}
			data := []byte("#!/bin/sh\nprintf '%s\\n' '" + output + "'\n")
			if err := os.WriteFile(path, data, 0755); err != nil {
				t.Fatal(err)
			}
			before, _ := os.Stat(path)
			t.Setenv("PATH", dir)
			err := ensureUV(t.Context())
			if (err == nil) != valid {
				t.Fatalf("external uv: %v", err)
			}
			after, statErr := os.Stat(path)
			preserved, readErr := os.ReadFile(path)
			if statErr != nil || readErr != nil || !os.SameFile(before, after) || string(preserved) != string(data) {
				t.Fatal("external uv was replaced")
			}
		})
	}
}
