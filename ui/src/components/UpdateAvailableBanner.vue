<template>
  <section v-if="visible || watching" aria-label="Fluxo update" class="mx-auto w-full max-w-6xl px-6 pt-3">
    <NoticeBanner :message="message" :tone="failure ? 'warning' : 'info'">
      <template #actions>
        <a v-if="releaseURL" :href="releaseURL" target="_blank" rel="noopener noreferrer" class="text-sm font-medium hover:underline">Release notes</a>
        <AppButton v-if="canUpdate && !watching && !completed" size="sm" @click="open = true">Review update</AppButton>
        <AppButton v-if="completed" size="sm" @click="refresh">Refresh dashboard</AppButton>
        <button v-if="!watching" type="button" class="p-2" :aria-label="`Dismiss Fluxo ${latestVersion} update notice`" @click="dismiss">
          <XMarkIcon class="h-4 w-4" aria-hidden="true" />
        </button>
      </template>
    </NoticeBanner>
    <BaseModal v-if="canUpdate" v-model="open" title="Update Fluxo" max-width="max-w-md" :loading="sending"
      confirm-text="Update Fluxo" :confirm-disabled="!password || sending" @submit="start">
      <form class="space-y-4 text-sm text-gray-700 dark:text-gray-300" @submit.prevent="start">
        <p class="font-semibold">Fluxo v{{ currentVersion }} → v{{ latestVersion }}</p>
        <p>The dashboard will disconnect briefly while Fluxo restarts. The update continues if you close this page.</p>
        <p>Fluxo will reuse your saved installation choices. Keep SSH access available in case recovery is needed.</p>
        <label class="block" for="panel-update-password">Current password</label>
        <PasswordInput id="panel-update-password" v-model="password" autocomplete="current-password"
          placeholder="Enter your Fluxo password" :allow-generate="false" :minlength="1" :disabled="sending" required />
        <ErrorAlert :message="error" />
      </form>
    </BaseModal>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue';
import { XMarkIcon } from '@heroicons/vue/24/outline';
import { apiClient } from '../api/client';
import { apiErrorMessage } from '../utils/apiError';
import NoticeBanner from './NoticeBanner.vue';
import BaseModal from './BaseModal.vue';
import PasswordInput from './PasswordInput.vue';
import ErrorAlert from './ErrorAlert.vue';
import AppButton from './AppButton.vue';

const path = '/api/v1/panel-update';
const dismissalKey = 'fluxo_dismissed_update_version';
const visible = ref(false), open = ref(false), sending = ref(false), canUpdate = ref(false);
const currentVersion = ref(''), latestVersion = ref(''), releaseURL = ref('');
const password = ref(''), error = ref(''), phase = ref(''), detail = ref('');
const secure = () => globalThis.location?.protocol === 'https:';
const watching = computed(() => ['launch_unconfirmed', 'queued', 'verifying', 'installing', 'reconnecting'].includes(phase.value));
const completed = computed(() => phase.value === 'completed');
const failure = computed(() => ['incompatible', 'blocked', 'verification_failed', 'installation_failed', 'interrupted', 'unconfirmed'].includes(phase.value));
const message = computed(() => {
  switch (phase.value) {
    case 'launch_unconfirmed': return 'Checking whether the update started…';
    case 'incompatible': return 'This release needs the SSH installer. No update was applied.';
    case 'queued': return 'Preparing the Fluxo update…';
    case 'verifying': return 'Verifying the Fluxo installer…';
    case 'installing': return `Installing Fluxo v${latestVersion.value}. The dashboard may disconnect briefly.`;
    case 'reconnecting': return 'Reconnecting to Fluxo…';
    case 'completed': return `Fluxo v${latestVersion.value} is ready.`;
    case 'verification_failed': return 'Could not verify the installer. No update was applied.';
    case 'blocked': return 'Server maintenance or a release change blocked the update. Review it again.';
    case 'interrupted': return 'Fluxo could not confirm that setup finished. Check the service over SSH before retrying.';
    case 'installation_failed': return 'Fluxo setup did not finish. Check /var/lib/fluxo-panel-update/last.log over SSH before retrying.';
    case 'unconfirmed': return detail.value;
    default: return `Fluxo v${latestVersion.value} is available. Running v${currentVersion.value}.`;
  }
});
let timer: ReturnType<typeof setTimeout> | undefined;
let disposed = false, disconnected = 0, operation = '';
function refresh() { window.location.reload(); }
watch(open, value => { if (!value) { password.value = ''; error.value = ''; } });
function dismiss() {
  visible.value = false;
  try { localStorage.setItem(dismissalKey, latestVersion.value); } catch { /* Session only. */ }
}
function poll() {
  if (!disposed && watching.value) timer = setTimeout(readStatus, 3000);
}
async function readStatus() {
  try {
    const result = await apiClient.get(path, { useCache: false, bypassCache: true });
    if (!result?.phase || (operation && result.id !== operation)) throw new Error();
    canUpdate.value = secure() && !!releaseURL.value;
    if (result.phase === 'idle') return;
    if (result.phase === 'completed') {
      const running = await apiClient.getVersion();
      if (running.version === result.target) {
        if (operation) { phase.value = 'completed'; refresh(); }
        return;
      }
      if (!operation && running.version !== result.from) return;
      detail.value = 'The running Fluxo version differs from the last update. Review the installed version before retrying.';
      phase.value = 'unconfirmed';
    } else {
      if (!operation && result.target !== latestVersion.value && releaseURL.value) {
        if (['queued', 'verifying', 'installing'].includes(result.phase)) releaseURL.value = '';
        else if (currentVersion.value !== result.target && currentVersion.value !== result.from) return;
      }
      phase.value = result.phase;
    }
    disconnected = 0;
    if (watching.value) {
      latestVersion.value = result.target;
      operation = result.id;
    } else {
      operation = '';
      if (result.phase === 'incompatible' && result.target === latestVersion.value) canUpdate.value = false;
    }
    visible.value = true;
  } catch {
    if (!operation) return;
    phase.value = 'reconnecting';
    if (++disconnected >= 40) {
      phase.value = 'unconfirmed';
      detail.value = 'Could not confirm the update. Refresh the dashboard or check the update log over SSH.';
      canUpdate.value = false;
    }
  } finally { poll(); }
}
async function start() {
  if (!secure() || sending.value || !password.value || watching.value || !canUpdate.value) return;
  sending.value = true;
  error.value = '';
  try {
    const result = await apiClient.post(path, { target: latestVersion.value, password: password.value });
    if (!result?.id || !['queued','launch_unconfirmed'].includes(result.phase)) throw new Error('Could not confirm the update request.');
    operation = result.id;
    phase.value = result.phase;
    open.value = false;
    poll();
  } catch (e) {
    error.value = apiErrorMessage(e, 'Check the update status before retrying.');
    await readStatus();
    if (watching.value) open.value = false;
  } finally {
    password.value = '';
    sending.value = false;
  }
}
onMounted(async () => {
  try {
    const status = await apiClient.getUpdateStatus();
    if (status?.check_available && status.update_available && status.current_version && status.latest_version && status.release_url) {
      currentVersion.value = status.current_version;
      latestVersion.value = status.latest_version;
      releaseURL.value = status.release_url;
      visible.value = true;
      try { visible.value = localStorage.getItem(dismissalKey) !== latestVersion.value; } catch { /* Session only. */ }
    }
  } catch { /* A running operation is independent of release discovery. */ }
  await readStatus();
});
onUnmounted(() => { disposed = true; clearTimeout(timer); });
</script>
