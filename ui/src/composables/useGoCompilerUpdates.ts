import { computed, onActivated, onDeactivated, onMounted, onUnmounted, ref } from 'vue';
import { apiClient } from '../api/client';
import type { GoCompilerOperation, GoCompilerPlan, GoCompilerReview, GoCompilerStatus, GoRuntimeStatus } from '../types/goRuntime';
import { apiErrorMessage } from '../utils/apiError';
import { createRequestID } from '../utils/requestID';
import { useGoCompilerNotifications } from './useGoCompilerNotifications';
import { useToast } from './useToast';

const endpoint = '/api/v1/server/go/updates';

export function useGoCompilerUpdates(withReadiness = false) {
  const notifications = useGoCompilerNotifications();
  const { showToast, updateToast, removeToast } = useToast();
  const status = ref<GoCompilerStatus | null>(notifications.snapshot.value);
  const readiness = ref<GoRuntimeStatus | null>(null);
  const loading = ref(!status.value);
  const checking = ref(false);
  const reviewing = ref(false);
  const applying = ref(false);
  const error = ref('');
  const applyError = ref('');
  const operation = ref<GoCompilerOperation | null>(null);
  const plan = ref<GoCompilerPlan | null>(null);
  let requestID = '';
  let poll: ReturnType<typeof setTimeout> | undefined;
  let disposed = false;
  let paused = false;
  let activated = false;
  let refreshVersion = 0;

  const busy = computed(() => status.value?.operation?.status === 'running' || operation.value?.status === 'running');
  const disabled = computed(() => busy.value || checking.value || reviewing.value || applying.value);

  function schedulePoll() {
    clearTimeout(poll);
    if (!disposed && !paused && busy.value) poll = setTimeout(refresh, 2000);
  }

  async function refresh() {
    if (disposed || paused) return;
    const request = ++refreshVersion;
    const session = notifications.session();
    const ownID = operation.value?.status === 'running' ? operation.value.id : '';
    try {
      const [next, tools, own] = await Promise.all([
        apiClient.get(endpoint, { bypassCache: true, useCache: false }),
        withReadiness ? apiClient.get('/api/v1/server/go/info', { bypassCache: true, useCache: false }) : null,
        ownID ? apiClient.get(endpoint + '/operations/' + encodeURIComponent(ownID), { bypassCache: true, useCache: false }) : null,
      ]);
      if (disposed || paused || request !== refreshVersion || session !== notifications.session()) return;
      status.value = next;
      notifications.remember(next, session);
      readiness.value = tools;
      error.value = '';
      if (own && operation.value?.id === ownID) {
        operation.value = own;
        notifications.settle(own);
      }
      else if (operation.value && operation.value.id === next.operation?.id) operation.value = next.operation;
    } catch (cause) {
      if (!disposed && !paused && request === refreshVersion && session === notifications.session()) error.value = apiErrorMessage(cause, 'Could not load the Go toolchain status.');
    } finally {
      if (!disposed && !paused && request === refreshVersion && session === notifications.session()) {
        loading.value = false;
        schedulePoll();
      }
    }
  }

  async function check(quiet = false) {
    if (disabled.value) return;
    error.value = '';
    checking.value = true;
    const session = notifications.session();
    const toast = quiet ? undefined : showToast({ type: 'loading', title: 'Checking Go versions' });
    try {
      const snapshot = await apiClient.post(endpoint + '/check', {});
      if (session !== notifications.session()) {
        if (toast !== undefined) removeToast(toast);
        return;
      }
      if (toast !== undefined) updateToast(toast, {
        type: snapshot.error ? 'error' : 'success',
        title: snapshot.error ? 'Couldn’t check Go versions' : 'Go version list refreshed',
        description: snapshot.error || null,
      });
      await refresh();
    } catch (cause) {
      const message = apiErrorMessage(cause, 'Could not check for Go updates.');
      if (!disposed) error.value = message;
      if (toast !== undefined) {
        if (session !== notifications.session()) removeToast(toast);
        else updateToast(toast, { type: 'error', title: 'Couldn’t check Go versions', description: message });
      }
    } finally {
      checking.value = false;
    }
  }

  async function review(request: GoCompilerReview) {
    if (disabled.value) return;
    error.value = '';
    applyError.value = '';
    reviewing.value = true;
    const session = notifications.session();
    const toast = showToast({ type: 'loading', title: 'Reviewing Go compiler change' });
    try {
      const next = await apiClient.post(endpoint + '/review', request);
      removeToast(toast);
      if (disposed || session !== notifications.session()) return;
      plan.value = next;
      requestID = createRequestID();
    } catch (cause) {
      const message = apiErrorMessage(cause, 'Could not review the Go compiler change.');
      if (!disposed) error.value = message;
      if (session !== notifications.session()) removeToast(toast);
      else updateToast(toast, { type: 'error', title: 'Couldn’t review Go compiler change', description: message });
      return;
    } finally {
      reviewing.value = false;
    }
  }

  function close() {
    if (!applying.value) plan.value = null;
  }

  async function apply() {
    if (!plan.value || applying.value) return;
    applying.value = true;
    applyError.value = '';
    const request = plan.value.request;
    const session = notifications.session();
    const toast = showToast({ type: 'loading', title: 'Starting Go compiler change' });
    try {
      const next = await apiClient.post(endpoint + '/apply', { plan_id: plan.value.id, request_id: requestID });
      notifications.track(next, request, toast, session);
      if (disposed || session !== notifications.session()) return;
      operation.value = next;
      plan.value = null;
      await refresh();
    } catch (cause) {
      const message = apiErrorMessage(cause, 'Could not apply the Go compiler change.');
      if (!disposed) applyError.value = message;
      if (session !== notifications.session()) removeToast(toast);
      else updateToast(toast, { type: 'error', title: 'Couldn’t start Go compiler change', description: message });
    } finally {
      applying.value = false;
    }
  }

  async function reload() {
    await refresh();
    // Populate the install selector even before the first compiler is installed.
    // This checks metadata once; installation still requires an explicit review.
    if (!disposed && !paused && withReadiness && status.value && (!status.value.snapshot.checked_at || status.value.snapshot.error)) await check(true);
  }
  onMounted(reload);
  onActivated(() => {
    if (!activated) { activated = true; return; }
    paused = false;
    void reload();
  });
  onDeactivated(() => {
    paused = true;
    refreshVersion++;
    clearTimeout(poll);
  });
  onUnmounted(() => {
    disposed = true;
    refreshVersion++;
    clearTimeout(poll);
  });
  return { status, readiness, loading, checking, reviewing, applying, error, applyError, operation, busy, disabled, plan, check, review, close, apply, reload };
}
