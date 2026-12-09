---
title: Failure Notifications
description: Set up email, Telegram, Slack, or Discord alerts for failed deployments, scheduled backups, and certificate renewals.
---

# Set up failure notifications

As a Fluxo administrator, you can receive alerts about failures across the
sites on your server. Open **Settings > Notifications** to configure email,
Telegram, Slack, or Discord. You can turn on more than one channel.

## Failures that trigger alerts

| Alert | When Fluxo sends it |
|---|---|
| Deployment failed | An [application deployment](../deployments/failures-rollbacks.md) fails. |
| Scheduled backup failed | A [scheduled backup](./backups.md#run-and-monitor-a-backup) fails. |
| SSL renewal failed | Fluxo detects a failed renewal for an active [Let's Encrypt certificate](../site-management/domains-ssl.md#lets-encrypt-and-renewal) that expires within seven days or has already expired. |

When Fluxo knows the panel address, the alert includes a link to the failed
deployment, backup history, or certificate settings.

## Set up email

Use an SMTP account that can send from your chosen address.

1. Select **Set up** next to **Email**.
2. Select your **SMTP provider**. A preset fills in the available connection
   settings. If it asks for a **Region**, choose the region you send from. For
   other providers, select **Custom SMTP** and enter the host, port, and
   encryption type from your provider.
3. Enter the **SMTP username** and **SMTP password** from your provider. Some
   providers use an API key or app password in the password field.
4. Enter the **Sender email** your provider authorizes.
5. Enter up to 25 **Recipient emails**, separated by commas or new lines. To
   send to the admin email from **Settings > General**, leave the field blank.
6. Select **Save settings**.

If you use the admin email, Fluxo reads it when sending each message. Entering
recipients in **Recipient emails** replaces that default. If you leave the
field blank without an admin email, Fluxo asks for an address before you can
complete setup or turn on alerts.

## Connect a private Telegram chat

1. In Telegram, open [BotFather](https://t.me/BotFather) and send `/newbot` to
   create a bot and get its token. See the [Telegram bot setup guide](https://core.telegram.org/bots/tutorial).
2. In Fluxo, select **Set up** next to **Telegram**.
3. Paste the token into **Bot token**.
4. Select **Get connection link**.
5. Select **Open in Telegram** or **Copy link** to open the link on another
   device.
6. In the bot chat, tap **Start**.
7. In Fluxo, select **Check connection** if the chat still shows as waiting.
8. When Fluxo shows **Telegram chat connected**, select **Save settings**.

### Send alerts to a group or channel

1. In Telegram, add the bot to the group or give it permission to post in the
   channel.
2. In the Fluxo Telegram settings, select **Enter a chat manually**.
3. Enter the bot token and the destination's numeric chat ID or public channel
   username, such as `@ops_alerts`.
4. Select **Save settings**.

## Set up Slack

1. Open [Slack apps](https://api.slack.com/apps) and create or select an app in
   your workspace.
2. Enable **Incoming Webhooks** in the app's settings.
3. Select **Add New Webhook to Workspace** and authorize the channel where you
   want to receive alerts. See [Slack's incoming webhook guide](https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/).
4. Copy the webhook URL for that channel.
5. In Fluxo, select **Set up** next to **Slack**.
6. Paste the URL into **Webhook URL**.
7. Select **Save settings**.

## Set up Discord

1. In Discord, open **Server Settings > Integrations > Webhooks**.
2. Create a webhook and choose the text channel where you want to receive
   alerts. See [Discord's webhook guide](https://support.discord.com/hc/en-us/articles/228383668-Intro-to-Webhooks).
3. Copy the webhook URL.
4. In Fluxo, select **Set up** next to **Discord**.
5. Paste the URL into **Webhook URL**.
6. Select **Save settings**.

## Test delivery and turn on alerts

When you first save a channel, it shows **Alerts off**. You can send a test
while alerts are off.

1. On the configured channel, select **Manage > Send test**.
2. Confirm that **Fluxo test notification** arrives at your destination.
3. Select **Manage > Turn on alerts**. The channel shows **Alerts on**.

For an existing channel, use **Manage > Edit settings** to update its
destination. Fluxo encrypts passwords, bot tokens, and webhook URLs. When you
edit settings for the same connection, leave its secret field blank to keep the
saved value. To pause failure alerts, select **Manage > Turn off alerts**.

## Troubleshoot delivery

- If a test email fails, check your SMTP host, port, encryption, username, and
  password against your provider's settings. Check that your server can reach
  the SMTP port and that the provider accepts your sender address.
- If Telegram stays on the connection step, check that you tapped **Start**
  through the link from Fluxo. If the link expires, request another one. If the
  bot already uses a webhook for incoming updates, enter the chat manually or
  use a separate bot. See [Telegram's update delivery options](https://core.telegram.org/bots/api#getupdates).
- If Slack or Discord rejects a test, check that the webhook still exists for
  the channel you selected. If you create a replacement, paste its URL under
  **Manage > Edit settings** and try again.
