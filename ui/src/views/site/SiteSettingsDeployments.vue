<template>
  <div v-if="site" class="space-y-6">
    <div class="bg-white rounded-lg shadow-sm border border-gray-100 dark:bg-gray-900 dark:border-gray-800">
      <div class="px-6 py-4 border-b border-gray-100 dark:border-gray-800">
        <div class="flex justify-between items-center">
          <div>
            <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Deployments</h2>
            <p class="text-sm text-gray-600 mt-1 dark:text-gray-400">Manage build and deployment settings.</p>
          </div>
          <span v-if="isDirty" class="inline-flex items-center gap-1.5 px-2 py-0.5 rounded text-[10px] font-semibold bg-amber-50 text-amber-700 border border-amber-200 dark:bg-amber-900/30 dark:text-amber-400 dark:border-amber-900/50 animate-pulse">
            <span class="h-1.5 w-1.5 rounded-full bg-amber-500"></span>
            Unsaved Changes
          </span>
        </div>
      </div>
      <div class="p-6 space-y-5">
        <div class="flex flex-col gap-3 rounded-lg border border-gray-200 bg-gray-50 px-4 py-3 sm:flex-row sm:items-center sm:justify-between dark:border-gray-700 dark:bg-gray-800/60">
          <div>
            <p class="text-sm font-semibold text-gray-900 dark:text-gray-100">Deployment strategy</p>
            <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">{{ deploymentStrategyDescription }}</p>
          </div>
          <div class="flex flex-wrap items-center gap-2">
            <StatusBadge
              :label="isZeroDowntime ? 'Zero-downtime' : 'Standard'"
              :variant="isZeroDowntime ? 'blue' : 'gray'" />
            <StatusBadge
              :label="isManaged ? 'Managed lifecycle' : 'Legacy script'"
              :variant="isManaged ? 'green' : 'yellow'" />
          </div>
        </div>

        <div v-if="isManaged" class="rounded-lg border border-blue-200 bg-blue-50/70 p-4 dark:border-blue-900/70 dark:bg-blue-950/30">
          <p class="text-sm font-semibold text-blue-900 dark:text-blue-200">Fluxo-managed deployment</p>
          <p class="mt-1 text-xs text-blue-800/80 dark:text-blue-300/80">Repository operations, release activation, runtime hooks, and cleanup are protected. The editor below contains only your application commands.</p>
          <ol class="mt-3 grid gap-1 text-xs text-blue-900 dark:text-blue-200 sm:grid-cols-2">
            <li v-for="(step, index) in managedSteps" :key="step" class="flex gap-2">
              <span class="font-mono text-blue-500">{{ index + 1 }}.</span><span>{{ step }}</span>
            </li>
          </ol>
          <div v-if="managedHooks.length" class="mt-3 border-t border-blue-200 pt-3 dark:border-blue-900/70">
            <p class="text-xs font-semibold uppercase tracking-wide text-blue-700 dark:text-blue-300">Enabled runtime hooks</p>
            <code v-for="hook in managedHooks" :key="hook" class="mt-1 block break-all text-xs text-blue-900 dark:text-blue-100">{{ hook }}</code>
          </div>
        </div>

        <div v-else class="rounded-lg border border-amber-300 bg-amber-50 p-4 dark:border-amber-900/70 dark:bg-amber-950/30">
          <p class="text-sm font-semibold text-amber-900 dark:text-amber-200">Legacy full deployment script</p>
          <p class="mt-1 text-xs text-amber-800 dark:text-amber-300">This existing site keeps its complete script unchanged. Resetting replaces it with app-specific defaults and lets Fluxo manage Git, zero-downtime activation, hooks, and cleanup.</p>
          <button type="button" class="mt-3 rounded-md bg-amber-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-amber-700 disabled:opacity-50" :disabled="converting" @click="resetToManaged">
            {{ converting ? 'Resetting…' : 'Reset to managed defaults' }}
          </button>
        </div>

        <ToggleSwitch v-if="site.app_type !== 'wordpress'" :model-value="form.push_to_deploy" label="Push to deploy" label-position="left"
          description="Automatically deploy from one signed GitHub webhook maintained for this server and repository."
          :disabled="saving || converting"
          @update:model-value="togglePushToDeploy" />

        <div>
          <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">{{ isManaged ? 'Application commands' : 'Deploy script' }}</label>
          <p class="text-xs text-gray-500 mb-1 dark:text-gray-400">{{ scriptDescription }}</p>
          <ScriptEditor
              :key="String(route.params.id)"
            v-model="deployScript"
            language="shell"
            :label="isManaged ? 'Application commands editor' : 'Deploy script editor'"
            :placeholder="deployPlaceholder"
            :readonly="saving || converting"
            :busy="saving || converting"
            @keydown="handleKeyDown"
          />
          <details v-if="helperCommands" :key="siteId" class="mt-3 text-sm text-gray-600 dark:text-gray-400">
            <summary class="cursor-pointer font-medium">Show helper commands</summary>
            <p class="mt-2 text-xs">To customize a helper, copy its function into the editor above the line that calls it.</p>
            <button type="button" class="mt-2 text-xs font-semibold text-blue-700 hover:underline dark:text-blue-300" @click="copyHelperCommands">
              Copy helper commands
            </button>
            <pre class="mt-2 max-h-72 overflow-auto rounded-lg bg-gray-50 p-3 text-xs text-gray-800 dark:bg-gray-950 dark:text-gray-200" tabindex="0"><code>{{ helperCommands }}</code></pre>
          </details>
        </div>

        <ToggleSwitch v-if="!isLaravelRust" :model-value="form.expose_env" label="Expose .env to deployment script" label-position="left"
          description="Make the site's environment variables available while the deployment script runs."
          :disabled="saving || converting"
          @update:model-value="toggleExposeEnv" />

        <div class="flex justify-end pt-2 border-t border-gray-100 dark:border-gray-800">
          <button @click="saveSettings" :disabled="saving"
            class="px-4 py-2 text-white bg-blue-600 rounded-lg shadow-sm hover:bg-blue-700 font-semibold text-sm transition-all disabled:opacity-50"
            :class="isDirty ? 'ring-2 ring-blue-500/50 ring-offset-2 dark:ring-offset-gray-900 shadow-lg' : ''">
            {{ saving ? 'Saving...' : 'Save settings' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { apiErrorMessage } from '../../utils/apiError';
import { ref, computed, onMounted, watch } from 'vue';
import { useRoute, onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router';
import { useToast } from '../../composables/useToast';
import { apiClient } from '../../api/client';
import { useConfirm } from '../../composables/useConfirm';
import ScriptEditor from '../../components/ScriptEditor.vue';
import StatusBadge from '../../components/StatusBadge.vue';
import ToggleSwitch from '../../components/ToggleSwitch.vue';
import { useSiteStore } from '../../stores/site';
import compileHelper from '../../../../internal/services/laravelgo/compile.sh?raw';
import goHelpers from '../../../../internal/services/laravelgo/application_helpers.sh?raw';
import rustHelpers from '../../../../internal/services/laravelrust/application_helpers.sh?raw';

const route = useRoute();
let siteId = route.params.id as string;
const { addToast, showToast, updateToast } = useToast();
const { confirm } = useConfirm();
const siteStore = useSiteStore();

const site = ref<any>(null);
const form = ref({ push_to_deploy: false, deploy_script: '', expose_env: false });
const deployScript = computed({
  get: () => form.value.deploy_script,
  set: (val) => { form.value.deploy_script = val; }
});
const initialForm = ref({ push_to_deploy: false, deploy_script: '', expose_env: false });
const saving = ref(false);
const converting = ref(false);
const features = ref<any>({});
let siteRequestVersion = 0;
const isZeroDowntime = computed(() => site.value?.deployment_strategy === 'zero-downtime');
const isManaged = computed(() => site.value?.deploy_script_mode === 'managed');
const isLaravelGo = computed(() => site.value?.app_type === 'laravel-go');
const isLaravelRust = computed(() => site.value?.app_type === 'laravel-rust');
const helperCommands = computed(() => {
  if (!isManaged.value || (!isLaravelGo.value && !isLaravelRust.value)) return '';
  return [isLaravelRust.value ? rustHelpers : goHelpers, compileHelper].map(script => script.trim()).join('\n\n');
});

const copyHelperCommands = async () => {
  try {
    await navigator.clipboard.writeText(helperCommands.value);
    addToast('Helper commands copied', 'success');
  } catch {
    addToast('Select the commands below to copy them.', 'error');
  }
};

const deploymentStrategyDescription = computed(() => {
  if (isLaravelGo.value || isLaravelRust.value) return 'Fluxo builds a new artifact while the current app runs, then restarts the app to activate it.';
  return isZeroDowntime.value
    ? 'Each deployment creates a new release and atomically updates the current symlink.'
    : 'Deployments update the application directly in its site directory.';
});
const scriptDescription = computed(() => {
  if (isLaravelRust.value) return 'Edit the commands that build the binary, prepare frontend assets, and run migrations. Rust builds can run for up to 50 minutes.';
  if (isLaravelGo.value) return 'Edit the commands that install dependencies, build frontend assets, compile the binary, and run migrations. Deployments are limited to 10 minutes.';
  return isManaged.value
    ? 'Commands run inside $FLUXO_DEPLOY_PATH after Fluxo prepares the repository or release. Deployments are limited to 10 minutes.'
    : 'The complete legacy Bash lifecycle. Deployments are limited to 10 minutes.';
});
const managedSteps = computed(() => {
  if (isLaravelGo.value || isLaravelRust.value) {
    return ['Update repository', 'Prepare artifact and link shared files', 'Run application commands', 'Check and activate artifact', 'Run managed runtime hooks'];
  }
  return isZeroDowntime.value
    ? ['Create and clone release', 'Link shared persistence', 'Run application commands', 'Activate current atomically', 'Run managed runtime hooks', 'Clean old releases']
    : ['Update repository in place', 'Run application commands', 'Run managed runtime hooks'];
});
const managedHooks = computed(() => {
  if (isLaravelGo.value || isLaravelRust.value) {
    const language = isLaravelRust.value ? 'Rust' : 'Go';
    const hooks = [`Restart the Laravel ${language} app and check /up`];
    if (features.value?.queue_worker_enabled) hooks.push(`Restart the Laravel ${language} queue worker`);
    hooks.push('Restore the previous artifact if activation fails');
    return hooks;
  }
  const hooks: string[] = [];
  if (features.value?.horizon_enabled) hooks.push('cd "$FLUXO_ACTIVE_SITE_PATH" && $FLUXO_PHP artisan horizon:terminate');
  if (features.value?.queue_worker_enabled) hooks.push('cd "$FLUXO_ACTIVE_SITE_PATH" && $FLUXO_PHP artisan queue:restart');
  if (features.value?.octane_enabled && !isZeroDowntime.value) hooks.push('$FLUXO_PHP artisan octane:reload');
  if (site.value?.app_type === 'node' && site.value?.node_mode === 'server') hooks.push('Restart managed Node.js service');
  if (site.value?.app_type === 'python') hooks.push('Restart managed Python service');
  return hooks;
});

const deployPlaceholder = computed(() => {
  if (isLaravelRust.value) return String.raw`# export CARGO_BUILD_JOBS=2

fluxo_build_frontend

fluxo_compile Rust "$FLUXO_RUST_BIN/cargo" build --release --locked --quiet \
  --target "$FLUXO_RUST_TARGET" --target-dir "$CARGO_TARGET_DIR" \
  --package "$FLUXO_RUST_PACKAGE" --bin "$FLUXO_RUST_BINARY"

fluxo_stage_release`;
  if (isLaravelGo.value) return String.raw`# export GOMAXPROCS=2

"$FLUXO_GO_COMPILER" mod download
fluxo_build_frontend

fluxo_compile Go "$FLUXO_GO_COMPILER" build -mod=readonly -p=1 \
  -o "$FLUXO_ARTIFACT_PATH/app" .

fluxo_stage_release`;
  if (site.value?.app_type === 'wordpress') return 'wp core update --path="$FLUXO_WEB_ROOT"\nwp plugin update --all --path="$FLUXO_WEB_ROOT"';
  if (site.value?.app_type === 'node') return 'if [ -f package.json ]; then\n  if [ -n "$FLUXO_NODE_INSTALL_COMMAND" ]; then\n    bash -lc "$FLUXO_NODE_INSTALL_COMMAND"\n  fi\n\n  if [ -n "$FLUXO_NODE_BUILD_COMMAND" ]; then\n    bash -lc "$FLUXO_NODE_BUILD_COMMAND"\n  fi\nfi';
  if (site.value?.app_type === 'python') return 'cd "$FLUXO_APP_DIRECTORY"\nif [ -n "$FLUXO_PYTHON_INSTALL_COMMAND" ]; then\n  bash -lc "$FLUXO_PYTHON_INSTALL_COMMAND"\nfi\n\nif [ -n "$FLUXO_PYTHON_BUILD_COMMAND" ]; then\n  bash -lc "$FLUXO_PYTHON_BUILD_COMMAND"\nfi';
  if (site.value?.app_type === 'html') return 'if [ -f package.json ]; then\n  npm ci || npm install\n  npm run --if-present build\nfi';
  if (site.value?.app_type === 'php') return '$FLUXO_COMPOSER install --no-dev --no-interaction --prefer-dist --optimize-autoloader';
  const composer = '$FLUXO_COMPOSER install --no-dev --no-interaction --prefer-dist --optimize-autoloader';
  return site.value?.db_engine ? `${composer}\n$FLUXO_PHP artisan migrate --force` : composer;
});

const isDirty = computed(() => {
	return form.value.push_to_deploy !== initialForm.value.push_to_deploy ||
	       form.value.deploy_script !== initialForm.value.deploy_script ||
	       form.value.expose_env !== initialForm.value.expose_env;
});

const handleKeyDown = (event: KeyboardEvent) => {
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 's') {
    event.preventDefault();
    if (!saving.value && !converting.value) void saveSettings();
  }
};
const fetchSite = async () => {
  const request = ++siteRequestVersion;
  const requestedSiteId = siteId;
  try {
    const nextSite = await apiClient.getSite(requestedSiteId, true);
    let nextFeatures: any = {};
    try { nextFeatures = await apiClient.getSiteFeatures(requestedSiteId, true); } catch {}
    if (request !== siteRequestVersion || requestedSiteId !== siteId) return;
    site.value = nextSite;
    features.value = nextFeatures;
    if (nextSite) {
      form.value = {
        push_to_deploy: !!nextSite.push_to_deploy,
        deploy_script: nextSite.deploy_script || '',
        expose_env: !!nextSite.expose_env,
      };
      initialForm.value = { ...form.value };
    }
  } catch (e) {}
};

const resetToManaged = async () => {
  const confirmed = await confirm({
    title: 'Reset deployment script?',
    message: 'Replace this complete legacy script with managed app-specific defaults? Copy any custom commands you need before continuing.',
    confirmText: 'Reset to defaults',
    cancelText: 'Cancel',
    variant: 'danger',
  });
  if (!confirmed) return;
  converting.value = true;
  try {
    await apiClient.updateSite(siteId, { deploy_script_mode: 'managed' });
    await fetchSite();
    try { await siteStore.fetchSite(siteId, true); } catch (e) {}
    addToast('Managed deployment lifecycle enabled', 'success');
  } catch (e: any) {
    addToast(apiErrorMessage(e, 'Failed to enable managed deployments'), 'error');
  } finally {
    converting.value = false;
  }
};

const togglePushToDeploy = (enabled: boolean) => {
	form.value.push_to_deploy = enabled;
};

const toggleExposeEnv = (enabled: boolean) => {
	form.value.expose_env = enabled;
};

const saveSettings = async () => {
  if (saving.value || converting.value) return;
  saving.value = true;
  const requestedSiteId = siteId;
  const payload = {
    push_to_deploy: form.value.push_to_deploy,
    deploy_script: form.value.deploy_script,
    expose_env: form.value.expose_env,
  };
  const toastId = showToast({
    title: 'Saving deployment settings',
    description: 'This may take a moment.',
    type: 'loading',
  });
  try {
    await apiClient.updateSite(requestedSiteId, payload);
    if (siteId === requestedSiteId) initialForm.value = { ...payload };
    try { await siteStore.fetchSite(requestedSiteId, true); } catch (e) {}
    updateToast(toastId, {
      title: 'Deployment settings saved',
      description: null,
      type: 'success',
    });
  } catch (e: any) {
    updateToast(toastId, {
      title: 'Deployment settings could not be saved',
      description: apiErrorMessage(e, 'Please try again.'),
      type: 'error',
    });
  } finally {
    saving.value = false;
  }
};

const confirmDiscardChanges = async (to?: { path?: string }) => {
  if (to?.path === '/login') {
    form.value = { ...initialForm.value };
    return true;
  }
  if (saving.value || converting.value) {
    addToast('Please wait for the deployment settings operation to finish.', 'info');
    return false;
  }
  if (!isDirty.value) return true;
  const approved = await confirm({
    title: 'Discard deployment changes?',
    message: 'Your unsaved application commands and deployment settings will be lost if you leave this page.',
    confirmText: 'Discard changes',
    cancelText: 'Keep editing',
    variant: 'danger',
  });
  if (approved) {
    form.value = { ...initialForm.value };
  }
  return approved;
};

onBeforeRouteLeave(confirmDiscardChanges);
onBeforeRouteUpdate((to) => (
  to.params.id !== siteId ? confirmDiscardChanges(to) : true
));

onMounted(fetchSite);

watch(() => route.params.id, (newId) => {
  if (typeof newId !== 'string' || !/^[1-9]\d*$/.test(newId) || newId === siteId) return;
  siteRequestVersion++;
  siteId = newId;
  site.value = null;
  features.value = {};
  form.value = { push_to_deploy: false, deploy_script: '', expose_env: false };
  initialForm.value = { ...form.value };
  fetchSite();
});
</script>
