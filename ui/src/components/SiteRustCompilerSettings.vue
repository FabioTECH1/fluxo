<template>
  <FormGroup label="Rust version" for-attr="site-rust-compiler" hint="Applies the next time you deploy this site.">
    <div class="flex flex-wrap items-center gap-3">
      <select id="site-rust-compiler" v-model="selected" :disabled="busy || blocked"
        class="w-64 max-w-full rounded-lg border border-gray-200 px-3 py-2 text-sm dark:border-gray-600 dark:bg-gray-800">
        <option v-if="!version" value="" disabled>Select a version</option>
        <option v-for="choice in choices" :key="choice" :value="choice">Rust {{ choice }}</option>
      </select>
      <AppButton v-if="selected && selected !== version" variant="secondary" :disabled="busy || blocked" @click="save">Review change</AppButton>
      <AppButton v-if="!choices.length" variant="secondary" size="sm" to="/runtime/rust">Manage installed compilers</AppButton>
    </div>
  </FormGroup>
  <ErrorAlert v-if="error" class="mt-3" :message="error" />
</template>

<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue';
import AppButton from './AppButton.vue';
import ErrorAlert from './ErrorAlert.vue';
import FormGroup from './FormGroup.vue';
import { useRustCompiler } from '../composables/useRustCompiler';

const props = defineProps<{ siteId: number; version?: string; blocked?: boolean }>();
const emit = defineEmits<{ changed: [] }>();
const { status, operation, busy, error, refresh, change } = useRustCompiler();
const selected = ref('');
let active = true;
onScopeDispose(() => { active = false; });
const choices = computed(() => [...new Set([props.version || '', ...(status.value?.installed.filter(version => version.ready).map(version => version.version) || [])].filter(Boolean))]);
watch(() => props.version, version => { selected.value = version || ''; }, { immediate: true });
void refresh();

watch(operation, result => {
  if (active && result?.status === 'completed' && result.action === 'select' && result.site_id === props.siteId) emit('changed');
});

function save() {
  const id = props.siteId;
  void change({ action: 'select', site_id: id, version: selected.value }, () => active && id === props.siteId);
}
</script>
