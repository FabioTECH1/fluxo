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
      <div class="max-w-6xl mx-auto px-6 flex items-center justify-between h-16">
        <div class="flex items-center md:space-x-8">
          <!-- Logo -->
          <router-link to="/overview" class="flex items-center space-x-2 md:mr-12">
            <img src="/logo.png" alt="fluxo" class="h-8 w-8 object-cover" />
            <span class="font-bold tracking-tight text-lg">fluxo</span>
          </router-link>

          <!-- Nav Links (Desktop) -->
          <nav class="hidden md:flex space-x-6 h-16 items-center">
            <router-link to="/overview"
              class="text-sm font-medium transition-all border-b-2 py-5 px-1 focus:outline-none"
              :class="(route.path === '/overview' || route.path === '/') ? 'border-blue-600 text-blue-600 font-semibold' : 'border-transparent text-gray-500 dark:text-gray-400 hover:text-gray-950 dark:hover:text-gray-200 hover:border-gray-300 dark:hover:border-gray-600'">
              Overview
            </router-link>
            <router-link to="/sites"
              class="text-sm font-medium transition-all border-b-2 py-5 px-1 focus:outline-none"
              :class="route.path.startsWith('/sites') ? 'border-blue-600 text-blue-600 font-semibold' : 'border-transparent text-gray-500 dark:text-gray-400 hover:text-gray-950 dark:hover:text-gray-200 hover:border-gray-300 dark:hover:border-gray-600'">
              Sites
            </router-link>
            <router-link to="/storage"
              class="text-sm font-medium transition-all border-b-2 py-5 px-1 focus:outline-none"
              :class="route.path.startsWith('/storage') ? 'border-blue-600 text-blue-600 font-semibold' : 'border-transparent text-gray-500 dark:text-gray-400 hover:text-gray-950 dark:hover:text-gray-200 hover:border-gray-300 dark:hover:border-gray-600'">
              Storage
            </router-link>
            <router-link to="/processes"
              class="text-sm font-medium transition-all border-b-2 py-5 px-1 focus:outline-none"
              :class="route.path.startsWith('/processes') ? 'border-blue-600 text-blue-600 font-semibold' : 'border-transparent text-gray-500 dark:text-gray-400 hover:text-gray-950 dark:hover:text-gray-200 hover:border-gray-300 dark:hover:border-gray-600'">
              Processes
            </router-link>
            <router-link to="/runtime"
              class="text-sm font-medium transition-all border-b-2 py-5 px-1 focus:outline-none"
              :class="route.path.startsWith('/runtime') ? 'border-blue-600 text-blue-600 font-semibold' : 'border-transparent text-gray-500 dark:text-gray-400 hover:text-gray-950 dark:hover:text-gray-200 hover:border-gray-300 dark:hover:border-gray-600'">
              Runtime
            </router-link>
            <router-link to="/observe"
              class="text-sm font-medium transition-all border-b-2 py-5 px-1 focus:outline-none"
              :class="route.path.startsWith('/observe') ? 'border-blue-600 text-blue-600 font-semibold' : 'border-transparent text-gray-500 dark:text-gray-400 hover:text-gray-950 dark:hover:text-gray-200 hover:border-gray-300 dark:hover:border-gray-600'">
              Observe
            </router-link>
            <router-link to="/settings"
              class="text-sm font-medium transition-all border-b-2 py-5 px-1 focus:outline-none"
              :class="route.path.startsWith('/settings') ? 'border-blue-600 text-blue-600 font-semibold' : 'border-transparent text-gray-500 dark:text-gray-400 hover:text-gray-950 dark:hover:text-gray-200 hover:border-gray-300 dark:hover:border-gray-600'">
              Settings
            </router-link>
          </nav>
        </div>

        <!-- Desktop Action Controls -->
        <div class="hidden md:flex items-center space-x-4">
          <!-- Server Status Indicator -->
          <span
            class="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-semibold bg-blue-50 dark:bg-blue-900/30 text-blue-700 dark:text-blue-300 border border-blue-100 dark:border-blue-900/50">
            v{{ fluxoVersion }}
          </span>

          <!-- Theme Toggle Dropdown -->
          <div class="relative" ref="themeDropdownRef">
            <button @click="themeOpen = !themeOpen" class="text-base leading-none p-1.5 rounded-lg hover:bg-gray-100 dark:hover:bg-gray-800 transition-colors focus:outline-none" aria-label="Toggle theme" title="Theme settings">
              <span v-if="theme === 'light'">&#9728;</span>
              <span v-else-if="theme === 'dark'">&#9789;</span>
              <span v-else>&#9783;</span>
            </button>
            <div v-if="themeOpen" @click="themeOpen = false" class="fixed inset-0 z-10" @mousedown.stop></div>
            <div v-if="themeOpen" class="absolute right-0 mt-2 w-36 bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg shadow-lg z-20 py-1">
              <button @click="setTheme('light')" class="flex items-center gap-2 w-full px-3 py-2 text-sm text-gray-700 dark:text-gray-300 hover:bg-gray-50 dark:hover:bg-gray-700 transition-colors" :class="theme === 'light' ? 'font-semibold' : ''">
                <span>&#9728;</span> Light
              </button>
              <button @click="setTheme('dark')" class="flex items-center gap-2 w-full px-3 py-2 text-sm text-gray-700 dark:text-gray-300 hover:bg-gray-50 dark:hover:bg-gray-700 transition-colors" :class="theme === 'dark' ? 'font-semibold' : ''">
                <span>&#9789;</span> Dark
              </button>
              <button @click="setTheme('system')" class="flex items-center gap-2 w-full px-3 py-2 text-sm text-gray-700 dark:text-gray-300 hover:bg-gray-50 dark:hover:bg-gray-700 transition-colors" :class="theme === 'system' ? 'font-semibold' : ''">
                <span>&#9783;</span> System
              </button>
            </div>
          </div>

          <button @click="handleLogout"
            class="text-sm font-semibold text-gray-500 dark:text-gray-400 hover:text-red-600 dark:hover:text-red-400 focus:outline-none">
            Logout
          </button>
        </div>

        <!-- Mobile Controls -->
        <div class="flex md:hidden shrink-0 items-center space-x-2">
          <span class="inline-flex items-center whitespace-nowrap px-2 py-0.5 rounded-full text-xs font-semibold bg-blue-50 dark:bg-blue-900/30 text-blue-700 dark:text-blue-300">
            v{{ fluxoVersion }}
          </span>
          
          <!-- Hamburger Button -->
          <button @click="mobileMenuOpen = !mobileMenuOpen" class="p-2 rounded-lg hover:bg-gray-100 dark:hover:bg-gray-800 text-gray-500 dark:text-gray-400 hover:text-gray-900 dark:hover:text-gray-200 focus:outline-none" aria-label="Open menu">
            <svg class="w-6 h-6" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
              <path v-if="!mobileMenuOpen" stroke-linecap="round" stroke-linejoin="round" d="M4 6h16M4 12h16M4 18h16" />
              <path v-else stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
            </svg>
          </button>
        </div>
      </div>

      <!-- Mobile Navigation Drawer -->
      <div v-show="mobileMenuOpen" class="md:hidden border-t border-gray-200 dark:border-gray-800 bg-white dark:bg-gray-900 px-6 py-4 space-y-4 shadow-inner">
        <nav class="flex flex-col space-y-2">
          <router-link to="/overview" @click="mobileMenuOpen = false"
            class="block px-3 py-2 rounded-md text-base font-medium transition-colors"
            :class="(route.path === '/overview' || route.path === '/') ? 'bg-blue-50 dark:bg-blue-900/30 text-blue-600 dark:text-blue-400 font-semibold' : 'text-gray-600 dark:text-gray-300 hover:bg-gray-50 dark:hover:bg-gray-800'">
            Overview
          </router-link>
          <router-link to="/sites" @click="mobileMenuOpen = false"
            class="block px-3 py-2 rounded-md text-base font-medium transition-colors"
            :class="route.path.startsWith('/sites') ? 'bg-blue-50 dark:bg-blue-900/30 text-blue-600 dark:text-blue-400 font-semibold' : 'text-gray-600 dark:text-gray-300 hover:bg-gray-50 dark:hover:bg-gray-800'">
            Sites
          </router-link>
          <router-link to="/storage" @click="mobileMenuOpen = false"
            class="block px-3 py-2 rounded-md text-base font-medium transition-colors"
            :class="route.path.startsWith('/storage') ? 'bg-blue-50 dark:bg-blue-900/30 text-blue-600 dark:text-blue-400 font-semibold' : 'text-gray-600 dark:text-gray-300 hover:bg-gray-50 dark:hover:bg-gray-800'">
            Storage
          </router-link>
          <router-link to="/processes" @click="mobileMenuOpen = false"
            class="block px-3 py-2 rounded-md text-base font-medium transition-colors"
            :class="route.path.startsWith('/processes') ? 'bg-blue-50 dark:bg-blue-900/30 text-blue-600 dark:text-blue-400 font-semibold' : 'text-gray-600 dark:text-gray-300 hover:bg-gray-50 dark:hover:bg-gray-800'">
            Processes
          </router-link>
          <router-link to="/runtime" @click="mobileMenuOpen = false"
            class="block px-3 py-2 rounded-md text-base font-medium transition-colors"
            :class="route.path.startsWith('/runtime') ? 'bg-blue-50 dark:bg-blue-900/30 text-blue-600 dark:text-blue-400 font-semibold' : 'text-gray-600 dark:text-gray-300 hover:bg-gray-50 dark:hover:bg-gray-800'">
            Runtime
          </router-link>
          <router-link to="/observe" @click="mobileMenuOpen = false"
            class="block px-3 py-2 rounded-md text-base font-medium transition-colors"
            :class="route.path.startsWith('/observe') ? 'bg-blue-50 dark:bg-blue-900/30 text-blue-600 dark:text-blue-400 font-semibold' : 'text-gray-600 dark:text-gray-300 hover:bg-gray-50 dark:hover:bg-gray-800'">
            Observe
          </router-link>
          <router-link to="/settings" @click="mobileMenuOpen = false"
            class="block px-3 py-2 rounded-md text-base font-medium transition-colors"
            :class="route.path.startsWith('/settings') ? 'bg-blue-50 dark:bg-blue-900/30 text-blue-600 dark:text-blue-400 font-semibold' : 'text-gray-600 dark:text-gray-300 hover:bg-gray-50 dark:hover:bg-gray-800'">
            Settings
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

    <ServerSystemNotice v-if="$route.path !== '/login' && authStore.isAuthenticated" />
    <UpdateAvailableBanner v-if="$route.path !== '/login' && authStore.isAuthenticated" />
    <PHPUpdateNotice v-if="$route.path !== '/login' && authStore.isAuthenticated" />
    <NginxUpdateNotice v-if="$route.path !== '/login' && authStore.isAuthenticated" />
    <NodeUpdateNotice v-if="$route.path !== '/login' && authStore.isAuthenticated" />
    <GoUpdateNotice v-if="$route.path !== '/login' && authStore.isAuthenticated" />

    <!-- Main Content Panel -->
    <main class="flex-1 bg-gray-50 dark:bg-gray-950">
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
</template>

