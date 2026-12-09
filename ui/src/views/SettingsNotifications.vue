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
          <li v-for="channel in orderedChannels" :key="channel.channel"
            class="flex items-center justify-between gap-4 py-3 first:pt-2 last:pb-0">
            <div class="min-w-0 space-y-1">
              <h3 class="text-sm font-semibold">{{ labels[channel.channel] }}</h3>
              <p v-if="channel.secret_set" class="text-xs"
                :class="channel.enabled ? 'text-green-700 dark:text-green-400' : 'text-gray-600 dark:text-gray-400'">
                {{ channel.enabled ? 'Alerts on' : 'Alerts off' }}
              </p>
              <p v-if="channel.channel === 'email' && channel.secret_set" class="break-words text-sm text-gray-600 dark:text-gray-400">
                {{ channel.recipients?.length ? channel.recipients.join(', ') : 'Uses the admin email' }}
              </p>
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
      confirm-text="Save settings" :loading="savingChannel" :confirm-disabled="telegramNeedsConnection"
      @submit="formRef?.requestSubmit()"
      @update:model-value="closeChannel">
      <form v-if="draft" ref="formRef" class="space-y-4" @submit.prevent="saveChannel">
        <ErrorAlert v-if="saveError" :message="saveError" />
        <template v-if="draft.channel === 'email'">
          <FormGroup label="SMTP provider" for-attr="notification-smtp-provider">
            <select id="notification-smtp-provider" :value="smtpProvider" :class="fieldClass" :disabled="savingChannel"
              @change="selectSMTPProvider(($event.target as HTMLSelectElement).value as SMTPProvider)">
              <option v-for="(preset, provider) in smtpPresets" :key="provider" :value="provider">{{ preset.label }}</option>
            </select>
          </FormGroup>
          <FormGroup v-if="smtpPreset.regions" label="Region" for-attr="notification-smtp-region">
            <select id="notification-smtp-region" :value="draft.smtp_host" :class="fieldClass" :disabled="savingChannel"
              @change="selectSMTPRegion(($event.target as HTMLSelectElement).value)">
              <option value="">Choose your sending region</option>
              <option v-for="region in smtpPreset.regions" :key="region.host" :value="region.host">{{ region.label }}</option>
            </select>
          </FormGroup>
          <div class="grid grid-cols-1 gap-4 sm:grid-cols-3">
            <FormGroup class="sm:col-span-2" label="SMTP host" for-attr="notification-smtp-host">
              <input id="notification-smtp-host" v-model.trim="draft.smtp_host" required maxlength="253" :class="fieldClass"
                :placeholder="smtpPreset.hostPlaceholder ?? 'smtp.example.com'" :disabled="savingChannel">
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
                :class="fieldClass" :placeholder="smtpPreset.usernamePlaceholder" autocomplete="off" :disabled="savingChannel">
            </FormGroup>
          </div>
          <FormGroup :label="secretLabel.email" for-attr="notification-secret" :hint="secretHint">
            <PasswordInput id="notification-secret" v-model="draft.secret" :allow-generate="false" :minlength="0"
              :required="smtpPasswordRequired" :maxlength="4096" :disabled="savingChannel"
              :placeholder="smtpPreset.passwordPlaceholder"
              :described-by="secretHint ? 'notification-secret-hint' : undefined" />
          </FormGroup>
          <FormGroup label="Sender email" for-attr="notification-email-from" :hint="smtpPreset.senderHint">
            <input id="notification-email-from" v-model.trim="draft.from" required maxlength="254"
              type="email" :class="fieldClass" :disabled="savingChannel"
              :aria-describedby="smtpPreset.senderHint ? 'notification-email-from-hint' : undefined">
          </FormGroup>
          <FormGroup label="Recipient emails" for-attr="notification-recipients"
            hint="Leave blank to use the admin email from General settings. Separate multiple addresses with commas or new lines.">
            <textarea id="notification-recipients" v-model="draft.recipientText" rows="3" maxlength="6400"
              :class="fieldClass" :disabled="savingChannel" aria-describedby="notification-recipients-hint" />
          </FormGroup>
        </template>
        <FormGroup v-else :label="secretLabel[draft.channel]" for-attr="notification-secret" :hint="secretHint">
          <input v-if="draft.channel === 'slack' || draft.channel === 'discord'" id="notification-secret"
            v-model.trim="draft.secret" type="url" autocomplete="off" spellcheck="false" maxlength="512"
            :placeholder="webhookPlaceholder[draft.channel]" :required="!draft.secret_set" :class="fieldClass"
            :disabled="savingChannel" aria-describedby="notification-secret-hint">
          <PasswordInput v-else id="notification-secret" v-model="draft.secret" :allow-generate="false" :minlength="0"
            :required="!draft.secret_set" :maxlength="512" :disabled="savingChannel"
            secret-name="bot token" placeholder="Paste your bot token"
            :described-by="secretHint ? 'notification-secret-hint' : undefined"
            @update:model-value="telegramTokenEdited" />
          <template v-if="draft.channel === 'slack' || draft.channel === 'discord'" #hint>
            <span v-if="secretHint" class="block">{{ secretHint }}</span>
            <a :href="webhookSetup[draft.channel].url" target="_blank" rel="noopener noreferrer"
              class="font-medium text-blue-700 underline dark:text-blue-300">{{ webhookSetup[draft.channel].label }}</a>.
            {{ webhookSetup[draft.channel].instruction }}
          </template>
        </FormGroup>
        <template v-if="draft.channel === 'telegram'">
          <FormGroup v-if="telegramManual" label="Chat ID or channel username" for-attr="notification-chat"
            hint="Add your bot to the group or channel before sending a test.">
            <input id="notification-chat" v-model.trim="draft.chat_id" required maxlength="32" :class="fieldClass"
              :disabled="savingChannel" aria-describedby="notification-chat-hint">
          </FormGroup>
          <div v-else class="space-y-3">
            <p v-if="telegramChat" role="status" class="text-sm text-green-700 dark:text-green-400">
              Telegram chat connected. Save settings to send a test.
            </p>
            <template v-else-if="telegramLink?.id">
              <p role="status" class="text-sm text-gray-600 dark:text-gray-400">
                {{ telegramWaiting ? 'Waiting for you to tap Start in Telegram.'
                  : telegramLink.simulated ? 'The demo simulates Telegram. Try opening or copying the link.'
                  : 'Open the link on either device and tap Start in Telegram.' }}
              </p>
              <div class="flex flex-wrap items-center gap-3">
                <a v-if="telegramLink.url" :href="telegramLink.url" target="_blank" rel="noopener noreferrer"
                  class="text-sm font-medium text-blue-700 hover:underline dark:text-blue-300" @click="openTelegram">
                  Open in Telegram
                </a>
                <AppButton v-if="telegramLink.url" size="sm" variant="secondary" aria-live="polite" @click="copyTelegramLink">
                  {{ telegramCopyStatus === 'copied' ? 'Copied' : 'Copy link' }}
                </AppButton>
                <AppButton size="sm" variant="secondary" :loading="connectingTelegram" @click="connectTelegram(true)">
                  Check connection
                </AppButton>
              </div>
              <FormGroup v-if="telegramCopyStatus === 'manual'" label="Connection link" for-attr="telegram-connection-url"
                hint="Select and copy this link to open it on your phone.">
                <input id="telegram-connection-url" ref="telegramCopyField" :value="telegramLink.url" readonly
                  :class="fieldClass" aria-describedby="telegram-connection-url-hint" @focus="telegramCopyField?.select()">
              </FormGroup>
            </template>
            <template v-else>
              <p class="text-sm text-gray-600 dark:text-gray-400">
                Get a bot token from
                <a href="https://t.me/BotFather" target="_blank" rel="noopener noreferrer"
                  class="text-blue-700 underline dark:text-blue-300">BotFather</a>, then paste it above.
              </p>
              <AppButton size="sm" variant="secondary" :loading="connectingTelegram"
                :disabled="!draft.secret.trim() && !draft.secret_set" @click="connectTelegram()">
                Get connection link
              </AppButton>
            </template>
          </div>
          <button type="button" :disabled="savingChannel" class="text-sm font-medium text-blue-700 hover:underline dark:text-blue-300"
            @click="switchTelegramMode">
            {{ telegramManual ? 'Connect a private chat' : 'Enter a chat manually' }}
          </button>
        </template>
        <button type="submit" class="hidden" aria-hidden="true" tabindex="-1"></button>
      </form>
    </BaseModal>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onActivated, onBeforeUnmount, onDeactivated, onMounted, ref } from 'vue';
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
import type { NotificationChannel, NotificationChannelUpdate, NotificationDestination, NotificationSettings, TelegramConnection } from '../types/deploymentNotifications';
import { apiErrorMessage } from '../utils/apiError';
import { getSMTPProvider, smtpPresets, type SMTPProvider } from '../utils/smtpPresets';

