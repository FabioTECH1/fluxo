<template>
  <div class="space-y-5">
    <PageHeader title="Go toolchain" subtitle="Manage Go compilers installed on this server." />
    <SkeletonLoader v-if="loading" type="card" />
    <Card v-else>
      <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Versions</h2>
          <p class="mt-1 text-sm text-gray-600 dark:text-gray-400">The default version applies to new Laravel Go sites.</p>
        </div>
        <div class="flex flex-wrap items-center gap-3">
          <template v-if="catalog.length">
            <select v-model="installVersion" aria-label="Go version to install"
              class="rounded-lg border border-gray-200 px-3 py-2 text-sm transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100"
              :disabled="disabled">
              <option v-for="release in catalog" :key="release.version" :value="release.version" :disabled="isInstalled(release.version)">
                Go {{ displayVersion(release.version) }}{{ isInstalled(release.version) ? ' (installed)' : '' }}
              </option>
            </select>
            <AppButton :disabled="disabled || !installVersion || isInstalled(installVersion) || !!status?.snapshot.error" :loading="reviewing"
              @click="review({ action: 'install', version: installVersion })">
              Install version
            </AppButton>
          </template>
        </div>
      </div>

      <ErrorAlert v-if="error" class="mb-3" :message="error" />
      <ErrorAlert v-else-if="status?.snapshot.error" class="mb-3" :message="status.snapshot.error" />
      <AppButton v-if="error || status?.snapshot.error" variant="secondary" class="mb-3"
        :disabled="loading || checking || reviewing || applying" @click="reload">Try again</AppButton>
      <div class="max-h-[300px] overflow-y-auto">
        <DataTable :columns="versionColumns" :items="versions" aria-label="Installed Go versions" empty-text="No Go versions installed.">
          <template #version="{ item }">
            <span class="font-medium text-gray-900 dark:text-gray-100">Go {{ displayVersion(item.version) }}</span>
            <p v-if="item.operatorManaged" class="mt-1 text-xs text-gray-500 dark:text-gray-400">Operator-managed</p>
          </template>
          <template #status="{ item }">
            <StatusBadge :label="item.needsAttention ? 'Needs attention' : 'Installed'" :variant="item.needsAttention ? 'yellow' : 'green'" />
          </template>
          <template #site_default="{ item }">
            <StatusBadge v-if="item.default" label="Default" variant="blue" />
            <button v-else-if="!item.operatorManaged && !item.needsAttention" type="button" :disabled="disabled"
              class="text-xs font-semibold text-blue-600 hover:text-blue-900 disabled:opacity-50 dark:text-blue-400 dark:hover:text-blue-300"
              @click="review({ action: 'default', version: item.version })">Set as default</button>
            <span v-else class="text-gray-400">—</span>
          </template>
          <template #actions="{ item }">
            <TableActionMenu v-if="!item.operatorManaged" :items="versionMenu(item)" :aria-label="'Go ' + displayVersion(item.version) + ' actions'"
              :disabled="disabled" :loading="checking && checkingVersion === item.version" @select="action => versionAction(action, item)" />
          </template>
        </DataTable>
      </div>

      <div class="mt-3 flex flex-wrap items-center justify-between gap-2 text-xs text-gray-500 dark:text-gray-400">
        <p v-if="latest">Latest verified patch <code>{{ latest.version }}</code></p>
        <p v-if="status?.snapshot.checked_at">Checked {{ new Date(status.snapshot.checked_at * 1000).toLocaleString() }}</p>
      </div>
      <p v-if="readiness?.go_version && !readiness.toolchain_ready" class="mt-3 text-sm text-gray-600 dark:text-gray-400">
        Laravel Go builds also need compatible frontend tools.
        <RouterLink to="/runtime/node" class="font-medium text-blue-600 underline dark:text-blue-400">Set up Node.js</RouterLink>
      </p>
      <p v-if="operation?.status === 'running'" role="status" class="mt-4 text-sm text-gray-600 dark:text-gray-400">Applying the reviewed Go toolchain change…</p>
      <p v-if="operation?.status === 'succeeded'" role="status" class="mt-4 text-sm text-green-700 dark:text-green-400">Go toolchain change saved.</p>
      <ErrorAlert v-if="operation?.error" class="mt-4" :message="operation.error" />
    </Card>
    <GoCompilerReviewModal :plan="plan" :details="details" :loading="applying" :error="applyError" @close="closeReview" @confirm="apply" />
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import AppButton from '../components/AppButton.vue';
import Card from '../components/Card.vue';
import DataTable from '../components/DataTable.vue';
import ErrorAlert from '../components/ErrorAlert.vue';
import GoCompilerReviewModal from '../components/GoCompilerReviewModal.vue';
import PageHeader from '../components/PageHeader.vue';
import SkeletonLoader from '../components/SkeletonLoader.vue';
import StatusBadge from '../components/StatusBadge.vue';
import TableActionMenu from '../components/TableActionMenu.vue';
import { useGoCompilerUpdates } from '../composables/useGoCompilerUpdates';
import type { GoRelease } from '../types/goRuntime';

