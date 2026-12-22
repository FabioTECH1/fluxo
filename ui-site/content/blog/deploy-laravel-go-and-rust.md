---
title: "Beyond PHP: Deploy Laravel Go and Rust with Fluxo"
excerpt: "Run Laravel PHP, Go and Rust on the same VPS. Fluxo builds your Go and Rust apps from GitHub, manages their web processes and checks each release after startup."
category: Releases
date: 2026-12-22
image: /blog/laravel-go-rust.webp
imageAlt: The Go gopher and Rust crab holding a server with the Laravel logo.
featured: true
---

If you already deploy Laravel PHP apps with Fluxo, you can now use the same dashboard to deploy [Laravel Go](https://laravel.com/go) and [Laravel Rust](https://laravel.com/rust). We added both options in Fluxo 0.4.63.

Say your storefront runs on Laravel PHP. You’re building a mobile API in Go and trying out Rust for product search. All three can share a VPS, with separate settings and deployment histories. When you change how search results are ranked, you can deploy the search service on its own.

![Go selected alongside PHP and Rust in the Laravel site creation form.](/blog/laravel-go-rust-create.png)

## Choose a compiler for each site

Under **Sites > Add Site**, choose **Laravel** and pick **Go** or **Rust**. Connect your GitHub repository and choose the compiler version your project needs.

You can install compilers under **Runtime > Go** or **Runtime > Rust**. If you want to try a newer Rust release on a staging site, select it there first. Your production site keeps its current compiler, even if you change the server default.

![Two installed Rust compilers with one marked as the default for new sites.](/blog/laravel-go-rust-runtime.png)

## What happens when you click Deploy?

Fluxo pulls your code from GitHub, compiles it on the server and runs the resulting executable as a web service. It also configures Nginx to forward requests from your domain to the app’s local port. You can leave that port closed on your firewall.

The deployment log shows which commit Fluxo is building, which compiler it picked and how far the build got. Fluxo runs Cargo with `--locked`. If your `Cargo.lock` is out of date, the build stops and the deployment log tells you why.

![Deployment log showing the Git commit, Rust compiler and build steps.](/blog/laravel-go-rust-deployment.png)

## After the build finishes

Fluxo restarts the web process and checks that the app responds. Requests can briefly fail during the restart. If the new release won’t start or fails its health check, Fluxo tries to restore the previous executable. The deployment log tells you whether that worked. [Rolling back the app](/docs/deployments/failures-rollbacks) leaves database migrations in place.

You can also manage scheduled tasks and queued jobs under **Overview > Laravel Features**. For the store, you might use **Scheduler** to refresh the search index overnight and a **Queue Worker** to process product changes throughout the day. Laravel Go also supports maintenance mode.

## Try it on your server

Before your first deploy, [check the available memory](/docs/getting-started/requirements#build-capacity). A 1 GiB VPS might run the finished app, but compiling it takes more room. Fluxo checks for at least 1,152 MiB of available RAM for Go or 1,280 MiB for Rust. Swap doesn’t count.

You can start with one service and leave your PHP app running as it is. Follow the [Laravel Go guide](/docs/sites/laravel-go) or the [Laravel Rust guide](/docs/sites/laravel-rust) to prepare your repository and deploy your first release.
