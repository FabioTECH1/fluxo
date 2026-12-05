<template>
  <LaravelFeaturesCard v-if="controls.length" :features="controls" @toggle="toggle" />
  <ErrorAlert v-if="error" :message="error" />
  <p v-else-if="loaded && !controls.length" class="text-sm text-gray-500 dark:text-gray-400">
    Deploy the app to make its Laravel features available.
  </p>
</template>

<script setup lang="ts">
import { computed, onActivated, ref, watch } from 'vue';
import { apiClient } from '../api/client';
import { apiErrorMessage } from '../utils/apiError';
import type { LaravelFeatureControl, LaravelFeatureId } from '../utils/laravelFeatures';
import ErrorAlert from './ErrorAlert.vue';
import LaravelFeaturesCard from './LaravelFeaturesCard.vue';

const props = defineProps<{ siteId: string; deploymentStatus?: string }>();
const emit = defineEmits<{ changed: [] }>();
const state = ref<{
  scheduler_available?: boolean;
  scheduler_enabled?: boolean;
  queue_worker_available?: boolean;
  queue_worker_enabled?: boolean;
  maintenance_available?: boolean;
  in_maintenance?: boolean;
}>({});
const loaded = ref(false);
const busy = ref(false);
const error = ref('');
let request = 0;

const controls = computed<LaravelFeatureControl[]>(() => {
  const features = state.value;
  const list: LaravelFeatureControl[] = [];
  const add = (id: LaravelFeatureId, label: string, description: string, available?: boolean, enabled?: boolean) => {
    if (!available && !enabled) return;
    list.push({ id, label, description, enabled: !!enabled, disabled: busy.value });
  };
  add('scheduler', 'Scheduler', 'Run scheduled tasks every minute.', features.scheduler_available, features.scheduler_enabled);
  add('queueWorker', 'Queue Worker', 'Run one worker for the database queue.', features.queue_worker_available, features.queue_worker_enabled);
  add('maintenance', 'Maintenance Mode', 'Show a maintenance page to visitors.', features.maintenance_available, features.in_maintenance);
  return list;
});

async function refresh(clearError = true) {
  if (clearError) error.value = '';
  const current = ++request;
  try {
    const result = await apiClient.getSiteFeatures(props.siteId, true);
    if (current !== request) return;
    state.value = result;
    loaded.value = true;
  } catch {
    if (current !== request) return;
    error.value = 'Could not check Laravel features. Reload the site overview to try again.';
    state.value = {};
  }
}

async function toggle(feature: LaravelFeatureId, enabled: boolean) {
  if (!controls.value.some(control => control.id === feature && !control.disabled)) return;
  busy.value = true;
  error.value = '';
  try {
    if (feature === 'scheduler') await apiClient.toggleSiteScheduler(props.siteId, enabled);
    if (feature === 'queueWorker') await apiClient.toggleSiteQueueWorker(props.siteId, enabled, {});
    if (feature === 'maintenance') await apiClient.toggleSiteMaintenance(props.siteId, enabled);
    emit('changed');
  } catch (failure) {
    error.value = apiErrorMessage(failure, 'Could not change this Laravel feature. Try again.');
  } finally {
    await refresh(false);
    busy.value = false;
  }
}

watch(() => props.deploymentStatus, () => void refresh(), { immediate: true });
onActivated(() => void refresh());
</script>
