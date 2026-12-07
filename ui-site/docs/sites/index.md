---
title: Create a Site
description: Choose an application type and create a correctly configured Fluxo site.
---

# Create a site

Open **Sites** and select **Add Site**. The application type controls the provisioning steps, Nginx template, available settings, default deployment script, logs, and optional features.

## Switch between sites

Select the site title to search by domain, application, PHP version or repository
and branch. Switching keeps the current section when supported by the target
site. WordPress configuration stays open for another WordPress site. Unavailable
settings pages fall back to **Settings > General**; other incompatible pages
fall back to Overview. Unsaved editor changes still
require confirmation. Site-specific query parameters and selected resource IDs
are not carried to another site.

## Application types

| Type | Use it for | Runtime model |
|---|---|---|
| Laravel (PHP) | Laravel PHP applications | PHP-FPM and package-aware features |
| Laravel (Go) | Applications built with `go.laravel.com` | Native executable, managed web process, and selected compiler |
| Laravel (Rust) | Applications built with `laravel-rust` | Cargo-built executable, managed web process, and selected compiler |
| PHP | Frameworks and custom PHP applications | PHP-FPM without automatic Artisan commands |
| WordPress | A fresh or managed WordPress installation | PHP-FPM, MySQL/MariaDB, WP-CLI, in-place files |
| Node.js | Next.js, Nuxt, and generic Node applications | Managed server process or static build |
| Python | Django, Flask, FastAPI, and generic Python services | Per-site virtual environment and managed server process |
| HTML | Plain files or repository-backed static sites | Files served directly by Nginx |

For language-specific setup, see [Laravel PHP](./laravel.md),
[Laravel Go](./laravel-go.md), or [Laravel Rust](./laravel-rust.md).

Choose the actual operating model, not the language used to write the source. A TypeScript Next.js app is still a **Node.js** site. A static export built by Next.js is a **Node.js** site in **Static build** mode.

::: warning Choose the application type carefully
The application type and deployment strategy are fixed when the site is created. Fluxo shows the selected type in **Settings > General**, but does not convert an existing site between Laravel, PHP, WordPress, Node.js, Python, or HTML because those types use different provisioning, runtime, and deployment behavior. Create a new site and migrate the application when its operating model must change.
:::

## Laravel language and compiler

Select **Laravel**, then choose **PHP**, **Go**, or **Rust**. Go and Rust require
an installed, usable compiler. Their version selector preselects the server
default when ready and lets you choose an installed alternative. If the default
is unavailable, review the healthy alternatives or install a compiler from
[Runtime](../operations/runtimes.md).

The chosen compiler is saved for that site. Changing the server default later
doesn't switch existing sites. Site-level changes live in **Settings > General**
and take effect on the next deployment.

For Go and Rust, supply a connected GitHub repository, review the internal port,
and optionally attach a supported database. Their setup guides explain the
project requirements and first build. They use standard deployment with separate
compiled releases.

## Domain

Enter the primary hostname without a scheme or path, for example `app.example.com`. Point its DNS records at the server before requesting a certificate.

The domain becomes part of the site path and generated configuration, so choose the production hostname carefully. Additional domains can be added after creation.

## Source control

WordPress does not require Git and hides source-control fields by default. Laravel Go and Rust require a repository and a connected GitHub account with access to it. Other site types can use a connected account, repository, and branch.

Connect GitHub under **Settings > Source Control** first when the repository is private. Fluxo can then list repositories and branches and configure access for the site. The saved account controls that site's Git options. To replace an expired token without losing its site links or rotating the deploy key, use **Update token** or **Reconnect** on the existing account. See [GitHub integration and recovery](/deployments/github).

## Database

Laravel, PHP, and Python sites can optionally attach an available database. WordPress requires an available MySQL or MariaDB database. You can select an unassigned database or create one from the site form.

Every attached application database requires a dedicated username and password. Fluxo does not place the `fluxo`, `root`, or `postgres` control-plane account in application configuration. When you create the database from the site form, Fluxo creates and grants the dedicated account; when you select an existing database, enter a dedicated account that already has access. Fluxo verifies the credentials before provisioning the site.

Attaching a database records the relationship and writes the dedicated credentials to supported application defaults. It does not imply that deleting the site will delete the database; deletion asks separately. When you choose to delete attached databases, Fluxo also removes their dedicated users if no other database uses them. Administrative accounts and users with shared or broader privileges are kept.

## Application port

Node.js server apps, Python, Laravel Go, and Laravel Rust use an internal port
behind Nginx. When you choose one of these types, Fluxo suggests a port not
assigned to another site. Your manually entered value is preserved, and site
creation checks the final port again. A suggestion doesn't prove that an
unmanaged service isn't listening there. PHP and static sites don't need an
application port.

## Advanced settings

Zero-downtime deployment is enabled by default for supported Git-backed application types. Laravel Go and Rust use standard deployment with their own staged compiled releases; their strategy cannot be changed to the generic zero-downtime mode. Generic zero-downtime deployment requires a repository because each deployment creates a release from source. Select standard deployment during creation when an application must be updated in place or needs Laravel Octane. The strategy cannot be changed later.

The web directory is relative to the site root. Laravel and WordPress normally use `/public`; a custom PHP application may use another directory.

## Provisioning progress

After confirmation, Fluxo replaces the generic form with application-aware progress. Keep the page open until the API reports success or an actionable error. Successful creation opens the site's Overview.

Site creation configures hosting but does not always deploy application code. Review the application-specific page below for the next step.
