# Fluxo

Fluxo is an open-source, self-hosted server control panel for Ubuntu, inspired by Laravel Forge. Use it to provision your own servers, deploy web applications from Git, and manage sites and services from one dashboard.

[Interactive demo](https://fluxo.fabiotech.dev/demo/) · [Install](#installation) · [Upgrade](#upgrade) · [Documentation](https://fluxo.fabiotech.dev/docs/) · [Release notes](CHANGELOG.md)

## What Fluxo manages

| Area | Capabilities |
| --- | --- |
| [Applications](docs/sites/index.md) | Host Laravel applications in PHP, Go, or Rust, plus WordPress, custom PHP, Node.js, Python, and static sites. |
| [Deployments](docs/deployments/index.md) | Deploy from Git, follow build logs, and roll back to an earlier release where supported. Choose standard or zero-downtime deployment for supported site types. |
| [Domains and HTTPS](docs/site-management/domains-ssl.md) | Manage certificates, domain aliases, and wildcard subdomains. Configure site password protection and redirects, or [edit the Nginx vhost](docs/site-management/vhost.md). |
| [Site operations](docs/site-management/processes.md) | Manage scheduled jobs, queue workers, and background processes. Use [site commands](docs/site-management/commands.md) and configure [Laravel features](docs/site-management/laravel-features.md) such as Scheduler and Horizon where supported. |
| [Databases](docs/operations/databases.md) and [backups](docs/operations/backups.md) | Create MySQL, MariaDB, or PostgreSQL databases with dedicated application accounts. Schedule off-server backups of site files and databases to Amazon S3 or Cloudflare R2. |
| [Runtimes](docs/operations/runtimes.md) | Run multiple PHP versions and select Go or Rust compilers per site. Manage the Node.js toolchain and optional Python app tools. |
| [Server operations](docs/operations/monitoring.md) | Monitor server health and [traffic](docs/operations/traffic-analytics.md), manage firewall rules, and review [Nginx package updates](docs/operations/runtimes.md#nginx) and [Ubuntu system settings](docs/operations/settings.md#system). |

[Compare Fluxo with Laravel Forge, CloudPanel, and Coolify](https://fluxo.fabiotech.dev/compare)

## Server requirements

Use a fresh VPS or dedicated server with root or sudo access over SSH.

| Requirement | Supported value |
| --- | --- |
| OS | Ubuntu 22.04, 24.04, or 26.04 LTS |
| Architecture | `amd64` or `arm64` on a supported Ubuntu profile |
| CPU | At least 1 core |
| Memory | At least 1 GB of RAM |
| Storage | At least 10 GB |

The minimum covers one small, low-traffic site and one local database. On a server with 1 GB of RAM, configure at least 1 GB of swap. Start with 2 GB of RAM or more for a small production server, and allow more memory and disk space for builds, multiple sites, and retained releases. See the [requirements guide](docs/getting-started/requirements.md) for workload sizing, network access, and firewall ports.

## Installation

Connect to your fresh Ubuntu server over SSH and update its packages. Review the proposed changes before confirming.

```bash
sudo apt update && sudo apt upgrade
```

If Ubuntu requests a restart, reboot the server and reconnect over SSH. Then run the Fluxo installer.

```bash
curl -fsSL https://fluxo.fabiotech.dev/install.sh | sudo bash
```

The installer downloads the latest stable release, verifies its checksum and signed build provenance, and sets up Nginx, PHP, and the Fluxo service. It checks the dashboard before printing your first-login credentials. Current release assets are immutable.

### Choose optional components

The installer prompts for a database engine, Node.js, and Redis. You can set those choices with flags instead. This example selects MariaDB or MySQL, enables Redis, and skips Node.js setup.

```bash
curl -fsSL https://fluxo.fabiotech.dev/install.sh |
  sudo bash -s -- --db-engine=mysql --redis --no-node
```

Add `--python` for Python app tools, `--go` for Laravel Go, or `--rust` for Laravel Rust. You can also set up these runtimes later from **Runtime** in the dashboard. The installer saves your component choices for retries and upgrades. See the [installation guide](docs/getting-started/installation.md) for all flags and unattended setup.

### First login

1. Open `https://SERVER_IP:9595`, replacing `SERVER_IP` with the server's IP address. The dashboard starts with a self-signed certificate.
2. Choose an administrator username and enter the bootstrap token printed by the installer as the password.
3. Download the credentials export when prompted and store it securely.

To use a trusted hostname for the dashboard, configure **Settings → General → Panel Domain**. The [first login guide](docs/getting-started/first-login.md) also covers recovering access to your account.

If the dashboard does not open, check the service with `sudo systemctl status fluxo --no-pager` and review [dashboard firewall access](docs/getting-started/requirements.md#cloud-firewall).

## Deploy your first site

For an application you deploy from Git, create the site and review its first deployment in the dashboard.

1. Connect GitHub under **Settings → Source Control** if your repository requires access.
2. Open **Sites → Add Site**, choose the application type, and enter the domain.
3. Select the repository and branch. Attach a database if your application needs one.
4. Set the application's environment variables, run **Deploy**, and check the deployment log.
5. Point the site's DNS records to the server, configure HTTPS, and open the site.

See [site creation](docs/sites/index.md) for provisioning options and [deployment strategies](docs/deployments/index.md) for release behavior and rollback. If you're setting up WordPress without a Git repository, follow the [WordPress guide](docs/sites/wordpress.md).

## Upgrade

Review the [release notes](CHANGELOG.md), back up your applications and Fluxo data, and let active maintenance finish before updating. Stable installations receive stable releases.

### Update from the dashboard

On `v0.4.72` or later, open **Settings → System → Fluxo Updates** over HTTPS. Check for updates, review the release, and confirm the update with your current Fluxo password. The dashboard briefly disconnects during the restart and verifies the installed version after reconnecting.

### Update over SSH

Use the [standard installer](#installation) over SSH if your version predates dashboard updates or the dashboard directs you there. The installer reuses saved component choices, takes a rollback snapshot of supported Fluxo state, and verifies the updated panel.

Some older installations need a one-time [legacy upgrade](docs/operations/baseline-bridge.md). If an update was interrupted, keep the original release and options for recovery. The [upgrade guide](docs/getting-started/upgrade.md) covers both update paths, preserved settings, and recovery.

## Development

Fluxo runs as a Go daemon with an embedded Vue dashboard and a SQLite database. Use Go 1.26.3 or newer and npm with Node.js 20.19+ (20.x) or 22.12+. From the repository root, build the dashboard before compiling the daemon.

```bash
npm ci --prefix ui
npm --prefix ui run build
go build -o fluxo ./cmd/fluxo
./fluxo
```

The daemon serves the local dashboard over HTTPS on port `9595`. Run `npm --prefix ui run dev` to work on the frontend with Vite. The [development guide](docs/reference/development.md) covers testing and running the demo and documentation locally.

### Repository layout

| Path | Purpose |
| --- | --- |
| `cmd/fluxo/` | Daemon and command-line entry point |
| `internal/` | Server, database, and service management |
| `ui/` | Vue dashboard, shared routes, and frontend tests |
| `demo/` | Interactive demo and simulated data |
| `docs/` | User and developer documentation |
| `install.sh` and `functions/` | Installer and public release endpoints |

## Contributing

Pull requests are welcome. See the [contribution guide](CONTRIBUTING.md) for setup, coding conventions, and checks to run before opening a pull request.

## License

Copyright © 2026 Fottify Software Solutions. Fluxo is licensed under the [GNU Affero General Public License v3.0 only](LICENSE). Hosted applications and previously published releases retain their own license terms. See the [licensing guide](docs/reference/license.md) for details.
