<template>
  <BaseModal :model-value="!!version" :title="`PHP ${version?.version || ''} details`"
    max-width="max-w-sm" :hide-footer="true" @update:model-value="value => { if (!value) emit('close') }">
    <dl>
      <dt class="text-xs text-gray-500 dark:text-gray-400">Installed version</dt>
      <dd class="mt-1 text-sm font-semibold text-gray-900 dark:text-gray-100">{{ fullVersion ? `PHP ${fullVersion}` : 'Unavailable' }}</dd>
    </dl>
    <details :key="version?.version" class="mt-4 text-sm" @toggle="onToggle">
      <summary tabindex="0" class="cursor-pointer font-medium text-gray-700 dark:text-gray-200">Extensions</summary>
      <div v-if="expanded" class="mt-2 max-h-40 overflow-y-auto overscroll-contain rounded-lg border border-gray-200 p-3 dark:border-gray-700"
        role="region" aria-label="Installed PHP extensions" tabindex="0" :aria-busy="loading">
        <p v-if="loading" class="text-xs text-gray-500 dark:text-gray-400" role="status">Loading extensions…</p>
        <template v-else-if="error">
          <p role="alert" class="text-xs text-red-600 dark:text-red-400">{{ error }}</p>
          <button type="button" class="mt-2 text-xs font-medium text-blue-600 hover:underline dark:text-blue-400" @click="loadExtensions">Try again</button>
        </template>
        <template v-else-if="extensions">
          <p class="mb-2 text-xs text-gray-500 dark:text-gray-400">From installed PHP packages.</p>
          <ul v-if="extensions.length" class="space-y-1 text-xs text-gray-700 dark:text-gray-300">
            <li v-for="extension in extensions" :key="extension">{{ extension }}</li>
          </ul>
          <p v-else class="text-xs text-gray-500 dark:text-gray-400">No extensions listed.</p>
        </template>
      </div>
    </details>
  </BaseModal>
</template>

<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue';
import { apiClient } from '../api/client';
import BaseModal from './BaseModal.vue';

const props = defineProps<{ version: { version: string; full_version?: string } | null }>();
const emit = defineEmits<{ close: [] }>();
const fullVersion = ref('');
const extensions = ref<string[] | null>(null);
const expanded = ref(false);
const loading = ref(false);
const error = ref('');
let sequence = 0;

watch(() => props.version, version => {
  sequence++;
  fullVersion.value = version?.full_version || '';
  extensions.value = null;
  expanded.value = false;
  loading.value = false;
  error.value = '';
}, { immediate: true });

async function loadExtensions() {
  const branch = props.version?.version;
  if (!branch || loading.value || extensions.value !== null) return;
  const request = ++sequence;
  loading.value = true;
  error.value = '';
  try {
    const details = await apiClient.get(`/api/v1/server/php/versions/${encodeURIComponent(branch)}/details`, { useCache: false, bypassCache: true });
    if (request !== sequence || props.version?.version !== branch) return;
    fullVersion.value = details.full_version || '';
    extensions.value = details.extensions;
  } catch {
    if (request === sequence && props.version?.version === branch) error.value = 'Couldn’t load extensions. Try again.';
  } finally {
    if (request === sequence) loading.value = false;
  }
}
function onToggle(event: Event) {
  expanded.value = (event.target as HTMLDetailsElement).open;
  if (expanded.value) void loadExtensions();
}
onUnmounted(() => { sequence++; });
</script>
