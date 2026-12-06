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
unset RUSTC_WRAPPER RUSTC_WORKSPACE_WRAPPER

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

plan="$("$FLUXO_RUST_BIN/cargo" metadata --format-version 1 --locked --quiet --filter-platform "$FLUXO_RUST_TARGET" |
  "$FLUXO_RUST_HELPER" laravel-rust-build-plan "$FLUXO_RUST_VERSION" "$FLUXO_RUST_DATABASE_FEATURE")"
mapfile -t cargo_plan <<< "$plan"
test "${#cargo_plan[@]}" -eq 4
export FLUXO_RUST_PROJECT="${cargo_plan[3]}"
export FLUXO_RUST_PACKAGE="${cargo_plan[0]}" FLUXO_RUST_BINARY="${cargo_plan[1]}"
printf '%s\n' "${cargo_plan[2]}" > "$FLUXO_ARTIFACT_PATH/.fluxo-framework"
export FLUXO_RUST_FRONTEND=.
if [ -f "$FLUXO_RUST_PROJECT/package.json" ]; then
  export FLUXO_RUST_FRONTEND="$FLUXO_RUST_PROJECT"
fi
`

const ApplicationBuildCommands = `# export CARGO_BUILD_JOBS=2 # Optional: change build CPU parallelism.

if [ -f "$FLUXO_RUST_FRONTEND/package.json" ]; then
  cd "$FLUXO_RUST_FRONTEND"
  if [ -f package-lock.json ] || [ -f npm-shrinkwrap.json ]; then
    npm ci --no-audit --no-fund
  else
    npm install --no-audit --no-fund
  fi
  npm run --if-present build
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
for directory in public resources/views; do
  mkdir -p "$FLUXO_ARTIFACT_PATH/$directory"
  if [ -d "$directory" ]; then
    cp -a "$directory/." "$FLUXO_ARTIFACT_PATH/$directory/"
  fi
  if [ "$FLUXO_RUST_PROJECT" != . ] && [ -d "$FLUXO_RUST_PROJECT/$directory" ]; then
    cp -a "$FLUXO_RUST_PROJECT/$directory/." "$FLUXO_ARTIFACT_PATH/$directory/"
  fi
done
if [ "$FLUXO_RUST_SSR" = true ]; then
  mkdir -p "$FLUXO_ARTIFACT_PATH/bootstrap/ssr"
  if [ -d "$FLUXO_RUST_PROJECT/bootstrap/ssr" ]; then
    cp -a "$FLUXO_RUST_PROJECT/bootstrap/ssr/." "$FLUXO_ARTIFACT_PATH/bootstrap/ssr/"
  else
    cp -a bootstrap/ssr/. "$FLUXO_ARTIFACT_PATH/bootstrap/ssr/"
  fi
fi`

const ApplicationCommands = ApplicationBuildCommands + `

(
  cd "$FLUXO_ARTIFACT_PATH"
  ./app migrate --force
)`

const CaptureCommands = `
(
  cd "$FLUXO_ARTIFACT_PATH"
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
  ulimit -f 64
  NO_COLOR=1 timeout 15s ./app list > .fluxo-commands
)
`

func ActivateRelease() string {
	return strings.ReplaceAll(laravelgo.ActivateRelease, ".fluxo-go", ReleaseDirectory)
}

func RestoreRelease() string {
	return strings.NewReplacer(".fluxo-go", ReleaseDirectory, "FLUXO_GO_PREVIOUS_RELEASE", "FLUXO_RUST_PREVIOUS_RELEASE").Replace(laravelgo.RestoreRelease)
}
