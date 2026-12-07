---
title: Deployment Scripts
description: Customize application deployment commands without breaking the Fluxo lifecycle.
---

# Deployment scripts

Open **Site > Settings > Deployments** to edit the commands that prepare the application. New sites use a managed script mode: Fluxo owns repository synchronization, release activation, service restarts, and cleanup, while the editor contains application-specific commands.

## Managed script model

Write commands as though the current directory is the code being deployed. Fluxo sets that directory before executing the editor content.

For example, Laravel PHP defaults include:

```bash
if [ -f composer.json ]; then
  $FLUXO_COMPOSER install --no-dev --no-interaction --prefer-dist --optimize-autoloader
fi

if [ -f package.json ]; then
  (npm ci || npm install)
  npm run --if-present build
fi

if [ -f artisan ]; then
  $FLUXO_PHP artisan optimize:clear
  $FLUXO_PHP artisan storage:link
  # Included by Fluxo only when a database was connected during site creation.
  $FLUXO_PHP artisan migrate --force
fi
```

Do not clone the repository, switch the `current` symlink, restart the managed Node service, or delete old releases in this editor. Those operations belong to the platform lifecycle.

## Available variables

| Variable | Meaning |
|---|---|
| `FLUXO_DOMAIN` | Primary site domain |
| `FLUXO_SITE_PATH` | Persistent site root |
| `FLUXO_ACTIVE_SITE_PATH` | Currently active application path |
| `FLUXO_DEPLOY_PATH` | Directory whose code is being prepared |
| `FLUXO_RELEASE_DIRECTORY` | New release path during managed zero downtime |
| `FLUXO_WEB_ROOT` | Resolved web directory for this deployment |
| `FLUXO_REPO` | SSH repository URL |
| `FLUXO_BRANCH` | Configured branch |
| `FLUXO_PHP_VERSION` | Site PHP version |
| `FLUXO_PHP` | Version-specific PHP executable |
| `FLUXO_COMPOSER` | Composer invoked with the site PHP version |
| `FLUXO_APP_TYPE` | `laravel`, `laravel-go`, `laravel-rust`, `php`, `wordpress`, `node`, `python`, or `html` |
| `FLUXO_APP_PORT` | Internal Laravel Go, Laravel Rust, Node.js, Python, or Octane port when applicable |

Node sites additionally receive package-manager, install, build, start, preset, mode, and static-output variables.

Python sites receive `FLUXO_PYTHON_PRESET`, `FLUXO_PYTHON_ENTRYPOINT`, `FLUXO_APP_DIRECTORY`, `FLUXO_PACKAGE_MANAGER`, `FLUXO_PYTHON_INSTALL_COMMAND`, `FLUXO_PYTHON_BUILD_COMMAND`, and `FLUXO_PYTHON_START_COMMAND`. Managed application commands change into `FLUXO_APP_DIRECTORY` before installing dependencies or running the build command.

## Laravel Go and Rust build helpers

The default application commands for new Laravel Go and Rust sites use three
Bash functions. Keep the compiler command and its flags editable by passing
them to `fluxo_compile`.

| Helper | What it does |
|---|---|
| `fluxo_build_frontend` | Installs dependencies with `npm ci` when an npm lockfile exists and `npm install` otherwise. Runs the regular build or `build:ssr` according to the site’s SSR settings. Skips npm for a backend-only site. |
| `fluxo_compile Go` or `fluxo_compile Rust` | Runs the compiler command you pass in. Prints when compilation starts and reports completion after the command succeeds. |
| `fluxo_stage_release` | Stages the binary and release files. For Laravel Go with local SSR, also installs production Node.js dependencies in the candidate release. |

The frontend and staging helpers print a short message when they start work.
Open **Site > Settings > Deployments > Show helper commands** to inspect the
functions. To customize one, copy its definition into the editor before the line
that calls it, then edit the function. You can also replace a helper call with
your own shell commands. Fluxo preserves saved scripts during upgrades and
validates the candidate before activation.

## Laravel Go application commands