const { status, readiness, loading, checking, reviewing, applying, error, applyError, operation, disabled, plan, check, review, close, apply, reload } = useGoCompilerUpdates(true);
const columnSpacing = { class: '!px-2 sm:!px-6', cellClass: '!px-2 sm:!px-6' };
const versionColumns = [
  { key: 'version', label: 'Version', ...columnSpacing },
  { key: 'status', label: 'Status', ...columnSpacing },
  { key: 'site_default', label: 'Site default', ...columnSpacing },
];
const installVersion = ref('');
const checkingVersion = ref('');
const details = ref<GoRelease | null>(null);
const latest = computed(() => status.value?.snapshot.releases[0]);
const catalog = computed(() => {
  const releases = [...(status.value?.snapshot.releases || [])];
  for (const installed of status.value?.installed || []) {
    if (!releases.some(release => release.version === installed.release.version)) releases.push(installed.release);
  }
  return releases;
});
const isInstalled = (version: string) => versions.value.some(item => item.version === version);
const versions = computed(() => {
  const info = status.value;
  if (!info) return [];
  const rows = info.installed.map(item => ({
    id: item.release.version,
    version: item.release.version,
    archive: item.needs_attention ? null : item.release,
    needsAttention: !!item.needs_attention,
    operatorManaged: false,
    default: info.default_source === 'managed' && info.default_version === item.release.version,
  }));
  if (info.default_version && info.default_source !== 'managed') {
    rows.unshift({
      id: 'operator-' + info.default_version,
      version: info.default_version,
      archive: null,
      needsAttention: false,
      operatorManaged: true,
      default: true,
    });
  }
  return rows;
});
type InstalledVersion = typeof versions.value[number];

// A row only offers a newer patch from its own release family. Installing it
// retains the old compiler and existing site selections for explicit migration.
function updateFor(item: InstalledVersion) {
  if (item.operatorManaged || item.needsAttention || status.value?.snapshot.error) return undefined;
  const current = /^(go\d+\.\d+)\.(\d+)$/.exec(item.version);
  if (!current) return undefined;
  return status.value?.snapshot.releases.find(release => {
    const candidate = /^(go\d+\.\d+)\.(\d+)$/.exec(release.version);
    return candidate && candidate[1] === current[1] && Number(candidate[2]) > Number(current[2]) && !isInstalled(release.version);
  });
}

function versionMenu(item: InstalledVersion) {
  return [
    { id: 'update', label: 'Update', disabled: disabled.value || !updateFor(item) },
    { id: 'check', label: 'Check for updates', disabled: disabled.value || item.needsAttention },
    ...(item.archive ? [{ id: 'details', label: 'Version details' }] : []),
    { id: 'remove', label: 'Remove', variant: 'danger' as const, disabled: disabled.value || item.needsAttention },
  ];
}

async function versionAction(action: string, item: InstalledVersion) {
  if (disabled.value) return;
  if (action === 'check' && !item.needsAttention) {
    checkingVersion.value = item.version;
    try { await check(); }
    finally { checkingVersion.value = ''; }
  } else if (action === 'update') {
    const release = updateFor(item);
    if (release) await review({ action: 'install', version: release.version });
  } else if (action === 'details') {
    details.value = item.archive;
  } else if (action === 'remove' && !item.operatorManaged && !item.needsAttention) {
    await review({ action: 'remove', version: item.version });
  }
}

const displayVersion = (version: string) => version.replace(/^go/, '');
function closeReview() {
  details.value = null;
  close();
}

watch(catalog, (releases) => {
  if (!releases.some(release => release.version === installVersion.value && !isInstalled(release.version))) {
    installVersion.value = releases.find(release => !isInstalled(release.version))?.version || releases[0]?.version || '';
  }
});
</script>
