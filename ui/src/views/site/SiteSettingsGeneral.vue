<template>
  <div v-if="site" class="space-y-6">
    <div class="bg-white rounded-lg shadow-sm border border-gray-100 dark:bg-gray-900 dark:border-gray-800">
      <div class="px-6 py-4 border-b border-gray-100 dark:border-gray-800">
        <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Environment Settings</h2>
        <p class="text-sm text-gray-600 mt-1 dark:text-gray-400">Configure your site's basic settings.</p>
      </div>
      <div class="p-6 space-y-5">
        <div>
          <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">Application type</label>
          <p class="text-xs text-gray-500 mb-2 dark:text-gray-400">Selected when the site was created. It cannot be changed because doing so could break the application.</p>
          <div class="inline-flex items-center gap-3"><AppTypeIcon :app-type="form.app_type" /><span class="text-sm font-semibold text-gray-900 dark:text-gray-100">{{ appTypeLabel }}</span></div>
        </div>

        <div v-if="form.app_type === 'laravel' || form.app_type === 'php' || form.app_type === 'wordpress'">
          <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">PHP version</label>
          <p class="text-xs text-gray-500 mb-1 dark:text-gray-400">You may need to update your deployment script, schedulers, and background processes when changing the site's PHP version.</p>
          <select v-model="form.php_version" class="w-64 border border-gray-200 rounded-lg px-3 py-2 text-sm focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow dark:bg-gray-800 dark:text-gray-100 dark:border-gray-600">
            <option v-for="v in phpVersions" :key="v" :value="v">PHP {{ v }}</option>
          </select>
        </div>

        <SiteGoCompilerSettings v-if="form.app_type === 'laravel-go'" :key="site.id" :site-id="Number(site.id)"
          :blocked="saving || deleting || !!site.deletion_status" />

        <SiteRustCompilerSettings v-if="form.app_type === 'laravel-rust'" :key="site.id" :site-id="Number(site.id)"
          :version="site.rust_version" :blocked="saving || deleting || !!site.deletion_status" @changed="refreshRustSelection" />

        <div v-if="form.app_type === 'node'" class="grid grid-cols-1 lg:grid-cols-2 gap-5">
          <div class="lg:col-span-2">
            <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">Preset</label>
            <div class="grid grid-cols-1 sm:grid-cols-3 border border-gray-200 dark:border-gray-700 rounded-lg overflow-hidden">
              <label class="flex items-center gap-2 px-4 py-3 cursor-pointer border-b sm:border-b-0 sm:border-r border-gray-200 dark:border-gray-700" :class="form.node_preset === 'next' ? 'bg-blue-50 dark:bg-blue-900/30' : 'bg-white dark:bg-gray-900'">
                <input v-model="form.node_preset" type="radio" value="next" class="text-blue-600 focus:ring-blue-500">
                <span class="text-sm font-semibold text-gray-800 dark:text-gray-100">Next.js</span>
              </label>
              <label class="flex items-center gap-2 px-4 py-3 cursor-pointer border-b sm:border-b-0 sm:border-r border-gray-200 dark:border-gray-700" :class="form.node_preset === 'nuxt' ? 'bg-blue-50 dark:bg-blue-900/30' : 'bg-white dark:bg-gray-900'">
                <input v-model="form.node_preset" type="radio" value="nuxt" class="text-blue-600 focus:ring-blue-500">
                <span class="text-sm font-semibold text-gray-800 dark:text-gray-100">Nuxt</span>
              </label>
              <label class="flex items-center gap-2 px-4 py-3 cursor-pointer" :class="form.node_preset === 'generic' ? 'bg-blue-50 dark:bg-blue-900/30' : 'bg-white dark:bg-gray-900'">
                <input v-model="form.node_preset" type="radio" value="generic" class="text-blue-600 focus:ring-blue-500">
                <span class="text-sm font-semibold text-gray-800 dark:text-gray-100">Generic</span>
              </label>
            </div>
          </div>

          <div>
            <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">Mode</label>
            <select v-model="form.node_mode" class="w-full border border-gray-200 rounded-lg px-3 py-2 text-sm focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow dark:bg-gray-800 dark:text-gray-100 dark:border-gray-600">
              <option value="server">Server-rendered app</option>
              <option value="static">Static build</option>
            </select>
          </div>

          <div v-if="form.node_mode === 'server'">
            <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">Server port</label>
            <input v-model.number="form.app_port" type="number" class="w-full border border-gray-200 rounded-lg px-3 py-2 text-sm focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow dark:bg-gray-800 dark:text-gray-100 dark:border-gray-600" />
          </div>

          <div>
            <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">Package manager</label>
            <select v-model="form.package_manager" class="w-full border border-gray-200 rounded-lg px-3 py-2 text-sm focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow dark:bg-gray-800 dark:text-gray-100 dark:border-gray-600">
              <option value="npm">npm</option>
              <option value="pnpm">pnpm</option>
              <option value="yarn">Yarn</option>
              <option value="bun">Bun</option>
              <option value="none">None</option>
            </select>
          </div>

          <div class="lg:col-span-2">
            <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">Build command</label>
            <input v-model="form.build_command" type="text" class="w-full border border-gray-200 rounded-lg px-3 py-2 text-sm font-mono focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow dark:bg-gray-800 dark:text-gray-100 dark:border-gray-600" />
          </div>

          <div v-if="form.node_mode === 'server'" class="lg:col-span-2">
            <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">Start command</label>
            <input v-model="form.start_command" type="text" class="w-full border border-gray-200 rounded-lg px-3 py-2 text-sm font-mono focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow dark:bg-gray-800 dark:text-gray-100 dark:border-gray-600" />
          </div>

          <div v-if="form.node_mode === 'static'" class="lg:col-span-2">
            <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">Static output directory</label>
            <input v-model="form.static_output_dir" type="text" class="w-full border border-gray-200 rounded-lg px-3 py-2 text-sm font-mono focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow dark:bg-gray-800 dark:text-gray-100 dark:border-gray-600" />
          </div>
        </div>

        <div v-if="form.app_type === 'python'" class="grid grid-cols-1 gap-5 lg:grid-cols-2">
          <div class="lg:col-span-2">
            <label class="mb-1 block text-sm font-bold text-gray-700 dark:text-gray-300">Framework preset</label>
            <select v-model="form.python_preset" class="w-full rounded-lg border border-gray-200 px-3 py-2 text-sm transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100">
              <option value="django">Django</option>
              <option value="flask">Flask</option>
              <option value="fastapi">FastAPI</option>
              <option value="generic">Generic Python</option>
            </select>
          </div>

          <div>
            <label class="mb-1 block text-sm font-bold text-gray-700 dark:text-gray-300">Package manager</label>
            <select v-model="form.package_manager" class="w-full rounded-lg border border-gray-200 px-3 py-2 text-sm transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100">
              <option value="pip">pip</option>
              <option value="uv">uv</option>
            </select>
          </div>

          <div>
            <label class="mb-1 block text-sm font-bold text-gray-700 dark:text-gray-300">Application port</label>
            <input v-model.number="form.app_port" type="number" min="1" max="65535" class="w-full rounded-lg border border-gray-200 px-3 py-2 text-sm transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100" />
          </div>

          <div>
            <label class="mb-1 block text-sm font-bold text-gray-700 dark:text-gray-300">Application directory</label>
            <p class="mb-1 text-xs text-gray-500 dark:text-gray-400">Relative to the repository root. Use <span class="font-mono">.</span> when the app is at the root.</p>
            <input v-model="form.app_directory" type="text" class="w-full rounded-lg border border-gray-200 px-3 py-2 font-mono text-sm transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100" />
          </div>

          <div>
            <label class="mb-1 block text-sm font-bold text-gray-700 dark:text-gray-300">Application entrypoint</label>
            <p class="mb-1 text-xs text-gray-500 dark:text-gray-400">Python module and callable, such as <span class="font-mono">config.wsgi:application</span>.</p>
            <input v-model="form.python_entrypoint" type="text" class="w-full rounded-lg border border-gray-200 px-3 py-2 font-mono text-sm transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100" />
          </div>

          <div class="lg:col-span-2">
            <label class="mb-1 block text-sm font-bold text-gray-700 dark:text-gray-300">Build command</label>
            <input v-model="form.build_command" type="text" class="w-full rounded-lg border border-gray-200 px-3 py-2 font-mono text-sm transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100" />
          </div>

          <div class="lg:col-span-2">
            <label class="mb-1 block text-sm font-bold text-gray-700 dark:text-gray-300">Start command</label>
            <p class="mb-1 text-xs text-gray-500 dark:text-gray-400">Fluxo substitutes <span class="font-mono">$FLUXO_APP_PORT</span> before starting the managed process.</p>
            <input v-model="form.start_command" type="text" required class="w-full rounded-lg border border-gray-200 px-3 py-2 font-mono text-sm transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100" />
          </div>
        </div>
      </div>
    </div>

    <div class="bg-white rounded-lg shadow-sm border border-gray-100 dark:bg-gray-900 dark:border-gray-800">
      <div class="px-6 py-4 border-b border-gray-100 dark:border-gray-800">
        <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Directories</h2>
        <p class="text-sm text-gray-600 mt-1 dark:text-gray-400">Configure your site's directory settings. If you have queue workers, background processes or scheduled jobs configured for this site, you will need to re-create them after updating the directories.</p>
      </div>
      <div class="p-6 space-y-5">
        <div>
          <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">Root directory</label>
          <p class="text-xs text-gray-500 mb-1 dark:text-gray-400">{{ ['laravel-go', 'laravel-rust'].includes(form.app_type) ? 'The repository directory used for builds.' : 'The active directory where your application code lives.' }}</p>
          <div class="flex items-center gap-2 min-w-0">
            <span class="text-sm font-mono text-gray-500 dark:text-gray-400 break-all">{{ activeRootPath }}</span>
            <span class="text-sm text-gray-400 dark:text-gray-500">/</span>
          </div>
          <p v-if="isZeroDowntime" class="mt-1 text-xs text-blue-600 dark:text-blue-400">
            <span class="font-mono">current</span> is a managed symlink to the active release.
          </p>
        </div>

        <div v-if="['laravel-go', 'laravel-rust'].includes(form.app_type)">
          <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">Web directory</label>
          <code class="text-sm text-gray-500 dark:text-gray-400 break-all">{{ activeRootPath }}/{{ form.app_type === 'laravel-rust' ? '.fluxo-rust' : '.fluxo-go' }}/current/public</code>
        </div>
        <div v-else-if="form.app_type !== 'node' && form.app_type !== 'python'">
          <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">Web directory</label>
          <p class="text-xs text-gray-500 mb-1 dark:text-gray-400">The publicly accessible directory that Nginx will serve the site from.</p>
          <div class="flex flex-col sm:flex-row sm:items-center gap-2 min-w-0">
            <div class="flex items-center gap-2 min-w-0">
              <span class="text-sm font-mono text-gray-500 dark:text-gray-400 break-all">{{ activeRootPath }}</span>
            </div>
            <input v-model="form.web_root" class="w-full sm:w-32 border border-gray-200 rounded-lg px-3 py-1.5 text-sm font-mono focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow dark:bg-gray-800 dark:text-gray-100 dark:border-gray-600" />
          </div>
        </div>
      </div>
    </div>

    <div v-if="form.app_type !== 'wordpress'" class="bg-white rounded-lg shadow-sm border border-gray-100 dark:bg-gray-900 dark:border-gray-800">
      <div class="px-6 py-4 border-b border-gray-100 dark:border-gray-800 flex justify-between items-center">
        <div>
          <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Git</h2>
          <p class="text-sm text-gray-600 mt-1 dark:text-gray-400">Configure your site's Git settings.</p>
        </div>
        <AppButton variant="secondary" size="sm" :loading="refreshingGit" :disabled="loadingSite || saving" @click="refreshGit" title="Refresh Git options" aria-label="Refresh Git options">
          <svg :class="{ 'animate-spin': refreshingGit }" class="w-4 h-4" aria-hidden="true" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" /></svg>
        </AppButton>
      </div>
      <div class="p-6 space-y-4">
        <NoticeBanner v-if="!site.github_account_id && site.repository" message="This site's GitHub account link is missing. Its saved repository and branch are shown below; reconnecting does not automatically claim older unlinked sites.">
          <template #actions><AppButton to="/settings/source-control" variant="secondary" size="sm">GitHub connections</AppButton></template>
        </NoticeBanner>
        <ErrorAlert :message="gitOptionsError ? 'GitHub options could not be fully loaded. Your saved settings are still shown.' : ''" :details="gitOptionsError" />
        <div class="grid grid-cols-1 gap-5 lg:grid-cols-2">
          <div class="min-w-0">
            <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">Repository</label>
            <p class="text-xs text-gray-500 mb-1 dark:text-gray-400">Configure the Git repository that should be deployed.</p>
            <div class="w-full max-w-80">
              <SearchSelect v-model="form.repository" :options="repoOptions" placeholder="Select a repository" @update:model-value="onRepoChange" />
            </div>
          </div>

          <div class="min-w-0">
            <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">Branch</label>
            <p class="text-xs text-gray-500 mb-1 dark:text-gray-400">Configure the Git branch that should be deployed.</p>
            <div class="w-full max-w-80">
              <SearchSelect v-model="form.branch" :options="branchOptions" :disabled="!form.repository" placeholder="Select a branch" />
            </div>
          </div>
        </div>
      </div>
    </div>

    <div class="flex justify-end border-t border-gray-100 pt-4 dark:border-gray-800">
      <AppButton variant="primary" :loading="saving" :disabled="!!site.deletion_status" @click="saveSettings">
        {{ saving ? 'Saving...' : 'Save settings' }}
      </AppButton>
    </div>

    <div class="bg-white rounded-lg shadow-sm border border-red-100 dark:bg-gray-900 dark:border-red-900/30">
      <div class="px-6 py-4 border-b border-red-100 dark:border-red-900/30">
        <h2 class="text-lg font-semibold text-red-600 dark:text-red-400">Danger</h2>
        <p class="text-sm text-gray-600 mt-1 dark:text-gray-400">Destructive actions that cannot be undone.</p>
      </div>
      <div class="p-6">
        <label class="block text-gray-700 text-sm font-bold mb-1 dark:text-gray-300">Delete site</label>
        <p class="text-xs text-gray-500 mb-3 dark:text-gray-400">Deleting a site will remove all installed application code and untracked files from within the {{ site.path }} directory.</p>
        <p v-if="site.deletion_status" class="mb-3 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-sm text-amber-800 dark:border-amber-900 dark:bg-amber-950/30 dark:text-amber-300">
          {{ site.deletion_error || 'A previous deletion attempt was interrupted. Retry deletion to continue.' }}
          <span v-if="site.deletion_stage" class="mt-1 block text-xs">Current stage: {{ String(site.deletion_stage).replaceAll('_', ' ') }}</span>
        </p>
        <AppButton variant="danger" @click="openDeleteModal">{{ site.deletion_status ? 'Retry deletion' : 'Delete site' }}</AppButton>
      </div>
    </div>

    <BaseModal v-model="showDeleteModal" title="Delete Site" max-width="max-w-md" :loading="deleting" :prevent-dismiss="deleting">
      <div class="space-y-4">
        <p class="text-sm text-gray-600 dark:text-gray-400">
          This action <strong>cannot</strong> be undone. This will permanently delete the site <strong>{{ site.domain }}</strong>, its configuration, and all associated files.
        </p>
        <p v-if="attachedDatabasesLoading" class="text-sm text-gray-500 dark:text-gray-400">Loading attached databases...</p>
        <p v-else-if="attachedDatabasesError" class="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-sm text-amber-800 dark:border-amber-900 dark:bg-amber-950/30 dark:text-amber-300">
          {{ attachedDatabasesError }}
        </p>
        <label v-else-if="attachedDatabases.length > 0" class="flex cursor-pointer items-start gap-3 rounded-lg border border-red-200 bg-red-50/60 p-3 dark:border-red-900/60 dark:bg-red-950/20">
          <input v-model="deleteAttachedDatabases" type="checkbox" :disabled="deleting || deletionIntentLocked" class="mt-0.5 h-4 w-4 rounded border-gray-300 text-red-600 focus:ring-red-500 disabled:cursor-not-allowed disabled:opacity-60">
          <span class="min-w-0">
            <span class="block text-sm font-semibold text-red-700 dark:text-red-300">
              {{ deletionIntentLocked
                ? deleteAttachedDatabases
                  ? `The ${attachedDatabases.length === 1 ? 'attached database' : 'attached databases'} will be permanently deleted`
                  : `The ${attachedDatabases.length === 1 ? 'attached database' : 'attached databases'} will be preserved`
                : `Permanently delete ${attachedDatabases.length === 1 ? 'the attached database' : `${attachedDatabases.length} attached databases`}`
              }}
            </span>
            <span class="mt-1 block break-words font-mono text-xs text-gray-700 dark:text-gray-300">{{ attachedDatabases.map((db: any) => db.name).join(', ') }}</span>
            <span class="mt-1 block text-xs text-gray-600 dark:text-gray-400">Unused dedicated database accounts may also be removed. Shared, administrative, and externally managed MySQL accounts are kept.</span>
            <span v-if="deletionIntentLocked" class="mt-1 block text-xs font-medium text-amber-700 dark:text-amber-300">This choice was locked when deletion started.</span>
          </span>
        </label>
        <p v-else class="text-sm text-gray-500 dark:text-gray-400">This site has no attached databases.</p>
        <div>
          <div class="mb-1.5 wrap-anywhere text-sm font-bold text-gray-700 dark:text-gray-300">
            <label for="delete-site-domain">Type or paste {{ site.domain }}</label>
            <button
              type="button"
              class="ms-1 inline-flex size-6 items-center justify-center rounded align-middle text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-700 focus-visible:outline-2 focus-visible:outline-blue-500 disabled:opacity-50 dark:text-gray-400 dark:hover:bg-gray-800 dark:hover:text-gray-200"
              title="Copy site domain"
              aria-label="Copy site domain"
              :disabled="deleting"
              @click="copySiteDomain"
            >
              <CheckIcon v-if="copyFeedback === 'copied'" class="size-4 text-green-500" aria-hidden="true" />
              <Square2StackIcon v-else class="size-4" aria-hidden="true" />
            </button>
            <span role="status" class="ms-1 text-xs font-semibold">
              <span v-if="copyFeedback === 'copied'" class="text-green-600 dark:text-green-400">Copied!</span>
              <span v-else-if="copyFeedback === 'failed'" class="text-red-600 dark:text-red-400">Couldn’t copy. Select the domain and copy it manually.</span>
            </span>
          </div>
          <input id="delete-site-domain" ref="deleteDomainInput" v-model="typedDomain" type="text" class="w-full border border-gray-200 dark:border-gray-600 dark:bg-gray-800 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow font-mono text-sm" :placeholder="site.domain" autocomplete="off" />
        </div>
      </div>
      <template #footer>
        <AppButton variant="secondary" :disabled="deleting" @click="showDeleteModal = false">Cancel</AppButton>
        <AppButton variant="danger" :loading="deleting" :disabled="typedDomain !== site.domain || attachedDatabasesLoading" @click="performDelete">
          {{ deletionIntentLocked ? 'Retry site deletion' : deleteAttachedDatabases ? attachedDatabases.length === 1 ? 'Delete site and database' : 'Delete site and databases' : 'Delete site' }}
        </AppButton>
      </template>
    </BaseModal>
  </div>
