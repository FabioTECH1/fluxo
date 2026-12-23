---
title: Installation
description: Install Fluxo and select the runtimes, databases and network settings for your server.
---

# Installation

Use this guide to install Fluxo on a fresh supported Ubuntu server with root or sudo access. Review [Requirements](./requirements.md) first. Existing installations use [Upgrade Fluxo](./upgrade.md).

On the server, refresh the package list and install available updates:

```bash
sudo apt update && sudo apt upgrade
```

Review the proposed changes before proceeding. If Ubuntu requests a restart,
reboot and reconnect before installing Fluxo. Fluxo still checks package
compatibility during installation.

Install the latest stable Fluxo release on a fresh server using root or a
sudo-capable SSH account:

```bash
curl -fsSL https://fluxo.fabiotech.dev/install.sh | sudo bash
```

To add Python app tools or a Laravel Go or Rust compiler during installation,
see [Set up optional runtimes](#set-up-optional-runtimes).

Already running Fluxo? Use [Upgrade Fluxo](./upgrade). Installations that have
not entered the base must first follow [Upgrade an older installation](../operations/baseline-bridge).
The installer checks existing state before provisioning and reports any recovery
that must finish first.

For one small, low-traffic site and one local database, start with at least 1 CPU core, 1 GB of RAM, and 10 GB of disk space. On a server with 1 GB of RAM, configure at least 1 GB of swap. Use 2 GB or more for a more comfortable small production server and at least 4 GB for Node.js builds, Redis, multiple databases, or several active sites. See [Requirements](./requirements.md) for detailed sizing guidance.

## What the installer changes

The installer:

1. Installs Nginx, PHP 8.4 and common extensions, Certbot, Composer, WP-CLI, Git, UFW, and Fail2Ban.
2. Asks whether to set up Node.js and Redis and which database engine to use. Pass [installer flags](#unattended-installation) to supply these choices in advance.
3. On a fresh server with inactive UFW, allows the detected SSH port, 80, 443, and 9595 before enabling it. The exact rules created by the installer are imported as Fluxo-managed rules. An existing installation's active or inactive UFW policy is preserved unchanged and is not claimed by Fluxo.
4. Creates and validates the `fluxo` system user. SSH hardening is enabled only when explicitly requested or when maintaining an existing Fluxo hardening file.
5. Installs the Fluxo binary at `/usr/local/bin/fluxo`.
6. Creates and starts `fluxo.service`.
7. Generates initial credentials and waits for exact healthy and matching-version API responses.

Composer and WP-CLI are installed globally. Their baseline versions are embedded in each Fluxo release, and the installer verifies their downloaded contents and reported versions before activating them. Node.js and Bun architecture hashes, npm integrity values for Corepack, pnpm, and Yarn, and architecture-specific uv hashes are embedded in the same signed release. Optional runtime package operations use noninteractive settings and finite command waits. Fluxo then schedules a weekly update to the latest stable Composer 2 release; WP-CLI and uv remain at their release-selected versions until a Fluxo upgrade. These command-line tools consume storage but no idle RAM.

## Unattended installation

Pass flags after `bash -s --` to avoid interactive component prompts:

```bash
curl -fsSL https://fluxo.fabiotech.dev/install.sh | sudo bash -s -- \
  --db-engine=mysql \
  --redis \
  --node
```

| Flag | Meaning |
|---|---|
| `--db-engine=mysql` | Install MariaDB/MySQL |
| `--db-engine=postgres` | Install PostgreSQL |
| `--db-engine=both` | Install both database engines |
| `--db-engine=none` | Do not install a database engine |
| `--redis` | Install Redis |
| `--no-redis` | Skip Redis setup for this run |
| `--node` | Add Node.js, npm, pnpm, Yarn, Corepack, and Bun; base updates verify and preserve an existing managed toolchain |
| `--no-node` | Skip Node.js toolchain setup for this run |
| `--python` | Install the optional Python app tools, including virtual environment support and verified uv |
| `--no-python` | Skip Python app tool setup for this run, including when a saved choice enables it |
| `--go` | Install the pinned Laravel Go compiler on a fresh server |
| `--rust` | Install the pinned Rust compiler, Cargo, native standard library, and GNU linker prerequisites on a fresh server |
| `--harden-ssh` | Disable root password authentication after validating an authorized key and the staged effective policy |
| `--no-harden-ssh` | Skip SSH hardening and preserve the existing SSH configuration |
| `--management-cidr=<cidr>` | Restrict a newly created port `9595` rule, for example `203.0.113.4/32` |
| `--skip-release-attestation` | Explicitly trust a custom `FLUXO_BINARY_URL` that cannot carry Fluxo release provenance |
| `--reinstall` | Reinstall the selected release, including optional component or configuration changes; pin `FLUXO_VERSION` to repair a specific release |

Use the `--no-*` runtime flags to skip setup explicitly. They override saved choices for that component. Existing installations manage runtime removal separately.

If a component is skipped, install it later from the Runtime section of the dashboard. Creating a Node.js or Python site remains disabled until its runtime page reports ready. WordPress site creation requires MariaDB/MySQL.

## Set up optional runtimes

### Python application support

To install Python app tools, pass `--python` during setup or use **Runtime > Python** later. The installer skips the app tools silently by default. Pass `--no-python` to override a saved selection on a retry or upgrade.

System `python3` is a separate prerequisite for Ubuntu and Fluxo's checks. Each site's `.venv` is created at deployment time.

### Laravel Go and Rust

On a fresh server, add `--go` for Laravel Go or `--rust` for Laravel Rust. This example installs both compilers.

```bash
curl -fsSL https://fluxo.fabiotech.dev/install.sh | sudo bash -s -- --go --rust
```

After installation, use **Runtime > Go** or **Runtime > Rust** to install or manage compilers. See [Runtimes](../operations/runtimes.md) for more details.

## Retry an interrupted installation

The installer saves optional component choices before provisioning. A retry reuses them; explicit flags override them. Selected components are installed after their prerequisites have been verified. Saving a choice does not prove that component setup completed.

Rerun the installer with `--reinstall` after resolving the reported error, so an already installed Fluxo binary does not skip unfinished component/configuration work. A normal run exits early when the selected release is already installed and the dashboard is healthy; see [Upgrade Fluxo](./upgrade.md). The installer prepares the official Sury PHP repository with validation and retained recovery evidence. Dependency download failures identify the URL without its credentials/query parameters, the curl exit code, and the HTTP status. Signature and checksum checks still apply.

The failure output shows flags for reusing your choices. Run the
[installer for the original release](#install-a-specific-release) with
`--reinstall` and the options you used before. An unpinned `--reinstall`
selects the latest stable release. Run one installer at a time.

For a fresh setup, use the installer shipped for the selected release. Before
publishing the panel executable, the current installer verifies that its staged
binary still matches the saved fresh-install origin. If another attempt has
selected a different release, finish with the installer for that recorded release.

If fresh setup stopped while recording execution compatibility, rerun the same
release's installer with the panel stopped. The installer checks the original
installed binary and saved activation archive, finishes that exact activation,
and runs its normal compatibility checks before continuing. Keep the installed
binary, database, and recovery files in place. If the installer refuses recovery,
follow its diagnostic before making further changes.

A resumed run performs the final daemon, configured panel-domain, and previously active managed Node.js application checks before reporting success. Missing upgrade snapshots or optional cleanup failures do not suppress the final summary. If first login is still pending, the installer displays the saved bootstrap token; if you already claimed the administrator account, it directs you to your existing login. If credentials cannot be read safely, the summary includes recovery guidance.

## Install a specific release

Use the matching tagged installer and `FLUXO_VERSION` when you need to install or repair an exact release.

```bash
tag=RELEASE_TAG
curl -fsSL "https://fluxo.fabiotech.dev/releases/$tag/install.sh" \
  -o fluxo-install.sh &&
sudo env FLUXO_VERSION="$tag" bash fluxo-install.sh
```

Replace `RELEASE_TAG` with the exact tag from the [release notes](https://github.com/FabioTECH1/fluxo/releases), including the leading `v`.

Versioned URLs use `/releases/TAG/install.sh`. `GET` and `HEAD` return a `302`
redirect to that tag's original GitHub installer; query parameters are not
forwarded. Invalid tag syntax returns `404`, unsupported methods `405`, and an
unpublished tag fails at GitHub. There is no fallback to the latest script.

Advanced installers can override `FLUXO_GITHUB_REPO`, `FLUXO_BINARY_URL`, and `FLUXO_BINARY_SHA256_URL`. A custom binary URL must be accompanied by a checksum URL and the explicit `--skip-release-attestation` acknowledgement. A local binary selected with `--local-binary` is treated as locally trusted. For the base installer, also supply its `FLUXO_LOCAL_BINARY_SHA256`; the installer checks it against the protected candidate before privileged inspection.

The installer verifies the release checksum and signed GitHub build provenance
before running the binary. No GitHub account or token is required. For a manual
download, verify the binary against the same release's attestation bundle. Use
the same `tag` value as in the installer command.

```bash
curl -fsSLO "https://github.com/FabioTECH1/fluxo/releases/download/$tag/fluxo-release-attestation.json"
gh attestation verify fluxo-linux-amd64 \
  --repo FabioTECH1/fluxo \
  --bundle fluxo-release-attestation.json \
  --signer-workflow FabioTECH1/fluxo/.github/workflows/release.yml \
  --source-ref "refs/tags/$tag" \
  --deny-self-hosted-runners
```

Use `fluxo-linux-arm64` instead when verifying an ARM64 binary.

## Open the dashboard

After installation, visit:

```text
https://SERVER_IP:9595
```

Replace `SERVER_IP` with the server address. Accept the initial self-signed certificate warning, then follow [First login](./first-login.md).

After signing in, you can connect a trusted HTTPS hostname from **Settings > General > Panel Domain**. Direct access through the server IP and existing dashboard port remains available as a recovery path.

The default newly created UFW rule allows dashboard access from any source so you can use Fluxo across your devices. Authentication, TLS, application rate limiting, and Fail2Ban still apply. To restrict a fresh server to one trusted network instead, pass `--management-cidr`, for example:

```bash
curl -fsSL https://fluxo.fabiotech.dev/install.sh | sudo bash -s -- \
  --management-cidr=203.0.113.4/32
```

This option applies only when the installer creates a new UFW policy. Fluxo refuses to rewrite an existing active policy.

## Verify the service

Check service status, recent logs, and the local health response:

```bash
sudo systemctl status fluxo --no-pager
sudo journalctl -u fluxo -n 100 --no-pager
curl -k https://127.0.0.1:9595/api/v1/health
```

A healthy API returns exactly `{"status":"ok"}`. The installer also requires `/api/v1/version` to report the selected release before committing an upgrade.

::: warning Keep SSH open
When using `--harden-ssh`, confirm a second key-authenticated root session works before running the installer and keep the first session open until installation completes. Without that flag, a fresh installation does not change SSH authentication. Fluxo always allows the effective SSH port before enabling a new UFW policy.
:::


## PHP repository selection

Current releases automatically prepare the official Ubuntu PHP repository at `packages.sury.org/php` on fresh installs and ordinary installer upgrades, using a release-pinned signing key scoped to that source. Recognized legacy PHP PPA entries are backed up and disabled. Ubuntu distribution sources and unrelated custom package priorities remain intact; overlapping native-PHP pins require reconciliation; existing native PHP branches keep Ubuntu, ESM and ESMApps security candidates.

Existing installations keep their PHP package versions and CLI selection. Apply PHP patches separately through **Runtime > PHP**. Fresh installations provision PHP normally.

`--migrate-php-repository` retries repository setup when the selected Fluxo release is already installed; it is no longer required for ordinary upgrades. Normal healthy same-version runs remain a no-op. **Runtime > PHP > Review repair** and **Resume repository setup** handle exceptional or interrupted setups. Selecting an older Fluxo binary retains that release's legacy repository contract.

Unsupported source layouts or missing authenticated extension archives require manual reconciliation. Do not replace Ubuntu package sources with Debian suites or disable signature verification.
