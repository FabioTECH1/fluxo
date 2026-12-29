#!/bin/bash
set -Eeuo pipefail

ORIGINAL_INSTALLER_ARGS=("$@")
INSTALLER_RETRY_ADVICE=false
INSTALLER_REPORT_ACTIVE=false
INSTALLER_REPORT_PID="$BASHPID"
INSTALLER_REPORT_STAGE=preflight
INSTALLER_REPORT_OUTCOME=""
INSTALLER_REPORT_ERROR=installer_failed
INSTALLER_REPORT_PREVIOUS=""
INSTALLER_REPORT_ORIGIN=unknown
INSTALLER_REPORT_OPERATION=upgrade
INSTALLER_REPORT_INSTALLED=""
INSTALLER_REPORT_STEP=unknown
INSTALLER_REPORT_CAUSE=unknown
INSTALLER_REPORT_TOOL_EXIT=""
INSTALLER_REPORT_HTTP_STATUS=""
INSTALLER_REPORT_FD=""
INSTALLER_REPORT_FROZEN=false

# Human presentation only. No terminfo utilities, terminal probing commands or
# global output filters: metadata, captured values and child logs stay untouched.
# BEGIN TERMINAL PRESENTATION
fluxo_colour_enabled() {
    [ "${NO_COLOR+x}" != x ] || return 1
    case "${TERM:-}" in
        xterm|xterm-*|screen|screen-*|tmux|tmux-*|rxvt|rxvt-*|linux|ansi|vt100|foot|foot-*|alacritty|kitty|wezterm) ;;
        *) return 1 ;;
    esac
    [ -t 1 ]
}

fluxo_message() {
    local style="$1" code=""
    shift
    case "$style" in
        error) code=31 ;; warning) code=33 ;; success) code=32 ;; heading) code=1 ;;
    esac
    if [ -n "$code" ] && fluxo_colour_enabled; then
        printf '\033[%sm%s\033[0m\n' "$code" "$*"
    else
        printf '%s\n' "$*"
    fi
}
# END TERMINAL PRESENTATION

# Parse CLI flags
INSTALL_NODE=""
NODE_EXPLICIT=false
INSTALL_PYTHON=""
INSTALL_GO=false
INSTALL_RUST=false
INSTALL_REDIS=""
INSTALL_MYSQL=""
INSTALL_POSTGRES=""
HARDEN_SSH=""
SSH_HARDENING_EXPLICIT=false
MANAGEMENT_CIDR=""
LOCAL_BINARY=""
MAINTENANCE_REGISTRATION_REQUEST=""
ARTIFACT_MAINTENANCE_AUTHORITY=""
MAINTENANCE_AUTH_BINARY=""
BASE_INSTALL_MODE=""
BASE_RECOVER_FRESH=false
REINSTALL=false
MIGRATE_PHP_REPOSITORY=false
MYSQL_EXISTS=false
POSTGRES_EXISTS=false
REDIS_EXISTS=false
EXISTING_INSTALL=false
MANAGED_FLUXO_ACCOUNT=false
SSH_PORTS=""
UFW_WAS_ACTIVE=false
UFW_RULES_MANAGED_BY_INSTALLER=false
PREPARED_BINARY=""
PREPARED_CHECKSUM=""
CANDIDATE_BINARY=""
INSTALLER_APT_GUARD_DIR=""
INSTALLER_APT_ENV=()
ATTESTATION_TEMP_DIR=""
UPGRADE_BACKUP_DIR=""
SCHEDULER_LEASE_DIR=""
SCHEDULER_LEASE_PID=""
SCHEDULER_LEASE_ID=""
SCHEDULER_LEASE_BINARY=""
UPGRADE_ROLLBACK_ARMED=false
UPGRADE_SERVICE_STOPPED=false
UPGRADE_WAS_ACTIVE=false
UPGRADE_WAS_ENABLED=false
NODE_ROLLBACK_DIR=""
NODE_ROLLBACK_ARMED=false
UPGRADE_RESTART_ALLOWED=true
CONFIG_ROLLBACK_DIR=""
CONFIG_ROLLBACK_ARMED=false
DASHBOARD_SCHEME="https"
DASHBOARD_PORT="9595"
DASHBOARD_USE_HTTP=false
PANEL_DOMAIN_EXPECTED=""
PANEL_DOMAIN_HEALTH_REQUIRED=false
NODE_DAEMON_SNAPSHOT=""
DEFAULT_COMPOSER_VERSION="2.10.2"
DEFAULT_COMPOSER_SHA256="5ee7125f8a30a34d246cefdc0bc85b8a783b28f2aec968994118512350d28027"
DEFAULT_WP_CLI_VERSION="2.12.0"
COMPOSER_VERSION="$DEFAULT_COMPOSER_VERSION"
COMPOSER_SHA256="$DEFAULT_COMPOSER_SHA256"
WP_CLI_VERSION="$DEFAULT_WP_CLI_VERSION"
SKIP_RELEASE_ATTESTATION=false
MIN_ATTESTED_FLUXO_VERSION="0.4.10"
ATTESTATION_GH_VERSION="2.94.0"
ATTESTATION_GH_AMD64_SHA256="a757f1ba6db18f4de8cbadb244843a5f89bc75b5e7c6fc127d2bd77fbd12ed62"
ATTESTATION_GH_ARM64_SHA256="705a23b70b0f1b7ba4c302fdcef392ce3edaacfa7ce8e85e4d93d72ea800a538"

print_installer_retry_guidance() {
    local tag="${FLUXO_VERSION:-}" installer_path
    echo ""
    fluxo_message error "INSTALLATION PAUSED"
    echo "Let earlier work finish, then rerun this same installer."
    fluxo_message heading "Follow any recovery or review instructions above first."
    if [ "${FLUXO_REPO:-}" != FabioTECH1/fluxo ] || [ -n "${LOCAL_BINARY:-}" ] ||
       [ -n "${FLUXO_BINARY_URL:-}" ] ||
       ! [[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$ ]]; then
        echo "Use your original installer command, release source and flags."
        return 0
    fi
    installer_path="/root/fluxo-install-${tag#v}.sh"
    echo ""
    printf 'sudo curl -fsSL %q -o %q &&\n' \
        "https://fluxo.fabiotech.dev/releases/${tag}/install.sh" "$installer_path"
    printf 'sudo env FLUXO_VERSION=%q bash %q' "$tag" "$installer_path"
    if [ "${#ORIGINAL_INSTALLER_ARGS[@]}" -gt 0 ]; then
        printf ' %q' "${ORIGINAL_INSTALLER_ARGS[@]}"
    fi
    printf '\n\nSaved component choices are reused; original command flags are included above.\n'
} >&2

cleanup_installer() {
    local status=$?
    local report_normal_completion="${1:-false}"
    local report_initial_status="$status"
    local node_restore_needed=false node_rollback_failed=false
    local restored_version_output restored_version restored_panel_domain
    trap - EXIT
    set +e
    if declare -F installer_report_freeze >/dev/null; then installer_report_freeze; fi
    if [[ "$MAINTENANCE_AUTH_BINARY" == /usr/local/bin/.fluxo-maintenance-auth.* ]] && [ "$PREPARED_BINARY" = "$MAINTENANCE_AUTH_BINARY" ]; then
        sudo rm -f -- "$MAINTENANCE_AUTH_BINARY"
        PREPARED_BINARY=""
    fi
    [ -z "$PREPARED_CHECKSUM" ] || rm -f -- "$PREPARED_CHECKSUM"
    [ -z "$PREPARED_BINARY" ] || rm -f -- "$PREPARED_BINARY"
    [ -z "$ATTESTATION_TEMP_DIR" ] || rm -rf -- "$ATTESTATION_TEMP_DIR"
    if [[ "$INSTALLER_APT_GUARD_DIR" == /var/lib/fluxo/installer-apt-* ]]; then
        sudo rm -rf -- "$INSTALLER_APT_GUARD_DIR"
    fi

    if [ "$status" -ne 0 ]; then
        if [ "$NODE_ROLLBACK_ARMED" = true ] && [ -n "$NODE_DAEMON_SNAPSHOT" ] &&
           sudo test -s "$NODE_DAEMON_SNAPSHOT"; then
            node_restore_needed=true
            stop_recorded_managed_node_daemons || true
        fi
        if [ "$NODE_ROLLBACK_ARMED" = true ]; then
            sudo systemctl stop fluxo >/dev/null 2>&1 || true
            if ! rollback_node_toolchain; then
                node_rollback_failed=true
            fi
        fi
        if [ "$UPGRADE_ROLLBACK_ARMED" = true ]; then
            if ! rollback_upgrade; then
                UPGRADE_RESTART_ALLOWED=false
            fi
        elif [ "$UPGRADE_SERVICE_STOPPED" = true ] && [ "$UPGRADE_WAS_ACTIVE" = true ] && [ "$UPGRADE_RESTART_ALLOWED" = true ]; then
            echo "Restarting the unchanged Fluxo service after the interrupted upgrade..."
            if ! sudo systemctl start fluxo; then
                UPGRADE_RESTART_ALLOWED=false
            else
                restored_version_output="$(sudo /usr/local/bin/fluxo --version 2>/dev/null || true)"
                case "$restored_version_output" in
                    "fluxo version "*) restored_version="${restored_version_output#fluxo version }" ;;
                    *) restored_version="" ;;
                esac
                if [ -z "$restored_version" ] || ! wait_for_fluxo_dashboard "$restored_version" 60; then
                    fluxo_message error "ERROR: The unchanged Fluxo service did not return to a healthy state."
                    sudo systemctl stop fluxo >/dev/null 2>&1 || true
                    UPGRADE_RESTART_ALLOWED=false
                elif ! restored_panel_domain="$(read_active_panel_domain)"; then
                    fluxo_message error "ERROR: The unchanged Fluxo panel domain could not be read."
                    sudo systemctl stop fluxo >/dev/null 2>&1 || true
                    UPGRADE_RESTART_ALLOWED=false
                elif [ "$restored_panel_domain" != "$PANEL_DOMAIN_EXPECTED" ]; then
                    fluxo_message error "ERROR: The unchanged Fluxo panel-domain setting changed unexpectedly."
                    sudo systemctl stop fluxo >/dev/null 2>&1 || true
                    UPGRADE_RESTART_ALLOWED=false
                elif [ "$PANEL_DOMAIN_HEALTH_REQUIRED" = true ] && ! wait_for_fluxo_panel_domain "$restored_panel_domain" "$restored_version" 30; then
                    fluxo_message error "ERROR: The unchanged Fluxo panel domain did not return to a healthy state."
                    sudo systemctl stop fluxo >/dev/null 2>&1 || true
                    UPGRADE_RESTART_ALLOWED=false
                fi
            fi
        fi
        if [ "$node_restore_needed" = true ] && [ "$node_rollback_failed" = false ] && [ "$UPGRADE_RESTART_ALLOWED" = true ]; then
            if ! restore_recorded_managed_node_daemons; then
                fluxo_message error "ERROR: One or more previously active Node.js applications could not be restored after rollback."
            fi
        elif [ "$node_restore_needed" = true ] && [ "$node_rollback_failed" = true ]; then
            fluxo_message error "ERROR: Previously active Node.js applications remain stopped because the toolchain rollback was incomplete."
        fi
        if [ "$UPGRADE_RESTART_ALLOWED" != true ]; then
            fluxo_message error "ERROR: Fluxo remains stopped because automatic rollback could not be completed safely."
        fi
        if [ "$CONFIG_ROLLBACK_ARMED" = true ]; then
            rollback_upgrade_config || true
        fi
        local retry_runtime_flags=""
        case "$INSTALL_NODE" in
            true) retry_runtime_flags=" --node" ;;
            false) retry_runtime_flags=" --no-node" ;;
        esac
        case "$INSTALL_PYTHON" in
            true) retry_runtime_flags+=" --python" ;;
            false) retry_runtime_flags+=" --no-python" ;;
        esac
        if [ "${INSTALL_RUST:-false}" = true ]; then retry_runtime_flags+=" --rust"; fi
        if [ -n "$retry_runtime_flags" ]; then
            echo "To reuse these runtime choices, append these flags when rerunning the installer:$retry_runtime_flags" >&2
            echo "Keep any other original installation options. Selected components may not have reached their installation step." >&2
        fi
    fi
    if [ -n "$SCHEDULER_LEASE_PID" ] || [ -n "$SCHEDULER_LEASE_ID" ]; then
        if declare -F end_scheduler_installer_lease >/dev/null; then
            end_scheduler_installer_lease || status=1
        else
            fluxo_message error "ERROR: Installer lease cleanup is unavailable; retry the installer."
            status=1
        fi
    fi
    [ -z "$CANDIDATE_BINARY" ] || sudo rm -f -- "$CANDIDATE_BINARY"
    [ -z "$SCHEDULER_LEASE_BINARY" ] || sudo rm -f -- "$SCHEDULER_LEASE_BINARY"
    if [ "$status" -ne 0 ] && [ "$INSTALLER_RETRY_ADVICE" = true ]; then
        print_installer_retry_guidance
    fi
    # This optional one-shot hook runs only after all existing cleanup.
    # EXIT can run with status zero after a signal. Only an explicit ordinary
    # completion path proves successful setup; ambiguous EXIT completions are
    # deliberately unreported. Do not change cancellation or rollback behavior.
    if { [ "$status" -ne 0 ] || [ "$report_normal_completion" = true ]; } &&
       declare -F installer_report_result >/dev/null; then
        installer_report_result "$status" "$report_initial_status" || true
    fi
    # A successful current-version or recovery check can finish before bash
    # reads the whole piped script. Let curl finish writing without running
    # any remaining commands. Never wait for terminal input or delay failures.
    if [ "$status" = 0 ] && [ "$report_normal_completion" = true ] &&
       [[ $- == *s* && -p /dev/stdin ]]; then
        /usr/bin/timeout 5 /usr/bin/cat >/dev/null 2>&1 || true
    fi
    exit "$status"
}
trap cleanup_installer EXIT

# BEGIN INSTALLER RESULT REPORTING
# Reporting only. Never wrap shell functions: putting a function in an `if`
# disables errexit inside it. Use installer_report_run only at external command
# boundaries; its status belongs to that invocation, not tools nested within it.
INSTALLER_REPORT_DIR=""
INSTALLER_REPORT_ENV=()
installer_report_open() {
    # sudo closes inherited FDs. Official root runs can also receive a
    # one-line classification from a Fluxo helper, separate from its output.
    if [ "$EUID" = 0 ] && [ "${INSTALLER_REPORT_ACTIVE:-false}" = true ] &&
       INSTALLER_REPORT_DIR="$(umask 077; mktemp -d /run/fluxo-diag.XXXXXXXXXX)"; then
        INSTALLER_REPORT_ENV=("FLUXO_INSTALL_DIAG=$INSTALLER_REPORT_DIR")
    fi
    local temporary
    # An unlinked, private file shares only fixed context with subshells. No
    # terminal output or command arguments are written here. Failure is optional.
    # Do not let a caller's TMPDIR place the open/unlink sequence in an
    # attacker-owned directory. Require the standard root-owned sticky /tmp.
    [ ! -L /tmp ] && [ "$(stat -c '%u:%a' /tmp)" = 0:1777 ] || return 0
    if temporary="$(umask 077; mktemp /tmp/fluxo-install-report.XXXXXXXX)"; then
        if { exec {INSTALLER_REPORT_FD}<> "$temporary"; } 2>/dev/null; then
            if ! rm -f -- "$temporary"; then
                exec {INSTALLER_REPORT_FD}>&- || true
                INSTALLER_REPORT_FD=""
            fi
        else
            rm -f -- "$temporary" || true
            INSTALLER_REPORT_FD=""
        fi
    fi
    return 0
} 2>/dev/null

installer_report_store() {
    [ "${INSTALLER_REPORT_FROZEN:-false}" != true ] || return 0
    [ -n "${INSTALLER_REPORT_FD:-}" ] || return 0
    # Sanitize before even local storage, as well as before reporter argv.
    installer_report_sanitize
    # A caller's file-size limit must not signal the installer or skip cleanup.
    # Ignore SIGXFSZ only in this reporting subprocess; writes remain optional.
    ( trap '' XFSZ
      printf '%s|%s|%s|%s|%s\n' "$INSTALLER_REPORT_STAGE" "$INSTALLER_REPORT_STEP" \
        "$INSTALLER_REPORT_CAUSE" "$INSTALLER_REPORT_TOOL_EXIT" "$INSTALLER_REPORT_HTTP_STATUS" \
        > "/proc/self/fd/$INSTALLER_REPORT_FD"
    ) 2>/dev/null || true
    return 0
}

installer_report_context() {
    [ "${INSTALLER_REPORT_FROZEN:-false}" != true ] || return 0
    INSTALLER_REPORT_STAGE="$1" INSTALLER_REPORT_STEP="$2"
    INSTALLER_REPORT_CAUSE=unknown INSTALLER_REPORT_TOOL_EXIT="" INSTALLER_REPORT_HTTP_STATUS=""
    installer_report_store
}

installer_report_failure() {
    [ "${INSTALLER_REPORT_FROZEN:-false}" != true ] || return 0
    INSTALLER_REPORT_CAUSE="$1" INSTALLER_REPORT_TOOL_EXIT="${2:-}" INSTALLER_REPORT_HTTP_STATUS="${3:-}"
    installer_report_store
}

installer_report_curl_failure() {
    case "$1" in
        6) installer_report_failure dns_failed "$1" "$2" ;;
        7) installer_report_failure connection_failed "$1" "$2" ;;
        28) installer_report_failure timeout "$1" "$2" ;;
        35|51|58|60|77|83|90|91) installer_report_failure tls_failed "$1" "$2" ;;
        22) installer_report_failure http_error "$1" "$2" ;;
        *) installer_report_failure download_failed "$1" "$2" ;;
    esac
}

installer_report_helper_failure() {
    local status="${1:-}" fallback="$2" step cause http
    if [ -n "${INSTALLER_REPORT_DIR:-}" ] && [ -f "$INSTALLER_REPORT_DIR/result" ] &&
       [ ! -L "$INSTALLER_REPORT_DIR/result" ] &&
       IFS='|' read -r -n 128 step cause http < "$INSTALLER_REPORT_DIR/result"; then
        rm -f -- "$INSTALLER_REPORT_DIR/result" || true
        INSTALLER_REPORT_STEP="${step:-$INSTALLER_REPORT_STEP}"
        installer_report_failure "$cause" "$status" "$http"
    else
        installer_report_failure "$fallback" "$status"
    fi
    return 0
} 2>/dev/null

installer_report_run() {
    local status reason=command_failed helper=false
    if [ "${1:-}" = sudo ] && [ "${2:-}" = env ] &&
       [ -n "${INSTALLER_REPORT_DIR:-}" ] && [ "${3:-}" = "FLUXO_INSTALL_DIAG=$INSTALLER_REPORT_DIR" ]; then
        helper=true
        rm -f -- "$INSTALLER_REPORT_DIR/result" 2>/dev/null || true
    fi
    if "$@"; then
        installer_report_failure unknown
        return 0
    else
        status=$?
        case "${INSTALLER_REPORT_STEP:-}" in
            apt_indexes) reason=apt_indexes_failed ;;
            service_start) reason=service_start_failed ;;
            service_configuration|fail2ban_setup) reason=service_config_failed ;;
            firewall_setup) reason=firewall_rule_failed ;;
            wp_cli_install) if [ "$1" = gpg ] && [ "${3:-}" = --verify ]; then reason=signature_failed; fi ;;
        esac
        if [ "$helper" = true ]; then
            installer_report_helper_failure "$status" "$reason"
        else
            installer_report_failure "$reason" "$status"
        fi
        return "$status"
    fi
}

installer_report_freeze() {
    # Called before rollback/cleanup can overwrite the failed operation. Reading
    # through proc opens a new file description at offset zero, including after
    # a subshell or command substitution recorded the failure.
    if [ -n "${INSTALLER_REPORT_FD:-}" ]; then
        IFS='|' read -r INSTALLER_REPORT_STAGE INSTALLER_REPORT_STEP INSTALLER_REPORT_CAUSE \
            INSTALLER_REPORT_TOOL_EXIT INSTALLER_REPORT_HTTP_STATUS \
            < "/proc/self/fd/$INSTALLER_REPORT_FD" 2>/dev/null || true
        exec {INSTALLER_REPORT_FD}>&- || true
        INSTALLER_REPORT_FD=""
    fi
    if [[ "${INSTALLER_REPORT_DIR:-}" =~ ^/run/fluxo-diag\.[a-zA-Z0-9]{10}$ ]]; then
        rm -f -- "$INSTALLER_REPORT_DIR/result" 2>/dev/null || true
        rmdir -- "$INSTALLER_REPORT_DIR" 2>/dev/null || true
        INSTALLER_REPORT_DIR=""
        INSTALLER_REPORT_ENV=()
    fi
    INSTALLER_REPORT_FROZEN=true
    return 0
}

installer_report_sanitize() {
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
        apt_indexes|binary_install|bun|cleanup|compatibility|composer_install|corepack|database_install|fail2ban_setup|finalize|firewall_setup|go_toolchain|host_configuration|host_preflight|installation_state|managed_daemons|mariadb_install|node_admission|node_prerequisites|node_runtime|node_snapshot|node_toolchain|node_verify|package_guard|package_install|panel_health|php_cli|php_repository|pnpm|postgres_install|python_admission|python_prerequisites|python_toolchain|python_uv|python_venv|redis_install|release_checksum|release_download|release_provenance|rust_toolchain|scheduler_complete|scheduler_lease|scheduler_setup|scheduler_verify|service_configuration|service_health|service_start|ssh_setup|unknown|upgrade_snapshot|wp_cli_install|yarn) ;;
        *) INSTALLER_REPORT_STEP=unknown ;;
    esac
    case "$INSTALLER_REPORT_CAUSE" in
        access_denied|account_conflict|apt_download_failed|apt_indexes_failed|apt_install_failed|both_ports_busy|checksum_mismatch|cleanup_failed|command_failed|compatibility_required|connection_failed|dashboard_port_busy|diagnostic_port_busy|dns_failed|download_failed|execution_check|external_conflict|extract_failed|firewall_check_failed|firewall_conflict|firewall_inconsistent|firewall_rule_failed|health_connect|health_http|health_response|health_timeout|health_tls|http_error|integrity_failed|invalid_management_cidr|lease_lost|lock_failed|maintenance_active|maintenance_check|maintenance_wait|missing_command|offer_failed|operation_timeout|os_unreadable|ownership_failed|panel_unhealthy|port_check_failed|preferences_failed|prerequisites_failed|provenance_failed|read_only|recovery_failed|registry_failed|repository_setup_failed|runtime_setup|runtime_verify|scheduler_ack|scheduler_admission|scheduler_ambiguous|scheduler_backend|scheduler_history|scheduler_inactive|scheduler_journal|scheduler_library|scheduler_missing|scheduler_registration|scheduler_verify_failed|scheduler_wait|service_config_failed|service_inactive|service_start_failed|service_unhealthy|signature_failed|snapshot_failed|ssh_config_failed|ssh_key_required|ssh_port_unknown|ssh_runtime_failed|ssh_server_missing|state_failed|storage_full|sudo_failed|systemd_unavailable|terminal_required|timeout|tls_failed|ubuntu_evidence|unknown|unsupported_arch|unsupported_os|version_check) ;;
        *) INSTALLER_REPORT_CAUSE=unknown ;;
    esac
    case "$INSTALLER_REPORT_TOOL_EXIT" in [1-9]|[1-9][0-9]|1[0-9][0-9]|2[0-4][0-9]|25[0-5]) ;; *) INSTALLER_REPORT_TOOL_EXIT="" ;; esac
    case "$INSTALLER_REPORT_HTTP_STATUS" in 4[0-9][0-9]|5[0-9][0-9]) ;; *) INSTALLER_REPORT_HTTP_STATUS="" ;; esac
}

installer_report_version() {
    local value="${1#v}"
    if [[ "$value" =~ ^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})(-(base-|bridge-)?test\.[1-9][0-9]{0,3})?$ ]]; then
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
    if [ "${FLUXO_PANEL_REPORT:-}" = 1 ] && [[ "$0" =~ ^/var/lib/fluxo-panel-update/stage-[0-9]+/(verify|install)\.sh$ ]]; then
        # No network request here. The worker verifies the installed version
        # and service first. A failed handoff must never cause a second send.
        if [ "$outcome" = failed ] && [ ! -e "$0.failure" ] && [ ! -L "$0.failure" ]; then
            case "$error" in installer_failed|preparation_required|interrupted|cleanup_failed) ;; *) error=installer_failed ;; esac
            ( trap '' XFSZ
              umask 077
              set -C
              printf '%s|%s|%s|%s|%s|%s\n' "$stage" "$error" "$step" "$cause" "$tool_exit" "$http_status" > "$0.failure"
            ) 2>/dev/null || true
        fi
        return 0
    fi
    if [[ "$0" =~ ^/var/lib/fluxo-panel-update/stage-[0-9]+/install\.sh$ ]]; then
        reporter+=(--wait)
    fi
    # Bound foreground interpreter/sudo startup too; the detached sender has
    # its own deadline and has already released all inherited descriptors.
    /usr/bin/timeout --signal=KILL 2 "${reporter[@]}" "$origin" "$operation" "$outcome" \
        "$previous" "$target" "$installed" \
        "$stage" "$error" "$status" "$step" "$cause" "$tool_exit" "$http_status" <<'PY_INSTALLER_REPORT' >/dev/null 2>&1 || true
"""One bounded installer result. No daemon, retries, logs, or host identity.

This source is embedded verbatim in the standalone installer by embed_report.py.
Only fixed enums and validated versions can reach the collector.
"""
import fcntl
import ctypes
import errno
import json
import itertools
import os
import re
import signal
import stat
import sys
import uuid

ENDPOINT = 'https://fluxo-stats.fabiotech.dev/api/v1/install-report'
ID_DIRECTORY = '/var/lib/fluxo-install-reporting'
STAGES = frozenset(('preflight', 'release', 'compatibility', 'repositories',
    'packages', 'security', 'binary', 'runtime', 'service', 'execution',
    'finalize', 'complete', 'cleanup'))
ERRORS = frozenset(('installer_failed', 'preparation_required', 'interrupted', 'cleanup_failed'))
DIAGNOSTIC_STEPS = frozenset((
    'node_runtime', 'node_prerequisites', 'node_verify',
    'corepack', 'pnpm', 'yarn',
    'bun', 'python_prerequisites', 'python_venv',
    'python_uv', 'go_toolchain', 'rust_toolchain',
    'scheduler_lease', 'scheduler_verify', 'scheduler_complete',
    'mariadb_install', 'postgres_install', 'php_cli',
    'fail2ban_setup', 'ssh_setup',
    'unknown', 'release_download', 'release_checksum',
    'release_provenance', 'compatibility', 'host_preflight', 'php_repository',
    'apt_indexes', 'package_install', 'composer_install', 'wp_cli_install',
    'node_admission', 'node_snapshot', 'node_toolchain', 'python_admission',
    'python_toolchain', 'binary_install', 'service_configuration', 'service_start',
    'service_health', 'panel_health', 'scheduler_setup', 'cleanup',
    'package_guard', 'firewall_setup', 'database_install', 'redis_install',
    'host_configuration', 'upgrade_snapshot', 'managed_daemons',
    'installation_state', 'finalize'))
DIAGNOSTIC_CAUSES = frozenset((
    'health_connect', 'health_timeout', 'health_tls', 'health_http', 'health_response', 'service_inactive',
    'scheduler_journal', 'scheduler_library', 'scheduler_inactive', 'scheduler_missing', 'scheduler_ambiguous',
    'storage_full', 'access_denied', 'read_only',
    'operation_timeout', 'maintenance_wait', 'maintenance_active',
    'maintenance_check', 'lock_failed', 'lease_lost',
    'scheduler_wait', 'scheduler_ack', 'scheduler_backend',
    'scheduler_history', 'scheduler_admission', 'scheduler_verify_failed',
    'scheduler_registration', 'ubuntu_evidence', 'execution_check',
    'apt_indexes_failed', 'apt_download_failed', 'apt_install_failed',
    'prerequisites_failed', 'registry_failed', 'external_conflict',
    'runtime_setup', 'runtime_verify', 'ownership_failed',
    'extract_failed', 'integrity_failed', 'state_failed',
    'snapshot_failed', 'recovery_failed', 'offer_failed',
    'version_check', 'service_start_failed', 'service_config_failed',
    'panel_unhealthy', 'firewall_rule_failed', 'signature_failed',
    'unknown', 'download_failed', 'dns_failed',
    'connection_failed', 'timeout', 'tls_failed', 'http_error', 'checksum_mismatch',
    'provenance_failed', 'compatibility_required', 'repository_setup_failed',
    'service_unhealthy', 'cleanup_failed', 'command_failed',
    'dashboard_port_busy', 'diagnostic_port_busy', 'both_ports_busy',
    'port_check_failed', 'unsupported_os', 'os_unreadable', 'unsupported_arch',
    'systemd_unavailable', 'missing_command', 'sudo_failed', 'account_conflict',
    'invalid_management_cidr', 'preferences_failed', 'terminal_required',
    'ssh_server_missing', 'ssh_runtime_failed', 'ssh_config_failed', 'ssh_port_unknown',
    'ssh_key_required', 'firewall_check_failed', 'firewall_inconsistent',
    'firewall_conflict'))
VERSION = re.compile(r'(?:0|[1-9][0-9]{0,5})\.(?:0|[1-9][0-9]{0,5})\.(?:0|[1-9][0-9]{0,5})(?:-(?:base-|bridge-)?test\.[1-9][0-9]{0,3})?\Z')
UUID = re.compile(r'[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\Z')


def publish_id(directory_fd, temporary_name):
    """Linux atomic no-replace rename: the published ID never has two links."""
    libc = ctypes.CDLL(None, use_errno=True)
    rename = libc.renameat2
    rename.argtypes = (ctypes.c_int, ctypes.c_char_p, ctypes.c_int, ctypes.c_char_p, ctypes.c_uint)
    rename.restype = ctypes.c_int
    if rename(directory_fd, temporary_name.encode('ascii'), directory_fd, b'id', 1):
        code = ctypes.get_errno()
        if code != errno.EEXIST:
            raise OSError(code, os.strerror(code))
    os.fsync(directory_fd)


def clean_temporary_ids(directory_fd, owner):
    # This namespace is reserved for interrupted reporter writes. Never touch
    # unrelated names, links, devices or files with unexpected ownership/mode.
    with os.scandir(directory_fd) as entries:
        names = [entry.name for entry in itertools.islice(entries, 100)]
    for name in names:
        if not name.startswith('.id-') or not UUID.fullmatch(name[4:]):
            continue
        info = os.stat(name, dir_fd=directory_fd, follow_symlinks=False)
        if stat.S_ISREG(info.st_mode) and info.st_uid == owner and info.st_nlink == 1 and stat.S_IMODE(info.st_mode) == 0o600 and info.st_size <= 37:
            os.unlink(name, dir_fd=directory_fd)


def version(value):
    value = value.removeprefix('v')
    return value if VERSION.fullmatch(value) else None


def installation_id(directory=ID_DIRECTORY, owner=0):
    """Walk protected directories by fd; never follow or repair unsafe objects."""
    if not directory.startswith('/'):
        raise ValueError('absolute directory required')
    parts = directory.strip('/').split('/')
    fd = os.open('/', os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC)
    try:
        for index, part in enumerate(parts):
            if part in ('', '.', '..'):
                raise ValueError('unsafe directory')
            if index == len(parts) - 1:
                try:
                    os.mkdir(part, 0o700, dir_fd=fd)
                except FileExistsError:
                    pass
            next_fd = os.open(part, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC, dir_fd=fd)
            os.close(fd)
            fd = next_fd
            info = os.fstat(fd)
            # Test fixtures may have root-owned ancestors before an owned root.
            if info.st_uid not in (0, owner) or info.st_mode & 0o022:
                raise ValueError('unprotected directory')
            if index == len(parts) - 1 and (info.st_uid != owner or info.st_mode & 0o077):
                raise ValueError('unprotected reporting directory')
        # Only the reporting directory is locked; never a Fluxo maintenance lock.
        fcntl.flock(fd, fcntl.LOCK_EX)
        clean_temporary_ids(fd, owner)
        try:
            read_fd = os.open('id', os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK, dir_fd=fd)
        except FileNotFoundError:
            name = '.id-' + str(uuid.uuid4())
            temporary = os.open(name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC, 0o600, dir_fd=fd)
            try:
                body = (str(uuid.uuid4()) + '\n').encode('ascii')
                if os.write(temporary, body) != len(body):
                    raise OSError('short reporting identity write')
                os.fsync(temporary)
                publish_id(fd, name)
            finally:
                os.close(temporary)
                try:
                    os.unlink(name, dir_fd=fd)
                except FileNotFoundError:
                    pass
            read_fd = os.open('id', os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK, dir_fd=fd)
        try:
            info = os.fstat(read_fd)
            if not stat.S_ISREG(info.st_mode) or info.st_uid != owner or info.st_nlink != 1 or stat.S_IMODE(info.st_mode) != 0o600 or info.st_size != 37:
                raise ValueError('unsafe reporting id')
            value = os.read(read_fd, 38).decode('ascii').removesuffix('\n')
            if not UUID.fullmatch(value):
                raise ValueError('invalid reporting id')
            return value
        finally:
            os.close(read_fd)
    finally:
        os.close(fd)


def report(args, identity):
    if len(args) not in (9, 13) or not UUID.fullmatch(identity):
        raise ValueError('invalid reporting arguments')
    origin, operation, outcome, previous, target, installed, stage, error, status = args[:9]
    if origin not in ('fresh', 'existing') or operation not in ('fresh', 'upgrade', 'reinstall', 'verify') or outcome not in ('success', 'failed', 'unchanged'):
        raise ValueError('invalid result')
    if stage not in STAGES or error and error not in ERRORS or not status.isdecimal() or not 0 <= int(status) <= 255:
        raise ValueError('invalid stage or status')
    previous, target, installed = version(previous), version(target), version(installed)
    if outcome == 'failed':
        if int(status) == 0 or not error:
            raise ValueError('invalid failure')
        installed = None  # A failed attempt never proves the target was installed.
    elif int(status) != 0 or error or not installed:
        raise ValueError('unverified completion')
    if origin == 'fresh' and previous is not None or operation == 'fresh' and origin != 'fresh' or outcome == 'unchanged' and origin != 'existing':
        raise ValueError('invalid installation state')
    result = dict(schema=1, event_id=str(uuid.uuid4()), installation_id=identity,
        origin=origin, operation=operation, outcome=outcome, previous_version=previous,
        target_version=target, installed_version=installed, stage=stage,
        error_code=error or None, exit_code=int(status))
    if len(args) == 13:
        step, cause, tool_status, http_status = args[9:]
        # Do not redact arbitrary output: accept no free text in the first place.
        if step not in DIAGNOSTIC_STEPS or cause not in DIAGNOSTIC_CAUSES:
            raise ValueError('invalid diagnostic category')
        def numeric(value, low, high):
            if value == '':
                return None
            if not re.fullmatch(r'[1-9][0-9]{0,2}', value) or not low <= int(value) <= high:
                raise ValueError('invalid diagnostic status')
            return int(value)
        diagnostic = dict(step=step, cause=cause,
            tool_exit_code=numeric(tool_status, 1, 255),
            http_status=numeric(http_status, 400, 599))
        result.update(schema=2, diagnostic=diagnostic if outcome == 'failed' else None)
    return result


def capacity(value, thresholds, labels):
    return labels[sum(value >= limit for limit in thresholds)]


def failure_context(channel):
    # Only fixed labels leave this function. Never source or execute os-release.
    result = dict(channel=channel, os='unknown', arch='unknown',
                  memory='unknown', disk='unknown')
    try:
        with open('/etc/os-release', encoding='ascii', errors='replace') as f:
            release = dict(line.split('=', 1) for line in f.read(8192).splitlines() if '=' in line)
        if release.get('ID', '').strip('"\'') == 'ubuntu':
            result['os'] = {'22.04': 'ubuntu_22', '24.04': 'ubuntu_24',
                            '26.04': 'ubuntu_26'}.get(release.get('VERSION_ID', '').strip('"\''), 'other')
        elif release.get('ID'):
            result['os'] = 'other'
    except OSError:
        pass
    try:
        result['arch'] = {'x86_64': 'amd64', 'aarch64': 'arm64'}.get(os.uname().machine, 'other')
    except OSError:
        pass
    try:
        with open('/proc/meminfo', encoding='ascii') as f:
            match = re.search(r'^MemAvailable:\s+([0-9]+) kB$', f.read(8192), re.M)
        if match:
            result['memory'] = capacity(int(match[1]), (1<<20, 2<<20, 4<<20),
                                        ('lt1', '1_2', '2_4', 'ge4'))
    except (OSError, ValueError):
        pass
    try:
        fs = os.statvfs('/')
        result['disk'] = capacity(fs.f_bavail * fs.f_frsize, (1<<30, 5<<30, 10<<30, 20<<30),
                                  ('lt1', '1_5', '5_10', '10_20', 'ge20'))
    except OSError:
        pass
    return result


def delivery(value, channel):
    if value['outcome'] != 'failed' or not value.get('diagnostic'):
        return value
    if channel not in ('installer', 'dashboard'):
        raise ValueError('invalid reporting channel')
    try:
        context = failure_context(channel)
    except Exception:
        return value  # Optional observation must never suppress a usable report.
    return dict(value, schema=3, diagnostic=dict(value['diagnostic'], context=context))


def send(value):
    # Imported after environment/FD cleanup. No environment proxy or credentials.
    import ssl
    import urllib.request

    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, req, fp, code, msg, headers, newurl):
            return None

    body = json.dumps(value, separators=(',', ':')).encode('ascii')
    if len(body) > 2048:
        return
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect(),
        urllib.request.HTTPSHandler(context=ssl.create_default_context()))
    request = urllib.request.Request(ENDPOINT, data=body, method='POST',
        headers={'Content-Type': 'application/json', 'User-Agent': 'Fluxo-Installer/1'})
    with opener.open(request, timeout=1.5):
        pass  # Never read a response body, follow redirects, or retry.


