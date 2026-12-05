import { computed, onMounted, onUnmounted, ref } from 'vue';
import { apiClient } from '../api/client';
import type { GoCompilerOperation, GoCompilerPlan, GoCompilerReview, GoCompilerStatus, GoRuntimeStatus } from '../types/goRuntime';
import { apiErrorMessage } from '../utils/apiError';
import { createRequestID } from '../utils/requestID';

const endpoint = '/api/v1/server/go/updates';

export function useGoCompilerUpdates(withReadiness = false) {
  const status = ref<GoCompilerStatus | null>(null);
  const readiness = ref<GoRuntimeStatus | null>(null);
  const loading = ref(true);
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

  const busy = computed(() => status.value?.operation?.status === 'running' || operation.value?.status === 'running');
  const disabled = computed(() => busy.value || checking.value || reviewing.value || applying.value);

  function schedulePoll() {
    clearTimeout(poll);
    if (!disposed && busy.value) poll = setTimeout(refresh, 2000);
  }

  async function refresh() {
    try {
      const [next, tools] = await Promise.all([
        apiClient.get(endpoint, { bypassCache: true, useCache: false }),
        withReadiness ? apiClient.get('/api/v1/server/go/info', { bypassCache: true, useCache: false }) : null,
      ]);
      if (disposed) return;
      status.value = next;
      readiness.value = tools;
      if (operation.value && operation.value.id === next.operation?.id) operation.value = next.operation;
    } catch (cause) {
      if (!disposed) error.value = apiErrorMessage(cause, 'Could not load the Go toolchain status.');
    } finally {
      loading.value = false;
      schedulePoll();
    }
  }

  async function check() {
    if (disabled.value) return;
    error.value = '';
    checking.value = true;
    try {
      await apiClient.post(endpoint + '/check', {});
      await refresh();
    } catch (cause) {
      if (!disposed) error.value = apiErrorMessage(cause, 'Could not check for Go updates.');
    } finally {
      checking.value = false;
    }
  }

  async function review(request: GoCompilerReview) {
    if (disabled.value) return;
    error.value = '';
    applyError.value = '';
    reviewing.value = true;
    try {
      const next = await apiClient.post(endpoint + '/review', request);
      if (disposed) return;
      plan.value = next;
      requestID = createRequestID();
    } catch (cause) {
      if (!disposed) error.value = apiErrorMessage(cause, 'Could not review the Go compiler change.');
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
    try {
      const next = await apiClient.post(endpoint + '/apply', { plan_id: plan.value.id, request_id: requestID });
      if (disposed) return;
      operation.value = next;
      plan.value = null;
      await refresh();
    } catch (cause) {
      if (!disposed) applyError.value = apiErrorMessage(cause, 'Could not apply the Go compiler change.');
    } finally {
      applying.value = false;
    }
  }

  onMounted(async () => {
    await refresh();
    // Populate the install selector even before the first compiler is installed.
    // This checks metadata once; installation still requires an explicit review.
    if (!disposed && withReadiness && status.value && !status.value.snapshot.checked_at) await check();
  });
  onUnmounted(() => {
    disposed = true;
    clearTimeout(poll);
  });
  return { status, readiness, loading, checking, reviewing, applying, error, applyError, operation, busy, disabled, plan, check, review, close, apply };
}
