<template>
  <SkeletonLoader v-if="loading" type="card" aria-label="Loading Laravel features" />
  <LaravelFeaturesCard v-else-if="controls.length" :title="rust ? 'Laravel (Rust) Features' : 'Laravel (Go) Features'" :features="controls" @toggle="toggle" @check="checkScheduler" @configure="showQueueModal=true" />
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
const emit = defineEmits<{ changed: [] }>();
const { confirm } = useConfirm();
const { addToast } = useToast();
const state = ref<CompiledLaravelFeatures>({});
const busy = ref(false);
const loading = ref(true);
const startingScheduler = ref(false);
const checksStopped = ref(false);
const showQueueModal = ref(false);
let request = 0;
let active = true;
let generation = 0;
let checkTimer: ReturnType<typeof setTimeout> | undefined;
let checkCount = 0;
let notifySchedulerReady = false;
const pendingScheduler = () => props.rust && ['pending_publication', 'pending_loader'].includes(state.value.scheduler_state || '');
const stopCheck = () => { clearTimeout(checkTimer); checkTimer = undefined; };
onScopeDispose(() => { active = false; request++; generation++; stopCheck(); });

function followScheduler() {
  stopCheck();
  if (!pendingScheduler()) {
    if (props.rust && notifySchedulerReady && state.value.scheduler_state === 'ready' && state.value.scheduler_enabled) {
      addToast('Scheduler enabled', 'success');
    } else if (props.rust && notifySchedulerReady && state.value.scheduler_state === 'needs_review') {
      addToast('Scheduler setup needs review. Check its scheduled job.', 'error');
    }
    notifySchedulerReady = false;
    checkCount = 0;
    checksStopped.value = false;
    return;
  }
  notifySchedulerReady = true;
  if (checkCount >= 24) {
    checksStopped.value = true;
    return;
  }
  checksStopped.value = false;
  checkTimer = setTimeout(() => { checkCount++; void refresh(); }, 5000);
}

function checkScheduler() {
  checkCount = 0;
  checksStopped.value = false;
  void refresh();
}

const controls = computed<LaravelFeatureControl[]>(() => {
  const features = state.value;
  const list: LaravelFeatureControl[] = [];
  const add = (id: LaravelFeatureId, label: string, available?: boolean, enabled?: boolean) => {
    if (!available && !enabled) return;
    list.push({ id, label, description: '', enabled: !!enabled, disabled: busy.value });
  };
  add('scheduler', 'Scheduler', features.scheduler_available || features.scheduler_pending || features.scheduler_state === 'needs_review',
    features.scheduler_enabled);
  const scheduler = list.find(item => item.id === 'scheduler');
  if (scheduler) {
    if (startingScheduler.value || pendingScheduler()) {
      scheduler.enabled = false;
      scheduler.pending = true;
      scheduler.checkPending = checksStopped.value;
      scheduler.description = checksStopped.value ? 'Setup is taking longer than expected. Check its status.' : 'Enabling Scheduler…';
    }
    if (features.scheduler_state === 'needs_review') scheduler.description = 'The scheduled job needs review before it can run.';
  }
  add('queueWorker', 'Queue Worker', (features.queue_worker_supported ?? features.queue_worker_available) || !!features.queue_worker_setup,
    features.queue_worker_enabled || !!features.queue_worker_setup);
  const worker = list.find(item => item.id === 'queueWorker');
  if(worker) worker.configurable=!!(features.queue_worker_supported??features.queue_worker_available)&&!features.queue_worker_setup;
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
  stopCheck();
  const current = ++request;
  const siteId = props.siteId;
  try {
    const result = await apiClient.getSiteFeatures(siteId, true);
    if (!active || current !== request || siteId !== props.siteId) return;
    state.value = result;
    followScheduler();
  } catch {
    if (!active || current !== request || siteId !== props.siteId) return;
    addToast('Could not check Laravel features. Reload the site overview to try again.', 'error');
    if (pendingScheduler()) checksStopped.value = true;
    else state.value = {};
  } finally {
    if (active && current === request && siteId === props.siteId) loading.value = false;
  }
}

async function toggle(feature: LaravelFeatureId, enabled: boolean) {
  const control = controls.value.find(control => control.id === feature && !control.disabled);
  if (!active || !control || (control.enabled === enabled && !control.pending)) return;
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
    stopCheck();
    attempted = true;
    startingScheduler.value = feature === 'scheduler' && !!props.rust && enabled;
    if (feature === 'scheduler') await apiClient.toggleSiteScheduler(siteId, enabled);
    if (feature === 'queueWorker') await apiClient.toggleSiteQueueWorker(siteId, enabled, {});
    if (feature === 'maintenance') await apiClient.toggleSiteMaintenance(siteId, enabled);
    if (!current()) return;
    if (startingScheduler.value) {
      state.value = { ...state.value, scheduler_configured: true, scheduler_enabled: false, scheduler_state: 'pending_publication' };
      notifySchedulerReady = true;
      checkCount = 0;
      checksStopped.value = false;
    } else addToast(feature === 'maintenance'
      ? `Site ${enabled ? 'put into maintenance mode' : 'brought back online'}`
      : `${control.label} ${enabled ? 'enabled' : 'disabled'}`, 'success');
    if (feature === 'scheduler' && !enabled) notifySchedulerReady = false;
    emit('changed');
  } catch (failure) {
    if (current()) addToast(apiErrorMessage(failure, 'Could not change this Laravel feature. Try again.'), 'error');
  } finally {
    if (current()) {
      startingScheduler.value = false;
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
  stopCheck();
  startingScheduler.value = false;
  checksStopped.value = false;
  checkCount = 0;
  notifySchedulerReady = false;
  state.value = {};
  if (previous === undefined && props.initialFeatures) {
    state.value = props.initialFeatures;
    loading.value = false;
    followScheduler();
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
onDeactivated(() => { active = false; request++; generation++; busy.value = false; showQueueModal.value = false; startingScheduler.value = false; stopCheck(); });
</script>
