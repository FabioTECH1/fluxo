<template>
  <div :class="$route.path === '/login' ? 'min-h-dvh' : 'min-h-screen'" class="bg-gray-50 dark:bg-gray-950 flex flex-col text-gray-900 dark:text-gray-100 font-sans">
    <ToastContainer />
    <ConfirmModal />

    <!-- One-time Setup Credentials Modal -->
    <BaseModal
      v-model="showCredentialsModal"
      title="Administrative Credentials"
      :prevent-dismiss="true"
      :show-close="false"
      maxWidth="max-w-lg"
    >
      <div class="space-y-4">
        <p class="text-sm text-gray-600 dark:text-gray-400">
          Download and securely store the administrative credentials for your server below.
          <strong class="text-red-600 dark:text-red-400 block mt-1">After you acknowledge this message, these credentials cannot be shown through Fluxo again.</strong>
        </p>

        <a
          href="#"
          class="inline-flex items-center gap-2 rounded-lg border border-blue-200 bg-blue-50 px-3 py-2 text-sm font-semibold text-blue-700 hover:bg-blue-100 dark:border-blue-800 dark:bg-blue-950/40 dark:text-blue-300 dark:hover:bg-blue-900/50"
          @click.prevent="downloadCredentials"
        >
          <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4" /></svg>
          {{ credentialsDownloaded ? 'Download credentials again (.txt)' : 'Download credentials (.txt)' }}
        </a>
        <p v-if="credentialsDownloaded" class="text-xs font-medium text-green-700 dark:text-green-400">
          Credentials file downloaded. Keep it somewhere secure.
        </p>

        <div class="space-y-3">
          <div v-if="credentials.sudoPassword">
            <label class="block text-gray-700 dark:text-gray-300 text-xs font-bold mb-1">System User 'fluxo' Sudo Password</label>
            <div class="relative">
              <input type="text" readonly :value="credentials.sudoPassword || ''" class="w-full border border-gray-200 dark:border-gray-600 bg-gray-50 dark:bg-gray-800 rounded-lg px-3 py-2 pr-10 text-sm font-mono text-gray-900 dark:text-gray-100 cursor-text">
              <button type="button" @click="copyText(credentials.sudoPassword || '')" class="absolute inset-y-0 right-0 pr-3 flex items-center text-gray-400 dark:text-gray-500 hover:text-blue-600 dark:hover:text-blue-400" title="Copy">
                <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M8 16H6a2 2 0 01-2-2V6a2 2 0 012-2h8a2 2 0 012 2v2m-6 12h8a2 2 0 002-2v-8a2 2 0 00-2-2h-8a2 2 0 00-2 2v8a2 2 0 002 2z" /></svg>
              </button>
            </div>
          </div>

          <div v-if="credentials.mysqlPassword">
            <label class="block text-gray-700 dark:text-gray-300 text-xs font-bold mb-1">MySQL Superuser 'fluxo' Password</label>
            <div class="relative">
              <input type="text" readonly :value="credentials.mysqlPassword" class="w-full border border-gray-200 dark:border-gray-600 bg-gray-50 dark:bg-gray-800 rounded-lg px-3 py-2 pr-10 text-sm font-mono text-gray-900 dark:text-gray-100 cursor-text">
              <button type="button" @click="copyText(credentials.mysqlPassword || '')" class="absolute inset-y-0 right-0 pr-3 flex items-center text-gray-400 dark:text-gray-500 hover:text-blue-600 dark:hover:text-blue-400" title="Copy">
                <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M8 16H6a2 2 0 01-2-2V6a2 2 0 012-2h8a2 2 0 012 2v2m-6 12h8a2 2 0 002-2v-8a2 2 0 00-2-2h-8a2 2 0 00-2 2v8a2 2 0 002 2z" /></svg>
              </button>
            </div>
          </div>

          <div v-if="credentials.postgresPassword">
            <label class="block text-gray-700 dark:text-gray-300 text-xs font-bold mb-1">PostgreSQL Superuser 'fluxo' Password</label>
            <div class="relative">
              <input type="text" readonly :value="credentials.postgresPassword" class="w-full border border-gray-200 dark:border-gray-600 bg-gray-50 dark:bg-gray-800 rounded-lg px-3 py-2 pr-10 text-sm font-mono text-gray-900 dark:text-gray-100 cursor-text">
              <button type="button" @click="copyText(credentials.postgresPassword || '')" class="absolute inset-y-0 right-0 pr-3 flex items-center text-gray-400 dark:text-gray-500 hover:text-blue-600 dark:hover:text-blue-400" title="Copy">
                <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M8 16H6a2 2 0 01-2-2V6a2 2 0 012-2h8a2 2 0 012 2v2m-6 12h8a2 2 0 002-2v-8a2 2 0 00-2-2h-8a2 2 0 00-2 2v8a2 2 0 002 2z" /></svg>
              </button>
            </div>
          </div>
        </div>

        <div class="mt-4 pt-4 border-t border-gray-100 dark:border-gray-800">
          <label class="flex items-start gap-3 cursor-pointer">
            <input type="checkbox" v-model="credentialsCopiedCheckbox" :disabled="!credentialsDownloaded" class="mt-0.5 h-4 w-4 shrink-0 rounded border-gray-300 text-blue-600 focus:ring-blue-500 disabled:cursor-not-allowed disabled:opacity-50">
            <span class="text-xs leading-5 text-gray-600 dark:text-gray-400">
              I have downloaded or copied and securely stored these credentials
            </span>
          </label>
        </div>
      </div>

      <template #footer>
        <AppButton
          variant="primary"
          :disabled="!credentialsDownloaded || !credentialsCopiedCheckbox"
          :loading="submittingCredentialsMark"
          @click="dismissCredentialsModal"
        >
          Acknowledge & Close
        </AppButton>
      </template>
    </BaseModal>

    <!-- Top Navigation Header -->
    <header data-app-header v-if="$route.path !== '/login'" class="bg-white dark:bg-gray-900 border-b border-gray-200 dark:border-gray-800 sticky top-0 z-40">
      <div class="mx-auto flex h-16 items-center justify-between px-6 md:px-4">
        <router-link to="/overview" class="flex shrink-0 items-center space-x-2 md:w-36 md:mr-2">
          <img src="/logo.png" alt="" class="h-8 w-8 object-cover" />
          <span class="font-bold tracking-tight text-lg">fluxo</span>
        </router-link>

        <div id="desktop-site-toolbar" ref="siteToolbarTarget" v-show="desktopSiteToolbar" class="hidden min-w-0 flex-1 pr-3 md:block"></div>

        <!-- Desktop Action Controls -->
        <div class="hidden shrink-0 items-center gap-3 md:flex">
          <!-- Installed Fluxo version -->
          <router-link to="/settings/system#fluxo-updates" title="Fluxo updates" @click="goToUpdates"
            v-if="fluxoVersion"
            class="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-semibold bg-blue-50 dark:bg-blue-900/30 text-blue-700 dark:text-blue-300 border border-blue-100 dark:border-blue-900/50">
            v{{ fluxoVersion }}
          </router-link>
        </div>

        <!-- Mobile Controls -->
        <div class="flex md:hidden shrink-0 items-center space-x-2">
          <router-link to="/settings/system#fluxo-updates" title="Fluxo updates" @click="goToUpdates" v-if="fluxoVersion" class="inline-flex items-center whitespace-nowrap px-2 py-0.5 rounded-full text-xs font-semibold bg-blue-50 dark:bg-blue-900/30 text-blue-700 dark:text-blue-300">
            v{{ fluxoVersion }}
          </router-link>
          
          <!-- Hamburger Button -->
          <button @click="mobileMenuOpen = !mobileMenuOpen" class="p-2 rounded-lg hover:bg-gray-100 dark:hover:bg-gray-800 text-gray-500 dark:text-gray-400 hover:text-gray-900 dark:hover:text-gray-200 focus:outline-none" aria-controls="mobile-panel-navigation" :aria-expanded="mobileMenuOpen" :aria-label="mobileMenuOpen ? 'Close menu' : 'Open menu'">
            <svg class="w-6 h-6" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
              <path v-if="!mobileMenuOpen" stroke-linecap="round" stroke-linejoin="round" d="M4 6h16M4 12h16M4 18h16" />
              <path v-else stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
            </svg>
          </button>
        </div>
      </div>

      <!-- Mobile Navigation Drawer -->
      <div v-show="mobileMenuOpen" class="md:hidden border-t border-gray-200 dark:border-gray-800 bg-white dark:bg-gray-900 px-6 py-4 space-y-4 shadow-inner">
        <nav id="mobile-panel-navigation" class="flex flex-col space-y-2" aria-label="Main navigation">
          <router-link v-for="item in panelNavigation" :key="item.to" :to="item.to" @click="mobileMenuOpen = false"
            class="block px-3 py-2 rounded-md text-base font-medium transition-colors"
            :aria-current="navigationItemActive(route.path, item) ? 'page' : undefined"
            :class="navigationItemActive(route.path, item) ? 'bg-blue-50 dark:bg-blue-900/30 text-blue-600 dark:text-blue-400 font-semibold' : 'text-gray-600 dark:text-gray-300 hover:bg-gray-50 dark:hover:bg-gray-800'">
            {{ item.label }}
          </router-link>
        </nav>

        <div class="pt-4 border-t border-gray-100 dark:border-gray-800 flex items-center justify-between">
          <!-- Quick Theme Toggle for Mobile (cycles through) -->
          <button @click="cycleTheme" class="text-base leading-none p-2 rounded-lg hover:bg-gray-100 dark:hover:bg-gray-800 transition-colors focus:outline-none" aria-label="Toggle theme">
            <span v-if="theme === 'light'">&#9728;</span>
            <span v-else-if="theme === 'dark'">&#9789;</span>
            <span v-else>&#9783;</span>
          </button>
          <button @click="handleLogout(); mobileMenuOpen = false"
            class="text-sm font-semibold text-red-600 dark:text-red-400 hover:text-red-700 focus:outline-none">
            Logout
          </button>
        </div>
      </div>
    </header>

    <div class="flex min-w-0 flex-1">
      <PanelSidebar v-if="route.path !== '/login'" @logout="handleLogout" />
      <div class="flex min-w-0 flex-1 flex-col">
        <main class="min-w-0 flex-1 bg-gray-50 dark:bg-gray-950">
          <div class="contents" :class="{ 'xl:[&_.max-w-6xl]:max-w-7xl': activeSiteId !== null }">
            <ServerSystemNotice v-if="$route.path !== '/login' && authStore.isAuthenticated" />
            <UpdateAvailableBanner :settings-target="route.path === '/settings/system' ? updateTarget : null" v-if="$route.path !== '/login' && authStore.isAuthenticated" />
            <PHPUpdateNotice v-if="$route.path !== '/login' && authStore.isAuthenticated" />
            <NginxUpdateNotice v-if="$route.path !== '/login' && authStore.isAuthenticated" />
            <NodeUpdateNotice v-if="$route.path !== '/login' && authStore.isAuthenticated" />
            <GoUpdateNotice v-if="$route.path !== '/login' && authStore.isAuthenticated" />
          </div>

          <router-view v-slot="{ Component }">
            <keep-alive :key="pageCacheVersion" :max="10">
              <component :is="Component" />
            </keep-alive>
          </router-view>
        </main>

        <!-- Footer -->
        <footer v-if="$route.path !== '/login'" class="bg-gray-50 dark:bg-gray-950 py-6 border-t border-gray-200 dark:border-gray-800/60 mt-auto">
          <div class="max-w-6xl mx-auto px-6 flex flex-col sm:flex-row items-center justify-end text-sm text-gray-500 dark:text-gray-400">
            <nav class="flex flex-wrap items-center justify-center sm:justify-end gap-x-3 gap-y-2">
              <a href="https://fluxo.fabiotech.dev" target="_blank" class="hover:text-gray-900 dark:hover:text-gray-200 transition-colors">Website</a>
              <span class="text-gray-300 dark:text-gray-700">|</span>
              <a href="https://fluxo.fabiotech.dev/blog" target="_blank" rel="noopener noreferrer" class="hover:text-gray-900 dark:hover:text-gray-200 transition-colors">Blog</a>
              <span class="text-gray-300 dark:text-gray-700">|</span>
              <a href="https://fluxo.fabiotech.dev/docs/" target="_blank" rel="noopener noreferrer" class="hover:text-gray-900 dark:hover:text-gray-200 transition-colors">Docs</a>
              <span class="text-gray-300 dark:text-gray-700">|</span>
              <a href="https://github.com/FabioTECH1/fluxo/issues" target="_blank" class="hover:text-gray-900 dark:hover:text-gray-200 transition-colors">Issues</a>
              <span class="text-gray-300 dark:text-gray-700">|</span>
              <a href="https://github.com/FabioTECH1/fluxo" target="_blank" rel="noopener noreferrer" class="hover:text-gray-900 dark:hover:text-gray-200 transition-colors">Source</a>
              <span class="text-gray-300 dark:text-gray-700">|</span>
              <a href="https://github.com/FabioTECH1/fluxo/blob/main/LICENSE" target="_blank" rel="noopener noreferrer" class="hover:text-gray-900 dark:hover:text-gray-200 transition-colors">Open Source · AGPLv3</a>
              <span class="text-gray-300 dark:text-gray-700">|</span>
              <span>&copy; {{ new Date().getFullYear() }} Fluxo</span>
            </nav>
          </div>
        </footer>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { apiErrorMessage } from './utils/apiError';
