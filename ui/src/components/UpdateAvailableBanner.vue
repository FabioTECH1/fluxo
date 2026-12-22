<template>
  <BaseModal :model-value="progressOpen" :title="completed ? 'Fluxo updated successfully' : failure ? 'Update needs attention' : 'Updating Fluxo'"
    max-width="max-w-md" :hide-footer="watching" :show-close="failure" :dismiss-on-escape="failure" :dismiss-on-backdrop="false"
    @update:model-value="value => { if (!value && failure) closeProgress() }">
    <div class="space-y-5">
      <div role="status" aria-live="polite" class="flex items-start gap-3">
        <span class="flex h-12 w-12 shrink-0 items-center justify-center rounded-xl" :class="failure ? 'bg-amber-50 text-amber-700 dark:bg-amber-500/10 dark:text-amber-400' : completed ? 'bg-green-50 text-green-600 dark:bg-green-500/10 dark:text-green-400' : 'bg-blue-50 text-blue-600 dark:bg-blue-500/10 dark:text-blue-400'">
          <ExclamationTriangleIcon v-if="failure" class="size-6" aria-hidden="true" />
          <CheckCircleIcon v-else-if="completed" class="size-7" aria-hidden="true" />
          <ArrowPathIcon v-else class="size-6 animate-spin motion-reduce:animate-none" aria-hidden="true" />
        </span>
        <div class="min-w-0">
          <p v-if="updateFrom && updateTo" class="font-semibold text-gray-900 dark:text-gray-100">v{{ updateFrom }}
            <span class="whitespace-nowrap"><ArrowRightIcon class="mx-1 inline-block size-4 align-middle" stroke-width="2" aria-hidden="true" /><span class="sr-only">to </span>v{{ updateTo }}</span></p>
          <p class="mt-1 text-sm leading-6 wrap-anywhere text-gray-600 dark:text-gray-400">{{ message }}</p>
        </div>
      </div>
      <ol class="space-y-3" aria-label="Update progress">
        <li v-for="step in steps" :key="step.label" class="flex items-center gap-2.5 text-sm" :class="step.state === 'pending' ? 'text-gray-500 dark:text-gray-400' : 'text-gray-900 dark:text-gray-100'" :aria-current="step.state === 'current' ? 'step' : undefined">
          <CheckCircleIcon v-if="step.state === 'complete'" class="size-4 shrink-0 text-green-600 dark:text-green-400" aria-hidden="true" />
          <ArrowPathIcon v-else-if="step.state === 'current'" class="size-4 shrink-0 animate-spin text-blue-600 motion-reduce:animate-none" aria-hidden="true" />
          <ExclamationTriangleIcon v-else-if="step.state === 'failed'" class="size-4 shrink-0 text-red-600" aria-hidden="true" />
          <span v-else class="size-4 shrink-0 rounded-full border border-gray-300 dark:border-gray-600" aria-hidden="true"></span>
          <span>{{ step.label }}</span><span class="sr-only">{{ step.state }}</span>
        </li>
      </ol>
      <p v-if="watching" class="text-sm leading-6 text-gray-500 dark:text-gray-400">Fluxo will reconnect automatically. You can safely close this page.</p>
    </div>
    <template #footer>
      <AppButton v-if="completed" @click="refresh">Refresh dashboard</AppButton>
      <template v-else-if="failure">
        <AppButton variant="secondary" @click="closeProgress">Close</AppButton>
        <AppButton v-if="phase === 'unconfirmed'" @click="retryStatus">Check status</AppButton>
        <AppButton v-else-if="canUpdate && ['blocked','verification_failed'].includes(phase)" @click="closeProgress(); review()">Review update</AppButton>
      </template>
    </template>
  </BaseModal>
  <section v-if="!onSystem && visible && !progressOpen" aria-label="Fluxo update" class="mx-auto w-full max-w-6xl px-6 pt-3">
    <NoticeBanner :message="message" :tone="failure ? 'warning' : 'info'">
      <template #actions>
        <button v-if="releaseURL" type="button" class="text-sm font-medium hover:underline" :disabled="checking" @click="notesOpen = true">Release notes</button>
        <AppButton v-if="canUpdate && !watching && !completed" size="sm" :loading="checking" @click="review">{{ checking ? 'Checking…' : 'Review update' }}</AppButton>
        <AppButton v-if="completed" size="sm" @click="refresh">Refresh dashboard</AppButton>
        <button v-if="!watching" :disabled="checking" type="button" class="p-2" :aria-label="`Dismiss Fluxo ${latestVersion} update notice`" @click="dismiss">
          <XMarkIcon class="h-4 w-4" aria-hidden="true" />
        </button>
      </template>
    </NoticeBanner>
  </section>
  <BaseModal v-model="notesOpen" :title="`Fluxo v${latestVersion} release notes`" max-width="max-w-lg">
    <div class="space-y-3 text-sm leading-6 text-gray-700 dark:text-gray-300">
      <p v-if="!notes.length">Release notes aren’t available here yet.</p>
      <template v-for="(line, index) in notes" :key="index">
        <h4 v-if="line.startsWith('#')" class="font-semibold text-gray-950 dark:text-white">{{ line.replace(/^#+\s*/, '') }}</h4>
        <p v-else class="wrap-anywhere">{{ line.replace(/^[-*]\s+/, '• ') }}</p>
      </template>
      <a v-if="releaseURL && releaseURL.startsWith('https://github.com/')" :href="releaseURL" target="_blank" rel="noopener noreferrer" class="inline-block text-blue-600 hover:underline dark:text-blue-400">View on GitHub</a>
    </div>
    <template #footer>
      <AppButton variant="secondary" @click="notesOpen = false">Close</AppButton>
    </template>
  </BaseModal>
  <BaseModal v-if="canUpdate" v-model="open" title="Update Fluxo" max-width="max-w-md" :loading="sending"
    confirm-text="Update Fluxo" :confirm-disabled="!password || sending" @submit="start">
    <form class="space-y-4 text-sm text-gray-700 dark:text-gray-300" @submit.prevent="start">
      <p class="font-semibold">Fluxo v{{ currentVersion }}
        <span class="whitespace-nowrap"><ArrowRightIcon class="mx-1 inline-block size-4 align-middle" stroke-width="2" aria-hidden="true" /><span class="sr-only">to </span>v{{ latestVersion }}</span></p>
      <p>The dashboard will disconnect briefly while Fluxo restarts. The update continues if you close this page.</p>
      <p>Fluxo will reuse your saved installation choices. Keep SSH access available in case recovery is needed.</p>
      <label class="block" for="panel-update-password">Current password</label>
      <PasswordInput id="panel-update-password" v-model="password" autocomplete="current-password"
        placeholder="Enter your Fluxo password" :allow-generate="false" :minlength="1" :disabled="sending" required />
      <ErrorAlert :message="error" />
    </form>
  </BaseModal>
</template>

<script setup lang="ts">
import { computed } from 'vue';
import { XMarkIcon, ArrowPathIcon, ArrowRightIcon, CheckCircleIcon, ExclamationTriangleIcon } from '@heroicons/vue/24/outline';
import { useRoute } from 'vue-router';
import { usePanelUpdates } from '../composables/usePanelUpdates';
import NoticeBanner from './NoticeBanner.vue';
import BaseModal from './BaseModal.vue';
import PasswordInput from './PasswordInput.vue';
import ErrorAlert from './ErrorAlert.vue';
import AppButton from './AppButton.vue';

const route = useRoute();
const onSystem = computed(() => route.path === '/settings/system');
const {
  progressOpen, completed, failure, watching, closeProgress, updateFrom, updateTo, message, steps, refresh,
  phase, retryStatus, canUpdate, review, visible, releaseURL, checking, notesOpen, latestVersion, dismiss,
  notes, open, sending, password, start, currentVersion, error,
} = usePanelUpdates();
</script>