Fluxo runs one editable script in the checkout. `FLUXO_GO_COMPILER` points to
the site's selected compiler. `FLUXO_ARTIFACT_PATH` is the candidate release.
Fluxo sets `GOTOOLCHAIN=local`, a per-site `GOCACHE`, and `GOMAXPROCS=2` for
the build. Export a different `GOMAXPROCS` in the editor to change CPU
parallelism for that build. Compiler package parallelism is independently
editable through `-p=1` in the default build command.

The default Go build uses these commands:

```bash
# export GOMAXPROCS=2

"$FLUXO_GO_COMPILER" mod download
fluxo_build_frontend

fluxo_compile Go "$FLUXO_GO_COMPILER" build -mod=readonly -p=1 \
  -o "$FLUXO_ARTIFACT_PATH/app" .

fluxo_stage_release
```

If a database was attached when the site was created, the default runs
`./app migrate --force` from the candidate release after staging. Fluxo sets
`APP_BASE_PATH` to that candidate and
links the site's saved `.env` and storage. The copied `go.mod` lets Laravel
locate the candidate root when it loads `.env`. To add migrations for SQLite
or a remote database, configure the connection in Environment and add:

```bash
(
  cd "$FLUXO_ARTIFACT_PATH"
  ./app migrate --force
)
```

## Laravel Rust application commands

Fluxo prepares the checkout and candidate before it runs the single application
commands script. Cargo resolves the default application package and binary from
the checked-in Cargo workspace and lockfile. Set `package.default-run` or
`workspace.default-members` when multiple applications would be ambiguous.
Use a compatible stable compiler in `rust-toolchain.toml` and meet the
project’s Cargo `rust-version`.

The default Rust build uses these commands:

```bash
# export CARGO_BUILD_JOBS=2

fluxo_build_frontend

fluxo_compile Rust "$FLUXO_RUST_BIN/cargo" build --release --locked --quiet \
  --target "$FLUXO_RUST_TARGET" --target-dir "$CARGO_TARGET_DIR" \
  --package "$FLUXO_RUST_PACKAGE" --bin "$FLUXO_RUST_BINARY"

fluxo_stage_release
```

The default runs Cargo’s locked release build and copies `public/`,
`resources/views/` and any enabled Inertia SSR build beside the executable.
The candidate links the saved environment and storage. Rust’s filesystem
router serves the configured public disk. The shared private disk remains
outside `public/`.

A database attached at creation adds `./app migrate --force` to the candidate
script. For SQLite or an external database, set `DATABASE_URL` in Environment
and add migrations to the application commands. PostgreSQL, MySQL/MariaDB
and SQLite require the corresponding Laravel Rust Cargo feature. Laravel PHP
Artisan commands do not apply.

Fluxo keeps the existing runtime serving while the 50-minute build scope
prepares a candidate. Cargo uses its normal job count unless the script
sets `CARGO_BUILD_JOBS`. Go and Rust share one managed build scope. Activation
briefly restarts the app and its enabled worker, checks HTTP health, and
restores the previous artifact on an activation failure when recovery succeeds.
Artifact rollback does not reverse database migrations. Changes to saved
environment variables take effect on restart or deployment.

## Shell behavior

Managed scripts execute with Bash strict error handling. A failed command stops the application phase and marks the deployment failed. Use explicit conditionals for optional files and commands.

Prefer Fluxo-provided PHP and Composer variables over bare `php` or `composer` so the command uses the site's configured PHP version.

## Reset to managed defaults

Imported or older sites may show a complete legacy script. Fluxo preserves it unchanged to avoid rewriting user-owned behavior. The deployment settings page offers a reset action that replaces it with current application-specific defaults and re-enables the managed lifecycle.

Review custom persistence, build, and framework commands before resetting. Fluxo cannot infer every modification from a full legacy script.

## WordPress

WordPress starts with an empty deployment script because it is installed and managed in place. Add a script only if you have a deliberate deployment process. A WordPress deploy action is rejected while the script is empty.
