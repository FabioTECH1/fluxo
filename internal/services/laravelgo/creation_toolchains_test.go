package laravelgo

import (
	"context"
	"fluxo/internal/services/gotoolchain"
	"testing"
)

func TestCreationCompilersKeepSourceAndReadinessIndependent(t *testing.T) {
	installed := []gotoolchain.Installed{
		{Release: gotoolchain.Release{Version: "go1.27.4"}},
		{Release: gotoolchain.Release{Version: "go1.27.3"}},
		{Release: gotoolchain.Release{Version: "go1.27.2"}, NeedsAttention: true},
	}
	selected := Selection{Version: "go1.27.4", Source: "configured", Compiler: "/opt/fixture/go"}
	checks := 0
	choices, err := creationCompilerChoices(t.Context(), installed, selected, func(_ context.Context, s Selection) bool {
		checks++
		return s.Source == "configured" || s.Version == "go1.27.3"
	})
	if err != nil || len(choices) != 4 || checks != 3 {
		t.Fatalf("choices=%+v checks=%d err=%v", choices, checks, err)
	}
	if choices[0].Version != choices[1].Version || choices[0].Source == choices[1].Source || !choices[0].Default || choices[1].Default {
		t.Fatal("external and managed same-patch choices collapsed")
	}
	if choices[1].Ready || !choices[2].Ready || choices[3].Ready {
		t.Fatal("bad default suppressed healthy alternate, or damaged candidate was offered")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := creationCompilerChoices(ctx, installed, Selection{}, func(context.Context, Selection) bool { t.Fatal("cancelled read probed a compiler"); return false }); err == nil {
		t.Fatal("cancelled check succeeded")
	}
}

func TestCreationCompilerFeatureDisableDoesNotProbeInstalledTools(t *testing.T) {
	t.Setenv("FLUXO_EXPERIMENTAL_LARAVEL_GO", "0")
	status, err := InspectCreationToolchains(t.Context(), nil)
	if err != nil || status.CreateEnabled || len(status.Compilers) != 0 {
		t.Fatalf("disabled feature exposed compilers: %+v %v", status, err)
	}
}
