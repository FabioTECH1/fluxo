package scheduler

import (
	"errors"
	"fmt"
	"testing"
)

func TestInstallerFailureCauseUsesTypedObservationsOnly(t *testing.T) {
	for code, want := range map[string]string{
		"waiting_for_legacy_jobs": "scheduler_wait", "backend_ambiguous": "scheduler_ambiguous", "backend_inactive": "scheduler_inactive", "backend_missing": "scheduler_missing", "waiting_for_loader_epoch": "scheduler_ack", "legacy_origin_unproven": "scheduler_history", "backend_identity_changed": "scheduler_backend", "unexpected": "",
	} {
		err := diagnostic(code, "PRIVATE_CANARY")
		if got := InstallerFailureCause(fmt.Errorf("wrapper: %w", err)); got != want {
			t.Errorf("%s: got %s, want %s", code, got, want)
		}
		if InstallerFailureCause(errors.New(err.Error())) != "" || InstallerFailureCause(errors.Join(err, errors.New("other"))) != "" {
			t.Fatal("ambiguous cause")
		}
	}
}

func TestInstallerReplacedSchedulerLibraryDoesNotReportPaths(t *testing.T) {
	err := &staleCronDaemonMapping{unit: "cron.service", path: "/PRIVATE_CANARY"}
	if InstallerFailureCause(fmt.Errorf("wrapper: %w", err)) != "scheduler_library" || InstallerFailureCause(errors.New(err.Error())) != "" {
		t.Fatal("expected only a typed replacement to be classified")
	}
}
