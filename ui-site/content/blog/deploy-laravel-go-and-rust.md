---
title: "Beyond PHP: Deploy Laravel Go and Rust with Fluxo"
excerpt: "Run Laravel PHP, Go, and Rust on the same VPS. Fluxo builds your Go and Rust apps from GitHub, manages their web processes, and checks each release after startup."
category: Releases
date: 2026-12-22
image: /blog/laravel-go-rust.webp?v=2
imageAlt: The Go gopher and Rust crab holding a server with the Laravel logo.
featured: true
---

If you’ve been using Fluxo to deploy Laravel applications in PHP, you now have two more options. Since Fluxo 0.4.63, you can deploy Laravel Go and Laravel Rust directly from GitHub using the same dashboard.

You can run PHP, Go, and Rust applications side by side on the same VPS. Each site has its own configuration, deployment history, and runtime settings, so you can choose the language that suits each project.

![Go selected alongside PHP and Rust in the Laravel site creation form.](/blog/laravel-go-rust-create.png)

## Choose a compiler for each site

Under **Sites > Add Site**, choose **Laravel** and select **Go** or **Rust**. Connect your GitHub repository and choose the compiler version your project needs.

You can install and manage compilers under **Runtime > Go** or **Runtime > Rust**. Want to try a newer compiler on a staging site? Select it there first. Your production site keeps its current compiler, even if you change the server default.

![Two installed Rust compilers with one marked as the default for new sites.](/blog/laravel-go-rust-runtime.png)

## What happens when you click Deploy?

If you’re coming from PHP, the biggest difference is the build step. Fluxo pulls your code from GitHub, compiles it on the server, and runs the resulting executable as a web service. It also configures Nginx to forward requests from your domain to the application’s local port. You can leave that port closed on your firewall.

The deployment log shows which commit Fluxo is building, which compiler it selected, and how far the build progressed.

For Rust, Fluxo runs Cargo with `--locked`. If your `Cargo.lock` is out of date, the build stops and the deployment log tells you why.

![Deployment log showing the Git commit, Rust compiler, and build steps.](/blog/laravel-go-rust-deployment.png)

## What happens after the build?

Fluxo restarts the web process and checks that your application responds. Requests can briefly fail during the restart.

If the new release won’t start or fails its health check, Fluxo tries to restore the previous compiled release. The deployment log tells you whether that worked. [Rolling back your application](/docs/deployments/failures-rollbacks) won’t undo database migrations.

You can also manage scheduled tasks and background jobs under **Overview > Laravel Features** using the **Scheduler** and **Queue Worker** controls. Laravel Go also supports maintenance mode.

## Before your first deployment

A 1 GiB VPS might run your compiled application but lack the memory to build it. Before compilation starts, Fluxo checks how much [RAM is available](/docs/getting-started/requirements#build-capacity).

- **Go** requires 1,152 MiB.
- **Rust** requires 1,280 MiB.

Swap doesn’t count toward these minimums.

Both [Laravel Go](https://laravel.com/go/docs/installation) and [Laravel Rust](https://laravel.com/rust/docs/installation) are in beta, so check for breaking changes before upgrading either framework.

## Get started

Follow Fluxo’s [Laravel Go guide](/docs/sites/laravel-go) or [Laravel Rust guide](/docs/sites/laravel-rust) to prepare your repository and deploy your first release.

For more on the frameworks themselves, see the [Laravel Go deployment guide](https://laravel.com/go/docs/deployment) and [Laravel Rust documentation](https://laravel.com/rust).
