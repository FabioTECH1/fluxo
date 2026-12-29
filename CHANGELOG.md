# Release notes

## [v0.4.75](https://github.com/FabioTECH1/fluxo/compare/v0.4.74...v0.4.75) — 2026-12-29

Improved error reporting, dashboard health checks, and scheduler recovery during installations and updates.

## [v0.4.74](https://github.com/FabioTECH1/fluxo/compare/v0.4.73...v0.4.74) — 2026-12-27

Update fixes and improvements

## [v0.4.73](https://github.com/FabioTECH1/fluxo/compare/v0.4.72...v0.4.73) — 2026-12-24

Compatibility improvements, enhanced error reporting, and bug fixes.

## [v0.4.72](https://github.com/FabioTECH1/fluxo/compare/v0.4.71...v0.4.72) — 2026-12-22

### Update Fluxo from your dashboard

- Check for updates, read release notes and install new versions from Settings → System → Fluxo Updates.
- Track update progress and reconnect automatically when Fluxo restarts.
- Updates continue even if you close your browser.

If you’re running v0.4.71 or earlier, upgrade through SSH once to enable dashboard updates.

## [v0.4.71](https://github.com/FabioTECH1/fluxo/compare/v0.4.70...v0.4.71) — 2026-12-22

### Added

- Start a stopped or failed Nginx service from **Runtime > Nginx**. Fluxo validates the configuration before starting the service and confirms that it is running. Running services still offer **Reload Nginx**.

### Fixed

- Prevent a leftover traffic monitoring socket from blocking Nginx startup after a reboot. Fluxo migrates the old listener configuration during startup.
- Keep temporary configuration links out of Nginx checks during site, panel domain and phpMyAdmin changes.
- Show a clearer warning on Overview when Nginx is offline and cannot reload.

## [v0.4.70](https://github.com/FabioTECH1/fluxo/compare/v0.4.69...v0.4.70) — 2026-12-18

### Fixed

- Finish interrupted installer setup through the direct dashboard when the saved panel domain was already unhealthy. The installer preserves the configured domain and still verifies the running Fluxo version.
- Wait for verified cron work to finish during background task setup before continuing the upgrade.

## [v0.4.69](https://github.com/FabioTECH1/fluxo/compare/v0.4.68...v0.4.69) — 2026-12-18

### Changed

- Review required updates to `php-common` and PCRE2 alongside PHP updates from the approved Surý repository. Fluxo shows the shared package revisions and affected services before you confirm.
- Check whether the saved shared packages can still be restored before stopping services for a PHP rollback.

### Fixed

- Keep **Review update** disabled while PHP installation checks run. If earlier scheduled jobs are still finishing, retry from the same dialog with **Review again**.
- Recover upgrades on Ubuntu 24.04 when Cronie still uses a replaced PCRE2 library. The installer waits for scheduled jobs, restarts Cronie once, and verifies the replacement before continuing.

## [v0.4.68](https://github.com/FabioTECH1/fluxo/compare/v0.4.67...v0.4.68) — 2026-12-18

### Changed

- Allow 25 minutes for Laravel Go deployments, including checkout, build, and activation.
- Select an AWS region when adding an S3 backup destination.
- Copy the site domain using the icon beside it in the **Delete Site** confirmation.

### Fixed

- Retry Sigstore trust-data requests over IPv4 when the verifier fails to initialize. Fluxo verifies the release signature and build identity before installation.
- Retry upgrade checks automatically while a scheduled job finishes. Installation continues once Fluxo verifies the job and its child processes have exited.
- Show the installed Fluxo version after a temporary dashboard connection failure, with automatic retries.
- Preserve quoted arguments in site commands such as `php -r`.
- Show the Laravel Rust Scheduler as enabled after saving, while cron confirms the job in the background.
- Restore page scrolling after you leave a page with an open dialog or close overlapping dialogs.
- Keep the queue worker dialog above sticky navigation and align its connection warning with **Check again**.

## [v0.4.67](https://github.com/FabioTECH1/fluxo/compare/v0.4.66...v0.4.67) — 2026-12-10

### Fixed

- Update Node.js alongside supported Laravel Go and Rust sites. Fluxo coordinates Laravel Go services that use local server-side rendering and restores each service's previous running or stopped state.
- Keep Node.js update reviews valid when only a certificate renewal notice changes. If an application or scheduled job blocks the update, Fluxo shows the reason.

## [v0.4.66](https://github.com/FabioTECH1/fluxo/compare/v0.4.65...v0.4.66) — 2026-12-10

### Fixed

- Wait for the dashboard to respond after a restart before checking the service environment. This prevents the installer from rolling back an upgrade while Fluxo is still starting.

## [v0.4.65](https://github.com/FabioTECH1/fluxo/compare/v0.4.63...v0.4.65) — 2026-12-10

### Added

- Receive alerts for failed deployments, scheduled backups, and Let's Encrypt renewals through email, Telegram, Slack, or Discord. Set up channels and send a test under **Settings > Notifications**. See [Failure notifications](docs/operations/notifications.md).
- Choose an SMTP provider preset or enter custom settings. Leave recipients blank to use the admin email from **Settings > General**, or enter your own list.
- Connect a private Telegram chat by opening a link or copying it to another device. Telegram, Slack, and Discord use event icons to identify each type of failure.

### Changed

- Configure Laravel queue workers from **Processes**. Site feature controls focus on turning features on or off.

### Fixed

- Update the Laravel Go maintenance badge when you turn maintenance mode on or off.
- Complete the Ubuntu 24.04 upgrade lease when supported Scheduler dependencies receive updates from authenticated Ubuntu archives. Refresh the retained maintenance helpers when the installer renews the Scheduler backend.

## [v0.4.63](https://github.com/FabioTECH1/fluxo/compare/v0.4.61...v0.4.63) — 2026-12-07

### Added

- Deploy Laravel Go and Laravel Rust from GitHub with managed compilers, health checks, and rollback. Choose a compiler under **Runtime** or when creating a site. See the [Go](docs/sites/laravel-go.md) and [Rust](docs/sites/laravel-rust.md) guides.
- Use Scheduler and Queue Worker on Go and Rust sites when supported by the deployed application. Go also supports maintenance mode. The queue worker form shows the `QUEUE_CONNECTION` change before it saves it.
- See the server's logical CPU count and get an unused application port suggestion when creating a site that needs one.

