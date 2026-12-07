fluxo_build_frontend() (
  if [ ! -f "$FLUXO_RUST_FRONTEND/package.json" ]; then
    if [ "$FLUXO_RUST_SSR" = true ]; then
      echo "Inertia SSR requires a frontend package with a build:ssr command" >&2
      return 1
    fi
    return 0
  fi
  printf '\nBuilding frontend...\n'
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
)

fluxo_stage_release() (
  printf '\nStaging release files...\n'
  install -m 0755 "$CARGO_TARGET_DIR/$FLUXO_RUST_TARGET/release/$FLUXO_RUST_BINARY" "$FLUXO_ARTIFACT_PATH/app"
  mkdir -p "$FLUXO_ARTIFACT_PATH/public"
  "$FLUXO_RUST_HELPER" laravel-rust-copy-assets "$FLUXO_SITE_PATH" "$FLUXO_ARTIFACT_PATH" \
    "$FLUXO_RUST_PROJECT" "$FLUXO_RUST_FRONTEND" "$FLUXO_RUST_SSR"
)
