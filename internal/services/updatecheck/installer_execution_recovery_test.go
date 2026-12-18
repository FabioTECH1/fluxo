package updatecheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Execute the actual early recovery routine with a strict host boundary. It
// must authenticate the selected image and resume before ordinary preflight or
// provisioning, which cannot operate on an interrupted prepared reader floor.
func TestInstallerExecutionRecoveryBeforeProvisioning(t *testing.T) {
	raw, err := os.ReadFile("../../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	// Retain the real initialization and cleanup when exercising recovery's
	// explicit ordinary completion. Strict sudo below still rejects host actions.
	initialization, _, initOK := strings.Cut(script, "# BEGIN INSTALLER RESULT REPORTING\n")
	if !initOK || !strings.Contains(initialization, "trap cleanup_installer EXIT") {
		t.Fatal("missing installer initialization and cleanup")
	}
	initialization += installerPresentationFixture(t)
	_, tail, ok := strings.Cut(script, "resume_installer_execution_setup() {\n")
	functions, _, end := strings.Cut(tail, "# Base eligibility is checked before runtime recovery, package/repository work,")
	if !ok || !end || !strings.Contains(script, "\npreflight_base_installation\n") {
		t.Fatal("base eligibility must precede recovery and ordinary provisioning")
	}
	for _, tc := range []struct {
		name string
		env  []string
		want string
		exit int
	}{
		{"exact image", nil, "RECOVERED_WITHOUT_PROVISIONING", 0},
		{"pre-existing broken domain", []string{"TEST_DOMAIN=panel.example.test", "TEST_PROXY=false"}, "HEALTH_POLICY panel.example.test false", 0},
		{"healthy domain remains required", []string{"TEST_DOMAIN=panel.example.test"}, "HEALTH_POLICY panel.example.test true", 0},
		{"cannot infer broken proxy when dashboard stopped", []string{"TEST_DOMAIN=panel.example.test", "TEST_DIRECT=false"}, "HEALTH_POLICY panel.example.test true", 0},
		{"Scheduler-only recovery", []string{"TEST_SCHEDULER_ONLY=true"}, "RECOVERED_WITHOUT_PROVISIONING", 0},
		{"different candidate", []string{"TEST_CANDIDATE=other"}, "exact original release", 1},
		{"newer authenticated candidate", []string{"TEST_CANDIDATE=newer", "TEST_SUPPORT=1"}, "WITHDRAWAL_AUTHORIZED", 0},
		{"newer historical candidate", []string{"TEST_CANDIDATE=newer", "TEST_SUPPORT=1", "TEST_FLOOR=absent"}, "HISTORICAL_WITHDRAWAL", 0},
		{"withdrawal refused", []string{"TEST_CANDIDATE=newer", "TEST_SUPPORT=1", "TEST_WITHDRAW=false"}, "WITHDRAWAL_REFUSED", 1},
		{"candidate authentication refused", []string{"TEST_CANDIDATE=newer", "TEST_SUPPORT=1", "TEST_ATTEST=false"}, "ATTESTATION_REFUSED", 1},
		{"different installed image", []string{"TEST_INSTALLED=other"}, "exact original release", 1},
		{"provenance refusal", []string{"TEST_ATTEST=false"}, "ATTESTATION_REFUSED", 1},
		{"malformed intent", []string{"TEST_STATUS=false"}, "INVALID_INTENT", 1},
		{"already completed", []string{"TEST_PENDING=false"}, "ORDINARY_PREFLIGHT", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := `set -euo pipefail
EXISTING_INSTALL=false
PREPARED_BINARY=/selected-artifact
DASHBOARD_USE_HTTP=false
ARTIFACT_MAINTENANCE_AUTHORITY=""
sudo() {
    case "$*" in
        'test -e /var/lib/fluxo/execution-installer.json'|'test -L /var/lib/fluxo/execution-installer.json') [ "${TEST_SCHEDULER_ONLY:-false}" != true ] ;;
        'test -e /var/lib/fluxo/execution-readers.json') [ "${TEST_FLOOR:-present}" = present ] ;;
        'test -e /var/lib/fluxo/scheduler-installer.json') [ "${TEST_SCHEDULER_ONLY:-false}" = true ] ;;
        'env FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo /usr/local/bin/fluxo --installer-execution-status')
            [ "${TEST_STATUS:-true}" = true ] || { echo INVALID_INTENT >&2; return 1; }
            printf '{"pending":%s,"image_sha256":"expected","version":"0.4.46-bridge.8"}\n' "${TEST_PENDING:-true}" ;;
        'sha256sum /usr/local/bin/fluxo') printf '%s  /usr/local/bin/fluxo\n' "${TEST_INSTALLED:-expected}" ;;
        *) echo "UNEXPECTED_PRIVILEGED_ACTION" >&2; exit 99 ;;
    esac
}
sha256sum() { [ "$1" = /selected-artifact ] || exit 99; printf '%s  /selected-artifact\n' "${TEST_CANDIDATE:-expected}"; }
validate_existing_fluxo_installation() { EXISTING_INSTALL=true; }
prepare_fluxo_binary() { echo SELECTED_ARTIFACT; }
verify_release_attestation() { [ "${TEST_ATTEST:-true}" = true ] || { echo ATTESTATION_REFUSED; return 1; }; echo PROVENANCE_VERIFIED; }
authenticate_maintenance_candidate() {
    verify_release_attestation || return 1
    ARTIFACT_MAINTENANCE_AUTHORITY=verified-release
}
timeout() {
    case "$*" in "5 /selected-artifact --installer-renewal-withdrawal-support"|"5 /selected-artifact --installer-historical-withdrawal-support") ;; *) exit 99;; esac
    [ "$ARTIFACT_MAINTENANCE_AUTHORITY" = verified-release ] || exit 99
    echo "${TEST_SUPPORT:-0}"
}
run_maintenance_registration_command() {
    if [ "${TEST_FLOOR:-present}" = absent ]; then [ "$1" = withdraw-installer-historical ] || exit 99; echo HISTORICAL_WITHDRAWAL; else [ "$1" = withdraw-installer-renewal ] || exit 99; fi
    [ "$#" = 1 ] && [ "$ARTIFACT_MAINTENANCE_AUTHORITY" = verified-release ] || exit 99
    [ "${TEST_WITHDRAW:-true}" = true ] || { echo WITHDRAWAL_REFUSED; return 1; }
    echo WITHDRAWAL_AUTHORIZED
}
detect_existing_dashboard_runtime() { :; }
read_active_panel_domain() { printf '%s' "${TEST_DOMAIN:-}"; }
wait_for_fluxo_dashboard() { [ "${TEST_DIRECT:-true}" = true ]; }
wait_for_fluxo_panel_domain() { [ "${TEST_PROXY:-true}" = true ]; }
` + "resume_installer_execution_setup() {\n" + functions + `
finish_installer_execution_setup() {
    echo "HEALTH_POLICY $PANEL_DOMAIN_EXPECTED $PANEL_DOMAIN_HEALTH_REQUIRED"
    echo RECOVERED_WITHOUT_PROVISIONING
}
resume_installer_execution_setup
echo ORDINARY_PREFLIGHT
`
			path := filepath.Join(t.TempDir(), "recovery.sh")
			if err = os.WriteFile(path, []byte(initialization+fixture), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", path)
			cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "CI=true"}, tc.env...)
			out, runErr := cmd.CombinedOutput()
			code := 0
			if runErr != nil {
				if e, ok := runErr.(*exec.ExitError); ok {
					code = e.ExitCode()
				} else {
					t.Fatal(runErr)
				}
			}
			if code != tc.exit || !strings.Contains(string(out), tc.want) || strings.Contains(string(out), "UNEXPECTED_PRIVILEGED") {
				t.Fatalf("exit=%d want=%d: %s", code, tc.exit, out)
			}
			if tc.name == "exact image" && (!strings.Contains(string(out), "PROVENANCE_VERIFIED") || strings.Contains(string(out), "ORDINARY_PREFLIGHT")) {
				t.Fatalf("recovery admission/order lost: %s", out)
			}
			if tc.name == "newer authenticated candidate" && (!strings.Contains(string(out), "PROVENANCE_VERIFIED") || !strings.Contains(string(out), "ORDINARY_PREFLIGHT") || strings.Contains(string(out), "RECOVERED_WITHOUT_PROVISIONING")) {
				t.Fatalf("successful withdrawal did not continue the ordinary upgrade: %s", out)
			}
			if tc.exit != 0 && (strings.Contains(string(out), "RECOVERED_WITHOUT_PROVISIONING") || strings.Contains(string(out), "ORDINARY_PREFLIGHT") || strings.Contains(string(out), "WITHDRAWAL_AUTHORIZED")) {
				t.Fatal("refused image reached recovery")
			}
		})
	}
}
