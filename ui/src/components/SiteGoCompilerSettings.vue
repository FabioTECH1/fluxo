<template>
  <section>
    <FormGroup label="Go version" for-attr="site-go-compiler" hint="Applies the next time you deploy this site.">
      <div class="flex flex-wrap items-center gap-3">
        <select id="site-go-compiler" v-model="selected" :disabled="disabled || !site"
          class="w-64 max-w-full rounded-lg border border-gray-200 px-3 py-2 text-sm transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100">
          <option v-if="!site?.version" value="" disabled>Select a version</option>
          <option v-for="version in choices" :key="version" :value="version">Go {{ version.replace(/^go/, '') }}</option>
        </select>
        <AppButton v-if="changed" variant="secondary" :disabled="disabled" :loading="reviewing"
          @click="review({ action: 'select', version: selected, site_id: siteId })">Review change</AppButton>
      </div>
    </FormGroup>
    <ErrorAlert v-if="error" class="mt-3" :message="error" />
    <AppButton v-if="site?.previous" class="mt-3" variant="secondary" size="sm" :disabled="disabled"
      @click="review({ action: 'restore', site_id: siteId })">Review previous compiler</AppButton>
    <AppButton v-else-if="site && !choices.length" class="mt-3" variant="secondary" size="sm" to="/runtime/go">Manage installed compilers</AppButton>
    <p v-if="operation?.status === 'succeeded'" role="status" class="mt-3 text-sm text-green-700 dark:text-green-400">Compiler selection saved for the next deployment.</p>
    <p v-if="operation?.status === 'running'" role="status" class="mt-3 text-sm text-gray-600 dark:text-gray-400">Saving compiler selection…</p>
    <ErrorAlert v-if="operation?.error" class="mt-3" :message="operation.error" />
    <GoCompilerReviewModal :plan="plan" :loading="applying" :error="applyError" @close="close" @confirm="apply" />
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import AppButton from './AppButton.vue';
import ErrorAlert from './ErrorAlert.vue';
import FormGroup from './FormGroup.vue';
import GoCompilerReviewModal from './GoCompilerReviewModal.vue';
import { useGoCompilerUpdates } from '../composables/useGoCompilerUpdates';

const props = defineProps<{ siteId: number; blocked?: boolean }>();
const { status, reviewing, applying, error, applyError, operation, disabled: pending, plan, review, close, apply } = useGoCompilerUpdates();
const selected = ref('');
const site = computed(() => status.value?.sites.find(s => s.id === props.siteId));
const choices = computed(() => {
  const installed = status.value?.installed.filter(item => !item.needs_attention).map(item => item.release.version) || [];
  const current = site.value?.version;
  return current && !installed.includes(current) ? [current, ...installed] : installed;
});
const changed = computed(() => !!selected.value && selected.value !== site.value?.version);
const disabled = computed(() => pending.value || props.blocked);

watch(() => site.value?.version, (current) => { selected.value = current || ''; }, { immediate: true });
</script>
