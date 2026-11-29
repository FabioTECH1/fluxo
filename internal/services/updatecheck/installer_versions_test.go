package updatecheck

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Exercise the exact informational reader with simulated protected file metadata.
// No installed binary, host files, sudo, systemd or package command is touched.
func TestInstallerCurrentVersionObservation(t *testing.T) {
	raw, err := os.ReadFile("../../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, tail, ok := strings.Cut(string(raw), "<<'PY_INSTALLED_FLUXO_VERSION'\n")
	body, _, end := strings.Cut(tail, "\nPY_INSTALLED_FLUXO_VERSION\n")
	if !ok || !end {
		t.Fatal("missing bounded version reader")
	}
	for _, tc := range []struct {
		name, want  string
		calls, kill int
	}{
		{"fresh", "Not installed", 0, 0}, {"stable", "v0.4.58", 1, 0}, {"prerelease", "v0.4.58-test.5", 1, 0}, {"prefixed", "v0.4.55", 1, 0},
		{"partial", "Unable to determine", 0, 0}, {"missing-service", "Unable to determine", 0, 0}, {"permission", "Unable to determine", 0, 0},
		{"untrusted-binary", "Unable to determine", 0, 0}, {"writable-binary", "Unable to determine", 0, 0}, {"untrusted-parent", "Unable to determine", 0, 0},
		{"symlink", "Unable to determine", 0, 0}, {"hardlink", "Unable to determine", 0, 0}, {"non-executable", "Unable to determine", 0, 0}, {"untrusted-service", "Unable to determine", 0, 0},
		{"unexpected", "Unable to determine", 1, 0}, {"multiline", "Unable to determine", 1, 0}, {"oversize", "Unable to determine", 1, 0},
		{"timed-out", "Unable to determine", 1, 0}, {"missing-timeout", "Unable to determine", 1, 0}, {"wait-timeout", "Unable to determine", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := fmt.Sprintf(`import io,pathlib,signal,stat,subprocess,types
from unittest.mock import patch
scenario=%q
calls=[];killed=[];reads=[]
binary_name='/usr/local/bin/fluxo';service_name='/etc/systemd/system/fluxo.service'
def metadata(path):
 p=str(path)
 if scenario=='permission':raise PermissionError('private')
 if scenario=='fresh' or scenario=='partial' and p!='/var/lib/fluxo/fluxo.db' or scenario=='missing-service' and p==service_name:raise FileNotFoundError(p)
 mode=stat.S_IFREG|0o755 if p==binary_name else stat.S_IFREG|0o644 if p==service_name else stat.S_IFDIR|0o755
 uid=0;links=1
 if scenario=='untrusted-binary' and p==binary_name or scenario=='untrusted-service' and p==service_name or scenario=='untrusted-parent' and p=='/usr/local/bin':uid=1000
 if scenario=='writable-binary' and p==binary_name:mode|=0o022
 if scenario=='symlink' and p==binary_name:mode=stat.S_IFLNK|0o777
 if scenario=='hardlink' and p==binary_name:links=2
 if scenario=='non-executable' and p==binary_name:mode=stat.S_IFREG|0o644
 return types.SimpleNamespace(st_mode=mode,st_uid=uid,st_gid=0,st_nlink=links)
class Output(io.BytesIO):
 def read(self,n):reads.append(n);return super().read(n)
class Process:
 pid=4567
 def __init__(self):
  self.waited=False
  data={'prerelease':b'fluxo version 0.4.58-test.5\n','prefixed':b'fluxo version v0.4.55\n','unexpected':b'NOT_A_VERSION\n','multiline':b'fluxo version 0.4.58\nHIDDEN_DETAIL\n','oversize':b'X'*258}.get(scenario,b'fluxo version 0.4.58\n')
  self.stdout=Output(data)
 def wait(self,timeout=None):
  if scenario=='wait-timeout' and not self.waited:self.waited=True;raise subprocess.TimeoutExpired('metadata',timeout)
  return 124 if scenario=='timed-out' else 0
 def poll(self):return None if scenario=='wait-timeout' and not killed else 0
candidate_process=Process()
def popen(argv,**kwargs):
 calls.append(argv)
 assert argv==['/usr/bin/timeout','--kill-after=1','5',binary_name,'--version']
 assert kwargs['start_new_session'] and kwargs['stderr']==subprocess.DEVNULL and set(kwargs['env'])=={'PATH','LANG','LC_ALL'}
 if scenario=='missing-timeout':raise FileNotFoundError('timeout')
 return candidate_process
with patch.object(pathlib.Path,'lstat',metadata),patch('subprocess.Popen',popen),patch('os.killpg',lambda pid,sig:killed.append((pid,sig))):
 exec(compile(%q,'installed-version','exec'))
assert len(calls)==%d,(scenario,calls)
assert len(killed)==%d,(scenario,killed)
if reads:assert reads==[257]
if killed:assert killed==[(4567,signal.SIGKILL)]
`, tc.name, body, tc.calls, tc.kill)
			cmd := exec.Command("python3", "-I", "-")
			cmd.Stdin = strings.NewReader(fixture)
			out, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != tc.want {
				t.Fatalf("%v: %s", err, out)
			}
		})
	}
}

