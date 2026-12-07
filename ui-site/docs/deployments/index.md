---
title: Deployment Workflow
description: Understand Fluxo deployment triggers, queues, output, and managed runtime hooks.
---

# Deployment workflow

Fluxo records every deployment and processes deployments for the same site sequentially. A deployment can be triggered manually, by a GitHub webhook, by rollback, or by a repository synchronization event.

## Before the first deployment

Confirm:

- The repository and branch are correct.
- Private-repository access is configured.
- The environment file contains production values.
- The deployment script matches the application.
- The selected application runtime and any frontend build tools are installed.
- For Laravel Go or Rust, the site has a usable selected compiler.
- The site web directory or static output directory matches the build.

## Start a deployment

Select **Deploy** from the site header and confirm the action. Fluxo navigates to the site's Deployments page, creates a pending record, and streams output as the queue starts it.

Deployments for one site run one at a time in creation order. Separate sites can deploy independently, but managed Go and Rust builds share a host build slot.

## Managed deployment phases

For current managed scripts, Fluxo owns the surrounding lifecycle:

1. Prepare the repository or a new release directory.
2. Link shared state required by the strategy.
3. Run the editable application commands.
4. Activate the release when using zero downtime.
5. Run managed hooks, such as process restarts or package-driven Laravel reloads.
6. Verify a server-rendered Node application's internal port.
7. Record commit metadata, status, output, and activity.
8. Clean older successful releases.

Most deployments have a ten-minute deadline. Go deployments have a 15-minute
deadline that includes checkout, application commands, and activation. Rust has
separate limits of ten minutes for checkout, 50 minutes for the build, and three
minutes for activation, within its outer deployment deadline. Recovery has a separate
bounded allowance. These limits don't guarantee that a particular project fits
in the server's memory or completes in time.

Laravel Go and Rust use a standard source checkout with separate compiled
releases and an HTTP health check. Their activation restarts the managed web
process, so requests can be briefly unavailable. See the
[Go](../sites/laravel-go.md) and [Rust](../sites/laravel-rust.md) guides for their
build inputs and assets.

## Statuses

| Status | Meaning |
|---|---|
| Pending | Waiting for the site's deployment worker |
| Running | Script or managed runtime hooks are executing |
| Success | Application commands and required hooks completed |
| Failed | A command, timeout, activation, restart, or health check failed |

## Deployment history

History stores the branch, commit hash, message, author, trigger source, timestamps, and retained output. Long command output and live replay are bounded; a truncation marker indicates omitted older output. The list is paginated and remains the audit record after a failure alert has been dismissed or cleared by a later successful deployment.

**Duration** appears between the deployer and relative date, and beside status in deployment output. It measures from the actual start through completion of deployment commands, required hooks, health checks and any rollback/cleanup. Time waiting to start is excluded. A running duration increases until the result is recorded.

Older history, deployments interrupted before an observed finish, and repository-sync records without timing show **—**. Fluxo does not estimate their duration from creation or last-update timestamps. Retrying creates a separate deployment attempt; dismissing a failure leaves its timing intact. The live demo includes illustrative known and unavailable durations.

## Environment exposure

The site's `.env` remains a file used by the application. Fluxo does not export every environment entry into deployment-process variables unless **Expose environment variables to deployment script** is enabled.

Reserved `FLUXO_` variables are provided by Fluxo and cannot be overridden by the site environment.
