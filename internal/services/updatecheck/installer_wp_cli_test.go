package updatecheck

import (
	"os/exec"
	"testing"
)

func TestInstallerReusesOnlySignedWPCLI(t *testing.T) {
	for _, program := range []string{"python3", "gpg", "gpgconf", "bash", "install"} {
		if _, err := exec.LookPath(program); err != nil {
			t.Skipf("%s is required for the signed installer fixture", program)
		}
	}
	cmd := exec.Command("python3", "installer_wp_cli_test.py")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("signed WP-CLI reuse fixture: %v\n%s", err, out)
	}
}