def detach(args, work=None):
    """Parent returns immediately; one detached child has a hard 3-second life."""
    if os.fork():
        return
    try:
        os.setsid()
        signal.signal(signal.SIGALRM, signal.SIG_DFL)
        signal.pthread_sigmask(signal.SIG_UNBLOCK, {signal.SIGALRM})
        signal.alarm(3)
        null = os.open(os.devnull, os.O_RDWR)
        for fd in (0, 1, 2):
            os.dup2(null, fd)
        # Enumerate actual inherited descriptors: a caller may have lowered its
        # limit after opening a maintenance-lock fd above that limit.
        for entry in os.listdir('/proc/self/fd'):
            fd = int(entry)
            if fd > 2:
                try:
                    os.close(fd)
                except OSError:
                    pass
        os.environ.clear()
        os.umask(0o077)
        os.chdir('/')
        if work is not None:
            work(args)  # Test-only callable, unreachable through installer argv/env.
        else:
            send(delivery(report(args, installation_id()), 'installer'))
    except BaseException:
        pass
    finally:
        os._exit(0)


def panel_result(args, detail, identity):
    """The worker owns the outcome. Only accept a sanitized failure classification."""
    if args[2] == 'failed' and detail:
        try:
            stage, error, step, cause, tool, http = detail.rstrip('\n').split('|')
            if error:
                return report(args[:6] + [stage, error, args[8], step, cause, tool, http], identity)
        except ValueError:
            pass  # Missing, damaged or newer diagnostics use the worker's fallback.
    return report(args, identity)


if __name__ == '__main__':
    try:
        if os.geteuid() == 0:
            if sys.argv[1:2] == ['--panel']:
                # A transient systemd service may kill detached children on exit.
                # The worker bounds this process and has already released its locks.
                args, detail = json.load(sys.stdin)
                os.environ.clear()
                send(delivery(panel_result(args, detail, installation_id()), 'dashboard'))
            elif sys.argv[1:2] == ['--wait']:
                # Older dashboard workers cannot accept a diagnostic handoff.
                os.environ.clear()
                send(delivery(report(sys.argv[2:], installation_id()), 'dashboard'))
            else:
                detach(sys.argv[1:])
    except BaseException:
        pass
PY_INSTALLER_REPORT
}
# END INSTALLER RESULT REPORTING

detect_arch() {
    case "$(uname -m)" in
        x86_64)  echo "amd64" ;;
        aarch64) echo "arm64" ;;
        *)       echo "unsupported" ;;
    esac
}

curl_fetch() {
    local destination="$1"
    local url="$2"
    local max_time="${3:-300}"
    local status http_code config_url
    # The configured URL may contain credentials in any component. Never pass it
    # to another process in argv or echo it (including curl's error text).
    config_url="${url//\\/\\\\}"
    config_url="${config_url//\"/\\\"}"
    config_url="${config_url//$'\r'/\\r}"
    config_url="${config_url//$'\n'/\\n}"
    config_url="${config_url//$'\t'/\\t}"
    config_url="${config_url//$'\v'/\\v}"
    echo "Downloading installation file..." >&2
    # --disable must be first: a local curlrc must not enable URL tracing.
    # Keep TLS verification, redirects, retries, proxy/CA environment and limits.
    if http_code="$(curl --disable --fail --silent --location \
        --retry 3 --retry-all-errors --retry-delay 2 \
        --connect-timeout 10 --max-time "$max_time" \
        --write-out '%{http_code}' -o "$destination" --config - \
        <<< "url = \"$config_url\"" 2>/dev/null)"; then
        installer_report_failure unknown
        return 0
    else
        status=$?
    fi
    installer_report_curl_failure "$status" "$http_code"
    fluxo_message error "ERROR: Installation file download failed after retries (curl exit $status, HTTP $http_code)." >&2
    echo "Check connectivity from this server and retry. The downloaded file will not be installed without verification." >&2
    return "$status"
}

php_ppa_configured() {
    # Use APT's parser for active .list and deb822 .sources entries. Merely
    # finding a filename or a commented/disabled entry is not sufficient.
    sudo /usr/bin/python3 - <<'PY_APT'
import sys
from urllib.parse import urlsplit

try:
    import apt_pkg
    codename = ""
    with open("/etc/os-release") as release:
        for line in release:
            if line.startswith("VERSION_CODENAME="):
                codename = line.split("=", 1)[1].strip().strip('"').strip("'")
    if not codename:
        raise ValueError("Ubuntu release codename is unavailable")
    apt_pkg.init()
    sources = apt_pkg.SourceList()
    sources.read_main_list()
    for source in sources.list:
        uri = urlsplit(source.uri)
        if (uri.scheme in ("http", "https")
                and uri.hostname in ("ppa.launchpadcontent.net", "ppa.launchpad.net")
                and uri.path.rstrip("/") == "/ondrej/php/ubuntu"
                and source.dist == codename
                and any(index.label == "Debian Package Index" for index in source.index_files)):
            sys.exit(0)
except Exception as error:
    print(f"ERROR: Cannot inspect APT repository configuration: {error}", file=sys.stderr)
    sys.exit(2)
sys.exit(1)
PY_APT
}

ensure_php_ppa() {
    local attempt status
    if php_ppa_configured; then
        echo "Existing PHP PPA detected for this Ubuntu release; skipping Launchpad registration."
        return 0
    else
        status=$?
        [ "$status" -eq 1 ] || return "$status"
    fi
    for attempt in 1 2 3; do
        echo "Adding Ondřej Surý's PHP PPA (attempt $attempt/3)..."
        if installer_report_run sudo timeout --kill-after=10s 120s add-apt-repository --no-update -y ppa:ondrej/php; then
            return 0
        else
            status=$?
        fi
        fluxo_message warning "WARNING: PHP PPA registration failed (exit $status)." >&2
        if [ "$attempt" -lt 3 ]; then
            sleep "$((attempt * 5))"
        fi
    done
    fluxo_message error "ERROR: Could not register the PHP PPA after three attempts. Check connectivity to Launchpad from this server, then rerun the installer." >&2
    return "$status"
}

atomic_install_root() {
    local source="$1"
    local target="$2"
    local mode="$3"
    local staged
    staged="$(sudo mktemp "${target}.install.XXXXXX")"
    if ! sudo install -m "$mode" -o root -g root "$source" "$staged" ||
       ! sudo mv -f "$staged" "$target"; then
        sudo rm -f -- "$staged"
        return 1
    fi
    return 0
}

ensure_openssh_runtime_directory() {
    local runtime_dir="/run/sshd" metadata
    if sudo test -L "$runtime_dir"; then
        fluxo_message error "ERROR: Refusing to repair symlinked OpenSSH runtime directory $runtime_dir."
        return 1
    fi
    if sudo test -e "$runtime_dir" && ! sudo test -d "$runtime_dir"; then
        fluxo_message error "ERROR: Refusing to replace non-directory OpenSSH runtime path $runtime_dir."
        return 1
    fi
    if sudo test -d "$runtime_dir"; then
        return 0
    fi
    if ! sudo install -d -m 0755 -o root -g root "$runtime_dir"; then
        fluxo_message error "ERROR: Unable to create the OpenSSH runtime directory $runtime_dir."
        return 1
    fi
    if ! metadata="$(sudo stat -Lc '%U:%G:%a' "$runtime_dir" 2>/dev/null)" || [ "$metadata" != "root:root:755" ]; then
        fluxo_message error "ERROR: OpenSSH runtime directory $runtime_dir is not root-owned with mode 0755."
        return 1
    fi
    return 0
}

snapshot_upgrade_config_file() {
    local target="$1" label="$2"
    if sudo test -L "$target"; then
        fluxo_message error "ERROR: Refusing to snapshot symlinked Fluxo configuration $target."
        return 1
    fi
    if sudo test -f "$target"; then
        sudo touch "$CONFIG_ROLLBACK_DIR/${label}.present"
        sudo cp --preserve=mode,ownership,timestamps -- "$target" "$CONFIG_ROLLBACK_DIR/$label"
    else
        sudo touch "$CONFIG_ROLLBACK_DIR/${label}.absent"
    fi
}

prepare_upgrade_config_snapshot() {
    local timestamp
    if [ "$EXISTING_INSTALL" != true ]; then
        return
    fi
    timestamp="$(date -u +%Y%m%dT%H%M%SZ)-$$"
    CONFIG_ROLLBACK_DIR="/var/lib/fluxo/config-rollbacks/$timestamp"
    sudo install -d -m 0700 -o root -g root "$CONFIG_ROLLBACK_DIR"
    if ! snapshot_upgrade_config_file /etc/sudoers.d/fluxo sudoers ||
       ! snapshot_upgrade_config_file /etc/ssh/sshd_config.d/00-fluxo-hardening.conf ssh-hardening ||
       ! snapshot_upgrade_config_file /etc/fail2ban/filter.d/fluxo-auth.conf fail2ban-filter ||
       ! snapshot_upgrade_config_file /etc/fail2ban/jail.d/fluxo-auth.conf fail2ban-jail; then
        sudo rm -rf -- "$CONFIG_ROLLBACK_DIR"
        CONFIG_ROLLBACK_DIR=""
        return 1
    fi
    CONFIG_ROLLBACK_ARMED=true
}

restore_upgrade_config_file() {
    local target="$1" label="$2" mode="$3"
    if sudo test -f "$CONFIG_ROLLBACK_DIR/${label}.present"; then
        atomic_install_root "$CONFIG_ROLLBACK_DIR/$label" "$target" "$mode"
    elif sudo test -f "$CONFIG_ROLLBACK_DIR/${label}.absent"; then
        sudo rm -f -- "$target"
    else
        return 1
    fi
}

rollback_upgrade_config() {
    local restore_failed=false
    echo "Restoring pre-upgrade security configuration..."
    restore_upgrade_config_file /etc/sudoers.d/fluxo sudoers 0440 || restore_failed=true
    restore_upgrade_config_file /etc/ssh/sshd_config.d/00-fluxo-hardening.conf ssh-hardening 0644 || restore_failed=true
    restore_upgrade_config_file /etc/fail2ban/filter.d/fluxo-auth.conf fail2ban-filter 0644 || restore_failed=true
    restore_upgrade_config_file /etc/fail2ban/jail.d/fluxo-auth.conf fail2ban-jail 0644 || restore_failed=true
    sudo visudo -cf /etc/sudoers >/dev/null || restore_failed=true
    if command -v sshd >/dev/null 2>&1; then
        sudo sshd -t || restore_failed=true
        sudo systemctl reload ssh 2>/dev/null || sudo systemctl reload sshd 2>/dev/null || restore_failed=true
    fi
    if command -v fail2ban-client >/dev/null 2>&1; then
        sudo fail2ban-client -t >/dev/null || restore_failed=true
        sudo systemctl restart fail2ban >/dev/null || restore_failed=true
    fi
    if [ "$restore_failed" = true ]; then
        fluxo_message error "ERROR: Security configuration rollback was incomplete. Snapshot retained at $CONFIG_ROLLBACK_DIR."
        return 1
    fi
    CONFIG_ROLLBACK_ARMED=false
    sudo rm -rf -- "$CONFIG_ROLLBACK_DIR"
    CONFIG_ROLLBACK_DIR=""
}

commit_upgrade_config_snapshot() {
    if [ "$CONFIG_ROLLBACK_ARMED" != true ]; then
        return
    fi
    CONFIG_ROLLBACK_ARMED=false
    sudo rm -rf -- "$CONFIG_ROLLBACK_DIR" || echo "WARNING: Could not remove security configuration snapshot $CONFIG_ROLLBACK_DIR."
    CONFIG_ROLLBACK_DIR=""
}

atomic_install_root_locked() {
    local source="$1"
    local target="$2"
    local mode="$3"
    local lock_file="$4"
    local staged
    staged="$(sudo mktemp "${target}.install.XXXXXX")"
    if ! sudo install -m "$mode" -o root -g root "$source" "$staged" ||
       ! sudo /usr/bin/flock -w 120 "$lock_file" mv -f "$staged" "$target"; then
        sudo rm -f -- "$staged"
        return 1
    fi
    return 0
}

verify_checksum() {
    installer_report_context release release_checksum
    local binary="$1"
    local sums_file="$2"
    local filename="${3:-}"
    local expected actual

    if [ -n "$filename" ]; then
        expected="$(awk -v name="$filename" '$2 == name || $2 == "*" name { print $1; exit }' "$sums_file")"
    else
        expected="$(awk 'NF { print $1; exit }' "$sums_file")"
    fi
    actual="$(sha256sum "$binary" | awk '{print $1}')"
    expected="$(printf '%s' "$expected" | tr '[:upper:]' '[:lower:]')"
    if ! [[ "$expected" =~ ^[0-9a-f]{64}$ ]] || [ "$expected" != "$actual" ]; then
        installer_report_failure checksum_mismatch
        fluxo_message error "ERROR: Checksum verification FAILED!"
        echo "  Expected: $expected"
        echo "  Got:      $actual"
        return 1
    fi
    echo "Checksum verified OK."
}

local_database_server_exists() {
    local engine="$1"
    case "$engine" in
        mysql)
            [ -x /usr/sbin/mariadbd ] || [ -x /usr/sbin/mysqld ] || \
                sudo systemctl list-unit-files mariadb.service mysql.service --no-legend 2>/dev/null | grep -Eq '^(mariadb|mysql)\.service'
            ;;
        postgres)
            compgen -G '/usr/lib/postgresql/*/bin/postgres' >/dev/null || \
                sudo systemctl list-unit-files postgresql.service --no-legend 2>/dev/null | grep -q '^postgresql\.service'
            ;;
    esac
}

validate_existing_fluxo_account() {
    local passwd_entry username uid home shell home_owner
    if ! id -u fluxo >/dev/null 2>&1; then
        return
    fi

    if [ "$EXISTING_INSTALL" != true ] && [ "$MANAGED_FLUXO_ACCOUNT" != true ]; then
        installer_report_failure account_conflict
        fluxo_message error "ERROR: A system account named 'fluxo' already exists, but no existing Fluxo installation was found."
        echo "The installer will not take over or modify an unrelated account."
        exit 1
    fi

    passwd_entry="$(getent passwd fluxo)"
    IFS=: read -r username _ uid _ _ home shell <<< "$passwd_entry"
    if [ "$username" != "fluxo" ] || [ "$uid" = "0" ] || [ "$home" != "/home/fluxo" ] || [ "$shell" != "/bin/bash" ]; then
        installer_report_failure account_conflict
        fluxo_message error "ERROR: The existing fluxo account does not match Fluxo's managed account settings."
        echo "Expected a non-root account with home /home/fluxo and shell /bin/bash."
        exit 1
    fi
    if [ -d "$home" ]; then
        home_owner="$(stat -c '%U' "$home")"
        if [ "$home_owner" != "fluxo" ]; then
            installer_report_failure account_conflict
            fluxo_message error "ERROR: /home/fluxo is owned by $home_owner instead of fluxo."
            exit 1
        fi
    fi
}

validate_existing_fluxo_installation() {
    local service=/etc/systemd/system/fluxo.service
    local binary=/usr/local/bin/fluxo
    local database_path=/var/lib/fluxo/fluxo.db
    local marker=/var/lib/fluxo/.managed-system-user
    local service_owner service_mode binary_owner binary_mode database_owner database_mode
    local exec_start version_output service_exists=false artifacts_exist=false

    if sudo test -e "$marker" || sudo test -L "$marker"; then
        if sudo test -L "$marker" || ! sudo test -f "$marker" ||
           [ "$(sudo stat -c '%U:%G' "$marker")" != "root:root" ] ||
           (( (8#$(sudo stat -c '%a' "$marker") & 8#022) != 0 )); then
            fluxo_message error "ERROR: The Fluxo managed-install marker must be root-owned, regular, and not group/world writable."
            exit 1
        fi
        MANAGED_FLUXO_ACCOUNT=true
    fi

    # The authenticated base gate has already verified the exact fresh origin.
    # Provisioning interrupted before first startup is still a fresh install,
    # even when its own binary/service/empty database have been staged.
    case "$BASE_INSTALL_MODE" in
        fresh|fresh-pending) EXISTING_INSTALL=false; return 0 ;;
    esac

    if [ -e "$binary" ] || sudo test -e "$database_path" || sudo test -L "$database_path"; then
        artifacts_exist=true
    fi

    if [ ! -e "$service" ]; then
        if [ "$MANAGED_FLUXO_ACCOUNT" != true ] && [ "$artifacts_exist" = true ]; then
            fluxo_message error "ERROR: Partial Fluxo artifacts exist without a managed marker or systemd service."
            echo "Refusing to adopt an installation whose ownership cannot be established."
            exit 1
        fi
    else
        service_exists=true
        if [ -L "$service" ] || [ ! -f "$service" ]; then
            fluxo_message error "ERROR: The existing Fluxo systemd service must be a regular, non-symlink file."
            exit 1
        fi
        read -r service_owner service_mode < <(stat -c '%U:%G %a' "$service")
        if [ "$service_owner" != "root:root" ] || (( (8#$service_mode & 8#022) != 0 )); then
            fluxo_message error "ERROR: The existing Fluxo service must be root-owned and not group/world writable."
            exit 1
        fi
        exec_start="$(sudo systemctl show fluxo.service --property=ExecStart --value 2>/dev/null || true)"
        if ! [[ "$exec_start" =~ (^|[[:space:];\{])path=/usr/local/bin/fluxo([[:space:];\}]|$) ]]; then
            fluxo_message error "ERROR: The existing fluxo.service does not effectively start /usr/local/bin/fluxo."
            exit 1
        fi
    fi

    if [ -e "$binary" ] || [ -L "$binary" ]; then
        if [ ! -x "$binary" ] || [ -L "$binary" ] || [ ! -f "$binary" ]; then
            fluxo_message error "ERROR: /usr/local/bin/fluxo must be an executable, non-symlink regular file."
            exit 1
        fi
        read -r binary_owner binary_mode < <(stat -c '%U:%G %a' "$binary")
        if [ "$binary_owner" != "root:root" ] || (( (8#$binary_mode & 8#022) != 0 )); then
            fluxo_message error "ERROR: /usr/local/bin/fluxo must be root-owned and not group/world writable."
            exit 1
        fi
        version_output="$(sudo "$binary" --version 2>/dev/null || true)"
        if [[ "$version_output" != "fluxo version "* ]]; then
            fluxo_message error "ERROR: /usr/local/bin/fluxo does not identify itself as a Fluxo binary."
            exit 1
        fi
    else
        if [ "$service_exists" = true ] && [ "$MANAGED_FLUXO_ACCOUNT" != true ]; then
            fluxo_message error "ERROR: A legacy Fluxo service exists without a valid /usr/local/bin/fluxo binary."
            exit 1
        fi
    fi

    if sudo test -e "$database_path"; then
        if sudo test -L "$database_path" || ! sudo test -f "$database_path"; then
            fluxo_message error "ERROR: The existing Fluxo database must be a regular, non-symlink file."
            exit 1
        fi
        read -r database_owner database_mode < <(sudo stat -c '%U:%G %a' "$database_path")
        if [ "$database_owner" != "root:root" ] || (( (8#$database_mode & 8#022) != 0 )); then
            fluxo_message error "ERROR: The existing Fluxo database must be root-owned and not group/world writable."
            exit 1
        fi
        if ! sudo python3 -c 'import sqlite3, sys
db = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True, timeout=5)
if db.execute("PRAGMA quick_check").fetchone()[0] != "ok": raise SystemExit(1)
tables = {row[0] for row in db.execute("SELECT name FROM sqlite_master WHERE type = \"table\"")}
if not {"sites", "users"}.issubset(tables): raise SystemExit(1)' "$database_path"; then
            fluxo_message error "ERROR: The existing Fluxo SQLite database failed integrity or schema validation."
            exit 1
        fi
    elif [ "$service_exists" = true ] || { [ "$MANAGED_FLUXO_ACCOUNT" = true ] && [ "$artifacts_exist" = true ]; }; then
        fluxo_message error "ERROR: Existing Fluxo installation artifacts were found without /var/lib/fluxo/fluxo.db."
        echo "Refusing to treat a database-less installation as an upgrade because new recovery credentials could be suppressed."
        exit 1
    fi

    if [ "$service_exists" = true ] && [ "$MANAGED_FLUXO_ACCOUNT" != true ]; then
        echo "Validated a legacy Fluxo installation; it will receive the managed-install marker during upgrade."
    fi
    if [ "$service_exists" = true ] || { [ "$MANAGED_FLUXO_ACCOUNT" = true ] && [ "$artifacts_exist" = true ]; }; then
        EXISTING_INSTALL=true
    fi
}

validate_management_cidr() {
    if [ -z "$MANAGEMENT_CIDR" ]; then
        return
    fi
    if ! MANAGEMENT_CIDR="$(python3 -c 'import ipaddress, sys; print(ipaddress.ip_network(sys.argv[1], strict=False))' "$MANAGEMENT_CIDR" 2>/dev/null)"; then
        installer_report_failure invalid_management_cidr
        fluxo_message error "ERROR: --management-cidr must be an IPv4 or IPv6 CIDR, for example 203.0.113.4/32."
        exit 1
    fi
}

detect_existing_dashboard_runtime() {
    local announce="${1:-true}" parsed_environment entry value main_pid resolved_environment=""
    if [ "$EXISTING_INSTALL" != true ]; then
        return
    fi
    main_pid="$(sudo systemctl show fluxo.service --property=MainPID --value 2>/dev/null || true)"
    if [[ "$main_pid" =~ ^[1-9][0-9]*$ ]] && sudo test -r "/proc/${main_pid}/environ"; then
        if ! parsed_environment="$(sudo python3 - "$main_pid" <<'PY'
import sys

data = open(f"/proc/{sys.argv[1]}/environ", "rb").read().split(b"\0")
for item in data:
    if item.startswith((b"FLUXO_USE_HTTP=", b"FLUXO_PORT=", b"FLUXO_DATA_DIR=", b"FLUXO_ENV=")):
        print(item.decode("utf-8", "strict"))
PY
)"; then
            fluxo_message error "ERROR: Unable to inspect the running Fluxo service environment."
            exit 1
        fi
    else
        if ! parsed_environment="$(sudo python3 - <<'PY'
import glob
import shlex
import subprocess
import sys

keys = {"FLUXO_USE_HTTP", "FLUXO_PORT", "FLUXO_DATA_DIR", "FLUXO_ENV"}
values = {}

def show_property(name):
    result = subprocess.run(
        ["systemctl", "show", "fluxo.service", f"--property={name}", "--value"],
        check=False,
        capture_output=True,
        text=True,
    )
    if result.returncode != 0:
        raise RuntimeError(result.stderr.strip() or f"systemctl could not read {name}")
    return result.stdout.strip()

def collect_assignments(entries):
    for entry in entries:
        key, separator, value = entry.partition("=")
        if separator and key in keys:
            values[key] = value

try:
    collect_assignments(shlex.split(show_property("Environment")))
    environment_files = shlex.split(show_property("EnvironmentFiles"))
    index = 0
    while index < len(environment_files):
        pattern = environment_files[index]
        index += 1
        ignore_errors = False
        if index < len(environment_files) and environment_files[index].startswith("(ignore_errors="):
            ignore_errors = environment_files[index] == "(ignore_errors=yes)"
            index += 1
        paths = sorted(glob.glob(pattern))
        if not paths:
            if ignore_errors:
                continue
            raise RuntimeError(f"required systemd environment file is missing: {pattern}")
        for path in paths:
            try:
                with open(path, encoding="utf-8") as environment_file:
                    collect_assignments(shlex.split(environment_file.read(), comments=True))
            except OSError:
                if ignore_errors:
                    continue
                raise
except (OSError, RuntimeError, ValueError) as exc:
    print(exc, file=sys.stderr)
    raise SystemExit(1)

for key in ("FLUXO_USE_HTTP", "FLUXO_PORT", "FLUXO_DATA_DIR", "FLUXO_ENV"):
    if key in values:
        print(f"{key}={values[key]}")
PY
)"; then
            fluxo_message error "ERROR: Unable to parse the existing Fluxo service environment."
            exit 1
        fi
    fi
    while IFS= read -r entry; do
        case "$entry" in
            FLUXO_DATA_DIR=*)
                value="${entry#*=}"
                if [ -n "$value" ] && [ "$value" != "/var/lib/fluxo" ]; then
                    fluxo_message error "ERROR: This installer cannot upgrade a custom FLUXO_DATA_DIR. Preserve the existing service and use a reviewed manual upgrade."
                    exit 1
                fi
                ;;
            FLUXO_ENV=*)
                resolved_environment="${entry#*=}"
                if [ "${entry#*=}" != "prod" ]; then
                    fluxo_message error "ERROR: This installer requires the existing service to use FLUXO_ENV=prod."
                    exit 1
                fi
                ;;
            FLUXO_USE_HTTP=*)
                value="${entry#*=}"
                if [ "$value" = "1" ]; then
                    DASHBOARD_USE_HTTP=true
                    DASHBOARD_SCHEME="http"
                else
                    DASHBOARD_USE_HTTP=false
                    DASHBOARD_SCHEME="https"
                fi
                ;;
            FLUXO_PORT=*)
                value="${entry#*=}"
                if ! [[ "$value" =~ ^[0-9]+$ ]] || [ "$value" -lt 1 ] || [ "$value" -gt 65535 ]; then
                    fluxo_message error "ERROR: The existing Fluxo service has an invalid FLUXO_PORT value: $value"
                    exit 1
                fi
                if [ "$value" -eq 6060 ]; then
                    fluxo_message error "ERROR: FLUXO_PORT cannot use 6060 because that port is reserved for Fluxo diagnostics."
                    exit 1
                fi
                DASHBOARD_PORT="$value"
                ;;
        esac
    done <<< "$parsed_environment"
    if [ "$resolved_environment" != "prod" ]; then
        fluxo_message error "ERROR: This installer requires an explicit FLUXO_ENV=prod in the existing service; an absent value defaults to development mode."
        exit 1
    fi
    if [ "$announce" = true ]; then
        echo "Preserving Fluxo dashboard transport: ${DASHBOARD_SCHEME} on port ${DASHBOARD_PORT}."
    fi
}

read_port_listeners() {
    local port="$1"
    local listeners
    listeners="$(sudo ss -H -ltnp "sport = :${port}")" || return 1
    [ -n "$listeners" ] || return 0
    if [ "$port" = 6060 ]; then
        # pprof binds IPv4 loopback only. Let the kernel resolve wildcard and
        # dual-stack conflicts without listening or sending any requests.
        /usr/bin/python3 -I - "$listeners" <<'PY_BIND'
import errno, socket, sys
with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as probe:
    probe.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    try:
        probe.bind(("127.0.0.1", 6060))
    except OSError as error:
        if error.errno != errno.EADDRINUSE:
            raise
        print(sys.argv[1])
PY_BIND
    else
        printf '%s\n' "$listeners"
    fi
}

ensure_dashboard_ports_free() {
    local attempt dashboard_listeners="" pprof_listeners=""
    for attempt in $(seq 1 20); do
        if ! dashboard_listeners="$(read_port_listeners "$DASHBOARD_PORT")"; then
            installer_report_failure port_check_failed
            fluxo_message error "ERROR: Unable to inspect listeners on dashboard port ${DASHBOARD_PORT}."
            printf '%s\n' "$dashboard_listeners"
            return 1
        fi
        if [ "$DASHBOARD_PORT" = "6060" ]; then
            pprof_listeners="$dashboard_listeners"
        elif ! pprof_listeners="$(read_port_listeners 6060)"; then
            installer_report_failure port_check_failed
            fluxo_message error "ERROR: Unable to inspect listeners on diagnostic port 6060."
            printf '%s\n' "$pprof_listeners"
            return 1
        fi
        if [ -z "$dashboard_listeners" ] && [ -z "$pprof_listeners" ]; then
            return
        fi
        sleep 0.25
    done

    if [ -n "$dashboard_listeners" ] && [ -n "$pprof_listeners" ] && [ "$DASHBOARD_PORT" != 6060 ]; then
        installer_report_failure both_ports_busy
        fluxo_message error "ERROR: Dashboard port ${DASHBOARD_PORT} and diagnostic port 6060 are already in use."
    elif [ -n "$dashboard_listeners" ]; then
        installer_report_failure dashboard_port_busy
        fluxo_message error "ERROR: Dashboard port ${DASHBOARD_PORT} is already in use."
    else
        installer_report_failure diagnostic_port_busy
        fluxo_message error "ERROR: Diagnostic port 6060 is already in use."
    fi
    if [ -n "$dashboard_listeners" ]; then
        echo "Listener(s) on ${DASHBOARD_PORT}/tcp:"
        printf '%s\n' "$dashboard_listeners"
    fi
    if [ "$DASHBOARD_PORT" != "6060" ] && [ -n "$pprof_listeners" ]; then
        echo "Listener(s) on 6060/tcp:"
        printf '%s\n' "$pprof_listeners"
    fi
    echo "Check the service using each port above. Resolve the conflict, then rerun the installer."
    return 1
}

wait_for_fluxo_dashboard() {
    local expected_version="$1" timeout_seconds="${2:-60}"
    local deadline health_response version_response health_rc version_rc validation_rc
    DASHBOARD_HEALTH_CAUSE=service_unhealthy
    DASHBOARD_HEALTH_EXIT=""
    local -a tls_args=()
    if [ "$DASHBOARD_SCHEME" = "https" ]; then
        # Loopback verification accepts Fluxo's generated self-signed certificate.
        tls_args=(--insecure)
    fi
    deadline=$((SECONDS + timeout_seconds))
    while [ "$SECONDS" -lt "$deadline" ]; do
        # These requests must reach this host even when the installer uses a
        # proxy for downloads. Ignore curlrc redirects and proxy settings.
        health_rc=0 version_rc=0
        health_response="$(curl -q --noproxy '*' --fail --silent "${tls_args[@]}" --connect-timeout 1 --max-time 2 "${DASHBOARD_SCHEME}://127.0.0.1:${DASHBOARD_PORT}/api/v1/health" 2>/dev/null)" || health_rc=$?
        version_response="$(curl -q --noproxy '*' --fail --silent "${tls_args[@]}" --connect-timeout 1 --max-time 2 "${DASHBOARD_SCHEME}://127.0.0.1:${DASHBOARD_PORT}/api/v1/version" 2>/dev/null)" || version_rc=$?
        DASHBOARD_HEALTH_EXIT=""
        if [ "$health_rc" -ne 0 ]; then
            DASHBOARD_HEALTH_EXIT="$health_rc"
            case "$health_rc" in
                7) DASHBOARD_HEALTH_CAUSE=health_connect ;;
                28) DASHBOARD_HEALTH_CAUSE=health_timeout ;;
                35|51|58|60|77|83|90|91) DASHBOARD_HEALTH_CAUSE=health_tls ;;
                22) DASHBOARD_HEALTH_CAUSE=health_http ;;
                *) DASHBOARD_HEALTH_CAUSE=service_unhealthy ;;
            esac
        elif [ "$version_rc" -ne 0 ]; then
            DASHBOARD_HEALTH_EXIT="$version_rc"
            DASHBOARD_HEALTH_CAUSE=version_check
        elif python3 -c 'import json, sys
for index, expected in [(1, {"status":"ok"}), (2, {"version":sys.argv[3]})]:
    try:
        if json.loads(sys.argv[index]) != expected:
            sys.exit(10 + index)
    except ValueError:
        sys.exit(10 + index)' \
            "$health_response" "$version_response" "$expected_version" 2>/dev/null; then
            DASHBOARD_HEALTH_CAUSE=""
            return 0
        else
            validation_rc=$?
            case "$validation_rc" in
                11) DASHBOARD_HEALTH_CAUSE=health_response ;;
                12) DASHBOARD_HEALTH_CAUSE=version_check ;;
                *) DASHBOARD_HEALTH_CAUSE=service_unhealthy ;;
            esac
        fi
        sleep 1
    done
    return 1
}

dashboard_health_detail() {
    # Use only the final check. Never echo a server response or curl error.
    case "${DASHBOARD_HEALTH_CAUSE:-}" in
        health_connect)  echo "The installer couldn't connect to the local dashboard on port $DASHBOARD_PORT." ;;
        health_timeout)  echo "The local dashboard took too long to respond." ;;
        health_tls)      echo "The installer couldn't establish a secure connection to the local dashboard." ;;
        health_http)     echo "The local dashboard returned an HTTP error during the health check." ;;
        health_response) echo "The local dashboard returned an unexpected health response." ;;
        version_check)   echo "The dashboard responded, but the installer couldn't verify the running Fluxo version." ;;
    esac
}

read_active_panel_domain() {
    sudo python3 - /var/lib/fluxo/fluxo.db <<'PY'
import re
import sqlite3
import sys

path = sys.argv[1]
try:
    connection = sqlite3.connect(f"file:{path}?mode=ro", uri=True)
    exists = connection.execute(
        "SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'panel_domain'"
    ).fetchone()
    if not exists:
        raise SystemExit(0)
    row = connection.execute("SELECT domain FROM panel_domain WHERE id = 1").fetchone()
finally:
    try:
        connection.close()
    except NameError:
        pass

domain = row[0].strip().lower() if row and row[0] else ""
if not domain:
    raise SystemExit(0)
pattern = re.compile(r"^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$")
if not pattern.fullmatch(domain):
    print("The stored Fluxo panel domain is invalid.", file=sys.stderr)
    raise SystemExit(1)
print(domain)
PY
}

wait_for_fluxo_panel_domain() {
    local domain="$1" expected_version="$2" timeout_seconds="${3:-30}"
    local deadline health_response version_response
    deadline=$((SECONDS + timeout_seconds))
    while [ "$SECONDS" -lt "$deadline" ]; do
        health_response="$(curl -q --noproxy '*' --fail --silent --show-error --insecure \
            --resolve "${domain}:443:127.0.0.1" --connect-timeout 1 --max-time 3 \
            "https://${domain}/api/v1/health" 2>/dev/null || true)"
        version_response="$(curl -q --noproxy '*' --fail --silent --show-error --insecure \
            --resolve "${domain}:443:127.0.0.1" --connect-timeout 1 --max-time 3 \
            "https://${domain}/api/v1/version" 2>/dev/null || true)"
        if python3 -c 'import json, sys
health = json.loads(sys.argv[1])
version = json.loads(sys.argv[2])
raise SystemExit(0 if health == {"status": "ok"} and version == {"version": sys.argv[3]} else 1)' \
            "$health_response" "$version_response" "$expected_version" 2>/dev/null; then
            return 0
        fi
        sleep 1
    done
    return 1
}

warn_external_node_process_managers() {
    local findings=""
    if [ "$INSTALL_NODE" != true ]; then
        return
    fi
    if ! findings="$(sudo python3 - /var/lib/fluxo/fluxo.db <<'PY'
import os
import pwd
import sqlite3
import sys

database_path = sys.argv[1]
matches = []
for name in os.listdir("/proc"):
    if not name.isdigit() or int(name) == os.getpid():
        continue
    try:
        raw = open(f"/proc/{name}/cmdline", "rb").read()
        command = raw.replace(b"\0", b" ").decode("utf-8", "replace").strip()
        if not command:
            continue
        lowered = command.lower()
        manager = ""
        if "pm2" in lowered and ("god daemon" in lowered or "/pm2" in lowered or " pm2 " in f" {lowered} "):
            manager = "PM2"
        elif "forever" in lowered and ("forever-monitor" in lowered or "/forever" in lowered):
            manager = "Forever"
        elif "nodemon" in lowered and ("/nodemon" in lowered or " nodemon " in f" {lowered} "):
            manager = "Nodemon"
        if not manager:
            continue
        uid = os.stat(f"/proc/{name}").st_uid
        try:
            username = pwd.getpwuid(uid).pw_name
        except KeyError:
            username = str(uid)
        executable = command.split()[0]
        matches.append(f"active {manager} process: pid={name} user={username} executable={executable}")
    except (FileNotFoundError, PermissionError, ProcessLookupError):
        continue

if os.path.isfile(database_path):
    try:
        connection = sqlite3.connect(f"file:{database_path}?mode=ro", uri=True, timeout=5)
        tables = {row[0] for row in connection.execute("SELECT name FROM sqlite_master WHERE type = 'table'")}
        if "daemons" in tables:
            for daemon_id, command in connection.execute("SELECT id, COALESCE(command, '') FROM daemons"):
                lowered = command.lower()
                manager = next((label for needle, label in (("pm2", "PM2"), ("forever", "Forever"), ("nodemon", "Nodemon")) if needle in lowered), "")
                if manager:
                    matches.append(f"configured daemon {daemon_id} invokes {manager}")
        connection.close()
    except sqlite3.Error as exc:
        print(f"ERROR: Unable to inspect existing daemon commands for external Node.js managers: {exc}", file=sys.stderr)
        raise SystemExit(1)

print("\n".join(dict.fromkeys(matches)))
PY
)"; then
        fluxo_message error "ERROR: Unable to inspect external Node.js process managers."
        exit 1
    fi
    if [ -z "$findings" ]; then
        return
    fi
    echo ""
    fluxo_message warning "WARNING: External Node.js process management was detected:"
    printf '%s\n' "$findings" | sed 's/^/  /'
    echo "Fluxo will not stop, restart, repair, or change ownership for PM2, Forever, Nodemon, or their state directories."
    echo "Only Node.js application daemons created by Fluxo participate in upgrade health checks and rollback."
    echo ""
}

