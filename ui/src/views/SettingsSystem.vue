<template>
 <div class="space-y-6">
  <Card id="fluxo-updates" class="scroll-mt-36">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="flex flex-wrap items-center gap-3">
        <h2 class="text-lg font-semibold">Fluxo Updates</h2>
        <StatusBadge v-if="!watching && !failure && checked" :variant="available ? 'blue' : 'green'" :label="available ? 'Update available' : 'Up to date'" />
      </div>
      <div v-if="!watching" class="flex flex-wrap items-center gap-3">
        <button v-if="available" type="button" class="text-sm font-medium text-blue-600 hover:underline dark:text-blue-400" :disabled="checking" @click="notesOpen = true">Release notes</button>
        <AppButton v-if="available && canUpdate" size="sm" :loading="checking" :disabled="sending" @click="review">{{ checking ? 'Checking…' : 'Review update' }}</AppButton>
        <AppButton v-else variant="secondary" size="sm" :disabled="sending" :loading="checking" @click="check(true)">{{ checking ? 'Checking…' : 'Check for updates' }}</AppButton>
      </div>
    </div>
    <dl class="mt-4 flex flex-wrap gap-x-10 gap-y-3 text-sm">
      <div v-if="currentVersion"><dt class="text-gray-500 dark:text-gray-400">Installed version</dt><dd class="mt-1 font-medium">v{{ currentVersion }}</dd></div>
      <div v-if="available"><dt class="text-gray-500 dark:text-gray-400">Latest version</dt><dd class="mt-1 font-medium">v{{ latestVersion }}</dd></div>
      <div v-if="checkedAt"><dt class="text-gray-500 dark:text-gray-400">Last checked</dt><dd class="mt-1 font-medium">{{ checkedAt }}</dd></div>
    </dl>
    <p v-if="failure && !progressOpen" role="status" class="mt-4 text-sm">{{ message }}</p>
    <p v-else-if="!checking && !checked" role="status" class="mt-4 text-sm">Couldn’t check for updates. Try again shortly.</p>
    <p v-else-if="available && !secure()" class="mt-4 text-sm">Open the dashboard over HTTPS to update Fluxo.</p>
  </Card>
  <Card>
   <h2 class="text-lg font-semibold mb-4">Security Updates</h2>
   <ToggleSwitch :model-value="status?.updates.state === 'enabled'" :disabled="!status?.updates.editable || busy || restartPending" label="Automatic security updates" label-position="left" description="Let Ubuntu install security updates automatically." @update:model-value="setUpdates" />
   <dl class="mt-6 border-t border-gray-100 dark:border-gray-800 divide-y divide-gray-100 dark:divide-gray-800 text-sm">
    <div class="flex flex-wrap items-center justify-between gap-2 py-4"><dt class="text-gray-500 dark:text-gray-400">Status</dt><dd><StatusBadge :label="policyLabel" :variant="status?.updates.state === 'enabled' ? 'green' : 'gray'" /></dd></div>
    <div class="flex flex-wrap items-center justify-between gap-2 py-4"><dt class="text-gray-500 dark:text-gray-400">Last update attempt</dt><dd class="flex flex-wrap items-center gap-2"><span>{{ status?.updates.last_attempt || 'Unavailable' }}</span><StatusBadge v-if="status?.updates.last_result === 'failed'" label="Failed" variant="red" /></dd></div>
    <div class="flex flex-wrap items-center justify-between gap-2 py-4"><dt class="text-gray-500 dark:text-gray-400">Running kernel</dt><dd class="font-mono text-right break-all">{{ !pollError && status?.running_kernel || 'Unavailable' }}</dd></div>
   </dl>
   <StatusNotice v-if="status && !status.updates.editable" :message="policyLabel" :details="status.updates.detail" :tone="status.updates.automatic_reboot === 'enabled' ? 'warning' : 'info'" class="mb-4" />
   <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">Covers configured security repositories. Some updates may restart services or require a server restart. {{ status?.updates.editable && status.updates.automatic_reboot === 'disabled' ? 'Your server will not restart automatically.' : 'An external automatic-reboot policy may apply; review the policy details.' }}</p>
   <p class="mt-2 text-xs leading-5 text-gray-500 dark:text-gray-400">Third-party repositories may need separate updates. Nginx package and Ubuntu release upgrades remain managed over SSH.</p>
  </Card>
  <Card>
   <h2 class="text-lg font-semibold mb-4">Power</h2>
   <div class="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-4">
    <div class="min-w-0"><h3 class="text-sm font-medium">Restart server</h3><p class="mt-1 text-sm leading-6 text-gray-500 dark:text-gray-400">All hosted sites and Fluxo will be temporarily unavailable.</p></div>
    <AppButton variant="danger" class="shrink-0" :disabled="!status || restartPending" @click="restart">Restart server</AppButton>
   </div>
  </Card>
  <StatusNotice v-if="pollError" message="Server status is unavailable" :details="pollError" tone="warning"><template #actions><AppButton variant="secondary" size="sm" @click="refresh">Retry check</AppButton></template></StatusNotice>
 </div>
</template>
<script setup lang="ts">
import { computed, onActivated, onMounted } from 'vue';
import Card from '../components/Card.vue';
import ToggleSwitch from '../components/ToggleSwitch.vue';
import StatusBadge from '../components/StatusBadge.vue';
import AppButton from '../components/AppButton.vue';
import StatusNotice from '../components/StatusNotice.vue';
import { useServerSystem } from '../composables/useServerSystem';
import { usePanelUpdates } from '../composables/usePanelUpdates';

const {
  watching, failure, checked, available, checking, notesOpen, canUpdate, sending, review, check,
  currentVersion, latestVersion, checkedAt, progressOpen, message, secure,
} = usePanelUpdates();
const {status,busy,pollError,restartPending,refresh,restart,setUpdates} = useServerSystem();
const policyLabel = computed(() => ({enabled:'Enabled',disabled:'Disabled',not_installed:'Not installed',unsupported:'Unsupported',external:'Externally managed',unknown:'Unknown'}[status.value?.updates.state || 'unknown'] || 'Unknown'));
onMounted(refresh);
onActivated(() => {
  if (globalThis.location?.hash === '#fluxo-updates') {
    document.getElementById('fluxo-updates')?.scrollIntoView({ block: 'start' });
  }
});
</script>
