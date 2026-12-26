import { computed, effectScope, getCurrentInstance, onMounted, onScopeDispose, ref, watch, type App } from 'vue';
import { apiClient } from '../api/client';
import { apiErrorMessage } from '../utils/apiError';

const progressSteps = [
  { id: 'request', pending: 'Update request', active: 'Requesting update…', done: 'Update requested' },
  { id: 'verify', pending: 'Installer verification', active: 'Verifying installer…', done: 'Installer verified' },
  { id: 'install', pending: 'Update installation', active: 'Installing update…', done: 'Update installed' },
  { id: 'reconnect', pending: 'Dashboard connection', active: 'Reconnecting to Fluxo…', done: 'Dashboard reconnected' },
  { id: 'version', pending: 'Version check', active: 'Confirming installed version…', done: 'Installed version confirmed' },
] as const;

// The global banner and the cached System page share one session per dashboard.
const sessions = new WeakMap<App, ReturnType<typeof createSession>>();

function createSession() {
  const scope = effectScope(true);
  const updates = scope.run(createUpdates)!;
  return { scope, updates, consumers: 0, started: false };
}

export function usePanelUpdates() {
  const app = getCurrentInstance()!.appContext.app;
  const session = sessions.get(app) ?? createSession();
  sessions.set(app, session);
  session.consumers++;
  onMounted(() => {
    if (session.started) return;
    session.started = true;
    session.updates.initialize();
  });
  onScopeDispose(() => {
    if (--session.consumers) return;
    session.updates.dispose();
    session.scope.stop();
    sessions.delete(app);
  });
  return session.updates;
}

