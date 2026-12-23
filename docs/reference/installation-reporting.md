---
title: Installation reporting
description: What the installer reports and how installation data is stored.
---

# Installation reporting

Fluxo's official installer sends a small report to count installations and identify
setup failures. Reports are sent during installations, upgrades, reinstalls and
already-current checks. There are no periodic check-ins after installation.

## What is sent

- Random installation and attempt IDs.
- Whether the installation is new or existing, and the attempted operation.
- Previous, requested and successfully installed versions, when known.
- Outcome, fixed stage/error code and installer exit code.
- A fixed failure substep and cause category, when known, plus directly observed
  command exit/HTTP status numbers. Unknown causes stay unknown.

The receiver records when each report arrives. Diagnostics use predefined
categories across release checks, compatibility checks, packages, security,
runtimes, services, scheduled jobs and final cleanup. Temporary reporting state
contains only these categories and numbers and is discarded before sending.

The installer does not scrape or upload command output. `command_failed` means
an installer-launched command failed; it does not identify the cause inside that
command. For example, an APT exit code does not prove a repository, network or
package problem. Health-check failures do not supply a nested command's exit
code. Older reports may contain only a broad stage and exit code; some nested
failures still have an unknown cause.

Reports exclude raw logs, commands,
application data, domains, hostnames, credentials, machine IDs and IP address
fields. Private/custom version suffixes are excluded.

Network providers handle the connection's source IP and may retain their own
security data. Fluxo does not store source IPs in reporting data or application
request logs.

## Installation identity

A random UUIDv4 is stored at `/var/lib/fluxo-install-reporting/id` with root-only
permissions and reused on later installer runs. It is not derived from a machine
ID or IP address. Existing installations first appear on their next installer run
with reporting support.

Counts reflect reported IDs, not verified unique people or active servers. Copying
or deleting the ID can affect these counts.

## Delivery and retention

One report is attempted over HTTPS after installer cleanup, with a short timeout
and no retries. Reporting failures never change the installer result. Delivery is
best effort, so counts may be incomplete.

Individual attempt records, including their diagnostic context, are removed by
daily cleanup after 30 days.
Installation IDs, first/last report times, last reported versions and daily totals
are retained. The dashboard is private; reported versions are not live server
status. A failed upgrade does not mark its target version as installed.
