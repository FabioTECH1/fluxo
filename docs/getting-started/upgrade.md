---
title: Upgrade Fluxo
description: Update the panel, preserve existing settings and recover interrupted installations.
---

# Upgrade Fluxo

Starting with v0.4.72, you can install future Fluxo releases from the dashboard over HTTPS. If you run v0.4.71 or earlier, [run the installer](#run-the-installer) over SSH to upgrade to a version that includes dashboard updates.

Stable installations only receive stable releases. Test builds can also update to a later test of the same version. Installing a stable release returns you to stable updates.

## Before upgrading

1. Review the [release notes](https://github.com/FabioTECH1/fluxo/releases).
2. Confirm recent off-server application and Fluxo-data backups exist.
3. Keep root SSH or provider-console access available.
4. Record the current version with `fluxo --version`.
5. Finish active runtime maintenance and let running jobs complete.

Older installations that have not entered the base must first follow
[Upgrade an older installation](../operations/baseline-bridge). Existing base
installations update directly.

## Update from the dashboard

1. Open **Settings > System > Fluxo Updates** over HTTPS.
2. Select **Check for updates**. If you already see **Review update**, skip this step.
3. Read the **Release notes**, then select **Review update**. Fluxo checks again, so confirm the target version before continuing.
4. Enter your current Fluxo password and select **Update Fluxo**.
5. After Fluxo confirms the installed version, select **Refresh dashboard**. Check that the version badge shows the release you selected.

Fluxo verifies the installer and reuses your saved installation choices. The dashboard briefly disconnects while Fluxo restarts. Closing the tab doesn't stop the update. Reopen the dashboard to check progress.

If scheduled tasks block the update, let them finish and select **Review update** again. If Fluxo asks you to use SSH, follow the installer instructions below.

## Run the installer

```bash
curl -fsSL https://fluxo.fabiotech.dev/install.sh | sudo bash
```

This selects the latest stable release. The installer verifies checksums and
signed provenance, snapshots the current installation, applies the upgrade and
checks the running version and dashboard health.

If an Ubuntu update replaces PCRE2 or both the C library and its loader
while cron is running, Fluxo checks the scheduler and waits for active jobs
to finish. It can restart a verified, idle cron or Cronie service and check
the new process before replacing Fluxo. If those checks fail, the current
Fluxo version stays installed.

If that version is already installed and healthy, the normal run checks
Scheduler compatibility without repeating component setup. Use `--reinstall`
for explicit component/configuration changes even when already current:

```bash
curl -fsSL https://fluxo.fabiotech.dev/install.sh | sudo bash -s -- --reinstall
```

An unpinned `--reinstall` resolves the latest stable release and may change
versions. To select a specific release, use its
[matching tagged installer](./installation#install-a-specific-release) and
`FLUXO_VERSION`. If an upgrade stopped during background task setup, see
[Busy or interrupted installation](#busy-or-interrupted-installation).

## What is preserved

- Site IDs, application types, database credentials, keys, history and
  custom-vhost settings.
- Saved optional-component choices in
  `/var/lib/fluxo-installer/preferences.json`. Explicit flags override them;
  skipped runtimes are not removed. See [installer flags](./installation#unattended-installation).
- Installed PHP packages and CLI selection. Apply patches separately in
  **Runtime > PHP**.
- Existing UFW rules/enabled state and dashboard transport/port. SSH hardening
  changes only when requested or maintaining an existing Fluxo policy.
- The configured panel hostname. A previously healthy proxy must pass the
  post-upgrade check; an already-unhealthy proxy is reported while direct
  dashboard health remains the recovery requirement.

### Existing Node.js toolchains

Panel updates verify and preserve the managed Node toolchain, including an
approved runtime version. `--node` and `--reinstall` do not request a different
major or automatic toolchain repair. Older installations may need a one-time
network authentication of existing files; verified repeats reuse local proof.
Missing/changed files require **Runtime > Node.js > Repair toolchain** rather
than silent replacement.

When Node is selected, the installer retains an independent toolchain snapshot
and checks previously active Fluxo-managed Node applications. Failed activation
restores compatible prior files and verifies the restored applications.
PM2, Forever and other external managers are outside this rollback; review
their applications independently.

## If recovery is pending

### Paused Node.js recovery

For supported paused Node recovery, the installer can stage a compatible
recovery worker and Scheduler dispatcher while keeping the dashboard running.
Open **Runtime > Node.js > Review repair**, review and approve it there. The
installer waits up to **15 minutes** for successful recovery and cleared holds;
it never approves a runtime change automatically.

If repair fails or needs longer, finish it and rerun the same tagged installer.
Stop an earlier waiting installer before starting another. Active workers,
unsupported history and pending PHP recovery can still refuse an upgrade.

### Busy or interrupted installation

Let reported Scheduler jobs or package work finish, then retry the same release
with its original options. Do not force-stop work or delete database files,
locks, journals, helpers or snapshots to clear the refusal.

If background task setup reports that it requires the exact original release,
run the current installer with that release tag. Replace `RELEASE_TAG` with the
tag from the error, including the leading `v`.

```bash
curl -fsSL https://fluxo.fabiotech.dev/install.sh -o fluxo-install.sh &&
sudo env FLUXO_VERSION=RELEASE_TAG bash fluxo-install.sh
```

Wait for **setup recovered successfully** before upgrading further. If the
installer reports an unhealthy panel domain but verifies the direct dashboard,
you can check the domain separately after recovery. For Scheduler or
certificate-renewal errors, inspect the reported task and use the
[runtime recovery guidance](../operations/runtimes#scheduler-coordination-and-panel-upgrades)
or [CLI reference](../reference/cli).

## Verify the upgrade

```bash
fluxo --version
sudo systemctl status fluxo --no-pager
curl -k https://127.0.0.1:9595/api/v1/health
```

Use your configured port and HTTP scheme if different. If a panel domain is
configured, verify its origin route too, replacing the example hostname:

```bash
curl --resolve panel.example.com:443:127.0.0.1 \
  https://panel.example.com/api/v1/health
```

A healthy API returns `{"status":"ok"}`. Refresh the dashboard and sign in again
if the release invalidated sessions. Check important hosted application routes
and jobs separately.

## Rollback and backups

The installer retains the three most recent installation snapshots under
`/var/lib/fluxo/upgrades/`. A failed upgrade attempts automatic restoration only
when the previous binary remains compatible, then checks the restored service.
An incomplete rollback leaves explicit recovery guidance rather than starting
against partial state.

Snapshots do not replace off-server backups. Database migrations move forward; installing an older binary may be refused or incompatible with saved
runtime/Scheduler state. Review release notes and retain a provider snapshot
before a deliberate downgrade.
