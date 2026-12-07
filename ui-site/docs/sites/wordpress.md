---
title: WordPress Sites
description: Create and manage WordPress sites with WP-CLI, MySQL, and an editable wp-config.php.
---

# WordPress sites

Fluxo installs WordPress in place with WP-CLI. Git is optional in many professional WordPress workflows and is not required by Fluxo's WordPress site creation flow.

## Prerequisites

- MariaDB/MySQL is installed and running.
- An installed PHP version is available.
- The release-verified WP-CLI installed by the Fluxo installer is available.
- The domain points to the server before requesting SSL.

If MySQL is missing, install it from **Runtime > Databases**. WordPress site creation remains blocked until a MySQL-compatible database engine is available.

If WP-CLI was removed or is unusable, rerun the matching tagged Fluxo installer with `FLUXO_VERSION` and `--reinstall` to restore the version selected and verified for that release. See [Retry an interrupted installation](../getting-started/installation.md#retry-an-interrupted-installation). Site creation does not download an unpinned WP-CLI replacement.

## Create the site

1. Select **WordPress**.
2. Choose the PHP version.
3. Select an unassigned MySQL/MariaDB database or create one.
4. Supply a dedicated database username and password. Do not use the Fluxo control-plane account.
5. Confirm the web directory, normally `/public`.
6. Create the site.

When the database is created from this flow, Fluxo creates the dedicated account and limits it to the selected database. For an existing database, the supplied account must already have access. Fluxo verifies the connection before it downloads WordPress, generates `wp-config.php` with the selected credentials and unique salts, adds forwarded-HTTPS handling, configures Nginx and PHP-FPM, and secures the site directory ownership.

## Complete WordPress setup

Visit the domain after provisioning. WordPress opens its browser installer, where you select the language and create the WordPress site title and administrator account.

The WordPress administrator is separate from the Fluxo administrator. Fluxo does not create, store, or recover the WordPress admin password.

## WordPress Cron

In the site's **Overview**, turn on **WordPress Cron** to run due tasks every minute without relying on visits. It is off by default; an unchanged site keeps WordPress's normal visitor-triggered scheduling. Complete the WordPress browser installation first.

Fluxo uses the site's selected PHP branch and the `fluxo` application user, prevents overlapping system runs, and adds a marked `DISABLE_WP_CRON` setting only after publishing its guarded job. PHP and Node maintenance pause new launches and let admitted work finish through the existing scheduled-job protocol. Long-running plugin tasks may therefore delay maintenance; Fluxo does not kill them or replay missed ticks.

Turning it off restores visitor-triggered scheduling and removes the managed job. Custom cron settings and existing WordPress jobs require review rather than being overwritten. Multisite and alternate cron configurations are not managed by this toggle. External schedules created outside Fluxo must be reviewed by their administrator. Plugin/theme automatic-update choices still belong to WordPress.

Use the toggle to remove the managed job; its generic Scheduled Jobs delete action cannot remove the associated configuration. Disable it before switching the site's PHP **branch**, changing its web root, or deleting the site, then enable it again if needed. Updating packages within the same PHP branch does not require this. If setup is interrupted, retry it or turn it off; Fluxo retains the pending job instead of creating duplicates. A newly published trigger still needs its normal first cron acknowledgement before runtime maintenance can admit it.

## WordPress configuration

Open **Settings > WordPress** to inspect or edit `wp-config.php`. This is the source of database credentials, salts, table prefix, debugging constants, reverse-proxy HTTPS handling, and custom WordPress constants.

The general **Environment** and **Deployments** pages remain available for consistency, but both are empty by default for WordPress. WordPress does not use a Laravel-style `.env`, and Fluxo does not assume a Git deployment pipeline.

::: warning Editing wp-config.php
A syntax error can take the site offline. Keep the required `ABSPATH` and `wp-settings.php` lines, and do not expose database credentials in logs or support messages.
:::

## WP-CLI commands

Run commands from the site's **Commands** page, for example:

```bash
wp core version
wp plugin list
wp theme list
wp cache flush
```

When a WP-CLI command does not contain `--path`, Fluxo automatically appends the site's WordPress web directory. Do not prefix WordPress commands with `php artisan`.

## Updates and deployments

WordPress is managed in place. Update core, plugins, and themes through WordPress or WP-CLI, and take a backup first. If you operate a Git-managed WordPress project, add a deliberate custom deployment script after creation rather than assuming Laravel or Node defaults.

## Database deletion

Deleting a WordPress site does not automatically drop its attached database. The confirmation dialog offers an explicit database-deletion checkbox. Only selected attached databases are dropped. Fluxo can also remove their unused dedicated application accounts; shared, administrative, external MySQL, and otherwise required accounts remain. See [database cleanup](../operations/databases.md#delete-a-database).
