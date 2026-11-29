#!/usr/bin/env python3
"""Keep both standalone installers bound to the reviewed reporting source."""
from pathlib import Path
import sys
root=Path(__file__).resolve().parents[2]
source=(root/'scripts/installer/install_report.py').read_text()
start='# BEGIN INSTALLER RESULT REPORTING\n'
end='# END INSTALLER RESULT REPORTING\n'
wrapper='''installer_report_result() {
    [ "${INSTALLER_REPORT_ACTIVE:-false}" = true ] || return 0
    [ "$BASHPID" = "${INSTALLER_REPORT_PID:-}" ] || return 0
    [ "${FLUXO_REPO:-}" = FabioTECH1/fluxo ] || return 0
    [ -z "${LOCAL_BINARY:-}${FLUXO_BINARY_URL:-}${MAINTENANCE_REGISTRATION_REQUEST:-}" ] || return 0
    [ "${SKIP_RELEASE_ATTESTATION:-false}" = false ] || return 0
    # CI/native qualification and custom artifacts never contact the collector.
    [ -z "${CI:-}${GITHUB_ACTIONS:-}${FLUXO_BASE_RELEASE_ACCEPTANCE:-}${FLUXO_PHP_UPDATE_VM_TEST:-}${FLUXO_NODE_UPDATE_VM_TEST:-}" ] || return 0
    command -v python3 >/dev/null 2>&1 || return 0
    local status="$1" original_status="$2" outcome="${INSTALLER_REPORT_OUTCOME:-}" operation error="" stage="${INSTALLER_REPORT_STAGE:-preflight}"
    operation=upgrade
    if [ "$INSTALLER_REPORT_ORIGIN" = fresh ]; then operation=fresh
    elif [ "$REINSTALL" = true ]; then operation=reinstall; fi
    if [ "$status" -ne 0 ]; then
        outcome=failed
        error="${INSTALLER_REPORT_ERROR:-installer_failed}"
        if [ "$original_status" = 0 ]; then stage=cleanup; error=cleanup_failed
        elif [ "$status" = 130 ] || [ "$status" = 143 ]; then error=interrupted; fi
    elif [ "$outcome" = unchanged ]; then operation=verify
    elif [ "$outcome" != success ]; then return 0; fi
    local -a reporter=(python3 -I -)
    if [ "$EUID" -ne 0 ]; then reporter=(sudo -n "${reporter[@]}"); fi
    "${reporter[@]}" "$INSTALLER_REPORT_ORIGIN" "$operation" "$outcome" \\
        "${INSTALLER_REPORT_PREVIOUS:-}" "${FLUXO_VERSION:-}" "${INSTALLER_REPORT_INSTALLED:-}" \\
        "$stage" "$error" "$status" <<'PY_INSTALLER_REPORT' >/dev/null 2>&1 || true
'''
block=start+wrapper+source+"PY_INSTALLER_REPORT\n}\n"+end
p=root/'install.sh'
text=p.read_text()
if start in text:
    a=text.index(start);b=text.index(end,a)+len(end);text=text[:a]+block+text[b:]
else:
    text=text.replace('detect_arch() {',block+'\ndetect_arch() {',1)
if '--check' in sys.argv:
    assert text==p.read_text(),'reporting embed differs'
    assert text==(root/'ui-site/public/install.sh').read_text(),'installer copies differ'
else:
    p.write_text(text);(root/'ui-site/public/install.sh').write_text(text)