import { computed, onMounted, onUnmounted, provide, ref, watch } from 'vue';
import { useRoute } from 'vue-router';
import ToastContainer from './components/ToastContainer.vue';
import ConfirmModal from './components/ConfirmModal.vue';
import BaseModal from './components/BaseModal.vue';
import AppButton from './components/AppButton.vue';
import PanelSidebar from './components/PanelSidebar.vue';
import { navigationItemActive, panelNavigation } from './utils/panelNavigation';
import UpdateAvailableBanner from './components/UpdateAvailableBanner.vue';
import ServerSystemNotice from './components/ServerSystemNotice.vue';
import PHPUpdateNotice from './components/PHPUpdateNotice.vue';
import NodeUpdateNotice from './components/NodeUpdateNotice.vue';
import GoUpdateNotice from './components/GoUpdateNotice.vue';
import { useRustCompilerNotifications } from './composables/useRustCompilerNotifications';
import NginxUpdateNotice from './components/NginxUpdateNotice.vue';
import { apiClient } from './api/client';
import { useTheme } from './composables/useTheme';
import { useToast } from './composables/useToast';
import { useConfirm } from './composables/useConfirm';
import { useAuthStore } from './stores/auth';
import { useDeploymentsStore } from './stores/deployments';
import { useSiteStore } from './stores/site';

