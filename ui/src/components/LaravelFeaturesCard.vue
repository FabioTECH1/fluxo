<template>
  <div class="bg-white dark:bg-gray-900 rounded-lg shadow-sm border border-gray-100 dark:border-gray-800 p-5 space-y-3">
    <h3 class="text-sm font-semibold text-gray-500 dark:text-gray-400 uppercase tracking-wider">{{ title }}</h3>
    <div class="space-y-3">
      <div v-for="feature in features" :key="feature.id">
        <ToggleSwitch :model-value="feature.enabled"
          :label="feature.label" label-position="left" :description="feature.description"
          :disabled="feature.disabled"
          @update:model-value="emit('toggle', feature.id, $event)" />
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import ToggleSwitch from './ToggleSwitch.vue';
import type { LaravelFeatureControl, LaravelFeatureId } from '../utils/laravelFeatures';
withDefaults(defineProps<{ features: LaravelFeatureControl[]; title?: string }>(), { title: 'Laravel Features' });
const emit = defineEmits<{ toggle: [feature: LaravelFeatureId, enabled: boolean] }>();
</script>
