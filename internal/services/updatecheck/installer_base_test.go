package updatecheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Execute the actual gate and entry ordering against synthetic authenticated
// candidates. Every later installer phase is a trace sentinel, so refusal cannot
// reach runtime recovery, version shortcuts or host provisioning.
func TestInstallerBaseGateBeforeRecoveryAndProvisioning(t *testing.T) {
	raw, err := os.ReadFile("../../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, tail, ok := strings.Cut(string(raw), "base_install_command() {\n")
	gateAndEntry, _, end := strings.Cut(tail, "\nselect_optional_components\n")
	if !ok || !end {
		t.Fatal("base gate must precede component selection")
	}
	for _, tc := range []struct {
		name, mode, wantTrace, wantOutput string
		env                               []string
		exit                              int
	}{
		{"new server", "fresh", "stage\nauth\ninspect\nfresh-publication\nformats\nskip\nhost\n", "MODE=fresh", nil, 0},
		{"interrupted fresh", "fresh-pending", "stage\nauth\ninspect\nfresh-publication\nformats\nskip\nhost\n", "MODE=fresh-pending", nil, 0},
		{"activating fresh", "fresh-pending", "stage\nauth\ninspect\nfresh-publication\nrecover-fresh\nformats\nskip\nhost\n", "MODE=fresh-pending", []string{"TEST_RECOVER_FRESH=true"}, 0},
		{"refused activating fresh", "fresh-pending", "stage\nauth\ninspect\nfresh-publication\nrecover-fresh\n", "FRESH_RECOVERY_REFUSED", []string{"TEST_RECOVER_FRESH=true", "TEST_RECOVERY_FAIL=true"}, 1},
		{"upgrade ignores fresh recovery flag", "base", "stage\nauth\ninspect\nresume\nformats\nskip\nhost\n", "MODE=base", []string{"TEST_RECOVER_FRESH=true"}, 0},
		{"older fresh candidate", "fresh", "stage\nauth\ninspect\nfresh-publication\n", "requires its own installer", []string{"TEST_FRESH_PUBLICATION=0"}, 1},
		{"older interrupted fresh candidate", "fresh-pending", "stage\nauth\ninspect\nfresh-publication\n", "requires its own installer", []string{"TEST_FRESH_PUBLICATION=0"}, 1},
		{"completed bridge", "bridge", "stage\nauth\ninspect\nformats\nskip\nhost\n", "Completed bridge verified. Continuing to the base automatically.", nil, 0},
		{"ordinary base update", "base", "stage\nauth\ninspect\nresume\nformats\nskip\nhost\n", "MODE=base", []string{"TEST_FRESH_PUBLICATION=0"}, 0},
		{"base recovery", "base-recovery", "stage\nauth\ninspect\nresume\ninspect\nformats\nskip\nhost\n", "MODE=base-recovery", nil, 0},
		{"old installation", "refuse", "stage\nauth\ninspect\n", "2. Once step 1 finishes successfully, run the latest installer:", nil, 1},
		{"partial installation", "refuse", "stage\nauth\ninspect\n", "This attempt did not change your installed Fluxo version,", nil, 1},
		{"exact recovery", "refuse", "stage\nauth\ninspect\n", "Use the same release's installer", []string{"TEST_ACTION=recovery"}, 1},
		{"admitted base damaged", "refuse", "stage\nauth\ninspect\n", "The existing installation needs review.", []string{"TEST_ACTION=review"}, 1},
		{"unknown response", "unknown", "stage\nauth\ninspect\n", "Unsupported base admission response", nil, 1},
		{"non-base binary", "fresh", "stage\nauth\n", "selected binary is not a base release", []string{"TEST_BASE_SUPPORT=old"}, 1},
		{"unauthenticated candidate", "fresh", "stage\nauth\n", "AUTH_REFUSED", []string{"TEST_AUTH=false"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			trace := filepath.Join(dir, "trace")
			candidate := filepath.Join(dir, "candidate")
			candidateProgram := `#!/bin/bash
set -euo pipefail
case "$*" in
 '--base-support') printf '%s\n' "${TEST_BASE_SUPPORT:-fluxo.base.v1}" ;;
 'base-install supports-fresh-publication') echo fresh-publication >> "$TRACE"; printf '%s\n' "${TEST_FRESH_PUBLICATION:-1}" ;;
 'base-install inspect-installer')
   echo inspect >> "$TRACE"
   [ "$TEST_MODE" != refuse ] || { echo 'original bridge evidence incomplete: GitHub account index' >&2; printf '{"refusal_action":"%s"}\n' "${TEST_ACTION:-bridge}"; exit 1; }
   printf '{"mode":"%s","recover_fresh":%s}\n' "$TEST_MODE" "${TEST_RECOVER_FRESH:-false}" ;;
 *) echo UNEXPECTED_CANDIDATE_COMMAND >&2;exit 99 ;;
esac
`
			if err = os.WriteFile(candidate, []byte(candidateProgram), 0700); err != nil {
				t.Fatal(err)
			}
			fixture := installerPresentationFixture(t) + `
set -euo pipefail
PREPARED_BINARY=""
MAINTENANCE_AUTH_BINARY=""
SCHEDULER_LEASE_ID=""
INSTALL_GO=false
INSTALL_VERSION_LABEL="v0.4.60"
prepare_fluxo_binary() { echo stage >> "$TRACE"; PREPARED_BINARY="$CANDIDATE"; }
authenticate_maintenance_candidate() {
 echo auth >> "$TRACE"
 [ "${TEST_AUTH:-true}" = true ] || { echo AUTH_REFUSED;return 1; }
 MAINTENANCE_AUTH_BINARY="$PREPARED_BINARY"
}
sudo() {
 if [ "$*" = "env FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo /usr/local/bin/fluxo base-install recover-fresh $CANDIDATE" ]; then
  echo recover-fresh >> "$TRACE"
  [ "${TEST_RECOVERY_FAIL:-false}" = false ] || { echo FRESH_RECOVERY_REFUSED >&2; return 1; }
  return
 fi
 case "$1" in
  env|timeout) "$@" ;;
  *) echo UNEXPECTED_PRIVILEGED_ACTION >&2;exit 99 ;;
 esac
}
resume_installer_execution_setup() { echo resume >> "$TRACE"; }
preflight_execution_reader_formats() { echo formats >> "$TRACE"; }
skip_current_fluxo_release() { echo skip >> "$TRACE"; }
preflight_host() { echo host >> "$TRACE"; }
` + "base_install_command() {\n" + gateAndEntry + "\necho MODE=\"$BASE_INSTALL_MODE\"\n"
			path := filepath.Join(dir, "gate.sh")
			if err = os.WriteFile(path, []byte(fixture), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", path)
			cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "TRACE=" + trace, "CANDIDATE=" + candidate, "TEST_MODE=" + tc.mode}, tc.env...)
			out, runErr := cmd.CombinedOutput()
			code := 0
			if runErr != nil {
				if e, ok := runErr.(*exec.ExitError); ok {
					code = e.ExitCode()
				} else {
					t.Fatal(runErr)
				}
			}
			gotTrace, _ := os.ReadFile(trace)
			if code != tc.exit || string(gotTrace) != tc.wantTrace || !strings.Contains(string(out), tc.wantOutput) || strings.Contains(string(out), "UNEXPECTED_") {
				t.Fatalf("exit=%d want=%d trace=%q want=%q out=%s", code, tc.exit, gotTrace, tc.wantTrace, out)
			}
			if tc.mode == "refuse" && tc.name != "exact recovery" && tc.name != "admitted base damaged" {
				const bridgeCommand = "sudo curl -fsSL https://fluxo.fabiotech.dev/releases/v0.4.59/install.sh -o /root/fluxo-prepare.sh &&\nsudo env FLUXO_VERSION=v0.4.59 bash /root/fluxo-prepare.sh"
				if !strings.Contains(string(out), bridgeCommand) {
					t.Fatalf("refusal lacks exact published bridge command: %s", out)
				}
			}
			if tc.name == "exact recovery" || tc.name == "admitted base damaged" || tc.mode == "base" || tc.mode == "base-recovery" || strings.HasPrefix(tc.mode, "fresh") {
				if strings.Contains(string(out), "fluxo.fabiotech.dev/releases/v0.4.59/install.sh") {
					t.Fatalf("admitted base/fresh installation was routed back to the bridge: %s", out)
				}
			}
			if tc.mode == "refuse" {
				header := "ONE-TIME UPGRADE STEP REQUIRED"
				if tc.name == "exact recovery" || tc.name == "admitted base damaged" {
					header = "UPGRADE PAUSED"
				}
				_, block, found := strings.Cut(string(out), header)
				if !found {
					t.Fatalf("missing human summary: %s", out)
				}
				if strings.Contains(block, "GitHub") || !strings.Contains(string(out), "GitHub account index") {
					t.Fatalf("technical diagnostic lost or repeated in summary: %s", out)
				}
			}
			if tc.mode == "refuse" && tc.name != "exact recovery" && tc.name != "admitted base damaged" {
				text := string(out)
				for _, required := range []string{"before Fluxo v0.4.60 can be installed.", "sudo curl -fsSL https://fluxo.fabiotech.dev/install.sh -o /root/fluxo-install.sh &&\nsudo bash /root/fluxo-install.sh", "site configuration or database."} {
					if !strings.Contains(text, required) {
						t.Fatalf("incomplete upgrade instructions: %s", text)
					}
				}
				if strings.Contains(text, "Bridge setup is incomplete") || strings.Contains(text, "| sudo bash") {
					t.Fatalf("old jargon or piped retry returned: %s", text)
				}
			}
			if tc.name == "non-base binary" && (!strings.Contains(string(out), "Select the intended base release") || strings.Contains(string(out), "Use the published bridge")) {
				t.Fatalf("a base caller was directed to replace the base with a bridge: %s", out)
			}
		})
	}
}