const route = useRoute();
const updateTarget = ref<HTMLElement | null>(null);
provide('fluxoUpdateTarget', updateTarget);
function goToUpdates() {
  mobileMenuOpen.value = false;
  if (route.path === '/settings/system') updateTarget.value?.scrollIntoView({ block: 'start' });
}
watch([updateTarget, () => route.fullPath], ([target]) => {
  if (target && route.path === '/settings/system' && route.hash === '#fluxo-updates') {
    target.scrollIntoView({ block: 'start' });
  }
}, { flush: 'post' });
const { theme } = useTheme();
const { addToast } = useToast();
const { confirm } = useConfirm();
const authStore = useAuthStore();
const rustCompilerNotifications = useRustCompilerNotifications();
watch(() => authStore.token, rustCompilerNotifications.setSession, { immediate: true });

const deploymentsStore = useDeploymentsStore();
const siteStore = useSiteStore();

const mobileMenuOpen = ref(false);
const desktopQuery = typeof window !== 'undefined' ? window.matchMedia('(min-width: 48rem)') : undefined;
const desktopViewport = ref(desktopQuery?.matches ?? false);
const activeSiteId = computed(() => route.path.match(/^\/sites\/(\d+)(?:\/|$)/)?.[1] ?? null);
const desktopSiteToolbar = computed(() => desktopViewport.value && activeSiteId.value !== null);
const siteToolbarTarget = ref<HTMLElement | null>(null);
provide('desktopSiteToolbarTarget', computed(() => desktopSiteToolbar.value ? siteToolbarTarget.value : null));

