package deploy

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fluxo/internal/services/laravelrust"
)

func TestRustSchedulerRetainsTheAcceptedReleaseDuringFailedActivation(t *testing.T) {
	path := t.TempDir()
	managed := filepath.Join(path, ".fluxo-rust")
	earlier, newer := "20261206000000-1", "20261206000001-2"
	for _, id := range []string{earlier, newer} {
		root := filepath.Join(managed, "releases", id)
		if err := os.MkdirAll(filepath.Join(root, "public"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "app"), []byte("#!/bin/sh\nprintf '%s\\n' "+id+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	run := func(script, id, previous string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "/usr/bin/bash", "-c", script)
		cmd.Env = append(os.Environ(), "FLUXO_SITE_PATH="+path, "FLUXO_RELEASE_ID="+id, "FLUXO_RUST_PREVIOUS_RELEASE="+previous, "FLUXO_RUST_PREVIOUS_SCHEDULER="+previous)
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("activation fixture: %v %s", err, data)
		}
		return strings.TrimSpace(string(data))
	}
	run(laravelrust.ActivateRelease(), earlier, "")
	run(laravelrust.AcceptSchedulerRelease, earlier, "")
	run(laravelrust.ActivateRelease(), newer, "")
	if got := run(laravelrust.SchedulerCommand(path), "", ""); got != earlier {
		t.Fatalf("Scheduler used rejected candidate %s", got)
	}
	run(laravelrust.RestoreRelease(), newer, "releases/"+earlier)
	if got := run(laravelrust.SchedulerCommand(path), "", ""); got != earlier {
		t.Fatalf("Scheduler moved on recovery to %s", got)
	}
}

func TestRustCheckoutReceivesCancellationFromOuterDeployment(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	run := func(ctx context.Context, _ int, _ int64, _ string, _ string, _ string, _ map[string]string, _ LogBroadcaster) (string, error) {
		cancel()
		<-ctx.Done()
		return "", ctx.Err()
	}
	build := func(context.Context, int, int64, string, string, string, map[string]string, LogBroadcaster) (string, error) {
		t.Fatal("entered build after cancellation")
		return "", nil
	}
	_, err := buildLaravelRust(ctx, 1, 1, t.TempDir(), "", "", "", nil, run, build)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("checkout did not carry cancellation: %v", err)
	}
}

func TestRustDeploymentLogBoundsOutputRetainedOutsideBuildScope(t *testing.T) {
	writer := &broadcasterWriter{limit: 256 << 10, broadcaster: &noOpBroadcaster{}}
	chunk := []byte(strings.Repeat("a", 300<<10))
	for range 40 {
		if _, err := writer.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := writer.Write([]byte("end of output\n")); err != nil {
		t.Fatal(err)
	}
	if log := writer.FullLog(); len(log) > 257<<10 || !strings.HasPrefix(log, "[managed] Earlier output") || !strings.HasSuffix(log, "end of output\n") {
		t.Fatal("Rust log did not cap and disclose truncation")
	}
}
