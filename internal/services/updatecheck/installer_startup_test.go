package updatecheck

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestInstallerChecksProductionEnvironmentAfterRestartIsReady(t *testing.T) {
	raw, err := os.ReadFile("../../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	const detectStart = "detect_existing_dashboard_runtime() {\n"
	_, tail, found := strings.Cut(string(raw), detectStart)
	runtimeFunctions, _, end := strings.Cut(tail, "\nread_active_panel_domain() {")
	if !found || !end {
		t.Fatal("installer dashboard runtime checks missing")
	}
	const restart = "installer_report_run sudo systemctl restart fluxo\n"
	_, tail, found = strings.Cut(string(raw), restart)
	startup, _, end := strings.Cut(tail, "\ninstaller_report_context service panel_health")
	if !found || !end {
		t.Fatal("installer dashboard restart checks missing")
	}

	const fixture = `set -euo pipefail
EXISTING_INSTALL=true
DASHBOARD_SCHEME=http
DASHBOARD_PORT=9750
DASHBOARD_USE_HTTP=true
INSTALLED_FLUXO_VERSION=0.4.65
mkdir "$TEST_PROC/123"

installer_report_run() { "$@"; }
installer_report_context() { :; }
installer_report_failure() { :; }
sudo() {
    case "$*" in
        'systemctl restart fluxo')
            # Type=simple can return after fork, before exec loads the service environment.
            printf 'PATH=/usr/bin\0' > "$TEST_PROC/123/environ"
            ;;
        'systemctl show fluxo.service --property=MainPID --value') echo 123 ;;
        test*|python3*) "$@" ;;
        *) echo 'Unexpected privileged command' >&2; return 99 ;;
    esac
}
curl() {
    case "${!#}" in
        http://127.0.0.1:9750/api/v1/health) printf '{"status":"ok"}' ;;
        http://127.0.0.1:9750/api/v1/version)
            printf '%s\0' FLUXO_PORT=9750 FLUXO_USE_HTTP=1 > "$TEST_PROC/123/environ"
            if [ -n "$TEST_FLUXO_ENV" ]; then
                printf 'FLUXO_ENV=%s\0' "$TEST_FLUXO_ENV" >> "$TEST_PROC/123/environ"
            fi
            printf '{"version":"0.4.65"}'
            ;;
        *) return 99 ;;
    esac
}
sleep() { echo 'Unexpected readiness retry' >&2; exit 99; }
`
	for _, tc := range []struct {
		name, environment, want string
		success                 bool
	}{
		{"production process", "prod", "Daemon is responding.", true},
		{"development process", "dev", "requires the existing service to use FLUXO_ENV=prod", false},
		{"missing mode", "", "requires an explicit FLUXO_ENV=prod", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			functions := detectStart + strings.ReplaceAll(runtimeFunctions, "/proc/", "$TEST_PROC/") + "\n"
			// The embedded Python reads the same disposable proc tree as the shell.
			functions = strings.Replace(functions, "data = open(f\"$TEST_PROC/", "import os\ndata = open(os.environ[\"TEST_PROC\"] + f\"/", 1)
			cmd := exec.Command("bash", "-c", installerPresentationFixture(t)+fixture+functions+restart+startup)
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "TEST_PROC=" + t.TempDir(), "TEST_FLUXO_ENV=" + tc.environment}
			out, runErr := cmd.CombinedOutput()
			if (runErr == nil) != tc.success || !strings.Contains(string(out), tc.want) {
				t.Fatalf("installer startup: %v\n%s", runErr, out)
			}
		})
	}
}