### Changed

- Install Python app tools on demand with `--python` or **Runtime > Python**. On a fresh installation, the component questions cover Node.js, your database engine, and Redis.
- Use a collapsible desktop sidebar for server navigation, with site tabs kept visible while scrolling.
- Allow 15 minutes for Laravel Go deployments. The default Go and Rust commands show concise frontend, compilation, and release staging steps.
- Bundle WP-CLI 3.0.1. The installer reuses the installed version after verifying it against the pinned release signature.

### Fixed

- Keep Storage content visible while refreshing the Files and Databases tabs.
- Connect adjacent readings in Traffic Analytics across the Overview, API, and Pages charts while preserving collection gaps.

## v0.4.61 — 2026-11-28

- Keep completed, dismissed restart results hidden after navigation, app reloads and failed status checks. Preserve the actual restart-required warning, show newly observed service changes and track new restart requests without automatically submitting another.
- Keep the version visible in the mobile header, move its theme switcher into the menu, and truncate long Recent Sites domains on one line.
- Stack source account and organization fields on mobile, align their controls on wider screens, and match the refresh button to the input height.

## v0.4.60 — 2026-11-28

- Require verified scheduled-job loading before installer completion, including installations with no jobs. Keep the original reason visible when verification cannot finish.
- Recognize the reviewed, matching Ubuntu 24.04 systemd package revisions `.18` and `.19` without accepting unknown revisions or mixed package versions. Keep existing package, process and recovery checks.
- Bind legacy entry to the exact completed v0.4.59 bridge; recognize older bridge images only to require preparation, even beside a retained base receipt. Preserve direct updates for admitted bases, including v0.4.58, and the base installer's existing bounded wait for running work.

## v0.4.58 — 2026-11-28

- Switch sites from the searchable site title, with application, PHP and repository details. Keep compatible pages and unsaved-change guards; use Settings > General when WordPress settings are unavailable.
- Keep restart details, confirmation, reconnect, boot verification and service results in one modal. Minimise uses the shared persistent toast; completed/refused results can be closed without hiding an actual restart requirement.
- Distinguish refused and uncertain restart requests, retain request identity after lost acknowledgement, and recover obsolete browser tracking without repeating a reboot.
- Show exact PHP/Node package and component updates with optional official target-release highlights. Keep the existing fresh review, acknowledgements and maintenance gates.
- Refresh the Node update card and retained WordPress configuration behaviour. Restore the PHP helper introduction and link it to Runtime > PHP.

## v0.4.57 — 2026-11-24

- Add an optional WordPress Cron toggle to each WordPress site's Overview, off by default. Use existing guarded application jobs and PHP/Node maintenance coordination, preserve custom scheduling, and restore visitor-triggered scheduling when disabled.

## v0.4.56 — clean base, Traffic, Network and System controls

- Promote the clean base as the normal release. Fresh servers install directly; completed exact v0.4.55 bridges enter automatically; admitted bases, including earlier trials, update directly. Interrupted work retains its original recovery image and archives.
- Add origin Traffic Analytics with Overview, Pages and API reports; server/site collection controls; 30/60/90/180/365-day or manual retention; retention-aware history ranges and bounded hourly/daily/weekly series. Preserve genuine gaps and forward-only API classification.
- Add managed Site Settings > Network password protection and exact 301/302 redirects, plus compact domain wildcard routing and separate imported/cloned wildcard SSL coverage. DNS remains configured at the provider; built-in HTTP-01 issuance does not issue wildcards.
- Add daily/manual Nginx package awareness using the actual owning package and configured APT policy, compact SSH instructions and a truthful Reload Nginx action. Fluxo does not install Nginx updates.
- Add Ubuntu security-update controls, actual running-kernel information, a persistent restart-required warning and explicitly confirmed manual restart with changed-boot and expected-service checks. Completed results use the shared details modal and can be dismissed without hiding new outcomes or the real restart requirement.
- Include readable dashboard errors, shared sticky side columns, application identity styling, quieter Activity and the dashboard polish from the immutable base trials.
- Remove the routine Unknown result badge beside Last update attempt, retaining the attempt date or Unavailable and actual failure reporting.
- Show ordinary token management for verified GitHub accounts without a repair prompt in the deployment-access report. Reserve repair wording for a reported deploy-key registration failure; retain reconnect and relevant failure actions.
- Preserve the Domains list when navigating between site tabs, reuse normal cached reads, and refresh after domain or SSL changes without blanking existing rows. Continue checking current managed-network status before enabling edits.

## v0.4.51 — 2026-11-19

- Shorten GitHub recovery into a stored/new identity comparison with the verified GitHub account ID, retained site list and password-confirmed approval. A read-only review replaces manual username entry; changing the token discards the review, and approval checks the reviewed numeric ID again.
- Includes v0.4.50's legacy GitHub recovery, file-editor syntax colours and installer download retry. The affected user confirmed the v0.4.50 reconnect works; no unrelated VM suites were repeated for this presentation and review update.

## Website installer update — 2026-11-19

- Fetch required APT archives before installing them. On a package-download HTTP 404, strictly refresh indexes and retry the download once. Install cached archives only after downloads succeed; never automatically replay a failed dpkg/package installation. Preserve the existing PHP/Scheduler transaction guards.
- Explain persistent repository failures in the terminal, link to troubleshooting, and retain the existing original-option retry guidance. This updates the website installer; immutable v0.4.49 release assets and binaries remain unchanged.

## v0.4.49 — 2026-11-19

The current upgrade bridge includes the GitHub connection, PHP maintenance, ARM64 and shared-notice improvements prepared in v0.4.48 and corrects historical installer interruption recovery. New and supported existing installations use the normal installer; this release retains historical recovery support ahead of a future clean baseline.