</template>

<script setup lang="ts">
import { CheckIcon, Square2StackIcon } from '@heroicons/vue/24/outline';
import AppTypeIcon from '../../components/AppTypeIcon.vue';
import { apiErrorMessage } from '../../utils/apiError';
import { ref, onMounted, onActivated, onUnmounted, watch, computed, nextTick } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { useToast } from '../../composables/useToast';
import { useConfirm } from '../../composables/useConfirm';
import { savedGitOptions, siteGitOptions } from '../../utils/githubConnection';
import { apiClient } from '../../api/client';
import { useSiteStore } from '../../stores/site';
import AppButton from '../../components/AppButton.vue';
import BaseModal from '../../components/BaseModal.vue';
import SearchSelect from '../../components/SearchSelect.vue';
import ErrorAlert from '../../components/ErrorAlert.vue';
import NoticeBanner from '../../components/NoticeBanner.vue';
import SiteGoCompilerSettings from '../../components/SiteGoCompilerSettings.vue';
import SiteRustCompilerSettings from '../../components/SiteRustCompilerSettings.vue';

const route = useRoute();
const router = useRouter();
const normalizeSiteId = (value: unknown) => (
  typeof value === 'string' && /^[1-9]\d*$/.test(value) ? value : null
);
let siteId = normalizeSiteId(route.params.id) || '';
let siteRequestVersion = 0;
const { addToast, showToast, updateToast } = useToast();
const { confirm } = useConfirm();
const siteStore = useSiteStore();

