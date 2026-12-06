import { ref } from 'vue';
import { apiClient } from '../api/client';
import { APIError } from '../utils/apiError';
import { useToast } from './useToast';

export const rustUpdatesEndpoint = '/api/v1/server/rust/updates';
export type RustVersion = {
  version: string; default: boolean; ready: boolean; in_use: boolean; cargo_version?: string; target?: string;
};
export type RustRequest = { action: 'install' | 'set_default' | 'select' | 'remove'; version: string; site_id?: number };
export type RustOperation = RustRequest & { id: string; status: 'running' | 'completed' | 'failed'; message?: string };
export type RustStatus = {
  ready: boolean; cpus: number; default_version: string; latest_version?: string; installed: RustVersion[];
  catalog: string[]; catalog_warning?: string; operation?: RustOperation; build_tools_error?: string;
};

const snapshot = ref<RustStatus | null>(null);
const operation = ref<RustOperation | null>(null);
const { showToast, updateToast, removeToast } = useToast();
const destination = { label: 'Open Rust', to: '/runtime/rust' };
let token = '';
let session = 0;
let epoch = 0;
let tracked: { id: string; toast: number } | undefined;
let timer: ReturnType<typeof setTimeout> | undefined;
let pending: Promise<boolean> | undefined;

function progressTitle(change: RustOperation) {
  switch (change.action) {
    case 'install': return `Installing Rust ${change.version}`;
    case 'remove': return `Removing Rust ${change.version}`;
    case 'select': return 'Changing the site’s Rust version';
    case 'set_default': return 'Changing the default Rust version';
  }
}

function track(next: RustOperation, generation: number, toast?: number) {
  if (!token || generation !== session) {
    if (toast !== undefined) removeToast(toast);
    return;
  }
  epoch++;
  operation.value = next;
  if (next.status === 'running' && tracked?.id !== next.id) {
    if (tracked) removeToast(tracked.toast);
    tracked = { id: next.id, toast: toast ?? showToast({ type: 'loading', title: progressTitle(next), action: destination }) };
  }
  if (next.status === 'running' && tracked?.id === next.id && toast !== undefined && toast !== tracked.toast) removeToast(toast);
  if (next.status === 'running' && tracked?.id === next.id) {
    updateToast(tracked.toast, { description: next.message || null });
  }
  if (next.status !== 'running') {
    if (next.status === 'completed' && next.action === 'select' && next.site_id) {
      apiClient.rememberRustCompiler(next.site_id, next.version);
    }
    const existingToast = tracked?.id === next.id ? tracked.toast : toast;
    if (existingToast !== undefined) {
      const success = next.status === 'completed';
      updateToast(existingToast, {
        type: success ? 'success' : 'error',
        title: success ? `Rust ${next.version} change saved` : `Rust ${next.version} change failed`,
        description: next.message || null,
        action: destination,
      });
    }
    if (tracked?.id === next.id) {
      if (toast !== undefined && toast !== tracked.toast) removeToast(toast);
      tracked = undefined;
    }
  }
  schedule();
}

function remember(status: RustStatus, generation: number, request: number) {
  if (generation !== session || request !== epoch) return false;
  snapshot.value = status;
  if (status.operation?.status === 'running' || (status.operation && status.operation.id === tracked?.id)) {
    track(status.operation, generation);
  }
  return true;
}

async function refresh(force = false): Promise<boolean> {
  if (!token) return false;
  if (!force && pending) return pending;
  const generation = session;
  const request = ++epoch;
  const next = (async () => {
    try {
      const state: RustStatus = await apiClient.get(rustUpdatesEndpoint, { useCache: false, bypassCache: true });
      return remember(state, generation, request);
    } catch (cause) {
      if (generation !== session || request !== epoch) return false;
      throw cause;
    }
  })();
  pending = next;
  try { return await next; }
  finally { if (pending === next) pending = undefined; }
}

function schedule() {
  clearTimeout(timer);
  if (token && tracked) timer = setTimeout(poll, 2000);
}

async function poll() {
  if (!tracked || !token) return;
  const { id, toast } = tracked;
  const generation = session;
  try {
    const next: RustOperation = await apiClient.get(rustUpdatesEndpoint + '/operations/' + encodeURIComponent(id), { useCache: false });
    if (generation !== session || tracked?.id !== id) return;
    track(next, generation);
    if (next.status !== 'running') await refresh(true);
  } catch (cause) {
    if (generation !== session || tracked?.id !== id) return;
    if (cause instanceof APIError && (cause.status === 404 || cause.status === 403)) {
      tracked = undefined;
      operation.value = null;
      updateToast(toast, { type: 'error', title: 'Rust change status is unavailable', action: destination });
    } else {
      updateToast(toast, { description: 'Connection interrupted. Checking again…' });
    }
  } finally { schedule(); }
}

function setSession(next: string) {
  if (token === next) return;
  token = next;
  session++;
  epoch++;
  pending = undefined;
  snapshot.value = null;
  operation.value = null;
  clearTimeout(timer);
  if (tracked) removeToast(tracked.toast);
  tracked = undefined;
  if (token) void refresh().catch(() => {});
}

export function useRustCompilerNotifications() {
  return { snapshot, operation, setSession, refresh, track, remember, session: () => session, begin: () => ++epoch };
}
