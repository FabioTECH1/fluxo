---
title: Laravel Go
description: Create and deploy a Laravel Go application with a selected compiler and a managed web process.
---

# Laravel Go sites

Use this guide to deploy an application built with `go.laravel.com`. Fluxo builds
a native executable and serves it through Nginx. Choose **Laravel > Go** for
this framework; this site type does not provide a general-purpose Go service
template.

## Before you begin

- Use a host with working systemd build scopes and unified cgroup v2 memory
  controls. Review [build capacity](../getting-started/requirements.md#build-capacity);
  the general 1 GB server minimum is insufficient for these managed builds.
- Connect the GitHub account that can access your repository. See
  [GitHub integration](../deployments/github.md).
- Install a usable compiler in **Runtime > Go**. See
  [Go compiler management](../operations/runtimes.md#go).
- Commit your module files and application source. The selected compiler must
  satisfy the project's Go requirements.
- Install Node.js if your deployment builds frontend assets or runs local
  Inertia server-side rendering (SSR).
- Prepare an application database account if needed. You can also create a site
  without attaching a database.

## Create and deploy the site

1. Open **Sites > Add Site**, select **Laravel**, then select **Go**.
2. Complete the shared [site creation steps](./index.md#laravel-language-and-compiler),
   including compiler, repository, port, and optional database choices.
3. Review the created site's environment and run its first deployment.

Fluxo uses standard deployment with a managed build and activation sequence.
The checkout stays at the site root while compiled releases live separately.
Application commands remain editable under deployment settings. The defaults
download Go modules, build frontend assets when `package.json` exists, compile
the application, and stage its runtime files. An attached database enables the
default migration step.

After activation, Fluxo restarts the managed web process and checks its HTTP
health endpoint. Requests can be briefly unavailable during that restart.
Confirm that the deployment succeeds and that the site responds through Nginx.

## Configure the application

On creation, Fluxo uses `.env.example` when present, applies production and
database settings, and generates a missing application key. An existing `.env`
is preserved. Keep secrets and uploads outside disposable compiled releases.

Use the [Environment guide](../site-management/environment.md) to edit values
and apply changes. Use [Laravel features](../site-management/laravel-features.md)
for Scheduler, Queue Worker, and maintenance controls, and
[Commands](../site-management/commands.md) for one-off application commands.

## Enable Inertia SSR

For managed local SSR, set `INERTIA_SSR=true` in the site's environment and
provide a `build:ssr` npm script. The default deployment builds the SSR bundle
and retains its production Node dependencies with the release.

For local SSR, `INERTIA_SSR_URL` defaults to `http://127.0.0.1:13714`. Assign a
different explicit loopback port to each local SSR site. Fluxo manages the SSR
process and its log alongside the app; it doesn't silently change that port.
An external HTTP or HTTPS URL uses the external SSR server instead. In that
mode the default frontend helper runs the regular build; you operate the external
SSR service and its bundle deployment separately.

Deploy or restart the application after changing SSR settings. Disabling local
SSR retires its owned process. Saved custom deployment commands must still
produce the files and dependencies required by final capture.

When you update Node.js in **Runtime**, Fluxo switches managed local SSR to the
new binary and checks its health. The Go web app keeps running, and a stopped
SSR service stays stopped.

## Diagnose a failed deployment

- If the compiler is missing or incompatible, review the site's **Go version**
  in **Settings > General** and the compiler status in Runtime.
- If a build waits or stops for memory, reduce competing work or increase
  available memory. See [build capacity](../getting-started/requirements.md#build-capacity).
- If activation fails, inspect the application log and internal port. Fluxo
  reports whether it restored the previous release.
- If older history can't establish its exact compiler identity, deploy that
  commit once with a verified compiler before using its new history entry for
  rollback. See [Failures and rollbacks](../deployments/failures-rollbacks.md).