const site = ref<any>(null);
const form = ref({
  app_type: '',
  php_version: '',
  web_root: '',
  repository: '',
  branch: '',
  app_port: 3000 as number | null,
  node_preset: 'generic',
  node_mode: 'server',
  package_manager: 'npm',
  build_command: '',
  start_command: '',
  static_output_dir: '',
  python_preset: 'generic',
  python_entrypoint: '',
  app_directory: '.',
});
const phpVersions = ref<string[]>([]);
const repos = ref<any[]>([]);
const branches = ref<any[]>([]);
const gitOptionsError = ref('');
const saving = ref(false);
const loadingSite = ref(false);

const showDeleteModal = ref(false);
const typedDomain = ref('');
const deleteDomainInput = ref<HTMLInputElement | null>(null);
const deleting = ref(false);
const attachedDatabases = ref<any[]>([]);
const attachedDatabasesLoading = ref(false);
const attachedDatabasesError = ref('');
const deleteAttachedDatabases = ref(false);
const deletionIntentLocked = computed(() => !!site.value?.deletion_status);
const isZeroDowntime = computed(() => site.value?.deployment_strategy === 'zero-downtime');
const activeRootPath = computed(() => {
  const sitePath = String(site.value?.path || '').replace(/\/+$/, '');
  return isZeroDowntime.value ? `${sitePath}/current` : sitePath;
});
const appTypeLabel = computed(() => ({
  laravel: 'Laravel (PHP)',
  'laravel-go': 'Laravel (Go)',
  'laravel-rust': 'Laravel (Rust)',
  php: 'PHP',
  html: 'HTML',
  node: 'Node.js',
  python: 'Python',
  wordpress: 'WordPress',
} as Record<string, string>)[form.value.app_type] || form.value.app_type || 'Unknown');

