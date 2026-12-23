---
title: Runtimes
description: Install, inspect, configure, restart, and remove Fluxo server runtimes.
---

# Runtimes

The Runtime section controls server-wide software used by hosted sites. Runtime changes can affect every application using that service, so schedule restarts and removals carefully.

## PHP

### PHP package repository

New installations and normal installer upgrades prepare Ondřej Surý’s official Ubuntu repository at `https://packages.sury.org/php/` automatically. The internal review validates a private proposed APT configuration and preserves authenticated current packages before backing up and disabling recognized legacy PHP PPA entries. No separate switch confirmation is needed. Custom conflicts stop setup with an actionable error; **Runtime > PHP > Review repair** is available for exceptional or unfinished setups.

PHP packages continue to use APT; Fluxo panel releases still use the normal SSH installer and its published release channel. The PHP repository switch does not change how Fluxo itself is updated.

Repository setup does not install PHP packages, change PHP defaults, or restart applications. Run **Check for updates** afterwards, then review and confirm each branch update separately. Keeping both repositories enabled does not bypass a failing PPA: strict APT refresh still fails if either active source is unavailable.

The managed switch supports Ubuntu 22.04, 24.04 and 26.04 on amd64/arm64. It preserves unrelated repositories and priorities. Overlapping custom PHP pins require manual reconciliation so their restrictions cannot be silently overridden. A separate managed priority rule keeps existing Ubuntu PHP branches on the Ubuntu vendor family (Ubuntu, UbuntuESM and UbuntuESMApps) at priority 990; it does not force downgrades. Ambiguous mixed stanzas, unexpected signing policies, unsafe source files and unsupported layouts require manual reconciliation. Shared source files retain their ownership and permissions. Interrupted publication keeps a durable blocker; **Resume repository setup** reconciles the saved journal and refuses to overwrite operator edits.

Some PPA extensions have higher revisions than the new repository. Fluxo preserves an independent extension unchanged only when its original authenticated package archive has been retained and verified. The review identifies these extensions; they are included unchanged in both recovery sets. Core PHP still requires fresh active-repository metadata, and a later newer extension candidate follows the normal update path. Missing provenance, incompatible dependencies and actual downgrade requirements remain blockers. Retention does not establish an extension’s current security status.

A completed repository switch remains in place during PHP package repair or rollback. Existing valid retained recovery generations receive an exact, recorded policy-transition authorization; unrelated repository or pin changes still require reconciliation. Package rollback availability remains subject to complete verified archives and the existing acknowledgement rules.


The PHP page lists installed PHP-FPM versions and service state. You can:

- Install an available PHP version
- Removed PHP packages with retained configuration files appear as available to install, rather than as stopped runtimes. An incomplete FPM package, a missing executable or an unqualified custom FPM installation shows **Needs attention** and requires operator review.
- Set the default PHP version used for new sites
- Set the server CLI default
- Start, stop, or restart a version's PHP-FPM service
- Edit supported `php.ini` limits
- Remove an unused version

Each installed version has the existing three-dot action menu: **Update**, **Check for updates**, **Start/Stop FPM**, and **Remove**. **Restart FPM** remains directly accessible while FPM is running. Update is enabled only for a fresh, eligible package plan. It patches packages within that branch; it does not switch a site's PHP branch or change the site/CLI defaults.

On installed production servers, Fluxo checks all installed PHP branches once per day using one repository refresh. Opening the PHP page reads the stored result and does not refresh repositories. **Check for updates** runs an on-demand background check and reports the result through a toast. A repository failure is not treated as “no updates.” Checking only discovers packages; it does not inspect or stop application services. A current saved update can be reviewed immediately on navigation; the page reloads current version status without running another package check. Stale or failed saved checks require **Check for updates** before review. Selecting **Update** performs a separate installation review. New packages remain available if that review finds a service blocker; the confirmation shows a compact issue count with **Show details** for the complete diagnostics and **Review jobs** for scheduled-job blockers, and disables installation until a new review passes.

**Update** opens the normal confirmation modal with installed and candidate package revisions, affected sites and deduplicated service categories, plus a short downtime notice. Detailed runtime notes remain in the operation report. Applying runs in a separate systemd-supervised job and continues if the browser or panel restarts. Toasts show progress; available updates and unresolved failures also have persistent notices. Once a maintenance operation is accepted, its confirmation closes and conflicting PHP/Node actions stay disabled until its terminal status is confirmed. A temporary status-read failure does not turn an accepted start into a failed submission or enable a second start. Availability notices require a current saved update. Notifications remain visible on their destination page; only a redundant navigation button is hidden. Links to different views, query values or anchors remain available, along with dismiss and other non-navigation controls. Maintenance failure notices follow the same navigation rule. Dismissing an availability notice applies to that candidate package family; a newer revision can notify again.

Fluxo upgrades existing packages in the selected PHP branch. When an update from the approved Surý repository requires a newer `php-common` or `libpcre2-8-0`, the review includes the required shared package, its installed and proposed revisions, and the repository evidence. The same approved package set applies to installation and recovery. Fluxo checks whether other installed packages still permit a shared package rollback before stopping services. Other services using PCRE2 pick up the new library when they next restart.

Fluxo respects package holds and pinning, refuses removals, downgrades, new packages and unfamiliar repository transitions, and blocks unsupported or custom runtime configurations. Independently packaged extensions have their own revision numbers. Repository candidates may lag an upstream release, and Ubuntu backported fixes may leave the upstream PHP version unchanged.

