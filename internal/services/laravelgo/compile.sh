fluxo_compile() {
  local language="$1"
  shift
  printf '\nCompiling %s application...\n' "$language"
  "$@" || return "$?"
  printf '%s compilation completed.\n' "$language"
}
