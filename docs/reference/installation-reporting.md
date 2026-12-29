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
starts also sends none.

## What is sent

- Random installation and attempt IDs.
- Whether the installation is new or existing, and the attempted operation.
- Previous, requested and successfully installed versions, when known.
- Outcome, fixed stage/error code and installer exit code.

## What a failed attempt adds

A failed report can identify the step that stopped, a predefined reason and
a directly observed command exit code or HTTP status. For example, Fluxo can
distinguish a failed APT index refresh during Node.js setup from a checksum
mismatch while downloading Node.js. For scheduled jobs, it can distinguish
an inactive service from a wait for earlier jobs to finish. Dashboard checks
can distinguish connection, timeout, TLS, HTTP, unexpected health response
and version errors. Response bodies stay on the server.

The reporter also records a few broad categories to help reproduce failures.

| Field | Possible values |
| --- | --- |
| Update or installation method | Standalone installer or dashboard |
| Operating system | Ubuntu 22.04, 24.04, 26.04, other or unknown |
| CPU architecture | AMD64, ARM64, other or unknown |
| Available memory | Under 1, 1 to under 2, 2 to under 4, or at least 4 GiB |
| Free space on the root file system | Under 1, 1 to under 5, 5 to under 10, 10 to under 20, or at least 20 GiB |

Memory and disk space are estimates at reporting time. An unavailable reading
is marked unknown. Exact values, OS patch versions, custom port numbers,
process names, SSH settings and firewall rules stay on the server.

Older installers and dashboard workers can provide less detail. If a tool
only returns a failure status, Fluxo records the failed step when possible.
For example, a failed APT command alone cannot identify a faulty repository.

## Privacy

The receiver records when each report arrives. The installer passes only
predefined categories and status numbers between helpers. It discards temporary
reporting files before sending the result.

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