const labels = { email: 'Email', telegram: 'Telegram', slack: 'Slack', discord: 'Discord' };
const secretLabel = { telegram: 'Bot token', slack: 'Webhook URL', discord: 'Webhook URL', email: 'SMTP password' };
const webhookPlaceholder = {
  slack: 'https://hooks.slack.com/services/T…/B…/…',
  discord: 'https://discord.com/api/webhooks/123…/…',
};
const webhookSetup = {
  slack: {
    label: 'Open Slack apps', url: 'https://api.slack.com/apps',
    instruction: 'Enable Incoming Webhooks for your app and choose a channel.',
  },
  discord: {
    label: 'Discord webhook guide', url: 'https://support.discord.com/hc/en-us/articles/228383668-Intro-to-Webhooks',
    instruction: 'In Discord, go to Server Settings → Integrations → Webhooks.',
  },
};
const smtpPorts = { starttls: 587, tls: 465 };
const fieldClass = 'w-full rounded-lg border border-gray-300 bg-white px-3 py-2 text-sm text-gray-900 focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100';

const settings = ref<NotificationSettings>();
const orderedChannels = computed(() => {
  const channels = settings.value?.channels ?? [];
  return (Object.keys(labels) as NotificationChannel[]).flatMap(name => channels.find(channel => channel.channel === name) ?? []);
});
const draft = ref<(NotificationDestination & { secret: string; recipientText: string }) | null>(null);
const smtpProvider = ref<SMTPProvider>('custom');
const smtpPreset = computed(() => smtpPresets[smtpProvider.value]);
const smtpPasswordRequired = computed(() => {
  const edit = draft.value;
  if (edit?.channel !== 'email') return false;
  const saved = settings.value?.channels.find(channel => channel.channel === 'email');
  return !edit.secret_set || edit.smtp_host?.toLowerCase() !== saved?.smtp_host?.toLowerCase() || edit.username !== saved?.username;
});
const secretHint = computed(() => {
  if (!draft.value?.secret_set) return undefined;
  return smtpPasswordRequired.value ? 'Enter the password for these SMTP settings.' : 'Leave empty to keep the saved value.';
});
const formRef = ref<HTMLFormElement>();
const loading = ref(true);
const savingChannel = ref(false);
const testing = ref<NotificationChannel | null>(null);
const toggling = ref<NotificationChannel | null>(null);
const loadError = ref('');
const saveError = ref('');
const telegramManual = ref(false);
const telegramChat = ref('');
const telegramLink = ref<TelegramConnection>();
const telegramOpened = ref(false);
const telegramWaiting = ref(false);
const telegramCopyStatus = ref<'idle' | 'copied' | 'manual'>('idle');
const telegramCopyField = ref<HTMLInputElement>();
let telegramCopyTimer: ReturnType<typeof setTimeout> | undefined;
const connectingTelegram = ref(false);
const telegramNeedsConnection = computed(() => draft.value?.channel === 'telegram' && !telegramManual.value && !telegramChat.value);
let telegramRequest: AbortController | undefined;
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
  resetTelegramConnection();
  telegramManual.value = channel.secret_set;
  smtpProvider.value = getSMTPProvider(channel.smtp_host);
  saveError.value = '';
  draft.value = {
    smtp_port: smtpPorts.starttls, smtp_tls: 'starttls', ...channel,
    secret: '', recipientText: channel.recipients?.join('\n') || '',
  };
}

