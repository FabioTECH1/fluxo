<template>
  <div class="space-y-6">
    <div class="bg-white rounded-lg shadow-sm border border-gray-100 dark:bg-gray-900 dark:border-gray-800">
      <div class="px-6 py-4 border-b border-gray-100 dark:border-gray-800">
        <div>
          <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Environment</h2>
          <p class="text-sm text-gray-600 mt-1 dark:text-gray-400">Edit this application's .env file. Fluxo removes the file if the application is uninstalled.</p>
        </div>
      </div>
      <div class="p-6 space-y-5">
        <div>
          <p class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">Environment variables</p>
          <p class="text-xs text-gray-500 mb-1 dark:text-gray-400">Your application's environment variables.</p>
          <p class="text-xs text-red-600 mb-2 dark:text-red-400">Environment variables should not be shared publicly.</p>
          <div class="relative w-full">
            <div class="flex justify-between items-center mb-2">
              <div class="flex items-center gap-2">
                <span class="text-xs text-gray-400 dark:text-gray-500">{{ lineCount }} {{ lineCount === 1 ? 'line' : 'lines' }}</span>
                <span v-if="isDirty" class="inline-flex items-center gap-1.5 px-2 py-0.5 rounded text-[10px] font-semibold bg-amber-50 text-amber-700 border border-amber-200 dark:bg-amber-900/30 dark:text-amber-400 dark:border-amber-900/50 animate-pulse">
                  <span class="h-1.5 w-1.5 rounded-full bg-amber-500"></span>
                  Unsaved Changes
                </span>
              </div>
              <button type="button" :aria-label="revealed ? 'Hide environment variables' : 'Reveal environment variables'" @click="revealed = !revealed" class="inline-flex items-center gap-1.5 px-3 py-1.5 text-xs text-gray-600 bg-white border border-gray-200 rounded-lg hover:bg-gray-50 font-semibold transition-colors dark:text-gray-400 dark:bg-gray-800 dark:border-gray-700 dark:hover:bg-gray-700">
                <EyeSlashIcon v-if="revealed" class="h-4 w-4" aria-hidden="true" />
                <EyeIcon v-else class="h-4 w-4" aria-hidden="true" />
                {{ revealed ? 'Hide' : 'Reveal' }}
              </button>
            </div>
            <ScriptEditor
              :key="String(route.params.id)"
              v-model="envContent"
              language="env"
              label="Environment variables editor"
              placeholder="APP_NAME=Laravel&#10;APP_ENV=production&#10;APP_KEY=&#10;APP_DEBUG=false"
              :readonly="saving || !loaded"
              :busy="saving || loading"
              :masked="!revealed"
              masked-message="Click to reveal environment variables"
              @keydown="handleKeyDown"
              @reveal="revealed = true"
            />
          </div>
        </div>

        <ToggleSwitch v-if="site?.app_type === 'laravel'" v-model="cacheConfig" label="Rebuild configuration cache after saving" label-position="left" :disabled="saving || !loaded"
          description="Run php artisan config:cache after saving. This preference is saved per site with Save environment." />

        <NoticeBanner v-if="['laravel-go', 'laravel-rust'].includes(site?.app_type)" message="After saving, restart the app and its queue worker, or deploy, to apply the changes.">
          <template #actions>
            <AppButton variant="secondary" size="sm" :disabled="(site?.app_type==='laravel-rust'&&!site.rust_deployed) || saving || isDirty || !loaded"
              :loading="restarting" @click="restartApplication">Restart application</AppButton>
          </template>
        </NoticeBanner>

        <div class="flex justify-end pt-2 border-t border-gray-100 dark:border-gray-800">
          <button @click="saveEnv" :disabled="saving || loading || !loaded"
            class="px-4 py-2 text-white bg-blue-600 rounded-lg shadow-sm hover:bg-blue-700 font-semibold text-sm transition-all disabled:opacity-50"
            :class="isDirty ? 'ring-2 ring-blue-500/50 ring-offset-2 dark:ring-offset-gray-900 shadow-lg' : ''">
            {{ saving ? 'Saving...' : 'Save environment' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { apiErrorMessage } from '../../utils/apiError';
import { EyeIcon, EyeSlashIcon } from '@heroicons/vue/24/outline';
import { ref, computed, onActivated, onBeforeUnmount, onDeactivated, onMounted, watch } from 'vue';
import { useRoute, onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router';
import { useToast } from '../../composables/useToast';
import { apiClient } from '../../api/client';
import { useConfirm } from '../../composables/useConfirm';
import ScriptEditor from '../../components/ScriptEditor.vue';
import ToggleSwitch from '../../components/ToggleSwitch.vue';
import NoticeBanner from '../../components/NoticeBanner.vue';
import AppButton from '../../components/AppButton.vue';

const route = useRoute();
let siteId = route.params.id as string;
const { addToast, showToast, updateToast } = useToast();
const { confirm } = useConfirm();

const envContent = ref('');
const site = ref<any>(null);
const initialEnvContent = ref('');
const revealed = ref(false);
const cacheConfig = ref(false);
const initialCacheConfig = ref(false);
const saving = ref(false);
const loaded = ref(false);
const loading = ref(false);
let envRequestVersion = 0;
let siteRequestVersion = 0;

const lineCount = computed(() => {
  return envContent.value.split('\n').length;
});

const isDirty = computed(() => {
  return envContent.value !== initialEnvContent.value || cacheConfig.value !== initialCacheConfig.value;
});

const handleKeyDown = (event: KeyboardEvent) => {
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 's') {
    event.preventDefault();
    if (!saving.value && revealed.value) void saveEnv();
  }
};
const fetchEnv = async () => {
  if (isDirty.value || saving.value) return;
  const originalContent = envContent.value;
  const request = ++envRequestVersion;
  const requestedSiteId = siteId;
  loading.value = true;
  try {
    const data = await apiClient.getSiteEnv(requestedSiteId, true);
    if (request !== envRequestVersion || requestedSiteId !== siteId || saving.value || isDirty.value || envContent.value !== originalContent) return;
    if (typeof data?.content !== 'string') throw new Error('Invalid environment response');
    envContent.value = data.content;
    initialEnvContent.value = data.content;
    cacheConfig.value = data.cache_config_after_save === true;
    initialCacheConfig.value = cacheConfig.value;
    loaded.value = true;
  } catch (error: any) {
    if (request === envRequestVersion && requestedSiteId === siteId) {
      addToast(apiErrorMessage(error, 'Could not refresh environment variables'), 'error');
    }
  } finally {
    if (request === envRequestVersion && requestedSiteId === siteId) loading.value = false;
  }
};

const fetchSite = async () => {
  const request = ++siteRequestVersion;
  const requestedSiteId = siteId;
  try {
    const nextSite = await apiClient.getSite(requestedSiteId);
    if (request === siteRequestVersion && requestedSiteId === siteId) site.value = nextSite;
  } catch (e) {}
};

const restarting=ref(false);
let restartVersion=0;
async function restartApplication() {
  if(restarting.value||saving.value||isDirty.value||!loaded.value) return;
  const id=siteId,applicationType=site.value?.app_type,request=++restartVersion;
  if(!['laravel-go','laravel-rust'].includes(applicationType)) return;
  const label=applicationType==='laravel-rust'?'Laravel Rust':'Laravel Go';
  const current=()=>environmentActive&&request===restartVersion&&id===siteId&&applicationType===site.value?.app_type;
  restarting.value=true;
  try {
    if(!await confirm({title:`Restart ${label}`,message:'The app and its managed queue worker will restart to use the saved environment.',confirmText:'Restart application'})||!current()) return;
    await apiClient.restartCompiledSite(id);
    if(current()) addToast(`${label} restarted`,'success');
  } catch(cause) {
    if(current()) addToast(apiErrorMessage(cause,`Couldn’t restart ${label}.`),'error');
  } finally {if(current()) restarting.value=false;}
}

const saveEnv = async () => {
  if (saving.value || loading.value || !loaded.value) return;
  saving.value = true;
  const requestedSiteId = siteId;
  const contentToSave = envContent.value;
  const cacheAfterSave = ['laravel-go', 'laravel-rust'].includes(site.value?.app_type) ? false : cacheConfig.value;
  const toastId = showToast({
    title: 'Saving environment',
    description: cacheAfterSave ? 'Saving the file and rebuilding the configuration cache. This may take a moment.' : 'This may take a moment.',
    type: 'loading',
  });
  try {
    const result = await apiClient.saveSiteEnv(requestedSiteId, contentToSave, cacheAfterSave);
    if (siteId === requestedSiteId) {
      initialEnvContent.value = contentToSave;
      initialCacheConfig.value = cacheAfterSave;
    }

    if (result?.apply_status === 'pending_restart') {
      updateToast(toastId, {
        title: 'Environment saved',
        description: 'Restart the app and its queue worker, or deploy, to apply the changes.',
        type: 'warning',
        action: { label: 'Open processes', to: `/sites/${requestedSiteId}/processes/daemons` },
      });
    } else if (cacheAfterSave) {
      if (result?.cache_status === 'success') {
        updateToast(toastId, {
          title: 'Environment saved',
          description: 'The configuration cache was rebuilt successfully.',
          type: 'success',
        });
      } else {
        updateToast(toastId, {
          title: 'Environment saved with a warning',
          description: result?.cache_error || 'The environment was saved, but the configuration cache rebuild could not be confirmed. Save again to retry.',
          type: 'warning',
        });
      }
    } else {
      updateToast(toastId, {
        title: 'Environment saved',
        description: null,
        type: 'success',
      });
    }

  } catch (e: any) {
    updateToast(toastId, {
      title: 'Environment could not be saved',
      description: apiErrorMessage(e, 'Please try again.'),
      type: 'error',
    });
  } finally {
    saving.value = false;
  }
};

const confirmDiscardChanges = async (to?: { path?: string }) => {
  if (to?.path === '/login') {
    envContent.value = initialEnvContent.value;
    cacheConfig.value = initialCacheConfig.value;
    revealed.value = false;
    return true;
  }
  if (saving.value) {
    addToast('Please wait for the environment save to finish.', 'info');
    return false;
  }
  if (!isDirty.value) return true;
  const approved = await confirm({
    title: 'Discard environment changes?',
    message: 'Your unsaved .env changes will be lost if you leave this page.',
    confirmText: 'Discard changes',
    cancelText: 'Keep editing',
    variant: 'danger',
  });
  if (approved) {
    envContent.value = initialEnvContent.value;
    cacheConfig.value = initialCacheConfig.value;
    revealed.value = false;
  }
  return approved;
};

onBeforeRouteLeave(confirmDiscardChanges);
onBeforeRouteUpdate((to) => (
  to.params.id !== siteId ? confirmDiscardChanges(to) : true
));

let environmentActive = false;
const activateEnvironment = () => {
  if (environmentActive) return;
  environmentActive = true;
  void fetchSite();
  void fetchEnv();
};
const refreshEnvironmentOnReturn = () => {
  if (environmentActive && document.visibilityState === 'visible') void fetchEnv();
};
onMounted(() => {
  activateEnvironment();
  window.addEventListener('focus', refreshEnvironmentOnReturn);
  document.addEventListener('visibilitychange', refreshEnvironmentOnReturn);
});
onActivated(activateEnvironment);
onDeactivated(() => {
  environmentActive = false;
  restartVersion++;restarting.value=false;
  envRequestVersion++;
  siteRequestVersion++;
  revealed.value = false;
});
onBeforeUnmount(() => {
  environmentActive = false;
  restartVersion++;restarting.value=false;
  envRequestVersion++;
  siteRequestVersion++;
  window.removeEventListener('focus', refreshEnvironmentOnReturn);
  document.removeEventListener('visibilitychange', refreshEnvironmentOnReturn);
});

watch(() => route.params.id, (newId) => {
  if (typeof newId !== 'string' || !/^[1-9]\d*$/.test(newId) || newId === siteId) return;
  envRequestVersion++;
  siteRequestVersion++;
  restartVersion++;restarting.value=false;
  siteId = newId;
  site.value = null;
  envContent.value = '';
  initialEnvContent.value = '';
  loaded.value = false;
  loading.value = false;
  revealed.value = false;
  cacheConfig.value = false;
  initialCacheConfig.value = false;
  fetchSite();
  fetchEnv();
});
</script>
