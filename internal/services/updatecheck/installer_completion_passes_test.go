package updatecheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestInstallerUsesOneOrdinaryPassAndClosesRecoveryBeforeRenewal(t *testing.T) {
	raw, err := os.ReadFile("../../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, tail, ok := strings.Cut(string(raw), "read_installer_execution_floor_id() {\n")
	body, _, end := strings.Cut(tail, "\n# Base eligibility is checked before")
	if !ok || !end {
		t.Fatal("installer completion routine missing")
	}
	for _, mode := range []string{"ordinary", "recover"} {
		for _, scenario := range []struct {
			name, failure, expectedDomain, actualDomain string
			requireDomain                               bool
			want                                        string
			success                                     bool
		}{
			{name: "none", failure: "none", want: "install\nhealth\ncomplete\n", success: true},
			{name: "install failed", failure: "install", want: "install\n"},
			{name: "direct health failed", failure: "health", expectedDomain: "panel.example.test", actualDomain: "panel.example.test", want: "install\nhealth\n"},
			{name: "complete failed", failure: "complete", want: "install\nhealth\ncomplete\n"},
			{name: "already unhealthy domain", failure: "domain", expectedDomain: "panel.example.test", actualDomain: "panel.example.test", want: "install\nhealth\ncomplete\n", success: true},
			{name: "healthy domain", failure: "none", expectedDomain: "panel.example.test", actualDomain: "panel.example.test", requireDomain: true, want: "install\nhealth\ndomain\ncomplete\n", success: true},
			{name: "domain became unhealthy", failure: "domain", expectedDomain: "panel.example.test", actualDomain: "panel.example.test", requireDomain: true, want: "install\nhealth\ndomain\n"},
			{name: "domain setting changed", failure: "none", expectedDomain: "panel.example.test", actualDomain: "other.example.test", want: "install\nhealth\n"},
		} {
			t.Run(mode+"/"+scenario.name, func(t *testing.T) {
				root := t.TempDir()
				trace := filepath.Join(root, "trace")
				fixture := installerPresentationFixture(t) + `set -euo pipefail
DASHBOARD_USE_HTTP=false
EXISTING_INSTALL=true
INSTALLED_FLUXO_VERSION=0.4.46-bridge.15
installs=0
completed=0
sudo() {
 case "$*" in
 'env FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo /usr/local/bin/fluxo execution-compatibility inspect')
   printf '{"compatible":true,"minimum_readers":{"activation_id":"11111111-1111-4111-8111-111111111111"}}' ;;
 'env FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo FLUXO_USE_HTTP=0 /usr/local/bin/fluxo execution-compatibility install')
   installs=$((installs+1));echo install >> "$TRACE"
   [ "$installs" = 1 ] || [ "$completed" = 1 ] || { echo FRESH_PASS_BEFORE_OLD_COMPLETION;return 99; }
   [ "$FAIL_AT" != install ] ;;
 'env FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo FLUXO_USE_HTTP=0 /usr/local/bin/fluxo execution-compatibility install-complete')
   echo complete >> "$TRACE";completed=$((completed+1));[ "$FAIL_AT" != complete ] ;;
 *) echo UNEXPECTED_PRIVILEGED_ACTION;return 99 ;;
 esac
}
wait_for_fluxo_dashboard() { echo health >> "$TRACE";[ "$FAIL_AT" != health ]; }
read_active_panel_domain() { printf '%s' "$ACTUAL_DOMAIN"; }
wait_for_fluxo_panel_domain() {
 [ "$1" = "$PANEL_DOMAIN_EXPECTED" ] && [ "$2" = "$INSTALLED_FLUXO_VERSION" ] || return 99
 echo domain >> "$TRACE"
 [ "$FAIL_AT" != domain ]
}
` + "read_installer_execution_floor_id() {\n" + body + "\nfinish_installer_execution_setup \"$MODE\"\n"
				path := filepath.Join(root, "finish.sh")
				if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command("bash", path)
				cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "TRACE=" + trace, "FAIL_AT=" + scenario.failure, "MODE=" + mode,
					"PANEL_DOMAIN_EXPECTED=" + scenario.expectedDomain, "ACTUAL_DOMAIN=" + scenario.actualDomain,
					"PANEL_DOMAIN_HEALTH_REQUIRED=" + strconv.FormatBool(scenario.requireDomain)}
				out, runErr := cmd.CombinedOutput()
				got, _ := os.ReadFile(trace)
				want := scenario.want
				if mode == "recover" && scenario.success {
					want += want
				}
				if string(got) != want || (runErr == nil) != scenario.success || strings.Contains(string(out), "UNEXPECTED_") || strings.Contains(string(out), "FRESH_PASS_BEFORE") {
					t.Fatalf("trace=%q want=%q err=%v out=%s", got, want, runErr, out)
				}
			})
		}
	}
}

func TestFreshSchedulerFailureRetainsFailureAndOnlyOffersVerifiedLoginHelp(t *testing.T) {
	raw, err := os.ReadFile("../../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, tail, found := strings.Cut(string(raw), "report_incomplete_scheduler_setup() {\n")
	body, _, end := strings.Cut(tail, "\n# Base eligibility is checked before")
	if !found || !end {
		t.Fatal("scheduler recovery help missing")
	}
	const token = "11111111111111111111111111111111"
	for _, failure := range []string{"install", "install-complete"} {
		for _, state := range []string{"pending " + token, "pending", "configured", "unhealthy", "upgrade"} {
			t.Run(failure+"/"+strings.Fields(state)[0], func(t *testing.T) {
				script := installerPresentationFixture(t) + `set -euo pipefail
DASHBOARD_USE_HTTP=false
DASHBOARD_PORT=9595
INSTALLED_FLUXO_VERSION=0.4.72
PANEL_DOMAIN_EXPECTED=""
PANEL_DOMAIN_HEALTH_REQUIRED=false
EXISTING_INSTALL=false
if [ "$STATE" = upgrade ]; then EXISTING_INSTALL=true;fi
sudo() { [ "$6" != "$FAIL_AT" ] && [ "$7" != "$FAIL_AT" ]; }
read_installer_execution_floor_id() { echo floor; }
wait_for_fluxo_dashboard() { [ "$2" = 60 ] || [ "$STATE" != unhealthy ]; }
read_active_panel_domain() { :; }
read_installer_login_state() { echo "$STATE"; }
` + "report_incomplete_scheduler_setup() {\n" + body + "\nfinish_installer_execution_setup\n"
				cmd := exec.Command("bash", "-c", script)
				cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "FAIL_AT=" + failure, "STATE=" + state}
				out, err := cmd.CombinedOutput()
				msg := string(out)
				if err == nil || !strings.Contains(msg, "Scheduled-job setup could not finish") ||
					strings.Contains(msg, token) || strings.Contains(msg, "installed successfully") ||
					strings.Contains(msg, "running on port 9595") != (state != "unhealthy" && state != "upgrade") ||
					strings.Contains(msg, "sudo cat /var/lib/fluxo/.fluxo_credentials") != (state == "pending "+token) {
					t.Fatalf("incorrect installer recovery message: %q %v", msg, err)
				}
			})
		}
	}
}
