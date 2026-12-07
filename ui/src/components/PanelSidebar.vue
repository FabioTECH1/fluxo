<template>
  <aside
    class="hidden md:flex sticky top-[calc(4rem+1px)] h-[calc(100dvh-4rem-1px)] shrink-0 flex-col gap-2 overflow-hidden border-r border-gray-200 bg-white px-1 py-3 dark:border-gray-800 dark:bg-gray-900"
    :class="collapsed ? 'w-14' : 'w-36'"
  >
    <SidebarNav id="panel-navigation" :items="panelNavigation" :collapsed="collapsed" layout="panel" label="Main navigation" />
    <button
      type="button"
      class="mt-auto flex min-h-10 shrink-0 items-center gap-2 rounded-md text-xs font-medium text-gray-600 hover:bg-gray-100 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500 dark:text-gray-400 dark:hover:bg-gray-800 dark:hover:text-gray-100"
      :class="collapsed ? 'justify-center' : 'mx-1 px-2'"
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
  </aside>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import SidebarNav from './SidebarNav.vue';
import { panelNavigation } from '../utils/panelNavigation';

const preferenceKey = 'fluxo_sidebar_collapsed';
const storedPreference = () => {
  try {
    return localStorage.getItem(preferenceKey) === 'true';
  } catch {
    return false;
  }
};
const collapsed = ref(storedPreference());
const toggleLabel = computed(() => collapsed.value ? 'Expand sidebar' : 'Collapse sidebar');

watch(collapsed, value => {
  try {
    localStorage.setItem(preferenceKey, String(value));
  } catch {
    // Keep the current choice when browser storage is unavailable.
  }
});
</script>
