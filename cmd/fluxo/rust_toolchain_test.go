package main

import (
	"testing"

	"fluxo/internal/bridge"
)

func TestRustBootstrapAdmissionKeepsFreshActivationRetryReadOnly(t *testing.T) {
	for _, tc := range []struct {
		mode, phase        string
		provision, allowed bool
	}{
		{"fresh-pending", "pending", true, true},
		{"fresh-pending", "activating", false, true},
		{"fresh-pending", "complete", false, true},
		{"base", "complete", false, false},
		{"base-recovery", "activating", false, false},
		{"fresh", "", false, false},
	} {
		provision, err := rustBootstrapProvisioning(tc.mode, &bridge.BaseFreshIntent{Phase: tc.phase})
		if provision != tc.provision || (err == nil) != tc.allowed {
			t.Errorf("%s/%s: provision=%v, err=%v", tc.mode, tc.phase, provision, err)
		}
	}
	if _, err := rustBootstrapProvisioning("fresh-pending", nil); err == nil {
		t.Fatal("fresh classifier without exact installer origin authorized Rust bootstrap")
	}
}

func TestRustBootstrapRequiresAnInstallerCandidatePath(t *testing.T) {
	if !rustInstallerCandidatePath("/usr/local/bin/.fluxo-install.a123Z9") {
		t.Fatal("the installer candidate path was refused")
	}
	for _, path := range []string{
		"/usr/local/bin/fluxo", "/tmp/.fluxo-install.a123Z9", "/usr/local/bin/.fluxo-install.",
		"/usr/local/bin/sub/../.fluxo-install.a123Z9", "/usr/local/bin/.fluxo-recovery-candidate.a123Z9",
	} {
		if rustInstallerCandidatePath(path) {
			t.Fatalf("ordinary or unrelated executable qualified as an installer candidate: %s", path)
		}
	}
}
