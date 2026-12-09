<template>
  <SkeletonLoader v-if="loading && !settings" type="card" />
  <div v-else class="space-y-6">
    <div v-if="loadError" class="space-y-3">
      <ErrorAlert :message="loadError" />
      <AppButton variant="secondary" :loading="loading" @click="load">Try again</AppButton>
    </div>

    <template v-if="settings">
      <Card>
        <h2 class="text-lg font-semibold">Notifications</h2>
        <p class="mt-1 text-sm text-gray-600 dark:text-gray-400">
          Get notified about deployment, scheduled backup, and SSL renewal failures.
        </p>

        <ul class="mt-4 divide-y divide-gray-200 dark:divide-gray-800">
          <li v-for="channel in settings.channels" :key="channel.channel"
            class="flex items-center justify-between gap-4 py-3 first:pt-2 last:pb-0">
            <div class="min-w-0 space-y-1">
              <h3 class="text-sm font-semibold">{{ labels[channel.channel] }}</h3>
              <p v-if="channel.secret_set" class="text-xs"
                :class="channel.enabled ? 'text-green-700 dark:text-green-400' : 'text-gray-600 dark:text-gray-400'">
                {{ channel.enabled ? 'Alerts on' : 'Alerts off' }}
              </p>
              <p v-if="channel.channel === 'email' && channel.recipients?.length"
                class="break-words text-sm text-gray-600 dark:text-gray-400">{{ channel.recipients.join(', ') }}</p>
              <p v-if="channel.last_error && channel.enabled" class="text-sm text-red-700 dark:text-red-400">
                {{ channel.last_error }}
              </p>
            </div>
            <TableActionMenu v-if="channel.secret_set" trigger-label="Manage" class="w-20 shrink-0"
              :aria-label="`Manage ${labels[channel.channel]}`" :width="160"
              :items="[
                { id: 'edit', label: 'Edit settings' },
                { id: 'test', label: 'Send test', disabled: testing !== null },
                { id: 'delivery', label: channel.enabled ? 'Turn off alerts' : 'Turn on alerts' },
              ]" :disabled="toggling !== null || loading" :loading="toggling === channel.channel"
              @select="action => handleChannelAction(channel, action)" />
            <AppButton v-else variant="secondary" size="sm" class="w-20 shrink-0 justify-center" :disabled="toggling !== null"
              :aria-label="`Set up ${labels[channel.channel]}`" @click="openChannel(channel)">
              Set up
            </AppButton>
          </li>
        </ul>
      </Card>
    </template>

    <BaseModal :model-value="draft !== null" :title="draft ? `${labels[draft.channel]} notifications` : ''"
      confirm-text="Save settings" :loading="savingChannel" @submit="formRef?.requestSubmit()"
      @update:model-value="closeChannel">
      <form v-if="draft" ref="formRef" class="space-y-4" @submit.prevent="saveChannel">
        <ErrorAlert v-if="saveError" :message="saveError" />
        <FormGroup v-if="draft.channel === 'telegram'" label="Chat ID or channel username" for-attr="notification-chat"
          hint="Start a chat with your bot or add it to the group or channel first.">
          <input id="notification-chat" v-model.trim="draft.chat_id" required maxlength="32" :class="fieldClass"
            :disabled="savingChannel" aria-describedby="notification-chat-hint">
        </FormGroup>
        <template v-if="draft.channel === 'email'">
          <div class="grid grid-cols-1 gap-4 sm:grid-cols-3">
            <FormGroup class="sm:col-span-2" label="SMTP host" for-attr="notification-smtp-host">
              <input id="notification-smtp-host" v-model.trim="draft.smtp_host" required maxlength="253" :class="fieldClass"
                placeholder="smtp.example.com" :disabled="savingChannel">
            </FormGroup>
            <FormGroup label="SMTP port" for-attr="notification-smtp-port">
              <input id="notification-smtp-port" v-model.number="draft.smtp_port" required type="number"
                min="1" max="65535" :class="fieldClass" :disabled="savingChannel">
            </FormGroup>
          </div>
          <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <FormGroup label="Encryption" for-attr="notification-smtp-tls">
              <select id="notification-smtp-tls" :value="draft.smtp_tls" :class="fieldClass" :disabled="savingChannel"
                @change="setEncryption(($event.target as HTMLSelectElement).value)">
                <option value="starttls">STARTTLS (port 587)</option>
                <option value="tls">TLS on connect (port 465)</option>
              </select>
            </FormGroup>
            <FormGroup label="SMTP username" for-attr="notification-smtp-username">
              <input id="notification-smtp-username" v-model.trim="draft.username" required maxlength="320"
                :class="fieldClass" autocomplete="off" :disabled="savingChannel">
            </FormGroup>
          </div>
          <FormGroup label="Sender email" for-attr="notification-email-from">
            <input id="notification-email-from" v-model.trim="draft.from" required maxlength="254"
              type="email" :class="fieldClass" :disabled="savingChannel">
          </FormGroup>
          <FormGroup label="Recipient emails" for-attr="notification-recipients" hint="Separate addresses with a comma or a new line.">
            <textarea id="notification-recipients" v-model="draft.recipientText" rows="3" required maxlength="6400"
              :class="fieldClass" :disabled="savingChannel" aria-describedby="notification-recipients-hint" />
          </FormGroup>
        </template>
        <FormGroup :label="secretLabel[draft.channel]" for-attr="notification-secret"
          :hint="draft.secret_set ? 'Leave empty to keep the saved value.' : undefined">
          <input v-if="draft.channel === 'slack' || draft.channel === 'discord'" id="notification-secret"
            v-model.trim="draft.secret" type="url" autocomplete="off" spellcheck="false" maxlength="512"
            :placeholder="webhookPlaceholder[draft.channel]" :required="!draft.secret_set" :class="fieldClass"
            :disabled="savingChannel" :aria-describedby="draft.secret_set ? 'notification-secret-hint' : undefined">
          <PasswordInput v-else id="notification-secret" v-model="draft.secret" :allow-generate="false" :minlength="0"
            :required="!draft.secret_set" :maxlength="draft.channel === 'email' ? 4096 : 512" :disabled="savingChannel"
            :secret-name="draft.channel === 'telegram' ? 'bot token' : 'password'"
            :placeholder="draft.channel === 'telegram' ? 'Paste your bot token' : 'Enter your SMTP password'"
            :described-by="draft.secret_set ? 'notification-secret-hint' : undefined" />
        </FormGroup>
        <button type="submit" class="hidden" aria-hidden="true" tabindex="-1"></button>
      </form>
    </BaseModal>
  </div>
