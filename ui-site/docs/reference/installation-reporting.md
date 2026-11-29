---
title: Installation reporting
description: What Fluxo's installer reports, when it sends data and how installation counts are interpreted.
---

# Installation reporting

The installer sends a small result report during official installations, upgrades
and reinstalls. It helps us count reported installations and identify stages where
setup stops. Already-current checks can also report. This is installation
telemetry; there are no periodic check-ins after the installer exits.

::: info Availability
This feature is being prepared on a separate development branch. It is not in the
current v0.4.61 release and collection is not enabled yet.
:::

## What is sent

- A random installation ID and a new attempt ID.
- Whether an existing installation was detected, and the attempted operation.
- Recognized versions before the attempt, the requested version and the verified
  completion version when successful.
- Success, failure or already-current outcome, a fixed stage/error code and the
  installer exit code.

Reports do **not** include raw logs, commands, application data, domains, hostnames,
credentials, machine IDs or an IP address field. Private/custom version suffixes
are excluded. Error codes describe a stage, such as package repository setup;
they do not transmit the underlying command output.

The HTTPS receiver and its network providers necessarily handle the connection's
source IP. Fluxo does not put it in the report, database or application request
logs. That does not mean a network provider processes or retains no security data.

## Installation identity

A UUIDv4 is generated randomly and stored at
`/var/lib/fluxo-install-reporting/id`, in a root-owned directory with private file
permissions. It is separate from Fluxo's database, administrator credentials and
execution/security identities. It is not a hash of a machine ID or IP address.

Existing installations first appear when their administrator runs an installer
with reporting support. Later runs reuse the same ID. No background process scans
older servers. Removing the ID or reinstalling the operating system can create a
new count; copying it into another VPS image can make two installations count as
one. Counts describe reported installation IDs, not verified unique people or
physical servers.

## Delivery and retention

One result is attempted after the installer's normal cleanup. Reporting uses
Python's standard library, verified HTTPS, a short deadline and no retries or
outbox. Failure to report never changes installation success/failure, rollback or
maintenance coordination. CI, guarded acceptance fixtures, forks, explicit local
or custom binaries and maintenance-registration commands do not send reports.
Missing Python, unsafe reporting files, connectivity failures, very early errors
and abrupt power/process termination can also mean no report is received.

Detailed attempts are kept for 30 days and removed by daily bounded cleanup;
missed cleanup runs can delay expiry. Installation IDs, their first/last reports,
last observed version and daily totals are retained for counting and trends.
The reporting dashboard is private. The last reported version is not a live
inventory or proof a server is still running; a failed upgrade never confirms that
the target version was installed.
