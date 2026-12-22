<template>
  <div class="space-y-6">
    <ErrorAlert :message="updates.error.value || infoError" />
    <Card>
      <div class="mb-6 flex flex-wrap items-start justify-between gap-3">
        <div class="flex items-center gap-2">
          <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Nginx</h2>
          <StatusBadge v-if="!loading" :label="statusLabel" :variant="status === 'running' ? 'green' : status === 'failed' ? 'red' : 'gray'" />
        </div>
        <AppButton v-if="!loading" :variant="action ? 'primary' : 'secondary'" :loading="working" :disabled="confirming || reading" @click="manageNginx">
          {{ working ? (starting ? 'Starting…' : 'Reloading…') : action || 'Check status' }}
        </AppButton>
      </div>
      <SkeletonLoader v-if="loading" type="card" />
      <dl v-else class="grid grid-cols-1 gap-5 sm:grid-cols-2 text-sm text-gray-900 dark:text-gray-100">
        <div><dt class="text-xs text-gray-500 dark:text-gray-400">Binary</dt><dd class="mt-1 break-all font-mono">{{ info.binary || 'Not found' }}</dd></div>
        <div><dt class="text-xs text-gray-500 dark:text-gray-400">On-disk binary version</dt><dd class="mt-1 font-mono">{{ info.version || 'Unknown' }}</dd></div>
        <div><dt class="text-xs text-gray-500 dark:text-gray-400">Config directory</dt><dd class="mt-1 font-mono">{{ info.config_dir || '/etc/nginx' }}</dd></div>
        <div><dt class="text-xs text-gray-500 dark:text-gray-400">Running binary adoption</dt><dd class="mt-1">Not verified</dd></div>
      </dl>
    </Card>
    <Card>
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div><h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Package updates</h2><p class="mt-1 text-sm text-gray-600 dark:text-gray-400">{{ updateAvailable ? 'Update available' : nginxCheckMessage(updates.state.value) }}</p></div>
        <AppButton :loading="updates.busy.value || updates.state.value?.checking" :disabled="updates.busy.value || updates.state.value?.checking" @click="check">Check for updates</AppButton>
      </div>
      <dl class="mt-5 grid grid-cols-1 gap-5 text-sm text-gray-900 sm:grid-cols-2 dark:text-gray-100">
        <div><dt class="text-xs text-gray-500 dark:text-gray-400">Installed package · last check</dt><dd class="mt-1 break-all font-mono">{{ snapshot ? `${snapshot.package || 'Unknown package'} ${snapshot.installed_version || 'Unknown revision'}` : 'Not checked' }}</dd></div>
        <div v-if="!upToDate"><dt class="text-xs text-gray-500 dark:text-gray-400">{{ updateAvailable ? 'Available version' : 'Candidate version · last check' }}</dt><dd class="mt-1 break-all font-mono">{{ snapshot?.candidate_version || 'Not confirmed' }}</dd></div>
        <div><dt class="text-xs text-gray-500 dark:text-gray-400">Last successful check</dt><dd class="mt-1">{{ updates.state.value?.last_successful_check ? new Date(updates.state.value.last_successful_check * 1000).toLocaleString() : 'No successful check' }}{{ updates.state.value?.stale ? ' · stale' : '' }}</dd></div>
      </dl>
      <p v-if="snapshot?.reason && (updates.state.value?.stale || ['held', 'unavailable', 'unsupported'].includes(snapshot.state))" class="mt-4 text-sm leading-6 text-gray-600 dark:text-gray-400">{{ updates.state.value?.stale ? `Previous check: ${snapshot.reason}` : snapshot.reason }}</p>
      <AppButton v-if="snapshot && ['update_available', 'held'].includes(snapshot.state)" variant="secondary" size="sm" class="mt-4" @click="updates.openInstructions">View instructions</AppButton>
    </Card>
  </div>
</template>
<script setup lang="ts">
import { apiErrorMessage } from '../utils/apiError';
import { computed, ref, onMounted, onActivated } from 'vue';
import { apiClient } from '../api/client';
import { useToast } from '../composables/useToast';
import { useConfirm } from '../composables/useConfirm';
import { useNginxUpdates, nginxCheckMessage } from '../composables/useNginxUpdates';
import SkeletonLoader from '../components/SkeletonLoader.vue';
import StatusBadge from '../components/StatusBadge.vue';
import Card from '../components/Card.vue';
import AppButton from '../components/AppButton.vue';
import ErrorAlert from '../components/ErrorAlert.vue';
const updates = useNginxUpdates();
const snapshot = computed(() => updates.state.value?.snapshot);
const updateAvailable = computed(() => snapshot.value?.state === 'update_available' && !updates.state.value?.stale && !updates.state.value?.error);
const upToDate = computed(() => snapshot.value?.state === 'current' && !updates.state.value?.stale && !updates.state.value?.error);
const { addToast } = useToast(); const { confirm } = useConfirm();
const info = ref<any>({});
const loading = ref(true);
const reading = ref(false);
const infoError = ref('');
const working = ref(false);
const confirming = ref(false);
const status = computed(() => info.value.service_status);
const statusLabel = computed(() => {
  switch (status.value) {
    case 'running': return 'Running';
    case 'failed': return 'Failed';
    case 'stopped': return 'Stopped';
    case 'busy': return 'Busy';
    default: return 'Status unavailable';
  }
});
const starting = computed(() => status.value === 'stopped' || status.value === 'failed');
const action = computed(() => starting.value ? 'Start Nginx' : status.value === 'running' ? 'Reload Nginx' : '');
let readId = 0;
async function fetchInfo() {
  const id = ++readId;
  reading.value = true;
  try {
    const result = await apiClient.get('/api/v1/server/nginx/info', { bypassCache: true, useCache: false });
    if (id !== readId) return;
    info.value = result;
    infoError.value = '';
  } catch (e) {
    if (id !== readId) return;
    info.value = {};
    infoError.value = apiErrorMessage(e, 'Nginx information is unavailable.');
  } finally {
    if (id === readId) reading.value = loading.value = false;
  }
}
async function check() { const result = await updates.check(); await fetchInfo(); if (result && !result.error) addToast(nginxCheckMessage(result), result.snapshot?.state === 'current' ? 'success' : 'info'); }
async function manageNginx() {
  if (working.value || confirming.value || reading.value) return;
  if (!action.value) return fetchInfo();
  const start = starting.value;
  const label = action.value;
  confirming.value = true;
  try {
    const ok = await confirm({
      title: label + '?',
      message: start
        ? 'Fluxo will check the configuration and start Nginx if it passes.'
        : 'Validate and reload the configuration without restarting Nginx.',
      confirmText: label, cancelText: 'Cancel', variant: 'info',
    });
    if (!ok || action.value !== label) return;
    working.value = true;
    if (start) await apiClient.post('/api/v1/server/nginx/start', {});
    else await apiClient.post('/api/v1/server/nginx/restart');
    addToast(start ? 'Nginx started' : 'Nginx configuration reloaded', 'success');
  } catch (e) {
    addToast(apiErrorMessage(e, start ? 'Failed to start Nginx' : 'Failed to reload Nginx'), 'error');
  } finally {
    confirming.value = false;
    if (working.value) {
      await fetchInfo();
      working.value = false;
    }
  }
}
onMounted(() => { void fetchInfo(); void updates.refresh(); });
onActivated(() => { if (!loading.value) { void fetchInfo(); void updates.refresh(); } });
</script>
