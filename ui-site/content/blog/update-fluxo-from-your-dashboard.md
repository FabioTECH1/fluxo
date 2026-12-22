---
title: "You can now update Fluxo without SSH"
excerpt: "Fluxo 0.4.72 lets you review releases and install updates from the dashboard. Here’s how to get started and what to expect when the dashboard disconnects."
category: Releases
date: 2026-12-22
image: /blog/fluxo-dashboard-updates.webp
imageAlt: Blue update arrows surround the Fluxo logo in a browser window connected to a server.
---

Fluxo used to tell you when an update was available, then leave you to install it over SSH. With Fluxo 0.4.72, you can finish the job right in the dashboard.

Say you’re about to deploy a site when the update banner appears. You can read the release notes, dismiss the banner and get on with your deployment. When you’re ready to update, select the version badge at the top of the dashboard. It takes you straight to **Fluxo Updates**.

## Getting the updater on an older server

Check the version badge first. If you’re on 0.4.72 or later, you already have the updater. If you’re running 0.4.71 or earlier, you’ll need SSH once more to install it.

Before upgrading, check that you have recent off-server backups of your apps and Fluxo data. Keep root SSH or provider console access handy for recovery. If your version predates 0.4.61, follow the [older installation guide](https://fluxo.fabiotech.dev/docs/operations/baseline-bridge) first.

For versions 0.4.61 through 0.4.71, connect over SSH and run the usual installer.

```bash
curl -fsSL https://fluxo.fabiotech.dev/install.sh | sudo bash
```

## Updating from the dashboard

Open the dashboard over HTTPS and go to [Settings > System](https://fluxo.fabiotech.dev/docs/operations/settings#fluxo-updates). The **Fluxo Updates** card shows your installed version and the last time Fluxo checked for a release.

Select **Check for updates** to look again. When an update is available, you’ll see **Release notes** and **Review update** instead.

![Fluxo Updates showing the installed version, latest release and review button.](/blog/fluxo-dashboard-updates-card.png)

*These screenshots illustrate an update from v0.4.72 to v0.4.73.*

## You decide when to install

If a few days have passed since you dismissed the banner, another release may have come out. **Review update** checks again and shows you the exact version you’ll get. You can still cancel at this point.

To start, enter your current Fluxo password and select **Update Fluxo**. Fluxo verifies the installer and reuses your saved installation choices. If scheduled tasks block the update, let them finish and review it again.

## What if the dashboard disconnects?

A brief disconnect is normal while Fluxo restarts. The installer runs on your server, so closing the tab won’t interrupt it. Reopen the dashboard to check progress.

![Fluxo has verified the installer and is installing the update.](/blog/fluxo-dashboard-updates-progress.png)

Once the dashboard reconnects, Fluxo checks which version is running. When you see **Fluxo updated successfully**, select **Refresh dashboard** and sign in again if prompted. The version badge should now show the release you chose.

If you run into any issues updating Fluxo, [let us know on GitHub](https://github.com/FabioTECH1/fluxo/issues).