function updateDesktopViewport(event: MediaQueryListEvent) {
  desktopViewport.value = event.matches;
  if (event.matches) mobileMenuOpen.value = false;
}
const fluxoVersion = ref('');
const pageCacheVersion = ref(0);
let versionRequest: AbortController | undefined;
let versionRetry: number | undefined;

const showCredentialsModal = ref(false);
const credentials = ref<{ sudoPassword?: string; mysqlPassword?: string; postgresPassword?: string }>({});
const credentialsCopiedCheckbox = ref(false);
const credentialsDownloaded = ref(false);
const submittingCredentialsMark = ref(false);
const credentialsChecked = ref(false);
let credentialsCheckInFlight = false;
let credentialsRequestVersion = 0;

const cycleTheme = () => {
  if (theme.value === 'light') {
    theme.value = 'dark';
  } else if (theme.value === 'dark') {
    theme.value = 'system';
  } else {
    theme.value = 'light';
  }
};

const copyText = async (text: string) => {
  try {
    await navigator.clipboard.writeText(text);
    addToast('Copied to clipboard', 'success');
  } catch {
    addToast('Failed to copy', 'error');
  }
};

const downloadCredentials = async () => {
  try {
    const { contents, filename } = await apiClient.downloadBootstrapCredentials();
    if (typeof contents !== 'string' || contents.length === 0) {
      throw new Error('The credentials file was empty');
    }
    const url = URL.createObjectURL(new Blob([contents], { type: 'text/plain;charset=utf-8' }));
    const link = document.createElement('a');
    link.href = url;
    link.download = filename;
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
    credentialsDownloaded.value = true;
    addToast('Credentials file downloaded', 'success');
  } catch (err: any) {
    credentialsDownloaded.value = false;
    credentialsCopiedCheckbox.value = false;
    addToast(apiErrorMessage(err, 'Failed to download credentials'), 'error');
  }
};