validate_host_platform() {
    local os_id os_version os_codename
    if [ ! -r /etc/os-release ] ||
       ! os_id="$(. /etc/os-release && printf '%s' "${ID:-}")" ||
       ! os_version="$(. /etc/os-release && printf '%s' "${VERSION_ID:-}")" ||
       ! os_codename="$(. /etc/os-release && printf '%s' "${VERSION_CODENAME:-}")" ||
       [ -z "$os_id" ] || { [ "$os_id" = ubuntu ] && [ -z "$os_version" ]; }; then
        installer_report_failure os_unreadable
        fluxo_message error "ERROR: Unable to identify this operating system. Use Ubuntu 22.04, 24.04 or 26.04 LTS."
        exit 1
    fi
    case "$os_id/$os_version/$os_codename" in
        ubuntu/22.04/jammy|ubuntu/24.04/noble|ubuntu/26.04/resolute) ;;
        *)
            installer_report_failure unsupported_os
            fluxo_message error "ERROR: Unsupported operating system: ${os_id:-unknown} ${os_version:-unknown}."
            echo "Use Ubuntu 22.04, 24.04 or 26.04 LTS."
            exit 1
            ;;
    esac
    if [ ! -d /run/systemd/system ]; then
        installer_report_failure systemd_unavailable
        fluxo_message error "ERROR: Fluxo requires a systemd-based server."
        exit 1
    fi

    if [ "$(detect_arch)" = "unsupported" ]; then
        installer_report_failure unsupported_arch
        fluxo_message error "ERROR: Unsupported architecture: $(uname -m). Fluxo supports amd64 and arm64."
        exit 1
    fi
}

# An active systemd socket can override sshd_config. Use only its TCP
# listeners, not stale configured ports. Reject ambiguous or changing units.
firewall_ssh_ports() {
    local configured="$1" socket_info
    socket_info="$(sudo systemctl show ssh.socket --property=LoadState,ActiveState,Listen)" || return 1
    /usr/bin/python3 -I - "$configured" "$socket_info" <<'PY_SOCKET'
import re, sys
configured, info = sys.argv[1:]
fields = {}
for line in info.splitlines():
    key, _, value = line.partition("=")
    fields.setdefault(key, []).append(value)
state = fields.get("ActiveState")
load = fields.get("LoadState")
if state in (["inactive"], ["failed"]) and load in (["loaded"], ["not-found"], ["masked"]):
    print(configured)
elif state == ["active"] and load == ["loaded"]:
    ports = set()
    for entry in fields.get("Listen", []):
        # systemctl may print one line per socket or several on one line.
        while entry:
            match = re.match(r"^(?:(?:\[[0-9a-fA-F:.%_-]+\]|[0-9.]+|\*):)?([0-9]+) \(Stream\)(?: +|$)", entry)
            if not match or not 1 <= int(match[1]) <= 65535:
                sys.exit(1)
            ports.add(int(match[1]))
            entry = entry[match.end():]
    if not ports:
        sys.exit(1)
    print(*sorted(ports), sep="\n")
else:
    sys.exit(1)
PY_SOCKET
}

preflight_host() {
    installer_report_context preflight host_preflight
    local required command_name needs_tty=false account_service ssh_effective
    local ufw_status ufw_config_enabled=false
    local current_version_output current_version current_panel_domain running_panel_pid
    required=(sudo curl awk grep sed sha256sum mktemp install getent stat systemctl python3 tar dpkg readlink ss timeout)
    for command_name in "${required[@]}"; do
        if ! command -v "$command_name" >/dev/null 2>&1; then
            installer_report_failure missing_command
            fluxo_message error "ERROR: Required command '$command_name' is unavailable."
            exit 1
        fi
    done
    if ! sudo -v; then
        installer_report_failure sudo_failed
        fluxo_message error "ERROR: Fluxo needs administrator access. Check that sudo works and try again."
        exit 1
    fi

    validate_host_platform

    validate_existing_fluxo_installation
    detect_existing_dashboard_runtime
    recover_runtime_before_upgrade
    installer_report_context preflight host_preflight
    validate_existing_fluxo_account
    validate_management_cidr
    if [ "$EXISTING_INSTALL" = true ]; then
        current_panel_domain="$(read_active_panel_domain)" || {
            fluxo_message error "ERROR: The active panel domain could not be read before the upgrade."
            exit 1
        }
        PANEL_DOMAIN_EXPECTED="$current_panel_domain"
    fi
    if [ "$EXISTING_INSTALL" = true ] && sudo systemctl is-active --quiet fluxo; then
        running_panel_pid="$(sudo systemctl show fluxo.service --property=MainPID --value)"
        current_version_output="$(sudo "/proc/$running_panel_pid/exe" --version 2>/dev/null || true)"
        case "$current_version_output" in
            "fluxo version "*) current_version="${current_version_output#fluxo version }" ;;
            *) current_version="" ;;
        esac
        if [ -n "$PANEL_DOMAIN_EXPECTED" ]; then
            echo "Verifying existing panel domain https://${current_panel_domain} before upgrade..."
            if [ -n "$current_version" ] && wait_for_fluxo_panel_domain "$current_panel_domain" "$current_version" 15; then
                PANEL_DOMAIN_HEALTH_REQUIRED=true
            else
                fluxo_message warning "WARNING: The existing panel domain is not healthy."
                echo "The upgrade will preserve its setting and use direct dashboard health as the recovery requirement."
            fi
        fi
    fi
    if [ "$EXISTING_INSTALL" != true ]; then
        ensure_dashboard_ports_free
    elif ! sudo systemctl is-active --quiet fluxo; then
        ensure_dashboard_ports_free
    fi

    if local_database_server_exists mysql; then
        MYSQL_EXISTS=true
    fi
    if local_database_server_exists postgres; then
        POSTGRES_EXISTS=true
    fi
    if command -v redis-server >/dev/null 2>&1; then
        REDIS_EXISTS=true
    fi

    load_installer_preferences

    if [ -z "$INSTALL_NODE" ] && ! command -v node >/dev/null 2>&1; then
        needs_tty=true
    fi
    if [ -z "$INSTALL_MYSQL" ] && [ "$MYSQL_EXISTS" != true ] && [ "$POSTGRES_EXISTS" != true ]; then
        needs_tty=true
    fi
    if [ -z "$INSTALL_REDIS" ] && [ "$REDIS_EXISTS" != true ]; then
        needs_tty=true
    fi
    if [ "$needs_tty" = true ] && ! ( : </dev/tty >/dev/tty ) 2>/dev/null; then
        installer_report_failure terminal_required
        fluxo_message error "ERROR: This installation needs interactive choices, but no terminal is available."
        echo "Use --db-engine, --redis/--no-redis, and --node/--no-node for unattended installation. Add --python to install Python application support."
        exit 1
    fi

    if [ -z "$HARDEN_SSH" ]; then
        if [ -f /etc/ssh/sshd_config.d/00-fluxo-hardening.conf ]; then
            HARDEN_SSH=true
        else
            HARDEN_SSH=false
        fi
    fi
    if ! command -v sshd >/dev/null 2>&1; then
        installer_report_failure ssh_server_missing
        fluxo_message error "ERROR: Fluxo could not find the OpenSSH server (sshd). It needs the SSH port to preserve access during firewall setup."
        echo "Check that openssh-server is installed and sshd is on the installer PATH."
        exit 1
    fi
    if [ "$HARDEN_SSH" = true ]; then
        if ! command -v ssh-keygen >/dev/null 2>&1; then
            installer_report_failure missing_command
            fluxo_message error "ERROR: --harden-ssh requires ssh-keygen to verify the root SSH key."
            exit 1
        fi
        if [ "$SSH_HARDENING_EXPLICIT" = true ] &&
           { ! sudo test -s /root/.ssh/authorized_keys || ! sudo ssh-keygen -l -f /root/.ssh/authorized_keys >/dev/null 2>&1; }; then
            installer_report_failure ssh_key_required
            fluxo_message error "ERROR: --harden-ssh requires at least one valid root authorized key."
            echo "Confirm key-based root access in a second session before enabling this option."
            exit 1
        fi
    fi

    if ! sudo test -e /run/sshd; then
        echo "OpenSSH runtime directory /run/sshd is missing; creating it before validation..."
    fi
    if ! ensure_openssh_runtime_directory; then
        installer_report_failure ssh_runtime_failed
        exit 1
    fi
    if ! ssh_effective="$(sudo sshd -T -C user=root,host=localhost,addr=127.0.0.1 2>&1)"; then
        installer_report_failure ssh_config_failed
        fluxo_message error "ERROR: Unable to evaluate the current SSH server configuration:"
        printf '%s\n' "$ssh_effective"
        echo "Keep this session open. Run sudo sshd -t and resolve any errors before retrying."
        exit 1
    fi
    SSH_PORTS="$(printf '%s\n' "$ssh_effective" | awk '$1 == "port" { print $2 }')"
    if [ -z "$SSH_PORTS" ]; then
        installer_report_failure ssh_port_unknown
        fluxo_message error "ERROR: No SSH port was reported. Check the port entries in sudo sshd -T before retrying."
        exit 1
    fi
    while IFS= read -r account_service; do
        if ! [[ "$account_service" =~ ^[0-9]+$ ]] || [ "$account_service" -lt 1 ] || [ "$account_service" -gt 65535 ]; then
            installer_report_failure ssh_port_unknown
            fluxo_message error "ERROR: sshd reported an invalid port: $account_service"
            exit 1
        fi
    done <<< "$SSH_PORTS"
    SSH_CONFIG_PORTS="$SSH_PORTS"
    if [ "$EXISTING_INSTALL" != true ] && ! SSH_PORTS="$(firewall_ssh_ports "$SSH_CONFIG_PORTS")"; then
        installer_report_failure ssh_port_unknown
        fluxo_message error "ERROR: Fluxo couldn't verify the SSH listening ports. Check sudo systemctl status ssh.socket before retrying. No firewall changes were made."
        exit 1
    fi

    if command -v ufw >/dev/null 2>&1; then
        if ! ufw_status="$(sudo env LC_ALL=C LANGUAGE=C ufw status)"; then
            installer_report_failure firewall_check_failed
            fluxo_message error "ERROR: Unable to determine UFW's effective state. No firewall changes were made."
            printf '%s\n' "$ufw_status"
            exit 1
        fi
        if sudo grep -Eq '^ENABLED=yes$' /etc/ufw/ufw.conf 2>/dev/null; then
            ufw_config_enabled=true
        fi
        case "$ufw_status" in
            "Status: active"*)
                if [ "$ufw_config_enabled" != true ]; then
                    installer_report_failure firewall_inconsistent
                    fluxo_message error "ERROR: UFW reports active, but /etc/ufw/ufw.conf does not."
                    echo "Resolve the inconsistent firewall state before installing Fluxo."
                    exit 1
                fi
                UFW_WAS_ACTIVE=true
                ;;
            "Status: inactive"*)
                if [ "$ufw_config_enabled" = true ]; then
                    installer_report_failure firewall_inconsistent
                    fluxo_message error "ERROR: UFW reports inactive while /etc/ufw/ufw.conf reports enabled."
                    echo "Resolve the inconsistent firewall state before installing Fluxo."
                    exit 1
                fi
                ;;
            *)
                installer_report_failure firewall_check_failed
                fluxo_message error "ERROR: UFW returned an unrecognized effective state. No firewall changes were made."
                printf '%s\n' "$ufw_status"
                exit 1
                ;;
        esac
    elif sudo test -e /etc/ufw/ufw.conf; then
        installer_report_failure firewall_inconsistent
        fluxo_message error "ERROR: UFW configuration exists, but the ufw command is unavailable."
        echo "Repair or remove the partial UFW installation before installing Fluxo."
        exit 1
    fi

    if [ "$UFW_WAS_ACTIVE" = true ] && [ -n "$MANAGEMENT_CIDR" ]; then
        installer_report_failure firewall_conflict
        fluxo_message error "ERROR: --management-cidr cannot safely replace rules in an existing active UFW policy."
        echo "Restrict port 9595 manually, then rerun without --management-cidr."
        exit 1
    fi
}

# Preferences record installer choices, not whether provisioning completed.
# Never source a writable shell configuration as root.
installer_preferences() {
    sudo python3 - "$@" <<'PY_INSTALLER_PREFERENCES'
import json, os, stat, sys, tempfile

ROOT = "/var/lib/fluxo-installer"
KEYS = ("node", "python", "mysql", "postgres", "redis")

def trusted(path, directory=False):
    info = os.lstat(path)
    kind = stat.S_ISDIR if directory else stat.S_ISREG
    if not kind(info.st_mode) or info.st_uid != 0 or info.st_gid != 0 or info.st_mode & 0o022 or (not directory and info.st_nlink != 1):
        raise ValueError("unsafe installer preferences path: " + path)
    return info

def identity(info):
    return (info.st_dev, info.st_ino, info.st_mode, info.st_uid, info.st_gid, info.st_nlink, info.st_size, info.st_mtime_ns, info.st_ctime_ns)

def read_preferences():
    path = ROOT + "/preferences.json"
    if not os.path.lexists(path):
        return None
    before = trusted(path)
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd) as source:
        if identity(os.fstat(source.fileno())) != identity(before) or before.st_size > 4096:
            raise ValueError("installer preferences changed or exceed the size limit")
        value = json.load(source)
        if identity(os.fstat(source.fileno())) != identity(before) or identity(os.lstat(path)) != identity(before):
            raise ValueError("installer preferences changed while reading")
    if type(value) is not dict or set(value) != {"schema", "components"} or type(value["schema"]) is not int or value["schema"] != 1:
        raise ValueError("unsupported installer preferences schema")
    choices = value["components"]
    if type(choices) is not dict or set(choices) != set(KEYS) or any(type(v) is not bool for v in choices.values()):
        raise ValueError("invalid installer component preferences")
    return choices

try:
    for ancestor in ("/", "/var", "/var/lib"):
        trusted(ancestor, True)
    exists = os.path.lexists(ROOT)
    if exists:
        trusted(ROOT, True)
    action = sys.argv[1]
    if action == "read":
        choices = read_preferences() if exists else None
        print(" ".join(str(choices[k]).lower() if choices else "-" for k in KEYS))
    elif action == "write":
        if len(sys.argv) != 7 or any(v not in ("true", "false") for v in sys.argv[2:]):
            raise ValueError("invalid installer preference arguments")
        if not exists:
            os.mkdir(ROOT, 0o700)
        trusted(ROOT, True)
        # Validate any prior record before replacing it. Atomic publication means
        # an interrupted write never truncates the previous choices.
        read_preferences()
        value = {"schema": 1, "components": dict(zip(KEYS, (v == "true" for v in sys.argv[2:])))}
        fd, temporary = tempfile.mkstemp(prefix=".preferences-", dir=ROOT)
        try:
            with os.fdopen(fd, "w") as target:
                json.dump(value, target, sort_keys=True)
                target.write("\n")
                target.flush()
                os.fsync(target.fileno())
            os.replace(temporary, ROOT + "/preferences.json")
            parent = os.open(ROOT, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
            try:
                os.fsync(parent)
            finally:
                os.close(parent)
        finally:
            if os.path.lexists(temporary):
                os.unlink(temporary)
    else:
        raise ValueError("unknown installer preferences action")
except (OSError, ValueError) as error:
    sys.exit("ERROR: Cannot safely use saved installer choices: " + str(error))
PY_INSTALLER_PREFERENCES
}

load_installer_preferences() {
    local choices saved_node saved_python saved_mysql saved_postgres saved_redis
    choices="$(installer_preferences read)" || { installer_report_failure preferences_failed; return 1; }
    read -r saved_node saved_python saved_mysql saved_postgres saved_redis <<< "$choices"
    [ -n "$INSTALL_NODE" ] || [ "$saved_node" = - ] || INSTALL_NODE="$saved_node"
    [ -n "$INSTALL_PYTHON" ] || [ "$saved_python" = - ] || INSTALL_PYTHON="$saved_python"
    [ -n "$INSTALL_MYSQL" ] || [ "$saved_mysql" = - ] || INSTALL_MYSQL="$saved_mysql"
    [ -n "$INSTALL_POSTGRES" ] || [ "$saved_postgres" = - ] || INSTALL_POSTGRES="$saved_postgres"
    [ -n "$INSTALL_REDIS" ] || [ "$saved_redis" = - ] || INSTALL_REDIS="$saved_redis"
    # Older installers did not save declined choices. Upgrades preserve installed
    # components and leave absent optional components for explicit flags/the UI.
    if [ "$EXISTING_INSTALL" = true ]; then
        if [ -z "$INSTALL_NODE" ]; then
            INSTALL_NODE=false
            if command -v node >/dev/null 2>&1; then INSTALL_NODE=true; fi
        fi
        if [ -z "$INSTALL_PYTHON" ]; then
            INSTALL_PYTHON=false
            if sudo test -f /var/lib/fluxo/python-toolchain.json; then INSTALL_PYTHON=true; fi
        fi
        INSTALL_MYSQL="${INSTALL_MYSQL:-$MYSQL_EXISTS}"
        INSTALL_POSTGRES="${INSTALL_POSTGRES:-$POSTGRES_EXISTS}"
        INSTALL_REDIS="${INSTALL_REDIS:-$REDIS_EXISTS}"
    fi
    return 0
}

installer_input_stopped() {
    installer_report_failure terminal_required
    fluxo_message error "ERROR: The terminal closed before installation choices were complete. Rerun interactively or specify the component flags."
    exit 1
}

select_optional_components() {
    echo ""
    echo "========================================="
    echo "  NODE.JS TOOLCHAIN"
    echo "========================================="
    if [ -n "$INSTALL_NODE" ]; then
        if [ "$INSTALL_NODE" = true ]; then
            echo "The complete Node.js toolchain will be installed."
        else
            echo "Skipping the Node.js toolchain."
        fi
    elif command -v node >/dev/null 2>&1; then
        INSTALL_NODE=true
        echo "Existing Node.js detected ($(node --version)); Fluxo will complete and verify the toolchain."
    else
        read -r -p "Install the Node.js toolchain (Node.js, npm, pnpm, Yarn, Corepack, and Bun)? It can also be installed later via Runtime > Node.js. (y/n): " INSTALL_NODE < /dev/tty || installer_input_stopped
        if [ "$INSTALL_NODE" = "y" ] || [ "$INSTALL_NODE" = "Y" ]; then
            INSTALL_NODE=true
        else
            INSTALL_NODE=false
        fi
    fi

    if [ -z "$INSTALL_PYTHON" ]; then
        INSTALL_PYTHON=false
        if sudo test -f /var/lib/fluxo/python-toolchain.json; then INSTALL_PYTHON=true; fi
    fi

    echo ""
    echo "========================================="
    echo "  DATABASE ENGINE SELECTION"
    echo "========================================="
    if [ -n "$INSTALL_MYSQL" ]; then
        PREFERENCE_MYSQL="$INSTALL_MYSQL"
        PREFERENCE_POSTGRES="$INSTALL_POSTGRES"
        echo "Database engine selection:"
        [ "$INSTALL_MYSQL" = true ] && echo " - MySQL / MariaDB"
        [ "$INSTALL_POSTGRES" = true ] && echo " - PostgreSQL"
        [ "$INSTALL_MYSQL" != true ] && [ "$INSTALL_POSTGRES" != true ] && echo " - None"
        if [ "$INSTALL_MYSQL" = true ] && [ "$MYSQL_EXISTS" = true ]; then
            echo "Note: MySQL / MariaDB is already installed. Skipping its installation."
            INSTALL_MYSQL=false
        fi
        if [ "$INSTALL_POSTGRES" = true ] && [ "$POSTGRES_EXISTS" = true ]; then
            echo "Note: PostgreSQL is already installed. Skipping its installation."
            INSTALL_POSTGRES=false
        fi
    elif [ "$MYSQL_EXISTS" = true ] || [ "$POSTGRES_EXISTS" = true ]; then
        echo "Existing local database server(s) detected:"
        [ "$MYSQL_EXISTS" = true ] && echo " - MySQL / MariaDB"
        [ "$POSTGRES_EXISTS" = true ] && echo " - PostgreSQL"
        PREFERENCE_MYSQL="$MYSQL_EXISTS"
        PREFERENCE_POSTGRES="$POSTGRES_EXISTS"
        INSTALL_MYSQL=false
        INSTALL_POSTGRES=false
    else
        echo "Which database engine(s) do you want to install?"
        echo "  1) MySQL (MariaDB)"
        echo "  2) PostgreSQL"
        echo "  3) Both MySQL and PostgreSQL"
        echo "  4) None (install later via GUI)"
        while true; do
            read -r -p "Choose an option (1-4): " DB_REPLY < /dev/tty || installer_input_stopped
            case "$DB_REPLY" in
                1) INSTALL_MYSQL=true; INSTALL_POSTGRES=false; break ;;
                2) INSTALL_MYSQL=false; INSTALL_POSTGRES=true; break ;;
                3) INSTALL_MYSQL=true; INSTALL_POSTGRES=true; break ;;
                4) INSTALL_MYSQL=false; INSTALL_POSTGRES=false; break ;;
                *) echo "Invalid option. Please choose 1-4." ;;
            esac
        done
    fi

    echo ""
    echo "========================================="
    echo "  REDIS"
    echo "========================================="
    PREFERENCE_MYSQL="${PREFERENCE_MYSQL:-$INSTALL_MYSQL}"
    PREFERENCE_POSTGRES="${PREFERENCE_POSTGRES:-$INSTALL_POSTGRES}"
    PREFERENCE_REDIS="${INSTALL_REDIS:-$REDIS_EXISTS}"
    if [ "$REDIS_EXISTS" = true ]; then
        echo "Redis is already installed. Skipping installation."
        INSTALL_REDIS=false
    elif [ -n "$INSTALL_REDIS" ]; then
        if [ "$INSTALL_REDIS" = true ]; then
            echo "Redis will be installed."
        else
            echo "Skipping Redis."
        fi
    else
        read -r -p "Install Redis? It can also be installed later via Runtime > Databases. (y/n): " INSTALL_REDIS < /dev/tty || installer_input_stopped
        if [ "$INSTALL_REDIS" = "y" ] || [ "$INSTALL_REDIS" = "Y" ]; then
            INSTALL_REDIS=true
        else
            INSTALL_REDIS=false
        fi
    fi
    if [ "$PREFERENCE_REDIS" = false ] && [ "$REDIS_EXISTS" != true ]; then PREFERENCE_REDIS="$INSTALL_REDIS"; fi
    installer_preferences write "$INSTALL_NODE" "$INSTALL_PYTHON" "$PREFERENCE_MYSQL" "$PREFERENCE_POSTGRES" "$PREFERENCE_REDIS"
    echo "Installer choices saved. Use component flags to change them on a later run."
    echo ""
}
while [ $# -gt 0 ]; do
    case "$1" in
        --db-engine=*)
            ENGINE="${1#*=}"
            case "$ENGINE" in
                mysql)     INSTALL_MYSQL=true;  INSTALL_POSTGRES=false ;;
                postgres)  INSTALL_MYSQL=false; INSTALL_POSTGRES=true  ;;
                both)      INSTALL_MYSQL=true;  INSTALL_POSTGRES=true  ;;
                none)      INSTALL_MYSQL=false; INSTALL_POSTGRES=false ;;
                *)
                    echo "Invalid --db-engine value: $ENGINE"
                    echo "Valid: mysql, postgres, both, none"
                    exit 1
                    ;;
            esac
            ;;
        --redis)     INSTALL_REDIS=true  ;;
        --no-redis)  INSTALL_REDIS=false ;;
        --node)      INSTALL_NODE=true; NODE_EXPLICIT=true ;;
        --no-node)   INSTALL_NODE=false  ;;
        --python)    INSTALL_PYTHON=true  ;;
        --no-python) INSTALL_PYTHON=false ;;
        --go)        INSTALL_GO=true ;;
        --rust)      INSTALL_RUST=true ;;
        --harden-ssh)    HARDEN_SSH=true;  SSH_HARDENING_EXPLICIT=true ;;
        --no-harden-ssh) HARDEN_SSH=false; SSH_HARDENING_EXPLICIT=true ;;
        --management-cidr=*)
            MANAGEMENT_CIDR="${1#*=}"
            ;;
        --local-binary=*)
            LOCAL_BINARY="${1#*=}"
            if [ -z "$LOCAL_BINARY" ]; then
                echo "Error: --local-binary requires a path."
                exit 1
            fi
            ;;
        --skip-release-attestation)
            SKIP_RELEASE_ATTESTATION=true
            ;;
        --maintenance-registration=*)
            MAINTENANCE_REGISTRATION_REQUEST="${1#*=}"
            if [ -z "$MAINTENANCE_REGISTRATION_REQUEST" ]; then
                echo "Error: --maintenance-registration requires an explicit action."
                exit 1
            fi
            ;;
        --reinstall) REINSTALL=true ;;
        --migrate-php-repository) MIGRATE_PHP_REPOSITORY=true ;;
        --help|-h)
            echo "Usage: $0 [OPTIONS]"
            echo ""
            echo "Options:"
            echo "  --db-engine=mysql|postgres|both|none"
            echo "  --redis / --no-redis"
            echo "  --node  / --no-node  Install or skip the complete Node.js toolchain"
            echo "  --python / --no-python  Install or skip optional Python app tools (skipped by default)"
            echo "  --harden-ssh / --no-harden-ssh"
            echo "  --management-cidr=CIDR  Restrict a newly configured port 9595 rule"
            echo "  --go                      Install the pinned Laravel Go compiler on a fresh installation"
            echo "  --rust                    Install the pinned Laravel Rust compiler and C linker on a fresh installation"
            echo "  --local-binary=PATH  Explicitly install a trusted local build"
            echo "  --skip-release-attestation  Trust a custom binary URL without provenance verification"
            echo "  --maintenance-registration=inspect|requalify:CORE_SHA:BACKEND_SHA|recover:UUID"
            echo "               Explicit stopped-panel task backend configuration repair"
            echo "  --reinstall  Reinstall/repair even when the selected release is already installed"
            echo "  --migrate-php-repository  Retry PHP repository setup even when this Fluxo release is installed"
            echo "  --help"
            echo ""
            echo "Environment variables:"
            echo "  FLUXO_VERSION        Release version (default: latest)"
            echo "  FLUXO_GITHUB_REPO    GitHub repo (default: FabioTECH1/fluxo)"
            echo "  FLUXO_BINARY_URL     Custom binary download URL"
            echo "  FLUXO_BINARY_SHA256_URL  SHA256 checksum URL"
            echo "  FLUXO_LOCAL_BINARY_SHA256  Required checksum for --local-binary"
            exit 0
            ;;
        *)
            echo "Unknown option: $1"
            echo "Use --help for usage."
            exit 1
            ;;
    esac
    shift
done

# BEGIN INSTALLER VERSION SUMMARY
# Informational only: this observation never authorizes installation or recovery.
installer_current_fluxo_version() {
    if ! command -v python3 >/dev/null 2>&1; then
        if [ "$EUID" -ne 0 ]; then printf '%s\n' 'Unable to determine'; return; fi
        local path
        for path in /usr/local/bin/fluxo /etc/systemd/system/fluxo.service /var/lib/fluxo/fluxo.db /var/lib/fluxo/.managed-system-user; do
            if [ -e "$path" ] || [ -L "$path" ]; then printf '%s\n' 'Unable to determine'; return; fi
        done
        printf '%s\n' 'Not installed'
        return
    fi
    local -a reader=(python3 -I -)
    if [ "$EUID" -ne 0 ]; then reader=(sudo -n "${reader[@]}"); fi
    "${reader[@]}" 2>/dev/null <<'PY_INSTALLED_FLUXO_VERSION'
import os,pathlib,re,signal,stat,subprocess
binary=pathlib.Path('/usr/local/bin/fluxo')
service=pathlib.Path('/etc/systemd/system/fluxo.service')
artifacts=(binary,service,pathlib.Path('/var/lib/fluxo/fluxo.db'),pathlib.Path('/var/lib/fluxo/.managed-system-user'))
process=None
try:
    present=[]
    for path in artifacts:
        try: path.lstat(); present.append(path)
        except FileNotFoundError: pass
    if not present:
        print('Not installed')
    else:
        for path in (binary,service):
            for parent in path.parents:
                info=parent.lstat()
                assert stat.S_ISDIR(info.st_mode) and info.st_uid==0 and not info.st_mode&0o022
            info=path.lstat()
            assert stat.S_ISREG(info.st_mode) and info.st_uid==0 and info.st_gid==0 and info.st_nlink==1 and not info.st_mode&0o022
            if path==binary: assert info.st_mode&0o111
        # A bounded, isolated metadata invocation; unexpected output is never
        # printed, and only this owned helper process group can be terminated.
        process=subprocess.Popen(['/usr/bin/timeout','--kill-after=1','5',str(binary),'--version'],stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,env={'PATH':'/usr/sbin:/usr/bin:/sbin:/bin','LANG':'C','LC_ALL':'C'},start_new_session=True)
        raw=process.stdout.read(257)
        process.stdout.close()
        code=process.wait(timeout=7)
        match=re.fullmatch(rb'fluxo version (v?(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(?:-[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?(?:\+[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?)\r?\n?',raw)
        assert code==0 and len(raw)<=256 and match
        print('v'+match.group(1).decode('ascii').removeprefix('v'))
except (OSError,AssertionError,subprocess.SubprocessError):
    print('Unable to determine')
finally:
    if process is not None and process.poll() is None:
        try: os.killpg(process.pid,signal.SIGKILL)
        except ProcessLookupError: pass
        process.wait()
PY_INSTALLED_FLUXO_VERSION
}

show_installer_current_version() {
    if [ "${FLUXO_PANEL_VERIFY_ONLY:-}" = 1 ]; then
        if [ "${FLUXO_PANEL_REPORT:-}" = 1 ] && [[ "$0" =~ ^/var/lib/fluxo-panel-update/stage-[0-9]+/verify\.sh$ ]]; then
            INSTALLER_REPORT_ORIGIN=existing
            INSTALLER_REPORT_ACTIVE=true
            installer_report_open
        fi
        return 0
    fi
    local current_version
    if ! current_version="$(installer_current_fluxo_version)" || [ -z "$current_version" ]; then
        current_version='Unable to determine'
    fi
    INSTALLER_REPORT_PREVIOUS="$current_version"
    INSTALLER_REPORT_ORIGIN=unknown
    if [ "$current_version" = 'Not installed' ]; then INSTALLER_REPORT_ORIGIN=fresh
    elif [ -n "$(installer_report_version "$current_version")" ]; then INSTALLER_REPORT_ORIGIN=existing; fi
    INSTALLER_REPORT_ACTIVE=true
    installer_report_open
    installer_report_context preflight host_preflight
    fluxo_message heading "Current Fluxo version: ${current_version}"
}
# END INSTALLER VERSION SUMMARY

show_installer_current_version

# Resolve the release before making system changes so the version announced at
# startup is the same release downloaded later in the installation.
FLUXO_REPO="${FLUXO_GITHUB_REPO:-FabioTECH1/fluxo}"
FLUXO_VERSION="${FLUXO_VERSION:-latest}"
REQUESTED_FLUXO_VERSION="$FLUXO_VERSION"
INSTALL_VERSION_LABEL="$FLUXO_VERSION"
INSTALLER_REPORT_STAGE=release
installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" release_download

if [ -n "$LOCAL_BINARY" ]; then
    if [ "$FLUXO_VERSION" = "latest" ]; then
        INSTALL_VERSION_LABEL="local binary: $LOCAL_BINARY"
    else
        INSTALL_VERSION_LABEL="$FLUXO_VERSION (local binary)"
    fi
elif [ -n "${FLUXO_BINARY_URL:-}" ]; then
    if [ "$FLUXO_VERSION" = "latest" ]; then
        INSTALL_VERSION_LABEL="custom binary"
    else
        INSTALL_VERSION_LABEL="$FLUXO_VERSION (custom binary)"
    fi
