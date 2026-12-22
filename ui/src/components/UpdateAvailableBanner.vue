<template>
  <BaseModal :model-value="progressOpen" :title="completed ? 'Fluxo updated successfully' : failure ? 'Update needs attention' : 'Updating Fluxo'"
    max-width="max-w-md" :hide-footer="watching" :show-close="failure" :dismiss-on-escape="failure" :dismiss-on-backdrop="false"
    @update:model-value="value => { if (!value && failure) closeProgress() }">
    <div class="space-y-5">
      <div role="status" aria-live="polite" class="flex items-start gap-3">
        <span class="flex h-12 w-12 shrink-0 items-center justify-center rounded-xl" :class="failure ? 'bg-amber-50 text-amber-700 dark:bg-amber-500/10 dark:text-amber-400' : completed ? 'bg-green-50 text-green-600 dark:bg-green-500/10 dark:text-green-400' : 'bg-blue-50 text-blue-600 dark:bg-blue-500/10 dark:text-blue-400'">
          <ExclamationTriangleIcon v-if="failure" class="size-6" aria-hidden="true" />
          <CheckCircleIcon v-else-if="completed" class="size-7" aria-hidden="true" />
          <ArrowPathIcon v-else class="size-6 animate-spin motion-reduce:animate-none" aria-hidden="true" />
        </span>
        <div class="min-w-0">
          <p v-if="updateFrom && updateTo" class="font-semibold text-gray-900 dark:text-gray-100">v{{ updateFrom }}
            <span class="whitespace-nowrap"><ArrowRightIcon class="mx-1 inline-block size-4 align-middle" stroke-width="2" aria-hidden="true" /><span class="sr-only">to </span>v{{ updateTo }}</span></p>
          <p class="mt-1 text-sm leading-6 wrap-anywhere text-gray-600 dark:text-gray-400">{{ message }}</p>
        </div>
      </div>
      <ol class="space-y-3" aria-label="Update progress">
        <li v-for="step in steps" :key="step.label" class="flex items-center gap-2.5 text-sm" :class="step.state === 'pending' ? 'text-gray-500 dark:text-gray-400' : 'text-gray-900 dark:text-gray-100'" :aria-current="step.state === 'current' ? 'step' : undefined">
          <CheckCircleIcon v-if="step.state === 'complete'" class="size-4 shrink-0 text-green-600 dark:text-green-400" aria-hidden="true" />
          <ArrowPathIcon v-else-if="step.state === 'current'" class="size-4 shrink-0 animate-spin text-blue-600 motion-reduce:animate-none" aria-hidden="true" />
          <ExclamationTriangleIcon v-else-if="step.state === 'failed'" class="size-4 shrink-0 text-red-600" aria-hidden="true" />
          <span v-else class="size-4 shrink-0 rounded-full border border-gray-300 dark:border-gray-600" aria-hidden="true"></span>
          <span>{{ step.label }}</span><span class="sr-only">{{ step.state }}</span>
        </li>
      </ol>
      <p v-if="watching" class="text-sm leading-6 text-gray-500 dark:text-gray-400">Fluxo will reconnect automatically. You can safely close this page.</p>
    </div>
    <template #footer>
      <AppButton v-if="completed" @click="refresh">Refresh dashboard</AppButton>
      <template v-else-if="failure">
        <AppButton variant="secondary" @click="closeProgress">Close</AppButton>
        <AppButton v-if="phase === 'unconfirmed'" @click="retryStatus">Check status</AppButton>
        <AppButton v-else-if="canUpdate && ['blocked','verification_failed'].includes(phase)" @click="closeProgress(); review()">Review update</AppButton>
      </template>
    </template>
  </BaseModal>
  <Teleport v-if="settingsTarget" :to="settingsTarget">
    <Card>
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex flex-wrap items-center gap-3">
          <h2 class="text-lg font-semibold">Fluxo Updates</h2>
          <StatusBadge v-if="!watching && !failure && checked" :variant="available ? 'blue' : 'green'" :label="available ? 'Update available' : 'Up to date'" />
        </div>
        <div v-if="!watching" class="flex flex-wrap items-center gap-3">
          <button v-if="available" type="button" class="text-sm font-medium text-blue-600 hover:underline dark:text-blue-400" :disabled="checking" @click="notesOpen = true">Release notes</button>
          <AppButton v-if="available && canUpdate" size="sm" :loading="checking" :disabled="sending" @click="review">{{ checking ? 'Checking…' : 'Review update' }}</AppButton>
          <AppButton v-else variant="secondary" size="sm" :disabled="sending" :loading="checking" @click="check(true)">{{ checking ? 'Checking…' : 'Check for updates' }}</AppButton>
        </div>
      </div>
      <dl class="mt-4 flex flex-wrap gap-x-10 gap-y-3 text-sm">
        <div v-if="currentVersion"><dt class="text-gray-500 dark:text-gray-400">Installed version</dt><dd class="mt-1 font-medium">v{{ currentVersion }}</dd></div>
        <div v-if="available"><dt class="text-gray-500 dark:text-gray-400">Latest version</dt><dd class="mt-1 font-medium">v{{ latestVersion }}</dd></div>
        <div v-if="checkedAt"><dt class="text-gray-500 dark:text-gray-400">Last checked</dt><dd class="mt-1 font-medium">{{ checkedAt }}</dd></div>
      </dl>
      <p v-if="failure && !progressOpen" role="status" class="mt-4 text-sm">{{ message }}</p>
      <p v-else-if="!checking && !checked" role="status" class="mt-4 text-sm">Couldn’t check for updates. Try again shortly.</p>
      <p v-else-if="available && !secure()" class="mt-4 text-sm">Open the dashboard over HTTPS to update Fluxo.</p>
    </Card>
  </Teleport>
  <section v-if="!settingsTarget && visible && !progressOpen" aria-label="Fluxo update" class="mx-auto w-full max-w-6xl px-6 pt-3">
    <NoticeBanner :message="message" :tone="failure ? 'warning' : 'info'">
      <template #actions>
        <button v-if="releaseURL" type="button" class="text-sm font-medium hover:underline" :disabled="checking" @click="notesOpen = true">Release notes</button>
        <AppButton v-if="canUpdate && !watching && !completed" size="sm" :loading="checking" @click="review">{{ checking ? 'Checking…' : 'Review update' }}</AppButton>
        <AppButton v-if="completed" size="sm" @click="refresh">Refresh dashboard</AppButton>
        <button v-if="!watching" :disabled="checking" type="button" class="p-2" :aria-label="`Dismiss Fluxo ${latestVersion} update notice`" @click="dismiss">
          <XMarkIcon class="h-4 w-4" aria-hidden="true" />
        </button>
      </template>
    </NoticeBanner>
  </section>
  <template v-if="settingsTarget || visible || watching">
    <BaseModal v-model="notesOpen" :title="`Fluxo v${latestVersion} release notes`" max-width="max-w-lg">
      <div class="space-y-3 text-sm leading-6 text-gray-700 dark:text-gray-300">
        <p v-if="!notes.length">Release notes aren’t available here yet.</p>
        <template v-for="(line, index) in notes" :key="index">
          <h4 v-if="line.startsWith('#')" class="font-semibold text-gray-950 dark:text-white">{{ line.replace(/^#+\s*/, '') }}</h4>
          <p v-else class="wrap-anywhere">{{ line.replace(/^[-*]\s+/, '• ') }}</p>
        </template>
        <a v-if="releaseURL && releaseURL.startsWith('https://github.com/')" :href="releaseURL" target="_blank" rel="noopener noreferrer" class="inline-block text-blue-600 hover:underline dark:text-blue-400">View on GitHub</a>
      </div>
      <template #footer>
        <AppButton variant="secondary" @click="notesOpen = false">Close</AppButton>
      </template>
    </BaseModal>
    <BaseModal v-if="canUpdate" v-model="open" title="Update Fluxo" max-width="max-w-md" :loading="sending"
      confirm-text="Update Fluxo" :confirm-disabled="!password || sending" @submit="start">
      <form class="space-y-4 text-sm text-gray-700 dark:text-gray-300" @submit.prevent="start">
        <p class="font-semibold">Fluxo v{{ currentVersion }}
          <span class="whitespace-nowrap"><ArrowRightIcon class="mx-1 inline-block size-4 align-middle" stroke-width="2" aria-hidden="true" /><span class="sr-only">to </span>v{{ latestVersion }}</span></p>
        <p>The dashboard will disconnect briefly while Fluxo restarts. The update continues if you close this page.</p>
        <p>Fluxo will reuse your saved installation choices. Keep SSH access available in case recovery is needed.</p>
        <label class="block" for="panel-update-password">Current password</label>
        <PasswordInput id="panel-update-password" v-model="password" autocomplete="current-password"
          placeholder="Enter your Fluxo password" :allow-generate="false" :minlength="1" :disabled="sending" required />
        <ErrorAlert :message="error" />
      </form>
    </BaseModal>
  </template>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue';
import { XMarkIcon, ArrowPathIcon, ArrowRightIcon, CheckCircleIcon, ExclamationTriangleIcon } from '@heroicons/vue/24/outline';
import { apiClient } from '../api/client';
import { apiErrorMessage } from '../utils/apiError';
import NoticeBanner from './NoticeBanner.vue';
import BaseModal from './BaseModal.vue';
import PasswordInput from './PasswordInput.vue';
import ErrorAlert from './ErrorAlert.vue';
import AppButton from './AppButton.vue';

import Card from './Card.vue';
import StatusBadge from './StatusBadge.vue';

defineProps<{ settingsTarget?: HTMLElement | null }>();
const checking = ref(false), checked = ref(false), checkedAt = ref('');
const available = computed(() => !!releaseURL.value && !completed.value);
const notesOpen = ref(false);
const notes = ref<string[]>([]);
const path = '/api/v1/panel-update';
const dismissalKey = 'fluxo_dismissed_update_version';
const visible = ref(false), open = ref(false), sending = ref(false), canUpdate = ref(false);
const currentVersion = ref(''), latestVersion = ref(''), releaseURL = ref('');
const password = ref(''), error = ref(''), phase = ref(''), detail = ref('');
const secure = () => globalThis.location?.protocol === 'https:';
const watching = computed(() => ['launch_unconfirmed', 'queued', 'verifying', 'installing', 'reconnecting', 'confirming'].includes(phase.value));
const completed = computed(() => phase.value === 'completed');
const failure = computed(() => ['incompatible', 'blocked', 'verification_failed', 'installation_failed', 'interrupted', 'unconfirmed'].includes(phase.value));
const progressOpen = ref(false), updateFrom = ref(''), updateTo = ref('');
const lastStage = ref(0);
const schedulerWait = ref(false);
const steps = computed(() => {
  const labels = ['Update requested', 'Installer verified', 'Update installed', 'Dashboard reconnected', 'Installed version confirmed'];
  const stage = completed.value ? labels.length : lastStage.value;
  return labels.map((label, i) => ({
    label, state: i === 2 && stage === 3 ? 'pending' : i < stage ? 'complete' : i > stage ? 'pending' : failure.value ? 'failed' : 'current',
  }));
});
const message = computed(() => {
  switch (phase.value) {
    case 'launch_unconfirmed': return 'Checking whether the update started…';
    case 'incompatible': return 'This release needs the SSH installer. No update was applied.';
    case 'queued': return 'Preparing the Fluxo update…';
    case 'verifying': return schedulerWait.value ? 'Waiting for scheduled tasks to finish…' : 'Verifying the Fluxo installer…';
    case 'installing': return `Installing Fluxo v${latestVersion.value}. The dashboard may disconnect briefly.`;
    case 'confirming': return 'Confirming the installed version…';
    case 'reconnecting': return 'Reconnecting to Fluxo…';
    case 'completed': return `You’re now running Fluxo v${updateTo.value}.`;
    case 'verification_failed': return 'Could not verify the installer. No update was applied.';
    case 'blocked': return schedulerWait.value ? 'Scheduled tasks are still running. Try again in a minute.' : 'Server maintenance or a release change blocked the update. Review it again.';
    case 'interrupted': return `Fluxo could not confirm that setup for v${updateTo.value} finished. Check the service over SSH before retrying.`;
    case 'installation_failed': return `Fluxo v${updateTo.value} setup did not finish. Check /var/lib/fluxo-panel-update/last.log over SSH before retrying.`;
    case 'unconfirmed': return detail.value;
    default: return `Fluxo v${latestVersion.value} is available. Running v${currentVersion.value}.`;
  }
});
let timer: ReturnType<typeof setTimeout> | undefined;
let disposed = false, disconnected = 0, operation = '';
const pendingKey = 'fluxo_panel_update_id';
function track(id: string, from: string, target: string) {
  operation = id;
  updateFrom.value = from;
  updateTo.value = target;
  if (!currentVersion.value) currentVersion.value = from;
  if (!latestVersion.value) latestVersion.value = target;
  progressOpen.value = true;
  notesOpen.value = open.value = false;
  try { sessionStorage.setItem(pendingKey, id); } catch { /* Server status still survives reload. */ }
}
function forgetOperation() {
  operation = '';
  try { sessionStorage.removeItem(pendingKey); } catch { /* Storage unavailable. */ }
}
function closeProgress() {
  progressOpen.value = false;
  forgetOperation();
  if (!checked.value && !completed.value && !checking.value) void check();
}
function retryStatus() {
  disconnected = 0;
  phase.value = 'reconnecting';
  void readStatus();
}
function refresh() { closeProgress(); window.location.reload(); }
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
    if (!result?.phase) throw new Error();
    if (operation && result.id !== operation) {
      forgetOperation();
      progressOpen.value = false;
      phase.value = '';
      lastStage.value = 0;
    }
    schedulerWait.value = result.scheduler_wait === true;
    if (operation || ['queued', 'verifying', 'installing'].includes(result.phase)) {
      track(result.id, result.from, result.target);
      if (result.phase === 'installing' || result.phase === 'installation_failed' || schedulerWait.value) lastStage.value = 2;
      else if (['queued','verifying','verification_failed','incompatible'].includes(result.phase)) lastStage.value = 1;
      else if (result.phase === 'blocked') lastStage.value = 2;
    }
    canUpdate.value = secure() && !!releaseURL.value;
    if (result.phase === 'idle') {
      if (!checked.value && !checking.value) void check();
      return;
    }
    if (result.phase === 'completed') {
      if (operation) {
        lastStage.value = 4;
        phase.value = 'confirming';
      }
      const running = await apiClient.getVersion();
      if (running.version === result.target) {
        if (operation) { phase.value = 'completed'; currentVersion.value = running.version; checked.value = true; }
        return;
      }
      if (!operation && running.version !== result.from) return;
      detail.value = 'The running Fluxo version differs from the last update. Review the installed version before retrying.';
      phase.value = 'unconfirmed';
    } else {
      if (result.target !== latestVersion.value && releaseURL.value) {
        if (operation) releaseURL.value = '';
        else if (['incompatible', 'blocked', 'verification_failed'].includes(result.phase)
          || (currentVersion.value !== result.target && currentVersion.value !== result.from)) {
          phase.value = '';
          return;
        }
      }
      updateTo.value = result.target;
      phase.value = result.phase;
    }
    disconnected = 0;
    if (watching.value) {
      latestVersion.value = result.target;
      operation = result.id;
    } else {
      if (!progressOpen.value) forgetOperation();
      if (result.phase === 'incompatible' && result.target === latestVersion.value) canUpdate.value = false;
    }
    visible.value = true;
  } catch {
    if (!operation) {
      if (checking.value && secure() && releaseURL.value) {
        phase.value = 'unconfirmed';
        detail.value = 'Couldn’t confirm the update status. Try checking again.';
      }
      return;
    }
    // Losing contact alone cannot prove installation succeeded.
    if (phase.value === 'installing') lastStage.value = 3;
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
    track(result.id, currentVersion.value, latestVersion.value);
    lastStage.value = result.phase === 'queued' ? 1 : 0;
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
async function review() {
  if (checking.value || watching.value || sending.value || !canUpdate.value) return;
  await check(true);
  if (!disposed && checked.value && available.value && canUpdate.value && !watching.value) open.value = true;
}
async function check(manual = false) {
  if (checking.value || watching.value || sending.value) return;
  if (completed.value) phase.value = '';
  checking.value = true;
  const wasVisible = visible.value;
  const status = await apiClient.getUpdateStatus(manual).catch(() => null);
  if (disposed) return;
  currentVersion.value = status?.current_version || currentVersion.value;
  checked.value = !!status?.check_available;
  checkedAt.value = status?.checked_at ? new Date(status.checked_at).toLocaleString(undefined, {dateStyle:'medium', timeStyle:'short'}) : '';
  canUpdate.value = false;
  releaseURL.value = '';
  visible.value = false;
  if (checked.value && status.update_available && status.current_version && status.latest_version && status.release_url) {
    latestVersion.value = status.latest_version;
    releaseURL.value = status.release_url;
    notes.value = (status.release_notes || '').split('\n').map((line: string) => line.trim()).filter(Boolean);
    visible.value = true;
    try { visible.value = localStorage.getItem(dismissalKey) !== latestVersion.value; } catch { /* Session only. */ }
  }
  if (manual && wasVisible && !checked.value) {
    phase.value = 'unconfirmed';
    detail.value = 'Couldn’t check for updates. Try again from Settings → System.';
    visible.value = true;
  } else if (phase.value === 'unconfirmed') phase.value = '';
  await readStatus();
  checking.value = false;
}
onMounted(() => {
  try { operation = sessionStorage.getItem(pendingKey) || ''; } catch { /* Storage unavailable. */ }
  if (operation) {
    phase.value = 'reconnecting';
    progressOpen.value = true;
    void readStatus();
  } else void check();
});
onUnmounted(() => { disposed = true; clearTimeout(timer); });
</script>