For the approved Sury repository, authenticated package metadata establishes the provider, Ubuntu release and source package. Packaging labels can change without requiring an exact version-suffix allowlist. If an old installed revision is no longer available from the repository or a verified retained archive, Fluxo uses its recognized historical revision families for continuity; an unfamiliar installed build still requires review. After upgrading Fluxo to correct a package-check issue, run **Check for updates** to replace the stored result. This does not install PHP packages.

### Inspect PHP version details

Select **Version details** from an installed PHP version's action menu to see
its full runtime and package revisions and installed extensions. This view is
read-only. Use the normal update review for package changes; an upstream version
number alone doesn't establish which Ubuntu security fixes are installed.

### Consumers and draining {#managed-consumers-and-draining}

Fluxo can stop supported custom background processes using their recorded shutdown settings, and drain managed Queue Workers, Horizon and qualified Octane services automatically. Fluxo-generated Nightwatch agents also participate in automatic stop/restart, with exact command, interpreter, effective service and owned-listener checks. Nightwatch is a telemetry agent: monitoring pauses while it is stopped and buffered telemetry may be lost. Runtime checks verify its local process/listener, not remote authentication or event delivery. Queue and Horizon workers stop taking further work and finish work already in progress. New Redis jobs remain queued; the update does **not** wait for the queue to become empty. A reservation already in progress can race with shutdown. Qualified Octane services stop admitting new application work and drain existing requests and supported tasks.

Before changing packages, Fluxo prevents affected consumers from restarting and waits for their complete systemd process groups, including nested groups and Horizon descendants left by `fast_termination`, to become empty. Local process signals avoid broadcasting restart commands through shared Redis/cache. Fluxo does not force-kill work when its observation window expires; configured application job/request deadlines and native server shutdown deadlines still apply. A timeout retains recovery state instead of permitting package mutation. Originally stopped services remain stopped.

Commands, interpreter identities and shutdown support must pass inspection. Custom service overrides, uninitialized Laravel queue signal handlers and unsupported configurations require operator attention. Supported Fluxo-managed Laravel Scheduler entries stay configured and pause automatically for the actual PHP interpreter in their recorded command. New ticks are skipped while current tasks and background children finish naturally; missed ticks are not replayed. Fluxo does not send Scheduler tasks a stop signal. Admission resumes only after the recorded package goal and affected services pass verification. A failed or interrupted attempt keeps admission closed through Repair or Rollback.

### Custom background processes {#other-custom-artisan-commands}

<span id="custom-queue-workers"></span>

New maintenance reviews use each supported custom process's saved **Stop signal**
and **Stop timeout**. This covers direct `phpX.Y` or `/usr/bin/phpX.Y` scripts and
Artisan commands, including custom queue workers and long-running services such
as Reverb. It does not require an allowlist of Artisan action names or conversion
to a Fluxo feature. Commands must use literal unquoted arguments, run as `fluxo`
in their PHP/Laravel site's active application directory, and match the protected
service, package-owned interpreter and recorded process identities. Shell
wrappers, interpreter flags, custom lifecycle hooks and unsupported descendant
runtimes still require review.

Fluxo holds automatic restarts, sends the configured HUP, INT, QUIT or TERM signal
to the service group and waits for every process to exit.
The application decides how to handle that signal and in-progress work. The
recorded timeout bounds Fluxo's wait, within the operation's remaining budget
(Node operations have a 30-minute overall budget); it does not authorize a forced kill. A
process that ignores shutdown is named in the error and keeps maintenance paused
for recovery before packages or runtime files change. A configured SIGKILL is
not accepted for automatic maintenance. Queue, Horizon, Octane and Nightwatch
feature entries retain their specialised shutdown protocols.

Custom entries keep their IDs, commands, settings, enabled state and empty
`managed_kind`. Separate workers are never merged. Originally stopped instances
stay stopped; originally running instances resume after verification. A finite
resumed command may complete successfully rather than remaining active. Its
execution identity and verified completion are retained, so Repair cannot replay
it. Lost, failed or rebooted execution evidence requires review.

**Earlier pending maintenance keeps its approved shutdown policy.** A saved
`artisan_natural` attempt continues to wait without sending a stop signal; use
the application's documented graceful exit before repairing it. Previously
reviewed queue protocols also retain their original handler checks. Updating
Fluxo does not silently grant new signal permissions to an unfinished attempt.

During both PHP and Node maintenance, Fluxo retains short-lived systemd exit
results independently of the worker until execution or completion evidence is
saved with the generation. This also covers disabled services; it does not
enable them or start previously stopped instances. An interrupted worker leaves
the reference for reviewed recovery. Reboot still makes an unconfirmed
invocation uncertain; it never authorizes replay.

### Scheduler coordination and panel upgrades

Automatic Scheduler handling needs systemd 250 or newer with cgroup v2, normally available on Ubuntu 24.04 and newer. Existing exact Fluxo-generated minute entries migrate to a trusted launcher when the panel starts. They continue normal scheduling. For the qualified Ubuntu 24.04 cron `3.0pl1-184ubuntu2` and standard PAM/unit configuration, Fluxo verifies replacement-trigger receipts and natural completion of earlier cron work without restarting cron or the VPS. The installer also establishes the supported old manual-Scheduler boundary before stopping the panel. A busy or unverified migration blocks PHP installation while ordinary scheduling continues; check for updates remains available. Newly created managed entries are tracked immediately. Supported application jobs can use their own commands and schedules through the guarded scheduled-job dispatcher described below; unsupported hosts retain their existing behavior and require a manual maintenance plan. External cron, SSH commands and other process managers are not held by this workflow: coordinate their pause before maintenance so they cannot start competing work. Fluxo defers its own conflicting deployments while PHP recovery remains pending.

