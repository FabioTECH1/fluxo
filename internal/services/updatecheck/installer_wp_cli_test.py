"""Execute the shipped WP-CLI function with real signatures and disposable paths."""
import os
from pathlib import Path
import shlex
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[3]
RELEASE_WP_CLI_VERSION = next(
    line.split("=", 1)[1]
    for line in (ROOT / ".github/release-tool-versions.conf").read_text().splitlines()
    if line.startswith("WP_CLI_VERSION=")
)


class WPCLIReuse(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.private = tempfile.TemporaryDirectory(prefix="fluxo-wp-cli-signature-")
        cls.root = Path(cls.private.name)
        cls.exported = cls.root / "install.sh"
        subprocess.run(["bash", "scripts/installer/export.sh", cls.root], cwd=ROOT, check=True)
        cls.home = cls.root / "gpg"
        cls.home.mkdir(mode=0o700)
        cls.env = dict(os.environ, GNUPGHOME=str(cls.home))
        subprocess.run(["gpg", "--batch", "--passphrase", "", "--quick-generate-key",
                        "releases@wp-cli.org", "ed25519", "sign", "0"], env=cls.env,
                       check=True, capture_output=True)
        listing = subprocess.check_output(["gpg", "--batch", "--with-colons", "--fingerprint",
                                           "releases@wp-cli.org"], env=cls.env, text=True)
        cls.fingerprint = next(line.split(":")[9] for line in listing.splitlines()
                               if line.startswith("fpr:"))
        cls.payload = cls.root / "official.phar"
        cls.payload.write_bytes(b"synthetic signed WP-CLI fixture, never executed\n")
        cls.signature = cls.root / "official.asc"
        subprocess.run(["gpg", "--batch", "--detach-sign", "--armor", "--output",
                        str(cls.signature), str(cls.payload)], env=cls.env,
                       check=True, capture_output=True)
        cls.key = cls.root / "official.pgp"
        cls.key.write_bytes(subprocess.check_output(["gpg", "--batch", "--armor", "--export",
                                                    "releases@wp-cli.org"], env=cls.env))

    @classmethod
    def tearDownClass(cls):
        subprocess.run(["gpgconf", "--kill", "gpg-agent"], env=cls.env, capture_output=True)
        cls.private.cleanup()

    def run_case(self, scenario, public=False):
        with tempfile.TemporaryDirectory(prefix="fluxo-wp-cli-case-") as directory:
            root = Path(directory)
            target = root / "wp"
            source = self.payload.read_bytes()
            before = None
            if scenario in {"verified", "wrong_version", "bad_key", "bad_signature"}:
                target.write_bytes(source)
                target.chmod(0o755)
                before = source
            elif scenario == "damaged":
                target.write_bytes(source + b"damaged")
                before = target.read_bytes()
            elif scenario == "symlink":
                victim = root / "unrelated"
                victim.write_bytes(b"preserve unrelated content")
                target.symlink_to(victim)
            script = self.exported if public else ROOT / "install.sh"
            text = script.read_text()
            start = text.index("install_wp_cli() (")
            end = text.index("\n)\n", start) + 3
            function = text[start:end].replace("/usr/local/bin/wp", str(target))
            function = function.replace("63AF7AA15067C05616FDDD88A3A2E8F226F0BC06",
                                        "0" * 40 if scenario == "bad_key" else self.fingerprint)
            signature = self.signature
            if scenario == "bad_signature":
                signature = root / "invalid.asc"
                signature.write_bytes(b"not a signature")
            payload = self.payload
            if scenario == "bad_download":
                payload = root / "invalid.phar"
                payload.write_bytes(b"not signed")
            trace = root / "trace"
            setup = "set -Eeuo pipefail\n"
            for key, value in {"TRACE": str(trace), "PAYLOAD": str(payload),
                               "SIGNATURE": str(signature), "PUBLIC_KEY": str(self.key),
                               "WP_CLI_VERSION": RELEASE_WP_CLI_VERSION,
                               "REPORTED_VERSION": "2.11.0" if scenario == "wrong_version" else RELEASE_WP_CLI_VERSION}.items():
                setup += key + "=" + shlex.quote(value) + "\n"
            setup += r'''
curl_fetch() {
    case "$1" in
        *.asc) cp -- "$SIGNATURE" "$1";;
        *.pgp) cp -- "$PUBLIC_KEY" "$1";;
        *.phar) printf 'fetch_payload\n' >>"$TRACE"; cp -- "$PAYLOAD" "$1";;
        *) return 99;;
    esac
}
installer_report_run() {
    if [ "$1" = php ]; then
        printf 'probe\n' >>"$TRACE"
        case "${*: -1}" in --version) printf 'WP-CLI %s\n' "$REPORTED_VERSION";; esac
        return 0
    fi
    "$@"
}
fluxo_message() { :; }
atomic_install_root() {
    printf 'publish\n' >>"$TRACE"
    install -m "$3" -- "$1" "$2.new"
    mv -fT -- "$2.new" "$2"
}
'''
            result = subprocess.run(["bash", "-s"], input=setup + function + "\ninstall_wp_cli\n",
                                    text=True, capture_output=True, timeout=15)
            events = trace.read_text().splitlines() if trace.exists() else []
            failed = scenario in {"wrong_version", "bad_key", "bad_signature", "bad_download"}
            self.assertEqual(result.returncode == 0, not failed, result.stderr)
            if failed:
                self.assertNotIn("publish", events)
                if scenario != "wrong_version":
                    self.assertNotIn("probe", events)
                if before is not None:
                    self.assertEqual(target.read_bytes(), before)
            else:
                self.assertEqual(target.read_bytes(), source)
                self.assertEqual(events.count("fetch_payload"), 0 if scenario == "verified" else 1)
                self.assertEqual(events.count("publish"), 1)
                self.assertFalse(target.is_symlink())
                self.assertEqual(target.stat().st_mode & 0o777, 0o755)
                self.assertEqual(target.stat().st_nlink, 1)
            if scenario == "symlink":
                self.assertEqual(victim.read_bytes(), b"preserve unrelated content")

    def test_signed_existing_copy_and_fallbacks(self):
        for public in [False, True]:
            for scenario in ["verified", "absent", "damaged", "symlink", "wrong_version",
                             "bad_key", "bad_signature", "bad_download"]:
                with self.subTest(public=public, scenario=scenario):
                    self.run_case(scenario, public)

    def test_installer_reads_wp_cli_3_and_older_release_pins(self):
        for script in (ROOT / "install.sh", self.exported):
            text = script.read_text()
            start = text.index("load_release_installer_tool_versions() {")
            function = text[start:text.index("\n}\n", start) + 3]
            for version, accepted in ((RELEASE_WP_CLI_VERSION, True), ("2.12.0", True),
                                      ("4.0.0", False), ("3.0.1-rc.1", False)):
                with self.subTest(script=script, version=version):
                    setup = r'''
set -Eeuo pipefail
PREPARED_BINARY=fixture_candidate
fixture_candidate() {
    [ "$1" = --installer-tool-versions ] || return 1
    printf 'composer=2.10.2\ncomposer-sha256=%064d\nwp-cli=%s\n' 0 "$EMBEDDED_WP_CLI"
}
installer_report_context() { :; }
fluxo_message() { printf '%s\n' "$2" >&2; }
'''
                    result = subprocess.run(["bash", "-s"], text=True, capture_output=True, timeout=15,
                                            env=dict(os.environ, EMBEDDED_WP_CLI=version),
                                            input=setup + function + '\nload_release_installer_tool_versions\nprintf "selected=%s\\n" "$WP_CLI_VERSION"\n')
                    if accepted:
                        self.assertEqual(result.returncode, 0, result.stderr)
                        self.assertIn(f"selected={version}\n", result.stdout)
                    else:
                        self.assertNotEqual(result.returncode, 0, result.stdout)
                        self.assertIn("invalid or unsupported installer tool versions", result.stderr)


if __name__ == "__main__":
    unittest.main()
