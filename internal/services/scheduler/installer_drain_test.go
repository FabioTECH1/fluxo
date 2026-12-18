package scheduler

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallerCronDrainRequiresTheTypedSingleObservation(t *testing.T) {
	busy := diagnostic("waiting_for_legacy_jobs", "observed extra cron threads")
	for _, tc := range []struct {
		name    string
		err     error
		pending bool
	}{
		{"observed", busy, true},
		{"wrapped-observation", fmt.Errorf("current provider: %w", busy), true},
		{"idle", nil, false},
		{"typed-nil", (*diagnosticError)(nil), false},
		{"same-text-is-not-proof", errors.New(busy.Error()), false},
		{"identity-changed", errors.New("Scheduler cron execution domain changed"), false},
		{"reload", diagnostic("waiting_for_reload", "receipt pending"), false},
		{"panel", diagnostic("panel_proof_required", "panel boundary missing"), false},
		{"mixed-failures", errors.Join(busy, errors.New("changed provider")), false},
		{"wrapped-mixed-failures", fmt.Errorf("admission: %w", errors.Join(busy, errors.New("changed provider"))), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := InstallerCronDrainPending(tc.err); got != tc.pending {
				t.Fatal("incorrect installer drain classification", got, tc.err)
			}
		})
	}
}

func TestInstallerCronieRestartWaitsForEarlierTasks(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "pids.current")
	group, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer group.Close()

	if err = os.WriteFile(count, []byte("2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err = waitAfterInstallerCronieRestart(ctx, group, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("occupied cron domain bypassed the admission deadline: %v", err)
	}

	if err = os.WriteFile(count, []byte("1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = waitAfterInstallerCronieRestart(context.Background(), group, nil); err != nil {
		t.Fatalf("the new daemon alone should allow verification: %v", err)
	}
}
