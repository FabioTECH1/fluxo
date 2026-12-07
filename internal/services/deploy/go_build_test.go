package deploy

import (
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestGoBuildBudgetReservesMemoryForHostedProcesses(t *testing.T) {
	for _, tc := range []struct {
		available int64
		want      int64
	}{
		{1151 * mib, 0},
		{1152 * mib, 640 * mib},
		{1462*mib + 4096, 950 * mib},
		{6144 * mib, 1536 * mib},
	} {
		budget, err := newGoBuildBudget(tc.available)
		if budget.maxBytes != tc.want || (err != nil) != (tc.want == 0) {
			t.Errorf("with %d MiB available got budget %d, error %v", tc.available/mib, budget.maxBytes, err)
		}
	}
}

func TestGoBuildScopeRequiresLimitsBeforeUnprivilegedScript(t *testing.T) {
	cmd := (goBuildBudget{maxBytes: 900 * mib}).command("/tmp/fluxo-stage", &syscall.Credential{Uid: 1002, Gid: 1003})
	for _, want := range []string{"--scope", "--unit=fluxo-go-build.scope", "--property=MemoryMax=943718400",
		"--property=RuntimeMaxSec=15min", "--property=MemorySwapMax=0", "--property=OOMPolicy=kill", "--property=BindsTo=fluxo.service"} {
		if !slices.Contains(cmd.Args, want) {
			t.Errorf("scope lacks %s", want)
		}
	}
	end := []string{"/usr/bin/setpriv", "--reuid=1002", "--regid=1003", "--init-groups", "--no-new-privs", "--",
		"/bin/sh", "-c", verifyGoBuildScope, "fluxo-go-build", goBuildControlGroup, "943718400", "/tmp/fluxo-stage"}
	if !reflect.DeepEqual(cmd.Args[len(cmd.Args)-len(end):], end) {
		t.Errorf("unexpected supervisor command %q", cmd.Args)
	}
}

func TestGoBuildEnvironmentSetsDefaultV8TargetAndPreservesExplicitOptions(t *testing.T) {
	plain := goBuildEnvironment([]string{"HOME=/home/fluxo"})
	if !slices.Equal(plain, []string{"HOME=/home/fluxo", "GOMEMLIMIT=512MiB", "NODE_OPTIONS=--max-old-space-size=384"}) {
		t.Fatalf("unexpected default Go build environment %q", plain)
	}
	explicit := goBuildEnvironment([]string{"NODE_OPTIONS=--max-old-space-size=256"})
	if !slices.Equal(explicit, []string{"NODE_OPTIONS=--max-old-space-size=256", "GOMEMLIMIT=512MiB"}) {
		t.Fatalf("changed explicitly supplied Node options: %q", explicit)
	}
}

func TestRustBuildCalibrationUsesSharedScopeAndVerifiedHighLimit(t *testing.T) {
	if _, err := newRustBuildBudget(1279 * mib); err == nil {
		t.Fatal("admitted below Rust calibration threshold")
	}
	budget, err := newRustBuildBudget(1362 * mib)
	if err != nil || budget.maxBytes != 1234*mib || budget.highBytes != 1106*mib {
		t.Fatalf("unexpected calibrated budget %+v, %v", budget, err)
	}
	cmd := budget.command("/tmp/fluxo-stage", &syscall.Credential{Uid: 1002, Gid: 1003})
	for _, want := range []string{"--unit=fluxo-go-build.scope", "--property=RuntimeMaxSec=50min",
		"--property=MemoryHigh=1159725056", "--property=MemoryMax=1293942784", "--property=MemorySwapMax=0", "--property=OOMPolicy=kill"} {
		if !slices.Contains(cmd.Args, want) {
			t.Errorf("scope lacks %s", want)
		}
	}
}

func TestRustDefaultsDoNotChangeSavedApplicationCommands(t *testing.T) {
	const saved = "  # site-specific command\n./custom-build\n\n"
	without := GenerateApplicationCommands("laravel-rust", false)
	with := GenerateApplicationCommands("laravel-rust", true)
	if !strings.Contains(without, "build --release --locked --quiet") || strings.Contains(without, "migrate --force") ||
		!strings.Contains(with, "./app migrate --force") || strings.Contains(with, "artisan") {
		t.Fatal("Rust defaults do not reflect the site's database selection")
	}
	if actual := NormalizeApplicationCommands("laravel-rust", saved, true); actual != saved {
		t.Fatalf("saved Rust script was rewritten: %q", actual)
	}
}
