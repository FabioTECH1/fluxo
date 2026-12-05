// Package laravelgo contains the opt-in local Laravel Go runtime prototype.
package laravelgo

import (
	"debug/buildinfo"
	"fmt"
	"path/filepath"
	"runtime/debug"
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

func SchedulerCommand(sitePath string) string {
	path := RuntimePath(sitePath)
	return fmt.Sprintf("/usr/bin/env APP_BASE_PATH=%s %s schedule:run", path, filepath.Join(path, "app"))
}

func supportedBuild(info *debug.BuildInfo) bool {
	for _, module := range info.Deps {
		if module.Path == "go.laravel.com" {
			return module.Version == "v0.2.0" && module.Replace == nil
		}
	}
	return false
}

func SupportedArtifact(sitePath string) bool {
	return supportedExecutable(filepath.Join(RuntimePath(sitePath), "app"))
}

func ArtifactCompiler(path string) string {
	file, err := openArtifactFile(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	info, err := buildinfo.Read(file)
	if err != nil {
		return ""
	}
	return info.GoVersion
}

func supportedExecutable(path string) bool {
	file, err := openArtifactFile(path)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := buildinfo.Read(file)
	return err == nil && supportedBuild(info)
}

// These commands operate on build outputs only. Git, persistence and activation
// belong to Fluxo's managed lifecycle and runtime hook.
const ApplicationBuildCommands = `export GOTOOLCHAIN=local GOMAXPROCS=2
export GOCACHE="$FLUXO_SITE_PATH/.fluxo-go/cache"

# Check the selected compiler.
case "$("$FLUXO_GO_COMPILER" env GOVERSION)" in
  go1.27.*) ;;
  *) echo "Laravel Go requires Go 1.27.x" >&2; exit 1 ;;
esac

# Download Go dependencies and check the framework version.
printf '\nDownloading Go dependencies...\n'
"$FLUXO_GO_COMPILER" mod download
if [ "$("$FLUXO_GO_COMPILER" list -m -mod=readonly -f '{{if .Replace}}replaced{{else}}{{.Version}}{{end}}' go.laravel.com)" != "v0.2.0" ]; then
  echo "Laravel Go requires unreplaced go.laravel.com v0.2.0" >&2
  exit 1
fi

# Build frontend assets.
if [ -f package.json ]; then
  printf '\nBuilding frontend assets...\n'
  if [ -f package-lock.json ] || [ -f npm-shrinkwrap.json ]; then
    npm ci --no-audit --no-fund
  else
    npm install --no-audit --no-fund
  fi
  npm run --if-present build
fi

# Build the Go application.
printf '\nCompiling Go application...\n'
"$FLUXO_GO_COMPILER" build -mod=readonly -p=1 -o "$FLUXO_ARTIFACT_PATH/app" .
printf 'Go compilation completed.\n'

# Copy release files.
printf '\nCopying release files...\n'
mkdir -p "$FLUXO_ARTIFACT_PATH/public"
if [ -d public ]; then
  cp -a public/. "$FLUXO_ARTIFACT_PATH/public/"
fi
cp go.mod "$FLUXO_ARTIFACT_PATH/go.mod"`

// Sites without an attached database can configure SQLite or another connection
// in Environment and add migrations to their editable deployment commands.
const ApplicationCommands = ApplicationBuildCommands + `

# Run database migrations.
printf '\nRunning database migrations...\n'
(
  cd "$FLUXO_ARTIFACT_PATH"
  APP_BASE_PATH="$FLUXO_ARTIFACT_PATH" ./app migrate --force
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