</template>

<script setup lang="ts">
import { onActivated, ref } from 'vue';
import { apiClient } from '../api/client';
import AppButton from '../components/AppButton.vue';
import BaseModal from '../components/BaseModal.vue';
import Card from '../components/Card.vue';
import ErrorAlert from '../components/ErrorAlert.vue';
import FormGroup from '../components/FormGroup.vue';
import SkeletonLoader from '../components/SkeletonLoader.vue';
import PasswordInput from '../components/PasswordInput.vue';
import TableActionMenu from '../components/TableActionMenu.vue';
import { useToast } from '../composables/useToast';
import type { NotificationChannel, NotificationChannelUpdate, NotificationDestination, NotificationSettings } from '../types/deploymentNotifications';
import { apiErrorMessage } from '../utils/apiError';

const labels = { telegram: 'Telegram', slack: 'Slack', discord: 'Discord', email: 'Email' };
const secretLabel = { telegram: 'Bot token', slack: 'Webhook URL', discord: 'Webhook URL', email: 'SMTP password' };
const webhookPlaceholder = {
  slack: 'https://hooks.slack.com/services/T…/B…/…',
  discord: 'https://discord.com/api/webhooks/123…/…',
};
const smtpPorts = { starttls: 587, tls: 465 };
const fieldClass = 'w-full rounded-lg border border-gray-300 bg-white px-3 py-2 text-sm text-gray-900 focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100';

const settings = ref<NotificationSettings>();
const draft = ref<(NotificationDestination & { secret: string; recipientText: string }) | null>(null);
const formRef = ref<HTMLFormElement>();
const loading = ref(true);
const savingChannel = ref(false);
const testing = ref<NotificationChannel | null>(null);
const toggling = ref<NotificationChannel | null>(null);
const loadError = ref('');
const saveError = ref('');
const { addToast } = useToast();
let requestID = 0;

