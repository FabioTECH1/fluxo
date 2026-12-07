<template>
  <div class="hidden shrink-0 md:block" :class="sidebarWidth">
    <aside
      class="fixed bottom-0 left-0 z-30 top-[calc(4rem+1px)] flex flex-col gap-2 border-r border-gray-200 bg-white px-1 py-3 dark:border-gray-800 dark:bg-gray-900"
      :class="sidebarWidth"
    >
      <SidebarNav id="panel-navigation" :items="panelNavigation" :collapsed="collapsed" layout="panel" label="Main navigation" />
      <div class="mt-auto flex shrink-0 flex-col gap-1">
        <button
          type="button"
          class="text-red-600 hover:text-red-700 dark:text-red-400 dark:hover:text-red-300"
          :class="actionClass"
          aria-label="Logout"
          title="Logout"
          @click="emit('logout')"
        >
          <ArrowRightOnRectangleIcon class="h-4 w-4 shrink-0" aria-hidden="true" />
          <span v-if="!collapsed">Logout</span>
        </button>
        <div class="relative" @focusout="handleThemeFocusOut" @keydown.esc="handleThemeEscape">
          <button
            ref="themeButton"
            type="button"
            class="relative z-20 w-full text-gray-600 dark:text-gray-400 dark:hover:text-gray-100"
            :class="actionClass"
            aria-label="Theme"
            title="Theme settings"
            :aria-expanded="themeOpen"
            :aria-controls="themeOpen ? 'panel-theme-options' : undefined"
            @click="themeOpen = !themeOpen"
          >
            <component :is="themeIcon" class="h-4 w-4 shrink-0" aria-hidden="true" />
            <span v-if="!collapsed">Theme</span>
          </button>
          <div v-if="themeOpen" class="fixed inset-0 z-10" aria-hidden="true" @click="closeThemeMenu"></div>
          <div
            v-if="themeOpen"
            id="panel-theme-options"
            role="group"
            aria-label="Color theme"
            class="absolute z-30 w-36 rounded-lg border border-gray-200 bg-white p-1 shadow-lg dark:border-gray-700 dark:bg-gray-800"
            :class="collapsed ? 'bottom-0 left-full ml-2' : 'bottom-full left-1 mb-1'"
          >
            <button
              v-for="option in themeOptions"
              :key="option.value"
              type="button"
              class="flex w-full items-center gap-2 rounded-md px-3 py-2 text-sm hover:bg-gray-50 focus-visible:outline-2 focus-visible:outline-blue-500 dark:hover:bg-gray-700"
              :class="theme === option.value
                ? 'bg-blue-50 font-semibold text-blue-700 dark:bg-blue-900/30 dark:text-blue-300'
                : 'text-gray-700 dark:text-gray-300'"
              :aria-pressed="theme === option.value"
              @click="selectTheme(option.value)"
            >
              <component :is="option.icon" class="h-4 w-4 shrink-0" aria-hidden="true" />
              {{ option.label }}
            </button>
          </div>
        </div>
        <button
          type="button"
          class="text-gray-600 dark:text-gray-400 dark:hover:text-gray-100"
          :class="actionClass"
          aria-controls="panel-navigation"
          :aria-expanded="!collapsed"
          :aria-label="toggleLabel"
          :title="toggleLabel"
          @click="collapsed = !collapsed"
        >
          <svg viewBox="0 0 24 24" class="h-4 w-4 shrink-0" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <rect x="3" y="5" width="18" height="14" rx="2" />
            <path d="M9 5v14" />
            <path :d="collapsed ? 'm13 9 3 3-3 3' : 'm16 9-3 3 3 3'" />
          </svg>
          <span v-if="!collapsed" class="whitespace-nowrap">{{ toggleLabel }}</span>
        </button>
      </div>
    </aside>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { ArrowRightOnRectangleIcon, ComputerDesktopIcon, MoonIcon, SunIcon } from '@heroicons/vue/24/outline';
import { useTheme } from '../composables/useTheme';
import SidebarNav from './SidebarNav.vue';
import { panelNavigation } from '../utils/panelNavigation';

const emit = defineEmits<{ logout: [] }>();

const preferenceKey = 'fluxo_sidebar_collapsed';
const storedPreference = () => {
  try {
    return localStorage.getItem(preferenceKey) === 'true';
  } catch {
    return false;
  }
};
const collapsed = ref(storedPreference());
const sidebarWidth = computed(() => collapsed.value ? 'w-14' : 'w-40');
const actionClass = computed(() => [
  'flex min-h-10 items-center gap-3 rounded-md text-xs font-medium hover:bg-gray-100 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500 dark:hover:bg-gray-800',
  collapsed.value ? 'justify-center' : 'mx-1 px-2',
]);
const toggleLabel = computed(() => collapsed.value ? 'Expand sidebar' : 'Collapse sidebar');

const { theme } = useTheme();
const themeOptions = [
  { value: 'light', label: 'Light', icon: SunIcon },
  { value: 'dark', label: 'Dark', icon: MoonIcon },
  { value: 'system', label: 'System', icon: ComputerDesktopIcon },
] as const;
const themeIcon = computed(() => themeOptions.find(option => option.value === theme.value)?.icon ?? ComputerDesktopIcon);
const themeOpen = ref(false);
const themeButton = ref<HTMLButtonElement | null>(null);

function closeThemeMenu() {
  themeOpen.value = false;
  themeButton.value?.focus();
}

function selectTheme(value: typeof theme.value) {
  theme.value = value;
  closeThemeMenu();
}

function handleThemeEscape(event: KeyboardEvent) {
  if (!themeOpen.value) return;
  event.stopPropagation();
  closeThemeMenu();
}

function handleThemeFocusOut(event: FocusEvent) {
  if (!(event.currentTarget as HTMLElement).contains(event.relatedTarget as Node | null)) {
    themeOpen.value = false;
  }
}

watch(collapsed, value => {
  try {
    localStorage.setItem(preferenceKey, String(value));
  } catch {
    // Keep the current choice when browser storage is unavailable.
  }
});
</script>