<script setup lang="ts">
import { apiErrorMessage } from './utils/apiError';
import { ref, onMounted, onUnmounted, watch } from 'vue';
import { useRoute } from 'vue-router';
import ToastContainer from './components/ToastContainer.vue';
import ConfirmModal from './components/ConfirmModal.vue';
import BaseModal from './components/BaseModal.vue';
import AppButton from './components/AppButton.vue';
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
const { theme } = useTheme();
const { addToast } = useToast();
const { confirm } = useConfirm();
const authStore = useAuthStore();
const rustCompilerNotifications = useRustCompilerNotifications();
watch(() => authStore.token, rustCompilerNotifications.setSession, { immediate: true });

const deploymentsStore = useDeploymentsStore();
const siteStore = useSiteStore();

const themeOpen = ref(false);
const mobileMenuOpen = ref(false);
const fluxoVersion = ref('...');
const pageCacheVersion = ref(0);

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

onMounted(async () => {
  try {
    const data = await apiClient.getVersion();
    fluxoVersion.value = data.version || 'dev';
  } catch {
    fluxoVersion.value = '0.0.0';
  }
  void checkBootstrapCredentials();
  window.addEventListener('fluxo:credentials-available', handleCredentialsAvailable);
  window.addEventListener('fluxo:server-restarted', handleServerRestarted);
});

const handleServerRestarted = () => { pageCacheVersion.value++; };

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

watch(() => route.path.match(/^\/sites\/(\d+)/)?.[1] ?? null, (siteId) => {
  if (!siteId) {
    deploymentsStore.setSite(null)
    return
  }
  deploymentsStore.startBackgroundPolling(siteId, true)
}, { immediate: true })

onUnmounted(() => {
  deploymentsStore.stopPolling()
  window.removeEventListener('fluxo:credentials-available', handleCredentialsAvailable);
  window.removeEventListener('fluxo:server-restarted', handleServerRestarted);
})

const setTheme = (t: 'light' | 'dark' | 'system') => {
  theme.value = t;
  themeOpen.value = false;
};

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
