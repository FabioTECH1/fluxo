---
title: Upgrade an older installation
description: Move an older Fluxo installation through the v0.4.59 bridge to the v0.4.61 base.
---

# Upgrade an older installation

Use this guide only for installations that have not entered the base release.
**New servers and existing base installations use the stable installer directly.** See [Installation](../getting-started/installation)
or [Upgrade Fluxo](../getting-started/upgrade).

## 1. Complete v0.4.59

Back up your applications and Fluxo data, keep root SSH or provider-console
access, and let active runtime maintenance finish. Download and run the
supported intermediate release:

```bash
sudo curl -fsSL https://fluxo.fabiotech.dev/releases/v0.4.59/install.sh -o /root/fluxo-install-0.4.59.sh &&
sudo env FLUXO_VERSION=v0.4.59 bash /root/fluxo-install-0.4.59.sh
```

This bridge prepares the existing database and scheduling state for the base.
Use the official release, not a development build or an experimental bridge.
Wait for the installer to report success. No separate certification or internal
Scheduler command is required.

Finishing the format setup alone does not complete preparation. Scheduled-job
loading must also finish verification, even when no jobs are configured. If
verification fails, keep its diagnostic and follow the installer's retry or
recovery instructions; do not delete scheduling files to bypass the check.

Ubuntu 24.04 scheduling supports the reviewed, matching systemd revisions
`255.4-1ubuntu8.18` and `255.4-1ubuntu8.19`. If the installer reports an unsupported
revision, open a Fluxo issue with that message. Retrying alone does not make an
unreviewed revision supported.

## 2. Install v0.4.61

```bash
sudo curl -fsSL https://fluxo.fabiotech.dev/releases/v0.4.61/install.sh -o /root/fluxo-install-0.4.61.sh &&
sudo env FLUXO_VERSION=v0.4.61 bash /root/fluxo-install-0.4.61.sh
```

After installation, follow [Verify the upgrade](../getting-started/upgrade.md#verify-the-upgrade) and test hosted applications.

The installer verifies the completed bridge, installation identity, credentials
and retained execution state before making changes. After this handoff, future
updates use the normal base installer without returning to the bridge.

## If installation stops

- If the base installer shows **ONE-TIME UPGRADE STEP REQUIRED** and
  `fluxo --version` already shows `0.4.59`, rerun the tagged bridge installer
  from step 1 to finish its checks. If the notice returns after the bridge
  installer reports success, keep the diagnostic printed immediately before
  the notice. Include it when asking for help. See
  [Installation reporting](../reference/installation-reporting.md) for the
  details Fluxo records.
- Let active jobs finish when the installer reports that scheduling or package
  work is busy, then retry the **same release** and keep the original options.
- For an interrupted operation, use its original tagged installer and follow
  its recovery message before changing releases. Check `fluxo --version` when
  selecting the installer.
- Keep database files, keys, journals, helpers and upgrade snapshots. Deleting
  them does not repair an interrupted installation.
- Never run two installers at once.

See [Troubleshooting](../reference/troubleshooting) for common errors and
[CLI commands](../reference/cli) for exceptional recovery operations.

Historical build identities and test results are kept in the repository's
[release records](https://github.com/FabioTECH1/fluxo/tree/main/scripts/ci/evidence).
The [previous guide](https://github.com/FabioTECH1/fluxo/blob/17f472e687b986984e4f30d1bc2bc3adeeab844a/ui-site/docs/operations/baseline-bridge.md)
is retained as a historical snapshot, not current installation instructions.