elif [ "$FLUXO_VERSION" = "latest" ] && command -v curl >/dev/null 2>&1; then
    latest_release_url="$(
        if release_response="$(curl -fsSIL --retry 3 --retry-all-errors --retry-delay 2 \
            --connect-timeout 10 --max-time 30 \
            -o /dev/null -w '%{http_code}\n%{url_effective}' \
            "https://github.com/${FLUXO_REPO}/releases/latest" 2>/dev/null)"; then
            :
        else
            release_status=$?
            installer_report_curl_failure "$release_status" "${release_response%%$'\n'*}"
        fi
        printf '%s' "${release_response#*$'\n'}"
    )"
    if [[ "$latest_release_url" =~ /releases/tag/([^/?#]+)$ ]]; then
        FLUXO_VERSION="${BASH_REMATCH[1]}"
        INSTALL_VERSION_LABEL="$FLUXO_VERSION"
    else
        fluxo_message error "ERROR: Could not determine the latest Fluxo release. No installation changes were made."
        echo "Check connectivity and retry, or explicitly select a published tag with FLUXO_VERSION."
        exit 1
    fi
fi

fluxo_message heading "Installing version:   ${INSTALL_VERSION_LABEL}"
echo ""

skip_current_fluxo_release() {
    if [ "$MIGRATE_PHP_REPOSITORY" = true ]; then return; fi
    local command_name installed_output installed_version relation panel_domain
    # Explicit local/custom artifacts and forks may share a version but differ in content.
    if [ "$REINSTALL" = true ] || [ -n "$LOCAL_BINARY" ] || [ -n "${FLUXO_BINARY_URL:-}" ] ||
       [ "$FLUXO_REPO" != FabioTECH1/fluxo ]; then
        return
    fi
    if [ "$SKIP_RELEASE_ATTESTATION" = true ]; then
        fluxo_message error "ERROR: --skip-release-attestation is only accepted with FLUXO_BINARY_URL."
        exit 1
    fi
    for command_name in sudo stat systemctl python3 curl; do
        command -v "$command_name" >/dev/null 2>&1 || return 0
    done
    installer_report_context preflight host_preflight
    sudo -v
    # Reuse the ownership, service and SQLite checks before trusting installed code.
    validate_existing_fluxo_installation
    if [ "$EXISTING_INSTALL" != true ]; then
        return
    fi
    installed_output="$(sudo /usr/local/bin/fluxo --version 2>/dev/null)" || return 0
    installed_version="${installed_output#fluxo version }"
    relation="$(python3 - "$installed_version" "${FLUXO_VERSION#v}" <<'PY'
import re
import sys

def parse(value):
    match = re.fullmatch(r"v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?", value)
    if not match:
        raise ValueError("unrecognized version")
    prerelease = match[4].split(".") if match[4] else []
    if any(part.isdigit() and len(part) > 1 and part[0] == "0" for part in prerelease):
        raise ValueError("invalid prerelease")
    return tuple(int(match[i]) for i in (1, 2, 3)), prerelease

def compare(left, right):
    if left[0] != right[0]:
        return (left[0] > right[0]) - (left[0] < right[0])
    a, b = left[1], right[1]
    if not a or not b:
        return bool(b) - bool(a)
    for x, y in zip(a, b):
        if x == y:
            continue
        if x.isdigit() and y.isdigit():
            return (int(x) > int(y)) - (int(x) < int(y))
        if x.isdigit() != y.isdigit():
            return -1 if x.isdigit() else 1
        return (x > y) - (x < y)
    return (len(a) > len(b)) - (len(a) < len(b))

try:
    print(compare(parse(sys.argv[1]), parse(sys.argv[2])))
except ValueError:
    print("unknown")
PY
)"
    # A pin selects a release identity, including build metadata, not just precedence.
    if [ "$REQUESTED_FLUXO_VERSION" != latest ] && [ "${installed_version#v}" != "${FLUXO_VERSION#v}" ]; then
        return
    fi
    if [ "$relation" != 0 ] && { [ "$REQUESTED_FLUXO_VERSION" != latest ] || [ "$relation" != 1 ]; }; then
        return
    fi
    INSTALLER_REPORT_OPERATION=verify
    installer_report_context service service_health
    if [ "$relation" = 0 ] &&
       [ "$(sudo /usr/local/bin/fluxo --installer-execution-support 2>/dev/null || true)" = 1 ] &&
       ! sudo test -e /var/lib/fluxo/execution-readers.json; then
        echo "Finishing execution reader setup for the installed release..."
        REINSTALL=true
        return
    fi
    if ! sudo systemctl is-active --quiet fluxo; then
        installer_report_failure service_inactive
        fluxo_message error "ERROR: Fluxo $installed_version is installed, but its service is not running."
        echo "Inspect fluxo.service, or repair a chosen release with an explicit FLUXO_VERSION and --reinstall."
        exit 1
    fi
    detect_existing_dashboard_runtime false
    if ! wait_for_fluxo_dashboard "$installed_version" 5; then
        # A recovery-aware installer may have staged the selected executable
        # while the old dashboard remains alive to approve the runtime repair.
        # Continue only when /proc proves the standard running panel still owns
        # a different, valid Fluxo executable; other unhealthy states refuse.
        if sudo python3 - "$installed_version" <<'PY_STAGED_PANEL'
import hashlib,pathlib,subprocess,sys
out=subprocess.check_output(['systemctl','show','fluxo.service','--property=MainPID,ControlGroup,User,ExecStart'],text=True)
p=dict(line.split('=',1) for line in out.splitlines() if '=' in line)
pid=int(p.get('MainPID','0'))
if pid<=1 or p.get('ControlGroup')!='/system.slice/fluxo.service' or p.get('User')!='root' or not p.get('ExecStart','').startswith('{ path=/usr/local/bin/fluxo ; argv[]=/usr/local/bin/fluxo ;'):raise SystemExit(1)
exe='/proc/'+str(pid)+'/exe'
version=subprocess.check_output([exe,'--version'],text=True,timeout=5).strip()
if not version.startswith('fluxo version ') or version=='fluxo version '+sys.argv[1]:raise SystemExit(1)
def file_sha256(path):
    digest=hashlib.sha256()
    with open(path,'rb') as source:
        for chunk in iter(lambda:source.read(1024*1024),b''):digest.update(chunk)
    return digest.hexdigest()
running=file_sha256(exe)
installed=file_sha256('/usr/local/bin/fluxo')
if running==installed:raise SystemExit(1)
PY_STAGED_PANEL
        then
            echo "A staged Fluxo upgrade has not finished; continuing the installer."
            INSTALLER_REPORT_OPERATION=upgrade
            return
        fi
        installer_report_failure "${DASHBOARD_HEALTH_CAUSE:-service_unhealthy}" "${DASHBOARD_HEALTH_EXIT:-}"
        fluxo_message error "ERROR: Fluxo $installed_version is installed, but dashboard health/version checks failed."
        dashboard_health_detail
        echo "Inspect fluxo.service, or repair a chosen release with an explicit FLUXO_VERSION and --reinstall."
        exit 1
    fi
    installer_report_context service panel_health
    panel_domain="$(read_active_panel_domain)" || {
        installer_report_failure state_failed
        fluxo_message error "ERROR: Could not read the installed panel-domain configuration."
        echo "For repair, select an explicit FLUXO_VERSION and use --reinstall."
        exit 1
    }
    if [ -n "$panel_domain" ] && ! wait_for_fluxo_panel_domain "$panel_domain" "$installed_version" 5; then
        installer_report_failure panel_unhealthy
        fluxo_message error "ERROR: Fluxo $installed_version is installed, but its panel domain is unhealthy."
        echo "Inspect the proxy configuration, or repair a chosen release with an explicit FLUXO_VERSION and --reinstall."
        exit 1
    fi
    if [ "$relation" = 0 ] &&
       [ "$(sudo /usr/local/bin/fluxo --installer-scheduler-support 2>/dev/null || true)" = 1 ]; then
        INSTALLED_FLUXO_VERSION="$installed_version"
        PANEL_DOMAIN_EXPECTED="$panel_domain"
        if [ -n "$panel_domain" ]; then PANEL_DOMAIN_HEALTH_REQUIRED=true; fi
        finish_installer_execution_setup
        INSTALLER_REPORT_OUTCOME=unchanged
        INSTALLER_REPORT_INSTALLED="$installed_version"
        installer_report_context complete finalize
        echo "Fluxo $installed_version is current."
        echo "Use --reinstall to change optional components or other installation choices."
        cleanup_installer true
    fi
    if [ "$relation" = 0 ]; then
        echo "Fluxo is already up to date ($installed_version; selected release $FLUXO_VERSION)."
    else
        echo "Fluxo $installed_version is newer than the latest published release $FLUXO_VERSION; leaving it unchanged."
    fi
    INSTALLER_REPORT_OUTCOME=unchanged
    INSTALLER_REPORT_INSTALLED="$installed_version"
    installer_report_context complete finalize
    echo "No packages, configuration or services were changed."
    echo "Use --reinstall to apply the selected release and optional component/configuration choices."
    echo "To repair a specific release, also pin FLUXO_VERSION to its published tag; --reinstall alone selects latest."
    cleanup_installer true
}

verify_release_bundle() {
    local verifier_log="$ATTESTATION_TEMP_DIR/verifier.stderr"
    local ipv4_log="$ATTESTATION_TEMP_DIR/verifier-ipv4.stderr"
    local status

    if installer_report_run "$@" 2>"$verifier_log"; then
        if [ -s "$verifier_log" ]; then cat "$verifier_log" >&2; fi
        return 0
    else
        status=$?
    fi

    # These errors indicate unavailable trust data rather than a failed
    # signature or release policy. Respect any configured upstream proxy.
    if [ -z "${HTTPS_PROXY:-}${https_proxy:-}${ALL_PROXY:-}${all_proxy:-}" ] &&
        grep -Fq -e 'public good verifier is not available (initialization may have failed)' \
            -e 'no valid Sigstore verifiers could be initialized' "$verifier_log"; then
        echo "Retrying the Sigstore connection over IPv4..." >&2
        # Limit address selection to the Sigstore connection made by this gh
        # process. gh still performs TLS and verifies the signed TUF metadata.
        if installer_report_run /usr/bin/python3 -I - "$@" 2>"$ipv4_log" <<'PY_ATTESTATION_IPV4'
import base64
import os
import secrets
import select
import socket
import socketserver
import subprocess
import sys
import threading

host = "tuf-repo-cdn.sigstore.dev"
password = secrets.token_hex(24)
authorization = b"Basic " + base64.b64encode(f"fluxo:{password}".encode("ascii"))


class SigstoreTunnel(socketserver.StreamRequestHandler):
    def handle(self):
        self.connection.settimeout(5)
        try:
            expected_request = f"CONNECT {host}:443 HTTP/1.1\r\n".encode("ascii")
            if self.rfile.readline(1024) != expected_request:
                return
            credential = b""
            for _ in range(16):
                line = self.rfile.readline(4096)
                if line == b"\r\n":
                    break
                if not line.endswith(b"\r\n"):
                    return
                name, _, value = line.partition(b":")
                if name.lower() == b"proxy-authorization":
                    credential = value.strip()
            else:
                return
            if not secrets.compare_digest(credential, authorization):
                return

            with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as upstream:
                upstream.settimeout(5)
                upstream.connect((socket.gethostbyname(host), 443))
                self.connection.sendall(b"HTTP/1.1 200 Connection Established\r\n\r\n")
                peers = {self.connection: upstream, upstream: self.connection}
                while readable := select.select(list(peers), [], [], 15)[0]:
                    for source in readable:
                        data = source.recv(65536)
                        if not data:
                            return
                        peers[source].sendall(data)
        except OSError:
            # An interrupted tunnel remains a network error to the verifier.
            return


class TunnelServer(socketserver.ThreadingTCPServer):
    daemon_threads = True
    slots = threading.BoundedSemaphore(8)

    def process_request(self, request, client_address):
        if not self.slots.acquire(blocking=False):
            self.shutdown_request(request)
            return
        try:
            super().process_request(request, client_address)
        except BaseException:
            self.slots.release()
            raise

    def process_request_thread(self, request, client_address):
        try:
            super().process_request_thread(request, client_address)
        finally:
            self.slots.release()


with TunnelServer(("127.0.0.1", 0), SigstoreTunnel) as server:
    port = server.server_address[1]
    env = dict(
        os.environ,
        HTTPS_PROXY=f"http://fluxo:{password}@127.0.0.1:{port}",
        NO_PROXY="tuf-repo.github.com",
    )
    threading.Thread(target=server.serve_forever, kwargs={"poll_interval": 0.1}, daemon=True).start()
    try:
        result = subprocess.run(sys.argv[1:], env=env, timeout=45, check=False)
        status = result.returncode if result.returncode >= 0 else 128 - result.returncode
    except subprocess.TimeoutExpired:
        print("Sigstore IPv4 verification timed out.", file=sys.stderr)
        status = 124
    finally:
        server.shutdown()
    sys.exit(status)
PY_ATTESTATION_IPV4
        then
            if [ -s "$ipv4_log" ]; then cat "$ipv4_log" >&2; fi
            return 0
        else
            status=$?
        fi
        cat "$ipv4_log" >&2
    fi
    cat "$verifier_log" >&2
    return "$status"
}

verify_release_attestation() {
    installer_report_context release release_provenance
    local release_version release_core gh_arch gh_sha gh_asset gh_url bundle_url actual gh_binary

    if [ -n "$LOCAL_BINARY" ]; then
        echo "Skipping release attestation for the explicitly trusted local binary."
        if [[ "${FLUXO_LOCAL_BINARY_SHA256:-}" =~ ^[0-9a-fA-F]{64}$ ]]; then ARTIFACT_MAINTENANCE_AUTHORITY=explicit-local-sha256; fi
        return
    fi
    if [ -n "${FLUXO_BINARY_URL:-}" ]; then
        if [ "$SKIP_RELEASE_ATTESTATION" != true ]; then
            fluxo_message error "ERROR: A custom FLUXO_BINARY_URL has no Fluxo release provenance to verify."
            echo "Use a published release, --local-binary, or explicitly accept this risk with --skip-release-attestation."
            exit 1
        fi
        fluxo_message warning "WARNING: Release attestation verification was explicitly disabled for the custom binary URL."
        return
    fi
    if [ "$SKIP_RELEASE_ATTESTATION" = true ]; then
        fluxo_message error "ERROR: --skip-release-attestation is only accepted with FLUXO_BINARY_URL."
        exit 1
    fi
    if [ "$FLUXO_VERSION" = "latest" ]; then
        fluxo_message error "ERROR: Could not resolve the latest Fluxo release tag required for provenance verification."
        exit 1
    fi

    release_version="${FLUXO_VERSION#v}"
    if ! [[ "$release_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z][0-9A-Za-z.-]*)?$ ]]; then
        fluxo_message error "ERROR: Invalid Fluxo release version for provenance verification: $FLUXO_VERSION"
        exit 1
    fi
    release_core="${release_version%%-*}"
    if ! dpkg --compare-versions "$release_core" ge "$MIN_ATTESTED_FLUXO_VERSION"; then
        fluxo_message warning "WARNING: Fluxo $FLUXO_VERSION predates enforced release attestations."
        echo "Its release checksum was verified, but cryptographic build provenance is unavailable."
        return
    fi

    case "$(detect_arch)" in
        amd64)
            gh_arch="amd64"
            gh_sha="$ATTESTATION_GH_AMD64_SHA256"
            ;;
        arm64)
            gh_arch="arm64"
            gh_sha="$ATTESTATION_GH_ARM64_SHA256"
            ;;
        *)
            fluxo_message error "ERROR: Unsupported architecture for release attestation verification."
            exit 1
            ;;
    esac

    if [ "$EUID" -ne 0 ]; then
        fluxo_message error "ERROR: Release provenance verification requires a root installer context. Run the reviewed installer with sudo so its verifier cannot be replaced by a caller-owned process."
        exit 1
    fi
    /usr/bin/python3 -I - <<'PY_ATTESTATION_ANCESTRY'
import pathlib,stat
for p in (pathlib.Path('/var/lib'),pathlib.Path('/var'),pathlib.Path('/')):
 s=p.lstat()
 assert stat.S_ISDIR(s.st_mode) and s.st_uid==0 and not s.st_mode&0o022,'Unsafe release-verifier ancestry'
PY_ATTESTATION_ANCESTRY
    ATTESTATION_TEMP_DIR="$(/usr/bin/mktemp -d /var/lib/.fluxo-release-verification.XXXXXXXX)"
    gh_asset="gh_${ATTESTATION_GH_VERSION}_linux_${gh_arch}.tar.gz"
    gh_url="https://github.com/cli/cli/releases/download/v${ATTESTATION_GH_VERSION}/${gh_asset}"
    bundle_url="https://github.com/${FLUXO_REPO}/releases/download/${FLUXO_VERSION}/fluxo-release-attestation.json"
    echo "Verifying cryptographic build provenance for Fluxo $FLUXO_VERSION..."
    curl_fetch "$ATTESTATION_TEMP_DIR/$gh_asset" "$gh_url" 120
    curl_fetch "$ATTESTATION_TEMP_DIR/fluxo-release-attestation.json" "$bundle_url" 60
    actual="$(/usr/bin/sha256sum "$ATTESTATION_TEMP_DIR/$gh_asset" | awk '{print $1}')"
    if [ "$actual" != "$gh_sha" ]; then
        installer_report_failure checksum_mismatch
        fluxo_message error "ERROR: The pinned GitHub attestation verifier checksum did not match."
        echo "  Expected: $gh_sha"
        echo "  Got:      $actual"
        exit 1
    fi
    installer_report_run /usr/bin/tar -xzf "$ATTESTATION_TEMP_DIR/$gh_asset" -C "$ATTESTATION_TEMP_DIR"
    gh_binary="$ATTESTATION_TEMP_DIR/gh_${ATTESTATION_GH_VERSION}_linux_${gh_arch}/bin/gh"
    if [ ! -x "$gh_binary" ]; then
        fluxo_message error "ERROR: The pinned GitHub attestation verifier archive was incomplete."
        exit 1
    fi
    if GH_CONFIG_DIR="$ATTESTATION_TEMP_DIR/config" GH_PROMPT_DISABLED=1 verify_release_bundle "$gh_binary" attestation verify \
        "$PREPARED_BINARY" \
        --repo "$FLUXO_REPO" \
        --bundle "$ATTESTATION_TEMP_DIR/fluxo-release-attestation.json" \
        --signer-workflow "$FLUXO_REPO/.github/workflows/release.yml" \
        --source-ref "refs/tags/$FLUXO_VERSION" \
        --deny-self-hosted-runners >/dev/null; then
        :
    else
        installer_report_failure provenance_failed "$INSTALLER_REPORT_TOOL_EXIT"
        fluxo_message error "ERROR: Fluxo release provenance verification failed. The candidate was not executed."
        exit 1
    fi
    ARTIFACT_MAINTENANCE_AUTHORITY=verified-release
    echo "Fluxo release provenance verified against GitHub's signed attestation and transparency log."
    rm -rf -- "$ATTESTATION_TEMP_DIR"
    ATTESTATION_TEMP_DIR=""
}

# The worker checks the latest offer again before installation. Only a
# numbered test build can verify a later test in its own release series.
panel_release_allowed() {
    local from="$1" target="$2"
    [[ "$target" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] && return 0
    [[ "$from" =~ ^[0-9]+\.[0-9]+\.[0-9]+-test\.[1-9][0-9]*$ ]] &&
        [[ "$target" =~ ^v[0-9]+\.[0-9]+\.[0-9]+-test\.[1-9][0-9]*$ ]] &&
        [[ "${target%-test.*}" = "v${from%-test.*}" ]] &&
        dpkg --compare-versions "${target##*.}" gt "${from##*.}"
}

# Only the installed worker uses this entry point, with a clean environment.
# Verify the downloaded installer as data before it can run as root.
if [ "${FLUXO_PANEL_VERIFY_ONLY:-}" = 1 ]; then
    [[ "$EUID" = 0 && "$FLUXO_REPO" = FabioTECH1/fluxo ]]
    panel_release_allowed "${FLUXO_PANEL_FROM:-}" "$FLUXO_VERSION" || {
        echo "ERROR: Release is outside the installed panel update channel." >&2
        exit 1
    }
    [[ -z "$LOCAL_BINARY" && -z "${FLUXO_BINARY_URL:-}" && "$SKIP_RELEASE_ATTESTATION" = false ]]
    [[ "$FLUXO_PANEL_STAGE" =~ ^/var/lib/fluxo-panel-update/stage-[0-9]+$ ]]
    for directory in /var/lib/fluxo-panel-update "$FLUXO_PANEL_STAGE"; do
        [[ -d "$directory" && ! -L "$directory" && "$(stat -c '%u:%g:%a' "$directory")" = 0:0:700 ]]
    done
    PREPARED_BINARY="$FLUXO_PANEL_STAGE/download"
    [[ ! -e "$PREPARED_BINARY" && ! -L "$PREPARED_BINARY" ]]
    curl_fetch "$PREPARED_BINARY" "https://github.com/$FLUXO_REPO/releases/download/$FLUXO_VERSION/install.sh" 90
    verify_release_attestation
    [[ "$ARTIFACT_MAINTENANCE_AUTHORITY" = verified-release ]]
    mv -T -- "$PREPARED_BINARY" "$FLUXO_PANEL_STAGE/install.sh"
    PREPARED_BINARY=""
    exit 0
fi

prepare_fluxo_binary() {
    # Reject unsupported fresh hosts before selecting or running a Linux artifact.
    if [ "${INSTALLER_REPORT_ORIGIN:-}" = fresh ]; then
        installer_report_context preflight host_preflight
        validate_host_platform
    fi
    installer_report_context release release_download
    local arch download_url checksum_url actual expected
    PREPARED_BINARY="$(mktemp)"

    if [ -n "$LOCAL_BINARY" ]; then
        if [ ! -f "$LOCAL_BINARY" ] || [ -L "$LOCAL_BINARY" ]; then
            fluxo_message error "ERROR: --local-binary must point to a regular, non-symlink file."
            exit 1
        fi
        echo "Preparing explicitly selected local binary: $LOCAL_BINARY"
        cp -- "$LOCAL_BINARY" "$PREPARED_BINARY"
        if [ -n "${FLUXO_LOCAL_BINARY_SHA256:-}" ]; then
            actual="$(sha256sum "$PREPARED_BINARY" | awk '{print $1}')"
            expected="$(printf '%s' "$FLUXO_LOCAL_BINARY_SHA256" | tr '[:upper:]' '[:lower:]')"
            if ! [[ "$expected" =~ ^[0-9a-f]{64}$ ]] || [ "$expected" != "$actual" ]; then
                fluxo_message error "ERROR: Local binary checksum verification FAILED!"
                exit 1
            fi
            echo "Local binary checksum verified OK."
        fi
    elif [ -n "${FLUXO_BINARY_URL:-}" ]; then
        if [ -z "${FLUXO_BINARY_SHA256_URL:-}" ]; then
            fluxo_message error "ERROR: FLUXO_BINARY_SHA256_URL is required when FLUXO_BINARY_URL is set."
            exit 1
        fi
        echo "Downloading the candidate binary from FLUXO_BINARY_URL..."
        curl_fetch "$PREPARED_BINARY" "$FLUXO_BINARY_URL"
        PREPARED_CHECKSUM="$(mktemp)"
        curl_fetch "$PREPARED_CHECKSUM" "$FLUXO_BINARY_SHA256_URL" 60
        verify_checksum "$PREPARED_BINARY" "$PREPARED_CHECKSUM"
    else
        arch="$(detect_arch)"
        if [ "$FLUXO_VERSION" = "latest" ]; then
            download_url="https://github.com/${FLUXO_REPO}/releases/latest/download/fluxo-linux-${arch}"
            checksum_url="https://github.com/${FLUXO_REPO}/releases/latest/download/SHA256SUMS"
        else
            download_url="https://github.com/${FLUXO_REPO}/releases/download/${FLUXO_VERSION}/fluxo-linux-${arch}"
            checksum_url="https://github.com/${FLUXO_REPO}/releases/download/${FLUXO_VERSION}/SHA256SUMS"
        fi
        echo "Downloading and validating Fluxo ${FLUXO_VERSION} (linux-${arch})..."
        curl_fetch "$PREPARED_BINARY" "$download_url"
        PREPARED_CHECKSUM="$(mktemp)"
        curl_fetch "$PREPARED_CHECKSUM" "$checksum_url" 60
        verify_checksum "$PREPARED_BINARY" "$PREPARED_CHECKSUM" "fluxo-linux-${arch}"
    fi

    chmod 0755 "$PREPARED_BINARY"
}

load_release_installer_tool_versions() {
    installer_report_context release compatibility
    local output status embedded_composer embedded_composer_sha256 embedded_wp_cli
    if output="$("$PREPARED_BINARY" --installer-tool-versions 2>&1)"; then
        embedded_composer="$(printf '%s\n' "$output" | awk -F= '$1 == "composer" { print $2; exit }')"
        embedded_composer_sha256="$(printf '%s\n' "$output" | awk -F= '$1 == "composer-sha256" { print $2; exit }')"
        embedded_wp_cli="$(printf '%s\n' "$output" | awk -F= '$1 == "wp-cli" { print $2; exit }')"
        if [ -z "$embedded_composer_sha256" ] && [ "$embedded_composer" = "$DEFAULT_COMPOSER_VERSION" ]; then
            embedded_composer_sha256="$DEFAULT_COMPOSER_SHA256"
            echo "Candidate predates embedded Composer hashes; using the installer's exact compatibility hash."
        fi
        # Older signed Fluxo releases still embed WP-CLI 2.x.
        if ! [[ "$embedded_composer" =~ ^2\.[0-9]+\.[0-9]+$ ]] ||
           ! [[ "$embedded_composer_sha256" =~ ^[0-9a-f]{64}$ ]] ||
           ! [[ "$embedded_wp_cli" =~ ^[23]\.[0-9]+\.[0-9]+$ ]]; then
            fluxo_message error "ERROR: The candidate returned invalid or unsupported installer tool versions."
            exit 1
        fi
        COMPOSER_VERSION="$embedded_composer"
        COMPOSER_SHA256="$embedded_composer_sha256"
        WP_CLI_VERSION="$embedded_wp_cli"
        echo "Using release-authenticated Composer ${COMPOSER_VERSION} and WP-CLI ${WP_CLI_VERSION} baselines."
        return
    else
        status=$?
    fi
    if [ "$status" -ne 2 ]; then
        fluxo_message error "ERROR: The candidate could not report valid installer tool metadata:"
        echo "$output"
        exit 1
    fi

    # Compatibility for Fluxo binaries published before installer-tool metadata
    # was embedded. These remain exact versions rather than moving latest URLs.
    echo "Candidate has no embedded installer tool metadata; using pinned compatibility versions."
    echo "Composer ${COMPOSER_VERSION}; WP-CLI ${WP_CLI_VERSION}."
}

# A paused runtime must not prevent installing the worker which fixes it. This
# path changes only the executable, then releases the lifecycle lease so the
# existing panel can run an explicitly reviewed repair. No package provisioning
# or optional-component prompts happen until recovery has completed.
wait_for_installer_runtime_recovery() {
    local candidate="$1" data_dir="$2" original_head="$3" timeout_seconds="${4:-900}"
    local deadline=$((SECONDS + timeout_seconds)) state result
    echo "Open Runtime > Node.js in your dashboard, choose Review repair, and approve the reviewed repair."
    echo "The installer will continue when recovery finishes. It will not approve or retry runtime maintenance for you."
    while [ "$SECONDS" -lt "$deadline" ]; do
        state="$(sudo env FLUXO_ENV=prod FLUXO_DATA_DIR="$data_dir" "$candidate" installer-runtime-state)" || return 1
        result="$(python3 - "$state" "$original_head" <<'PY_RUNTIME_WAIT'
import json,sys
state=json.loads(sys.argv[1])
if not state['pending']:
    print('ready')
elif state['active_operations']==0 and state.get('recovery') and state['recovery']['head']!=sys.argv[2]:
    print('failed')
else:
    print('waiting')
PY_RUNTIME_WAIT
)" || return 1
        case "$result" in
            ready) echo "Runtime recovery completed. Continuing the Fluxo upgrade."; return 0 ;;
            failed) echo "ERROR: The repair still needs attention. Review its error in Fluxo; the installer did not retry or remove any holds."; return 1 ;;
            waiting) sleep 2 ;;
            *) echo "ERROR: Unexpected runtime admission response; no further installation work was performed."; return 1 ;;
        esac
    done
    echo "Recovery is still pending. No maintenance worker was stopped or retried."
    echo "The compatible worker remains installed. Finish the reviewed repair, then rerun the usual Fluxo installer to complete the dashboard upgrade."
    return 1
}

recover_runtime_before_upgrade() {
    local recovery_data_dir state pending original_head candidate_sha support
    [ -x /usr/local/bin/fluxo ] || return 0
    validate_existing_fluxo_installation
    [ "$EXISTING_INSTALL" = true ] || return 0
    installer_report_context runtime node_admission
    recovery_data_dir="$(sudo python3 - <<'PY_RUNTIME_PENDING'
import os,pathlib,sqlite3,stat,subprocess
# Resolve the same production DB as the running panel. A custom absolute data
# directory is preserved; no alternate DB is created or initialized here.
data='/var/lib/fluxo'
out=subprocess.check_output(['systemctl','show','fluxo.service','--property=MainPID','--value'],text=True).strip()
if out.isdigit() and int(out)>1:
    for item in pathlib.Path('/proc',out,'environ').read_bytes().split(b'\0'):
        if item.startswith(b'FLUXO_DATA_DIR='):
            data=item.split(b'=',1)[1].decode() or data
if not os.path.isabs(data) or os.path.normpath(data)!=data:raise SystemExit('The running panel has an unsupported data directory')
path=pathlib.Path(data)/'fluxo.db'
if os.path.lexists(path):
    s=path.lstat()
    if not stat.S_ISREG(s.st_mode) or s.st_uid!=0 or s.st_nlink!=1 or s.st_mode&0o022:raise SystemExit('Unsafe runtime database; recovery admission was not changed')
    with sqlite3.connect(path.as_uri()+'?mode=ro',uri=True,timeout=3) as db:
        tables={r[0] for r in db.execute("SELECT name FROM sqlite_master WHERE type='table'")}
        for table,predicate in {'node_update_generations':"state NOT IN ('succeeded','rolled_back')",'node_update_operations':"status IN ('queued','running')",'node_update_barriers':'1','node_update_php_barriers':'1'}.items():
            if table in tables and db.execute('SELECT count(*) FROM '+table+' WHERE '+predicate).fetchone()[0]:
                print(data);break
PY_RUNTIME_PENDING
)" || return 1
    [ -n "$recovery_data_dir" ] || return 0
    echo "Unfinished Node.js maintenance detected. Verifying a compatible Fluxo recovery worker before continuing..."
    prepare_fluxo_binary
    verify_release_attestation
    check_prepared_execution_readers
    installer_report_context runtime node_toolchain
    support="$(sudo "$PREPARED_BINARY" --installer-runtime-recovery-support 2>/dev/null || true)"
    if [ "$support" != 1 ]; then
        fluxo_message error "ERROR: This selected release cannot safely upgrade a paused runtime. Select a release with recovery-aware installer support."
        return 1
    fi
    CANDIDATE_BINARY="$(sudo mktemp /usr/local/bin/.fluxo-recovery-candidate.XXXXXX)"
    sudo install -m 0755 -o root -g root "$PREPARED_BINARY" "$CANDIDATE_BINARY"
    candidate_sha="$(sha256sum "$PREPARED_BINARY" | awk '{print $1}')"
    state="$(sudo env FLUXO_ENV=prod FLUXO_DATA_DIR="$recovery_data_dir" "$CANDIDATE_BINARY" installer-runtime-state)" || return 1
    pending="$(python3 -c 'import json,sys;print("yes" if json.loads(sys.argv[1])["pending"] else "no")' "$state")" || return 1
    if [ "$pending" = yes ]; then
        original_head="$(python3 -c 'import json,sys;s=json.loads(sys.argv[1]);print((s.get("recovery") or {}).get("head",""))' "$state")" || return 1
        sudo python3 -I - "$CANDIDATE_BINARY" "$candidate_sha" "$recovery_data_dir" <<'PY_INSTALLER_RECOVERY_WORKER'
import contextlib
import fcntl
import hashlib
import json
import os
import pathlib
import sqlite3
import stat
import subprocess
import sys
import tempfile
import time
import uuid

INSTALLED = '/usr/local/bin/fluxo'
LIFECYCLE = '/run/lock/fluxo-php-lifecycle.lock'
SCHEDULER_STATE = '/var/lib/fluxo-scheduler'


def identity(s):
 return (s.st_dev,s.st_ino,s.st_mode,s.st_uid,s.st_gid,s.st_nlink,s.st_size,s.st_mtime_ns,s.st_ctime_ns)


def regular(path, owner=0):
 s=os.lstat(path)
 if not stat.S_ISREG(s.st_mode) or s.st_uid!=owner or s.st_nlink!=1 or s.st_mode&0o022:
  raise RuntimeError('Unsafe regular file: '+str(path))
 return s


def trusted_directory(path):
 path=pathlib.Path(path)
 if not path.is_absolute() or os.path.normpath(path)!=str(path):raise RuntimeError('Noncanonical trusted path')
 for item in (path,*path.parents):
  s=os.lstat(item)
  if not stat.S_ISDIR(s.st_mode) or s.st_uid!=0 or s.st_mode&0o022:raise RuntimeError('Unsafe directory: '+str(item))



def stream_sha256(source):
 digest=hashlib.sha256()
 for chunk in iter(lambda:source.read(1024*1024),b''):digest.update(chunk)
 return digest.hexdigest()

def digest_file(path):
 before=regular(path)
 fd=os.open(path,os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK)
 with os.fdopen(fd,'rb') as source:
  if identity(os.fstat(source.fileno()))!=identity(before):raise RuntimeError('File replaced before read')
  digest=stream_sha256(source)
  if identity(os.fstat(source.fileno()))!=identity(before) or identity(os.lstat(path))!=identity(before):raise RuntimeError('File changed while read')
 return digest


def run(*args):
 return subprocess.check_output(args,text=True,timeout=10).strip()


def process_start(pid):
 return pathlib.Path('/proc',str(pid),'stat').read_text().rsplit(')',1)[1].split()[19]


def panel_snapshot():
 props=dict(line.split('=',1) for line in run('/usr/bin/systemctl','show','fluxo.service','--property=MainPID,ControlPID,ActiveState,ControlGroup,Delegate,User,ExecStart').splitlines() if '=' in line)
 pid=int(props.get('MainPID','0'))
 if pid<=1 or props.get('ControlPID')!='0' or props.get('ActiveState')!='active' or props.get('ControlGroup')!='/system.slice/fluxo.service' or props.get('Delegate')!='no' or props.get('User')!='root' or not props.get('ExecStart','').startswith('{ path=/usr/local/bin/fluxo ; argv[]=/usr/local/bin/fluxo ;'):
  raise RuntimeError('Requires the standard active root Fluxo service')
 start=process_start(pid)
 exe='/proc/'+str(pid)+'/exe'
 with open(exe,'rb') as f:old=stream_sha256(f)
 version=run(exe,'--version')
 if not version.startswith('fluxo version '):raise RuntimeError('The running service is not Fluxo')
 if run(exe,'--node-update-support')!='1' or run(exe,'--scheduler-support') not in ('3','4','5','6','7'):raise RuntimeError('The running panel cannot safely launch a compatible recovery worker')
 environment={}
 for raw in pathlib.Path('/proc',str(pid),'environ').read_bytes().split(b'\0'):
  key,_,value=raw.partition(b'=')
  if key in (b'FLUXO_ENV',b'FLUXO_DATA_DIR'):environment[key.decode()]=value.decode()
 if environment.get('FLUXO_ENV')!='prod':raise RuntimeError('Panel is not using production configuration')
 if os.path.lexists('/var/lib/fluxo/execution-readers.json'):
  capability=json.loads(run(exe,'--execution-capabilities'))
  if capability.get('format')!=1:raise RuntimeError('Running panel does not understand execution reader floors')
  result=subprocess.run([exe,'execution-compatibility','inspect'],env={'PATH':'/usr/bin:/bin','FLUXO_ENV':'prod','FLUXO_DATA_DIR':'/var/lib/fluxo'},capture_output=True,text=True,timeout=15)
  if result.returncode:raise RuntimeError('Running panel does not satisfy the installed execution reader floor')

 data=environment.get('FLUXO_DATA_DIR','/var/lib/fluxo')
 trusted_directory(data)
 if start!=process_start(pid):raise RuntimeError('Panel restarted while inspecting it')
 return {'pid':pid,'start':start,'boot':pathlib.Path('/proc/sys/kernel/random/boot_id').read_text().strip(),'binary_sha256':old,'version':version.removeprefix('fluxo version '),'data_dir':data}


def pending_node(candidate,data):
 env={'PATH':'/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin','FLUXO_ENV':'prod','FLUXO_DATA_DIR':data}
 response=subprocess.run([candidate,'installer-runtime-state'],env=env,text=True,capture_output=True,timeout=12)
 if response.returncode:raise RuntimeError('The selected release declined recovery: '+response.stderr.strip()[:2000])
 result=json.loads(response.stdout)
 if result.get('active_operations')!=0:raise RuntimeError('Runtime maintenance is running; wait for it to finish before updating its worker')
 if result.get('php_blocked') or not result.get('recovery'):raise RuntimeError('A compatible paused Node recovery is required; PHP maintenance and unknown recovery histories remain protected')
 return result['recovery']


@contextlib.contextmanager
def maintenance_lock(path=LIFECYCLE):
 fd=os.open(path,os.O_RDWR|os.O_NOFOLLOW|os.O_CLOEXEC)
 try:
  s=regular(path)
  if identity(os.fstat(fd))!=identity(s):raise RuntimeError('Lock file identity changed')
  end=time.monotonic()+10
  while True:
   try:fcntl.flock(fd,fcntl.LOCK_EX|fcntl.LOCK_NB);break
   except BlockingIOError:
    if time.monotonic()>=end:raise RuntimeError('Maintenance is busy; nothing was replaced')
    time.sleep(.1)
  if identity(os.fstat(fd))!=identity(os.lstat(path)):raise RuntimeError('Lock file was replaced')
  yield
 finally:os.close(fd)



@contextlib.contextmanager
def database_admission(data):
 # Enqueue commits its queued operation before launching a worker. Briefly
 # exclude SQLite writers across final validation and executable replacement,
 # so an old worker cannot be queued in the last validation/switch window.
 # No statements modify data; rollback releases admission before UI repair.
 path=pathlib.Path(data)/'fluxo.db'
 trusted_directory(path.parent);before=regular(path)
 db=sqlite3.connect(path.as_uri()+'?mode=rw',uri=True,timeout=3,isolation_level=None)
 try:
  db.execute('BEGIN IMMEDIATE')
  if identity(os.lstat(path))!=identity(before):raise RuntimeError('Database identity changed before recovery staging')
  yield
 finally:
  db.rollback();db.close()

def sync_directory(path):
 fd=os.open(path,os.O_RDONLY|os.O_DIRECTORY|os.O_NOFOLLOW)
 try:os.fsync(fd)
 finally:os.close(fd)


def write_record(path,value):
 fd=os.open(path,os.O_WRONLY|os.O_CREAT|os.O_EXCL|os.O_NOFOLLOW,0o600)
 with os.fdopen(fd,'w') as f:json.dump(value,f,indent=2);f.write('\n');f.flush();os.fsync(f.fileno())
 sync_directory(pathlib.Path(path).parent)


def copy_regular(source,target,mode):
 before=regular(source)
 with open(source,'rb') as src:
  if identity(os.fstat(src.fileno()))!=identity(before):raise RuntimeError('Source changed before copy')
  fd=os.open(target,os.O_WRONLY|os.O_CREAT|os.O_EXCL|os.O_NOFOLLOW,mode)
  with os.fdopen(fd,'wb') as dst:
   while data:=src.read(1024*1024):dst.write(data)
   dst.flush();os.fchmod(dst.fileno(),mode);os.fsync(dst.fileno())
  if identity(os.fstat(src.fileno()))!=identity(before) or identity(os.lstat(source))!=identity(before):raise RuntimeError('Source changed during copy')


def read_record(path,limit=1024*1024):
 before=regular(path)
 fd=os.open(path,os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK)
 with os.fdopen(fd,'rb') as source:
  if identity(os.fstat(source.fileno()))!=identity(before):raise RuntimeError('Receipt replaced before read')
  raw=source.read(limit+1)
  if len(raw)>limit:raise RuntimeError('Oversized recovery receipt')
  if identity(os.fstat(source.fileno()))!=identity(before) or identity(os.lstat(path))!=identity(before):raise RuntimeError('Receipt changed while read')
 return json.loads(raw)


@contextlib.contextmanager
def scheduler_admission(root=None):
 root=pathlib.Path(root or SCHEDULER_STATE)
 state=root/'state.json';dispatcher=root/'dispatcher';anchor=pathlib.Path(str(root)+'.initialized')
 if not any(os.path.lexists(p) for p in (root,state,dispatcher,anchor)):
  yield None
  return
 trusted_directory(root);regular(anchor);regular(state)
 lock=root/'gate.lock'
 # The trusted private directory makes exclusive creation safe, matching the
 # Scheduler's own lock semantics; never replace an existing lock inode.
 try:
  fd=os.open(lock,os.O_CREAT|os.O_EXCL|os.O_WRONLY|os.O_NOFOLLOW|os.O_CLOEXEC,0o600);os.close(fd);sync_directory(root)
 except FileExistsError:pass
 with maintenance_lock(lock):
  saved=read_record(state,32*1024*1024)
  if saved.get('schema') not in (2,3,4,5) or saved.get('upgrade') is not None:raise RuntimeError('Scheduler journal requires reconciliation before the worker handoff')
  regular(dispatcher)
  files=[state,anchor]
  for name in ('backend-proofs.json','backend-proofs.initialized','backend-proofs.initializing'):
   p=root/name
   if os.path.lexists(p):files.append(p)
  floor=pathlib.Path('/var/lib/fluxo/execution-readers.json')
  if saved.get('schema')>=3 and not os.path.lexists(floor):raise RuntimeError('Versioned Scheduler evidence lost its reader floor')
  if os.path.lexists(floor):files.append(floor)
  hashes={str(p):digest_file(p) for p in files}
  yield {'dispatcher':str(dispatcher),'files':hashes}
  if any(digest_file(p)!=sha for p,sha in hashes.items()):raise RuntimeError('Scheduler evidence changed during the worker handoff; preserve the backup and inspect it')


def prior_staging(data,panel,pending,installed_sha,target):
 parent=pathlib.Path(data)/'upgrades'
 trusted_directory(parent)
 archives=sorted(parent.glob('recovery-worker-*'))
 if len(archives)>2048:raise RuntimeError('Too many recovery receipts; inspect the earlier upgrade')
 for archive in archives:
  trusted_directory(archive)
  if not os.path.lexists(archive/'context.json') or not os.path.lexists(archive/'result.json'):continue
  context=read_record(archive/'context.json')
  if context.get('target_sha256')!=installed_sha:continue
  result=read_record(archive/'result.json');intent=read_record(archive/'intent.json')
  if context.get('panel')!=panel or context.get('recovery',{}).get('generation')!=pending['generation']:continue
  if not result.get('worker_staged') or result.get('new')!=installed_sha or intent.get('new')!=installed_sha or intent.get('installed')!=INSTALLED:continue
  backup=archive/'fluxo-before-upgrade'
  if intent.get('backup')!=str(backup) or result.get('old')!=intent.get('old') or digest_file(backup)!=intent.get('old'):continue
  version=context.get('target_version','')
  if not version or subprocess.run(['/usr/bin/dpkg','--compare-versions',target,'ge',version],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL).returncode:raise RuntimeError('Cannot downgrade a previously staged recovery worker')
  return {'archive':str(archive),'context_sha256':digest_file(archive/'context.json'),'result_sha256':digest_file(archive/'result.json'),'worker_sha256':installed_sha}
 raise RuntimeError('Installed and running binaries differ without a matching completed recovery-staging receipt; preserve the earlier upgrade evidence')