const repoOptions = computed(() => {
  const opts: { label: string; value: string }[] = [
    { label: 'Select a repository', value: '' },
  ];
  for (const r of repos.value) {
    opts.push({ label: r.full_name, value: r.full_name });
  }
  return savedGitOptions(opts, form.value.repository);
});

const branchOptions = computed(() => {
  return savedGitOptions(branches.value.map((b: any) => ({ label: b.name, value: b.name })), form.value.branch);
});

const defaultBuildCommand = (pm: string) => {
  if (pm === 'pnpm') return 'pnpm build';
  if (pm === 'yarn') return 'yarn build';
  if (pm === 'bun') return 'bun run build';
  if (pm === 'none') return '';
  return 'npm run build';
};

const defaultStartCommand = (preset: string, pm: string) => {
  if (preset === 'nuxt') return '/usr/bin/env PORT=$FLUXO_APP_PORT HOST=127.0.0.1 node .output/server/index.mjs';
  if (preset === 'next') {
    if (pm === 'none') return '/usr/bin/env PORT=$FLUXO_APP_PORT HOST=127.0.0.1 node node_modules/next/dist/bin/next start -p $FLUXO_APP_PORT -H 127.0.0.1';
    if (pm === 'pnpm') return '/usr/bin/env PORT=$FLUXO_APP_PORT HOST=127.0.0.1 pnpm start -- -p $FLUXO_APP_PORT -H 127.0.0.1';
    if (pm === 'yarn') return '/usr/bin/env PORT=$FLUXO_APP_PORT HOST=127.0.0.1 yarn start -p $FLUXO_APP_PORT -H 127.0.0.1';
    if (pm === 'bun') return '/usr/bin/env PORT=$FLUXO_APP_PORT HOST=127.0.0.1 bun run start -p $FLUXO_APP_PORT -H 127.0.0.1';
    return '/usr/bin/env PORT=$FLUXO_APP_PORT HOST=127.0.0.1 npm run start -- -p $FLUXO_APP_PORT -H 127.0.0.1';
  }
  if (pm === 'none') return '/usr/bin/env PORT=$FLUXO_APP_PORT HOST=127.0.0.1 node server.js';
  if (pm === 'pnpm') return '/usr/bin/env PORT=$FLUXO_APP_PORT HOST=127.0.0.1 pnpm start';
  if (pm === 'yarn') return '/usr/bin/env PORT=$FLUXO_APP_PORT HOST=127.0.0.1 yarn start';
  if (pm === 'bun') return '/usr/bin/env PORT=$FLUXO_APP_PORT HOST=127.0.0.1 bun run start';
  return '/usr/bin/env PORT=$FLUXO_APP_PORT HOST=127.0.0.1 npm run start';
};

