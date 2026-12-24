---
title: Installation reporting
description: What the installer reports and how installation data is stored.
---

# Installation reporting

Fluxo's official installer sends a small report to count installations and identify
setup failures. It covers installations, upgrades, reinstalls, and installer runs
that confirm Fluxo is already current. There are no periodic check-ins.

A dashboard update uses the same report as an SSH upgrade. Checking for
updates, reviewing a release, or refreshing the progress screen sends no
installation report. A request that Fluxo rejects before the update worker
starts also sends none. Reports don’t say which interface you used.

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

For example, a blocked installation can report that the dashboard port is in
use, Ubuntu is unsupported, or the SSH server configuration check failed.
The terminal shows which port or process needs attention. The report contains
only the category for that check. It excludes listener names, custom port
numbers, operating system versions, SSH settings, and firewall rules.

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

Fluxo attempts one HTTPS report per run, with a short timeout and no retries.
The dashboard worker can report a failed installer verification or a failure
during setup. It reports success only after it confirms the installed version
and checks that the Fluxo service is running. Older workers may report only
the installer’s result.

Reporting failures never change the update result. If the server loses its
connection or the worker stops abruptly, the report might never arrive.

Individual attempt records, including their diagnostic context, are removed by
daily cleanup after 30 days.
Installation IDs, first/last report times, last reported versions and daily totals
are retained. The dashboard is private; reported versions are not live server
status. A failed upgrade does not mark its target version as installed.