def stage_binary(installed,candidate,archive,expected_old,expected_new,revalidate,dispatcher=None):
 trusted_directory(pathlib.Path(installed).parent);trusted_directory(archive)
 if digest_file(installed)!=expected_old or digest_file(candidate)!=expected_new:raise RuntimeError('Binary identity changed before staging')
 worker_backup=pathlib.Path(archive)/'fluxo-before-upgrade'
 copy_regular(installed,worker_backup,0o700)
 if digest_file(worker_backup)!=expected_old:raise RuntimeError('Backup verification failed')
 intent={'old':expected_old,'new':expected_new,'installed':installed,'backup':str(worker_backup)}
 entries=[]
 if dispatcher:
  path,old_sha=dispatcher
  trusted_directory(pathlib.Path(path).parent)
  if digest_file(path)!=old_sha:raise RuntimeError('Scheduler dispatcher changed before staging')
  backup=pathlib.Path(archive)/'dispatcher-before-upgrade';copy_regular(path,backup,0o700)
  if digest_file(backup)!=old_sha:raise RuntimeError('Dispatcher backup verification failed')
  intent['dispatcher']={'path':path,'old':old_sha,'new':expected_new,'backup':str(backup)}
  entries.append(('dispatcher',path,old_sha,0o700))
 entries.append(('worker',installed,expected_old,0o755))
 staged=[];changed=[]
 try:
  for role,path,old_sha,mode in entries:
   if old_sha==expected_new:continue
   tmp=pathlib.Path(path).parent/('.fluxo-recovery-'+role+'-'+uuid.uuid4().hex)
   staged.append((role,path,old_sha,tmp))
   copy_regular(candidate,tmp,mode)
   if digest_file(tmp)!=expected_new:raise RuntimeError('Staged '+role+' verification failed')
  write_record(pathlib.Path(archive)/'intent.json',intent)
  revalidate()
  for role,path,old_sha,tmp in staged:
   revalidate()
   if digest_file(path)!=old_sha:raise RuntimeError(role+' changed before replacement')
   write_record(pathlib.Path(archive)/(role+'-intent.json'),{'path':path,'old':old_sha,'new':expected_new})
   os.replace(tmp,path);changed.append(role);sync_directory(pathlib.Path(path).parent)
   if digest_file(path)!=expected_new:raise RuntimeError(role+' readback failed')
   write_record(pathlib.Path(archive)/(role+'-result.json'),{'path':path,'sha256':expected_new})
  revalidate()
  if digest_file(installed)!=expected_new or dispatcher and digest_file(dispatcher[0])!=expected_new:raise RuntimeError('Recovery helper pair readback failed')
  write_record(pathlib.Path(archive)/'result.json',{'worker_staged':True,'dispatcher_staged':bool(dispatcher),'changed':changed,'old':expected_old,'new':expected_new,'no_services_restarted':True})
 except BaseException:
  if changed:print('Recovery helper staging may be partial. Preserve all receipts and backups at '+str(archive)+'; rerun the same installer rather than restoring files or clearing holds manually.',file=sys.stderr)
  raise
 finally:
  for _,_,_,tmp in staged:
   if tmp.exists():tmp.unlink()

def main():
 if os.geteuid()!=0 or len(sys.argv)!=4:raise RuntimeError('Root, verified candidate, expected checksum and data directory are required')
 candidate,expected,data=sys.argv[1:]
 trusted_directory(pathlib.Path(candidate).parent)
 new_sha=digest_file(candidate)
 if new_sha!=expected:raise RuntimeError('Verified candidate changed before recovery staging')
 output=run(candidate,'--version')
 if not output.startswith('fluxo version '):raise RuntimeError('Wrong candidate format')
 target=output.removeprefix('fluxo version ')
 with maintenance_lock(),scheduler_admission() as scheduler,database_admission(data):
  panel=panel_snapshot()
  if panel['data_dir']!=data:raise RuntimeError('Running panel data directory changed')
  if subprocess.run(['/usr/bin/dpkg','--compare-versions',target,'ge',panel['version']],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL).returncode:raise RuntimeError('Recovery cannot downgrade the running Fluxo panel')
  pending=pending_node(candidate,data)
  old=digest_file(INSTALLED)
  predecessor=None
  if old!=new_sha and old!=panel['binary_sha256']:
   predecessor=prior_staging(data,panel,pending,old,target)
  dispatcher=None
  if scheduler:
   path=scheduler['dispatcher'];previous=digest_file(path)
   if previous not in (old,new_sha,panel['binary_sha256']):raise RuntimeError('Scheduler dispatcher has an unrecognized identity; preserve its journal and inspect the earlier upgrade')
   dispatcher=(path,previous)
  if old==new_sha and (dispatcher is None or dispatcher[1]==new_sha):
   print('The selected recovery worker and Scheduler dispatcher are already staged; no binaries were replaced.')
   return
  parent=pathlib.Path(data)/'upgrades'
  if not parent.exists():parent.mkdir(mode=0o700);sync_directory(parent.parent)
  trusted_directory(parent)
  archive=pathlib.Path(tempfile.mkdtemp(prefix='recovery-worker-',dir=parent));sync_directory(parent)
  write_record(archive/'context.json',{'panel':panel,'recovery':pending,'target_version':target,'target_sha256':new_sha,'predecessor_staging':predecessor,'scheduler_evidence':scheduler})
  def revalidate():
   if panel_snapshot()!=panel or pending_node(candidate,data)!=pending:raise RuntimeError('Panel/recovery changed during staging')
   if scheduler and any(digest_file(path)!=sha for path,sha in scheduler['files'].items()):raise RuntimeError('Scheduler history changed during staging')
   if predecessor and (digest_file(pathlib.Path(predecessor['archive'])/'context.json')!=predecessor['context_sha256'] or digest_file(pathlib.Path(predecessor['archive'])/'result.json')!=predecessor['result_sha256']):raise RuntimeError('Predecessor staging receipt changed')
  stage_binary(INSTALLED,candidate,archive,old,new_sha,revalidate,dispatcher)
  print('Compatible recovery worker and Scheduler dispatcher installed. Dashboard and applications were not restarted.')
  print('Recovery records and holds preserved. Backup and receipts: '+str(archive))

if __name__=='__main__':
 try:main()
 except (OSError,ValueError,RuntimeError,sqlite3.Error,subprocess.SubprocessError) as error:sys.exit('Recovery-aware upgrade refused: '+str(error))
PY_INSTALLER_RECOVERY_WORKER
        wait_for_installer_runtime_recovery "$CANDIDATE_BINARY" "$recovery_data_dir" "$original_head" || return 1
    fi
    sudo rm -f -- "$CANDIDATE_BINARY"
    CANDIDATE_BINARY=""
    return 0
}

# This installer publishes only the existing execution formats. Reject a
# newer/partially activated reader contract before recovery-worker staging,
# package provisioning, directory creation or service changes.
preflight_execution_reader_formats() {
    installer_report_context compatibility compatibility
    sudo /usr/bin/python3 - <<'PY_EXECUTION_FORMATS'
import json, os, pathlib, re, stat, sys, uuid

def identity(s):
    return (s.st_dev,s.st_ino,s.st_mode,s.st_uid,s.st_gid,s.st_nlink,s.st_size,s.st_mtime_ns,s.st_ctime_ns)

def read(path, limit):
    path=pathlib.Path(path)
    for parent in path.parents:
        try: s=os.lstat(parent)
        except FileNotFoundError: continue
        if not stat.S_ISDIR(s.st_mode) or s.st_uid!=0 or s.st_mode&0o022:
            raise RuntimeError('Unsafe execution evidence directory: '+str(parent))
    try: before=os.lstat(path)
    except FileNotFoundError: return None
    if not stat.S_ISREG(before.st_mode) or before.st_uid!=0 or before.st_nlink!=1 or before.st_mode&0o022 or before.st_size>limit:
        raise RuntimeError('Unsafe execution evidence file: '+str(path))
    fd=os.open(path,os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK|os.O_CLOEXEC)
    with os.fdopen(fd,'rb') as source:
        if identity(os.fstat(source.fileno()))!=identity(before): raise RuntimeError('Execution evidence replaced before read')
        raw=source.read(limit+1)
        if len(raw)>limit or identity(os.fstat(source.fileno()))!=identity(before) or identity(os.lstat(path))!=identity(before):
            raise RuntimeError('Execution evidence changed during read')
    return raw

try:
    raw_floor=read('/var/lib/fluxo/execution-readers.json',64*1024)
    floor=None if raw_floor is None else json.loads(raw_floor)
    if floor is not None:
        if type(floor) is not dict or floor.get('format')!=1 or floor.get('phase')!='committed':
            raise RuntimeError('Execution activation is incomplete or unknown; recover its exact operation before installer provisioning')
        for key,maximum in (('scheduler_support',7),('system_task_support',3),('scheduler_schema',5),('system_task_schema',3)):
            if type(floor.get(key)) is not int or not 1<=floor[key]<=maximum:raise RuntimeError('Execution reader floor requires a newer installer')
        if type(floor.get('adapters')) is not list or not floor['adapters'] or any(type(a) is not str for a in floor['adapters']) or len(set(floor['adapters']))!=len(floor['adapters']) or not set(floor['adapters'])<={'systemd-cgroup-exit-v1','systemd-persistent-v1'}:raise RuntimeError('Unqualified execution adapter requirement')
        known={'format','phase','scheduler_support','system_task_support','scheduler_schema','system_task_schema','adapters','role_contracts','activation_id','installation_id','binary_sha256','plan_sha256'}
        if set(floor)-known or type(floor.get('format')) is not int:raise RuntimeError('Unknown execution reader floor fields')
        supported={'scheduler-execute':{'systemd-cgroup-exit-v1','systemd-persistent-v1','exact-entry-loader-admission-v1','scheduler-bootstrap-drop-exec-v1'},'scheduler-loader-reader':{'exact-entry-loader-epoch-v1'},'scheduler-historical-retirement':{'fenced-historical-retirement-v1'},'system-task-execute':{'systemd-cgroup-exit-v1','systemd-persistent-v1'},'system-task-profile':{'apt-a0-noqueue-v3'},'system-task-profile-reader':{'legacy-host-inputs-v1','apt-a0-host-inputs-v2','apt-a0-noqueue-v3'},'scheduler-backend-reader':{'ubuntu-noble-cron-v1','cronie-noble-1','ubuntu-jammy-cron-v1','ubuntu-resolute-cron-v1'}}
        roles=floor.get('role_contracts',{})
        if type(roles) is not dict:raise RuntimeError('Invalid execution role contracts')
        for role,contracts in roles.items():
            if role not in supported or type(contracts) is not list or not contracts or any(type(c) is not str for c in contracts) or len(set(contracts))!=len(contracts) or not set(contracts)<=supported[role]:raise RuntimeError('Unsupported execution role contract')
        if floor['scheduler_support']>=4 or floor['system_task_support']>=2 or floor['scheduler_schema']>=3 or floor['system_task_schema']>=2:
            if floor['scheduler_schema']>=3 and floor['scheduler_support']<4 or floor['system_task_schema']>=2 and floor['system_task_support']<2:raise RuntimeError('Execution reader floor understates required support')
            if floor['scheduler_schema']>=4 and floor['scheduler_support']<5 or floor['system_task_schema']>=3 and floor['system_task_support']<3:raise RuntimeError('Current execution floor understates required support')
            if floor['scheduler_schema']>=5 and (floor['scheduler_support']<6 or roles.get('scheduler-loader-reader')!=['exact-entry-loader-epoch-v1'] or not {'exact-entry-loader-admission-v1','scheduler-bootstrap-drop-exec-v1'}<=set(roles.get('scheduler-execute',[]))):raise RuntimeError('Schema5 floor lost bootstrap/loader reader contracts')
            if floor['scheduler_support']>=7 and roles.get('scheduler-historical-retirement')!=['fenced-historical-retirement-v1']:raise RuntimeError('Reader7 floor lost historical retirement contract')
            if (floor['scheduler_schema']>=4 or floor['system_task_schema']>=3) and not roles.get('scheduler-backend-reader'):raise RuntimeError('Current execution floor lost backend reader contracts')
            if any(not roles.get(role) for role in ('scheduler-execute','system-task-execute','system-task-profile')):raise RuntimeError('Execution reader floor lost required role contracts')
            for key,size in (('installation_id',32),('binary_sha256',64),('plan_sha256',64)):
                if type(floor.get(key)) is not str or re.fullmatch('[0-9a-f]{'+str(size)+'}',floor[key]) is None:raise RuntimeError('Invalid execution activation identity')
            if type(floor.get('activation_id')) is not str or str(uuid.UUID(floor['activation_id']))!=floor['activation_id']:raise RuntimeError('Invalid activation operation UUID')
    seen=set()
    for component,path,schemas,limit in (
        ('Scheduler','/var/lib/fluxo-scheduler/state.json',(1,2,3,4,5),32*1024*1024),
        ('system-task','/var/lib/fluxo-system-tasks/state.json',(1,2,3),8*1024*1024)):
        raw=read(path,limit)
        if raw is None:
            base=path.rsplit('/state.json',1)[0]
            markers=(base+'.initialized',base,base+'/gate.lock' if component=='Scheduler' else base+'.lock')
            if any(read(marker,128) is not None for marker in markers):raise RuntimeError('Partial or damaged execution initialization requires exact recovery')
            continue
        seen.add(component)
        journal=json.loads(raw)
        if type(journal) is not dict or type(journal.get('schema')) is not int or journal['schema'] not in schemas:
            raise RuntimeError(component+' journal requires a newer compatible installer')
        if type(journal.get('entries')) is not dict or type(journal.get('invocations')) is not dict:
            raise RuntimeError('Incomplete '+component+' execution journal')
        if component=='Scheduler' and journal['schema']>=5 and type(journal.get('loader_epochs_established')) is not bool:raise RuntimeError('Schema5 journal lost explicit loader establishment evidence')
        first_explicit=3 if component=='Scheduler' else 2
        current=4 if component=='Scheduler' else 3
        if journal['schema']>=first_explicit and floor is None:raise RuntimeError('Versioned journal lost its execution reader floor')
        if floor is not None and journal['schema']>=first_explicit:
            schema_key,support_key=('scheduler_schema','scheduler_support') if component=='Scheduler' else ('system_task_schema','system_task_support')
            required=(6 if journal['schema']>=5 else 5 if journal['schema']>=4 else 4) if component=='Scheduler' else (3 if journal['schema']>=3 else 2)
            if floor[schema_key]<journal['schema'] or floor[support_key]<required:raise RuntimeError('Execution core outran its exact minimum-reader floor; recover its operation before provisioning')
        if floor is not None and journal['schema']<floor['scheduler_schema' if component=='Scheduler' else 'system_task_schema']:
            raise RuntimeError('Execution journal conversion is incomplete')
        for invocation in journal['invocations'].values():
            if type(invocation) is not dict or invocation.get('adapter','') not in ('','systemd-cgroup-exit-v1','systemd-persistent-v1'):
                raise RuntimeError(component+' invocation requires a different execution adapter')
            if journal['schema']>=first_explicit and not invocation.get('adapter'):raise RuntimeError('Versioned invocation is missing its exact execution adapter')
            if journal['schema']<current and invocation.get('adapter')=='systemd-persistent-v1':raise RuntimeError('New adapter identity requires current reader-fenced core')

    if floor is not None and ((floor['scheduler_schema']>=4 and 'Scheduler' not in seen) or (floor['system_task_schema']>=3 and 'system-task' not in seen)):raise RuntimeError('Current execution floor lost a required core')
except (OSError,ValueError,RuntimeError) as error:
    sys.exit('Execution compatibility refused before installer mutation: '+str(error))
PY_EXECUTION_FORMATS
}

check_prepared_execution_readers() {
    installer_report_context compatibility compatibility
    local capabilities
    # Unknown flags on historical Go binaries fail before startup. Never invoke
    # a new positional subcommand until its pure capability flag has succeeded.
    if capabilities="$(sudo "$PREPARED_BINARY" --execution-capabilities 2>/dev/null)"; then
        printf '%s' "$capabilities" | /usr/bin/python3 -c 'import json,sys; c=json.load(sys.stdin); sys.exit(0 if type(c) is dict and c.get("format")==1 else "Unsupported execution capability response")'
        sudo env FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo "$PREPARED_BINARY" execution-compatibility inspect >/dev/null
    elif sudo test -e /var/lib/fluxo/execution-readers.json; then
        fluxo_message error "ERROR: This candidate cannot preserve the installed execution reader floor. Select its compatible release." >&2
        return 1
    fi
}

# This is a single-purpose pre-install command. Independent artifact verification
# precedes candidate execution; it does not borrow the ordinary upgrade lease
# whose stale registration identity is precisely what is being repaired.
run_maintenance_registration_command() {
    local authority="$ARTIFACT_MAINTENANCE_AUTHORITY" candidate_sha candidate_version mode="${1:-maintenance}"
    if [ "$authority" != verified-release ] && [ "$authority" != explicit-local-sha256 ]; then
        fluxo_message error "ERROR: Maintenance registration requires verified release provenance or an explicitly SHA-pinned local build."
        return 1
    fi
    candidate_sha="$(sha256sum "$PREPARED_BINARY" | awk '{print $1}')"
    candidate_version="$("$PREPARED_BINARY" --version)"
    if [ "$authority" = verified-release ] && [ "$candidate_version" != "fluxo version ${FLUXO_VERSION#v}" ]; then
        fluxo_message error "ERROR: Verified artifact version differs from its authenticated release tag."
        return 1
    fi
    sudo python3 -I - "$PREPARED_BINARY" "$candidate_sha" "$candidate_version" "$authority" "$MAINTENANCE_REGISTRATION_REQUEST" "$mode" "$DASHBOARD_USE_HTTP" <<'PY_MAINTENANCE_REGISTRATION'
import hashlib,json,os,pathlib,re,sqlite3,stat,subprocess,sys,time,uuid

source,expected,version_text,authority,request,mode,http=sys.argv[1:]
assert os.geteuid()==0 and authority in ('verified-release','explicit-local-sha256')
assert re.fullmatch('[0-9a-f]{64}',expected)
match=re.fullmatch(r'fluxo version ([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z][0-9A-Za-z.-]*)?)',version_text)
assert match,'Verified candidate version metadata is invalid'
version=match.group(1)
parts=request.split(':');action=parts[0];expectations=parts[1:]
withdraw=mode in ('withdraw-installer-renewal','withdraw-installer-historical') and not request
assert withdraw or (action=='inspect' and not expectations or action=='requalify' and len(expectations)==2 and all(re.fullmatch('[0-9a-f]{64}',v) for v in expectations) or action=='recover' and len(expectations)==1 and str(uuid.UUID(expectations[0]))==expectations[0]),'Invalid maintenance-registration action'

def read(path,limit):
 p=pathlib.Path(path)
 for parent in p.parents:
  s=parent.lstat();assert stat.S_ISDIR(s.st_mode) and s.st_uid==0 and not s.st_mode&0o022,'Unsafe protected ancestor'
 fd=os.open(p,os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK|os.O_CLOEXEC)
 with os.fdopen(fd,'rb') as f:
  before=os.fstat(f.fileno());assert stat.S_ISREG(before.st_mode) and before.st_uid==0 and before.st_nlink==1 and not before.st_mode&0o022 and before.st_size<=limit
  raw=f.read(limit+1);after=os.fstat(f.fileno());named=p.lstat()
  fields=lambda s:(s.st_dev,s.st_ino,s.st_mode,s.st_uid,s.st_gid,s.st_nlink,s.st_size,s.st_mtime_ns,s.st_ctime_ns)
  assert len(raw)<=limit and fields(before)==fields(after)==fields(named),'Protected file changed'
  return raw

def write(path,raw,mode=0o600):
 for parent in pathlib.Path(path).parents:
  s=parent.lstat();assert stat.S_ISDIR(s.st_mode) and s.st_uid==0 and not s.st_mode&0o022,'Unsafe write ancestor'
 fd=os.open(path,os.O_WRONLY|os.O_CREAT|os.O_EXCL|os.O_NOFOLLOW,mode)
 with os.fdopen(fd,'wb') as f:f.write(raw);f.flush();os.fsync(f.fileno())

def sync(path):
 fd=os.open(path,os.O_RDONLY|os.O_DIRECTORY|os.O_NOFOLLOW)
 try:os.fsync(fd)
 finally:os.close(fd)

env={'PATH':'/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin','HOME':'/root','LANG':'C.UTF-8','FLUXO_ENV':'prod','FLUXO_DATA_DIR':'/var/lib/fluxo'}
def command(argv):return subprocess.run(argv,env=env,capture_output=True,timeout=60)
assert command(['systemctl','show','fluxo.service','--property=LoadState','--value']).stdout.strip()==b'loaded','An installed Fluxo service is required'
pid=int(command(['systemctl','show','fluxo.service','--property=MainPID','--value']).stdout.strip())
if pid>1:
 for value in pathlib.Path('/proc',str(pid),'environ').read_bytes().split(b'\0'):
  if value.startswith(b'FLUXO_DATA_DIR='):assert value.split(b'=',1)[1] in (b'',b'/var/lib/fluxo'),'Custom panel data directories are outside this operation'
base=pathlib.Path('/var/lib/fluxo');read(base/'fluxo.db',512*1024*1024)
if withdraw:
 original=read(base/'execution-installer.json',16*1024)
 intent=json.loads(original)
 operation=intent['operation_id']
 assert str(uuid.UUID(operation))==operation and intent['phase']=='pending' and (bool(intent.get('task_core_sha256')) == (mode=='withdraw-installer-renewal')),'An exact pending installer operation of the selected kind is required'
 action=mode
 expectations=[operation,hashlib.sha256(original).hexdigest()]
 env['FLUXO_USE_HTTP']='1' if http=='true' else '0'

with sqlite3.connect('file:/var/lib/fluxo/fluxo.db?mode=ro',uri=True) as db:
 installation=db.execute("SELECT value FROM system_metadata WHERE key='installation_id'").fetchone()[0]
assert re.fullmatch('[0-9a-f]{32}',installation)
if action=='withdraw-installer-historical':
 assert not os.path.lexists(base/'execution-readers.json'),'Historical conversion already has a reader floor'
 source_floor_sha='absent'
else:
 source_floor_sha=hashlib.sha256(read(base/'execution-readers.json',64*1024)).hexdigest()
operation=expectations[0] if withdraw else str(uuid.uuid4())
if action=='recover':
 operation=expectations[0]
 archived=json.loads(read(base/'execution-activations'/operation/'plan.json',128*1024*1024))
 assert archived['format']==4 and archived['kind']=='task-backend-requalification' and archived['id']==operation and archived['binary_sha256']==expected and archived['version']==version,'Recovery requires the exact original authorized operation/image'
 source_floor_sha=archived['source_floor_sha256']
nonce=str(uuid.uuid4())
run=pathlib.Path('/run/fluxo-maintenance-requalification')
run.mkdir(mode=0o700,exist_ok=True)
assert run.lstat().st_uid==0 and run.lstat().st_mode&0o777==0o700
# Parent ancestry is checked by read() before the new handoff is consumed.
candidate=pathlib.Path('/usr/local/bin/.fluxo-maintenance-candidate-'+nonce)
# The installer already independently verified the prepared artifact. Copy from
# an already opened descriptor and check the exact bytes before any execution.
fd=os.open(source,os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK|os.O_CLOEXEC)
with os.fdopen(fd,'rb') as f:
 s=os.fstat(f.fileno());assert stat.S_ISREG(s.st_mode) and s.st_nlink==1 and s.st_size<=128*1024*1024
 payload=f.read(128*1024*1024+1)
assert hashlib.sha256(payload).hexdigest()==expected,'Authenticated artifact changed before staging'
write(candidate,payload,0o755)
assert hashlib.sha256(read(candidate,128*1024*1024)).hexdigest()==expected
start=pathlib.Path('/proc/self/stat').read_text().rsplit(')',1)[1].split()[19]
boot=pathlib.Path('/proc/sys/kernel/random/boot_id').read_text().strip()
arch=os.uname().machine
assert arch in ('x86_64','aarch64')
handoff={'format':1,'authority':authority,'id':nonce,'artifact_sha256':expected,'version':version,'architecture':{'x86_64':'amd64','aarch64':'arm64'}[arch],'installation_id':installation,'source_floor_sha256':source_floor_sha,'operation_id':operation,'parent_pid':os.getpid(),'parent_start':start,'boot':boot,'expires':int(time.time())+90,'action':action,'expectations':expectations}
handoff_path=run/(nonce+'.json')
write(handoff_path,json.dumps(handoff).encode());sync(run)
evidence=base/'maintenance-registration-installer'
evidence.mkdir(mode=0o700,exist_ok=True)
case=evidence/nonce;case.mkdir(mode=0o700)
# Inspection itself leaves runtime state and the service untouched.
was_active=command(['systemctl','is-active','--quiet','fluxo.service']).returncode==0
if not withdraw and action!='inspect':
 intents=base/'maintenance-registration-installer-intents';intents.mkdir(mode=0o700,exist_ok=True)
 assert intents.lstat().st_uid==0 and intents.lstat().st_mode&0o777==0o700
 intent_path=intents/(operation+'.json')
 installed_sha=hashlib.sha256(read('/usr/local/bin/fluxo',128*1024*1024)).hexdigest()
 unit_sha=hashlib.sha256(read('/etc/systemd/system/fluxo.service',1024*1024)).hexdigest()
 if action=='requalify':
  intent={'format':1,'operation_id':operation,'artifact_sha256':expected,'version':version,'installation_id':installation,'source_floor_sha256':source_floor_sha,'was_active':was_active,'installed_sha256':installed_sha,'service_unit_sha256':unit_sha,'expectations':expectations}
  write(intent_path,json.dumps(intent).encode());sync(intents)
 else:
  intent=json.loads(read(intent_path,64*1024))
  assert intent['format']==1 and intent['operation_id']==operation and intent['artifact_sha256']==expected and intent['version']==version and intent['installation_id']==installation and intent['source_floor_sha256']==source_floor_sha,'Installer recovery intent differs from the exact operation'
  assert type(intent['was_active']) is bool
  assert intent['installed_sha256']==installed_sha and intent['service_unit_sha256']==unit_sha,'Installed image or service changed since the original repair; preserve stopped state for review'
  was_active=intent['was_active']
if not withdraw and action!='inspect':
 stopped=command(['systemctl','stop','fluxo.service']);assert stopped.returncode==0,'Could not stop the panel'
result=subprocess.run([str(candidate),'maintenance-registration-installer',str(handoff_path),action,*expectations],env=env,capture_output=True,timeout=330)
write(case/'stdout.json',result.stdout);write(case/'stderr.txt',result.stderr)
print('Maintenance registration evidence: '+str(case))
if result.returncode:
 if withdraw:
  print(result.stderr.decode(errors='replace').strip(),file=sys.stderr)
  print('ERROR: Installer withdrawal did not finish. The pending intent and recovery evidence are retained.',file=sys.stderr)
  sys.exit(1)
 print('ERROR: Maintenance registration refused. Preserve the candidate, operation archive and handoff. The panel remains stopped after a mutation attempt.',file=sys.stderr)
 sys.exit(1)
assert hashlib.sha256(read(candidate,128*1024*1024)).hexdigest()==expected
print(result.stdout.decode().strip())
if not withdraw and action!='inspect' and was_active:
 assert command(['systemctl','start','fluxo.service']).returncode==0,'Publication is sealed; panel restart requires attention'
if not withdraw and action!='inspect':print('Publication is sealed. Wait for genuine cron acknowledgements before installing or certifying; this command does not certify readiness.')
# Exact-image recovery is retained in the operation's protected image archive.
# Failed candidates remain available; successful staging images can be removed.
candidate.unlink();sync(candidate.parent)
PY_MAINTENANCE_REGISTRATION
}

authenticate_maintenance_candidate() {
    installer_report_context release release_provenance
    local maintenance_unverified_binary maintenance_expected_sha maintenance_staged_sha
    # Authenticate the protected copy. A caller-writable download must not be
    # swapped between provenance verification and later privileged execution.
    maintenance_unverified_binary="$PREPARED_BINARY"
    MAINTENANCE_AUTH_BINARY="$(sudo python3 -I - "$PREPARED_BINARY" <<'PY_MAINTENANCE_AUTH_STAGE'
import os,pathlib,stat,sys,tempfile
parent=pathlib.Path('/usr/local/bin')
for p in (parent,*parent.parents):
 s=p.lstat();assert stat.S_ISDIR(s.st_mode) and s.st_uid==0 and not s.st_mode&0o022,'Unsafe authenticated staging ancestor'
fd=os.open(sys.argv[1],os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK|os.O_CLOEXEC)
with os.fdopen(fd,'rb') as source:
 s=os.fstat(source.fileno());assert stat.S_ISREG(s.st_mode) and s.st_nlink==1 and s.st_size<=128*1024*1024
 payload=source.read(128*1024*1024+1);assert len(payload)<=128*1024*1024
fd,name=tempfile.mkstemp(prefix='.fluxo-maintenance-auth.',dir=parent)
with os.fdopen(fd,'wb') as out:out.write(payload);out.flush();os.fchmod(out.fileno(),0o755);os.fsync(out.fileno())
fd=os.open(parent,os.O_RDONLY|os.O_DIRECTORY|os.O_NOFOLLOW)
try:os.fsync(fd)
finally:os.close(fd)
print(name)
PY_MAINTENANCE_AUTH_STAGE
)"
    PREPARED_BINARY="$MAINTENANCE_AUTH_BINARY"
    rm -f -- "$maintenance_unverified_binary"
    if [ -n "$LOCAL_BINARY" ]; then
        maintenance_expected_sha=$(printf '%s' "${FLUXO_LOCAL_BINARY_SHA256:-}" | tr '[:upper:]' '[:lower:]')
        maintenance_staged_sha=$(sha256sum "$PREPARED_BINARY" | awk '{print $1}')
        if ! [[ "$maintenance_expected_sha" =~ ^[0-9a-f]{64}$ ]] || [ "$maintenance_expected_sha" != "$maintenance_staged_sha" ]; then
            fluxo_message error "ERROR: Privileged candidate inspection requires the explicit local SHA to match the protected staged artifact."
            exit 1
        fi
    fi
    verify_release_attestation
}

if [ -n "$MAINTENANCE_REGISTRATION_REQUEST" ]; then
    if [ "$EUID" -ne 0 ]; then
        fluxo_message error "ERROR: Run maintenance registration through a reviewed root-owned installer with sudo."
        exit 1
    fi
    prepare_fluxo_binary
    authenticate_maintenance_candidate
    run_maintenance_registration_command
    exit 0
fi

resume_installer_execution_setup() {
    if ! sudo test -e /var/lib/fluxo/execution-installer.json &&
       ! sudo test -L /var/lib/fluxo/execution-installer.json &&
       ! sudo test -e /var/lib/fluxo/scheduler-installer.json &&
       ! sudo test -L /var/lib/fluxo/scheduler-installer.json; then return; fi
    validate_existing_fluxo_installation
    if [ "$EXISTING_INSTALL" != true ]; then
        fluxo_message error "ERROR: Reader setup evidence exists without its protected installation."
        exit 1
    fi
    local status pending expected_image expected_version installed_image candidate_image
    status="$(sudo env FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo /usr/local/bin/fluxo --installer-execution-status)" || exit 1
    read -r pending expected_image expected_version < <(python3 -c 'import json,sys; v=json.load(sys.stdin); print(str(v["pending"]).lower(),v.get("image_sha256",""),v.get("version",""))' <<< "$status")
    [ "$pending" = true ] || return 0
    echo "Resuming interrupted installation compatibility setup..."
    prepare_fluxo_binary
    installed_image="$(sudo sha256sum /usr/local/bin/fluxo | awk '{print $1}')"
    candidate_image="$(sha256sum "$PREPARED_BINARY" | awk '{print $1}')"
    if [ "$installed_image" = "$expected_image" ] && [ "$candidate_image" != "$expected_image" ]; then
        authenticate_maintenance_candidate
    else
        verify_release_attestation
    fi
    installer_report_context compatibility compatibility
    if [ "$installed_image" = "$expected_image" ] && [ "$candidate_image" != "$expected_image" ] &&
       [ -n "$ARTIFACT_MAINTENANCE_AUTHORITY" ] &&
       [ "$(timeout 5 "$PREPARED_BINARY" --installer-renewal-withdrawal-support 2>/dev/null || true)" = 1 ]; then
        detect_existing_dashboard_runtime false
        if sudo test -e /var/lib/fluxo/execution-readers.json; then
            run_maintenance_registration_command withdraw-installer-renewal || return 1
        else
            if [ "$(timeout 5 "$PREPARED_BINARY" --installer-historical-withdrawal-support 2>/dev/null || true)" != 1 ]; then
                fluxo_message error "ERROR: This candidate cannot withdraw historical installer operations." >&2
                return 1
            fi
            run_maintenance_registration_command withdraw-installer-historical || return 1
        fi
        echo "Original installer operation archived and panel state restored. Continuing the upgrade."
        return 0
    fi
    if [ "$installed_image" != "$expected_image" ] || [ "$candidate_image" != "$expected_image" ]; then
        fluxo_message error "ERROR: Reader setup requires the exact original release $expected_version ($expected_image)."
        echo "Rerun that release's installer. Its installed image and recovery evidence have been retained."
        exit 1
    fi
    INSTALLED_FLUXO_VERSION="$expected_version"
    detect_existing_dashboard_runtime false
    PANEL_DOMAIN_EXPECTED="$(read_active_panel_domain)" || return 1
    if [ -n "$PANEL_DOMAIN_EXPECTED" ]; then
        PANEL_DOMAIN_HEALTH_REQUIRED=true
        # If recovery starts with a healthy direct dashboard, assess the proxy
        # against that exact version. A stopped/unhealthy panel cannot establish
        # that the proxy was already failing.
        if wait_for_fluxo_dashboard "$INSTALLED_FLUXO_VERSION" 5 &&
           ! wait_for_fluxo_panel_domain "$PANEL_DOMAIN_EXPECTED" "$INSTALLED_FLUXO_VERSION" 5; then
            PANEL_DOMAIN_HEALTH_REQUIRED=false
            fluxo_message warning "WARNING: The existing panel domain is not healthy. Recovery will verify the direct dashboard and preserve the domain setting."
        fi
    fi
    finish_installer_execution_setup recover
    INSTALLER_REPORT_OUTCOME=success
    INSTALLER_REPORT_INSTALLED="$INSTALLED_FLUXO_VERSION"
    installer_report_context complete finalize
    echo "Fluxo ${INSTALLED_FLUXO_VERSION} setup recovered successfully. Sign in normally."
    cleanup_installer true
}

read_installer_execution_floor_id() {
    local report
    report="$(sudo env FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo \
        /usr/local/bin/fluxo execution-compatibility inspect 2>/dev/null)" || true
    printf '%s' "$report" | python3 -c '
import json,sys,uuid
try:
    j=json.load(sys.stdin)
except (ValueError,TypeError):
    raise SystemExit("Could not read execution compatibility status; preserve the installed release and retry")
if not isinstance(j,dict) or not isinstance(j.get("compatible"),bool):
    raise SystemExit("Invalid execution compatibility report")
floor=j.get("minimum_readers")
if floor is None:
    print("")
elif isinstance(floor,dict):
    value=floor.get("activation_id","")
    if not isinstance(value,str) or str(uuid.UUID(value))!=value:
        raise SystemExit("Invalid execution activation identity")
    print(value)
else:
    raise SystemExit("Invalid execution reader floor")
'
}

report_incomplete_scheduler_setup() {
    fluxo_message error "ERROR: Scheduled-job setup could not finish."
    if [ "$EXISTING_INSTALL" = false ] && wait_for_fluxo_dashboard "$INSTALLED_FLUXO_VERSION" 5; then
        echo "The Fluxo dashboard is running on port $DASHBOARD_PORT. Scheduled jobs may be unavailable."
        local login_state
        if login_state="$(read_installer_login_state)" && [[ "$login_state" = pending\ * ]]; then
            echo "To get your first login token, run sudo cat /var/lib/fluxo/.fluxo_credentials on this server."
        fi
    fi
    echo "Review the error above, then rerun the same Fluxo release with your original options to finish setup."
}

finish_installer_execution_setup() {
    installer_report_context execution scheduler_setup
    local use_http=0 panel_domain execution_pass before_floor after_floor
    if [ "$DASHBOARD_USE_HTTP" = true ]; then use_http=1; fi
    echo "Preparing background task support..."
    # A bounded sequence may finish Scheduler recovery, renew a changed task
    # backend, then refresh an incapable helper. Unchanged ordinary updates
    # stop after one pass; exact recovery always gets one follow-up review.
    for execution_pass in 1 2 3; do
        installer_report_context execution scheduler_setup
        before_floor="$(read_installer_execution_floor_id)" || return 1
        if installer_report_run sudo env "${INSTALLER_REPORT_ENV[@]}" FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo FLUXO_USE_HTTP="$use_http" \
            /usr/local/bin/fluxo execution-compatibility install >/dev/null; then
            :
        else
            report_incomplete_scheduler_setup
            return 1
        fi
        installer_report_context service service_health
        if ! wait_for_fluxo_dashboard "$INSTALLED_FLUXO_VERSION" 60; then
            installer_report_failure "${DASHBOARD_HEALTH_CAUSE:-service_unhealthy}" "${DASHBOARD_HEALTH_EXIT:-}"
            fluxo_message error "ERROR: The compatible panel did not become healthy after reader setup; rerun this release's installer."
            return 1
        fi
        installer_report_context service panel_health
        panel_domain="$(read_active_panel_domain)" || return 1
        if [ "$panel_domain" != "$PANEL_DOMAIN_EXPECTED" ]; then
            installer_report_failure state_failed
            fluxo_message error "ERROR: The panel-domain setting changed during reader setup."
            return 1
        fi
        if [ "$PANEL_DOMAIN_HEALTH_REQUIRED" = true ] &&
           ! wait_for_fluxo_panel_domain "$panel_domain" "$INSTALLED_FLUXO_VERSION" 30; then
            installer_report_failure panel_unhealthy
            fluxo_message error "ERROR: The preserved panel domain did not become healthy after reader setup."
            return 1
        fi
        installer_report_context execution scheduler_complete
        installer_report_run sudo env "${INSTALLER_REPORT_ENV[@]}" FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo FLUXO_USE_HTTP="$use_http" \
            /usr/local/bin/fluxo execution-compatibility install-complete >/dev/null || {
                report_incomplete_scheduler_setup
                return 1
            }
        after_floor="$(read_installer_execution_floor_id)" || return 1
        if [ "$before_floor" = "$after_floor" ] &&
           { [ "${1:-}" != recover ] || [ "$execution_pass" != 1 ]; }; then
            break
        fi
    done
}

