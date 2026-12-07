fluxo_build_frontend() (
  if [ ! -f package.json ]; then
    return 0
  fi
  printf '\nBuilding frontend...\n'
  if [ -f package-lock.json ] || [ -f npm-shrinkwrap.json ]; then
    npm ci --no-audit --no-fund
  else
    npm install --no-audit --no-fund
  fi
  if [ "${FLUXO_GO_SSR_MODE:-disabled}" = local ]; then
    "$FLUXO_GO_HELPER" laravel-go-prepare-ssr "$FLUXO_SITE_PATH"
    npm run build:ssr
  else
    npm run --if-present build
  fi
)

fluxo_stage_release() (
  printf '\nStaging release files...\n'
  mkdir -p "$FLUXO_ARTIFACT_PATH/public"
  if [ -d public ]; then
    cp -a public/. "$FLUXO_ARTIFACT_PATH/public/"
  fi
  cp go.mod "$FLUXO_ARTIFACT_PATH/go.mod"

  if [ -n "${FLUXO_GO_HELPER:-}" ]; then
    "$FLUXO_GO_HELPER" laravel-go-stage-ssr "$FLUXO_SITE_PATH" "$FLUXO_ARTIFACT_PATH"
    if [ "${FLUXO_GO_SSR_MODE:-disabled}" = local ]; then
      cd "$FLUXO_ARTIFACT_PATH"
      if [ -f package-lock.json ] || [ -f npm-shrinkwrap.json ]; then
        npm ci --omit=dev --no-audit --no-fund
      else
        npm install --omit=dev --no-audit --no-fund
      fi
    fi
  fi
)