const checkBootstrapCredentials = async (retriesRemaining = 0) => {
  if (credentialsChecked.value) {
    return;
  }
  if (!apiClient.isAuthenticated() || route.path === '/login') {
    return;
  }
  if (credentialsCheckInFlight) {
    if (retriesRemaining > 0) {
      window.setTimeout(() => void checkBootstrapCredentials(retriesRemaining - 1), 1000);
    }
    return;
  }
  credentialsCheckInFlight = true;
  const request = ++credentialsRequestVersion;
  const requestedToken = authStore.token;
  const requestIsCurrent = () => (
    request === credentialsRequestVersion
    && !!requestedToken
    && authStore.token === requestedToken
    && route.path !== '/login'
  );
  try {
    const status = await apiClient.getBootstrapCredentialsStatus();
    if (!requestIsCurrent()) return;
    if (!status?.available) {
      if (retriesRemaining > 0) {
        window.setTimeout(() => void checkBootstrapCredentials(retriesRemaining - 1), 1000);
        return;
      }
      credentialsChecked.value = true;
      return;
    }

    const data = await apiClient.getBootstrapCredentials(true);
    if (!requestIsCurrent()) return;
    if (data) {
      const creds: { sudoPassword?: string; mysqlPassword?: string; postgresPassword?: string } = {};
      if (data.fluxo_sudo_password) creds.sudoPassword = data.fluxo_sudo_password;
      if (data.fluxo_mysql_password) creds.mysqlPassword = data.fluxo_mysql_password;
      if (data.fluxo_postgres_password) creds.postgresPassword = data.fluxo_postgres_password;
      if (Object.keys(creds).length > 0) {
        credentials.value = creds;
        credentialsCopiedCheckbox.value = false;
        credentialsDownloaded.value = false;
        showCredentialsModal.value = true;
      }
    }
    credentialsChecked.value = true;
  } catch (err) {
    if (!requestIsCurrent()) return;
    // Runtime installs finish asynchronously. The engine binary can become
    // visible just before the backend records its one-time credential.
    if (retriesRemaining > 0) {
      window.setTimeout(() => void checkBootstrapCredentials(retriesRemaining - 1), 1000);
      return;
    }
    credentialsChecked.value = true;
  } finally {
    if (request === credentialsRequestVersion) credentialsCheckInFlight = false;
  }
};

