<template>
  <Card>
    <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
      <div>
        <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Versions</h2>
        <p class="mt-1 text-sm text-gray-600 dark:text-gray-400">The default version applies to new Laravel Rust sites.</p>
      </div>
      <div class="flex flex-wrap items-center gap-3">
        <select v-model="choice" aria-label="Rust version to install" :disabled="busy"
          class="rounded-lg border border-gray-200 px-3 py-2 text-sm dark:border-gray-600 dark:bg-gray-800">
          <option value="" disabled>Select a version</option>
          <option v-for="version in catalog" :key="version" :value="version" :disabled="isInstalled(version)">Rust {{ version }}{{ isInstalled(version) ? ' (installed)' : '' }}</option>
        </select>
        <AppButton :disabled="busy || !canInstall" @click="change({ action: 'install', version: choice })">Install version</AppButton>
      </div>
    </div>
    <p v-if="status?.catalog_warning" class="mb-3 text-sm text-amber-700 dark:text-amber-400">{{ status.catalog_warning }}</p>
    <ErrorAlert v-if="error" class="mb-3" :message="error" />
    <ErrorAlert v-if="operation?.status === 'running' && operation.message" class="mb-3" :message="operation.message" />
    <AppButton v-if="error" variant="secondary" class="mb-3" :disabled="busy" @click="reload">Try again</AppButton>
    <p v-if="status?.build_tools_error" class="mb-3 text-sm text-amber-700 dark:text-amber-400">{{ status.build_tools_error }}</p>
    <div class="max-h-[300px] overflow-y-auto">
      <DataTable :columns="columns" :items="versions" aria-label="Installed Rust versions" empty-text="No Rust versions installed.">
        <template #version="{ item }">Rust {{ item.version }}</template>
        <template #status="{ item }">
          <StatusBadge :label="item.ready ? 'Installed' : 'Needs attention'" :variant="item.ready ? 'green' : 'yellow'" />
        </template>
        <template #default_version="{ item }">
          <StatusBadge v-if="item.default" label="Default" variant="blue" />
          <button v-else-if="item.ready" type="button" :disabled="busy"
            class="text-xs font-semibold text-blue-600 disabled:opacity-50 dark:text-blue-400"
            @click="change({ action: 'set_default', version: item.version })">Set as default</button>
        </template>
        <template #actions="{ item }">
          <TableActionMenu :aria-label="'Rust ' + item.version + ' actions'" :items="menu(item)" :disabled="busy" :loading="checking && checkedVersion === item.version" @select="action => selectAction(action, item)" />
        </template>
      </DataTable>
    </div>
  </Card>
  <BaseModal :model-value="!!details" title="Version details" hide-footer @update:model-value="details = null">
    <dl v-if="details" class="grid grid-cols-[auto_1fr] gap-x-5 gap-y-2 text-sm">
      <dt>Rust compiler</dt><dd>{{ details.version }}</dd>
      <dt>Cargo</dt><dd>{{ details.cargo_version }}</dd>
      <dt>Native target</dt><dd class="font-mono break-all">{{ details.target }}</dd>
    </dl>
  </BaseModal>
</template>

<script setup lang="ts">
import { computed, onActivated, onMounted, ref, watch } from 'vue';
import AppButton from '../components/AppButton.vue';
import BaseModal from '../components/BaseModal.vue';
import Card from '../components/Card.vue';
import DataTable from '../components/DataTable.vue';
import ErrorAlert from '../components/ErrorAlert.vue';
import StatusBadge from '../components/StatusBadge.vue';
import TableActionMenu from '../components/TableActionMenu.vue';
import { useRustCompiler, type RustVersion } from '../composables/useRustCompiler';

const { status, operation, error, checking, busy, refresh, check, change } = useRustCompiler();
const choice = ref('');
const details = ref<RustVersion | null>(null);
const checkedVersion = ref('');
const versions = computed(() => status.value?.installed.map(version => ({ ...version, id: version.version })) || []);
const catalog = computed(() => [...new Set([...(status.value?.catalog || []), ...versions.value.map(row => row.version)].filter((value): value is string => !!value))]);
const isInstalled = (version: string) => versions.value.some(item => item.version === version);
const canInstall = computed(() => catalog.value.includes(choice.value) && !isInstalled(choice.value));
const padding = { class: '!px-2 sm:!px-6', cellClass: '!px-2 sm:!px-6' };
const columns = [{ key: 'version', label: 'Version', ...padding }, { key: 'status', label: 'Status', ...padding }, { key: 'default_version', label: 'Site default', ...padding }];

function updateFor(item: RustVersion) {
  const latest = catalog.value.find(version => version.split('.').slice(0, 2).join('.') === item.version.split('.').slice(0, 2).join('.') && !isInstalled(version));
  if (!latest) return '';
  return Number(latest.split('.')[2]) > Number(item.version.split('.')[2]) ? latest : '';
}

function menu(item: RustVersion) {
  return [
    { id: 'update', label: 'Update', disabled: !updateFor(item) },
    { id: 'check', label: 'Check for updates' },
    ...(item.target ? [{ id: 'details', label: 'Version details' }] : []),
    { id: 'remove', label: 'Remove', variant: 'danger' as const, disabled: item.default || item.in_use || !item.ready },
  ];
}

function selectAction(action: string, item: RustVersion) {
  if (action === 'details') details.value = item;
  if (action === 'check') {
    checkedVersion.value = item.version;
    void check().finally(() => { checkedVersion.value = ''; });
  }
  if (action === 'remove') void change({ action: 'remove', version: item.version });
  if (action === 'update') {
    const version = updateFor(item);
    if (version) void change({ action: 'install', version });
  }
}

watch(catalog, options => {
  if (!choice.value || isInstalled(choice.value)) choice.value = options.find(version => !isInstalled(version)) || '';
});
async function reload() {
  await refresh(true);
  if (status.value && !status.value.latest_version) await check();
}
onMounted(reload);
onActivated(() => void refresh());
</script>
