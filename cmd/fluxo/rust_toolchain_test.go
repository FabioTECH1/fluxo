package main

import "testing"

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
