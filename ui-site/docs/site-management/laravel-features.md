---
title: Laravel Features
description: Configure Laravel Scheduler, Queue Worker, maintenance mode, and package-specific features for PHP, Go, and Rust sites.
---

# Laravel features

Use the **Laravel Features** card on a site's Overview to manage supported
application services. Fluxo checks the deployed application before showing
controls: PHP uses its Composer packages, while Go and Rust use the captured
framework and available executable commands. Deploy successfully before
enabling a feature.

The following controls depend on the application's language and capabilities:

| Feature | PHP | Go | Rust |
|---|---|---|---|
| Scheduler | Supported | Supported | Supported |
| Queue Worker | Supported | Supported | Supported |
| Maintenance mode | Supported | Supported | Not provided |
| Horizon | Requires `laravel/horizon` | Not provided | Not provided |
| Nightwatch | Requires the Nightwatch package | Not provided | Not provided |
| Octane | Requires `laravel/octane` and standard deployment | Not provided | Not provided |

Unsupported controls are hidden. Application packages, commands, and connection
settings must still satisfy the selected feature's checks.

## Enable Scheduler {#scheduler}

1. Define schedules in your application and deploy them.
2. Open the site's Overview and enable **Scheduler**.
3. Wait for setup to finish, then inspect its job under **Processes > Scheduler**.

Fluxo creates a once-per-minute cron job that wakes the framework scheduler.
PHP runs the site's PHP executable with `artisan schedule:run`. Go and Rust
run the accepted compiled application's `schedule:run` command. Their Scheduler
release advances after application health checks pass, so a rejected candidate
doesn't become the scheduled target.

Rust setup includes waiting for the scheduling service to load the job. The
card shows **Enabling Scheduler…** during that wait and reports success after
acknowledgement. If setup needs review, inspect the saved job or check its status;
repeating enable doesn't create a duplicate. Pending intent can be cancelled
through the feature control.

Supported package changes can refresh an existing PHP Scheduler's loader
fingerprint for the same running engine. Fluxo retains policy history and waits
for genuine cron acknowledgement. Pending maintenance and unfinished jobs defer
that refresh; unsupported engine or configuration changes need review. Missed
ticks aren't replayed, and the refresh doesn't enable missing jobs.

For an older Go job that follows a provisional web release, disable Scheduler,
deploy once, and enable it again to use the accepted release target.

## Configure Queue Worker {#queue-worker}

Use a worker for asynchronous jobs stored in a database, Redis, or Amazon SQS.
The `sync` connection runs jobs inside the request or command that dispatches
them and doesn't need a background worker.

Before saving, configure the selected connection in your application. Database
queues need their tables; Redis and SQS need reachable services and the required
connection settings. The modal's connection-change notice doesn't require a
separate acknowledgement, but setup can refuse an unavailable or unsupported
connection.

1. Enable **Queue Worker**, or select **Configure** for an enabled Go or Rust
   worker. For PHP, open **Processes > Background Processes** and select
   **Configure worker** from the managed worker's action menu.
2. Select **Queue connection** and review the displayed `QUEUE_CONNECTION`
   change. All three languages offer Database, Redis, and Amazon SQS. PHP also
   supports Beanstalkd and custom connection names.
3. Set the queue priority and the settings available for the application.
4. Select **Save and start worker** or **Save and restart worker**.

Saving writes the selected connection to `.env`. PHP clears the framework's
configuration cache and starts a systemd process group. Go and Rust restart the
application to load the connection change and run their native worker command.
The managed worker appears in **Processes > Background Processes**.

Worker settings follow each framework's command interface:

| Settings | PHP | Go and Rust |
|---|---|---|
| Queue priority | Comma-separated queue names | Comma-separated names; blank uses the connection default |
| Parallel work | Independent processes | Concurrent jobs within the native worker |
| Polling and recycling | Sleep and maximum runtime | Sleep, maximum jobs, and maximum runtime |
| Additional controls | Tries, timeout, backoff, memory, and maintenance behavior | PHP-only flags aren't passed to the executable |

Custom queue processes remain untouched. Avoid running a custom process and the
managed worker against the same queues unless you want that extra concurrency.
Configure retries and job deadlines according to the application framework;
they aren't interchangeable with worker concurrency.

After a manual `.env` edit, see
[Apply environment changes](./environment.md#apply-changes). Reopen the worker
modal to check the effective connection before saving. Successful deployments
reload managed workers with the active code. PHP uses `artisan queue:restart`;
Go and Rust restart their managed application roles.

### PHP runtime maintenance

Compatible custom workers can participate in PHP patch maintenance without
being converted into a managed Queue Worker. Their records and ownership stay
intact. Supported Scheduler entries also stay configured while maintenance
pauses ticks and waits for existing work. See
[Consumers and draining](../operations/runtimes.md#managed-consumers-and-draining).

Queue Worker and Horizon are mutually exclusive. Enabling Horizon first checks
its package and Redis connection, then removes the managed worker while keeping
its settings. Fluxo attempts to restore the worker if Horizon activation fails.
Disabling Horizon doesn't automatically re-enable Queue Worker.

## Change maintenance mode {#maintenance-mode}

For PHP and Go, enable **Maintenance mode** to put the application into its
framework's maintenance state. Disable it to serve requests again. PHP uses
`artisan down` and `artisan up`; Go uses the deployed executable's supported
commands. Rust doesn't expose this control.

Maintenance is application state. It doesn't reverse migrations or replace
deployment recovery. Follow the framework's access-bypass and retry behavior.

## Enable Horizon {#horizon}

Horizon is a PHP feature that requires `laravel/horizon`, `QUEUE_CONNECTION=redis`,
and a working Redis connection. Configure its queues, balancing, timeouts, and
supervisors in the app, then enable **Horizon** to create its managed process.
After successful deployments, Fluxo asks Horizon to stop so its process monitor
starts workers with the active code.

## Enable Nightwatch {#nightwatch}

Nightwatch is a PHP feature shown when its package is detected. Configure the
application's package settings and credentials, then enable **Nightwatch** to
create the background agent. Fluxo assigns an available internal port when
needed. The application remains responsible for monitoring credentials.

## Enable Octane {#octane}

Octane is a PHP feature that requires `laravel/octane` and standard deployment.
Choose standard deployment when creating a site that needs **Octane**. The deployment strategy is fixed after creation; migrate an existing zero-downtime application to a new standard site before enabling it. Fluxo creates its managed
server and Nginx proxy, assigns a unique internal port, and reloads it after
successful deployment.

Long-running Queue Workers, Horizon, and Octane retain application state in
memory. Reload them after code or configuration changes and release
request-specific resources in application code.

## Find a missing feature {#feature-does-not-appear}

Confirm that the latest deployment succeeded and contains the required
framework, packages, and commands. For PHP, inspect the active `composer.lock`;
Octane also requires standard deployment. For Go and Rust, inspect the active
compiled release and its available commands. Controls can also wait for pending
runtime maintenance or recovery. Review the corresponding Runtime page instead
of deleting lock files or process records.

Node.js maintenance can coordinate qualified PHP consumers that launch Node.
The review identifies services that drain, restart, or wait for natural exit.
Unsupported commands receive no guessed stop signal, and completed one-off
commands aren't replayed. See [Runtime management](../operations/runtimes.md).
