<template>
  <BaseModal :model-value="!!(plan || details)" :title="title" :confirm-text="confirmText" :loading="loading"
    :hide-footer="!!details" @update:model-value="value => { if (!value) emit('close') }" @submit="emit('confirm')">
    <div class="space-y-4 text-sm">
      <p v-if="removing" class="text-gray-600 dark:text-gray-400">
        Remove this compiler from the server? You can install this version again. Running apps keep their current binaries.
      </p>
      <template v-else-if="plan">
        <p v-if="!serverChange && plan.sites.length" class="font-medium">{{ plan.sites[0]?.domain }}</p>
        <dl class="grid grid-cols-2 gap-4">
          <div><dt class="text-gray-500 dark:text-gray-400">Current compiler</dt><dd class="mt-1 font-mono">{{ plan.current_version || 'Unavailable' }}</dd></div>
          <div><dt class="text-gray-500 dark:text-gray-400">Selected compiler</dt><dd class="mt-1 font-mono">{{ plan.candidate_version }}</dd></div>
        </dl>
        <div v-if="serverChange" class="space-y-3 text-gray-600 dark:text-gray-400">
          <p v-if="plan.next_default_version">New sites will use <code>{{ plan.next_default_version }}</code>. Existing sites keep their selected compilers.</p>
          <details v-if="plan.sites.length">
            <summary class="cursor-pointer font-medium text-gray-800 dark:text-gray-200">Existing site selections ({{ plan.sites.length }})</summary>
            <ul class="mt-2 divide-y divide-gray-100 dark:divide-gray-800">
              <li v-for="site in plan.sites" :key="site.id" class="flex flex-wrap justify-between gap-2 py-2">
                <span>{{ site.domain }}</span><code>{{ site.version || 'Unconfigured' }}</code>
              </li>
            </ul>
          </details>
        </div>
        <div v-else-if="plan.requirements.minimum || plan.requirements.suggested" class="text-gray-600 dark:text-gray-400">
          <p v-if="plan.requirements.minimum">Repository minimum <code>{{ plan.requirements.minimum }}</code></p>
          <p v-if="plan.requirements.suggested">Repository toolchain <code>{{ plan.requirements.suggested }}</code></p>
        </div>
      </template>
      <details v-if="archive" :open="!!details" class="rounded-lg border border-gray-200 p-3 text-gray-600 dark:border-gray-700 dark:text-gray-400">
        <summary class="cursor-pointer font-medium text-gray-800 dark:text-gray-200">Show details</summary>
        <p class="mt-2">Official Go archive · Linux · {{ archive.arch }} · {{ (archive.size / 1024**2).toFixed(1) }} MiB</p>
        <p class="mt-1 break-all font-mono text-xs">{{ archive.filename }}</p>
        <p class="mt-2 text-xs">SHA-256</p>
        <code class="break-all text-xs">{{ archive.sha256 }}</code>
      </details>
      <p v-if="plan && !removing" class="text-gray-600 dark:text-gray-400">Running apps keep their current binaries. Deploy separately to rebuild an app with its selected compiler.</p>
      <ErrorAlert v-if="error" :message="error" />
    </div>
    <template v-if="removing" #footer>
      <AppButton variant="secondary" :disabled="loading" @click="emit('close')">Cancel</AppButton>
      <AppButton variant="danger" :loading="loading" @click="emit('confirm')">Remove version</AppButton>
    </template>
  </BaseModal>
</template>

<script setup lang="ts">
import { computed } from 'vue';
import AppButton from './AppButton.vue';
import BaseModal from './BaseModal.vue';
import ErrorAlert from './ErrorAlert.vue';
import type { GoCompilerPlan, GoRelease } from '../types/goRuntime';

const props = defineProps<{ plan: GoCompilerPlan | null; details?: GoRelease | null; loading: boolean; error: string }>();
const emit = defineEmits<{ close: []; confirm: [] }>();
const archive = computed(() => props.details || props.plan?.release);
const removing = computed(() => props.plan?.request.action === 'remove');
const serverChange = computed(() => !!props.plan?.release || props.plan?.request.action === 'default');
const title = computed(() => {
  if (props.details) return 'Go ' + props.details.version.replace(/^go/, '') + ' details';
  if (removing.value) return 'Remove Go ' + props.plan?.candidate_version.replace(/^go/, '');
  if (props.plan?.release) return 'Review Go toolchain update';
  if (props.plan?.request.action === 'default') return 'Review default Go version';
  return 'Review Go compiler change';
});
const confirmText = computed(() => {
  if (props.plan?.release) return 'Install compiler';
  if (props.plan?.request.action === 'default') return 'Set as default';
  return 'Save compiler selection';
});
</script>
