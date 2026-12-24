package hostsystem

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	installer "fluxo"
)

func TestPanelReportHandoffContract(t *testing.T) {
	if !workerReports([]byte(installer.Script)) || !strings.Contains(installer.Script, installer.Reporter) {
		t.Fatal("the worker and installer must share the same reporting contract")
	}
	for _, script := range []string{"\n# Fluxo panel update protocol: 1\n", "\n# Fluxo panel reporting protocol: 11\n"} {
		if workerReports([]byte(script)) {
			t.Fatal("legacy or unknown installer must retain reporting ownership")
		}
	}
}

func TestPanelReportUsesOnlyInstallerFields(t *testing.T) {
	p := PanelUpdate{ID: "private-ticket", Phase: "private-phase", Started: time.Now(), From: "0.4.72", Target: "0.4.73"}
	for _, r := range []panelReport{panelStep("release", "release_provenance"), {stage: "complete", step: "finalize", cause: "unknown"}} {
		data := r.input(p)
		if strings.Contains(data, "private") || strings.Contains(data, "dashboard") || strings.Contains(data, "panel-update") {
			t.Fatalf("worker metadata in report: %s", data)
		}
		var input []json.RawMessage
		var args []string
		if json.Unmarshal([]byte(data), &input) != nil || len(input) != 2 || json.Unmarshal(input[0], &args) != nil || len(args) != 13 {
			t.Fatalf("unexpected reporting arguments %s", data)
		}
		if args[0] != "existing" || args[1] != "upgrade" || args[3] != p.From || args[4] != p.Target ||
			r.exit == 0 && (args[2] != "success" || args[5] != p.Target || args[7] != "" || args[8] != "0") ||
			r.exit != 0 && (args[2] != "failed" || args[5] != "" || args[8] == "0") {
			t.Fatalf("unexpected result %v", args)
		}
	}
}

func TestPanelFailureHandoffIsOptionalAndPrivate(t *testing.T) {
	h := &Host{Root: t.TempDir()}
	if err := os.Chmod(h.Root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"absent", "symlink", "oversize", "valid"} {
		filename := h.path("/" + kind + ".failure")
		want := ""
		var err error
		switch kind {
		case "symlink":
			err = os.Symlink("/etc/passwd", filename)
		case "oversize":
			err = os.WriteFile(filename, []byte(strings.Repeat("x", 193)), 0600)
		case "valid":
			want = "release|installer_failed|release_download|http_error|22|503\n"
			err = os.WriteFile(filename, []byte(want), 0600)
		}
		if err != nil {
			t.Fatal(err)
		}
		r := panelStep("release", "release_download")
		r.commandFailure(h, "/"+kind, context.DeadlineExceeded)
		if r.detail != want || r.cause != "timeout" || r.exit == 0 {
			t.Fatal(kind, r)
		}
	}
}

func TestPanelRetryWaitsForUnitName(t *testing.T) {
	states := []string{"active", "deactivating", "inactive"}
	h := &Host{Run: func(ctx context.Context, cmd string, args ...string) (string, error) {
		if cmd != "/usr/bin/systemctl" || args[0] != "show" || args[1] != panelUnit {
			t.Fatal(cmd, args)
		}
		state := states[0]
		states = states[1:]
		return state, nil
	}}
	h.wait = func(context.Context, time.Duration) error { return nil }
	if err := h.waitPanelExit(context.Background()); err != nil || len(states) > 0 {
		t.Fatal(err, states)
	}
	states = []string{"active"}
	h.wait = func(context.Context, time.Duration) error { return context.DeadlineExceeded }
	if err := h.waitPanelExit(context.Background()); err == nil {
		t.Fatal("reused an occupied unit")
	}
}
