<template>
  <LaravelFeaturesCard v-if="showLaravelFeatures" title="Laravel (PHP) Features" :features="configurableControls" @toggle="controller.toggleFeature" @configure="showQueueWorkerModal=true" />
    <QueueWorkerModal v-model="showQueueWorkerModal" :site-id="controller.siteId()" :enabled="queueWorkerEnabled"
      :config="savedQueueWorkerConfig" :custom-queue-workers="customQueueWorkers" @saved="onQueueWorkerSaved" />

    <!-- Nightwatch Modal -->
    <div v-if="showNightwatchModal" class="fixed inset-0 z-50 flex items-center justify-center">
      <div class="absolute inset-0 bg-black/40" @click="showNightwatchModal = false"></div>
      <div class="relative bg-white dark:bg-gray-900 rounded-xl shadow-2xl w-full max-w-md mx-4 overflow-hidden">
        <div class="px-6 py-4 border-b border-gray-100 dark:border-gray-800 bg-gray-50 dark:bg-gray-800 flex justify-between items-center">
          <h3 class="text-lg font-bold text-gray-900 dark:text-gray-100">Enable Nightwatch</h3>
          <button @click="showNightwatchModal = false" class="text-gray-400 dark:text-gray-500 hover:text-gray-600">
            <svg class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" /></svg>
          </button>
        </div>
        <div class="p-6 space-y-4">
          <div>
            <label class="block text-gray-700 dark:text-gray-300 text-sm font-bold mb-1">Nightwatch Token</label>
            <p class="text-xs text-gray-500 dark:text-gray-400 mb-2">Enter your Laravel Nightwatch ingestion token. The port will be assigned automatically.</p>
            <input v-model="nightwatchToken" type="text" class="w-full bg-white dark:bg-gray-800 dark:border-gray-700 border border-gray-200 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow text-sm font-mono" placeholder="nw_...">
          </div>
          <div class="flex justify-end gap-3 pt-2">
            <button @click="showNightwatchModal = false" class="px-4 py-2 text-gray-700 dark:text-gray-300 bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg shadow-sm hover:bg-gray-50 dark:hover:bg-gray-800 font-semibold text-sm transition-colors">Cancel</button>
            <button @click="enableNightwatch" :disabled="nightwatchToggling || !nightwatchToken.trim()" class="px-4 py-2 text-white bg-blue-600 rounded-lg shadow-sm hover:bg-blue-700 font-semibold text-sm transition-colors disabled:opacity-50">Enable</button>
          </div>
        </div>
      </div>
    </div>
</template>

<script setup lang="ts">
import {computed} from 'vue';
import LaravelFeaturesCard from './LaravelFeaturesCard.vue';
import QueueWorkerModal from './QueueWorkerModal.vue';
import type { LaravelPHPFeatureController } from '../composables/useLaravelPHPFeatures';
const props = defineProps<{ controller: LaravelPHPFeatureController }>();
const { controls, showLaravelFeatures, showNightwatchModal, nightwatchToken, nightwatchToggling,
  enableNightwatch, showQueueWorkerModal, queueWorkerEnabled, savedQueueWorkerConfig,
  customQueueWorkers, onQueueWorkerSaved } = props.controller;
const configurableControls=computed(()=>controls.value.map(row=>({...row,configurable:row.id==='queueWorker'&&props.controller.laravelDetected.value&&!row.disabled})));
</script>