# Base eligibility is checked before runtime recovery, package/repository work,
# configuration, services or database initialization. Only authenticated candidate
# staging and read-only inspection happen here.
base_install_command() {
    installer_report_run sudo env "${INSTALLER_REPORT_ENV[@]}" FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo FLUXO_BASE_INSTALLER_LEASE_ID="$SCHEDULER_LEASE_ID" "$PREPARED_BINARY" base-install "$1"
}

preflight_base_installation() {
    local admission mode_and_recovery
    if [ -z "$PREPARED_BINARY" ]; then prepare_fluxo_binary; fi
    if [ "$PREPARED_BINARY" != "$MAINTENANCE_AUTH_BINARY" ] || [ -z "$MAINTENANCE_AUTH_BINARY" ]; then
        authenticate_maintenance_candidate
    fi
    installer_report_context compatibility compatibility
    if [ "$(sudo timeout 5 "$PREPARED_BINARY" --base-support 2>/dev/null || true)" != fluxo.base.v1 ]; then
        fluxo_message error "ERROR: This installer requires a base release candidate. The selected binary is not a base release."
        echo "Select the intended base release or candidate and rerun this installer; no installation changes were made."
        exit 1
    fi
    if admission="$(base_install_command inspect-installer)"; then
        :
    else
        # Original diagnostics have already gone to stderr. Only the structured
        # presentation action selects this final block; errors are never parsed.
        local action
        action="$(python3 -c 'import json,sys; print(json.load(sys.stdin).get("refusal_action", "review"))' <<< "$admission" 2>/dev/null)" || action=review
        fluxo_message error "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
        case "$action" in
            bridge)
                INSTALLER_REPORT_ERROR=preparation_required
                fluxo_message warning "ONE-TIME UPGRADE STEP REQUIRED"
                echo ""
                echo "Your existing installation needs a compatibility update"
                echo "before Fluxo ${INSTALL_VERSION_LABEL} can be installed."
                echo ""
                echo "Complete these steps in order:"
                echo ""
                fluxo_message heading "1. Prepare your existing installation using v0.4.59:"
                echo ""
                echo "sudo curl -fsSL https://fluxo.fabiotech.dev/releases/v0.4.59/install.sh -o /root/fluxo-prepare.sh &&"
                echo "sudo env FLUXO_VERSION=v0.4.59 bash /root/fluxo-prepare.sh"
                echo ""
                fluxo_message heading "2. Once step 1 finishes successfully, run the latest installer:"
                echo ""
                echo "sudo curl -fsSL https://fluxo.fabiotech.dev/install.sh -o /root/fluxo-install.sh &&"
                echo "sudo bash /root/fluxo-install.sh"
                ;;
            recovery)
                fluxo_message error "UPGRADE PAUSED"
                echo "Existing work needs completion or recovery."
                echo ""
                fluxo_message heading "1. Follow the exact-image recovery instructions above."
                echo "Use the same release's installer for an interrupted installation."
                fluxo_message heading "2. Run this base installer again after recovery finishes."
                ;;
            *)
                fluxo_message error "UPGRADE PAUSED"
                echo "The existing installation needs review."
                echo ""
                fluxo_message heading "1. Resolve the diagnostic above using the original installation and recovery evidence."
                fluxo_message heading "2. Run this base installer again."
                ;;
        esac
        echo ""
        echo "This attempt did not change your installed Fluxo version,"
        echo "site configuration or database."
        fluxo_message error "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
        exit 1
    fi
    mode_and_recovery="$(python3 -c 'import json,sys; a=json.load(sys.stdin); print(a["mode"], str(a.get("recover_fresh") is True).lower())' <<< "$admission")"
    read -r BASE_INSTALL_MODE BASE_RECOVER_FRESH <<< "$mode_and_recovery"
    case "$BASE_INSTALL_MODE" in
        fresh|fresh-pending|bridge|base|base-recovery) ;;
        *) echo "ERROR: Unsupported base admission response."; exit 1 ;;
    esac
    if [ "$BASE_INSTALL_MODE" = fresh ] || [ "$BASE_INSTALL_MODE" = fresh-pending ]; then
        if [ "$(sudo timeout 5 "$PREPARED_BINARY" base-install supports-fresh-publication 2>/dev/null || true)" != 1 ]; then
            echo "The selected release requires its own installer for a fresh setup. Run only one installer at a time." >&2
            exit 1
        fi
    fi
    if [ "$BASE_INSTALL_MODE" = bridge ]; then
        fluxo_message success "Completed bridge verified. Continuing to the base automatically."
    fi
}

# Fluxo panel update protocol: 1
# Fluxo panel reporting protocol: 1
# Serialize root installations, including terminal and dashboard upgrades.
# The verifier above never holds this lock while handing off to the installer.
if [ "$EUID" = 0 ]; then
    exec {fluxo_install_fd}>>/run/fluxo-installer.lock
    if ! /usr/bin/flock -n "$fluxo_install_fd"; then
        echo "Another Fluxo installation is running. Wait for it to finish." >&2
        exit 1
    fi
fi

INSTALLER_REPORT_STAGE=compatibility
installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" compatibility
preflight_base_installation
if [ "$INSTALL_GO" = true ] && [ "$BASE_INSTALL_MODE" != fresh ] && [ "$BASE_INSTALL_MODE" != fresh-pending ]; then
    echo "The --go option is for a fresh Fluxo installation. On an existing server, install Go in Runtime > Go."
    exit 1
fi
if [ "${INSTALL_RUST:-false}" = true ] && [ "$BASE_INSTALL_MODE" != fresh ] && [ "$BASE_INSTALL_MODE" != fresh-pending ]; then
    echo "The --rust option is for a fresh Fluxo installation. On an existing server, use Runtime > Rust."
    exit 1
fi
# Bridge interruptions remain owned by the published bridge installer. Base
# updates preserve their own exact recovery path after the early admission gate.
if [ "$BASE_INSTALL_MODE" = base ] || [ "$BASE_INSTALL_MODE" = base-recovery ]; then
    resume_installer_execution_setup
    if [ "$BASE_INSTALL_MODE" = base-recovery ]; then preflight_base_installation; fi
fi
if [ "$BASE_INSTALL_MODE" = fresh-pending ] && [ "$BASE_RECOVER_FRESH" = true ]; then
    installer_report_context compatibility installation_state
    installer_report_run sudo env "${INSTALLER_REPORT_ENV[@]}" FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo /usr/local/bin/fluxo \
        base-install recover-fresh "$PREPARED_BINARY" >/dev/null
fi
preflight_execution_reader_formats
skip_current_fluxo_release
INSTALLER_REPORT_STAGE=preflight
preflight_host
select_optional_components
warn_external_node_process_managers
if [ -z "$PREPARED_BINARY" ]; then
    prepare_fluxo_binary
    verify_release_attestation
fi
installer_report_context compatibility compatibility
check_prepared_execution_readers
if [ "$INSTALL_GO" = true ] && ! sudo "$PREPARED_BINARY" --supports-go-toolchain >/dev/null 2>&1; then
    echo "The selected Fluxo binary does not support Laravel Go." >&2
    exit 1
fi
if [ "${INSTALL_RUST:-false}" = true ] && ! sudo "$PREPARED_BINARY" --supports-rust-toolchain >/dev/null 2>&1; then
    echo "The selected Fluxo binary does not support Laravel Rust." >&2
    exit 1
fi
load_release_installer_tool_versions

installer_report_context compatibility compatibility
# A panel which predates Node runtime journals cannot preserve their approved
# selection or recovery holds. Refuse that downgrade before provisioning work.
if ! sudo python3 - "$PREPARED_BINARY" <<'PY_NODE_COMPAT'
import json, os, pathlib, sqlite3, subprocess, sys
system_task_state = any(os.path.lexists(p) for p in ('/var/lib/fluxo-system-tasks','/var/lib/fluxo-system-tasks.initialized','/var/lib/fluxo-system-tasks.lock'))
if system_task_state:
    result = subprocess.run([sys.argv[1], '--system-task-support'], capture_output=True, text=True, timeout=10)
    required=1
    state=pathlib.Path('/var/lib/fluxo-system-tasks/state.json')
    if state.exists():
        schema=json.loads(state.read_text()).get('schema');required=3 if schema==3 else 2 if schema==2 else 1
    floor=pathlib.Path('/var/lib/fluxo/execution-readers.json')
    if floor.exists():required=max(required,json.loads(floor.read_text()).get('system_task_support',3))
    if result.returncode or result.stdout.strip() not in ('1','2','3') or int(result.stdout.strip())<required:
        sys.exit('The selected Fluxo release cannot preserve guarded scheduled jobs and their pending execution evidence. Choose a compatible release.')
state = pathlib.Path('/var/lib/fluxo/node-toolchain.json')
required = False
migration_required = False
if state.exists():
    required = bool(json.loads(state.read_text()).get('approved_node'))
db = pathlib.Path('/var/lib/fluxo/fluxo.db')
if db.exists():
    with sqlite3.connect('file:' + str(db) + '?mode=ro', uri=True) as connection:
        if connection.execute("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='node_update_generations'").fetchone()[0]:
            for (payload,) in connection.execute('SELECT payload FROM node_update_generations'):
                required = True
                generation = json.loads(payload)
                migration_required = migration_required or generation.get('plan', {}).get('migration') is not None
if required:
    result = subprocess.run([sys.argv[1], '--node-update-support'], capture_output=True, text=True)
    if result.returncode or result.stdout.strip() != '1':
        sys.exit('The selected Fluxo release cannot preserve Node.js update approvals and recovery. Choose a release with Node.js update support.')
if migration_required:
    result = subprocess.run([sys.argv[1], '--node-migration-support'], capture_output=True, text=True)
    if result.returncode or result.stdout.strip() != '1':
        sys.exit('The selected Fluxo release cannot preserve legacy Node.js migration and exact APT recovery. Choose a release with Node.js migration support.')
PY_NODE_COMPAT
then
    fluxo_message error "ERROR: Node.js update compatibility could not be established."
    exit 1
fi

echo "========================================="
fluxo_message heading "Starting Fluxo ${INSTALL_VERSION_LABEL} installation..."
echo "========================================="

if [ "$BASE_INSTALL_MODE" = fresh ] || [ "$BASE_INSTALL_MODE" = fresh-pending ]; then
    base_install_command prepare-fresh
fi

# The daemon validates the current credential format.

installer_report_context compatibility installation_state
CREDS_DIR="/var/lib/fluxo"
CREDS_FILE="${CREDS_DIR}/.fluxo_credentials"
sudo mkdir -p "${CREDS_DIR}"
sudo chown root:root "${CREDS_DIR}"
sudo chmod 0700 "${CREDS_DIR}"

# Existing-install dependency work must never patch PHP outside the managed
# review/drain/retained-archive workflow. This process-local APT configuration
# rejects every PHP archive before dpkg starts, and disables package removals.
# It is inherited explicitly by optional toolchain commands as well.
installer_apt() (
    local -a custody=(/usr/bin/python3 -I "$INSTALLER_APT_GUARD_DIR/custody.py")
    if [ "${1:-}" = --fresh-rust-candidate ]; then
        [ "$#" -ge 3 ] || exit 2
        custody+=("$1" "$2")
        shift 2
    fi
    local report_apt_stage="${INSTALLER_REPORT_STAGE:-packages}" report_apt_step="${INSTALLER_REPORT_STEP:-package_install}"
    if [ "${*: -1}" = update ]; then report_apt_step=apt_indexes; fi
    installer_report_context "$report_apt_stage" "$report_apt_step"
    if [ "${1:-}" != install ]; then
        installer_report_run sudo env "${INSTALLER_APT_ENV[@]}" DEBIAN_FRONTEND=noninteractive "${custody[@]}" "$@"
        exit "$?"
    fi

    # Retry downloads, never a package installation which may have started dpkg.
    # Keep the same process-local PHP/Scheduler guard on every APT command.
    local download_log attempt status download_http
    local -a pipeline_status
    download_log="$(mktemp)" || exit "$?"
    trap 'rm -f -- "$download_log"' EXIT
    for attempt in 1 2; do
        installer_report_context "$report_apt_stage" "$report_apt_step"
        if sudo env "${INSTALLER_APT_ENV[@]}" DEBIAN_FRONTEND=noninteractive LC_ALL=C \
            "${custody[@]}" -o Acquire::Retries=0 -o Acquire::http::Timeout=25 \
            -o Acquire::https::Timeout=25 -o DPkg::Lock::Timeout=120 \
            --download-only "$@" 2>&1 | tee "$download_log"; then
            # Use verified cached archives. If the package selection changes or
            # installation fails, stop rather than downloading or replaying dpkg.
            if installer_report_run sudo env "${INSTALLER_APT_ENV[@]}" DEBIAN_FRONTEND=noninteractive \
                "${custody[@]}" --no-download "$@"; then
                exit 0
            else
                status=$?
                installer_report_failure apt_install_failed "$status"
                fluxo_message error "ERROR: Package installation failed. It was not retried automatically."
                echo "Review the APT/dpkg error above before rerunning the Fluxo installer."
                exit "$status"
            fi
        else
            pipeline_status=("${PIPESTATUS[@]}")
            status="${pipeline_status[0]}"
            download_http=""
            if grep -Eq '^E: Failed to fetch https?://[^[:space:]]+[[:space:]]+404[[:space:]]+Not Found([[:space:]]|$)' "$download_log"; then
                download_http=404
            fi
            if [ "$status" -ne 0 ]; then
                installer_report_failure apt_download_failed "$status" "$download_http"
            else
                # The pipeline failed in tee, not in the APT invocation.
                installer_report_failure unknown
                status=1
            fi
        fi

        if [ "$attempt" -eq 1 ] && [ "${pipeline_status[1]}" -eq 0 ] && [ "$download_http" = 404 ]; then
            echo "A package repository returned HTTP 404. Refreshing package indexes and retrying downloads once..."
            installer_report_context "$report_apt_stage" apt_indexes
            if installer_report_run sudo env "${INSTALLER_APT_ENV[@]}" DEBIAN_FRONTEND=noninteractive \
                "${custody[@]}" -o APT::Update::Error-Mode=any -o Acquire::Retries=0 \
                -o Acquire::http::Timeout=25 -o Acquire::https::Timeout=25 \
                -o DPkg::Lock::Timeout=120 update; then
                continue
            else
                status=$?
                fluxo_message error "ERROR: Package indexes could not be refreshed. The download retry was cancelled."
            fi
        fi
        fluxo_message error "ERROR: Required package downloads could not finish. The APT output above identifies the repository or package."
        echo "No package installation was started by this download attempt. Earlier installer steps may have completed."
        echo "For HTTP 404, the repository may still be synchronizing. Wait a few minutes, then rerun the same Fluxo installer with your original options."
        echo "Help: https://fluxo.fabiotech.dev/docs/reference/troubleshooting#ubuntu-package-download-fails-with-404"
        exit "$status"
    done
)
prepare_installer_php_guard() {
    local mode=existing policy_action support
    [ "$EXISTING_INSTALL" = true ] || mode=fresh
    INSTALLER_APT_GUARD_DIR="$(sudo mktemp -d /var/lib/fluxo/installer-apt-XXXXXXXX)"
    sudo chmod 0700 "$INSTALLER_APT_GUARD_DIR"
    support="$("$PREPARED_BINARY" --scheduler-support 2>/dev/null || true)"
    if [ "$support" = 3 ] || [ "$support" = 4 ] || [ "$support" = 5 ] || [ "$support" = 6 ] || [ "$support" = 7 ]; then
        sudo "$PREPARED_BINARY" scheduler-installer-policy "$mode" | sudo tee "$INSTALLER_APT_GUARD_DIR/scheduler.json" >/dev/null
    else
        # Explicit old releases retain their original scheduling contract. The
        # transaction guard still prevents changing a pre-existing provider.
        sudo /usr/bin/python3 - "$EXISTING_INSTALL" <<'PY_OLD' | sudo tee "$INSTALLER_APT_GUARD_DIR/scheduler.json" >/dev/null
import json,subprocess,sys
out=subprocess.check_output(["dpkg-query","-W","-f=${binary:Package}\t${db:Status-Status}\t${Version}\t${Provides}\n"],text=True)
packages={}
for line in out.splitlines():
    name,status,version,provides=line.split("\t")
    name=name.split(":")[0]
    if status=="installed" and (name in {"cron","cronie","systemd-cron","bcron","fcron","cron-daemon-common"} or any(x.strip().split()[0]=="cron-daemon" for x in provides.split(",") if x.strip())):packages[name]=version
print(json.dumps(dict(action="preserve",packages=packages,allowed_new=[])))
PY_OLD
    fi
    sudo chmod 0600 "$INSTALLER_APT_GUARD_DIR/scheduler.json"
    policy_action="$(sudo /usr/bin/python3 -c 'import json,sys; p=json.load(open(sys.argv[1])); print(p["action"]); print(p.get("message", ""),file=sys.stderr)' "$INSTALLER_APT_GUARD_DIR/scheduler.json")"
    if [ "$policy_action" = blocked ]; then
        fluxo_message error "ERROR: Scheduling configuration needs review; no scheduling engine has been changed."
        exit 1
    fi
    sudo tee "$INSTALLER_APT_GUARD_DIR/guard.py" >/dev/null <<'PY'
import json
import pathlib
import re
import subprocess
import sys

root=pathlib.Path(__file__).parent
policy=json.loads((root/"scheduler.json").read_text())
preserve_php=(root/"preserve-php").exists()
allowed=set(policy["allowed_new"])
known=set(policy["packages"])

def is_php(package):
    return re.match(r"^(?:php(?:$|[0-9-])|libapache2-mod-php)",package)

def is_scheduler(package,provides=""):
    return package in known or package in {"cron","cronie","cron-daemon-common","systemd-cron","bcron","fcron"} or any(x.strip().split()[0]=="cron-daemon" for x in provides.split(",") if x.strip())

# Runs under the native APT transaction lock, including pending configuration.
states=subprocess.check_output(["/usr/bin/dpkg-query","-W","-f=${binary:Package}\t${db:Status-Status}\t${db:Status-Eflag}\t${Provides}\t${Version}\n"],text=True)
current={}
for line in states.splitlines():
    package,status,error,provides,version=line.split("\t")
    package=package.split(":")[0]
    if is_scheduler(package,provides) and status=="installed":current[package]=version
    planned=package in allowed and error=="ok"
    if ((preserve_php and is_php(package)) or (is_scheduler(package,provides) and not planned)) and (status not in {"installed","config-files","not-installed"} or error!="ok"):
        sys.exit("PHP or scheduler packages need repair before installing Fluxo. Review their dpkg state and retry; no automatic package repair was attempted.")
if any(current.get(package)!=version for package,version in policy["packages"].items() if package not in allowed) or any(package not in known and package not in allowed for package in current):
    sys.exit("The installed scheduling provider changed during setup. Review its state and retry the installer.")
if "--pending" in sys.argv:sys.exit(0)
# APT may spend minutes downloading packages. Check again under its lock
# before dpkg can start cron or activate a newly added schedule.
if policy["action"] == "install-cron":
    candidate=(root/"policy-candidate").read_text().strip()
    latest=json.loads(subprocess.check_output([candidate,"scheduler-installer-policy","fresh"],stdin=subprocess.DEVNULL))
    if latest["action"] != "install-cron" or latest["packages"] != policy["packages"]:
        sys.exit("Scheduling configuration changed during setup. Review the cron files and retry. Fluxo did not start cron.")
for line in sys.stdin:
    archive=line.rstrip("\n")
    if not archive:continue
    package=subprocess.check_output(["/usr/bin/dpkg-deb","-f",archive,"Package"],text=True).strip()
    provides=subprocess.check_output(["/usr/bin/dpkg-deb","-f",archive,"Provides"],text=True).strip()
    if preserve_php and is_php(package):
        sys.exit("PHP packages must be updated through Runtime > PHP. Complete or repair missing PHP requirements there, then retry the Fluxo installer.")
    if is_scheduler(package,provides) and package not in allowed:
        sys.exit("Fluxo preserves the installed scheduling engine. This transaction would configure or change a scheduler package; update or repair that engine separately, then retry.")
PY
    if [ "$EXISTING_INSTALL" = true ]; then sudo touch "$INSTALLER_APT_GUARD_DIR/preserve-php"; fi
    sudo tee "$INSTALLER_APT_GUARD_DIR/apt.conf" >/dev/null <<EOF
APT::Get::Remove "false";
DPkg::Pre-Invoke { "/usr/bin/python3 $INSTALLER_APT_GUARD_DIR/guard.py --pending"; };
DPkg::Pre-Install-Pkgs { "/usr/bin/python3 $INSTALLER_APT_GUARD_DIR/guard.py"; };
EOF
    sudo chmod 0600 "$INSTALLER_APT_GUARD_DIR/guard.py" "$INSTALLER_APT_GUARD_DIR/apt.conf"
    # Early dependencies precede the Scheduler installer lease. Each APT
    # invocation owns only the Fluxo package lock, from admission through exit.
    # Later optional toolchains may already hold the lifecycle lease.
    sudo tee "$INSTALLER_APT_GUARD_DIR/custody.py" >/dev/null <<'PY_INSTALLER_APT_CUSTODY'
import fcntl
import os
import re
import signal
import stat
import subprocess
import sys
import time

PACKAGE_LOCK = "/run/lock/fluxo-packages.lock"
RUST_WORKER = "/sys/fs/cgroup/system.slice/fluxo-rust-packages.service"
RUST_HOLD = "/var/lib/fluxo/rust-package-custody.json"
RUST_UNIT = "fluxo-rust-packages.service"
RUST_UNIT_FILES = tuple(prefix + RUST_UNIT for prefix in ("/run/systemd/transient/", "/run/systemd/system/", "/etc/systemd/system/"))


def run_apt(args):
    candidate = None
    if args[:1] == ["--fresh-rust-candidate"]:
        if len(args) < 3 or not re.fullmatch(r"/usr/local/bin/\.fluxo-install\.[a-zA-Z0-9]{6}", args[1]):
            raise RuntimeError("invalid staged Rust installer candidate")
        candidate, args = args[1], args[2:]
    lock = os.open(PACKAGE_LOCK, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW | os.O_CLOEXEC, 0o600)
    try:
        info = os.fstat(lock)
        if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_nlink != 1 or info.st_mode & 0o22:
            raise RuntimeError("unsafe Fluxo package lock")
        deadline = time.monotonic() + 120
        while True:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                break
            except BlockingIOError:
                if time.monotonic() >= deadline:
                    raise RuntimeError("another Fluxo package action still owns the package lock")
                time.sleep(0.25)
        for path in (RUST_WORKER, RUST_HOLD, *RUST_UNIT_FILES):
            try:
                os.lstat(path)
            except FileNotFoundError:
                continue
            raise RuntimeError("Rust package worker or its outcome still requires reconciliation")
        if candidate is not None:
            phase = subprocess.run([candidate, "rust-toolchain", "phase"], check=False, stdout=subprocess.PIPE, timeout=20,
                                   env={"PATH": "/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL": "C",
                                        "FLUXO_ENV": "prod", "FLUXO_DATA_DIR": "/var/lib/fluxo"})
            if phase.returncode != 0 or phase.stdout != b"provision\n":
                raise RuntimeError("fresh Rust installer candidate changed before package admission")
        # Do not put a second lock in apt or acquire the lifecycle lock here.
        # A foreground interrupt can reach apt, but the wrapper waits for its
        # real outcome before releasing the Fluxo lease.
        old_term = signal.signal(signal.SIGTERM, lambda *_: None)
        old_int = signal.signal(signal.SIGINT, lambda *_: None)
        try:
            # Share the locked open file description with apt itself. Its
            # ExecFork path preserves APT::Keep-Fds for launched processes.
            # The parent still waits and returns the original status.
            result = subprocess.run(["/usr/bin/apt-get", "-o", "APT::Keep-Fds::=" + str(lock)] + args,
                                    check=False, pass_fds=(lock,))
            return 128 - result.returncode if result.returncode < 0 else result.returncode
        finally:
            signal.signal(signal.SIGTERM, old_term)
            signal.signal(signal.SIGINT, old_int)
    finally:
        os.close(lock)


if __name__ == "__main__":
    try:
        sys.exit(run_apt(sys.argv[1:]))
    except (OSError, RuntimeError, subprocess.TimeoutExpired) as error:
        sys.exit("Fluxo installer package admission refused: " + str(error))
PY_INSTALLER_APT_CUSTODY
    sudo chmod 0600 "$INSTALLER_APT_GUARD_DIR/custody.py"
    INSTALLER_APT_ENV=("APT_CONFIG=$INSTALLER_APT_GUARD_DIR/apt.conf")
    if [ "$policy_action" = install-cron ]; then
        installer_apt -o APT::Update::Error-Mode=any update
        printf '%s\n' "$PREPARED_BINARY" | sudo tee "$INSTALLER_APT_GUARD_DIR/policy-candidate" >/dev/null
        # Minimal images can lack the stock login and user lookup modules.
        # Let Ubuntu configure missing modules without replacing custom files.
        installer_apt install -y --no-upgrade cron libpam-cap libnss-systemd
        sudo systemctl enable --now cron.service
        # The planned first installation is over. Later dependency transactions
        # must not reconfigure or restart this newly provisioned provider.
        sudo "$PREPARED_BINARY" scheduler-installer-policy existing | sudo tee "$INSTALLER_APT_GUARD_DIR/scheduler.json" >/dev/null
        sudo chmod 0600 "$INSTALLER_APT_GUARD_DIR/scheduler.json"
    fi
}
installer_report_context packages package_guard
prepare_installer_php_guard

INSTALLER_REPORT_STAGE=repositories
installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" php_repository
# 0. Install Dependencies
echo "Preparing the official PHP package repository..."
if [ "$("$PREPARED_BINARY" --php-repository-support 2>/dev/null || true)" = 1 ]; then
    if ! sudo /usr/bin/python3 -c 'import apt, apt_pkg' >/dev/null 2>&1; then
        installer_apt -o APT::Update::Error-Mode=any update
        installer_apt install -y python3-apt ca-certificates
    fi
    # A supervised existing-install migration must execute a root-owned binary
    # that remains present if this foreground installer disconnects.
    sudo install -d -m 0700 -o root -g root /var/lib/fluxo/repository-setup
    atomic_install_root "$PREPARED_BINARY" /var/lib/fluxo/repository-setup/fluxo 0700
    if installer_report_run sudo env FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo /var/lib/fluxo/repository-setup/fluxo php-repository-setup; then
        :
    else
        installer_report_failure repository_setup_failed "$INSTALLER_REPORT_TOOL_EXIT"
        fluxo_message error "ERROR: PHP repository setup did not finish safely. No PHP update was installed by repository setup."
        echo "Resolve the reported repository issue and retry this installer. Custom or conflicting configuration is never overwritten."
        exit 1
    fi
else
    # Explicit older release installs retain their original repository contract.
    installer_apt -o APT::Update::Error-Mode=any update
    installer_apt install -y software-properties-common python3-apt
    ensure_php_ppa
fi
installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" apt_indexes
installer_apt -o APT::Update::Error-Mode=any update

INSTALLER_REPORT_STAGE=packages
installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" package_install
if [ "$EXISTING_INSTALL" = true ]; then
    echo "Preparing Fluxo dependencies..."
    echo "Preserving installed PHP packages and CLI selection. PHP updates remain available through Runtime > PHP."
    installer_apt install -y nginx certbot ufw fail2ban git curl gnupg ca-certificates util-linux
else
    echo "Installing Nginx, PHP 8.4 FPM, Certbot, UFW, and Fail2Ban..."
    installer_apt install -y nginx php8.4-fpm php8.4-cli php8.4-mysql php8.4-pgsql php8.4-sqlite3 php8.4-curl php8.4-mbstring php8.4-xml php8.4-gd php8.4-zip php8.4-bcmath php8.4-intl php8.4-redis certbot ufw fail2ban git curl gnupg ca-certificates util-linux
    echo "Setting PHP 8.4 as the default CLI version..."
    installer_report_context packages php_cli
    installer_report_run sudo update-alternatives --set php /usr/bin/php8.4
fi

install_composer() (
    set -Eeuo pipefail
    local temp_dir version_output actual_sha256
    temp_dir="$(mktemp -d)"
    trap 'rm -rf "$temp_dir"' EXIT

    curl_fetch "$temp_dir/composer.phar" "https://getcomposer.org/download/${COMPOSER_VERSION}/composer.phar" 120
    actual_sha256="$(sha256sum "$temp_dir/composer.phar" | awk '{print $1}')"
    if [ "$actual_sha256" != "$COMPOSER_SHA256" ]; then
        installer_report_failure checksum_mismatch
        fluxo_message error "ERROR: Composer ${COMPOSER_VERSION} did not match the SHA-256 authenticated by the Fluxo release."
        exit 1
    fi
    version_output="$(COMPOSER_ALLOW_SUPERUSER=1 installer_report_run php "$temp_dir/composer.phar" --version --no-ansi 2>&1)"
    if [[ "$version_output" != "Composer version ${COMPOSER_VERSION} "* ]]; then
        fluxo_message error "ERROR: Composer ${COMPOSER_VERSION} was requested, but the downloaded PHAR reported:"
        echo "$version_output"
        exit 1
    fi
    atomic_install_root_locked "$temp_dir/composer.phar" /usr/local/bin/composer 0755 /run/lock/fluxo-composer.lock
)

install_wp_cli() (
    set -Eeuo pipefail
    local temp_dir fingerprint version_output existing_verified=false
    temp_dir="$(mktemp -d)"
    trap 'rm -rf "$temp_dir"' EXIT

    curl_fetch "$temp_dir/wp-cli.phar.asc" "https://github.com/wp-cli/wp-cli/releases/download/v${WP_CLI_VERSION}/wp-cli-${WP_CLI_VERSION}.phar.asc" 60
    curl_fetch "$temp_dir/wp-cli.pgp" https://raw.githubusercontent.com/wp-cli/builds/gh-pages/wp-cli.pgp 60

    installer_report_run mkdir "$temp_dir/gnupg"
    installer_report_run chmod 0700 "$temp_dir/gnupg"
    GNUPGHOME="$temp_dir/gnupg" installer_report_run gpg --batch --quiet --import "$temp_dir/wp-cli.pgp"
    fingerprint="$(GNUPGHOME="$temp_dir/gnupg" installer_report_run gpg --batch --with-colons --fingerprint releases@wp-cli.org | awk -F: '$1 == "fpr" { print $10; exit }')"
    if [ "$fingerprint" != "63AF7AA15067C05616FDDD88A3A2E8F226F0BC06" ]; then
        fluxo_message error "ERROR: WP-CLI signing key fingerprint did not match the pinned official key."
        exit 1
    fi
    # Reuse an installed copy only when the pinned release signature verifies it.
    # Copy into the private stage so source permissions and capabilities are not inherited.
    if [ -f /usr/local/bin/wp ] && [ ! -L /usr/local/bin/wp ]; then
        if installer_report_run install -m 0600 -- /usr/local/bin/wp "$temp_dir/wp-cli.phar" &&
            GNUPGHOME="$temp_dir/gnupg" installer_report_run gpg --batch --verify "$temp_dir/wp-cli.phar.asc" "$temp_dir/wp-cli.phar" >/dev/null 2>&1; then
            existing_verified=true
        fi
    fi
    if [ "$existing_verified" != true ]; then
        # The PHAR can exceed five minutes on slower server connections.
        curl_fetch "$temp_dir/wp-cli.phar" "https://github.com/wp-cli/wp-cli/releases/download/v${WP_CLI_VERSION}/wp-cli-${WP_CLI_VERSION}.phar" 900
    fi
    GNUPGHOME="$temp_dir/gnupg" installer_report_run gpg --batch --verify "$temp_dir/wp-cli.phar.asc" "$temp_dir/wp-cli.phar"
    installer_report_run php "$temp_dir/wp-cli.phar" --info >/dev/null
    version_output="$(installer_report_run php "$temp_dir/wp-cli.phar" --allow-root --version 2>&1)"
    if [ "$version_output" != "WP-CLI ${WP_CLI_VERSION}" ]; then
        fluxo_message error "ERROR: WP-CLI ${WP_CLI_VERSION} was requested, but the downloaded PHAR reported:"
        echo "$version_output"
        exit 1
    fi
    atomic_install_root "$temp_dir/wp-cli.phar" /usr/local/bin/wp 0755
)

# 0.5. Initialize Firewall Safely
INSTALLER_REPORT_STAGE=security
installer_report_context security firewall_setup
echo "Initializing UFW Firewall safely..."
current_ufw_status="$(sudo env LC_ALL=C LANGUAGE=C ufw status)" || {
    installer_report_failure firewall_check_failed
    fluxo_message error "ERROR: UFW state could not be revalidated immediately before firewall setup."
    printf '%s\n' "$current_ufw_status"
    exit 1
}
current_ufw_config_enabled=false
if sudo grep -Eq '^ENABLED=yes$' /etc/ufw/ufw.conf 2>/dev/null; then
    current_ufw_config_enabled=true
fi
case "$current_ufw_status" in
    "Status: active"*) current_ufw_active=true ;;
    "Status: inactive"*) current_ufw_active=false ;;
    *)
        installer_report_failure firewall_check_failed
        fluxo_message error "ERROR: UFW returned an unrecognized state immediately before firewall setup."
        printf '%s\n' "$current_ufw_status"
        exit 1
        ;;
esac
if [ "$current_ufw_active" != "$current_ufw_config_enabled" ] ||
   [ "$current_ufw_active" != "$UFW_WAS_ACTIVE" ]; then
    installer_report_failure firewall_inconsistent
    fluxo_message error "ERROR: UFW state changed or became inconsistent after preflight."
    echo "No Fluxo firewall rules were added. Review UFW and rerun the installer."
    exit 1
fi
if [ "$UFW_WAS_ACTIVE" = true ]; then
    echo "UFW was already active. Preserving its existing rules without adding broader access."
    echo "Confirm that the effective SSH port(s), 80/tcp, 443/tcp, and 9595/tcp are allowed as intended."
elif [ "$EXISTING_INSTALL" = true ]; then
    echo "UFW was inactive before this upgrade. Preserving that state and leaving its rules unchanged."
else
    if ! live_ssh_ports="$(firewall_ssh_ports "$SSH_CONFIG_PORTS")" || [ "$live_ssh_ports" != "$SSH_PORTS" ]; then
        installer_report_failure ssh_port_unknown
        fluxo_message error "ERROR: The SSH listening ports changed or could not be verified. Check ssh.socket and rerun the installer. No firewall rules were added."
        exit 1
    fi
    while IFS= read -r ssh_port; do
        installer_report_run sudo ufw allow "${ssh_port}/tcp"
    done <<< "$SSH_PORTS"
    installer_report_run sudo ufw allow 80/tcp
    installer_report_run sudo ufw allow 443/tcp
    if [ -n "$MANAGEMENT_CIDR" ]; then
        installer_report_run sudo ufw allow from "$MANAGEMENT_CIDR" to any port 9595 proto tcp
    else
        installer_report_run sudo ufw allow 9595/tcp
    fi
    installer_report_run sudo ufw --force enable
    enabled_ufw_status="$(sudo env LC_ALL=C LANGUAGE=C ufw status)" || {
        installer_report_failure firewall_check_failed
        fluxo_message error "ERROR: UFW could not be verified after enabling it."
        printf '%s\n' "$enabled_ufw_status"
        exit 1
    }
    if [[ "$enabled_ufw_status" != "Status: active"* ]] ||
       ! sudo grep -Eq '^ENABLED=yes$' /etc/ufw/ufw.conf 2>/dev/null; then
        installer_report_failure firewall_inconsistent
        fluxo_message error "ERROR: UFW did not reach a consistent active state after setup."
        exit 1
    fi
    UFW_RULES_MANAGED_BY_INSTALLER=true
fi

write_installer_firewall_manifest() {
    local manifest_temp
    if [ "$UFW_RULES_MANAGED_BY_INSTALLER" != true ]; then
        return
    fi
    manifest_temp="$(mktemp)"
    if ! python3 -c 'import json, sys
ports = [line.strip() for line in sys.argv[1].splitlines() if line.strip()]
source = sys.argv[2] or "Any"
rules = [{"name": "SSH", "rule_type": "allow", "port": port + "/tcp", "from_ip": "Any"} for port in ports]
rules.extend([
    {"name": "HTTP", "rule_type": "allow", "port": "80/tcp", "from_ip": "Any"},
    {"name": "HTTPS", "rule_type": "allow", "port": "443/tcp", "from_ip": "Any"},
    {"name": "Fluxo Dashboard", "rule_type": "allow", "port": "9595/tcp", "from_ip": source},
])
json.dump({"version": 1, "rules": rules}, sys.stdout, separators=(",", ":"))
sys.stdout.write("\n")' "$SSH_PORTS" "$MANAGEMENT_CIDR" > "$manifest_temp"; then
        rm -f -- "$manifest_temp"
        fluxo_message error "ERROR: Could not serialize the installer-managed firewall rules."
        exit 1
    fi
    if ! atomic_install_root "$manifest_temp" /var/lib/fluxo/installer-firewall-rules.json 0600; then
        rm -f -- "$manifest_temp"
        fluxo_message error "ERROR: Could not persist the installer-managed firewall rule manifest."
        exit 1
    fi
    rm -f -- "$manifest_temp"
}