If installation reports **Earlier manual Scheduler runs need verification**, use
`sudo /usr/local/bin/fluxo scheduler-verify-panel` from SSH with a release that
provides this command, then open a fresh PHP update review. This performs the
same exclusive-admission and natural panel-work drain used by the installer,
without reinstalling packages or restarting services. It records only the manual
Scheduler boundary; cron reload receipts, earlier cron jobs, backend identity,
and PHP recovery holds still have to pass their own checks. See [CLI recovery
and diagnostics](/reference/cli#scheduler-verification-and-diagnostics) for
custom data directories, unsupported panels, and older-release repair guidance.

Cronie is supported for automatic legacy migration on Ubuntu 24.04 with the qualified `1.7.1-1` amd64 package and standard service/PAM configuration. Fluxo preserves the existing provider. It does not replace Cronie with cron, restart the engine, or require a reboot. Other package revisions, custom units/PAM chains and architectures without runtime acceptance retain ordinary scheduling but can block automatic legacy maintenance. New tracked launchers use the shared systemd admission path.

An earlier unsuccessful provider check can recover automatically after qualification succeeds. A recorded backend identity change remains blocked until its earlier execution domain is accounted for; a currently idle replacement daemon is not proof that earlier jobs finished. **Processes > Scheduler** shows engine status separately from each file's configuration status. Neither badge claims the Laravel application completed its work successfully.

The root-owned Scheduler journal and dispatcher are stored independently at `/var/lib/fluxo-scheduler`, with an initialization anchor alongside that directory. Each invocation runs as `fluxo` in its own systemd cgroup, including background descendants. Root launches only this fixed managed command; application code never runs as root. Manual **Run now** uses the same gate for managed entries. Supported non-root custom jobs use the separate guarded scheduled-job dispatcher; unsupported root/custom execution retains its ordinary path and can block maintenance.

Backend migration evidence is retained separately in `backend-proofs.json` and its initialization files within that directory, so already-running older helpers cannot discard it. Back up the whole directory and its external initialization anchor together. Do not remove a journal, proof or marker to bypass a blocker. Once this evidence is established, restoring a panel that lacks scheduler support level 3 is refused.

Installation inventories scheduling providers before APT changes. Upgrades preserve the provider and its enabled/disabled/masked state. A genuinely fresh server with no provider or pre-existing schedules receives Ubuntu cron; if installing a provider would activate existing work, installation stops for operator review instead.

Panel upgrades acquire the PHP lifecycle lease before stopping the old panel, then hold it while taking/restoring their database and cron snapshots and checking the new panel. An interrupted installer can leave a durable upgrade marker; retry the installer to reconcile it. Scheduler history is preserved rather than rewound with the panel database. Automatic restoration of a panel binary that cannot understand established Scheduler coordination is refused, and the installer retains its recovery snapshot. This restriction concerns panel binaries, not the separately reviewed PHP package rollback.


### Octane qualification

Automatic maintenance requires the Fluxo-managed launcher and the qualified application/native combination. A version string alone is insufficient; Fluxo checks the Composer reference, selected source hashes and native runtime identity against its [bundled compatibility manifest](https://github.com/FabioTECH1/fluxo/blob/main/internal/services/octaneruntime/compatibility.json).

| Backend | Qualified scope |
| --- | --- |
| Swoole | Laravel Octane 2.22.0 at Composer reference `c49ff458e94bf14b382f6414c6b9ddb39ac82b28`, matching source hashes, and packaged Swoole 6.2.3. OpenSwoole, alternate launchers and unsupported custom launch options are excluded. Existing supported request/task deadlines remain effective. |
| RoadRunner | Laravel Octane 2.22.0 with the qualified source hashes and official RoadRunner 2025.1.15 Linux amd64 binary, verified by size and SHA-256, with an empty `.rr.yaml` and the normal qualified worker invocation. Other architectures/builds and custom configurations require manual maintenance. |
| FrankenPHP | Its embedded PHP interpreter is not replaced by the selected APT PHP branch. Active FrankenPHP consumers are not supported by this automatic workflow and block it. |

The Swoole extension itself must remain unchanged during this PHP patch: extension package-version changes and rebuild changes are blocked. Fluxo also binds the actual native library inside retained package archives to the inspected library, so unchanged metadata cannot authorize a different native payload.

Legacy Octane instances need a controlled full restart after traffic drains, using the managed integration installed through **Enable**. A worker reload is insufficient. Fluxo does not silently migrate a running legacy instance. Failed enablement can retain a protected cleanup state; resolve it before editing or deploying that site. See [Troubleshooting](../reference/troubleshooting#octane-maintenance-and-failed-enablement).

### Recovery and retained packages

Before consumers stop, Fluxo normally downloads and verifies the complete authenticated previous and target package sets. If verified previous packages are unavailable, proceeding requires the explicit **without package rollback** acknowledgement. That acknowledgement does not bypass target-archive verification, and downloads can still fail before draining starts.

Use **View report** for the current operation. New operations offer reviewed **Repair** and, when available, **Roll back PHP packages**. Repair can finish service activation or replay only the exact recorded package set when package state requires it. Rollback is a separate manual confirmation that restores the retained previous package revisions and may reintroduce vulnerabilities fixed by the update. Neither action is an automatic fallback. Current configuration is preserved; these actions do not restore configuration archives, application files, databases, Redis or completed jobs.

Rollback remains available after a successful update so you can respond to an application problem discovered later. The dashboard offers only the latest update attempt per PHP branch; it does not build a list of older rollback targets.

Recovery archives live under the Fluxo data directory. After a newer forward update on the same branch passes package and service verification, Fluxo removes recorded package payloads from older completed updates. The latest package sets remain, together with anything required by unfinished recovery or retained installer database snapshots. If the newer update was allowed without rollback files, Fluxo also keeps the preceding complete rollback set; that older set does not become an eligible dashboard rollback target.

Cleanup preserves manifests, configuration backups, operation history and repository recovery catalogs. It defers while maintenance is active or recovery is unresolved, and leaves unknown files or uncertain evidence untouched. Cleanup errors are logged separately from update success. Bounded cleanup runs after successful maintenance and retries after startup and hourly; several passes may be needed. Each operation's unique archive set remains limited to 2 GiB, with free-space and inode checks. Monitor disk usage: protected evidence and metadata can still accumulate. Local retention is not an off-server snapshot or a guarantee that packages remain recoverable forever.

Updates may interrupt requests during installation and activation. Package installation can succeed while runtime verification fails. Verification checks package revisions, process adoption, FPM request handling and qualified service transport/process health, not every application route. **Retry service verification** remains only for legacy reports and never reinstalls packages; use reviewed **Repair** for the new recovery workflow.

From a persistent maintenance warning, open **View error** to see its next step. **Review repair** opens the existing confirmation for that exact pending attempt; it does not start repair. **Check for updates** is offered for a failed check or preflight when no unresolved recovery needs attention. It only refreshes discovery. The error stays open if the check or repair review fails, and conflicting actions remain disabled while maintenance is running. The same actions are available from Node.js operation details.

There is no automatic or scheduled installation, server reboot, or automatic rollback. Persistent service holds and admission blocks survive interrupted maintenance and require recovery; do not remove them manually to make the panel appear ready. Retain a tested server recovery path: site backups do not restore operating-system packages. See [Troubleshooting](../reference/troubleshooting#php-patch-updates).

Existing sites keep their selected PHP version when the default changes. PHP removal is a server-wide package operation, so manually migrate and test every dependent site before removing a version.

Site commands and managed deployment scripts use version-specific PHP and Composer variables, avoiding accidental use of the wrong CLI version.

## Node.js toolchain

### Update details

PHP and Node.js availability notices open **Show details**, including on their
runtime page. Details use the saved discovery: installed and offered versions,
bundled npm for Node.js, and exact package revisions and sources for PHP.
Same-upstream PHP rebuilds show **Package revision update**; extension-only changes
are listed separately rather than presented as a new PHP release.

Official target-release highlights, date and source link appear when available.
They cover the target release, not every skipped version. A Security label requires
explicit upstream security information. Missing notes do not block a supported
update or change its eligibility. Opening details does not refresh APT.
**Review update** always opens a fresh guarded installation review; it never starts
installation. Existing rollback acknowledgements and maintenance checks still apply.

### Node.js updates

A fresh successful check shows the installed version with **Up to date**, or the
installed and available versions with **Show details**. **Check for updates** and
the blue **Update** control stay together in the card header. A retained eligible
rollback target appears separately as **Previous version** and **Review rollback**. Failed, stale or unavailable results show their status instead.
APT-to-Fluxo conversion is presented as a separate migration.

Maintenance failures remain visible on the runtime page after reloading. **Review details** expands the full error; the completion toast can also open its full message without navigating away. Activity records short action/outcome summaries, including failed and interrupted attempts, while detailed diagnostics remain with the operation. Historical Activity rows are displayed concisely without rewriting their stored records.

After restarting a verified Laravel queue/Horizon worker, Node maintenance waits within its existing readiness deadline for the application's graceful signal handlers to initialize, then requires the normal stable health checks. It does not signal an uninitialized worker before draining or treat a readiness timeout as success. Other process, runtime, listener and hold-validation failures remain fatal.

Use **Check for updates** and **Update** on Runtime > Node.js to maintain the currently installed, supported LTS major. Node.js 24 stays on 24.x; changing major versions is a separate operation. Checks run daily on installed production servers and never install anything automatically. Opening the page reads the stored check. A failed or stale check does not authorize an update or mean that no update exists.

Updates require the active Node executable and its npm/npx links to belong to Fluxo. An external Node installation is not eligible merely because Fluxo manages Bun or Corepack. Initial verification compares the installed tree with an authenticated official release; modified global packages, shadowed commands, unsafe permissions or changed release files can require manual repair.

The confirmation shows exact Node.js/npm versions and affected applications. Fluxo verifies a signed official checksum manifest against its bundled reviewed public keyring, downloads and validates the exact archive, and retains the previous runtime. Unknown or expired signing keys and a stale support policy require a trusted Fluxo release update. The release index cannot prove that an upstream server has not replayed an older valid release; availability describes the latest eligible release found by the successful check.

Older Fluxo installers could install Node.js through APT. A **Ready** toolchain means its commands are usable, not that the Node updater owns its files. For the standard root-owned NodeSource APT layout, a successful check offers **Review migration**. Review the exact existing Node/npm and package revision, signed official same-major destination and affected domains, then explicitly select **Migrate and verify**. An equal-version migration is allowed; a major change or downgrade is not. Custom wrappers, alternative installations, unsafe permissions and changed package-manager contracts require manual attention rather than automatic adoption.

The review shows a short issue summary when maintenance is blocked. **Show details** retains every diagnostic; **Review jobs** opens Scheduler when scheduled jobs need attention. Routine pause and rollback information is under **Maintenance details**. Resolving a job's configuration still requires a fresh maintenance review; opening details does not repair or enable jobs.

Migration leaves APT package files, repositories and selections unchanged. It selects the official release using Fluxo's command links, preserving Corepack/pnpm/Yarn/Bun. The original APT runtime is an approved local baseline, not a signature-certified official archive. A durable journal records each command-link change; native APT/dpkg locks exclude package transactions during the switch and verification. The same application coordination, stopped/enabled intent, health verification and automatic rollback rules apply. Migration rollback restores the exact original command links and toolchain receipt to select the unchanged APT runtime. It never replaces package-owned files with copied bytes.

A worker interruption or reboot releases native package locks. Reviewed recovery revalidates the retained APT package, Node/npm payload and native dependencies. If an administrator or an external package operation changed that baseline, migration recovery stops with an explanation and retains any maintenance holds; exact APT rollback then requires operator attention. The target is reauthenticated against current Node signing keys. A later ordinary Node update supersedes the migration recovery point. The demo supports the simulated legacy flow at `/demo/runtime/node?node_source=legacy`; demo actions do not change a server.

Only Node.js and its bundled npm/npx change. Corepack, pnpm, Yarn and Bun keep their versions and must still run afterward. Application files, dependencies, lockfiles and build output are not rebuilt. Static files keep serving, while subsequent builds—including PHP asset builds using Node—use the selected release. Compatible existing managed Node installations and approved runtime selections are preserved by toolchain repair and the Fluxo installer; build pins seed a new installation rather than forcing an existing runtime to another major.

Allow for an interruption while affected server applications stop and restart. Stopped applications stay stopped. Fluxo supports its generated single-instance Node application services when it can identify their runtime processes and assigned listener. A Bun package-manager selection alone does not prove that a service uses only Bun. Generated Bun applications also stop and restart: their code can launch Node later, even when no Node child exists during review. Fluxo verifies the same root-managed Bun executable and version, drains the complete service cgroup, and checks any Node children against the selected Node release. Stopped Bun applications stay stopped, including after reboot. Bun itself is not updated. Custom commands, service overrides, unqualified background processes, custom cron entries, unqualified Scheduler dispatchers and observed Node processes outside supported service groups block automatic maintenance. Qualified managed Scheduler work shares admission with the updater, including detached descendants; refresh an old dispatcher with the current installer first. External SSH, cron or process-manager actions must cooperate with maintenance; Fluxo cannot prevent arbitrary root actions.

Accepted updates run in a separate systemd worker with a persistent operation history. Closing the browser or restarting the panel does not cancel the worker. Fluxo coordinates deployments, site commands and runtime changes through the existing host lifecycle lock. Persistent service overrides prevent automatic restart or boot activation during interrupted maintenance. Fluxo does not force-kill an application to finish an update; an application that cannot stop safely remains held for recovery.

Verification requires a stable managed process group, its ownership of the assigned TCP listener, and adoption of the selected Node binary. This checks process and connection health, not application business behavior. Check important routes and jobs after maintenance. Neither same-major updates nor process health checks guarantee compatibility with every native dependency or application engine requirement.

If activation fails, Fluxo attempts to restore and verify the retained previous release. A verified rollback is reported as an update failure with restoration, not an update success. An incomplete rollback or interruption keeps conflicting changes paused and exposes **Review repair** and **Review rollback**. Repair completes the recorded target; rollback restores the recorded previous release. Both require a fresh review and explicit approval, and refuse changed application or runtime evidence. Rollback remains available after success until a later update supersedes that recovery point. This initial implementation retains referenced release trees without automatic cleanup.

Recovery can review a known app that has failed, is starting/stopping, or is running without its assigned listener. The review shows its current state and preserves whether it was running or stopped before the original update. Fluxo safely drains its identified processes, activates the chosen retained release and verifies health before releasing maintenance holds. Changed service definitions, unknown Node executables and ports owned by another process still block recovery. A process that cannot drain safely keeps the hold and reports the stopping failure.

The scheduled-work check includes every Fluxo cron, including global jobs and records without a valid site. Supported ordinary application jobs running as `fluxo` or `www-data` acquire the shared maintenance lease before launching and retain it until their complete local execution domain exits. Names and valid schedules do not determine eligibility. Site jobs bind to the current deployment directory; the existing qualified Laravel Scheduler contract retains its actual PHP interpreter branch. Manual **Run now** follows the same admission rules. Review lists the exact scheduled-job contracts; changes require a fresh review.

Fluxo also coordinates its exact generated **System Cleanup**, **Renew SSL Certificates**, and **Update Composer** root commands through fixed dispatchers. Root ownership or a familiar job name does not authorize an arbitrary command. The initial supported profiles require qualified Ubuntu APT, Certbot/Python/webroot configuration and packaged nginx reload behavior, or the release-approved Composer PHAR and qualified PHP CLI without project/global plugins. Custom hooks, plugins, executable overrides and unrecognized implementations are refused. Distribution payload checks trust the administrator-protected installed dpkg database; they do not independently certify a new distribution archive.

Reviewed conditional Nginx deploy hooks may select an exact Certbot lineage or a literal lineage basename (`*/example.test`) before running only `/usr/sbin/nginx -t && /usr/bin/systemctl reload nginx`. The quoted `${RENEWED_LINEAGE:-}` empty fallback is supported; other defaults, substitutions, extra commands and broader patterns still require review. Basename/empty-fallback forms require the `nginx-conditional-v2` optional helper capability. The normal same-release installer refreshes older helpers through the archived transition when needed; original hooks, helpers and history remain preserved, and real cron acknowledgements are still required. Existing v1 hooks keep their original capability requirement.

The initial cleanup profile permits an empty autoremove plan and cache cleanup. A nonempty package-removal/script plan is reported as blocked before package changes; this is not a general unattended package-removal engine. Unsupported future code/configuration cannot execute through an adopted dispatcher. With no unresolved invocation, that future job refusal alone does not prevent Node/PHP maintenance: future ticks still need the shared lease and fresh admission checks.

Startup replaces supported existing triggers only after saving exact database, schedule, command, provider and retained-helper provenance. Actual cron acknowledgement and natural completion of earlier provider work are required before maintenance. Missing triggers are not recreated by reconciliation, independent duplicate jobs are not merged, and deleted guarded defaults are not silently recreated. Registration does not run a job.

Guarded scheduled-job state and retained helpers live under `/var/lib/fluxo-system-tasks`. After an interrupted invocation, maintenance remains blocked until its execution domain and supported external effects can be verified. As root, run `FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo /usr/local/bin/fluxo system-task-reconcile` with the actual absolute data directory if different. This records an unknown/interrupted outcome without replaying the invocation; changed protected inputs can still require operator repair. It also completes an interrupted empty initialization only when its durable pre-effect intent survives. For an orphaned registration left by failed creation, it publishes only the exact saved guarded trigger to establish real cron acknowledgement/natural drainage, then revokes it; the absent database record and its application command are never recreated or run. A reload checkpoint can require waiting for the next cron minute and repeating reconciliation. Missing historical journals are refused rather than reset. `system-task-diagnostics` performs read-only qualification of the three built-in root profiles. Installer rollback refuses an older panel binary that cannot understand established guarded-job state.

This contract covers ordinary local process descendants. External cron, SSH/remote work, delegation to another service manager and arbitrary root actions still need an explicit maintenance plan; the dispatcher does not certify those execution domains. Application children cannot use the local system/user service-manager sockets exposed by their host namespace. Unknown root commands, orphaned site bindings, modified triggers and unresolved execution evidence remain explicit blockers.

Every recorded background process is checked, including stopped, global and orphaned records. Alongside generated Node/Bun services, positively qualified PHP consumers can participate: managed Queue/Horizon/Nightwatch/native Octane, qualified direct custom PHP scripts and Artisan commands, including independent queue workers. Both custom and managed queue entries remain independent; no adoption, deletion or feature change occurs. The review lists exact commands, PHP versions, instances, protocols and original running/stopped/enabled state. PHP interpreters, packages and FPM remain unchanged; only these background consumers pause because they can launch Node later. Unqualified Python/PHP/wrapper/unknown services still block with their daemon ID, name and kind. Stopping alone cannot establish a safe lifecycle contract.

A missing scheduled-job file is different from a verified retirement. Cron may
still hold a cached command, and absence does not tell Fluxo whether the job
should run. A database row without matching registration and retirement evidence
therefore remains a review blocker. Fluxo preserves it rather than enabling or
deleting it automatically. A previously guarded job with confirmed retirement,
no trigger and settled execution can participate as inactive; maintenance does
not re-enable it. Review its intended state in **Processes > Scheduler** before
changing a missing or modified configuration.

Qualified Queue/Horizon workers use their verified graceful shutdown.
Nightwatch monitoring pauses and buffered telemetry may be lost. Supported
Octane services use their verified native master shutdown and deadlines.
New reviews of qualified custom PHP processes use their saved stop signal and
timeout, as described in [Custom background processes](#other-custom-artisan-commands).
Earlier pending reviews retain their original authority: an `artisan_natural`
review still waits for natural exit without sending a signal. A timeout retains
recovery holds; it does not authorize a forced kill or a runtime switch.

After an owned restart, Node.js maintenance allows Nightwatch time to bind its
managed listener within the existing 45-second readiness window. A missing
listener never counts as healthy: its verified controller and correctly owned
listener must pass the stability checks. Cancellation or a persistent absence
keeps recovery holds; a foreign listener or provenance/configuration error
still fails immediately.

Busy workers may keep launching job subprocesses during verification. Their controller and native serving processes must remain healthy and stable, and every observed Node child must use the selected release. Normal job turnover does not require an idle queue.

Originally running qualified custom PHP commands resume once after activation; stopped instances remain stopped. Durable boot/start identity and successful completion evidence survive repair, rollback and hold cleanup. A completed command is never replayed by recovery. Unconfirmed, failed, replaced or rebooted arbitrary invocations require application-outcome review and keep recovery pending. Restoring Node alone does not justify a successful rollback when a consumer outcome is uncertain. This does not take FPM down or certify arbitrary web requests or external commands which launch Node; those remain outside the coordinated background-consumer boundary.

Each new review uses the current consumer policy. Older reviews must be renewed. Recovery of an older generation that exempted Bun captures a fresh managed Bun receipt and full service-coordination plan, saves that evidence separately from immutable history before mutation, and preserves the original running/stopped intent. The Bun app restart is disclosed before approval; unknown or changed Bun executables fail closed.

Recovery requires access to official Node.js downloads. Both original exact releases are reauthenticated with the current bundled keys, and their archive checksums and complete trees must still match the recorded versions. Refreshed proofs are saved separately from the original history. Adding keys or updating keybox metadata does not discard a retained recovery point; removed, revoked or expired signers are rejected unless the official release is reauthenticated by a currently trusted signature for the same archive. Neither trust metadata nor a release is silently substituted. Review and worker preflight verify both activation paths before stopping applications; authentication or proof-save failure leaves a previously completed generation and its running apps unchanged. An existing unresolved generation retains its earlier holds. Normal panel upgrades may carry new trust data after maintenance has completed; pending operations and barriers still block the installer.

Runtime rollback does not restore application files, databases, Redis or jobs. Older runtimes may restore vulnerabilities. Interrupted or manually changed systems can still require operator repair. Use a current installer: older Fluxo binaries which cannot preserve runtime approvals and journals are rejected by the current installer after this feature has been used.

The Node.js page presents one grouped toolchain, not six unrelated services. It reports:

- Node.js and its binary path
- npm
- pnpm
- Yarn
- Corepack
- Bun
- Missing components and the minimum supported Node.js version

Fluxo requires Node.js `22.13.0` or newer and all listed package managers before Node site creation is enabled.

**Install toolchain** installs a compatible Node.js LTS release and the package-manager tools. **Repair toolchain** fills missing or incompatible components for servers that already had Node.js. Legacy Fluxo installations can use Repair to add pnpm, Yarn, Corepack, and Bun without recreating sites. Fluxo checks the required Ubuntu packages first and avoids an APT refresh when they are already installed; when packages are missing, installation is noninteractive and uses bounded lock and command waits.

Release builds bind architecture-specific Node.js and Bun hashes plus Corepack, pnpm, and Yarn package integrity values into the Fluxo binary. Runtime installation verifies those values before activation and durably snapshots the previous Fluxo-managed binaries, links, state, and Corepack selection. Ordinary failures restore immediately; after a process or machine interruption, Fluxo restores the snapshot on startup before serving the dashboard.

Fluxo reserves `/opt/fluxo` for root-owned runtime files. Its directories and executables remain readable and executable by the `fluxo` account but must not be recursively assigned to that account. User-owned package-manager state belongs under `/home/fluxo`. Installation verifies both ownership boundaries and runs every advertised tool as `fluxo` before activation.

**Restart applications** restarts Node.js and Bun application processes managed by Fluxo; it does not restart a single global Node daemon because Node itself is an executable, not a server service.

**Remove toolchain** is available only when Fluxo owns the installation. It refuses removal while Node.js sites still depend on it and does not delete externally managed installations, site files, or package caches.

Fluxo does not install or operate PM2, Forever, or Nodemon. Applications using an external process manager do not participate in Fluxo's restart, health-check, or upgrade rollback workflow.

Installed package managers consume disk space but no idle RAM. RAM is used when their commands or hosted applications are running.

## Python application support

The Python page groups the components required to host Python sites:

- Ubuntu's system `python3` and its version
- `venv` and `ensurepip` support for isolated site environments
- pip availability
- Fluxo's release-pinned and checksum-verified uv binary

Fluxo requires Python 3.10 or newer. **Install app support** checks the installed Ubuntu prerequisites and adds missing packages; it skips APT entirely when they are already present. A missing dependency can require Ubuntu package updates. A compatible existing Python interpreter and externally installed uv are reused. Fluxo installs or repairs its release-pinned uv when needed, without replacing an externally managed copy. An incompatible interpreter refuses before package work rather than being silently replaced. **Repair app support** fills missing components.

Every Python site gets its own `.venv` when deployed; packages are not installed globally. **Restart apps** restarts all Fluxo-managed Python site processes. **Remove app tools** is refused while Python sites exist and removes only Fluxo-managed uv files. Ubuntu's system Python, shared packages, application files, and site virtual environments remain untouched.

The Python interpreter and command-line tools use storage but no idle RAM. Each running Gunicorn, Uvicorn, or custom application process uses RAM according to the application and worker configuration. See [Python sites](../sites/python.md) for presets, dependency handling, and deployments.

## Nginx

Open **Runtime > Nginx** to see the service status, configuration path, on-disk binary version and package updates.

- **Stopped** or **Failed** — Select **Start Nginx** and confirm. Fluxo checks the configuration before starting the service. If validation fails, correct the reported problem and try again.
- **Running** — Select **Reload Nginx** to validate and apply configuration changes without restarting the service.
- **Busy** or **Status unavailable** — Select **Check status** to refresh the service state.

The version on disk can differ from the version serving requests. Running-binary adoption remains **Not verified**.

### Check for package updates

Select **Check for updates** to refresh APT metadata and inspect the package
owning the binary, such as `nginx` or `nginx-core`. Comparison uses Debian package
versions, including epochs and Ubuntu revisions, under the server's configured
repositories and effective policy. Holds, pinning, unavailable candidates and
manual or modified binaries are reported explicitly.

Production servers also check about **every 24 hours**, even with the dashboard
closed. After startup, discovery waits two to five minutes and reuses a recent
saved result. Busy maintenance defers discovery for five minutes; failures retry
after an hour. Opening or polling the page does not refresh APT.

The page shows installed/candidate versions and the last successful check.
Failed checks preserve previous results as stale, with the error and original
timestamp. Results older than 24 hours are stale, not proof that Nginx is current.

An available update offers **View instructions**. Dismissing the notice hides
that candidate; a changed candidate, installed package or source policy can show
it again. After an SSH upgrade, use **Check for updates** to refresh installed
information. Ubuntu's separate restart-required notice is not dismissed with it.

### Install and activate over SSH

Fluxo provides instructions but does not install Nginx packages or change
repositories, modules or holds.

1. Open **View instructions** for commands using this server's package and
   offered revision.
2. Refresh metadata, inspect `apt-cache policy` and `apt-mark showhold`, then
   review the `apt-get --simulate install --only-upgrade PACKAGE=REVISION`
   transaction. Replace `PACKAGE` and `REVISION` with the displayed values.
3. Proceed only after reviewing dependency and configuration changes. APT may
   restart services during installation; plan for interruption.
4. Validate configuration before deliberately restarting Nginx:

```bash
sudo nginx -t && sudo systemctl restart nginx
sudo systemctl status nginx --no-pager
```

Check your hosted sites afterwards. A configuration reload does not establish
that running processes adopted a new binary; Fluxo's package check verifies the
installed package only. For manual/unsupported installations or a failed
`nginx -t`, review the reported error over SSH before making more changes.

## Database engines

The database runtime page reports MariaDB/MySQL, PostgreSQL, and Redis status and versions. Missing supported engines can be installed from the dashboard. Installed services can be started, stopped, or restarted.

Stopping an engine immediately affects every application using it. Database engine removal is intentionally different from deleting an individual application database.

## Go {#go}

<span id="laravel-go"></span>

Use **Runtime > Go** to inspect installed compilers, install a supported
version, check it, and review updates or removal. Managed versions live under
`/opt/fluxo/go-toolchain`. A fresh installation can select the release-pinned
compiler with `--go`.

The **Versions** table identifies the server default and compilers that need
attention. The default applies to new sites; it doesn't change existing sites
or their running binaries. Creation preselects a usable default and offers
healthy managed alternatives. A configured or PATH-based external compiler
remains distinct from a managed installation, even if their version numbers
match. Fluxo doesn't remove an externally managed compiler.

To change a site's compiler, open **Settings > General**, choose **Go version**,
and review the change. The selected compiler must satisfy the project. It
applies on the next deployment. Updates retain the earlier compiler and the
site's recorded selection for explicit migration or restoration; removal refuses
while a managed reference still needs the compiler.

<span id="inertia-server-side-rendering"></span>

See [Laravel Go sites](../sites/laravel-go.md) for creation, builds, and
[Inertia SSR](../sites/laravel-go.md#enable-inertia-ssr). See [Failures and rollbacks](../deployments/failures-rollbacks.md) for
historical compiler identity requirements.

## Rust

Use **Runtime > Rust** to install, inspect, check, select defaults, and remove
managed Rust versions. Each version contains rustc, Cargo, and the native
standard library for Linux amd64 or arm64. Fluxo verifies detached OpenPGP
signatures and component SHA-256 checksums against Rust distribution manifests
from `static.rust-lang.org`. Versions live under `/opt/fluxo/rust`.

### Install a compiler

1. Open **Runtime > Rust** and choose a version.
2. Review the operation, including missing GNU linker prerequisites.
3. Start installation and wait for the version to report ready.

A fresh Fluxo installation can select the pinned compiler and linker with
`--rust`. On an existing server, Runtime checks Ubuntu's `gcc`, `libc6-dev`, and
native startup files. If prerequisites are missing, its review lists the exact
additive package transaction. Plans that remove or change installed packages
are refused. Finish pending system package maintenance before retrying.

The Runtime transaction checks the installed Ubuntu series, authenticates the
archive index and selected package bytes against the bundled Ubuntu signer
fingerprint, and verifies its APT hook configuration. Enabled Fluxo
package-cleanup jobs must have an acknowledged guarded trigger and a
retained helper that supports Rust package custody. If the helper needs
refreshing, use the existing execution-compatibility workflow before retrying
the linker installation.
A supervised service owns the transaction independently of the web panel.
Preparation checks its deadline before handing work to native package tools.
An interrupted transaction with an uncertain package or post-install hook
result requires review before Fluxo runs further package maintenance. Fluxo
does not repeat the transaction automatically.

### Choose defaults and site versions

The first ready compiler becomes the default for new sites and is preselected
during creation. Later installations preserve it; use **Set as default** to
change it. An older installation with exactly one ready compiler and no saved
default uses that compiler automatically. With multiple versions and no default,
choose one explicitly. Existing site selections stay unchanged.

To change a site, open **Settings > General** and review **Rust version**. For
an existing checkout, review and apply resolve the selected app with its lockfile
and locally cached dependencies. Missing cache data requires an ordinary build
or dependency preparation before review can finish. The saved version applies
on the next deployment, without restarting the running application immediately.

Default, site-pinned, and deployment-recovery versions are retained. If removal
is refused, review the reported references rather than deleting compiler files.
See [Laravel Rust sites](../sites/laravel-rust.md) for project requirements,
[Environment](../site-management/environment.md#laravel-go-and-rust) for managed
values, and [build capacity](../getting-started/requirements.md#build-capacity)
for resource planning.

Unpublished development candidates used provisional Rust database tables.
Incomplete or incompatible experimental schemas are refused. Preserve those
databases with their matching builds.
