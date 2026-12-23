# Fluxo

An open-source server control panel licensed under [GNU AGPLv3](LICENSE).

Fluxo is a self-hosted web server control panel inspired by Laravel Forge. It helps you provision servers, manage Laravel PHP, Go, and Rust applications, WordPress, custom PHP, Python, static HTML, and Node.js sites, databases, SSL certificates, cron jobs, daemons, and firewall rules — all from a clean web dashboard.

[Try the interactive demo](https://fluxo.fabiotech.dev/demo/) without signing up.

Read the complete installation and operations handbook at **[fluxo.fabiotech.dev/docs](https://fluxo.fabiotech.dev/docs/)**.

See the [release notes](CHANGELOG.md) for version-specific fixes and upgrade guidance.

Use the [installation guide](docs/getting-started/installation.md) for a fresh server and the [upgrade guide](docs/getting-started/upgrade.md) for an existing installation.

- **[Traffic Analytics](docs/operations/traffic-analytics.md)** — origin request and API reports, collection controls, configurable retention, and bounded history ranges through 365 days or all retained history.
- **[Site Network and wildcard routing](docs/site-management/domains-ssl.md)** — managed whole-site password protection, exact-path redirects and wildcard subdomains with separate DNS and certificate requirements.
- **[Nginx update awareness](docs/operations/runtimes.md#nginx)** — daily and manual checks against configured APT repositories, with SSH instructions. Package installation remains an operator action.
- **[System settings](docs/operations/settings.md#system)** — supported Ubuntu automatic security-update controls, the running kernel, restart-required notices and confirmed manual server restarts with service-status reporting.

Older installations that have not entered the base follow [Upgrade an older installation](docs/operations/baseline-bridge.md). Existing admitted bases update directly. Interrupted operations retain their exact-release recovery requirements.

Release artifacts are signed and immutable.

---

## License

Copyright © 2026 Fottify Software Solutions. Fluxo is licensed under the GNU Affero General Public License v3.0 only (`AGPL-3.0-only`). Commercial use is permitted. Distributed modified versions must remain under AGPLv3, and modified versions used over a network must offer corresponding source to their users. See [LICENSE](LICENSE) for the complete terms. Fluxo is provided without warranty.

Independent applications hosted or managed by Fluxo do not become AGPL-licensed merely by using the panel. Third-party dependencies retain their own licenses. Previously published releases retain their original license terms.

Contributions use the same AGPLv3 license. See [CONTRIBUTING.md](CONTRIBUTING.md).

## Requirements

| Requirement | Value |
|---|---|
| **OS** | Ubuntu 22.04, 24.04 or 26.04 LTS |
| **Architecture** | `amd64` and `arm64`; reviewed Ubuntu profiles |
| **CPU** | At least 1 CPU core |
| **Memory** | At least 1 GB of RAM (2 GB or more recommended) |
| **Storage** | At least 10 GB (40 GB or more recommended) |
| **Server** | A fresh VPS with root SSH access |

The 1 GB minimum supports Fluxo, one small low-traffic site, and one local database engine when at least 1 GB of swap is configured. Use 2 GB or more for a more comfortable small production server and at least 4 GB for Node.js builds, Redis, multiple databases, or several active sites. Site releases, databases, logs, uploads, and backups require capacity beyond the baseline; see the [complete requirements guide](https://fluxo.fabiotech.dev/docs/getting-started/requirements) for sizing details.

Release-specific platform checks and limits are recorded in the [release evidence](scripts/ci/evidence/base-0.4.58-release.md).

---

## Installation

Run the following command on your server as **root**:

```bash
curl -fsSL https://fluxo.fabiotech.dev/install.sh | sudo bash
```

The script performs these tasks:

1. Validate Ubuntu, the server architecture, SSH, UFW, and any existing Fluxo installation
2. Collect the Node.js, database, and Redis choices
3. Download the Fluxo binary, verify its SHA256 checksum, and verify signed GitHub build provenance for attested releases
4. Install Nginx, PHP 8.4, Certbot, Composer, WP-CLI, UFW, Fail2Ban, and Git
5. Configure safe firewall defaults and the validated `fluxo` account; optionally enable key-only root SSH with `--harden-ssh`
6. Install and start the `fluxo` systemd service

Pass flags to supply those choices in advance.

```bash
curl -fsSL https://fluxo.fabiotech.dev/install.sh | sudo bash -s -- --db-engine=mysql --redis --no-node
```

### Choose optional runtimes

Add `--python` for Python app tools. On a fresh server, use `--go` for Laravel
Go or `--rust` for Laravel Rust. You can also set up these runtimes later from
the dashboard. Python uses Ubuntu's system interpreter and creates an isolated
environment for each deployed site.

See [Installation](docs/getting-started/installation.md) for the complete
flag reference, saved choices, and interrupted-installation steps.
See [Laravel Go](docs/sites/laravel-go.md) and
[Laravel Rust](docs/sites/laravel-rust.md) for project requirements and
[Laravel features](docs/site-management/laravel-features.md) for the
PHP, Go, and Rust support table.

The installer saves optional-component choices and reuses them on retries and upgrades. Explicit flags override saved choices; skipping a component does not remove an installed runtime. See [Installation](docs/getting-started/installation.md) for saved choices and [Existing Node.js toolchains](docs/getting-started/upgrade.md#existing-node-js-toolchains) for runtime preservation and repair.

Published binaries from `v0.4.10` onward include an attached GitHub build-provenance bundle. The installer verifies the expected repository, release tag, signing workflow, hosted runner, artifact digest, and transparency-log signature before executing the candidate. The bundle is fetched as a public release asset, so installation does not require a GitHub account or token. Its temporary GitHub CLI verifier is version-pinned with hashes embedded in the installer. The release workflow also pins every third-party Action and embeds the checked-in Node.js and Bun architecture hashes, npm integrity values for Corepack, pnpm, and Yarn, and exact Composer and WP-CLI baselines into each Fluxo release. Fluxo keeps Composer on the stable Composer 2 channel with a weekly maintenance job.

After installation, access the dashboard at:

```
https://SERVER_IP:9595
```

Replace `SERVER_IP` with your server address. The dashboard uses a self-signed TLS certificate; verify the address and accept the initial browser warning to proceed.

After signing in, you can connect a trusted hostname from **Settings → General → Panel Domain** using Let's Encrypt, an existing certificate, or a compatible cloned custom certificate. The direct IP address and port remain available as a recovery path.

When a newer Fluxo release is published, the dashboard displays an informational banner with the installed and latest versions. Install panel releases with the installer from the server terminal after reviewing the release notes. PHP and Node.js runtime updates have separate reviewed workflows in the dashboard.

---

## First Login

Fluxo generates a unique admin token on first boot and displays it once when installation completes. Use it with your chosen username to log in; that username becomes the permanent administrator username.

> Store the displayed token securely. A recovery copy remains in the root-only credentials file (`chmod 0600`) until you download and acknowledge the complete credentials TXT in the dashboard. Database and sudo passwords are generated by the daemon and stored encrypted; their only plaintext export is that one-time TXT.

### Account Recovery

If you forget the administrator username, retrieve it without changing the account or invalidating sessions:

```bash
sudo fluxo --show-admin-username
```

Change your password from the dashboard (Settings → Change Password). If you're locked out, generate a new token via the CLI:

```bash
sudo fluxo --reset-token
```

The reset command displays both the administrator username and the new token, and retains a root-only recovery copy. Before the first account is claimed, both commands report that you must choose a username during the initial login.

---

## Upgrade

Review the [upgrade guide](docs/getting-started/upgrade.md), back up applications and Fluxo data, and finish pending runtime maintenance before upgrading. Existing admitted bases use the normal installer:

```bash
curl -fsSL https://fluxo.fabiotech.dev/install.sh | sudo bash
```

Installations that have not entered the base first follow [Upgrade an older installation](docs/operations/baseline-bridge.md). For a pinned release or interrupted operation, use the [matching tagged installer](docs/getting-started/installation.md#install-a-specific-release). Preserve the exact release, recovery evidence, and original options reported by that operation.

The installer snapshots the supported installation state and checks the running panel after replacement. PHP and Node.js maintenance use separate reviewed workflows. Read the upgrade guide for preservation, rollback limits, and verification rather than treating a binary replacement as application recovery.

---

## What's Next

Detailed guides for every workflow below are available in the **[Fluxo documentation](https://fluxo.fabiotech.dev/docs/)**.

- **Create a site** — Laravel, WordPress, PHP, Python apps such as Django, Flask, and FastAPI, static HTML, or Node.js apps such as Next.js and Nuxt
- **WordPress management** — WP-CLI, hardened Nginx defaults, browser-based admin setup, and an editable `wp-config.php`
- **Deploy** — Git-based deployments with zero-downtime release symlinks enabled by default, persistent failure alerts, full error output, and one-click rollback
- **Laravel features** — Scheduler, managed Queue Workers, Nightwatch, Horizon, maintenance mode, and optional Octane worker/proxy support for standard deployments
- **SSL and panel domain** — Connect the panel or application domains using Let's Encrypt, custom certificates, or compatible certificate cloning
- **Nginx vhosts** — Inspect and safely customize each site's complete virtual host with validation, rollback, and one-click restoration to Fluxo defaults
- **Site Network** — Whole-site shared credentials, exact-path redirects and wildcard routing on managed vhosts
- **Traffic Analytics** — Origin request, page and API reports with collection controls, retention and longer history ranges
- **System controls** — Ubuntu security-update settings, restart-required status, the running kernel and explicitly confirmed manual restarts
- **Nginx update awareness** — Daily/manual APT candidate discovery and SSH instructions; package installation stays under operator control
- **Databases** — Manage MySQL/MariaDB and PostgreSQL databases and dedicated application users, with optional phpMyAdmin access for MySQL/MariaDB
- **Off-server backups** — Schedule site-file and database backups to private Amazon S3 or Cloudflare R2 destinations
- **Files** — Browse, upload, download, create, rename, and safely edit small text files inside each site's root
- **Daemons** — Run persistent processes via systemd
- **Cron jobs** — Schedule automated tasks
- **Firewall** — Manage and verify Fluxo-owned UFW rules from the dashboard, with installer baseline rules protected from accidental deletion

---

## Contributing

Pull requests are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for guidelines.

---

## Development

### Prerequisites

- Go >= 1.26.3
- Node.js 20.19 or newer, or Node.js 22.12 or newer

### Build

```bash
cd ui && npm install && npm run build && cd .. && go build -o fluxo ./cmd/fluxo
```

### Frontend Dev Server

```bash
cd ui && npm install && npm run dev
```

### Frontend Typecheck

```bash
cd ui && npx vue-tsc -b --noEmit
```

### Release Tool Pins

Before tagging a release that updates managed tooling or the temporary attestation verifier, change the exact versions and authenticated Composer hash in [`.github/release-tool-versions.conf`](.github/release-tool-versions.conf). The release workflow verifies every pinned artifact before building and publishes the selected versions and hash in `TOOLCHAIN-VERSIONS`.

### Project structure

See the [development guide](docs/reference/development.md) to run the demo and documentation locally.

```
demo/                        Interactive demo and simulated API
docs/                        Documentation and VitePress configuration
functions/                   Release metadata and installer redirects
install.sh                   Installer source
cmd/fluxo/main.go            Entrypoint
internal/
  config/                    Configuration
  database/                  SQLite, models, migrations
  server/                    HTTP handlers, WebSocket, JWT
  services/                  Nginx, PHP, Git, SSL, firewall, databases, etc.
  syscmd/                    Secure command runner
ui/
  src/
    components/              Vue components
    composables/             Shared composables
```

---

## Tech Stack

| Component | Tech |
|-----------|------|
| Backend | Go 1.26.3 |
| Database | SQLite (`modernc.org/sqlite`, CGo-free) |
| Frontend | Vue 3, TypeScript, Vite, Tailwind v4 |
| Real-time | WebSockets (`gorilla/websocket`) |
| Auth | JWT (HS256) |
| Profiling | pprof at `127.0.0.1:6060` |