const defaultStaticOutputDir = (preset: string) => {
  if (preset === 'nuxt') return '.output/public';
  if (preset === 'generic') return 'dist';
  return 'out';
};

const applyNodeDefaults = () => {
  form.value.build_command = defaultBuildCommand(form.value.package_manager);
  form.value.start_command = defaultStartCommand(form.value.node_preset, form.value.package_manager);
  form.value.static_output_dir = defaultStaticOutputDir(form.value.node_preset);
};

const defaultPythonEntrypoint = (preset: string) => {
  if (preset === 'django') return 'config.wsgi:application';
  if (preset === 'flask') return 'app:app';
  if (preset === 'fastapi') return 'main:app';
  return '';
};

const defaultPythonStartCommand = (preset: string, entrypoint: string) => {
  const target = entrypoint || defaultPythonEntrypoint(preset);
  if (!target) return '';
  if (preset === 'fastapi') return `.venv/bin/uvicorn ${target} --host 127.0.0.1 --port $FLUXO_APP_PORT`;
  return `.venv/bin/gunicorn ${target} --bind 127.0.0.1:$FLUXO_APP_PORT`;
};

const defaultPythonBuildCommand = (preset: string) => preset === 'django'
  ? 'if [ -f manage.py ]; then .venv/bin/python manage.py collectstatic --noinput; fi'
  : '';

