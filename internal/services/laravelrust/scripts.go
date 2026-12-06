package laravelrust

import (
	"fluxo/internal/services/laravelgo"
	"strings"
)

func VerifyCheckout() string {
	return strings.NewReplacer(".fluxo-go", ReleaseDirectory, "Laravel Go", "Laravel Rust").Replace(laravelgo.VerifyCheckout)
}

const PrepareRelease = `
export FLUXO_ARTIFACT_PATH="$FLUXO_SITE_PATH/.fluxo-rust/releases/$FLUXO_RELEASE_ID"
export APP_BASE_PATH="$FLUXO_ARTIFACT_PATH"
export CARGO_HOME="$FLUXO_SITE_PATH/.fluxo-rust/cargo"
export CARGO_TARGET_DIR="$FLUXO_SITE_PATH/.fluxo-rust/target/$FLUXO_RUST_VERSION"
export RUSTC="$FLUXO_RUST_BIN/rustc"
export RUSTDOC="$FLUXO_RUST_BIN/rustdoc"
export PATH="$FLUXO_RUST_BIN:/usr/local/bin:/usr/bin:/bin"
export RUSTC_WRAPPER="" RUSTC_WORKSPACE_WRAPPER=""

test -f "$FLUXO_SITE_PATH/.env"
test ! -L "$FLUXO_SITE_PATH/.env"
for managed_dir in "$FLUXO_SITE_PATH/.fluxo-rust" "$FLUXO_SITE_PATH/.fluxo-rust/releases" "$CARGO_HOME" "$FLUXO_SITE_PATH/.fluxo-rust/target" "$CARGO_TARGET_DIR" "$FLUXO_SITE_PATH/storage"; do
  test ! -L "$managed_dir"
done
test ! -e "$FLUXO_ARTIFACT_PATH"
test ! -L "$FLUXO_ARTIFACT_PATH"
mkdir -p "$FLUXO_ARTIFACT_PATH" "$FLUXO_SITE_PATH/storage"
ln -s "$FLUXO_SITE_PATH/.env" "$FLUXO_ARTIFACT_PATH/.env"
ln -s "$FLUXO_SITE_PATH/storage" "$FLUXO_ARTIFACT_PATH/storage"

fluxo_rust_plan() (
  cd "$FLUXO_SITE_PATH"
  "$FLUXO_RUST_BIN/cargo" metadata --format-version 1 --locked --quiet --filter-platform "$FLUXO_RUST_TARGET" |
    "$FLUXO_RUST_HELPER" laravel-rust-build-plan "$FLUXO_RUST_VERSION" "$FLUXO_SITE_PATH"
)
fluxo_rust_check_features() (
  cd "$FLUXO_SITE_PATH"
  "$FLUXO_RUST_BIN/cargo" tree --locked --quiet --target "$FLUXO_RUST_TARGET" --package "$FLUXO_RUST_PACKAGE" --edges normal --depth 1 --prefix none --format '{p}|{f}' |
    "$FLUXO_RUST_HELPER" laravel-rust-validate-features "$1" "$FLUXO_RUST_DATABASE_FEATURE"
)
plan="$(fluxo_rust_plan)"
readonly plan
mapfile -t cargo_plan <<< "$plan"
test "${#cargo_plan[@]}" -eq 5
export FLUXO_RUST_PROJECT="${cargo_plan[3]}"
export FLUXO_RUST_PACKAGE="${cargo_plan[0]}" FLUXO_RUST_BINARY="${cargo_plan[1]}"
fluxo_rust_check_features "${cargo_plan[2]}"
export FLUXO_RUST_FRONTEND=.
if [ -f "$FLUXO_RUST_PROJECT/package.json" ]; then
  export FLUXO_RUST_FRONTEND="$FLUXO_RUST_PROJECT"
fi
`

