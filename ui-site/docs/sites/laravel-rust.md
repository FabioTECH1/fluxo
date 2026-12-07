---
title: Laravel Rust
description: Create and deploy a Laravel Rust application with Cargo, a selected compiler, and a managed web process.
---

# Laravel Rust sites

Use this guide to deploy an application built with the `laravel-rust` framework.
Fluxo builds a native executable with Cargo and serves it through Nginx. Choose
**Laravel > Rust** for this framework; this site type does not provide a
general-purpose Rust service template.

## Before you begin

- Use a host with working systemd build scopes and unified cgroup v2 memory
  controls. Review [build capacity](../getting-started/requirements.md#build-capacity);
  the general 1 GB server minimum is insufficient for these managed builds.
- Connect the GitHub account that can access your repository. See
  [GitHub integration](../deployments/github.md).
- Install a ready compiler in **Runtime > Rust**. See
  [Rust compiler management](../operations/runtimes.md#rust).
- Commit `Cargo.toml`, `Cargo.lock`, and application source. The compiler must
  satisfy the selected package's Rust minimum and any supported
  `rust-toolchain` or `rust-toolchain.toml` requirement.
- For a workspace, make the web application unambiguous through Cargo's default
  members and binary selection. Fluxo checks the native normal dependencies
  and active features of the selected application.
- Install Node.js if your deployment builds frontend assets.
- If you attach a database, enable its driver in the selected application's
  framework dependency. Features enabled only by a sibling, development, or
  build dependency don't establish support for the web binary.

## Create and deploy the site

1. Open **Sites > Add Site**, select **Laravel**, then select **Rust**.
2. Complete the shared [site creation steps](./index.md#laravel-language-and-compiler),
   including compiler, repository, port, and optional database choices.
3. Review the created site's environment and run its first deployment.

Fluxo uses standard deployment with separate compiled releases. The default
commands build frontend assets when `package.json` exists, run Cargo with
`--release --locked` for the selected native package and binary, and stage the
executable and runtime assets. An attached database enables the default
migration step. Saved application commands remain editable.

After activation, Fluxo restarts the managed web process and checks `/up`.
Requests can be briefly unavailable during that restart. Scheduler continues
to use the last health-accepted release until the candidate passes. Confirm
that the deployment succeeds and that the site responds through Nginx.

## Configure the application

On creation, Fluxo uses `.env.example` when present and applies production and
database settings. It preserves a populated effective application key and
generates a unique key when missing. If a template alias would change that
key, Fluxo preserves its effective value or refuses before writing. Existing
`.env` files are retained.

Use the [Environment guide](../site-management/environment.md#laravel-go-and-rust)
for Rust value parsing and application restarts. Use
[Laravel features](../site-management/laravel-features.md) for Scheduler and
Queue Worker. Rust maintenance mode is not provided by the feature controls.

## Build Inertia SSR assets

If `INERTIA_SSR` is enabled, provide a frontend package with a `build:ssr`
script. The default deployment removes stale SSR output, runs that script, and
requires a regular, nonempty `bootstrap/ssr/app.js` in the captured release.
Backend-only apps can leave SSR disabled and omit frontend tooling.

Configure SSR according to the application framework. The managed local Node
SSR service described in the [Go guide](./laravel-go.md#enable-inertia-ssr)
is specific to Laravel Go.

## Diagnose a failed deployment

- If compiler review needs dependencies, complete an ordinary deployment to
  populate the site's Cargo cache before reviewing a different compiler. Review
  and apply don't fetch missing dependencies.
- If Cargo selection or driver checks fail, inspect the selected package,
  binary, lockfile, and active framework features.
- If asset capture fails, remove links or mounted directories from served
  source trees and check that required SSR output was built for this release.
- If a build stops for memory or times out, review
  [build capacity](../getting-started/requirements.md#build-capacity) and
  [deployment failures](../deployments/failures-rollbacks.md).
