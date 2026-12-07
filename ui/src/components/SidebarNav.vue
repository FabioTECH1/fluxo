<template>
  <component :is="layout === 'section' ? StickySection : 'div'" :class="containerClass" :data-page-tabs="layout === 'tabs' ? '' : undefined" v-bind="stickyProps">
    <nav :aria-label="label">
      <div ref="navScroller" :class="scrollerClass">
        <router-link
          v-for="item in items"
          :key="item.to"
          :to="item.to"
          class="text-sm font-medium transition-colors whitespace-nowrap focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500"
          :class="[linkClass, active(item) ? activeClass : inactiveClass]"
          :aria-current="active(item) ? 'page' : undefined"
          :title="collapsed ? item.label : undefined"
        >
          <span class="flex items-center" :class="alignmentClass">
            <span v-if="item.icon" v-html="item.icon" class="[&>svg]:w-4 [&>svg]:h-4 shrink-0" aria-hidden="true" />
            <span :class="{ 'sr-only': collapsed }">{{ item.label }}</span>
          </span>
        </router-link>
      </div>
    </nav>
  </component>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue';
import { useRoute } from 'vue-router';
import StickySection from './StickySection.vue';
import { navigationItemActive } from '../utils/panelNavigation';

interface SidebarItem {
  to: string;
  label: string;
  icon?: string;
  match?: string;
  also?: string[];
}

const props = withDefaults(defineProps<{
  items: SidebarItem[];
  layout?: 'section' | 'tabs' | 'panel';
  collapsed?: boolean;
  label?: string;
}>(), {
  layout: 'section',
  collapsed: false,
});

const styles = {
  section: {
    container: 'w-full md:w-56 shrink-0',
    scroller: 'bg-white dark:bg-gray-900 rounded-lg shadow-sm border border-gray-100 dark:border-gray-800 flex flex-row md:flex-col overflow-x-auto scrollbar-none',
    link: 'px-4 py-3 border-b-2 md:border-b-0 md:border-l-4 flex-1 md:flex-initial text-center md:text-left',
    alignment: 'justify-center md:justify-start',
  },
  tabs: {
    container: 'w-full min-w-0 bg-gray-50 dark:bg-gray-950',
    scroller: 'bg-white dark:bg-gray-900 rounded-lg shadow-sm border border-gray-100 dark:border-gray-800 flex overflow-x-auto scrollbar-none md:rounded-none md:border-x-0 md:border-t-0 md:shadow-none md:bg-transparent md:dark:bg-transparent',
    link: 'px-4 py-3 border-b-2 flex-1 text-center md:flex-none md:px-3',
    alignment: 'justify-center',
  },
  panel: {
    container: 'w-full min-h-0 overflow-y-auto',
    scroller: 'flex flex-col gap-1.5',
    link: 'flex items-center min-h-11 mx-1 px-2 rounded-lg',
    alignment: 'w-full',
  },
};

const route = useRoute();
const navScroller = ref<HTMLElement | null>(null);
const containerClass = computed(() => styles[props.layout].container);
const scrollerClass = computed(() => styles[props.layout].scroller);
const linkClass = computed(() => styles[props.layout].link);
const alignmentClass = computed(() => props.collapsed ? 'w-full justify-center' : [styles[props.layout].alignment, props.layout === 'panel' ? 'gap-3' : 'gap-2']);
const stickyProps = computed(() => props.layout === 'section' ? { scrollable: true } : {});
const activeClass = computed(() => [
  'border-blue-600 bg-blue-50 text-blue-700 dark:bg-blue-900/30 dark:text-blue-300',
  props.layout === 'tabs' ? 'md:bg-transparent md:dark:bg-transparent' : '',
]);
const inactiveClass = 'border-transparent text-gray-600 hover:bg-gray-50 hover:text-gray-900 dark:text-gray-400 dark:hover:bg-gray-800 dark:hover:text-gray-200';
const active = (item: SidebarItem) => navigationItemActive(route.path, item);

const revealActiveItem = async () => {
  if (props.layout === 'panel') return;
  await nextTick();
  const scroller = navScroller.value;
  if (!scroller || scroller.scrollWidth <= scroller.clientWidth) return;
  const link = scroller.querySelector<HTMLElement>('[aria-current="page"]');
  if (!link) return;
  const left = scroller.scrollLeft + link.getBoundingClientRect().left - scroller.getBoundingClientRect().left;
  scroller.scrollTo({ left: Math.max(0, left - (scroller.clientWidth - link.clientWidth) / 2) });
};

onMounted(revealActiveItem);
watch(() => route.path, revealActiveItem);
</script>