async function load() {
  const request = ++requestID;
  loading.value = true;
  loadError.value = '';
  try {
    const value = await apiClient.getNotificationSettings();
    if (request === requestID) settings.value = value;
  } catch (error) {
    if (request === requestID) loadError.value = apiErrorMessage(error, 'Could not load notification settings.');
  } finally {
    if (request === requestID) loading.value = false;
  }
}

function openChannel(channel: NotificationDestination) {
  saveError.value = '';
  draft.value = {
    smtp_port: smtpPorts.starttls, smtp_tls: 'starttls', ...channel,
    secret: '', recipientText: channel.recipients?.join('\n') || '',
  };
}

function closeChannel(open: boolean) {
  if (!open) draft.value = null;
}

function setEncryption(value: string) {
  const edit = draft.value;
  if (!edit || (value !== 'starttls' && value !== 'tls')) return;
  if (edit.smtp_port === smtpPorts[edit.smtp_tls ?? 'starttls']) edit.smtp_port = smtpPorts[value];
  edit.smtp_tls = value;
}

function channelUpdate(channel: NotificationDestination): NotificationChannelUpdate {
  const update: NotificationChannelUpdate = { revision: channel.revision, enabled: channel.enabled };
  if (channel.channel === 'telegram') update.chat_id = channel.chat_id;
  if (channel.channel === 'email') {
    const { smtp_host, smtp_port, smtp_tls, username, from, recipients } = channel;
    Object.assign(update, { smtp_host, smtp_port, smtp_tls, username, from, recipients });
  }
  return update;
}

async function updateChannel(channel: NotificationChannel, update: NotificationChannelUpdate) {
  const saved = await apiClient.saveNotificationChannel(channel, update);
  if (settings.value) {
    settings.value.channels = settings.value.channels.map(item => item.channel === channel ? saved : item);
  }
  return saved;
}

function handleChannelAction(channel: NotificationDestination, action: string) {
  if (action === 'edit') openChannel(channel);
  if (action === 'test') void sendTest(channel.channel);
  if (action === 'delivery') void toggleChannel(channel);
}

async function toggleChannel(channel: NotificationDestination) {
  if (!channel.secret_set || toggling.value || loading.value) return;
  const enabled = !channel.enabled;
  toggling.value = channel.channel;
  try {
    await updateChannel(channel.channel, { ...channelUpdate(channel), enabled });
    addToast(`${labels[channel.channel]} notifications turned ${enabled ? 'on' : 'off'}.`, 'success');
  } catch (error) {
    addToast(apiErrorMessage(error, 'Could not change the notification setting.'), 'error');
  } finally {
    toggling.value = null;
  }
}

async function saveChannel() {
  const edit = draft.value;
  if (!edit || !settings.value || savingChannel.value) return;
  savingChannel.value = true;
  saveError.value = '';
  const update = channelUpdate(edit);
  if (edit.secret) update.secret = edit.channel === 'email' ? edit.secret : edit.secret.trim();
  if (edit.channel === 'email') {
    update.recipients = edit.recipientText.split(/[,\n]/).map(value => value.trim()).filter(Boolean);
  }
  try {
    const saved = await updateChannel(edit.channel, update);
    draft.value = null;
    addToast(`${labels[saved.channel]} settings saved.`, 'success');
  } catch (error) {
    saveError.value = apiErrorMessage(error, 'Could not save the channel settings.');
  } finally {
    savingChannel.value = false;
  }
}

async function sendTest(channel: NotificationChannel) {
  if (testing.value) return;
  testing.value = channel;
  try {
    const result = await apiClient.testNotificationChannel(channel);
    addToast(result?.simulated ? 'Test simulated in the demo.' : `Test sent to ${labels[channel]}.`, 'success');
  } catch (error) {
    addToast(apiErrorMessage(error, 'Could not send the test notification.'), 'error');
  } finally {
    testing.value = null;
  }
}

onActivated(load);
</script>
