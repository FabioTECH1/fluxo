<template>
  <SkeletonLoader v-if="loading" type="card" aria-label="Loading Laravel features" />
  <LaravelFeaturesCard v-else-if="controls.length" :title="rust ? 'Laravel (Rust) Features' : 'Laravel (Go) Features'" :features="controls" @toggle="toggle" />
  <QueueWorkerModal v-model="showQueueModal" :site-id="siteId" :app-type="rust ? 'rust' : 'go'"
    :enabled="state.queue_worker_enabled" :config="state.queue_worker_config" :environment-connection="state.queue_connection" @settled="workerSaved" />
</template>

<script setup lang="ts">
import { computed, onActivated, onDeactivated, onScopeDispose, ref, watch } from 'vue';
import { apiClient } from '../api/client';
import { apiErrorMessage } from '../utils/apiError';
import { useConfirm } from '../composables/useConfirm';
import { useToast } from '../composables/useToast';
import type { CompiledLaravelFeatures, LaravelFeatureControl, LaravelFeatureId } from '../utils/laravelFeatures';
import LaravelFeaturesCard from './LaravelFeaturesCard.vue';
import SkeletonLoader from './SkeletonLoader.vue';
import QueueWorkerModal from './QueueWorkerModal.vue';

const props = defineProps<{ siteId: string; deploymentStatus?: string; rust?: boolean; initialFeatures?: CompiledLaravelFeatures }>();
const emit = defineEmits<{ changed: [feature?: LaravelFeatureId] }>();
const { confirm } = useConfirm();
const { addToast } = useToast();
const state = ref<CompiledLaravelFeatures>({});
const busy = ref(false);
const loading = ref(true);
const showQueueModal = ref(false);
let request = 0;
let active = true;
let generation = 0;
onScopeDispose(() => { active = false; request++; generation++; });

const controls = computed<LaravelFeatureControl[]>(() => {
  const features = state.value;
  const list: LaravelFeatureControl[] = [];
  const add = (id: LaravelFeatureId, label: string, available?: boolean, enabled?: boolean) => {
    if (!available && !enabled) return;
    list.push({ id, label, description: '', enabled: !!enabled, disabled: busy.value });
  };
  add('scheduler', 'Scheduler', features.scheduler_available || features.scheduler_pending || features.scheduler_state === 'needs_review',
    props.rust ? (features.scheduler_configured ?? features.scheduler_enabled) : features.scheduler_enabled);
  const scheduler = list.find(item => item.id === 'scheduler');
  if (scheduler && features.scheduler_state === 'needs_review') {
    scheduler.description = 'The scheduled job needs review before it can run.';
  }
  add('queueWorker', 'Queue Worker', (features.queue_worker_supported ?? features.queue_worker_available) || !!features.queue_worker_setup,
    features.queue_worker_enabled || !!features.queue_worker_setup);
  const worker = list.find(item => item.id === 'queueWorker');
  if (worker && features.queue_worker_setup) {
    worker.description = features.queue_worker_setup === 'pending'
      ? 'Queue worker setup is still being checked.'
      : 'Queue worker setup needs recovery.';
  }
  add('maintenance', 'Maintenance mode', features.maintenance_available, features.in_maintenance);
  return list;
});

async function refresh() {
  if (!active) return;
  const current = ++request;
  const siteId = props.siteId;
  try {
    const result = await apiClient.getSiteFeatures(siteId, true);
    if (!active || current !== request || siteId !== props.siteId) return;
    state.value = result;
  } catch {
    if (!active || current !== request || siteId !== props.siteId) return;
    addToast('Could not check Laravel features. Reload the site overview to try again.', 'error');
    if (!props.rust || state.value.scheduler_configured === undefined) state.value = {};
  } finally {
    if (active && current === request && siteId === props.siteId) loading.value = false;
  }
}

async function toggle(feature: LaravelFeatureId, enabled: boolean) {
  const control = controls.value.find(control => control.id === feature && !control.disabled);
  if (!active || !control || control.enabled === enabled) return;
  if (feature === 'queueWorker' && enabled) {
    showQueueModal.value = true;
    return;
  }
  const siteId = props.siteId;
  const siteGeneration = generation;
  const current = () => active && siteId === props.siteId && siteGeneration === generation;
  busy.value = true;
  let attempted = false;
  try {
    const accepted = await confirm({
      title: `${enabled ? 'Enable' : 'Disable'} ${feature === 'maintenance' ? 'Maintenance Mode' : control.label}`,
      message: feature === 'maintenance'
        ? enabled ? 'Enable maintenance mode? The site will display a 503 page to visitors.' : 'Disable maintenance mode? The site will return to normal operation.'
        : feature === 'scheduler'
          ? enabled ? 'Enable the Laravel Scheduler? Cron jobs will run on the defined schedule.' : 'Disable the Laravel Scheduler? Cron jobs will stop running.'
          : props.rust ? enabled ? 'Enable the Laravel Rust queue worker?' : 'Disable the Laravel Rust queue worker? Queued jobs will wait until a worker starts.'
          : enabled ? 'Enable the Laravel Go queue worker?' : 'Disable the Laravel Go queue worker? Queued jobs will wait until a worker starts.',
      confirmText: enabled ? 'Enable' : 'Disable',
      variant: feature === 'maintenance' ? enabled ? 'danger' : 'info' : enabled ? 'info' : 'danger',
    });
    if (!accepted || !current()) return;
    request++;
    attempted = true;
    if (feature === 'scheduler') await apiClient.toggleSiteScheduler(siteId, enabled);
    if (feature === 'queueWorker') await apiClient.toggleSiteQueueWorker(siteId, enabled, {});
    if (feature === 'maintenance') await apiClient.toggleSiteMaintenance(siteId, enabled);
    if (!current()) return;
    if (props.rust && feature === 'scheduler') {
      state.value = { ...state.value, scheduler_configured: enabled, scheduler_pending: false, scheduler_state: undefined };
    }
    addToast(feature === 'maintenance'
      ? `Site ${enabled ? 'put into maintenance mode' : 'brought back online'}`
      : `${control.label} ${enabled ? 'enabled' : 'disabled'}`, 'success');
    emit('changed', feature);
  } catch (failure) {
    if (current()) addToast(apiErrorMessage(failure, 'Could not change this Laravel feature. Try again.'), 'error');
  } finally {
    if (current()) {
      if (attempted) await refresh();
      if (current()) busy.value = false;
    }
  }
}

async function workerSaved() {
  if (!active) return;
  emit('changed');
  await refresh();
}

watch(() => props.siteId, (_, previous) => {
  generation++;
  request++;
  busy.value = false;
  showQueueModal.value = false;
  state.value = {};
  if (previous === undefined && props.initialFeatures) {
    state.value = props.initialFeatures;
    loading.value = false;
  } else {
    loading.value = true;
    void refresh();
  }
}, { immediate: true });
watch(() => props.deploymentStatus, () => void refresh());
let activated = false;
onActivated(() => {
  active = true;
  if (activated) void refresh();
  activated = true;
});
onDeactivated(() => { active = false; request++; generation++; busy.value = false; showQueueModal.value = false; });
</script>