function closeChannel(open: boolean) {
  if (!open) {
    resetTelegramConnection();
    draft.value = null;
  }
}

function resetTelegramConnection() {
  telegramRequest?.abort();
  telegramRequest = undefined;
  connectingTelegram.value = false;
  telegramLink.value = undefined;
  telegramChat.value = '';
  telegramOpened.value = false;
  telegramWaiting.value = false;
  telegramCopyStatus.value = 'idle';
  clearTimeout(telegramCopyTimer);
}

function telegramTokenEdited() {
  if (draft.value?.channel === 'telegram') {
    resetTelegramConnection();
    saveError.value = '';
  }
}

function switchTelegramMode() {
  resetTelegramConnection();
  saveError.value = '';
  telegramManual.value = !telegramManual.value;
}

async function connectTelegram(check = false) {
  const edit = draft.value;
  const id = check ? telegramLink.value?.id : undefined;
  if (edit?.channel !== 'telegram' || telegramManual.value || telegramRequest || (check && !id)) return;
  const request = new AbortController();
  telegramRequest = request;
  connectingTelegram.value = true;
  telegramWaiting.value = false;
  saveError.value = '';
  try {
    const signal = AbortSignal.any([request.signal, AbortSignal.timeout(15000)]);
    const result = await apiClient.connectTelegram(edit.secret.trim(), id, signal);
    if (telegramRequest !== request) return;
    if (!check) telegramLink.value = result;
    else if (result.chat_id) telegramChat.value = result.chat_id;
    else telegramWaiting.value = true;
  } catch (error) {
    if (telegramRequest !== request) return;
    resetTelegramConnection();
    saveError.value = apiErrorMessage(error, 'Could not connect to Telegram. Try again.');
  } finally {
    if (telegramRequest === request) {
      telegramRequest = undefined;
      connectingTelegram.value = false;
    }
  }
}