- Fence retained historical task writers before publishing the installer operation or changing helpers and cores. This covers supported first conversions of existing schema1/2 task state with unchanged, previous-boot or retired providers. Recover the exact staged plan after an interruption between the writer guard and the ordinary installer pointer.
- Preserve the writer guard through partial core conversion. Restore the original initialization marker only after the exact converted task core and prepared reader floor are durable; ordinary dispatch waits for commit and fresh cron acknowledgements remain required.
- Allow a newer authenticated installer to withdraw a stranded, unfenced historical operation only after proving that no transition was applied and that the old task journal advanced through the narrowly supported terminal-history projection. Preserve both the archive and the live journal before fresh planning.
- Improve GitHub token expiry, replacement, reconnect and independent site SSH access checks. Bind accounts and reconnect links to GitHub's numeric identity; preserve site keys and report partial repair failures. See the [GitHub guide](docs/deployments/github.md).
- Correct PHP maintenance admission and synchronize the Scheduler dispatcher with the executing panel image. Show package changes inside the PHP review modal.
- Add reviewed native ARM64 Ubuntu profiles, shared PHP/Node.js/Fluxo notices, side-by-side repository and branch fields on desktop, and aligned compact toggles.
- All eight public ARM64 profiles and an ordinary Ubuntu 24.04 amd64 v0.4.40 upgrade passed using the immutable v0.4.49 artifacts. The additional early-interruption native scenario was skipped at the release owner's explicit request. Isolated regressions passed, but no native pass is claimed for that boundary. See the [release qualification record](scripts/ci/evidence/bridge-0.4.49-release.json) for exact-artifact upgrade evidence and limits.

## v0.4.47 — 2026-11-18

### Upgrade bridge
- Includes the automatic upgrade bridge, historical compatibility, interactive Tinker and shared failure handling prepared in v0.4.46.
- Publish the prepared reader fence before volatile task-backend qualification. An interrupted check retains a recoverable operation and blocks competing helper writes.
- Let an authenticated newer installer withdraw a provably unapplied installer renewal. It verifies the original image, plan, predecessor floor, installation, service and untouched targets, archives the original evidence without claiming completion, restores the bound service state and continues the normal upgrade.
- Preserve retryable protected-directory observations through absence checks. Present SELinux/NSS/identity-service inputs and unsafe paths remain refused; only the existing bounded full-inspection retry is used.

### Validation and scope
- Independent Astra 6.2 source review and affected race/vet checks passed. A normal newer-installer trial recovered the genuine stranded v0.4.46 operation on the isolated Ubuntu 24.04/Cronie fixture, preserving records, keys, original intent/plan bytes, helpers and history. A normal rerun completed after earlier cron jobs drained naturally. This source trial used explicit local SHA authorization.
- v0.4.46 remains an unpromoted candidate. Its recorded Ubuntu 22.04/26.04 public-install and actual Scheduler execution results remain bound to that artifact. Final v0.4.47 asset acceptance is recorded in the [bridge guide](docs/operations/baseline-bridge.md).
- Use the normal installer; no separate activation or withdrawal command is needed. Prepared or partially applied old operations retain their exact-image recovery requirements. Native ARM64, live ACME, fresh optional-tool retrieval and arbitrary custom providers remain outside the bounded qualification.

## v0.4.45 — 2026-10-30

### Fixed
- Wait for Nightwatch's managed listener after an owned PHP consumer restart during Node.js maintenance. systemd `Type=simple` can report the agent active before it binds its port; the earlier verification failed immediately in that normal startup window.
- Retry only the exact missing-listener condition for Nightwatch within the existing 45-second readiness deadline, resetting stability until the listener is present. Preserve controller/interpreter/role/hold/enablement checks and require a stable, correctly owned listener before success. Foreign listeners and other provenance/observation failures remain fatal; cancellation or timeout retains recovery holds.
- Include the managed port in readiness-timeout diagnostics. Pre-maintenance eligibility, runtime approval, helper-pair staging, stopped-service intent and no-replay rules are unchanged.

### Validation and scope
- A new guarded VM regression uses the retained official Nightwatch PHAR through a separate delayed-start wrapper and localhost unavailable-ingestion stub. It reproduced the old immediate missing-listener failure in 3.28 seconds, then passed the correction in 10.24 seconds, including cancellation with retained hold, real foreign-listener rejection, the same verified controller and exact own-fixture cleanup.
- Full Go regressions and site/docs builds passed. Existing VM service identities/intents, protected hashes and finite counters were preserved. This is consumer-only restart/readiness acceptance, not a new full signed runtime switch, installed panel-main upgrade, remote Nightwatch delivery or ARM runtime acceptance. No direct customer VPS actions were performed.

## v0.4.44 — 2026-10-30

### Fixed
- Stage the Scheduler dispatcher together with the verified recovery worker. The v0.4.43 handoff could leave the old dispatcher behind, making Scheduler readiness reject repair review while the original dashboard remained running.
- Preserve Scheduler journals, backend proofs, registrations and holds under the existing Scheduler gate. Back up both executables, record each replacement intent/result durably and safely finish a partial helper-pair handoff without replaying jobs or restoring runtime state.
- Recognize an earlier completed installer staging from its exact root-owned context, result and backup receipts, binding the same running panel and recovery generation. This permits the normal installer to update an already-staged v0.4.43 worker; unexplained replacements, changed proofs and worker downgrades remain refused.
- Include concrete consumer/Scheduler blockers in recovery-review errors while retaining the existing `409 review_changed` API code and all admission checks.

### Validation and scope
- Reproduced the real Scheduler readiness rejection after worker-only staging in the isolated VM. The real `ReviewRecovery` method then created a repair plan after paired staging and v0.4.43 receipt adoption; foreign dispatcher rejection, unchanged original generation and unchanged Scheduler journal were verified. Runtime artifact authentication used controlled hooks in this review-only fixture; no runtime activation was performed.
- Twenty-one root filesystem/SQLite/receipt/gate/fault guards passed, including partial-pair retry and downgrade refusal. Full Go tests, installer syntax/copy checks and site/docs builds passed. Original VM service intent/identities, protected hashes and finite-job counters were preserved; own helpers were removed. No customer VPS was modified, and this does not expand full installed panel-main, ARM runtime or full signed runtime-switch acceptance.

## v0.4.43 — 2026-10-29

### Fixed
- Handle compatible paused Node.js recovery through the normal SSH installer. Verify the selected release, stage its recovery worker under lifecycle and SQLite enqueue exclusion, and preserve the running dashboard, runtime selection, approvals, holds and history. No VPS-specific script or pinned old-version hash is needed.
- Wait for an explicitly reviewed dashboard repair before continuing normal provisioning. A failed repair or bounded waiting timeout stops safely without killing workers, removing holds or replaying maintenance; rerunning the usual installer recognizes the staged executable and finishes the dashboard upgrade.
- Keep healthy-install/current-release behavior, active-worker and pending-PHP protections, release checksum/provenance verification and optional-component preferences. Recovery preparation happens before optional-component prompts or package work. Use streamed hashing compatible with Python 3.10 on Ubuntu 22.04.