write_installer_firewall_manifest

installer_report_context packages database_install
# Optional component choices were collected before the host was modified.
if [ "$INSTALL_MYSQL" = true ]; then
    installer_report_context packages mariadb_install
    echo "Installing MariaDB (MySQL)..."
    installer_apt install -y mariadb-server
    echo "MariaDB installed. Fluxo will create and securely store its administrator credentials on first start."
    echo ""
fi

if [ "$INSTALL_POSTGRES" = true ]; then
    installer_report_context packages postgres_install
    echo "Installing PostgreSQL..."
    installer_apt install -y postgresql
    echo "PostgreSQL installed. Fluxo will create and securely store its administrator credentials on first start."
    echo ""
fi

installer_report_context packages redis_install
# 0.6.5 Redis
if [ "$INSTALL_REDIS" = true ]; then
    echo "Installing Redis..."
    installer_apt install -y redis-server
    echo "Redis installed."
    echo ""
fi

installer_report_context security host_configuration
# 0.7. Provision Fluxo System User
echo "Creating fluxo system user..."
if ! id -u fluxo >/dev/null 2>&1; then
    installer_report_run sudo useradd fluxo -m -s /bin/bash -G www-data
    installer_report_run sudo install -d -m 0700 -o root -g root /var/lib/fluxo
    printf '%s\n' 'Managed by the Fluxo installer.' | sudo tee /var/lib/fluxo/.managed-system-user >/dev/null
    sudo chmod 0600 /var/lib/fluxo/.managed-system-user
fi
installer_report_run sudo usermod -aG www-data fluxo
sudo chmod 755 /home/fluxo
sudo chown fluxo:fluxo /home/fluxo
sudo -u fluxo -- mkdir -p -- /home/fluxo/.ssh
sudo -u fluxo -- chmod 700 -- /home/fluxo/.ssh
sudo -u fluxo -- touch -- /home/fluxo/.ssh/authorized_keys
sudo -u fluxo -- chmod 600 -- /home/fluxo/.ssh/authorized_keys
installer_report_run sudo install -d -m 0700 -o root -g root /var/lib/fluxo
printf '%s\n' 'Managed by the Fluxo installer.' | sudo tee /var/lib/fluxo/.managed-system-user >/dev/null
sudo chmod 0600 /var/lib/fluxo/.managed-system-user

prepare_upgrade_config_snapshot

# 0.8. Configure Sudoers Rules for Fluxo User
echo "Configuring fluxo sudoers rules..."
installer_report_run sudo usermod -aG sudo fluxo
# sudo group membership is intentional — matches Forge/Coolify convention.
# Automated deployments may reload only explicitly supported PHP-FPM units.
# Interactive sudo use still requires the generated fluxo password.
SUDOERS_CANDIDATE="$(mktemp)"
SUDOERS_BACKUP="$(mktemp)"
SUDOERS_EXISTED=false
cat > "$SUDOERS_CANDIDATE" <<'EOF'
Cmnd_Alias FLUXO_PHP_RELOAD = /usr/bin/systemctl reload php7.4-fpm, /usr/bin/systemctl reload php8.0-fpm, /usr/bin/systemctl reload php8.1-fpm, /usr/bin/systemctl reload php8.2-fpm, /usr/bin/systemctl reload php8.3-fpm, /usr/bin/systemctl reload php8.4-fpm, /usr/bin/systemctl reload php8.5-fpm, /bin/systemctl reload php7.4-fpm, /bin/systemctl reload php8.0-fpm, /bin/systemctl reload php8.1-fpm, /bin/systemctl reload php8.2-fpm, /bin/systemctl reload php8.3-fpm, /bin/systemctl reload php8.4-fpm, /bin/systemctl reload php8.5-fpm
fluxo ALL=(root) NOPASSWD: FLUXO_PHP_RELOAD
EOF
chmod 0440 "$SUDOERS_CANDIDATE"
installer_report_run sudo visudo -cf "$SUDOERS_CANDIDATE" >/dev/null
if [ -f /etc/sudoers.d/fluxo ]; then
    sudo cp -- /etc/sudoers.d/fluxo "$SUDOERS_BACKUP"
    SUDOERS_EXISTED=true
fi
if ! atomic_install_root "$SUDOERS_CANDIDATE" /etc/sudoers.d/fluxo 0440; then
    fluxo_message error "ERROR: Could not install Fluxo's sudoers policy. The previous policy is unchanged."
    rm -f -- "$SUDOERS_CANDIDATE" "$SUDOERS_BACKUP"
    exit 1
fi
if ! sudo visudo -cf /etc/sudoers >/dev/null; then
    fluxo_message error "ERROR: The complete sudoers policy rejected Fluxo's rules; restoring the previous file."
    if [ "$SUDOERS_EXISTED" = true ]; then
        atomic_install_root "$SUDOERS_BACKUP" /etc/sudoers.d/fluxo 0440
    else
        sudo rm -f /etc/sudoers.d/fluxo
    fi
    rm -f -- "$SUDOERS_CANDIDATE" "$SUDOERS_BACKUP"
    exit 1
fi
rm -f -- "$SUDOERS_CANDIDATE" "$SUDOERS_BACKUP"
echo "Fluxo sudo access configured. The daemon will generate its password on first start."

# 0.9. Optionally disable SSH password authentication.
configure_ssh_hardening() {
    local target candidate validation_config backup effective had_previous=false
    target="/etc/ssh/sshd_config.d/00-fluxo-hardening.conf"
    if [ "$HARDEN_SSH" != true ]; then
        if [ -f "$target" ]; then
            echo "Preserving the existing Fluxo SSH hardening configuration (--no-harden-ssh)."
        else
            echo "SSH configuration was not changed. Re-run with --harden-ssh after verifying root key access."
        fi
        return
    fi

    echo "Validating SSH hardening before activation..."
    candidate="$(mktemp)"
    validation_config="$(mktemp)"
    backup="$(mktemp)"
    cat > "$candidate" <<'EOF'
# Managed by the Fluxo installer. This sorts before cloud-init SSH settings.
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin prohibit-password
EOF
    {
        printf 'Include %s\n' "$candidate"
        printf 'Include /etc/ssh/sshd_config\n'
    } > "$validation_config"

    if ! sudo sshd -t -f "$validation_config"; then
        rm -f -- "$candidate" "$validation_config" "$backup"
        fluxo_message error "ERROR: The staged SSH configuration is invalid. No SSH settings were changed."
        exit 1
    fi
    effective="$(sudo sshd -T -f "$validation_config" -C user=root,host=localhost,addr=127.0.0.1)"
    if ! printf '%s\n' "$effective" | grep -qx 'passwordauthentication no' ||
       ! printf '%s\n' "$effective" | grep -qx 'kbdinteractiveauthentication no' ||
       ! printf '%s\n' "$effective" | grep -qx 'pubkeyauthentication yes' ||
       ! printf '%s\n' "$effective" | grep -Eq '^permitrootlogin (prohibit-password|without-password)$'; then
        rm -f -- "$candidate" "$validation_config" "$backup"
        fluxo_message error "ERROR: The staged effective SSH policy would not provide the required key-only root access."
        exit 1
    fi

    sudo mkdir -p /etc/ssh/sshd_config.d
    if [ -f "$target" ]; then
        sudo cp -- "$target" "$backup"
        had_previous=true
    fi
    if ! atomic_install_root "$candidate" "$target" 0644; then
        rm -f -- "$candidate" "$validation_config" "$backup"
        fluxo_message error "ERROR: Could not install the staged SSH policy. The previous configuration is unchanged."
        exit 1
    fi
    effective="$(sudo sshd -T -C user=root,host=localhost,addr=127.0.0.1 2>/dev/null || true)"
    if ! sudo sshd -t ||
       ! printf '%s\n' "$effective" | grep -qx 'passwordauthentication no' ||
       ! printf '%s\n' "$effective" | grep -qx 'kbdinteractiveauthentication no' ||
       ! printf '%s\n' "$effective" | grep -qx 'pubkeyauthentication yes' ||
       ! printf '%s\n' "$effective" | grep -Eq '^permitrootlogin (prohibit-password|without-password)$'; then
        fluxo_message error "ERROR: SSH rejected the installed policy; restoring the previous configuration."
        if [ "$had_previous" = true ]; then
            atomic_install_root "$backup" "$target" 0644
        else
            sudo rm -f "$target"
        fi
        rm -f -- "$candidate" "$validation_config" "$backup"
        exit 1
    fi
    if ! sudo systemctl reload ssh 2>/dev/null && ! sudo systemctl reload sshd 2>/dev/null; then
        fluxo_message error "ERROR: SSH could not reload; restoring the previous configuration."
        if [ "$had_previous" = true ]; then
            atomic_install_root "$backup" "$target" 0644
        else
            sudo rm -f "$target"
        fi
        sudo systemctl reload ssh 2>/dev/null || sudo systemctl reload sshd 2>/dev/null || true
        rm -f -- "$candidate" "$validation_config" "$backup"
        exit 1
    fi
    rm -f -- "$candidate" "$validation_config" "$backup"
    echo "SSH password authentication disabled after staged validation."
}

installer_report_context security ssh_setup
configure_ssh_hardening

# 1. Install Binary
installer_report_context binary binary_install
echo "Installing binary to /usr/local/bin..."

capture_active_managed_node_daemons() {
    local count
    if [ "$EXISTING_INSTALL" != true ] || [ "$INSTALL_NODE" != true ]; then
        return
    fi
    NODE_DAEMON_SNAPSHOT="$UPGRADE_BACKUP_DIR/node-daemons.tsv"
    if ! sudo python3 - /var/lib/fluxo/fluxo.db "$NODE_DAEMON_SNAPSHOT" <<'PY'
import os
import socket
import sqlite3
import subprocess
import sys
import time

database_path, snapshot_path = sys.argv[1:]
connection = sqlite3.connect(f"file:{database_path}?mode=ro", uri=True, timeout=5)
site_columns = {row[1] for row in connection.execute("PRAGMA table_info(sites)")}
daemon_columns = {row[1] for row in connection.execute("PRAGMA table_info(daemons)")}
required_sites = {"id", "domain", "app_port", "app_type"}
required_daemons = {"id", "site_id", "name", "command"}
rows = []
node_daemon_count = 0
if "name" in daemon_columns:
    node_daemon_count = connection.execute(
        "SELECT COUNT(*) FROM daemons WHERE name = 'Node.js'"
    ).fetchone()[0]
if node_daemon_count and not (
    required_sites.issubset(site_columns) and required_daemons.issubset(daemon_columns)
):
    print(
        "ERROR: The existing database contains Node.js daemons but lacks the metadata required for a safe runtime upgrade.",
        file=sys.stderr,
    )
    raise SystemExit(1)
if node_daemon_count:
    rows = connection.execute("""
        SELECT d.id,
               COALESCE(NULLIF(s.domain, ''), 'site ' || d.site_id),
               s.app_port,
               COALESCE(d.command, ''),
               COALESCE(s.app_type, '')
        FROM daemons d
        LEFT JOIN sites s ON s.id = d.site_id
        WHERE d.name = 'Node.js'
        ORDER BY d.id
    """).fetchall()
connection.close()

def service_properties(service):
    result = subprocess.run(
        ["systemctl", "show", service, "--property=ActiveState", "--property=MainPID"],
        capture_output=True,
        text=True,
        check=False,
    )
    if result.returncode != 0:
        print(
            f"ERROR: Unable to inspect {service}: {result.stderr.strip()}",
            file=sys.stderr,
        )
        raise SystemExit(1)
    properties = {}
    for line in result.stdout.splitlines():
        key, separator, value = line.partition("=")
        if separator:
            properties[key] = value
    return properties.get("ActiveState", ""), properties.get("MainPID", "")

with open(snapshot_path, "x", encoding="utf-8") as snapshot:
    os.chmod(snapshot_path, 0o600)
    unhealthy = []
    active_daemons = []
    for daemon_id, domain, app_port, command, app_type in rows:
        if not isinstance(daemon_id, int) or daemon_id <= 0:
            print("ERROR: A Node.js daemon has an invalid database identifier.", file=sys.stderr)
            raise SystemExit(1)
        lowered_command = command.lower()
        if any(manager in lowered_command for manager in ("pm2", "forever", "nodemon")):
            continue
        service = f"fluxo-daemon-{daemon_id}.service"
        active_state, main_pid = service_properties(service)
        safe_domain = str(domain).replace("\t", " ").replace("\n", " ").replace("\r", " ")
        if active_state not in {"active", "inactive", "failed"}:
            unhealthy.append(f"{safe_domain} ({service}, state {active_state})")
            continue
        if active_state == "active":
            if str(app_type).lower() != "node":
                unhealthy.append(f"{safe_domain} ({service}, invalid site metadata)")
                continue
            port_value = str(app_port).strip()
            if not port_value.isascii() or not port_value.isdigit():
                unhealthy.append(f"{safe_domain} ({service}, invalid app port)")
                continue
            app_port = int(port_value)
            if app_port < 1 or app_port > 65535:
                unhealthy.append(f"{safe_domain} ({service}, invalid app port {app_port})")
                continue
            if not main_pid.isascii() or not main_pid.isdigit() or int(main_pid) <= 0:
                unhealthy.append(f"{safe_domain} ({service}, invalid main process)")
                continue
            active_daemons.append((daemon_id, safe_domain, app_port, service, main_pid))

    if active_daemons:
        time.sleep(2)
    for daemon_id, safe_domain, app_port, service, original_pid in active_daemons:
        active_state, main_pid = service_properties(service)
        if active_state != "active" or main_pid != original_pid:
            unhealthy.append(f"{safe_domain} ({service}, process did not remain stable)")
            continue
        try:
            with socket.create_connection(("127.0.0.1", app_port), timeout=1):
                pass
        except OSError:
            unhealthy.append(f"{safe_domain} ({service}, port {app_port})")
            continue
        snapshot.write(f"{daemon_id}\t{safe_domain}\t{app_port}\n")
    if unhealthy:
        print("ERROR: Active Fluxo-managed Node.js applications were unhealthy before the upgrade:", file=sys.stderr)
        for application in unhealthy:
            print(f"  {application}", file=sys.stderr)
        print("Repair or stop these applications before upgrading the Node.js toolchain.", file=sys.stderr)
        raise SystemExit(1)
PY
    then
        fluxo_message error "ERROR: Unable to record active Fluxo-managed Node.js applications."
        return 1
    fi
    count="$(sudo awk 'NF { count++ } END { print count + 0 }' "$NODE_DAEMON_SNAPSHOT")"
    if [ "$count" -gt 0 ]; then
        echo "Recorded ${count} active Fluxo-managed Node.js application(s) for post-upgrade verification."
    else
        echo "No active Fluxo-managed Node.js applications require post-upgrade verification."
    fi
}

# Preserve the independent Scheduler journal/helper across panel rollback. Its
# invocation tombstones and boot provenance are monotonic safety evidence.
check_scheduler_candidate_compatibility() {
    local required=2
    if sudo test -e /var/lib/fluxo/execution-readers.json; then
        required="$(sudo /usr/bin/python3 -c 'import json; print(json.load(open("/var/lib/fluxo/execution-readers.json"))["scheduler_support"])')" || return 1
        if ! [[ "$required" =~ ^[234567]$ ]] || ! [[ "$1" =~ ^[234567]$ ]] || [ "$1" -lt "$required" ]; then
            fluxo_message error "ERROR: Installed execution authority requires its actual Scheduler reader minimum." >&2
            return 1
        fi
    fi
    { [ "$1" = 3 ] || [ "$1" = 4 ] || [ "$1" = 5 ] || [ "$1" = 6 ] || [ "$1" = 7 ]; } && return 0
    sudo /usr/bin/python3 - <<'PY_SCHEDULER_COMPAT'
import os, sys
for name in ("backend-proofs.initializing", "backend-proofs.json", "backend-proofs.initialized"):
    path = "/var/lib/fluxo-scheduler/" + name
    try:
        os.lstat(path)
    except FileNotFoundError:
        continue
    except OSError as error:
        sys.exit("ERROR: Unable to inspect Scheduler backend evidence: " + str(error))
    sys.exit("ERROR: Scheduler backend evidence requires a newer compatible Fluxo release.")
PY_SCHEDULER_COMPAT
}

begin_scheduler_installer_lease() {
    installer_report_context execution scheduler_lease
    local output deadline support announce_at announced=false
    support="$(sudo "$CANDIDATE_BINARY" --scheduler-support 2>/dev/null || true)"
    check_scheduler_candidate_compatibility "$support" || return 1
    if [ "$support" != 2 ] && [ "$support" != 3 ] && [ "$support" != 4 ] && [ "$support" != 5 ] && [ "$support" != 6 ] && [ "$support" != 7 ]; then
        if sudo test -e /var/lib/fluxo-scheduler.initialized; then
            fluxo_message error "ERROR: This binary cannot maintain the installed Scheduler journal. Use a compatible Fluxo release."
            return 1
        fi
        return 0
    fi
    SCHEDULER_LEASE_BINARY="$(sudo mktemp /usr/local/bin/.fluxo-installer-lease.XXXXXX)"
    sudo install -m 0755 -o root -g root "$CANDIDATE_BINARY" "$SCHEDULER_LEASE_BINARY"
    SCHEDULER_LEASE_DIR="$(mktemp -d)"
    # The background shell may not have opened its redirections before the
    # parent's first poll. Create private channels synchronously first.
    (
        umask 077
        : >"$SCHEDULER_LEASE_DIR/output"
        : >"$SCHEDULER_LEASE_DIR/error"
    )
    sudo env "${INSTALLER_REPORT_ENV[@]}" FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo "$SCHEDULER_LEASE_BINARY" scheduler-installer-lease "$$" >"$SCHEDULER_LEASE_DIR/output" 2>"$SCHEDULER_LEASE_DIR/error" &
    SCHEDULER_LEASE_PID=$!
    # Ownership and launch retries share 90s. Base drainage uses the remaining
    # admission budget, with a fresh 10s minimum, within 100s readiness.
    deadline=$((SECONDS + 120))
    announce_at=$((SECONDS + 2))
    while [ "$SECONDS" -lt "$deadline" ]; do
        output="$(cat "$SCHEDULER_LEASE_DIR/output")"
        if [[ "$output" =~ ^READY\ ([0-9a-f-]{36})$ ]]; then
            SCHEDULER_LEASE_ID="${BASH_REMATCH[1]}"
            cat "$SCHEDULER_LEASE_DIR/error" >&2
            # READY has committed the upgrade marker, so the running panel's
            # migration worker cannot establish new evidence after this check.
            if ! check_scheduler_candidate_compatibility "$support"; then
                end_scheduler_installer_lease || echo "ERROR: Upgrade lease cleanup needs attention." >&2
                return 1
            fi
            return 0
        fi
        if ! kill -0 "$SCHEDULER_LEASE_PID" 2>/dev/null; then
            cat "$SCHEDULER_LEASE_DIR/error" >&2
            installer_report_helper_failure "" scheduler_admission
            fluxo_message error "ERROR: Could not prepare scheduled jobs for the upgrade. Your installed Fluxo version is still in place."
            return 1
        fi
        if [ "$announced" = false ] && [ "$SECONDS" -ge "$announce_at" ]; then
            echo "Waiting for Fluxo maintenance to finish before the upgrade (lock wait: up to 90 seconds)..."
            announced=true
        fi
        sleep 0.1
    done
    INSTALLER_RETRY_ADVICE=true
    installer_report_failure scheduler_wait
    fluxo_message error "ERROR: Timed out preparing scheduled jobs for the upgrade. Your installed Fluxo version is still in place."
    return 1
}
end_scheduler_installer_lease() {
    local result=0 output attempt running deadline
    # A late READY must not turn timeout cleanup into a parent/helper deadlock.
    if [ -z "$SCHEDULER_LEASE_ID" ] && [ -n "$SCHEDULER_LEASE_DIR" ]; then
        output="$(cat "$SCHEDULER_LEASE_DIR/output" 2>/dev/null || true)"
        if [[ "$output" =~ ^READY\ ([0-9a-f-]{36})$ ]]; then
            SCHEDULER_LEASE_ID="${BASH_REMATCH[1]}"
        fi
    fi
    if [ -n "$SCHEDULER_LEASE_ID" ]; then
        sudo "$SCHEDULER_LEASE_BINARY" scheduler-installer-release "$SCHEDULER_LEASE_ID" || result=1
    fi
    if [ -n "$SCHEDULER_LEASE_PID" ]; then
        deadline=$((SECONDS + 5))
        for attempt in {1..50}; do
            running=false
            while IFS= read -r pid; do
                [ "$pid" != "$SCHEDULER_LEASE_PID" ] || running=true
            done < <(jobs -pr)
            [ "$running" = true ] || break
            [ "$SECONDS" -lt "$deadline" ] || break
            sleep 0.1
        done
        if [ "$running" = true ]; then
            INSTALLER_RETRY_ADVICE=true
            fluxo_message error "ERROR: Installer helper did not exit; its durable lease is retained. Retry the installer."
            # Do not wait for a helper which is itself waiting for parent exit.
            # It observes this installer's exit; initialization has a deadline.
            result=1
        else
            wait "$SCHEDULER_LEASE_PID" || result=1
        fi
    fi
    [ -z "$SCHEDULER_LEASE_DIR" ] || rm -rf -- "$SCHEDULER_LEASE_DIR"
    SCHEDULER_LEASE_ID=""
    SCHEDULER_LEASE_PID=""
    return "$result"
}

verify_scheduler_installer_admission() {
    if [ -n "$SCHEDULER_LEASE_ID" ]; then
        if [ "$(sudo "$SCHEDULER_LEASE_BINARY" --installer-scheduler-support 2>/dev/null || true)" = 1 ]; then
            installer_report_run sudo env "${INSTALLER_REPORT_ENV[@]}" FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo "$SCHEDULER_LEASE_BINARY" scheduler-installer-verify-upgrade "$SCHEDULER_LEASE_ID"
        else
            installer_report_run sudo env "${INSTALLER_REPORT_ENV[@]}" FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo "$SCHEDULER_LEASE_BINARY" scheduler-installer-verify
        fi
    fi
}

prepare_upgrade_snapshot() {
    local timestamp suffix cron_file cron_files tool_path tool_name
    if [ "$EXISTING_INSTALL" != true ]; then
        return
    fi

    timestamp="$(date -u +%Y%m%dT%H%M%SZ)-$$"
    UPGRADE_BACKUP_DIR="/var/lib/fluxo/upgrades/$timestamp"
    echo "Creating a pre-upgrade rollback snapshot at $UPGRADE_BACKUP_DIR..."
    sudo install -d -m 0700 -o root -g root "$UPGRADE_BACKUP_DIR"
    if [ -x /usr/local/bin/fluxo ]; then
        sudo touch "$UPGRADE_BACKUP_DIR/binary-present"
        sudo cp --preserve=mode,ownership,timestamps -- /usr/local/bin/fluxo "$UPGRADE_BACKUP_DIR/fluxo"
    else
        sudo touch "$UPGRADE_BACKUP_DIR/binary-absent"
    fi
    if [ -f /etc/systemd/system/fluxo.service ]; then
        sudo cp --preserve=mode,ownership,timestamps -- /etc/systemd/system/fluxo.service "$UPGRADE_BACKUP_DIR/fluxo.service"
    fi
    if sudo systemctl is-active --quiet fluxo; then
        UPGRADE_WAS_ACTIVE=true
    fi
    if sudo systemctl is-enabled --quiet fluxo; then
        UPGRADE_WAS_ENABLED=true
    fi
    begin_scheduler_installer_lease
    installer_report_context binary upgrade_snapshot
    UPGRADE_SERVICE_STOPPED=true
    sudo systemctl stop fluxo
    installer_report_context execution scheduler_setup
    verify_scheduler_installer_admission
    installer_report_context binary upgrade_snapshot
    if ! ensure_dashboard_ports_free; then
        return 1
    fi
    installer_report_context runtime managed_daemons
    if ! capture_active_managed_node_daemons; then
        return 1
    fi

    installer_report_context binary upgrade_snapshot
    for tool_name in composer wp; do
        tool_path="/usr/local/bin/$tool_name"
        if sudo test -L "$tool_path"; then
            fluxo_message error "ERROR: Refusing to snapshot symlinked managed tool $tool_path."
            return 1
        elif sudo test -f "$tool_path"; then
            sudo touch "$UPGRADE_BACKUP_DIR/${tool_name}-present"
            if [ "$tool_name" = composer ]; then
                sudo /usr/bin/flock -w 120 /run/lock/fluxo-composer.lock \
                    cp --preserve=mode,ownership,timestamps -- "$tool_path" "$UPGRADE_BACKUP_DIR/$tool_name"
            else
                sudo cp --preserve=mode,ownership,timestamps -- "$tool_path" "$UPGRADE_BACKUP_DIR/$tool_name"
            fi
        else
            sudo touch "$UPGRADE_BACKUP_DIR/${tool_name}-absent"
        fi
    done
    sudo install -d -m 0700 -o root -g root "$UPGRADE_BACKUP_DIR/cron.d"
    if ! cron_files="$(sudo find /etc/cron.d -maxdepth 1 -type f -regextype posix-extended \
        -regex '.*/fluxo-cron-[0-9]+' -print)"; then
        fluxo_message error "ERROR: Could not enumerate Fluxo cron files for the upgrade snapshot."
        return 1
    fi
    if [ -n "$cron_files" ]; then
        while IFS= read -r cron_file; do
            sudo cp --preserve=mode,ownership,timestamps -- "$cron_file" "$UPGRADE_BACKUP_DIR/cron.d/"
        done <<< "$cron_files"
    fi
    sudo touch "$UPGRADE_BACKUP_DIR/cron-files-snapshotted"

    if sudo test -f /var/lib/fluxo/fluxo.db; then
        sudo touch "$UPGRADE_BACKUP_DIR/database-present"
        for suffix in '' '-wal' '-shm'; do
            if sudo test -f "/var/lib/fluxo/fluxo.db${suffix}"; then
                sudo cp --reflink=auto --preserve=mode,ownership,timestamps -- \
                    "/var/lib/fluxo/fluxo.db${suffix}" "$UPGRADE_BACKUP_DIR/fluxo.db${suffix}"
            fi
        done
    else
        sudo touch "$UPGRADE_BACKUP_DIR/database-absent"
    fi
    if sudo test -f /var/lib/fluxo/base-admission.json; then
        sudo cp --preserve=mode,ownership,timestamps /var/lib/fluxo/base-admission.json "$UPGRADE_BACKUP_DIR/base-admission.json"
    else
        sudo touch "$UPGRADE_BACKUP_DIR/base-admission-absent"
    fi
    UPGRADE_ROLLBACK_ARMED=true
    if [ "$BASE_INSTALL_MODE" = bridge ]; then
        # Repeat admission while the existing installer owns the stopped panel.
        base_install_command accept >/dev/null
    fi
}

check_guarded_cron_rollback_snapshot() {
    # Independent execution journals are deliberately not rolled back. Never
    # restore a stale nonce/helper trigger alongside that newer authority.
    if ! { sudo test -e /var/lib/fluxo-scheduler || sudo test -L /var/lib/fluxo-scheduler ||
           sudo test -e /var/lib/fluxo-scheduler.initialized || sudo test -L /var/lib/fluxo-scheduler.initialized ||
           sudo test -e /var/lib/fluxo-system-tasks || sudo test -L /var/lib/fluxo-system-tasks ||
           sudo test -e /var/lib/fluxo-system-tasks.initialized || sudo test -L /var/lib/fluxo-system-tasks.initialized ||
           sudo test -e /var/lib/fluxo-system-tasks.lock || sudo test -L /var/lib/fluxo-system-tasks.lock ||
           sudo test -e /var/lib/fluxo/execution-readers.json || sudo test -L /var/lib/fluxo/execution-readers.json; }; then
        return 0
    fi
    sudo /usr/bin/python3 - "$UPGRADE_BACKUP_DIR/cron.d" /etc/cron.d <<'PY_GUARDED_CRON_ROLLBACK'
import hashlib, os, re, stat, sys

TRUST_ANCHOR = '/'
PROTECTED_UID = 0
pattern = re.compile(r'fluxo-cron-[0-9]+\Z', re.ASCII)

def identity(s):
    return (s.st_dev, s.st_ino, s.st_uid, s.st_mode, s.st_nlink, s.st_size, s.st_mtime_ns, s.st_ctime_ns)

def protected_directory(path):
    current = path
    while True:
        info = os.lstat(current)
        if not stat.S_ISDIR(info.st_mode) or info.st_uid != PROTECTED_UID or info.st_mode & 0o022:
            raise ValueError('unprotected cron snapshot ancestry')
        if current == TRUST_ANCHOR:
            break
        parent = os.path.dirname(current)
        if parent == current:
            raise ValueError('cron path escapes inspection boundary')
        current = parent

def inventory(directory):
    protected_directory(directory)
    directory_before = os.lstat(directory)
    result = {}
    count = 0
    with os.scandir(directory) as entries:
        for entry in entries:
            count += 1
            if count > 4096:
                raise ValueError('cron inventory exceeds admission limit')
            if not pattern.fullmatch(entry.name):
                continue
            path = os.path.join(directory, entry.name)
            named_before = os.lstat(path)
            if not stat.S_ISREG(named_before.st_mode):
                raise ValueError('managed cron is not a regular file')
            fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC)
            try:
                before = os.fstat(fd)
                if identity(before) != identity(named_before):
                    raise ValueError('managed cron was replaced before opening')
                if not stat.S_ISREG(before.st_mode) or before.st_uid != PROTECTED_UID or before.st_nlink != 1 or before.st_mode & 0o022 or not 0 <= before.st_size <= 1024 * 1024:
                    raise ValueError('unprotected or oversized managed cron')
                content_hash, size = hashlib.sha256(), 0
                while True:
                    chunk = os.read(fd, min(65536, 1024 * 1024 + 1 - size))
                    if not chunk:
                        break
                    content_hash.update(chunk)
                    size += len(chunk)
                    if size > 1024 * 1024:
                        raise ValueError('managed cron exceeds admission limit')
                after, named = os.fstat(fd), os.lstat(path)
                if identity(before) != identity(after) or identity(before) != identity(named) or size != before.st_size:
                    raise ValueError('managed cron changed during inspection')
                result[entry.name] = (size, content_hash.digest())
            finally:
                os.close(fd)
    if identity(directory_before) != identity(os.lstat(directory)):
        raise ValueError('cron inventory changed during inspection')
    return result

try:
    if inventory(sys.argv[1]) != inventory(sys.argv[2]):
        raise ValueError('cron snapshot differs from retained execution authority')
except (OSError, ValueError) as error:
    sys.exit('ERROR: Guarded cron rollback refused: ' + str(error))
PY_GUARDED_CRON_ROLLBACK
}

rollback_upgrade() {
    local suffix staged_binary staged_service db_stage_prefix staged_db cron_file cron_files tool_name tool_path staged_tool
    local restored_version_output restored_version restored_panel_domain restore_failed=false
    # Recovery can retain an operator replacement outside Nginx's include glob.
    # Preserve the compatible candidate and evidence until its recovery finishes.
    if sudo test -e /etc/nginx/conf.d/.fluxo-http-defaults-transaction || sudo test -L /etc/nginx/conf.d/.fluxo-http-defaults-transaction; then
        if [ -z "$SCHEDULER_LEASE_BINARY" ] || ! sudo "$SCHEDULER_LEASE_BINARY" --nginx-http-defaults-recovery-ready >/dev/null; then
            fluxo_message error "ERROR: Nginx HTTP defaults recovery is pending or unsafe. Fluxo remains stopped; retain the candidate and recovery evidence."
            sudo systemctl stop fluxo >/dev/null 2>&1 || true
            return 1
        fi
    fi
    if ! check_guarded_cron_rollback_snapshot; then
        fluxo_message error "ERROR: Restoring cron snapshots could contradict retained execution history. Fluxo remains stopped; retain the candidate and recovery evidence."
        sudo systemctl stop fluxo >/dev/null 2>&1 || true
        return 1
    fi
    local required_support=2 previous_support
    if [ -n "$SCHEDULER_LEASE_BINARY" ]; then
        required_support="$(sudo "$SCHEDULER_LEASE_BINARY" --scheduler-required-support 2>/dev/null || echo unknown)"
        case "$required_support" in 2|3|4|5|6|7) ;; *) required_support=unknown ;; esac
    fi
    previous_support="$(sudo "$UPGRADE_BACKUP_DIR/fluxo" --scheduler-support 2>/dev/null || true)"
    if [ -n "$SCHEDULER_LEASE_BINARY" ] && [ "$(sudo "$SCHEDULER_LEASE_BINARY" --scheduler-compatibility-required 2>/dev/null || echo 1)" != 0 ] &&
       { ! [[ "$required_support" =~ ^[234567]$ ]] || ! [[ "$previous_support" =~ ^[234567]$ ]] || [ "$previous_support" -lt "$required_support" ]; }; then
        fluxo_message error "ERROR: Scheduler coordination has been initialized. Restoring an incompatible panel binary could bypass its maintenance holds."
        echo "Fluxo remains stopped. Retain the compatible candidate or install a compatible release; snapshot: $UPGRADE_BACKUP_DIR"
        sudo systemctl stop fluxo >/dev/null 2>&1 || true
        return 1
    fi
    if sudo test -e /var/lib/fluxo/execution-readers.json; then
        if ! sudo "$UPGRADE_BACKUP_DIR/fluxo" --execution-capabilities >/dev/null 2>&1 ||
           ! sudo env FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo "$UPGRADE_BACKUP_DIR/fluxo" execution-compatibility inspect >/dev/null; then
            fluxo_message error "ERROR: Previous binary cannot satisfy current execution formats and profile contracts. Fluxo remains stopped; preserve candidate and evidence."
            sudo systemctl stop fluxo >/dev/null 2>&1 || true
            return 1
        fi
    fi
    local task_required=1 task_previous
    if { sudo test -e /var/lib/fluxo-system-tasks.initialized || sudo test -e /var/lib/fluxo-system-tasks || sudo test -e /var/lib/fluxo-system-tasks.lock; }; then
        task_required="$(sudo "$SCHEDULER_LEASE_BINARY" --system-task-required-support 2>/dev/null || echo unknown)"
        task_previous="$(sudo "$UPGRADE_BACKUP_DIR/fluxo" --system-task-support 2>/dev/null || true)"
        if ! [[ "$task_previous" =~ ^[123]$ ]] || ! [[ "$task_required" =~ ^[123]$ ]] || [ "$task_previous" -lt "$task_required" ]; then
            fluxo_message error "ERROR: Guarded scheduled jobs require a compatible reader. Fluxo remains stopped; retain the candidate and upgrade snapshot."
            sudo systemctl stop fluxo >/dev/null 2>&1 || true
            return 1
        fi
    fi
    fluxo_message error "ERROR: Upgrade failed. Restoring the previous Fluxo release snapshot..."
    sudo systemctl stop fluxo >/dev/null 2>&1 || true
    if sudo test -f "$UPGRADE_BACKUP_DIR/binary-present" && sudo test -f "$UPGRADE_BACKUP_DIR/fluxo"; then
        staged_binary="/usr/local/bin/.fluxo-rollback.$$"
        if sudo install -m 0755 -o root -g root "$UPGRADE_BACKUP_DIR/fluxo" "$staged_binary" &&
           sudo mv -f "$staged_binary" /usr/local/bin/fluxo; then
            :
        else
            fluxo_message error "ERROR: Could not restore the previous Fluxo binary."
            sudo rm -f -- "$staged_binary"
            restore_failed=true
        fi
    elif sudo test -f "$UPGRADE_BACKUP_DIR/binary-absent"; then
        if ! sudo rm -f -- /usr/local/bin/fluxo; then
            fluxo_message error "ERROR: Could not remove the failed candidate binary."
            restore_failed=true
        fi
    fi
    if sudo test -f "$UPGRADE_BACKUP_DIR/fluxo.service"; then
        staged_service="/etc/systemd/system/.fluxo-rollback.$$.service"
        if sudo install -m 0644 -o root -g root "$UPGRADE_BACKUP_DIR/fluxo.service" "$staged_service" &&
           sudo mv -f "$staged_service" /etc/systemd/system/fluxo.service; then
            :
        else
            fluxo_message error "ERROR: Could not restore the previous Fluxo service definition."
            sudo rm -f -- "$staged_service"
            restore_failed=true
        fi
    fi
    if sudo test -f "$UPGRADE_BACKUP_DIR/base-admission-absent"; then
        if sudo test -e /var/lib/fluxo/base-admission.json; then
            sudo mv /var/lib/fluxo/base-admission.json "$UPGRADE_BACKUP_DIR/failed-base-admission.json" || return 1
        fi
    elif sudo test -f "$UPGRADE_BACKUP_DIR/base-admission.json"; then
        atomic_install_root "$UPGRADE_BACKUP_DIR/base-admission.json" /var/lib/fluxo/base-admission.json 0600 || return 1
    fi

    if sudo test -f "$UPGRADE_BACKUP_DIR/database-present"; then
        db_stage_prefix="/var/lib/fluxo/.fluxo-db-rollback.$$"
        for suffix in '' '-wal' '-shm'; do
            if sudo test -f "$UPGRADE_BACKUP_DIR/fluxo.db${suffix}"; then
                staged_db="${db_stage_prefix}${suffix}"
                if ! sudo cp --preserve=mode,ownership,timestamps -- \
                    "$UPGRADE_BACKUP_DIR/fluxo.db${suffix}" "$staged_db"; then
                    fluxo_message error "ERROR: Could not stage the previous SQLite${suffix:- database} file."
                    restore_failed=true
                fi
            fi
        done
        if [ "$restore_failed" != true ]; then
            for suffix in '' '-wal' '-shm'; do
                if ! sudo rm -f -- "/var/lib/fluxo/fluxo.db${suffix}"; then
                    restore_failed=true
                    break
                fi
                if sudo test -f "$UPGRADE_BACKUP_DIR/fluxo.db${suffix}" &&
                   ! sudo mv -f "${db_stage_prefix}${suffix}" "/var/lib/fluxo/fluxo.db${suffix}"; then
                    restore_failed=true
                    break
                fi
            done
        fi
        sudo rm -f -- "${db_stage_prefix}" "${db_stage_prefix}-wal" "${db_stage_prefix}-shm"
    elif sudo test -f "$UPGRADE_BACKUP_DIR/database-absent"; then
        if ! sudo rm -f -- /var/lib/fluxo/fluxo.db /var/lib/fluxo/fluxo.db-wal /var/lib/fluxo/fluxo.db-shm; then
            fluxo_message error "ERROR: Could not remove the database created by the failed candidate."
            restore_failed=true
        fi
    fi
    for tool_name in composer wp; do
        tool_path="/usr/local/bin/$tool_name"
        if sudo test -f "$UPGRADE_BACKUP_DIR/${tool_name}-present" && sudo test -f "$UPGRADE_BACKUP_DIR/$tool_name"; then
            staged_tool="/usr/local/bin/.${tool_name}-rollback.$$"
            if ! sudo install -m 0755 -o root -g root "$UPGRADE_BACKUP_DIR/$tool_name" "$staged_tool"; then
                fluxo_message error "ERROR: Could not stage the previous $tool_name executable."
                sudo rm -f -- "$staged_tool"
                restore_failed=true
            elif [ "$tool_name" = composer ]; then
                if ! sudo /usr/bin/flock -w 120 /run/lock/fluxo-composer.lock mv -f "$staged_tool" "$tool_path"; then
                    fluxo_message error "ERROR: Could not restore the previous Composer executable."
                    sudo rm -f -- "$staged_tool"
                    restore_failed=true
                fi
            elif ! sudo mv -f "$staged_tool" "$tool_path"; then
                fluxo_message error "ERROR: Could not restore the previous $tool_name executable."
                sudo rm -f -- "$staged_tool"
                restore_failed=true
            fi
        elif sudo test -f "$UPGRADE_BACKUP_DIR/${tool_name}-absent"; then
            if [ "$tool_name" = composer ]; then
                sudo /usr/bin/flock -w 120 /run/lock/fluxo-composer.lock rm -f -- "$tool_path" || restore_failed=true
            else
                sudo rm -f -- "$tool_path" || restore_failed=true
            fi
        fi
    done
    if sudo test -f "$UPGRADE_BACKUP_DIR/cron-files-snapshotted"; then
        if cron_files="$(sudo find /etc/cron.d -maxdepth 1 -type f -regextype posix-extended \
            -regex '.*/fluxo-cron-[0-9]+' -print)"; then
            if [ -n "$cron_files" ]; then
                while IFS= read -r cron_file; do
                    if ! sudo rm -f -- "$cron_file"; then
                        fluxo_message error "ERROR: Could not remove a candidate Fluxo cron file during rollback."
                        restore_failed=true
                    fi
                done <<< "$cron_files"
            fi
        else
            fluxo_message error "ERROR: Could not enumerate candidate Fluxo cron files during rollback."
            restore_failed=true
        fi
        if cron_files="$(sudo find "$UPGRADE_BACKUP_DIR/cron.d" -maxdepth 1 -type f -regextype posix-extended \
            -regex '.*/fluxo-cron-[0-9]+' -print)"; then
            if [ -n "$cron_files" ]; then
                while IFS= read -r cron_file; do
                    if ! sudo install -m 0644 -o root -g root "$cron_file" "/etc/cron.d/$(basename "$cron_file")"; then
                        fluxo_message error "ERROR: Could not restore a previous Fluxo cron file."
                        restore_failed=true
                    fi
                done <<< "$cron_files"
            fi
        else
            fluxo_message error "ERROR: Could not enumerate the previous Fluxo cron snapshot."
            restore_failed=true
        fi
    fi
    if ! sudo systemctl daemon-reload; then
        restore_failed=true
    fi
    if [ "$restore_failed" != true ]; then
        if [ "$UPGRADE_WAS_ENABLED" = true ]; then
            sudo systemctl enable fluxo >/dev/null || restore_failed=true
        else
            sudo systemctl disable fluxo >/dev/null || restore_failed=true
        fi
    fi
    if [ "$UPGRADE_RESTART_ALLOWED" != true ]; then
        restore_failed=true
    fi
    if [ "$restore_failed" != true ] && [ "$UPGRADE_WAS_ACTIVE" = true ]; then
        if ! sudo systemctl start fluxo; then
            restore_failed=true
        else
            restored_version_output="$(sudo /usr/local/bin/fluxo --version 2>/dev/null || true)"
            case "$restored_version_output" in
                "fluxo version "*) restored_version="${restored_version_output#fluxo version }" ;;
                *) restored_version="" ;;
            esac
            if [ -z "$restored_version" ] || ! wait_for_fluxo_dashboard "$restored_version" 60; then
                fluxo_message error "ERROR: The restored Fluxo dashboard did not pass its health and version checks."
                restore_failed=true
            elif ! restored_panel_domain="$(read_active_panel_domain)"; then
                fluxo_message error "ERROR: The restored Fluxo panel domain could not be read."
                restore_failed=true
            elif [ "$restored_panel_domain" != "$PANEL_DOMAIN_EXPECTED" ]; then
                fluxo_message error "ERROR: The restored Fluxo panel-domain setting does not match the pre-upgrade value."
                restore_failed=true
            elif [ "$PANEL_DOMAIN_HEALTH_REQUIRED" = true ] && ! wait_for_fluxo_panel_domain "$restored_panel_domain" "$restored_version" 30; then
                fluxo_message error "ERROR: The restored Fluxo panel domain did not pass its health and version checks."
                restore_failed=true
            fi
        fi
    fi
    UPGRADE_ROLLBACK_ARMED=false
    UPGRADE_SERVICE_STOPPED=false
    if [ "$restore_failed" = true ]; then
        sudo systemctl stop fluxo >/dev/null 2>&1 || true
        fluxo_message error "ERROR: Automatic rollback was incomplete. Fluxo was left stopped to protect its data."
        echo "The complete recovery snapshot remains at $UPGRADE_BACKUP_DIR."
        return 1
    fi
    echo "Previous Fluxo release restored. Snapshot retained at $UPGRADE_BACKUP_DIR."
}

