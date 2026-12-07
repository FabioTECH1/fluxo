---
title: Laravel PHP
description: Provision, deploy, and operate Laravel PHP applications with Fluxo.
---

# Laravel PHP sites

This guide covers Laravel PHP applications. For the compiled framework variants,
see [Laravel Go](./laravel-go.md) or [Laravel Rust](./laravel-rust.md).

Laravel PHP sites use PHP-FPM, a `/public` web directory, Composer-aware deployments, and Laravel-specific operational features.

## Create the site

1. Select **Laravel** as the application type, then select **PHP**.
2. Choose an installed PHP version.
3. Optionally attach a MySQL/MariaDB or PostgreSQL database with a dedicated application username and password.
4. Select a GitHub repository and branch.
5. Keep zero-downtime enabled for a conventional PHP-FPM application, or disable it if the application must run in place.
6. Create the site and run its first deployment.

During provisioning, Fluxo prepares the environment and generates an application key when one is missing. The default deployment installs Composer dependencies when `composer.json` exists, builds frontend assets with npm when `package.json` exists, clears optimized caches, creates the storage link, runs forced migrations when a database was attached at creation, and activates the release. With SQLite, a remote database, or a database attached later, add any required migration command explicitly.

Fluxo verifies an attached database account before creating the site and writes that least-privilege account to `.env`. The database control-plane account is not available for application use.

## Environment

Open **Settings > Environment** to edit the shared `.env`. In zero-downtime mode, each release links to the shared environment file so secrets and environment-specific values survive deployments.

Confirm at least:

- `APP_ENV`, `APP_URL`, and `APP_DEBUG`
- Database connection values
- Cache, queue, session, and mail drivers
- Third-party API credentials

Do not commit the production `.env` to Git.

## Persistent storage

Zero-downtime deployments share the full `storage` tree between releases. The managed application commands run `artisan storage:link`. Application uploads should live in Laravel-managed persistent storage rather than inside a release directory.

If your application writes to another directory, adapt the deployment script to link that directory from the site root before activation.

## Laravel features

The active `composer.lock` determines which PHP framework and package controls
appear. See [Laravel features](../site-management/laravel-features.md) for the
support table and procedures for Scheduler, Queue Worker, maintenance mode,
Horizon, Nightwatch, and Octane. Octane requires standard in-place deployment.

## Troubleshooting

Use **Observe > Logs** for site Nginx and PHP logs, **Commands** for safe one-off Artisan checks, and **Deployments** for complete build output. A failed deployment remains visible across the site until dismissed or superseded by a successful deployment.