func TestInstallerVersionSummaryFirstAndNonBlocking(t *testing.T) {
	raw, err := os.ReadFile("../../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	source := string(raw)
	_, reportTail, reportOK := strings.Cut(source, "installer_report_version() {\n")
	reportBody, _, reportEnd := strings.Cut(reportTail, "\n}\n")
	if !reportOK || !reportEnd {
		t.Fatal("missing coarse reporting version validator")
	}
	reportValidator := "installer_report_version() {\n" + reportBody + "\n}\n"
	_, tail, ok := strings.Cut(source, "show_installer_current_version() {\n")
	function, _, end := strings.Cut(tail, "\n# END INSTALLER VERSION SUMMARY\n")
	if !ok || !end {
		t.Fatal("missing current version display")
	}
	_, start, ok := strings.Cut(source, "# END INSTALLER VERSION SUMMARY\n\n")
	entry, _, end := strings.Cut(start, "\nskip_current_fluxo_release() {")
	if !ok || !end || !strings.HasPrefix(entry, "show_installer_current_version\n") {
		t.Fatal("version summary must precede resolution and staging")
	}
	if strings.Index(source, "\nshow_installer_current_version\n") >= strings.Index(source, "\npreflight_base_installation\n") {
		t.Fatal("version summary reached after candidate staging")
	}
	for _, tc := range []struct{ name, body, want string }{
		{"known", "printf '%s\\n' v0.4.54", "v0.4.54"}, {"fresh", "printf '%s\\n' 'Not installed'", "Not installed"}, {"unreadable", "return 1", "Unable to determine"}, {"empty", "return 0", "Unable to determine"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := installerPresentationFixture(t) + reportValidator + "\nset -euo pipefail\nLOCAL_BINARY=\"\"\nFLUXO_BINARY_URL=\"\"\nFLUXO_VERSION=latest\ninstaller_current_fluxo_version() { " + tc.body + "; }\ncurl() { printf '%s' https://github.com/FabioTECH1/fluxo/releases/tag/v0.4.58; }\nshow_installer_current_version() {\n" + function + "\n" + entry
			cmd := exec.Command("bash", "-c", script)
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "NO_COLOR=1"}
			out, err := cmd.CombinedOutput()
			expected := "Current Fluxo version: " + tc.want + "\nInstalling version:   v0.4.58\n\n"
			if err != nil || string(out) != expected {
				t.Fatalf("%v: got %q want %q", err, out, expected)
			}
		})
	}
}

func TestInstallerVersionWithoutPythonDoesNotGuessPartialOrUnprivilegedState(t *testing.T) {
	raw, err := os.ReadFile("../../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, tail, ok := strings.Cut(string(raw), "# BEGIN INSTALLER VERSION SUMMARY\n")
	functions, _, end := strings.Cut(tail, "# END INSTALLER VERSION SUMMARY")
	if !ok || !end {
		t.Fatal("missing summary")
	}
	for _, tc := range []struct{ name, uid, present, want string }{
		{"fresh-root", "0", "false", "Not installed"}, {"partial-root", "0", "true", "Unable to determine"}, {"unprivileged", "1000", "false", "Unable to determine"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Only file-presence and the current UID are simulated; no sudo/Python or
			// installed command may be reached in this fallback.
			body := strings.ReplaceAll(functions, "$EUID", tc.uid)
			script := "set -euo pipefail\ncommand(){ return 1; }\n[(){ if [[ ${1:-} == -e || ${1:-} == -L ]];then " + tc.present + ";else builtin [ \"$@\";fi; }\n" + body + "\ninstaller_current_fluxo_version\n"
			cmd := exec.Command("bash", "-c", script)
			out, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != tc.want {
				t.Fatalf("%v %s", err, out)
			}
		})
	}
}