### Validation and upgrade notes
- Full Go regression suites, 17 read-only admission scenarios, 16 isolated root VM guards, actual installer wait/continue/refusal/timeout cases and the healthy-install bypass passed. The exact embedded staging core handed off to the real production worker-launch path while the old private controller remained running. Website/documentation builds and installer syntax/copy checks passed.
- All 31 captured original VM service identities/intents, protected runtime/Scheduler/package hashes and finite-job counters stayed unchanged; own QA helpers were removed. This is scoped installer/bootstrap acceptance, not a new full signed runtime activation, installed panel-main upgrade, ARM runtime or Ubuntu 22.04 VM acceptance. Earlier signed-release verification and runtime startup tests retain their separate scope.
- Use the usual installer command. When prompted, approve the runtime repair in **Runtime > Node.js**; the installer continues after recovery completes. The installer never approves a runtime change automatically.

## v0.4.42 — 2026-10-29

### Fixed
- Wait for verified Laravel queue/Horizon signal initialization after an owned restart instead of failing immediately during normal application startup. The existing readiness deadline, stable-controller checks, pre-drain signal requirements, runtime provenance checks and maintenance holds remain enforced. A timeout is never treated as success.
- Make Node.js **Review details** expand the full error in the attention banner and runtime page; toast details open the full message without navigating away. Retain failure visibility across reloads and later checks, including pending recovery heads outside the recent-operation window.
- Record concise Node.js action/outcome summaries in Activity while preserving full diagnostics on the operation. Display historical rows concisely without rewriting their stored records. Runtime failures identify the affected process name and domain where available.

### Validation and upgrade notes
- Complete Go tests, focused Node/PHP race tests, eight presentation regressions and UI/site/docs builds passed. A real PHP/systemd/Laravel fixture reproduced the immediate startup failure before the correction and passed afterward, including bounded readiness refusal, retained holds, unchanged controller and exact fixture cleanup.
- This was consumer-only VM acceptance, not a new full signed runtime switch, reboot or production upgrade. Existing fixture/service states and protected hashes were preserved. Installer admission remains unchanged: unresolved PHP/Node maintenance can refuse a panel upgrade; do not remove journals or holds to bypass it.

## v0.4.41 — 2026-10-29

### Fixed
- Allow guarded Certbot renewal for Fluxo's own panel ACME webroot, `/var/lib/fluxo-acme`. Previously, a valid panel certificate could prevent scheduled-job registration and block reviewed Node.js or PHP maintenance.
- Share the panel webroot constant between certificate issuance and maintenance qualification to prevent those paths from drifting apart.

### Compatibility and validation
- Existing supported site webroots remain accepted. No certificate, renewal configuration, cron schedule, database schema or maintenance journal is rewritten by this correction. Custom hooks, private data paths, lookalike prefixes and noncanonical paths remain rejected.
- The reported renewal configuration (including `renew_hook` and both persisted webroot forms) fails against the previous validator and passes with the correction. Full Go tests and UI/site/docs builds passed; no live certificate renewal, production upgrade or new runtime-switch acceptance is claimed.
- After upgrading, Fluxo retries scheduled-job registration automatically. Retry runtime review once registration completes; other qualification failures remain visible rather than being bypassed.

## v0.4.40 — 2026-10-29

### Runtime maintenance
- Bring the v0.4.39 hotfix series into the stable release: reviewed migration of qualified older NodeSource installations, signed same-major Node.js updates, exact retained-runtime rollback, and coordinated Node.js/Bun/PHP consumer drainage and recovery.
- Coordinate supported scheduled jobs with runtime maintenance. Running work and detached children finish naturally; new launches pause; completed or uncertain jobs are not automatically replayed. Supported root jobs use qualified fixed dispatchers; unsupported root hooks and nonempty APT removal plans still require operator review.
- Correct PHP installed-version detection, Scheduler active-directory qualification and targeted panel-proof recovery. PHP version installation requires confirmation, and Node.js outcomes appear in Activity instead of a duplicate history panel.

### Installer and confirmation improvements
- Remember optional Node.js, Python, database-engine and Redis choices, including declined components. Explicit flags override saved choices. Older installations without a saved record preserve installed components and skip absent optional components on upgrades without prompting.
- Save preferences atomically in root-owned `/var/lib/fluxo-installer/preferences.json`; refuse malformed or unsafe records. Saved choices record intent, not successful provisioning, and never remove components installed later through Runtime.
- Keep Node.js migration, update, repair and rollback confirmations concise while retaining affected domains/services, scheduled-job counts, actual blockers and relevant warnings.

### Validation and upgrade notes
- Full Go tests, installer preference and existing installer regressions, and UI/site/docs builds passed. Earlier hotfix reports retain their explicit live-acceptance limits; this release does not claim a new full live VPS upgrade or ARM runtime acceptance.
- This is a stable release and becomes the default selected by the installer. Existing published hotfix tags remain available for pinned repairs.

## v0.4.39 — 2026-10-23

### Added

- Update a Fluxo-managed Node.js runtime and its bundled npm from Runtime > Node.js. Daily cached checks and manual checks discover releases within the currently installed, supported LTS major; installation requires review and approval of exact versions and affected applications.
- Verify official signed Node.js checksum metadata against a bundled trusted keyring, retain the previous runtime, and run maintenance in an independent durable worker. If activation fails, Fluxo attempts automatic rollback and verifies the restored runtime; interrupted maintenance provides separately reviewed Repair and Rollback actions.
- Add the root SSH command `fluxo scheduler-verify-panel` to establish missing manual Scheduler verification without reinstalling or restarting the panel. It waits for earlier work to finish naturally and preserves Scheduler history and unfinished installer/maintenance holds.

### Fixed

