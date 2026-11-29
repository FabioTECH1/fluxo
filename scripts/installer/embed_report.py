#!/usr/bin/env python3
"""Keep both standalone installers bound to the reviewed reporting source."""
from pathlib import Path
import sys
root=Path(__file__).resolve().parents[2]
source=(root/'scripts/installer/install_report.py').read_text()
start='# BEGIN INSTALLER RESULT REPORTING\n'
end='# END INSTALLER RESULT REPORTING\n'
wrapper='''installer_report_version() {
    local value="${1#v}"
    if [[ "$value" =~ ^(0|[1-9][0-9]{0,5})\\.(0|[1-9][0-9]{0,5})\\.(0|[1-9][0-9]{0,5})(-(base-|bridge-)?test\\.[1-9][0-9]{0,3})?$ ]]; then
        printf '%s' "$value"
    fi
}

installer_report_signal() {
    # Restore and forward the original signal, preserving Bash/EXIT cleanup
    # semantics. Only the report records its conventional 128+signal status.
    INSTALLER_REPORT_SIGNAL="$1"
    trap - "$1"
    kill -s "$1" "$BASHPID"
}
trap 'installer_report_signal TERM' TERM
trap 'installer_report_signal INT' INT

installer_report_result() {
    [ "${INSTALLER_REPORT_ACTIVE:-false}" = true ] || return 0
    [ "$BASHPID" = "${INSTALLER_REPORT_PID:-}" ] || return 0
    [ "${FLUXO_REPO:-}" = FabioTECH1/fluxo ] || return 0
    [ -z "${LOCAL_BINARY:-}${FLUXO_BINARY_URL:-}${MAINTENANCE_REGISTRATION_REQUEST:-}" ] || return 0
    [ "${SKIP_RELEASE_ATTESTATION:-false}" = false ] || return 0
    # CI/native qualification and custom artifacts never contact the collector.
    [ -z "${CI:-}${GITHUB_ACTIONS:-}${FLUXO_BASE_RELEASE_ACCEPTANCE:-}${FLUXO_PHP_UPDATE_VM_TEST:-}${FLUXO_NODE_UPDATE_VM_TEST:-}" ] || return 0
    command -v python3 >/dev/null 2>&1 || return 0
    [ -x /usr/bin/timeout ] || return 0
    local status="$1" original_status="$2" outcome="${INSTALLER_REPORT_OUTCOME:-}" operation error="" stage="${INSTALLER_REPORT_STAGE:-preflight}"
    local origin="${INSTALLER_REPORT_ORIGIN:-unknown}" previous target installed
    # Reconcile the initial informational observation with authenticated base
    # admission. Unknown observations are never counted as existing installs.
    case "${BASE_INSTALL_MODE:-}" in
        fresh|fresh-pending) origin=fresh ;;
        bridge|base|base-recovery) origin=existing ;;
    esac
    [ "$origin" = fresh ] || [ "$origin" = existing ] || return 0
    operation="${INSTALLER_REPORT_OPERATION:-upgrade}"
    if [ "$origin" = fresh ]; then operation=fresh
    elif [ "$REINSTALL" = true ]; then operation=reinstall; fi
    case "${INSTALLER_REPORT_SIGNAL:-}" in
        TERM) status=143; original_status=143 ;;
        INT) status=130; original_status=130 ;;
    esac
    if [ "$status" -ne 0 ]; then
        outcome=failed
        error="${INSTALLER_REPORT_ERROR:-installer_failed}"
        if [ "$original_status" = 0 ]; then stage=cleanup; error=cleanup_failed
        elif [ "$status" = 130 ] || [ "$status" = 143 ]; then error=interrupted; fi
    elif [ "$outcome" = unchanged ]; then operation=verify
    elif [ "$outcome" != success ]; then return 0; fi
    previous="$(installer_report_version "${INSTALLER_REPORT_PREVIOUS:-}")"
    target="$(installer_report_version "${FLUXO_VERSION:-}")"
    installed="$(installer_report_version "${INSTALLER_REPORT_INSTALLED:-}")"
    if [ "$origin" = fresh ]; then previous=""; fi
    if [ "$outcome" = failed ]; then installed=""; fi
    local -a reporter=(python3 -I -)
    if [ "$EUID" -ne 0 ]; then reporter=(sudo -n "${reporter[@]}"); fi
    # Bound foreground interpreter/sudo startup too; the detached sender has
    # its own deadline and has already released all inherited descriptors.
    /usr/bin/timeout --signal=KILL 2 "${reporter[@]}" "$origin" "$operation" "$outcome" \\
        "$previous" "$target" "$installed" \\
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
