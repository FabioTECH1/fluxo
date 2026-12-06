import { computed, onActivated, onDeactivated, onScopeDispose, ref, watch } from 'vue';
import { apiClient } from '../api/client';
import { useAuthStore } from '../stores/auth';
import { apiErrorMessage } from '../utils/apiError';
import { createRequestID } from '../utils/requestID';
import { useConfirm } from './useConfirm';
import { useToast } from './useToast';
import { rustUpdatesEndpoint as endpoint, useRustCompilerNotifications, type RustOperation, type RustRequest, type RustStatus } from './useRustCompilerNotifications';

export type { RustVersion } from './useRustCompilerNotifications';
type RustPlan = RustRequest & { plan_id: string; previous_version?: string; linker_packages?: string[] };

const actionLabels = {
  install: 'Install version',
  set_default: 'Set default',
  select: 'Save site version',
  remove: 'Remove version',
};

export function useRustCompiler() {
  const auth = useAuthStore();
  const notifications = useRustCompilerNotifications();
  const { confirm } = useConfirm();
  const { showToast, updateToast, removeToast } = useToast();
  const error = ref('');
  const checking = ref(false);
  const reviewing = ref(false);
  const busy = computed(() => checking.value || reviewing.value || notifications.operation.value?.status === 'running');
  let view = 0;
  let refreshRequest = 0;
  onDeactivated(() => { view++; });
  onActivated(() => { void refresh(); });
  onScopeDispose(() => { view++; });
  watch(() => auth.token, notifications.setSession, { immediate: true });

  function valid(session: number, request: number) {
    return notifications.session() === session && view === request;
  }

  async function refresh(force = false): Promise<boolean> {
    if (!auth.token || (!force && notifications.snapshot.value)) return false;
    const session = notifications.session(), request = view;
    const attempt = ++refreshRequest;
    const current = () => valid(session, request) && attempt === refreshRequest;
    try {
      const accepted = await notifications.refresh(force);
      if (!accepted || !current()) return false;
      error.value = '';
      return true;
    } catch (cause) {
      if (current()) error.value = apiErrorMessage(cause, 'Couldn’t check Rust setup. Try again.');
      return false;
    }
  }

  async function check() {
    if (busy.value) return;
    const session = notifications.session(), request = view, epoch = notifications.begin();
    checking.value = true;
    try {
      const result: RustStatus = await apiClient.post(endpoint + '/check', {});
      if (notifications.remember(result, session, epoch) && valid(session, request)) error.value = '';
    } catch (cause) {
      if (valid(session, request)) error.value = apiErrorMessage(cause, 'Couldn’t check the Rust version list.');
    } finally { checking.value = false; }
  }

  async function change(request: RustRequest, current = () => true) {
    if (busy.value) return;
    const session = notifications.session(), frame = view;
    const active = () => valid(session, frame) && current();
    const name = 'Rust ' + request.version;
    reviewing.value = true;
    error.value = '';
    try {
      const plan: RustPlan = await apiClient.post(endpoint + '/review', request);
      if (!active()) return;
      const messages = {
        install: plan.linker_packages?.length
          ? `Install this compiler and the reviewed Ubuntu linker packages: ${plan.linker_packages.join(', ')}.`
          : 'This adds a verified compiler alongside your installed versions.',
        set_default: 'New Laravel Rust sites will use this version by default. Existing site selections stay pinned.',
        select: 'This site uses the selected compiler on its next deployment.',
        remove: 'This removes the compiler files from the server.',
      };
      const accepted = await confirm({
        title: `${actionLabels[request.action]} · ${name}`,
        message: messages[request.action],
        confirmText: actionLabels[request.action],
        variant: request.action === 'remove' ? 'danger' : 'info',
      });
      if (!accepted || !active()) return;
      const toast = showToast({ type: 'loading', title: `${name} change in progress`, action: { label: 'Open Rust', to: '/runtime/rust' } });
      try {
        const operation: RustOperation = await apiClient.post(endpoint + '/apply', { plan_id: plan.plan_id, request_id: createRequestID() });
        notifications.track(operation, session, toast);
      } catch (cause) {
        if (notifications.session() !== session) removeToast(toast);
        else updateToast(toast, { type: 'error', title: 'Couldn’t start the Rust change', description: apiErrorMessage(cause, 'Review the change and try again.') });
      }
    } catch (cause) {
      if (active()) error.value = apiErrorMessage(cause, 'Couldn’t review the Rust change.');
    } finally { reviewing.value = false; }
  }

  return { status: notifications.snapshot, operation: notifications.operation, error, checking, reviewing, busy, refresh, check, change };
}
