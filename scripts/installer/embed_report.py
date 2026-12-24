#!/usr/bin/env python3
"""Keep the standalone installer bound to the reviewed reporting source."""
from pathlib import Path
import sys
import re
from install_report import DIAGNOSTIC_CAUSES
root=Path(__file__).resolve().parents[2]
source=(root/'scripts/installer/install_report.py').read_text()
start='# BEGIN INSTALLER RESULT REPORTING\n'
end='# END INSTALLER RESULT REPORTING\n'
wrapper='''installer_report_sanitize() {
    INSTALLER_REPORT_STAGE="${INSTALLER_REPORT_STAGE:-preflight}"
    INSTALLER_REPORT_STEP="${INSTALLER_REPORT_STEP:-unknown}"
    INSTALLER_REPORT_CAUSE="${INSTALLER_REPORT_CAUSE:-unknown}"
    INSTALLER_REPORT_TOOL_EXIT="${INSTALLER_REPORT_TOOL_EXIT:-}"
    INSTALLER_REPORT_HTTP_STATUS="${INSTALLER_REPORT_HTTP_STATUS:-}"
    case "$INSTALLER_REPORT_STAGE" in
        preflight|release|compatibility|repositories|packages|security|binary|runtime|service|execution|finalize|complete|cleanup) ;;
        *) INSTALLER_REPORT_STAGE=preflight ;;
    esac
    # No unvalidated context may appear in Python/sudo process arguments.
    case "$INSTALLER_REPORT_STEP" in
        unknown|package_guard|firewall_setup|database_install|redis_install|host_configuration|upgrade_snapshot|managed_daemons|installation_state|finalize|release_download|release_checksum|release_provenance|compatibility|host_preflight|php_repository|apt_indexes|package_install|composer_install|wp_cli_install|node_admission|node_snapshot|node_toolchain|python_admission|python_toolchain|binary_install|service_configuration|service_start|service_health|panel_health|scheduler_setup|cleanup) ;;
        *) INSTALLER_REPORT_STEP=unknown ;;
    esac
    case "$INSTALLER_REPORT_CAUSE" in
        @CAUSES@) ;;
        *) INSTALLER_REPORT_CAUSE=unknown ;;
    esac
    case "$INSTALLER_REPORT_TOOL_EXIT" in [1-9]|[1-9][0-9]|1[0-9][0-9]|2[0-4][0-9]|25[0-5]) ;; *) INSTALLER_REPORT_TOOL_EXIT="" ;; esac
    case "$INSTALLER_REPORT_HTTP_STATUS" in 4[0-9][0-9]|5[0-9][0-9]) ;; *) INSTALLER_REPORT_HTTP_STATUS="" ;; esac
}

installer_report_version() {
    local value="${1#v}"
    if [[ "$value" =~ ^(0|[1-9][0-9]{0,5})\\.(0|[1-9][0-9]{0,5})\\.(0|[1-9][0-9]{0,5})(-(base-|bridge-)?test\\.[1-9][0-9]{0,3})?$ ]]; then
        printf '%s' "$value"
    fi
}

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
    installer_report_sanitize
    local status="$1" original_status="$2" outcome="${INSTALLER_REPORT_OUTCOME:-}" operation error="" stage="${INSTALLER_REPORT_STAGE:-preflight}"
    local origin="${INSTALLER_REPORT_ORIGIN:-unknown}" previous target installed
    local step="${INSTALLER_REPORT_STEP:-unknown}" cause="${INSTALLER_REPORT_CAUSE:-unknown}" tool_exit="${INSTALLER_REPORT_TOOL_EXIT:-}" http_status="${INSTALLER_REPORT_HTTP_STATUS:-}"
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
    # Only directly observed command invocations may supply tool_exit.
    # The shell's EXIT status can also come from surrounding output or a signal.
    if [ "$error" = interrupted ]; then tool_exit=""; http_status=""; fi
    if [ "$error" = cleanup_failed ]; then
        step=cleanup; cause=cleanup_failed; tool_exit=""; http_status=""
    elif [ "$error" = preparation_required ]; then
        step=compatibility; cause=compatibility_required; tool_exit=""; http_status=""
    fi
    local -a reporter=(python3 -I -)
    if [ "$EUID" -ne 0 ]; then reporter=(sudo -n "${reporter[@]}"); fi
    if [ "${FLUXO_PANEL_REPORT:-}" = 1 ] && [[ "$0" =~ ^/var/lib/fluxo-panel-update/stage-[0-9]+/(verify|install)\\.sh$ ]]; then
        # No network request here. The worker verifies the installed version
        # and service first. A failed handoff must never cause a second send.
        if [ "$outcome" = failed ] && [ ! -e "$0.failure" ] && [ ! -L "$0.failure" ]; then
            case "$error" in installer_failed|preparation_required|interrupted|cleanup_failed) ;; *) error=installer_failed ;; esac
            ( trap '' XFSZ
              umask 077
              set -C
              printf '%s|%s|%s|%s|%s|%s\\n' "$stage" "$error" "$step" "$cause" "$tool_exit" "$http_status" > "$0.failure"
            ) 2>/dev/null || true
        fi
        return 0
    fi
    if [[ "$0" =~ ^/var/lib/fluxo-panel-update/stage-[0-9]+/install\\.sh$ ]]; then
        reporter+=(--wait)
    fi
    # Bound foreground interpreter/sudo startup too; the detached sender has
    # its own deadline and has already released all inherited descriptors.
    /usr/bin/timeout --signal=KILL 2 "${reporter[@]}" "$origin" "$operation" "$outcome" \\
        "$previous" "$target" "$installed" \\
        "$stage" "$error" "$status" "$step" "$cause" "$tool_exit" "$http_status" <<'PY_INSTALLER_REPORT' >/dev/null 2>&1 || true
'''
assert all(re.fullmatch(r'[a-z_]+', cause) for cause in DIAGNOSTIC_CAUSES)
wrapper=wrapper.replace('@CAUSES@','|'.join(sorted(DIAGNOSTIC_CAUSES)))
context=(root/'scripts/installer/report_context.sh').read_text()
block=start+context+'\n'+wrapper+source+"PY_INSTALLER_REPORT\n}\n"+end
p=root/'install.sh'
text=p.read_text()
if start in text:
    a=text.index(start);b=text.index(end,a)+len(end);text=text[:a]+block+text[b:]
else:
    text=text.replace('detect_arch() {',block+'\ndetect_arch() {',1)
if '--check' in sys.argv:
    assert text==p.read_text(),'reporting embed differs'
else:
    p.write_text(text)