const applyPythonPresetDefaults = () => {
  form.value.python_entrypoint = defaultPythonEntrypoint(form.value.python_preset);
  form.value.build_command = defaultPythonBuildCommand(form.value.python_preset);
  form.value.start_command = defaultPythonStartCommand(form.value.python_preset, form.value.python_entrypoint);
};

const fetchPHPVersions = async () => {
  try {
    phpVersions.value = await apiClient.getPhpVersions() || [];
  } catch (e) {}
};

const loadGitOptions = async (refresh = false) => {
  const requestedSite = site.value;
  const repository = form.value.repository;
  const result = await siteGitOptions(apiClient, requestedSite?.github_account_id, repository, refresh);
  if (site.value !== requestedSite) return false;
  repos.value = result.repos;
  if (form.value.repository === repository) {
    branches.value = result.branches;
    gitOptionsError.value = result.errors.join('\n');
  }
  return result.errors.length === 0;
};

const fetchBranches = async (repo: string) => {
  const requestedSite = site.value;
  branches.value = [];
  if (!repo || !requestedSite?.github_account_id) return;
  try {
    const options = await apiClient.getGithubBranches(repo, requestedSite.github_account_id);
    if (site.value === requestedSite && form.value.repository === repo) branches.value = options || [];
  } catch (e) {
    if (site.value === requestedSite && form.value.repository === repo) gitOptionsError.value = apiErrorMessage(e, 'GitHub branches could not be loaded.');
  }
};

const onRepoChange = (value: string) => {
  if (value) fetchBranches(value);
  else branches.value = [];
};

async function refreshRustSelection() {
  const id = siteId;
  const next = await apiClient.getSite(id, true);
  if (id === siteId && site.value?.id === next.id) site.value = { ...site.value, rust_version: next.rust_version };
}