const dismissCredentialsModal = async () => {
  if (!credentialsDownloaded.value || !credentialsCopiedCheckbox.value) return;
  submittingCredentialsMark.value = true;
  try {
    await apiClient.markCredentialsCopied();
    showCredentialsModal.value = false;
    credentialsChecked.value = true;
    addToast('Credentials acknowledged. They are no longer available through Fluxo.', 'success');
  } catch (err: any) {
    credentialsDownloaded.value = false;
    credentialsCopiedCheckbox.value = false;
    addToast(apiErrorMessage(err, 'Failed to acknowledge credentials'), 'error');
  } finally {
    submittingCredentialsMark.value = false;
  }
};

const refreshVersion = async () => {
  if (versionRequest) return;
  window.clearTimeout(versionRetry);
  const request = new AbortController();
  versionRequest = request;
  try {
    const signal = AbortSignal.any([request.signal, AbortSignal.timeout(5_000)]);
    const { version } = await apiClient.getVersion(signal);
    if (!request.signal.aborted) fluxoVersion.value = version;
  } catch {
    if (!request.signal.aborted) versionRetry = window.setTimeout(refreshVersion, 5_000);
  } finally {
    versionRequest = undefined;
  }
};

onMounted(() => {
  desktopQuery?.addEventListener('change', updateDesktopViewport);
  if (desktopQuery) desktopViewport.value = desktopQuery.matches;
  window.addEventListener('online', refreshVersion);
  window.addEventListener('focus', refreshVersion);
  window.addEventListener('fluxo:credentials-available', handleCredentialsAvailable);
  window.addEventListener('fluxo:server-restarted', handleServerRestarted);
  void refreshVersion();
  void checkBootstrapCredentials();
});

const handleServerRestarted = () => {
  pageCacheVersion.value++;
  void refreshVersion();
};

const handleCredentialsAvailable = () => {
  credentialsChecked.value = false;
  credentialsRequestVersion++;
  credentialsCheckInFlight = false;
  void checkBootstrapCredentials(10);
};

watch(() => route.path, (newPath) => {
  if (newPath !== '/login' && apiClient.isAuthenticated()) {
    checkBootstrapCredentials();
  }
});

watch(() => authStore.token, (token, previousToken) => {
  if (previousToken && token !== previousToken) pageCacheVersion.value++;
}, { flush: 'sync' });

watch(activeSiteId, (siteId) => {
  if (!siteId) {
    deploymentsStore.setSite(null)
    return
  }
  deploymentsStore.startBackgroundPolling(siteId, true)
}, { immediate: true })

onUnmounted(() => {
  desktopQuery?.removeEventListener('change', updateDesktopViewport);
  deploymentsStore.stopPolling()
  window.clearTimeout(versionRetry);
  versionRequest?.abort();
  window.removeEventListener('online', refreshVersion);
  window.removeEventListener('focus', refreshVersion);
  window.removeEventListener('fluxo:credentials-available', handleCredentialsAvailable);
  window.removeEventListener('fluxo:server-restarted', handleServerRestarted);
})

const handleLogout = async () => {
  const ok = await confirm({
    title: 'Log out?',
    message: 'You will need to sign in again to continue using Fluxo.',
    confirmText: 'Log out',
    cancelText: 'Cancel',
    variant: 'danger',
  });
  if (!ok) return;

  credentialsChecked.value = false;
  credentialsRequestVersion++;
  credentialsCheckInFlight = false;
  credentials.value = {};
  credentialsCopiedCheckbox.value = false;
  credentialsDownloaded.value = false;
  showCredentialsModal.value = false;
  mobileMenuOpen.value = false;
  deploymentsStore.setSite(null);
  siteStore.clearActiveSite();
  apiClient.logout();
};
</script>

<style>
@media (min-width: 48rem) and (min-height: 26rem) {
  html:has([data-page-tabs]) {
    --app-header-bottom: calc(4rem + 1px);
    --page-tabs-padding: 0.75rem;
    scroll-padding-top: calc(var(--app-header-bottom) + 3.5rem + var(--page-tabs-padding));
  }

  [data-page-tabs] {
    position: sticky;
    top: var(--app-header-bottom);
    z-index: 25;
    /* Give scrolling content a clear edge using part of the existing gap. */
    padding-bottom: var(--page-tabs-padding);
    margin-bottom: calc(var(--page-tabs-margin, 0px) - var(--page-tabs-padding));
  }
}
</style>