- Qualify supported independent custom queue workers and other direct site-bound Artisan commands without adopting, deleting or combining process entries. Preserve commands, settings, enabled state and original running/stopped intent. Commands with unknown shutdown behavior receive no guessed stop signal; durable execution receipts prevent replay of completed one-off work during recovery.
- Coordinate inspected Node.js and Bun applications, qualified PHP background processes, deployments, commands and managed Scheduler work around Node.js activation. Drain complete execution groups, including late Node children, then verify replacements. PHP packages and PHP-FPM remain unchanged during a Node.js update.
- Preserve approved Node.js releases through toolchain repair and installer runs carrying older or different-major build pins. Keep pnpm, Yarn, Corepack and Bun versions unchanged during a runtime update, while checking their usability.
- Retain recovery protection through worker/panel interruptions, reboot, failed application health checks and journal failures. Support disabled consumers and short-lived Artisan completion without enabling stopped services or replaying uncertain work.
- Identify affected sites by domain and background processes or scheduled tasks by name in update messages and review details. Missing-domain records remain explicit blockers. Remove numeric site fallbacks from dashboard messages and webhook activity.

### Upgrade notes

- SQLite migrations are additive. Resolve unfinished runtime maintenance before upgrading Fluxo; existing recovery journals and barriers must be preserved. Installing this panel release does not automatically approve or install a Node.js or PHP runtime update.
- Automatic maintenance requires the supported managed runtime, effective service definitions and verified consumer ownership described in the [runtime guide](https://fluxo.fabiotech.dev/docs/operations/runtimes). Unknown/custom process managers and unqualified scheduled work remain blocked rather than being stopped speculatively. A long-running custom Artisan command may require its application's documented graceful exit; an unconfirmed execution across interruption or reboot requires operator review.
- Runtime rollback restores runtime files and service intent, not application files, databases or jobs. Older Fluxo releases which cannot preserve established runtime approvals and coordination may be rejected by the current installer.
- Live acceptance covered Ubuntu 24.04 on amd64, including combined Node.js/PHP consumers, rollback and recovery. Linux arm64 binaries are cross-built; an arm64 runtime acceptance run was not performed.

## v0.4.38 — 2026-10-21

- Shorten the PHP rollback confirmation to a downtime notice, deduplicated affected sites/services, and one security warning.
- Automatically reclaim recorded package payloads from superseded, completed PHP updates after a newer verified forward update on the same branch. Preserve the latest package sets, unfinished recovery, retained installer snapshot dependencies and the previous complete rollback set when a newer update lacks rollback files.
- Keep manifests, configuration backups and operation history. Defer unsafe or uncertain cleanup, retry in the background, and report cleanup separately from PHP update success.

## v0.4.37 — 2026-10-21

### Fixed

- Recognize cron and Cronie separately from managed-file configuration; report their operational and PHP maintenance status truthfully.
- Recover eligible initial Scheduler qualification failures while preserving normal ticks, registration identities and deleted jobs. Qualify standard Ubuntu 24.04 Cronie `1.7.1-1` on amd64 without a daemon restart or VPS reboot.
- Preserve existing scheduling providers and service state during installation. Guard APT transactions against unintended provider changes and stop fresh provisioning if installing cron would activate pre-existing schedules.
- Add sanitized read-only `scheduler-diagnostics` output, background migration reconciliation and support negotiation compatible with in-flight schema-2 helpers.
- Retain Scheduler records when coordinated removal fails, and distinguish missing/modified files from configured jobs in the Scheduler view.

### Upgrade notes

- Existing qualified cron and Cronie schedules keep running while Fluxo verifies the tracked launcher and waits for earlier work to finish naturally. No scheduler restart or server reboot is required. PHP installation remains blocked until that verification completes; checking for package updates stays available.
- Cronie legacy migration is qualified for the standard Ubuntu 24.04 `1.7.1-1` amd64 package and service/PAM configuration. Custom configurations and other architectures continue scheduling but may require manual PHP maintenance.
- Scheduler backend recovery evidence is preserved independently of panel snapshots. Once established, it requires a compatible panel release; the installer refuses incompatible downgrades before stopping the panel.

## v0.4.36 — 2026-10-21

### Added

- Pause supported managed Laravel Scheduler entries during PHP patch maintenance. Running tasks and their background children finish naturally; new ticks are skipped until package and service verification succeeds. Failed or interrupted maintenance keeps Scheduler paused through Repair or Rollback.
- Track Scheduler invocations in dedicated systemd cgroups with a persistent root-owned journal. Manual Run now follows the same maintenance gate; stopped or absent schedules remain unchanged.

### Changed

- Show the installed PHP patch (for example, PHP 8.4.26) only in the Runtime > PHP Versions table; selectors and actions continue to use branch identifiers.
- Simplify the PHP update confirmation to a brief downtime notice and deduplicated affected sites and services. Keep detailed diagnostics in the operation report. Ask for explicit acknowledgement only when package rollback is unavailable.

### Fixed

- Recheck a previous package-retention failure so a temporary download outage does not keep requiring the exceptional rollback acknowledgement after verified archives become available.
- Preserve Scheduler admission across recovery, server restarts, panel upgrades and partial service activation. Refuse stale registrations bound to another panel database, and keep absent Scheduler triggers absent during startup log repair.
- Retain an independent trusted installer helper through candidate publication and cleanup, with bounded waits and safe retry after an interrupted installer.

### Upgrade notes

- Automatic Scheduler maintenance requires systemd 250 or newer and cgroup v2, normally available on Ubuntu 24.04 and newer. Custom cron entries and unsupported hosts still need a manual maintenance plan.
- Existing exact Fluxo-generated minute Scheduler entries migrate at panel startup and continue scheduling normally. On qualified Ubuntu 24.04 cron configurations, Fluxo verifies the new launcher was loaded and earlier work finished naturally, without restarting cron or the VPS. Other cron/PAM configurations require a manual maintenance plan. Newly created managed entries are tracked immediately.
- Scheduler ticks skipped during maintenance are not replayed. Application tasks are not force-killed by Fluxo when draining times out.
- The independent Scheduler journal and dispatcher are preserved across panel snapshots. Automatic restoration of an older panel binary that cannot understand established coordination is refused; the installer retains its recovery snapshot. PHP package rollback remains a separate supported recovery action.

## v0.4.35 — 2026-10-21

### Added

- Automatically migrate recognized PHP PPA configurations during installer upgrades to Ondřej Surý’s official Ubuntu repository using a scoped, release-pinned key, private metadata validation, configuration backups and resumable journaled publication.
- Preserve authenticated unchanged independent extensions across repository revision differences, and retain exact PHP package recovery rights across explicitly recorded repository-policy transitions.
- Use the new repository for fresh installs and preserve existing PHP versions and CLI defaults during panel upgrades. Keep concise repository repair/resume controls for exceptions.

### Fixed

- Separate PHP package discovery from installation review. Service restart blockers appear in the installation confirmation, while checks report available packages without inspecting or stopping application services.
- Stop and restart Fluxo-generated Nightwatch agents during PHP maintenance, preserving stopped instances and verifying the assigned listener. Monitoring pauses and buffered telemetry may be lost.
- Identify affected Laravel Scheduler cron commands by their actual PHP interpreter, including after a site changes branches. Installation requires pausing the scheduler until maintenance completes.
- Keep successful package discovery available when runtime readiness changes or an installation review expires; require another installation review instead of reporting a failed package check.

### Upgrade notes

- Normal installer upgrades migrate recognized legacy PHP PPA entries automatically. Ubuntu PHP branches retain Ubuntu and ESM security sources; conflicting custom source or PHP pinning configurations require reconciliation.
- Panel upgrades preserve installed PHP packages and CLI selection. Review and install PHP patches separately from Runtime > PHP.
- Interrupted repository setup resumes its saved configuration journal. Package rollback keeps the new repository configuration, and remains subject to complete verified recovery archives.

## v0.4.34 — 2026-10-21

### Added

- Patch installed PHP branches from Runtime > PHP, with daily cached package checks, manual refresh, affected-site review, asynchronous progress, persistent notices, and operation reports.
- Drain and restart affected managed queue workers, Horizon, and qualified Swoole/RoadRunner Octane configurations while preserving services that were stopped. New queued jobs remain available for consumers after maintenance.
- Retain verified previous and target PHP package sets for separately reviewed Repair and manual package rollback. Updating without the complete previous package set requires explicit acknowledgement.
- Preserve maintenance holds and recovery state across interruptions, verify FPM configuration and running runtimes, and block conflicting managed operations while maintenance remains unresolved.
- Document the supported runtime configurations, recovery limits, API contracts, and isolated Ubuntu acceptance tests, with a release article and simulated demo workflow.

### Fixed

- Exit the installer without package changes or service restarts when the selected official Fluxo release is already installed and healthy. Use `--reinstall` for an intentional reinstall.
- Use the existing close icon for PHP notices, distinguish table row hover from headers in both themes, improve dark-mode Manage link contrast, and format demo errors as readable messages.

### Upgrade notes

- Additive SQLite migrations store PHP maintenance plans, operations, archives, barriers, and recovery state. Existing site and CLI PHP defaults are preserved.
- PHP patching is manual and stays within the installed branch. Package rollback is a separate action and does not restore application files, databases, Redis data, or jobs. Interrupted package journals or unrelated damage can still require SSH repair.
- Octane automation is limited to the versions and configurations listed in the runtime documentation. Existing instances need the maintenance integration and a controlled full restart before using it.

### Changed

- License Fluxo under GNU AGPLv3 (`AGPL-3.0-only`) and update the website, documentation, application footer, and package metadata to describe it as open source. Previously published releases retain their original licensing terms.
- Accept contributions under AGPLv3. Include the license text with future release assets.

## v0.4.33 — 2026-09-30

### Changed

- Move the public website, documentation, installer links, and release-check endpoint to `fluxo.fabiotech.dev`. The former `fluxo.fottify.com` hostname remains available through a permanent redirect that preserves paths and query strings.
- Show complete process and scheduled-job commands on hover in both server-wide and per-site views and overview summaries.

### Fixed

- Show GitHub webhook commit message and author as soon as an automatic deployment is queued, avoiding a temporary manual-deployment label.
- Use a trigger-specific label when a pending deployment has no commit message yet.

### Upgrade notes

- No database migration is required. Existing installation and upgrade commands using the former hostname continue to work through the redirect.

## v0.4.32 — 2026-09-18

### Fixed

- Reconcile Push to Deploy webhooks and retain one working callback per repository. Fluxo prefers a verified working public-IP callback, repairs its push-only configuration when needed, and removes duplicate panel-domain or legacy callbacks only after establishing that they belong to this server.
- Register a webhook only when Push to Deploy is enabled or an enabled site changes repository. Saving unrelated deployment settings no longer creates another callback based on the hostname used to access the dashboard.
- Remove the tracked repository webhook when Push to Deploy is disabled or an enabled site moves repositories, while preserving a shared callback when another local site still deploys from that repository.
- Resolve the existing webhook ID when GitHub reports an identical callback and remember both its ID and URL for reliable future cleanup.
- Verify signed deliveries against GitHub's delivery API before recording their hook IDs as ownership evidence, then reconcile that repository in the background. This lets upgrades safely discover legacy callbacks without trusting unsigned request headers or claiming another Fluxo server's webhook.
- Suppress repeated webhook deliveries for the same site and incoming commit within a short safety window so duplicate provider callbacks cannot enqueue two deployments while reconciliation is pending.

### Upgrade notes

- An additive SQLite migration stores the retained webhook URL. Existing sites, deploy keys, repositories, branches, and deployment settings are preserved.
- Webhook reconciliation runs in the background after startup and does not delay the health check. The connected GitHub token must still have permission to list, update, and delete repository webhooks; failures are logged and retried on the next restart or relevant Push to Deploy change.
- Reconciliation does not claim callbacks merely because they use a public, private, or legacy-looking address. A callback must be tracked locally, exactly match the configured panel endpoint or the server's listening address and port, or have a signed delivery independently matched to its hook through GitHub's API before Fluxo can update or remove it.

## v0.4.31 — 2026-09-14

### Fixed

- Preserve non-empty Laravel application names from environment templates; use `Fluxo` only when `APP_NAME` is missing or blank.
- Persist the Laravel configuration-cache preference per site and restore it on page refresh. Unsaved preference changes are protected alongside environment edits.
- Run automatic configuration-cache rebuilding within the environment save using the site's PHP version and active release, without creating terminal-command history. Failed rebuilds return a warning rather than a false success.
- Clarify SSH public-key setup with separate copyable generation and display commands, local-computer guidance, and private-key warnings.

### Upgrade notes

- An additive SQLite migration stores the cache preference and defaults existing sites to off. Older API clients may omit the optional field without resetting it.
- Existing environment files, application names, and command-history entries are not rewritten or deleted by the upgrade. Automatic cache failures do not roll back a saved environment file.

## v0.4.30 — 2026-09-14

### Changed

- Replace the shared script editor with a lazy-loaded CodeMirror editor for reliable selection, scrolling, clipboard operations, undo, and syntax highlighting across environment, deployment, vhost, and file editing.
- Refresh environment files and GitHub repository choices when returning to their pages while preserving unsaved local changes. Show attached databases as unavailable during site creation.
- Include the administrator username in downloaded credential filenames.

### Fixed

- Prevent environment saves before the initial file load succeeds and discard stale refresh responses without overwriting edits.
- Group generated database environment settings while preserving unrelated multiline secrets, newline style, and application configuration.
- Clean up unused dedicated database accounts during explicitly requested site/database deletion while retaining shared, administrative, and externally managed MySQL accounts.
- Keep installer success reporting independent of optional snapshot cleanup and recover first-login instructions securely after interrupted installations.
- Add backend regression coverage for environment merging and database-account cleanup ownership checks.

### Upgrade notes

- No database migration is required. Existing site settings and credentials are preserved. Dedicated-account cleanup runs only when attached databases are explicitly selected for deletion with their site.
- Includes the installer retry and diagnostic improvements from v0.4.29, whose release workflow did not publish binaries.

## v0.4.29 — 2026-09-14

### Fixed

- Reuse an active Ondřej Surý PHP repository for the current Ubuntu release instead of contacting Launchpad to register it again when retrying installation.
- Bound new PHP repository registration to three attempts with two-minute timeouts.
- Identify failed dependency download URLs, curl exit codes, and HTTP statuses while omitting URL credentials and query parameters.
- Show runtime selection flags after an interrupted installation so Node.js and Python choices can be reused. The existing Node.js prompt behavior is preserved.

### Upgrade notes

- Installer-only changes; no database migration is required. These changes improve retry handling and diagnostics but do not eliminate upstream or VPS network outages.

## v0.4.28 — 2026-09-14

### Added

- Add authenticated, one-off MySQL, MariaDB, and PostgreSQL database downloads from the database management page, with preparation status, bounded temporary storage, automatic expiry, and a confirmation prompt for sensitive exports.

### Changed

- Limit direct download artifacts to 256 MB while preserving the existing scheduled-backup behavior for larger databases.
- Coordinate direct downloads with scheduled and manual backups, database deletion, site deletion, and site mutations so conflicting operations return a retryable conflict instead of running concurrently.

### Upgrade notes

- No database migration or existing configuration change is required. Existing backup plans and database operations retain their stored behavior; direct downloads are opt-in and require an authenticated administrator.

## v0.4.27 — 2026-09-04

### Added

- Add first-class Python site support for Django, Flask, FastAPI, and generic WSGI/ASGI applications, including verified Python and uv runtime provisioning, pip or uv dependency installation, managed systemd processes, zero-downtime deployments, per-site commands, cron jobs, database configuration, and runtime health controls.
- Add an advanced per-site Nginx vhost editor with revision checks, validation before activation, managed-configuration restore, and persistence across automatic Nginx regeneration.
- Add runtime package management and expanded application-aware controls throughout site creation, settings, processes, deployment output, and the public documentation.

### Changed

- Pin and verify the release-selected Python uv artifacts alongside the existing Node.js, Bun, Composer, and WP-CLI toolchain inputs, and include Python as an optional installer component.
- Keep application capabilities explicit so PHP-FPM lifecycle work remains limited to PHP-based sites while Node.js and Python services use their own managed runtimes.

### Fixed

- Use the active Django application directory as the Nginx and Let's Encrypt challenge root, including application subdirectories and zero-downtime release layouts.
- Preserve customized Python build and start commands when the settings page hydrates framework fields from an existing site.
- Preserve managed backup-artifact exclusions and keep public SEO and generated sitemap metadata synchronized with the expanded platform support.

### Upgrade notes

- Database changes are additive and applied automatically on startup. Existing PHP, Laravel, WordPress, HTML, and Node.js sites retain their stored application type, deployment settings, Nginx behavior, and process lifecycle.
- Python support is opt-in. Re-run the installer with `--python` or install the runtime from the dashboard before creating a Python site. Existing sites do not receive a custom vhost override unless an operator explicitly saves one.

## v0.4.26 — 2026-09-01

### Changed

- Default new ICANN registrable root domains to **Redirect from www**, while new subdomains, explicit `www.` hostnames, private suffixes, and unknown suffixes default to **No redirect**. Site creation keeps the root-domain choice subtle, hides it for subdomains, and leaves every domain editable later from **Site > Domains**.
- Show the exact additional DNS hostname required by a WWW redirect in the SSL workflow. Let's Encrypt requests include only the hostnames implied by the selected behavior, while certificate cloning offers a direct way to remove an incompatible WWW redirect and retry with the exact hostname.
- Show the detected server address in the SSH password-login hardening confirmation command, including valid bracket formatting for IPv6, instead of relying on a generic server-IP placeholder when an address is available.

### Fixed

- Disable domain-configuration actions while hostname classification is pending, and prevent an empty reusable domain modal from saving a behavior for a missing hostname.
- Keep frontend domain classification aligned with the backend's public-suffix-aware default so multi-label roots such as `example.co.uk` are not mistaken for subdomains.

### Upgrade notes

- No database migration or existing domain configuration is changed. The new default applies only when a newly created site's primary domain or alias omits an explicit WWW behavior.
- A WWW redirect requires DNS and certificate coverage for both the configured hostname and its generated `www.` counterpart. Subdomains now avoid that additional requirement unless an operator explicitly enables the redirect later.

## v0.4.25 — 2026-08-29

### Added

- Add Forge-style WWW behavior controls for primary and alias domains: **Redirect from www** by default for new domains, **Redirect to www**, or **No redirect**. The same configuration modal is available during site creation, when adding an alias, and from each existing domain's action menu.
- Add optional password-based AES-256 OpenPGP encryption for backup artifacts. Operators can enter or generate a password, while Fluxo encrypts the stored plan secret and removes plaintext temporary artifacts before upload.
- Add guided SSH access hardening in **Settings > SSH Keys**. Fluxo reports the effective policy, requires confirmed key and recovery access, validates remote IPv4, remote IPv6, and local contexts for `fluxo` and `root`, and can install or restore its managed key-only OpenSSH policy.

### Changed

- Request and validate certificates against every hostname implied by a domain's WWW behavior. Fluxo blocks a behavior change when the active certificate would not cover the new hostname set, preventing Cloudflare Full (strict) origin failures.
- Generate Laravel deployment scripts without `artisan migrate --force` when no database was connected during site creation. Fluxo also corrects the recognized untouched managed default for existing database-free Laravel sites while preserving customized scripts byte for byte.
- Clear site-creation and certificate-modal form state when the operator explicitly closes or cancels the flow, while preventing accidental backdrop or Escape dismissal during site creation.

### Fixed

- Prevent privileged human-key and deploy-key operations from being redirected through a symlink or concurrent replacement of `/home/fluxo/.ssh`. Generation, rotation, removal, and bootstrap initialization now use a descriptor-pinned, no-follow filesystem boundary, and deploy-key mutations are serialized.
- Reconcile the live SSH daemon after a failed hardening reload, serialize hardening changes with final-key deletion, and stop restricted or malformed legacy key entries from incorrectly satisfying the last-key safety check.
- Preserve an alias's WWW behavior when Nginx regeneration fails during deletion and Fluxo restores the database record.

### Upgrade notes

- Database columns for WWW behavior and backup encryption are added automatically on startup. Existing domains retain **No redirect** and existing backup plans remain unencrypted. Customized deployment scripts are unchanged; only the recognized untouched Laravel managed default loses `artisan migrate --force` when the site has no attached database.
- SSH password login is not disabled automatically. Add and verify a `fluxo` login key, retain provider-console recovery access, and opt in from **Settings > SSH Keys**.
- When changing WWW behavior on a domain with an incompatible active certificate, deactivate that domain's SSL assignment, save the behavior, then issue or assign a certificate covering every required hostname.

## v0.4.24 — 2026-08-28

### Fixed

- Prevent Node.js toolchain installation from appearing to stall while checking system prerequisites. Fluxo now skips package-manager work when `ca-certificates`, `xz-utils`, and `unzip` are already installed, reports missing packages explicitly, and emits progress heartbeats during longer package operations.
- Run required APT operations noninteractively with automatic `needrestart` handling, no pseudo-terminal, and a finite package-lock wait. Timed-out environment commands now terminate their complete process group and retain captured diagnostics instead of potentially leaving a child `dpkg` process behind.

### Upgrade notes

- No database migration or service configuration change is required. The fix applies to Node.js toolchain installation during fresh provisioning, upgrades using `--node`, and repairs started from **Runtime > Node.js**.

## v0.4.23 — 2026-08-28

### Fixed

- Check for the volatile OpenSSH `/run/sshd` runtime directory before evaluating the effective SSH configuration during installation. When it is absent, Fluxo recreates it as `root:root` with mode `0755`; symlinks, non-directory paths, and genuine SSH configuration errors still stop installation safely.

### Changed

- Use the Laravel brand mark for Laravel application icons in the dashboard and list Laravel among the supported technologies on the public site.

### Upgrade notes

- No database migration or service configuration change is required. Existing installations are unaffected; the installer repair applies only when `/run/sshd` is missing on a new or minimal Ubuntu VPS.

## v0.4.22 — 2026-08-26

### Fixed

- Keep long background-process commands inside the site Overview content column so managed Queue Worker arguments no longer push the Laravel feature sidebar off-screen or create a page-level horizontal scrollbar.

### Changed

- Simplify the Laravel Features Queue Worker control to a single enable/disable toggle. Existing managed workers are now reconfigured from **Site > Processes > Background Processes** through the worker row's action menu.
- Reuse the same Queue Worker configuration form for initial activation and later edits so connection, concurrency, retry, timeout, memory, and lifecycle settings remain consistent in both flows.

### Upgrade notes

- No database migration, service configuration change, or application environment rewrite is required. This release changes only the dashboard presentation and configuration entry point.

## v0.4.21 — 2026-08-26

### Added

- Add a managed Laravel Queue Worker control with connection, queue priority, process count, retry, timeout, backoff, memory, lifetime, and maintenance-mode settings. Fluxo validates the selected queue backend before replacing an existing worker, updates `QUEUE_CONNECTION`, supervises every configured process with systemd, and runs Laravel's graceful `queue:restart` hook after deployments and release rollbacks.

### Changed

- Make Queue Worker and Horizon mutually exclusive. Horizon validates its package, Redis configuration, and Redis connectivity before replacing an active managed worker; if Horizon cannot start, Fluxo restores the worker with its preserved configuration.
- Launch the configured number of systemd processes for multi-instance daemons, reconcile legacy single-unit records during upgrade, report partially running groups as degraded, and cap custom process groups at 64 instances.
- Classify existing Fluxo-managed Node.js daemons during database upgrades so they retain managed-process protections.
- Preserve user-authored `queue:restart` commands in legacy deployment scripts by removing only hooks carrying Fluxo's ownership marker.

### Upgrade notes

- Fluxo applies the new queue-worker configuration table and managed-process metadata automatically when the service starts; no manual SQL or configuration migration is required.
- Existing custom queue daemons are not adopted, stopped, or removed. Enabling the managed Queue Worker updates `QUEUE_CONNECTION`; enabling Horizon requires the application to already use a working Redis queue connection.
- Existing background processes configured with more than one process now launch the full configured count. Review unusually high legacy process counts before upgrading; Fluxo limits new custom process groups to 64 and managed Queue Workers to 16.

## v0.4.20 — 2026-08-24

### Fixed

- Quote database passwords whenever Laravel, PHP, or Node.js environment files are generated or merged from `.env.example`, preserving characters such as `#`, `$`, spaces, and backslashes. Generated database settings now consistently use the managed `127.0.0.1` TCP account.
- Keep environment and deployment-script editor text, selections, line numbers, carets, and syntax highlighting aligned while scrolling. Native scrollbar space is reserved so the final line no longer renders beneath a scrollbar.
- Prevent selected syntax-highlighted text from being painted twice by the browser.
- Keep deployment-output modals full width with responsive commit and branch labels. Long labels are visually truncated with their complete values available on hover, while long log lines stay inside the modal.

### Upgrade notes

- No database migration or configuration change is required.
- Existing site `.env` files are not rewritten during upgrade. Passwords already affected by dotenv comment parsing should remain single-quoted.

Earlier releases are documented on the [GitHub releases page](https://github.com/FabioTECH1/fluxo/releases).
