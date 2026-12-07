<template>
  <div class="bg-white dark:bg-gray-900 rounded-lg shadow-sm border border-gray-100 dark:border-gray-800 p-5 space-y-3">
    <h3 class="text-sm font-semibold text-gray-500 dark:text-gray-400 uppercase tracking-wider">{{ title }}</h3>
    <div class="space-y-3">
      <div v-for="feature in features" :key="feature.id" :aria-busy="feature.pending || undefined">
        <ToggleSwitch :model-value="feature.enabled"
          :label="feature.label" label-position="left" :description="feature.description"
          :disabled="feature.disabled || feature.pending" @update:model-value="emit('toggle', feature.id, $event)" />
        <AppButton v-if="feature.configurable && feature.enabled && !feature.pending" class="mt-2" variant="secondary" size="sm"
          :disabled="feature.disabled" @click="emit('configure',feature.id)">Configure worker</AppButton>
        <div v-if="feature.pending" class="mt-2 flex flex-wrap gap-2">
          <AppButton v-if="feature.checkPending" variant="secondary" size="sm" :disabled="feature.disabled"
            @click="emit('check', feature.id)">Check status</AppButton>
          <AppButton variant="secondary" size="sm" :disabled="feature.disabled"
            @click="emit('toggle', feature.id, false)">Cancel setup</AppButton>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import ToggleSwitch from './ToggleSwitch.vue';
import AppButton from './AppButton.vue';
import type { LaravelFeatureControl, LaravelFeatureId } from '../utils/laravelFeatures';
withDefaults(defineProps<{ features: LaravelFeatureControl[]; title?: string }>(), { title: 'Laravel Features' });
const emit = defineEmits<{ toggle: [feature: LaravelFeatureId, enabled: boolean]; check: [feature: LaravelFeatureId]; configure:[feature:LaravelFeatureId] }>();
</script>