function checkTelegramOnReturn() {
  if (telegramOpened.value && !telegramChat.value) void connectTelegram(true);
}

function openTelegram(event: MouseEvent) {
  if (telegramLink.value?.simulated) {
    event.preventDefault();
    void connectTelegram(true);
    return;
  }
  telegramOpened.value = true;
}

async function copyTelegramLink() {
  const link = telegramLink.value;
  if (!link?.url) return;
  const focused = document.activeElement as HTMLElement | null;
  clearTimeout(telegramCopyTimer);
  try {
    await navigator.clipboard.writeText(link.url);
  } catch {
    if (telegramLink.value !== link) return;
    telegramCopyStatus.value = 'manual';
    await nextTick();
    if (telegramLink.value !== link) return;
    telegramCopyField.value?.focus();
    telegramCopyField.value?.select();
    try {
      if (!document.execCommand('copy')) return;
    } catch {
      return;
    }
    focused?.focus();
  }
  if (telegramLink.value !== link) return;
  telegramCopyStatus.value = 'copied';
  telegramCopyTimer = setTimeout(() => { telegramCopyStatus.value = 'idle'; }, 2000);
}

function setEncryption(value: string) {
  const edit = draft.value;
  if (!edit || (value !== 'starttls' && value !== 'tls')) return;
  const preset = smtpPreset.value;
  if (edit.smtp_port === smtpPorts[edit.smtp_tls ?? 'starttls'] ||
    (edit.smtp_tls === preset.encryption && edit.smtp_port === preset.port)) {
    edit.smtp_port = value === preset.encryption ? preset.port : smtpPorts[value];
  }
  edit.smtp_tls = value;
}

function selectSMTPProvider(provider: SMTPProvider) {
  const edit = draft.value;
  if (edit?.channel !== 'email') return;
  smtpProvider.value = provider;
  if (provider === 'custom') return;
  const preset = smtpPreset.value;
  edit.smtp_host = preset.host ?? '';
  edit.smtp_port = preset.port;
  edit.smtp_tls = preset.encryption;
  edit.username = preset.username ?? '';
  edit.secret = '';
  saveError.value = '';
}

function selectSMTPRegion(host: string) {
  const edit = draft.value;
  if (edit?.channel !== 'email' || edit.smtp_host === host) return;
  edit.smtp_host = host;
  edit.secret = '';
  saveError.value = '';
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
  if (!edit || !settings.value || savingChannel.value || telegramNeedsConnection.value) return;
  if (smtpPasswordRequired.value && !edit.secret) {
    saveError.value = 'Enter the SMTP password for this account.';
    return;
  }
  savingChannel.value = true;
  saveError.value = '';
  const update = channelUpdate(edit);
  if (edit.channel === 'telegram' && !telegramManual.value) update.chat_id = telegramChat.value;
  if (edit.secret) update.secret = edit.channel === 'email' ? edit.secret : edit.secret.trim();
  if (edit.channel === 'email') {
    update.recipients = edit.recipientText.split(/[,\n]/).map(value => value.trim()).filter(Boolean);
  }
  try {
    const saved = await updateChannel(edit.channel, update);
    closeChannel(false);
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

onMounted(() => window.addEventListener('focus', checkTelegramOnReturn));
onBeforeUnmount(() => {
  window.removeEventListener('focus', checkTelegramOnReturn);
  resetTelegramConnection();
});
onDeactivated(() => {
  if (draft.value?.channel === 'telegram') closeChannel(false);
});
onActivated(load);
</script>
