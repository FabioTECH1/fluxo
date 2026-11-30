# Reporting only. Never wrap shell functions: putting a function in an `if`
# disables errexit inside it. Use installer_report_run only at external command
# boundaries; its status belongs to that invocation, not tools nested within it.
installer_report_open() {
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

installer_report_run() {
    local status
    if "$@"; then
        installer_report_failure unknown
        return 0
    else
        status=$?
        installer_report_failure command_failed "$status"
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
    INSTALLER_REPORT_FROZEN=true
    return 0
}