function createUpdates() {
  const checking = ref(false), checked = ref(false), checkedAt = ref('');
  const available = computed(() => !!releaseURL.value && !completed.value);
  const notesOpen = ref(false);
  const notes = ref<string[]>([]);
  const path = '/api/v1/panel-update';
  const dismissalKey = 'fluxo_dismissed_update_version';
  const visible = ref(false), open = ref(false), sending = ref(false), canUpdate = ref(false);
  const currentVersion = ref(''), latestVersion = ref(''), releaseURL = ref('');
  const password = ref(''), error = ref(''), phase = ref(''), detail = ref('');
  const secure = () => globalThis.location?.protocol === 'https:';
  const watching = computed(() => ['launch_unconfirmed', 'queued', 'verifying', 'installing', 'reconnecting', 'confirming'].includes(phase.value));
  const completed = computed(() => phase.value === 'completed');
  const failure = computed(() => ['incompatible', 'blocked', 'verification_failed', 'installation_failed', 'interrupted', 'unconfirmed'].includes(phase.value));
  const progressOpen = ref(false), updateFrom = ref(''), updateTo = ref('');
  const lastStage = ref(0);
  const schedulerWait = ref(false);
  const steps = computed(() => {
    const stage = completed.value ? progressSteps.length : lastStage.value;
    return progressSteps.map((step, i) => {
      const state = i < stage ? 'complete' : i > stage ? 'pending' : failure.value ? 'failed' : 'current';
      const activeLabel = step.id === 'install' && schedulerWait.value && phase.value !== 'installing'
        ? 'Waiting for scheduled tasks…'
        : step.active;
      return {
        id: step.id,
        label: state === 'complete' ? step.done : state === 'current' ? activeLabel : step.pending,
        state,
      };
    });
  });
  const message = computed(() => {
    switch (phase.value) {
      case 'launch_unconfirmed': return 'Checking whether the update started…';
      case 'incompatible': return 'This release needs the SSH installer. No update was applied.';
      case 'queued': return 'Preparing the Fluxo update…';
      case 'verifying': return schedulerWait.value ? 'Waiting for scheduled tasks to finish…' : 'Verifying the Fluxo installer…';
      case 'installing': return `Installing Fluxo v${latestVersion.value}. The dashboard may disconnect briefly.`;
      case 'confirming': return 'Confirming the installed version…';
      case 'reconnecting': return 'Reconnecting to Fluxo…';
      case 'completed': return `You’re now running Fluxo v${updateTo.value}.`;
      case 'verification_failed': return 'Could not verify the installer. No update was applied.';
      case 'blocked': return schedulerWait.value ? 'Scheduled tasks are still running. Try again in a minute.' : 'Server maintenance or a release change blocked the update. Review it again.';
      case 'interrupted': return `Fluxo could not confirm that setup for v${updateTo.value} finished. Check the service over SSH before retrying.`;
      case 'installation_failed': return `Fluxo v${updateTo.value} setup did not finish. Check /var/lib/fluxo-panel-update/last.log over SSH before retrying.`;
      case 'unconfirmed': return detail.value;
      default: return `Fluxo v${latestVersion.value} is available. Running v${currentVersion.value}.`;
    }
  });
  let timer: ReturnType<typeof setTimeout> | undefined;
  let disposed = false, disconnected = 0, operation = '';
  const pendingKey = 'fluxo_panel_update_id';
  function track(id: string, from: string, target: string) {
    operation = id;
    updateFrom.value = from;
    updateTo.value = target;
    if (!currentVersion.value) currentVersion.value = from;
    if (!latestVersion.value) latestVersion.value = target;
    progressOpen.value = true;
    notesOpen.value = open.value = false;
    try { sessionStorage.setItem(pendingKey, id); } catch { /* Server status still survives reload. */ }
  }
  function forgetOperation() {
    operation = '';
    try { sessionStorage.removeItem(pendingKey); } catch { /* Storage unavailable. */ }
  }
  function closeProgress() {
    progressOpen.value = false;
    forgetOperation();
    if (!checked.value && !completed.value && !checking.value) void check();
  }
  function retryStatus() {
    disconnected = 0;
    phase.value = 'reconnecting';
    void readStatus();
  }
  function refresh() { closeProgress(); window.location.reload(); }
  watch(open, value => { if (!value) { password.value = ''; error.value = ''; } });
  function dismiss() {
    visible.value = false;
    try { localStorage.setItem(dismissalKey, latestVersion.value); } catch { /* Session only. */ }
  }
  function poll() {
    if (!disposed && watching.value) timer = setTimeout(readStatus, 3000);
  }
  async function readStatus() {
    if (disposed) return;
    try {
      const result = await apiClient.get(path, { useCache: false, bypassCache: true });
      if (disposed) return;
      if (!result?.phase) throw new Error();
      if (operation && result.id !== operation) {
        forgetOperation();
        progressOpen.value = false;
        phase.value = '';
        lastStage.value = 0;
      }
      schedulerWait.value = result.scheduler_wait === true;
      if (operation || ['queued', 'verifying', 'installing'].includes(result.phase)) {
        track(result.id, result.from, result.target);
        if (result.phase === 'installing' || result.phase === 'installation_failed' || schedulerWait.value) lastStage.value = 2;
        else if (['queued','verifying','verification_failed','incompatible'].includes(result.phase)) lastStage.value = 1;
        else if (result.phase === 'blocked') lastStage.value = 2;
      }
      canUpdate.value = secure() && !!releaseURL.value;
      if (result.phase === 'idle') {
        if (!checked.value && !checking.value) void check();
        return;
      }
      if (result.phase === 'completed') {
        if (operation) {
          lastStage.value = 4;
          phase.value = 'confirming';
        }
        const running = await apiClient.getVersion();
        if (disposed) return;
        if (running.version === result.target) {
          if (operation) { phase.value = 'completed'; currentVersion.value = running.version; checked.value = true; }
          return;
        }
        if (!operation && running.version !== result.from) return;
        detail.value = 'The running Fluxo version differs from the last update. Review the installed version before retrying.';
        phase.value = 'unconfirmed';
      } else {
        if (result.target !== latestVersion.value && releaseURL.value) {
          if (operation) releaseURL.value = '';
          else if (['incompatible', 'blocked', 'verification_failed'].includes(result.phase)
            || (currentVersion.value !== result.target && currentVersion.value !== result.from)) {
            phase.value = '';
            return;
          }
        }
        updateTo.value = result.target;
        phase.value = result.phase;
      }
      disconnected = 0;
      if (watching.value) {
        latestVersion.value = result.target;
        operation = result.id;
      } else {
        if (!progressOpen.value) forgetOperation();
        if (result.phase === 'incompatible' && result.target === latestVersion.value) canUpdate.value = false;
      }
      visible.value = true;
    } catch {
      if (!operation) {
        if (checking.value && secure() && releaseURL.value) {
          phase.value = 'unconfirmed';
          detail.value = 'Couldn’t confirm the update status. Try checking again.';
        }
        return;
      }
      // Show the connection status while keeping the last reported update step.
      phase.value = 'reconnecting';
      if (++disconnected >= 40) {
        phase.value = 'unconfirmed';
        detail.value = 'Could not confirm the update. Refresh the dashboard or check the update log over SSH.';
        canUpdate.value = false;
      }
    } finally { poll(); }
  }
  async function start() {
    if (!secure() || sending.value || !password.value || watching.value || !canUpdate.value) return;
    sending.value = true;
    error.value = '';
    try {
      const result = await apiClient.post(path, { target: latestVersion.value, password: password.value });
      if (disposed) return;
      if (!result?.id || !['queued','launch_unconfirmed'].includes(result.phase)) throw new Error('Could not confirm the update request.');
      track(result.id, currentVersion.value, latestVersion.value);
      lastStage.value = result.phase === 'queued' ? 1 : 0;
      phase.value = result.phase;
      open.value = false;
      poll();
    } catch (e) {
      error.value = apiErrorMessage(e, 'Check the update status before retrying.');
      await readStatus();
      if (watching.value) open.value = false;
    } finally {
      password.value = '';
      sending.value = false;
    }
  }
  async function review() {
    if (checking.value || watching.value || sending.value || !canUpdate.value) return;
    await check(true);
    if (!disposed && checked.value && available.value && canUpdate.value && !watching.value) open.value = true;
  }
  async function check(manual = false) {
    if (checking.value || watching.value || sending.value) return;
    if (completed.value) phase.value = '';
    checking.value = true;
    const wasVisible = visible.value;
    const status = await apiClient.getUpdateStatus(manual).catch(() => null);
    if (disposed) return;
    currentVersion.value = status?.current_version || currentVersion.value;
    checked.value = !!status?.check_available;
    checkedAt.value = status?.checked_at ? new Date(status.checked_at).toLocaleString(undefined, {dateStyle:'medium', timeStyle:'short'}) : '';
    canUpdate.value = false;
    releaseURL.value = '';
    visible.value = false;
    if (checked.value && status.update_available && status.current_version && status.latest_version && status.release_url) {
      latestVersion.value = status.latest_version;
      releaseURL.value = status.release_url;
      notes.value = (status.release_notes || '').split('\n').map((line: string) => line.trim()).filter(Boolean);
      visible.value = true;
      try { visible.value = localStorage.getItem(dismissalKey) !== latestVersion.value; } catch { /* Session only. */ }
    }
    if (manual && wasVisible && !checked.value) {
      phase.value = 'unconfirmed';
      detail.value = 'Couldn’t check for updates. Try again from Settings → System.';
      visible.value = true;
    } else if (phase.value === 'unconfirmed') phase.value = '';
    await readStatus();
    checking.value = false;
  }
  function initialize() {
    try { operation = sessionStorage.getItem(pendingKey) || ''; } catch { /* Storage unavailable. */ }
    if (operation) {
      phase.value = 'reconnecting';
      progressOpen.value = true;
      void readStatus();
    } else void check();
  }
  function dispose() {
    disposed = true;
    clearTimeout(timer);
    password.value = '';
  }
  return {
    initialize, dispose, progressOpen, completed, failure, watching, closeProgress, updateFrom, updateTo,
    message, steps, refresh, phase, retryStatus, canUpdate, review, visible, releaseURL, checking, notesOpen,
    latestVersion, dismiss, notes, open, sending, password, start, currentVersion, error, checked, available,
    checkedAt, check, secure,
  };

}