const fetchSite = async () => {
  if (!siteId) return;
  const request = ++siteRequestVersion;
  const requestedSiteId = siteId;
  try {
    loadingSite.value = true;
    const nextSite = await apiClient.getSite(requestedSiteId);
    if (request !== siteRequestVersion || requestedSiteId !== siteId) return;
    site.value = nextSite;
    if (nextSite) {
      siteStore.setActiveSite(nextSite);
      form.value = {
        app_type: nextSite.app_type || 'php',
        php_version: nextSite.php_version || '8.4',
        web_root: nextSite.web_root || '/public',
        repository: nextSite.repository || '',
        branch: nextSite.app_type === 'wordpress' ? '' : (nextSite.branch || 'main'),
        app_port: nextSite.app_port || (nextSite.app_type === 'python' ? 8000 : 3000),
        node_preset: nextSite.node_preset || 'generic',
        node_mode: nextSite.node_mode || 'server',
        package_manager: nextSite.package_manager || (nextSite.app_type === 'python' ? 'pip' : 'npm'),
        build_command: nextSite.app_type === 'python'
          ? (nextSite.build_command ?? defaultPythonBuildCommand(nextSite.python_preset || 'generic'))
          : (nextSite.build_command || defaultBuildCommand(nextSite.package_manager || 'npm')),
        start_command: nextSite.start_command || (nextSite.app_type === 'python' ? defaultPythonStartCommand(nextSite.python_preset || 'generic', nextSite.python_entrypoint || '') : defaultStartCommand(nextSite.node_preset || 'generic', nextSite.package_manager || 'npm')),
        static_output_dir: nextSite.static_output_dir || defaultStaticOutputDir(nextSite.node_preset || 'generic'),
        python_preset: nextSite.python_preset || 'generic',
        python_entrypoint: nextSite.python_entrypoint || defaultPythonEntrypoint(nextSite.python_preset || 'generic'),
        app_directory: nextSite.app_directory || '.',
      };
      repos.value = [];
      branches.value = [];
      gitOptionsError.value = '';
      void loadGitOptions().catch((error: unknown) => {
        if (site.value === nextSite) gitOptionsError.value = apiErrorMessage(error, 'GitHub options could not be loaded.');
      });
      // Let preset/entrypoint watchers observe loadingSite=true so fetching a
      // site never replaces commands the user previously customized.
      await nextTick();
    }
  } catch (e) {
  } finally {
    if (request === siteRequestVersion) loadingSite.value = false;
  }
};

const refreshingGit = ref(false);
const refreshGit = async () => {
  if (refreshingGit.value || saving.value || loadingSite.value) return;
  refreshingGit.value = true;
  const requestedSiteId = siteId;
  try {
    const nextSite = await apiClient.getSite(requestedSiteId, true);
    if (requestedSiteId !== siteId) return;
    site.value = nextSite;
    if (!nextSite?.github_account_id) {
      repos.value = []; branches.value = []; gitOptionsError.value = '';
      addToast('This site needs its GitHub account link restored.', 'error');
      return;
    }
    const loaded = await loadGitOptions(true);
    if (requestedSiteId !== siteId) return;
    addToast(loaded ? 'GitHub data refreshed' : 'GitHub options could not be fully refreshed', loaded ? 'success' : 'error');
  } catch (error: any) {
    addToast(apiErrorMessage(error, 'Failed to refresh GitHub data'), 'error');
  } finally {
    refreshingGit.value = false;
  }
};

const saveSettings = async () => {
  const repoChanged = form.value.repository !== (site.value?.repository || '');
  const originalBranch = site.value?.app_type === 'wordpress' ? '' : (site.value?.branch || 'main');
  const branchChanged = form.value.branch !== originalBranch;

  if (repoChanged || branchChanged) {
    const confirmed = await confirm({
      title: 'Update Repository',
      message: `Changing the ${repoChanged && branchChanged ? 'repository and branch' : repoChanged ? 'repository' : 'branch'} ${['laravel-go', 'laravel-rust'].includes(form.value.app_type) ? 'will take effect on the next deployment' : 'will trigger a git sync on the server'}. Continue?`,
      confirmText: 'Update',
      cancelText: 'Cancel',
      variant: 'danger',
    });
    if (!confirmed) return;
  }

  saving.value = true;
  const toastId = showToast({
    title: 'Saving site settings',
    description: repoChanged || branchChanged ? 'Updating the repository configuration.' : 'This may take a moment.',
    type: 'loading',
  });
  try {
    const appType = form.value.app_type;
    const payload: any = { ...form.value };
    delete payload.app_type;
    if (!repoChanged) delete payload.repository;
    if (!branchChanged) delete payload.branch;
    if (!['laravel', 'php', 'wordpress'].includes(appType)) delete payload.php_version;
    if (appType === 'laravel-go' || appType === 'laravel-rust') delete payload.web_root;
    if (appType === 'wordpress') {
      delete payload.repository;
      delete payload.branch;
    }
    if (appType === 'node') {
      delete payload.python_preset;
      delete payload.python_entrypoint;
      delete payload.app_directory;
      if (payload.node_mode === 'static') {
        payload.app_port = 0;
      }
    } else if (appType === 'python') {
      if (!payload.start_command.trim()) throw new Error('A Python start command is required.');
      delete payload.node_preset;
      delete payload.node_mode;
      delete payload.static_output_dir;
      delete payload.web_root;
    } else {
      const octanePort = appType === 'laravel' || appType === 'php'
        ? Number(site.value?.app_port || 0)
        : 0;
      if (octanePort > 0) {
        payload.app_port = octanePort;
      } else {
        delete payload.app_port;
      }
      delete payload.node_preset;
      delete payload.node_mode;
      delete payload.package_manager;
      delete payload.build_command;
      delete payload.start_command;
      delete payload.static_output_dir;
      delete payload.python_preset;
      delete payload.python_entrypoint;
      delete payload.app_directory;
    }
    await apiClient.updateSite(siteId, payload);
    updateToast(toastId, {
      title: 'Site settings saved',
      description: repoChanged || branchChanged ? 'The repository configuration was updated.' : null,
      type: 'success',
    });
    await fetchSite();
  } catch (e: any) {
    updateToast(toastId, {
      title: 'Site settings could not be saved',
      description: apiErrorMessage(e, 'Please try again.'),
      type: 'error',
    });
  } finally {
    saving.value = false;
  }
};

