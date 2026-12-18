package updatecheck

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestInstallerReleaseAttestationIPv4Retry(t *testing.T) {
	installer, err := os.ReadFile(filepath.Join("..", "..", "..", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	_, functions, ok := strings.Cut(string(installer), "\nverify_release_bundle() {")
	body, _, found := strings.Cut(functions, "\nverify_release_attestation() {")
	if !ok || !found {
		t.Fatal("installer release verification helper is missing")
	}
	const sigstoreUnavailable = "public good verifier is not available (initialization may have failed)"
	const fakeVerifier = `
import base64
import os
import socket
import sys
from urllib.parse import urlsplit

assert sys.argv[1:] == ["--repo", "FabioTECH1/fluxo", "--source-ref", "refs/tags/v0.4.67"]
proxy = os.environ["HTTPS_PROXY"]
retry = proxy != os.environ["TEST_ORIGINAL_PROXY"]
with open(os.environ["ATTESTATION_TEMP_DIR"] + "/calls", "a") as calls:
    print("ipv4" if retry else "normal", file=calls)
if not retry:
    print(os.environ["TEST_VERIFIER_MESSAGE"], file=sys.stderr)
    sys.exit(int(os.environ["TEST_NORMAL_STATUS"]))

relay = urlsplit(proxy)
assert relay.hostname == "127.0.0.1" and relay.username == "fluxo" and relay.password
assert os.environ["NO_PROXY"] == "tuf-repo.github.com"
token = base64.b64encode(f"{relay.username}:{relay.password}".encode("ascii"))
for host, auth in [("unrelated.invalid", token), ("tuf-repo-cdn.sigstore.dev", b"wrong")]:
    with socket.create_connection((relay.hostname, relay.port), timeout=2) as conn:
        conn.sendall(f"CONNECT {host}:443 HTTP/1.1\r\n".encode("ascii") +
                     b"Proxy-Authorization: Basic " + auth + b"\r\n\r\n")
        assert not conn.recv(1024), "the relay admitted an unauthorized connection"
sys.exit(int(os.environ["TEST_RETRY_STATUS"]))
`

	cases := []struct {
		name, message, proxy string
		normal, retry, exit  int
		wantRetry            bool
	}{
		{name: "working verifier runs once"},
		{name: "public trust data unavailable", message: sigstoreUnavailable, normal: 1, wantRetry: true},
		{name: "all verifiers unavailable", message: "no valid Sigstore verifiers could be initialized", normal: 1, wantRetry: true},
		{name: "signature refusal", message: "statement subject does not match artifact", normal: 1, exit: 1},
		{name: "retry still refuses", message: sigstoreUnavailable, normal: 1, retry: 7, exit: 7, wantRetry: true},
		{name: "configured proxy retained", message: sigstoreUnavailable, proxy: "http://proxy.invalid:8080", normal: 1, exit: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			verifier := filepath.Join(dir, "verifier.py")
			if err := os.WriteFile(verifier, []byte(fakeVerifier), 0600); err != nil {
				t.Fatal(err)
			}
			shell := "verify_release_bundle() {" + body + `
installer_report_run() { "$@"; }
status=0
verify_release_bundle /usr/bin/python3 -I "$1" --repo FabioTECH1/fluxo --source-ref refs/tags/v0.4.67 || status=$?
[[ "$HTTPS_PROXY" == "$TEST_ORIGINAL_PROXY" && "$NO_PROXY" == "*" ]] || exit 99
exit "$status"
`
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "bash", "-euc", shell, "installer", verifier)
			cmd.Env = []string{
				"PATH=/usr/bin:/bin", "ATTESTATION_TEMP_DIR=" + dir,
				"HTTPS_PROXY=" + tc.proxy, "TEST_ORIGINAL_PROXY=" + tc.proxy, "NO_PROXY=*",
				"TEST_VERIFIER_MESSAGE=" + tc.message,
				"TEST_NORMAL_STATUS=" + strconv.Itoa(tc.normal), "TEST_RETRY_STATUS=" + strconv.Itoa(tc.retry),
			}
			output, err := cmd.CombinedOutput()
			if ctx.Err() != nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.exit {
				t.Fatalf("expected exit %d, got %v\n%s", tc.exit, err, output)
			}
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			if err != nil {
				t.Fatal(err)
			}
			want := "normal\n"
			if tc.wantRetry {
				want += "ipv4\n"
			}
			if string(calls) != want {
				t.Fatalf("expected verifier calls %q, got %q\n%s", want, calls, output)
			}
			if tc.exit != 0 && !strings.Contains(string(output), tc.message) {
				t.Fatalf("original failure diagnostic lost\n%s", output)
			}
		})
	}
}
