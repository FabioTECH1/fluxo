package nodetoolchain

import (
	"os"
	"path/filepath"
	"testing"

	"fluxo/internal/installdiag"
)

func TestInstallerChecksumFailureClassification(t *testing.T) {
	p := filepath.Join(t.TempDir(), "PRIVATE_CANARY")
	if err := os.WriteFile(p, []byte("inert"), 0600); err != nil {
		t.Fatal(err)
	}
	err := verifyFileChecksum(p, "PRIVATE_CANARY")
	_, cause, _ := installdiag.Classify(err, "node_runtime", "runtime_setup")
	if cause != "checksum_mismatch" {
		t.Fatalf("classification: %q", cause)
	}
	for name, want := range map[string]string{"Corepack": "corepack", "pnpm": "pnpm", "Yarn": "yarn", "PRIVATE_CANARY": "node_toolchain"} {
		if managerStep(name) != want {
			t.Errorf("unexpected manager %s", name)
		}
	}
}