const loadAttachedDatabases = async () => {
  deleteAttachedDatabases.value = deletionIntentLocked.value
    ? !!site.value?.deletion_delete_databases
    : false;
  attachedDatabasesError.value = '';
  attachedDatabasesLoading.value = true;
  try {
    const databases = await apiClient.get(`/api/v1/sites/${siteId}/databases`, { bypassCache: true });
    attachedDatabases.value = Array.isArray(databases) ? databases : [];
  } catch (e: any) {
    attachedDatabases.value = [];
    attachedDatabasesError.value = apiErrorMessage(e, 'Attached databases could not be loaded.');
  } finally {
    attachedDatabasesLoading.value = false;
  }
};

const openDeleteModal = async () => {
  typedDomain.value = '';
  deleteAttachedDatabases.value = deletionIntentLocked.value
    ? !!site.value?.deletion_delete_databases
    : false;
  attachedDatabases.value = [];
  showDeleteModal.value = true;
  await loadAttachedDatabases();
};

const copyFeedback = ref<'' | 'copied' | 'failed'>('');
let copyTimer: ReturnType<typeof setTimeout> | undefined;
let copyAttempt = 0;
function resetCopyFeedback() {
  copyAttempt++;
  clearTimeout(copyTimer);
  copyFeedback.value = '';
}
watch([showDeleteModal, () => site.value?.domain], resetCopyFeedback);
onUnmounted(resetCopyFeedback);

const copySiteDomain = async () => {
  const attempt = ++copyAttempt;
  clearTimeout(copyTimer);
  try {
    await navigator.clipboard.writeText(site.value.domain);
    if (attempt !== copyAttempt) return;
    copyFeedback.value = 'copied';
    copyTimer = setTimeout(resetCopyFeedback, 2000);
    deleteDomainInput.value?.focus();
  } catch {
    if (attempt === copyAttempt) copyFeedback.value = 'failed';
  }
};

const performDelete = async () => {
  if (typedDomain.value !== site.value.domain) return;
  deleting.value = true;
  try {
    const databaseIds = !deletionIntentLocked.value && deleteAttachedDatabases.value
      ? attachedDatabases.value.map((database: any) => Number(database.id)).filter((id: number) => id > 0)
      : [];
    await apiClient.deleteSite(
      Number(siteId),
      deletionIntentLocked.value ? false : deleteAttachedDatabases.value,
      databaseIds,
    );
    siteStore.clearActiveSite();
    addToast('Site deleted', 'success');
    router.push('/sites');
  } catch (e: any) {
    addToast(apiErrorMessage(e, 'Failed to delete'), 'error');
    await fetchSite();
    await loadAttachedDatabases();
  } finally {
    deleting.value = false;
  }
};

onMounted(() => {
  fetchSite();
  fetchPHPVersions();
});

onActivated(() => {
  fetchSite();
  fetchPHPVersions();
});

watch(() => route.params.id, (newId) => {
  const nextId = normalizeSiteId(newId);
  if (!nextId || nextId === siteId) return;
  siteRequestVersion++;
  siteId = nextId;
  site.value = null;
  repos.value = [];
  branches.value = [];
  fetchSite();
  fetchPHPVersions();
});

watch(() => [form.value.node_preset, form.value.package_manager], () => {
  if (loadingSite.value || form.value.app_type !== 'node') return;
  applyNodeDefaults();
});

watch(() => form.value.node_mode, (mode) => {
  if (loadingSite.value) return;
  if (mode === 'server') {
    form.value.app_port = form.value.app_port || 3000;
  }
});

watch(() => form.value.python_preset, () => {
  if (loadingSite.value || form.value.app_type !== 'python') return;
  applyPythonPresetDefaults();
});

watch(() => form.value.python_entrypoint, (entrypoint) => {
  if (loadingSite.value || form.value.app_type !== 'python') return;
  form.value.start_command = defaultPythonStartCommand(form.value.python_preset, entrypoint);
});
</script>
