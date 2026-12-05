import { computed, ref } from 'vue';
import { apiClient } from '../api/client';
import type { GoCompilerOperation, GoCompilerReview, GoCompilerStatus } from '../types/goRuntime';
import { useToast } from './useToast';

const endpoint = '/api/v1/server/go/updates';
const latest = ref<GoCompilerOperation | null>(null);
const snapshot = ref<GoCompilerStatus | null>(null);
const tracked = new Map<string, { toast: number; request?: GoCompilerReview }>();
const { showToast, updateToast, removeToast } = useToast();
let users = 0;
let epoch = 0;
let sessionGeneration = 0;
let timer: ReturnType<typeof setTimeout> | undefined;
let refreshing: Promise<void> | null = null;

function label(request?: GoCompilerReview, done = false) {
  const version = request?.version?.replace(/^go/, '');
  const name = version ? `Go ${version}` : 'Go compiler';
  switch (request?.action) {
    case 'install': return done ? `${name} installed` : `Installing ${name}`;
    case 'remove': return done ? `${name} removed` : `Removing ${name}`;
    case 'default': return done ? 'Default Go version saved' : 'Changing the default Go version';
    case 'select': case 'restore': return done ? 'Site Go version saved' : 'Changing the site’s Go version';
    default: return done ? 'Go toolchain change saved' : 'Applying Go toolchain change';
  }
}

function settle(operation: GoCompilerOperation) {
  const entry = tracked.get(operation.id);
  if (!entry || operation.status === 'running') return;
  const success = operation.status === 'succeeded';
  updateToast(entry.toast, {
    type: success ? 'success' : 'error',
    title: success ? label(entry.request, true) : 'Go toolchain change needs attention',
    description: success ? null : operation.error || 'Review the installed versions before trying again.',
    action: { label: 'Open Go', to: '/runtime/go' },
  });
  tracked.delete(operation.id);
}

function track(operation: GoCompilerOperation, request?: GoCompilerReview, toast?: number, session = sessionGeneration) {
  if (!users || session !== sessionGeneration) {
    if (toast !== undefined) removeToast(toast);
    return;
  }
  // Invalidate an older status request that began before this accepted action.
  epoch++;
  latest.value = operation;
  if (snapshot.value) snapshot.value = { ...snapshot.value, operation };
  if (!tracked.has(operation.id)) {
    tracked.set(operation.id, { request, toast: toast ?? showToast({
      type: 'loading', title: label(request), description: 'Waiting for the server to finish…',
      action: { label: 'Open Go', to: '/runtime/go' },
    }) });
  } else {
    if (request) tracked.get(operation.id)!.request = request;
    if (toast !== undefined && tracked.get(operation.id)!.toast !== toast) removeToast(toast);
  }
  const entry = tracked.get(operation.id)!;
  if (operation.status === 'running') updateToast(entry.toast, {
    type: 'loading', title: label(entry.request), description: 'Waiting for the server to finish…',
    action: { label: 'Open Go', to: '/runtime/go' },
  });
  settle(operation);
  schedule();
}

function schedule() {
  clearTimeout(timer);
  if (users) timer = setTimeout(tick, tracked.size || latest.value?.status === 'running' ? 2000 : 60_000);
}

async function refresh() {
  if (refreshing) return refreshing;
  const generation = epoch;
  const pending = (async () => {
    try {
      const state: GoCompilerStatus = await apiClient.get(endpoint, { useCache: false, bypassCache: true });
      if (!users || generation !== epoch) return;
      snapshot.value = state;
      latest.value = state.operation || null;
      if (state.operation?.status === 'running' && !tracked.has(state.operation.id)) track(state.operation);
      const currentEpoch = epoch;
      for (const id of [...tracked.keys()]) {
        const operation: GoCompilerOperation = state.operation?.id === id ? state.operation
          : await apiClient.get(`${endpoint}/operations/${encodeURIComponent(id)}`, { useCache: false, bypassCache: true });
        if (!users || currentEpoch !== epoch) return;
        settle(operation);
      }
    } catch {
      if (!users || generation !== epoch) return;
      for (const {toast} of tracked.values()) updateToast(toast, {
        description: 'Connection interrupted. The change may still be running; reconnecting…',
      });
    }
  })();
  refreshing = pending;
  try { await pending; } finally { if (refreshing === pending) refreshing = null; }
}

async function tick() {
  await refresh();
  schedule();
}

export function useGoCompilerNotifications() {
  return {
    failure: computed(() => latest.value && ['failed', 'interrupted'].includes(latest.value.status) ? latest.value : null),
    track, settle, refresh, snapshot, session: () => sessionGeneration,
    remember(state: GoCompilerStatus, session: number) {
      if (users && session === sessionGeneration) snapshot.value = state;
    },
    start() { if (++users === 1) void tick(); },
    stop() {
      users = Math.max(0, users - 1);
      if (users) return;
      epoch++;
      sessionGeneration++;
      clearTimeout(timer);
      refreshing = null;
      for (const {toast} of tracked.values()) removeToast(toast);
      tracked.clear();
      latest.value = null;
      snapshot.value = null;
    },
  };
}
