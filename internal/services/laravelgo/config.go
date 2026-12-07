// Package laravelgo contains the opt-in local Laravel Go runtime prototype.
package laravelgo

import (
	"debug/buildinfo"
	"fmt"
	"path/filepath"
	"runtime/debug"
	"strings"

	"golang.org/x/mod/semver"
)

const AppType = "laravel-go"
const AppKind = "laravel_go_app"
const QueueKind = "laravel_go_queue"
const SchedulerName = "Laravel Go Scheduler"

func RuntimePath(sitePath string) string { return filepath.Join(sitePath, ".fluxo-go", "current") }

func Command(sitePath string, port int, worker bool) string {
	path := RuntimePath(sitePath)
	command := fmt.Sprintf("/usr/bin/env APP_BASE_PATH=%s SERVER_HOST=127.0.0.1 SERVER_PORT=%d %s", path, port, filepath.Join(path, "app"))
	if worker {
		command += " queue:work --concurrency=1 database"
	}
	return command
}

func WorkerCommand(sitePath string, port int, connection string) (string, error) {
	switch connection {
	case "database", "redis", "sqs":
		return Command(sitePath, port, false) + " queue:work --concurrency=1 " + connection, nil
	default:
		return "", fmt.Errorf("choose database, redis or sqs for the Go queue connection")
	}
}

func SchedulerCommand(sitePath string) string {
	path := SchedulerPath(sitePath)
	return fmt.Sprintf("/usr/bin/env APP_BASE_PATH=%s %s schedule:run", path, filepath.Join(path, "app"))
}

func frameworkVersion(info *debug.BuildInfo) string {
	for _, module := range info.Deps {
		if module.Path == "go.laravel.com" && module.Replace == nil && semver.IsValid(module.Version) {
			return strings.TrimPrefix(module.Version, "v")
		}
	}
	return ""
}

func ArtifactCompiler(path string) string {
	if info := artifactBuildInfo(path); info != nil {
		return info.GoVersion
	}
	return ""
}

func artifactBuildInfo(path string) *debug.BuildInfo {
	file, err := openArtifactFile(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	info, err := buildinfo.Read(file)
	if err != nil {
		return nil
	}
	return info
}

// These commands operate on build outputs only. Git, persistence and activation
// belong to Fluxo's managed lifecycle and runtime hook.
const ApplicationBuildCommands = `# export GOMAXPROCS=2 # Optional: change build CPU parallelism.

"$FLUXO_GO_COMPILER" mod download

if [ -f package.json ]; then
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
fi

printf '\nCompiling Go application...\n'
"$FLUXO_GO_COMPILER" build -mod=readonly -p=1 \
  -o "$FLUXO_ARTIFACT_PATH/app" .
printf 'Go compilation completed.\n'

printf '\nCopying release files...\n'
mkdir -p "$FLUXO_ARTIFACT_PATH/public"

if [ -d public ]; then
  cp -a public/. "$FLUXO_ARTIFACT_PATH/public/"
fi

cp go.mod "$FLUXO_ARTIFACT_PATH/go.mod"

if [ -n "${FLUXO_GO_HELPER:-}" ]; then
  "$FLUXO_GO_HELPER" laravel-go-stage-ssr "$FLUXO_SITE_PATH" "$FLUXO_ARTIFACT_PATH"
  if [ "${FLUXO_GO_SSR_MODE:-disabled}" = local ]; then
    (
      cd "$FLUXO_ARTIFACT_PATH"
      if [ -f package-lock.json ] || [ -f npm-shrinkwrap.json ]; then
        npm ci --omit=dev --no-audit --no-fund
      else
        npm install --omit=dev --no-audit --no-fund
      fi
    )
  fi
fi`

// Sites without an attached database can configure SQLite or another connection
// in Environment and add migrations to their editable deployment commands.
const ApplicationCommands = ApplicationBuildCommands + `

(
  cd "$FLUXO_ARTIFACT_PATH"
  ./app migrate --force
)`

// Check the incoming tree before switching branches so a source change cannot
// replace Fluxo's persistent environment or its runtime release directory.
// Keep managed caches and artifacts out of checkout-based frontend discovery.
const VerifyCheckout = `
  target="${FLUXO_TARGET_COMMIT:-refs/remotes/origin/$FLUXO_BRANCH}"
  reserved_entries="$(git ls-tree "$target" -- .env .fluxo-go)"
  if [ -n "$reserved_entries" ]; then
    echo "The repository must not track .env or .fluxo-go" >&2
    exit 1
  fi
  if [ -L storage ] || [ -L .env ] || [ -L .fluxo-go ]; then
    echo "Laravel Go persistent paths must not be symlinks" >&2
    exit 1
  fi
  storage_entry="$(git ls-tree "$target" -- storage)"
  if [ -n "$storage_entry" ] && [[ "$storage_entry" != "040000 tree "* ]]; then
    echo "Laravel Go storage must be a directory" >&2
    exit 1
  fi
  git_exclude=".git/info/exclude"
  if [ ! -d .git ] || [ -L .git ] || [ -L .git/info ] || [ -L "$git_exclude" ] ||
     { [ -e "$git_exclude" ] && [ ! -f "$git_exclude" ]; }; then
    echo "Laravel Go requires an ordinary checkout-local Git exclude file" >&2
    exit 1
  fi
  mkdir -p -- .git/info
  if ! grep -Fqx -- '/.fluxo-go/' "$git_exclude" 2>/dev/null; then
    printf '\n/.fluxo-go/\n' >> "$git_exclude"
  fi
`

const PrepareRelease = `
export FLUXO_ARTIFACT_PATH="$FLUXO_SITE_PATH/.fluxo-go/releases/$FLUXO_RELEASE_ID"
export APP_BASE_PATH="$FLUXO_ARTIFACT_PATH"
export GOTOOLCHAIN=local GOMAXPROCS=2
export GOCACHE="$FLUXO_SITE_PATH/.fluxo-go/cache"
export FLUXO_GO_SSR_MODE="$("$FLUXO_GO_HELPER" laravel-go-ssr-mode "$FLUXO_SITE_PATH")"
readonly FLUXO_GO_HELPER FLUXO_GO_SSR_MODE
test ! -e "$FLUXO_ARTIFACT_PATH"
mkdir -p "$FLUXO_ARTIFACT_PATH" "$FLUXO_SITE_PATH/storage"
ln -s "$FLUXO_SITE_PATH/.env" "$FLUXO_ARTIFACT_PATH/.env"
ln -s "$FLUXO_SITE_PATH/storage" "$FLUXO_ARTIFACT_PATH/storage"
`

// Pointer mutation is executed by the existing unprivileged deployment runner.
const ActivateRelease = `set -Eeuo pipefail
cd "$FLUXO_SITE_PATH/.fluxo-go"
test -f "releases/$FLUXO_RELEASE_ID/app"
test -d "releases/$FLUXO_RELEASE_ID/public"
ln -s "releases/$FLUXO_RELEASE_ID" ".next-$FLUXO_RELEASE_ID"
mv -Tf ".next-$FLUXO_RELEASE_ID" current
`

const RestoreRelease = `set -Eeuo pipefail
cd "$FLUXO_SITE_PATH/.fluxo-go"
if [ -n "$FLUXO_GO_PREVIOUS_RELEASE" ]; then
  test -f "$FLUXO_GO_PREVIOUS_RELEASE/app"
  ln -s "$FLUXO_GO_PREVIOUS_RELEASE" ".restore-$FLUXO_RELEASE_ID"
  mv -Tf ".restore-$FLUXO_RELEASE_ID" current
else
  rm -f current
fi
`