node_toolchain_link_names() {
    printf '%s\n' node npm npx corepack pnpm pnpx yarn yarnpkg bun bunx
}

is_managed_node_link() {
    local path="$1" target
    sudo test -L "$path" || return 1
    target="$(sudo readlink "$path")" || return 1
    case "$target" in
        /opt/fluxo/node|/opt/fluxo/node/*|/opt/fluxo/node-toolchain|/opt/fluxo/node-toolchain/*) return 0 ;;
        *) return 1 ;;
    esac
}

snapshot_node_path() {
    local source="$1" label="$2"
    if sudo test -e "$source" || sudo test -L "$source"; then
        sudo touch "$NODE_ROLLBACK_DIR/$label.present"
        sudo cp -a --reflink=auto -- "$source" "$NODE_ROLLBACK_DIR/$label"
    else
        sudo touch "$NODE_ROLLBACK_DIR/$label.absent"
    fi
}

prepare_node_toolchain_snapshot() {
    local timestamp name path
    if [ "$INSTALL_NODE" != true ]; then
        return
    fi
    timestamp="$(date -u +%Y%m%dT%H%M%SZ)-$$"
    NODE_ROLLBACK_DIR="/var/lib/fluxo/node-rollbacks/$timestamp"
    echo "Creating an independent Node.js toolchain rollback snapshot..."
    if ! sudo install -d -m 0700 -o root -g root "$NODE_ROLLBACK_DIR/links" ||
       ! snapshot_node_path /opt/fluxo/node node ||
       ! snapshot_node_path /opt/fluxo/node-toolchain node-toolchain ||
       ! snapshot_node_path /var/lib/fluxo/node-toolchain.json node-toolchain.json ||
       ! snapshot_node_path /home/fluxo/.cache/node/corepack corepack-home; then
        sudo rm -rf -- "$NODE_ROLLBACK_DIR"
        NODE_ROLLBACK_DIR=""
        fluxo_message error "ERROR: Could not create the Node.js toolchain rollback snapshot."
        return 1
    fi
    while IFS= read -r name; do
        path="/usr/local/bin/$name"
        if sudo test -e "$path" || sudo test -L "$path"; then
            if ! sudo touch "$NODE_ROLLBACK_DIR/links/$name.present" ||
               ! sudo cp -a -- "$path" "$NODE_ROLLBACK_DIR/links/$name"; then
                sudo rm -rf -- "$NODE_ROLLBACK_DIR"
                NODE_ROLLBACK_DIR=""
                fluxo_message error "ERROR: Could not snapshot Node.js command link $path."
                return 1
            fi
        else
            if ! sudo touch "$NODE_ROLLBACK_DIR/links/$name.absent"; then
                sudo rm -rf -- "$NODE_ROLLBACK_DIR"
                NODE_ROLLBACK_DIR=""
                fluxo_message error "ERROR: Could not record absent Node.js command link $path."
                return 1
            fi
        fi
    done < <(node_toolchain_link_names)
    NODE_ROLLBACK_ARMED=true
}

restore_node_path() {
    local target="$1" label="$2" parent staged
    if sudo test -f "$NODE_ROLLBACK_DIR/$label.present"; then
        parent="$(dirname "$target")"
        staged="$parent/.fluxo-node-rollback-${label}.$$"
        sudo mkdir -p "$parent" || return 1
        sudo rm -rf -- "$staged"
        if ! sudo cp -a --reflink=auto -- "$NODE_ROLLBACK_DIR/$label" "$staged"; then
            sudo rm -rf -- "$staged"
            return 1
        fi
        if ! sudo rm -rf -- "$target" || ! sudo mv -- "$staged" "$target"; then
            return 1
        fi
        # An implicit return inside EXIT cleanup inherits the failed install's
        # status, even when the restore itself succeeded.
        return 0
    fi
    sudo rm -rf -- "$target"
}

rollback_node_toolchain() {
    local name path restore_failed=false
    if [ "$NODE_ROLLBACK_ARMED" != true ]; then
        return 0
    fi
    echo "Restoring the previous Fluxo-managed Node.js toolchain..."
    if ! restore_node_path /opt/fluxo/node node; then
        fluxo_message error "ERROR: Could not restore /opt/fluxo/node from the Node.js snapshot."
        restore_failed=true
    fi
    if ! restore_node_path /opt/fluxo/node-toolchain node-toolchain; then
        fluxo_message error "ERROR: Could not restore /opt/fluxo/node-toolchain from the Node.js snapshot."
        restore_failed=true
    fi
    if ! restore_node_path /var/lib/fluxo/node-toolchain.json node-toolchain.json; then
        fluxo_message error "ERROR: Could not restore /var/lib/fluxo/node-toolchain.json from the Node.js snapshot."
        restore_failed=true
    fi
    if ! restore_node_path /home/fluxo/.cache/node/corepack corepack-home; then
        fluxo_message error "ERROR: Could not restore /home/fluxo/.cache/node/corepack from the Node.js snapshot."
        restore_failed=true
    fi

    while IFS= read -r name; do
        path="/usr/local/bin/$name"
        if sudo test -f "$NODE_ROLLBACK_DIR/links/$name.present"; then
            if is_managed_node_link "$path" || { ! sudo test -e "$path" && ! sudo test -L "$path"; }; then
                if ! sudo rm -f -- "$path"; then
                    fluxo_message error "ERROR: Could not remove the candidate Node.js command $path during rollback."
                    restore_failed=true
                elif ! sudo cp -a -- "$NODE_ROLLBACK_DIR/links/$name" "$path"; then
                    fluxo_message error "ERROR: Could not restore the Node.js command $path from the snapshot."
                    restore_failed=true
                fi
            elif is_managed_node_link "$NODE_ROLLBACK_DIR/links/$name"; then
                fluxo_message error "ERROR: Refusing to overwrite externally replaced command $path during Node.js rollback."
                restore_failed=true
            fi
        elif is_managed_node_link "$path"; then
            if ! sudo rm -f -- "$path"; then
                fluxo_message error "ERROR: Could not remove the candidate Node.js command $path during rollback."
                restore_failed=true
            fi
        fi
    done < <(node_toolchain_link_names)

    if [ "$restore_failed" = true ]; then
        fluxo_message error "ERROR: Node.js toolchain rollback was incomplete. Snapshot retained at $NODE_ROLLBACK_DIR."
        return 1
    fi
    NODE_ROLLBACK_ARMED=false
    sudo rm -rf -- "$NODE_ROLLBACK_DIR"
    NODE_ROLLBACK_DIR=""
    echo "Previous Fluxo-managed Node.js toolchain restored."
}

read_recorded_node_daemons() {
    if [ -z "$NODE_DAEMON_SNAPSHOT" ] || ! sudo test -f "$NODE_DAEMON_SNAPSHOT"; then
        return 0
    fi
    sudo cat "$NODE_DAEMON_SNAPSHOT"
}

wait_for_managed_node_daemon() {
    local daemon_id="$1" domain="$2" app_port="$3"
    local service="fluxo-daemon-${daemon_id}.service"
    local attempt properties active_state sub_state main_pid stable_pid="" stable_checks=0
    for attempt in $(seq 1 120); do
        properties="$(sudo systemctl show "$service" --property=ActiveState --property=SubState --property=MainPID 2>/dev/null || true)"
        active_state="$(printf '%s\n' "$properties" | awk -F= '$1 == "ActiveState" { print $2 }')"
        sub_state="$(printf '%s\n' "$properties" | awk -F= '$1 == "SubState" { print $2 }')"
        main_pid="$(printf '%s\n' "$properties" | awk -F= '$1 == "MainPID" { print $2 }')"
        if [ "$active_state" = "active" ] && [ "$sub_state" = "running" ] &&
           [[ "$main_pid" =~ ^[1-9][0-9]*$ ]]; then
            if [ "$main_pid" = "$stable_pid" ]; then
                stable_checks=$((stable_checks + 1))
            else
                stable_pid="$main_pid"
                stable_checks=1
            fi
            if [ "$stable_checks" -ge 4 ] && python3 - "$app_port" <<'PY' >/dev/null 2>&1
import socket
import sys

with socket.create_connection(("127.0.0.1", int(sys.argv[1])), timeout=1):
    pass
PY
            then
                return 0
            fi
        else
            stable_pid=""
            stable_checks=0
        fi
        sleep 0.5
    done
    fluxo_message error "ERROR: ${domain} did not become stable and accept connections on 127.0.0.1:${app_port}."
    sudo systemctl status "$service" --no-pager --lines=20 || true
    return 1
}

stop_recorded_managed_node_daemons() {
    local entries daemon_id domain app_port failed=false
    if ! entries="$(read_recorded_node_daemons)"; then
        fluxo_message error "ERROR: Unable to read the managed Node.js application snapshot."
        return 1
    fi
    [ -n "$entries" ] || return 0
    while IFS=$'\t' read -r daemon_id domain app_port; do
        [ -n "$daemon_id" ] || continue
        if ! sudo systemctl stop "fluxo-daemon-${daemon_id}.service"; then
            fluxo_message error "ERROR: Could not stop ${domain} before restoring its previous Node.js runtime."
            failed=true
        fi
    done <<< "$entries"
    [ "$failed" = false ]
}

restart_and_verify_managed_node_daemons() {
    local entries daemon_id domain app_port
    if ! entries="$(read_recorded_node_daemons)"; then
        fluxo_message error "ERROR: Unable to read the managed Node.js application snapshot."
        return 1
    fi
    [ -n "$entries" ] || return 0
    echo "Restarting and verifying previously active Fluxo-managed Node.js applications..."
    while IFS=$'\t' read -r daemon_id domain app_port; do
        [ -n "$daemon_id" ] || continue
        echo "  Restarting ${domain} on port ${app_port}..."
        if ! installer_report_run sudo systemctl restart "fluxo-daemon-${daemon_id}.service"; then
            fluxo_message error "ERROR: Could not restart ${domain}."
            return 1
        fi
        if ! wait_for_managed_node_daemon "$daemon_id" "$domain" "$app_port"; then
            return 1
        fi
        echo "  ${domain} is healthy."
    done <<< "$entries"
}

restore_recorded_managed_node_daemons() {
    local entries daemon_id domain app_port failed=false
    if ! entries="$(read_recorded_node_daemons)"; then
        return 1
    fi
    [ -n "$entries" ] || return 0
    echo "Restarting previously active Node.js applications with the restored toolchain..."
    while IFS=$'\t' read -r daemon_id domain app_port; do
        [ -n "$daemon_id" ] || continue
        if ! sudo systemctl restart "fluxo-daemon-${daemon_id}.service" ||
           ! wait_for_managed_node_daemon "$daemon_id" "$domain" "$app_port"; then
            failed=true
            continue
        fi
        echo "  ${domain} was restored successfully."
    done <<< "$entries"
    [ "$failed" = false ]
}

commit_node_toolchain_snapshot() {
    if [ "$NODE_ROLLBACK_ARMED" != true ]; then
        return
    fi
    NODE_ROLLBACK_ARMED=false
    if ! sudo rm -rf -- "$NODE_ROLLBACK_DIR"; then
        fluxo_message warning "WARNING: The successful Node.js rollback snapshot could not be removed: $NODE_ROLLBACK_DIR"
    fi
    NODE_ROLLBACK_DIR=""
}

prune_upgrade_snapshots() {
    local root=/var/lib/fluxo/upgrades
    local listing
    local -a snapshots=()
    # A fresh install has no upgrade snapshots. This is successful cleanup.
    sudo test -d "$root" || return 0
    if ! listing="$(sudo find "$root" -mindepth 1 -maxdepth 1 -type d -printf '%f\n' | sort)"; then
        fluxo_message warning "WARNING: Could not list old upgrade snapshots; leaving them in place."
        return 0
    fi
    [ -n "$listing" ] || return 0
    mapfile -t snapshots <<< "$listing"
    while [ "${#snapshots[@]}" -gt 3 ]; do
        if ! sudo rm -rf -- "$root/${snapshots[0]}"; then
            fluxo_message warning "WARNING: Could not prune old upgrade snapshot ${snapshots[0]}."
            return 0
        fi
        snapshots=("${snapshots[@]:1}")
    done
    return 0
}

read_installer_login_state() {
    # Existing service files do not mean first login has completed. Only show
    # bootstrap credentials while the unclaimed account still exists.
    sudo python3 - /var/lib/fluxo/fluxo.db "$CREDS_FILE" <<'PY_LOGIN'
import os
import re
import sqlite3
import stat
import sys

try:
    with sqlite3.connect(f"file:{sys.argv[1]}?mode=ro", uri=True, timeout=5) as connection:
        users = connection.execute("SELECT username FROM users").fetchall()
    if not users:
        raise ValueError("No administrator account exists yet")
    if not any(user[0] == "__bootstrap__" for user in users):
        print("configured")
        sys.exit(0)
    if len(users) != 1:
        raise ValueError("Ambiguous first-login account state")
    try:
        fd = os.open(sys.argv[2], os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    except FileNotFoundError:
        print("pending")
        sys.exit(0)
    with os.fdopen(fd, "r") as credentials:
        info = os.fstat(credentials.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o077 or info.st_size > 65536:
            raise ValueError("Credentials file must be a private, root-owned regular file under 64 KiB")
        tokens = re.findall(r"^Fluxo bootstrap token: ([0-9a-f]{32})$", credentials.read(65537), re.MULTILINE)
    print("pending" + (" " + tokens[-1] if tokens else ""))
except Exception:
    print("WARNING: First-login credentials could not be read safely; they will not be displayed.", file=sys.stderr)
    sys.exit(1)
PY_LOGIN
}

install_fluxo_binary() {
    sudo mkdir -p /usr/local/bin
    CANDIDATE_BINARY="$(sudo mktemp /usr/local/bin/.fluxo-install.XXXXXX)"
    installer_report_run sudo install -m 0755 -o root -g root "$PREPARED_BINARY" "$CANDIDATE_BINARY"
    if ! sudo "$CANDIDATE_BINARY" --version >/dev/null 2>&1; then
        fluxo_message error "ERROR: The validated Fluxo candidate cannot run on this server."
        exit 1
    fi
    if [ "$INSTALL_NODE" = "true" ] && ! sudo "$CANDIDATE_BINARY" --supports-node-toolchain >/dev/null 2>&1; then
        fluxo_message error "ERROR: The selected Fluxo binary does not support managed Node.js toolchains."
        echo "Install a newer Fluxo release or rerun with --no-node."
        exit 1
    fi
    if [ "$INSTALL_PYTHON" = "true" ] && ! sudo "$CANDIDATE_BINARY" --supports-python-toolchain >/dev/null 2>&1; then
        fluxo_message error "ERROR: The selected Fluxo binary does not support managed Python application tools."
        echo "Install a newer Fluxo release or rerun with --no-python."
        exit 1
    fi
    installer_report_context binary upgrade_snapshot
    prepare_upgrade_snapshot
    echo "Installing release-authenticated Composer ${COMPOSER_VERSION} globally..."
    installer_report_context packages composer_install
    install_composer
    echo "Installing release-authenticated WP-CLI ${WP_CLI_VERSION} globally..."
    installer_report_context packages wp_cli_install
    install_wp_cli
    INSTALLER_REPORT_STAGE=runtime
    installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" unknown
    if [ "$INSTALL_NODE" = "true" ]; then
        installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" node_admission
        verify_scheduler_installer_admission
        installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" node_snapshot
        prepare_node_toolchain_snapshot
        local node_args=(node-toolchain install)
        # A remembered component choice, or --node on an existing toolchain,
        # requests preservation. Explicit installation remains available when
        # adding Node for the first time; repair is a separate maintenance action.
        if [ "$EXISTING_INSTALL" = true ] && { [ "$NODE_EXPLICIT" != true ] ||
            sudo test -e /var/lib/fluxo/node-toolchain.json || sudo test -L /var/lib/fluxo/node-toolchain.json ||
            sudo test -e /opt/fluxo/node || sudo test -L /opt/fluxo/node ||
            sudo test -e /opt/fluxo/node-toolchain || sudo test -L /opt/fluxo/node-toolchain ||
            sudo test -e /home/fluxo/.cache/node/corepack || sudo test -L /home/fluxo/.cache/node/corepack ||
            command -v node >/dev/null 2>&1; }; then
            node_args+=(--preserve)
            echo "Verifying the existing Node.js toolchain..."
        else
            echo "Installing and verifying the Node.js toolchain..."
        fi
        if [ -n "$SCHEDULER_LEASE_ID" ] && [ "$(sudo "$CANDIDATE_BINARY" --node-update-support 2>/dev/null || true)" = 1 ]; then
            node_args+=(--installer-lease "$SCHEDULER_LEASE_ID")
        fi
        installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" node_toolchain
        installer_report_run sudo env "${INSTALLER_REPORT_ENV[@]}" FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo "${INSTALLER_APT_ENV[@]}" "$CANDIDATE_BINARY" "${node_args[@]}"
        fluxo_message success "Node.js toolchain ready."
        echo ""
    fi
    if [ "$INSTALL_PYTHON" = "true" ]; then
        installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" python_admission
        verify_scheduler_installer_admission
        installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" python_toolchain
        echo "Installing and verifying Python application support..."
        local -a python_env=("${INSTALLER_APT_ENV[@]}")
        if [ -n "$SCHEDULER_LEASE_ID" ]; then
            python_env+=(FLUXO_PYTHON_INSTALLER_LEASE_ID="$SCHEDULER_LEASE_ID")
        fi
        installer_report_run sudo env "${INSTALLER_REPORT_ENV[@]}" "${python_env[@]}" "$CANDIDATE_BINARY" python-toolchain install
        fluxo_message success "Python application support installed successfully."
        echo ""
    fi

    if [ "$INSTALL_GO" = true ]; then
        installer_report_context runtime go_toolchain
        verify_scheduler_installer_admission
        echo "Installing the pinned compiler for Laravel Go..."
        local go_args=(go-toolchain install)
        if [ -n "$SCHEDULER_LEASE_ID" ]; then
            go_args+=(--installer-lease "$SCHEDULER_LEASE_ID")
        fi
        installer_report_run sudo env "${INSTALLER_REPORT_ENV[@]}" FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo "$CANDIDATE_BINARY" "${go_args[@]}"
    fi

    if [ "${INSTALL_RUST:-false}" = true ]; then
        installer_report_context runtime rust_toolchain
        verify_scheduler_installer_admission
        local rust_phase
        rust_phase="$(sudo env FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo "$CANDIDATE_BINARY" rust-toolchain phase)" || return
        case "$rust_phase" in
            provision)
                installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" package_install
                echo "Installing the C linker and pinned compiler for Laravel Rust..."
                installer_apt --fresh-rust-candidate "$CANDIDATE_BINARY" install -y --no-install-recommends gcc libc6-dev || return
                ;;
            verify) ;;
            *) echo "Could not establish the fresh Rust installer phase." >&2; return 1 ;;
        esac
        installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" rust_toolchain
        local rust_args=(rust-toolchain install)
        if [ -n "$SCHEDULER_LEASE_ID" ]; then
            rust_args+=(--installer-lease "$SCHEDULER_LEASE_ID")
        fi
        installer_report_run sudo env "${INSTALLER_REPORT_ENV[@]}" FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo "$CANDIDATE_BINARY" "${rust_args[@]}"
    fi

    INSTALLER_REPORT_STAGE=binary
    installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" binary_install
    case "${BASE_INSTALL_MODE:-}" in
        fresh|fresh-pending)
            installer_report_run sudo env "${INSTALLER_REPORT_ENV[@]}" FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo "$CANDIDATE_BINARY" base-install publish-fresh || return
            ;;
        *) installer_report_run sudo mv -f "$CANDIDATE_BINARY" /usr/local/bin/fluxo || return ;;
    esac
    CANDIDATE_BINARY=""
}

INSTALLER_REPORT_STAGE=binary
installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" binary_install
install_fluxo_binary

installed_version_output="$(sudo /usr/local/bin/fluxo --version 2>/dev/null || true)"
case "$installed_version_output" in
    "fluxo version "*) INSTALLED_FLUXO_VERSION="${installed_version_output#fluxo version }" ;;
    *)                 INSTALLED_FLUXO_VERSION="$INSTALL_VERSION_LABEL" ;;
esac

# 4. Setup Systemd Service
INSTALLER_REPORT_STAGE=service
installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" service_configuration
echo "Configuring systemd service..."
SYSTEMD_CANDIDATE_DIR="$(mktemp -d)"
SYSTEMD_CANDIDATE="$SYSTEMD_CANDIDATE_DIR/fluxo.service"
SYSTEMD_HTTP_ENV=""
if [ "$DASHBOARD_USE_HTTP" = true ]; then
    SYSTEMD_HTTP_ENV="Environment=FLUXO_USE_HTTP=1"
fi
cat > "$SYSTEMD_CANDIDATE" <<EOF
[Unit]
Description=Fluxo Management Daemon
After=network.target

[Service]
ExecStart=/usr/local/bin/fluxo
Restart=always
# Runs as root — required for systemctl, nginx writes, cron.d, ufw, apt, certbot.
# Industry standard for server management tools (Forge, ploi, Coolify all run as root-equivalent).
User=root
Environment=FLUXO_ENV=prod
Environment=FLUXO_PORT=${DASHBOARD_PORT}
${SYSTEMD_HTTP_ENV}
PrivateTmp=true
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK

[Install]
WantedBy=multi-user.target
EOF
chmod 0644 "$SYSTEMD_CANDIDATE"
if command -v systemd-analyze >/dev/null 2>&1; then
    sudo systemd-analyze verify "$SYSTEMD_CANDIDATE"
fi
atomic_install_root "$SYSTEMD_CANDIDATE" /etc/systemd/system/fluxo.service 0644
rm -rf -- "$SYSTEMD_CANDIDATE_DIR"

configure_fluxo_fail2ban() {
    local temp_dir filter_candidate jail_candidate filter_backup jail_backup
    local filter_existed=false jail_existed=false
    echo "Configuring Fail2Ban protection for Fluxo login attempts..."
    temp_dir="$(mktemp -d)"
    filter_candidate="$temp_dir/fluxo-auth-filter.conf"
    jail_candidate="$temp_dir/fluxo-auth-jail.conf"
    filter_backup="$temp_dir/fluxo-auth-filter.backup"
    jail_backup="$temp_dir/fluxo-auth-jail.backup"
    cat > "$filter_candidate" <<'EOF'
[Definition]
failregex = ^.*fluxo_auth_failed remote=<HOST> username=.*$
ignoreregex =

[Init]
journalmatch = _SYSTEMD_UNIT=fluxo.service
EOF
    cat > "$jail_candidate" <<EOF
[fluxo-auth]
enabled = true
filter = fluxo-auth
backend = systemd
port = 80,443,${DASHBOARD_PORT}
protocol = tcp
maxretry = 5
findtime = 15m
bantime = 1h
EOF
    if [ -f /etc/fail2ban/filter.d/fluxo-auth.conf ]; then
        sudo cp -- /etc/fail2ban/filter.d/fluxo-auth.conf "$filter_backup"
        filter_existed=true
    fi
    if [ -f /etc/fail2ban/jail.d/fluxo-auth.conf ]; then
        sudo cp -- /etc/fail2ban/jail.d/fluxo-auth.conf "$jail_backup"
        jail_existed=true
    fi
    if ! atomic_install_root "$filter_candidate" /etc/fail2ban/filter.d/fluxo-auth.conf 0644 ||
       ! atomic_install_root "$jail_candidate" /etc/fail2ban/jail.d/fluxo-auth.conf 0644; then
        fluxo_message error "ERROR: Could not install Fluxo's Fail2Ban policy; restoring its previous configuration."
        if [ "$filter_existed" = true ]; then
            atomic_install_root "$filter_backup" /etc/fail2ban/filter.d/fluxo-auth.conf 0644
        else
            sudo rm -f /etc/fail2ban/filter.d/fluxo-auth.conf
        fi
        if [ "$jail_existed" = true ]; then
            atomic_install_root "$jail_backup" /etc/fail2ban/jail.d/fluxo-auth.conf 0644
        else
            sudo rm -f /etc/fail2ban/jail.d/fluxo-auth.conf
        fi
        rm -rf -- "$temp_dir"
        exit 1
    fi
    if ! sudo fail2ban-client -t; then
        installer_report_failure service_config_failed
        fluxo_message error "ERROR: Fail2Ban rejected the Fluxo jail; restoring its previous configuration."
        if [ "$filter_existed" = true ]; then
            atomic_install_root "$filter_backup" /etc/fail2ban/filter.d/fluxo-auth.conf 0644
        else
            sudo rm -f /etc/fail2ban/filter.d/fluxo-auth.conf
        fi
        if [ "$jail_existed" = true ]; then
            atomic_install_root "$jail_backup" /etc/fail2ban/jail.d/fluxo-auth.conf 0644
        else
            sudo rm -f /etc/fail2ban/jail.d/fluxo-auth.conf
        fi
        rm -rf -- "$temp_dir"
        exit 1
    fi
    rm -rf -- "$temp_dir"
    installer_report_run sudo systemctl enable fail2ban
    installer_report_run sudo systemctl restart fail2ban
}

installer_report_context security fail2ban_setup
configure_fluxo_fail2ban

installer_report_context service service_configuration
installer_report_run sudo systemctl daemon-reload

installer_report_context compatibility installation_state
# Create current empty execution cores before the first base daemon start.
# Exact interrupted fresh setup reuses its original archived operation.
if [ "$BASE_INSTALL_MODE" = fresh ] || [ "$BASE_INSTALL_MODE" = fresh-pending ]; then
    installer_report_run sudo env "${INSTALLER_REPORT_ENV[@]}" FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo /usr/local/bin/fluxo base-install initialize-fresh >/dev/null
    installer_report_run sudo env "${INSTALLER_REPORT_ENV[@]}" FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo /usr/local/bin/fluxo base-install accept >/dev/null
fi

# 5. Enable and Start
installer_report_context service service_configuration
sudo mkdir -p /etc/nginx/ssl
installer_report_run sudo systemctl daemon-reload
installer_report_run sudo systemctl enable fluxo
installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" service_start
installer_report_run sudo systemctl restart fluxo

echo ""
echo "Waiting for Fluxo daemon to become ready..."
installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" service_health
if ! wait_for_fluxo_dashboard "$INSTALLED_FLUXO_VERSION" 60; then
    installer_report_failure "${DASHBOARD_HEALTH_CAUSE:-service_unhealthy}" "${DASHBOARD_HEALTH_EXIT:-}"
    fluxo_message error "ERROR: Daemon did not become ready within the 60-second health-check window."
    dashboard_health_detail
    echo "Check status with: sudo systemctl status fluxo"
    echo "Check logs with: sudo journalctl -u fluxo -n 50"
    exit 1
fi
# Type=simple can return from restart before exec sets the process environment.
if [ "$EXISTING_INSTALL" = true ]; then
    detect_existing_dashboard_runtime false
fi
fluxo_message success "Daemon is responding."

installer_report_context service panel_health
panel_domain="$(read_active_panel_domain)" || {
    fluxo_message error "ERROR: The active panel domain could not be read after the upgrade."
    exit 1
}
if [ "$panel_domain" != "$PANEL_DOMAIN_EXPECTED" ]; then
    fluxo_message error "ERROR: The panel-domain setting changed during the upgrade."
    echo "The previous Fluxo release will be restored automatically."
    exit 1
fi
if [ "$PANEL_DOMAIN_HEALTH_REQUIRED" = true ]; then
    echo "Verifying panel domain https://${panel_domain} through Nginx..."
    installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" panel_health
    if [ -z "$panel_domain" ] || ! wait_for_fluxo_panel_domain "$panel_domain" "$INSTALLED_FLUXO_VERSION" 30; then
        installer_report_failure panel_unhealthy
        fluxo_message error "ERROR: The panel domain did not become healthy within 30 seconds."
        echo "The previous Fluxo release will be restored automatically."
        echo "Check Nginx with: sudo nginx -t"
        exit 1
    fi
    fluxo_message success "Panel domain is responding."
elif [ -n "$panel_domain" ]; then
    echo "Panel-domain setting preserved; direct dashboard health remains the upgrade recovery check."
fi

# This check is separate from the panel health check above.
installer_report_context runtime managed_daemons
if [ "$INSTALL_NODE" = true ] && ! restart_and_verify_managed_node_daemons; then
    fluxo_message error "ERROR: A previously active Fluxo-managed Node.js application failed after the toolchain upgrade."
    echo "The previous Fluxo release and Node.js toolchain will be restored automatically."
    exit 1
fi

# The candidate is now healthy. Keep its rollback snapshot for manual recovery,
# but stop arming automatic restoration for later non-critical output steps.
UPGRADE_ROLLBACK_ARMED=false
UPGRADE_SERVICE_STOPPED=false
installer_report_context finalize finalize
commit_node_toolchain_snapshot || echo "WARNING: Could not finish Node.js snapshot cleanup."
commit_upgrade_config_snapshot || echo "WARNING: Could not finish configuration snapshot cleanup."
end_scheduler_installer_lease
INSTALLER_REPORT_STAGE=execution
installer_report_context "${INSTALLER_REPORT_STAGE:-preflight}" scheduler_setup
if [ "$(sudo /usr/local/bin/fluxo --installer-execution-support 2>/dev/null || true)" = 1 ]; then
    finish_installer_execution_setup
fi
installer_report_context finalize finalize
prune_upgrade_snapshots || echo "WARNING: Could not finish upgrade snapshot cleanup."

# Determine first-login state after health checks, including resumed installs.
# Read failures must not hide the success summary or expose established credentials.
bootstrap_token=""
bootstrap_state="unknown"
for i in 1 2 3; do
    if bootstrap_result="$(read_installer_login_state)"; then
        read -r bootstrap_state bootstrap_token <<< "$bootstrap_result"
        if [ "$bootstrap_state" = configured ] || [[ "$bootstrap_token" =~ ^[0-9a-f]{32}$ ]]; then
            break
        fi
    fi
    if [ "$i" -lt 3 ]; then sleep 1; fi
done

echo "========================================="
INSTALLER_REPORT_OUTCOME=success
INSTALLER_REPORT_INSTALLED="$INSTALLED_FLUXO_VERSION"
installer_report_context complete finalize
fluxo_message success "Fluxo ${INSTALLED_FLUXO_VERSION} installed successfully!"
echo "========================================="
echo ""
fluxo_message heading "Access the Fluxo panel at:"
ips="$(hostname -I 2>/dev/null || true)"
for ip in $ips; do
    echo "  ${DASHBOARD_SCHEME}://${ip}:${DASHBOARD_PORT}"
done
echo ""
if [ "$DASHBOARD_SCHEME" = "https" ]; then
    echo "The dashboard uses a self-signed TLS certificate."
    echo "The certificate is auto-generated by the daemon on first boot (no install-script step needed)."
    echo "Accept the browser warning to proceed."
else
    echo "The dashboard is using preserved HTTP mode for a trusted local reverse proxy."
    echo "Do not expose the dashboard port directly without TLS."
fi
echo ""
if [ -n "$bootstrap_token" ]; then
    echo "========================================================="
    fluxo_message heading "FIRST LOGIN CREDENTIALS"
    echo "Bootstrap token: ${bootstrap_token}"
    echo "Use this token as the password for your first login."
    echo "Store it securely. The installer only displays this token while first login is pending."
    echo "A recovery copy is stored in ${CREDS_FILE} with root-only permissions."
    echo "========================================================="
elif [ "$bootstrap_state" = configured ]; then
    echo "First login is already complete. Sign in with your existing administrator credentials."
    echo "To look up the administrator username: sudo fluxo --show-admin-username"
else
    fluxo_message warning "WARNING: First-login credentials are unavailable or could not be checked safely."
    echo "If you cannot sign in, generate a replacement with: sudo fluxo --reset-token"
fi


echo ""
cleanup_installer true
