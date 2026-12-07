<template>
  <div class="max-w-6xl mx-auto px-6 py-6">
    <h1 class="text-2xl font-bold mb-6">Observe</h1>

    <div class="flex flex-col gap-6">
      <SidebarNav :items="sidebarItems" layout="tabs" />

      <div class="flex-1 min-w-0">
        <router-view v-slot="{ Component }">
          <component :is="Component" :key="pageKey" />
        </router-view>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onDeactivated, ref } from 'vue';
import SidebarNav from '../components/SidebarNav.vue';

const pageKey = ref(0);
onDeactivated(() => { pageKey.value++; });

const sidebarItems = [
  {
    to: '/observe/monitoring',
    label: 'Monitoring',
    icon: '<svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M9 19v-6a2 2 0 00-2-2H5a2 2 0 00-2 2v6a2 2 0 002 2h2a2 2 0 002-2zm0 0V9a2 2 0 012-2h2a2 2 0 012 2v10m-6 0a2 2 0 002 2h2a2 2 0 002-2m0 0V5a2 2 0 012-2h2a2 2 0 012 2v14a2 2 0 01-2 2h-2a2 2 0 01-2-2z" /></svg>',
  },
  {
    to: '/observe/logs',
    label: 'Logs',
    icon: '<svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M9 12h6m-6 4h6m2 5H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z" /></svg>',
  },
  {
    to: '/observe/activity',
    label: 'Activity',
    icon: '<svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M12 8v4l3 3m6-3a9 9 0 11-18 0 9 9 0 0118 0z" /></svg>',
  },
  {
    to: '/observe/traffic',
    label: 'Traffic Analytics',
    icon: '<svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M3 17l6-6 4 4 8-10M15 5h6v6" /></svg>',
  },
];
</script>