const ApplicationBuildCommands = `# export CARGO_BUILD_JOBS=2 # Optional: change build CPU parallelism.

if [ "$FLUXO_RUST_SSR" = true ] && [ ! -f "$FLUXO_RUST_FRONTEND/package.json" ]; then
  echo "Inertia SSR requires a frontend package with a build:ssr command" >&2
  exit 1
fi
if [ -f "$FLUXO_RUST_FRONTEND/package.json" ]; then
  cd "$FLUXO_RUST_FRONTEND"
  if [ -f package-lock.json ] || [ -f npm-shrinkwrap.json ]; then
    npm ci --no-audit --no-fund
  else
    npm install --no-audit --no-fund
  fi
  if [ "$FLUXO_RUST_SSR" = true ]; then
    "$FLUXO_RUST_HELPER" laravel-rust-prepare-assets "$FLUXO_SITE_PATH" "$FLUXO_RUST_FRONTEND"
    npm run build:ssr
  else
    npm run --if-present build
  fi
  cd "$FLUXO_SITE_PATH"
fi

printf '\nCompiling Rust application...\n'
"$FLUXO_RUST_BIN/cargo" build --release --locked --quiet \
  --target "$FLUXO_RUST_TARGET" --target-dir "$CARGO_TARGET_DIR" \
  --package "$FLUXO_RUST_PACKAGE" --bin "$FLUXO_RUST_BINARY"
printf 'Rust compilation completed.\n'

printf '\nCopying release files...\n'
install -m 0755 "$CARGO_TARGET_DIR/$FLUXO_RUST_TARGET/release/$FLUXO_RUST_BINARY" "$FLUXO_ARTIFACT_PATH/app"
mkdir -p "$FLUXO_ARTIFACT_PATH/public"
"$FLUXO_RUST_HELPER" laravel-rust-copy-assets "$FLUXO_SITE_PATH" "$FLUXO_ARTIFACT_PATH"   "$FLUXO_RUST_PROJECT" "$FLUXO_RUST_FRONTEND" "$FLUXO_RUST_SSR"`

const ApplicationCommands = ApplicationBuildCommands + `

(
  cd "$FLUXO_ARTIFACT_PATH"
  ./app migrate --force
)`

const CaptureCommands = `
if [ -n "${FLUXO_TARGET_COMMIT:-}" ] && [ "$(/usr/bin/git -C "$FLUXO_SITE_PATH" rev-parse --verify HEAD)" != "$FLUXO_TARGET_COMMIT" ]; then
  echo "The checkout changed from the selected Rust rollback commit." >&2
  exit 1
fi
actual_plan="$(fluxo_rust_plan)"
if [ "$actual_plan" != "$plan" ]; then
  echo "Cargo workspace files changed during the build. Restore the reviewed manifests and Cargo.lock." >&2
  exit 1
fi
fluxo_rust_check_features "${cargo_plan[2]}"
(
  cd "$FLUXO_ARTIFACT_PATH"
  set -o noclobber
  test -f app
  test ! -L app
  for runtime_dir in public resources bootstrap; do
    if [ -e "$runtime_dir" ] || [ -L "$runtime_dir" ]; then
      unexpected="$(find "$runtime_dir" ! -type d ! -type f -print -quit)"
      if [ -n "$unexpected" ]; then
        echo "Runtime assets must contain only regular files and directories: $unexpected" >&2
        exit 1
      fi
    fi
  done
  if [ "$FLUXO_RUST_SSR" = true ] && [ ! -s bootstrap/ssr/app.js ]; then
    echo "Inertia SSR requires a nonempty bootstrap/ssr/app.js in the release." >&2
    exit 1
  fi
  printf '%s\n' "${cargo_plan[2]}" > .fluxo-framework
  ulimit -f 64
  NO_COLOR=1 timeout 15s ./app list > .fluxo-commands
)
`

func ActivateRelease() string {
	return strings.ReplaceAll(laravelgo.ActivateRelease, ".fluxo-go", ReleaseDirectory)
}

func RestoreRelease() string {
	return strings.NewReplacer(".fluxo-go", ReleaseDirectory, "FLUXO_GO_PREVIOUS_RELEASE", "FLUXO_RUST_PREVIOUS_RELEASE").Replace(laravelgo.RestoreRelease) + `
if [ -n "${FLUXO_RUST_PREVIOUS_SCHEDULER:-}" ]; then
  ln -s "$FLUXO_RUST_PREVIOUS_SCHEDULER" ".scheduler-restore-$FLUXO_RELEASE_ID"
  mv -Tf ".scheduler-restore-$FLUXO_RELEASE_ID" scheduler-current
else
  rm -f scheduler-current
fi
`
}

// The guarded scheduler follows only the health-accepted release. The web
// pointer has to move earlier so the application can bind its live port.
const AcceptSchedulerRelease = `set -Eeuo pipefail
cd "$FLUXO_SITE_PATH/.fluxo-rust"
test "$(readlink current)" = "releases/$FLUXO_RELEASE_ID"
ln -s "releases/$FLUXO_RELEASE_ID" ".scheduler-$FLUXO_RELEASE_ID"
mv -Tf ".scheduler-$FLUXO_RELEASE_ID" scheduler-current
`
