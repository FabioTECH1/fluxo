import { computed, ref, onScopeDispose } from 'vue';
import type { Ref } from 'vue';
import { apiClient } from '../api/client';
import { useToast } from './useToast';
import { useConfirm } from './useConfirm';
import { apiErrorMessage } from '../utils/apiError';
import type { LaravelFeatureControl, LaravelFeatureId } from '../utils/laravelFeatures';

interface PHPFeatureContext {
  site: Ref<{ deployment_strategy?: string } | null>;
  fetchDaemons: () => Promise<unknown>;
  fetchCrons: () => Promise<unknown>;
  fetchSite: () => Promise<unknown>;
  refreshStatuses: () => void;
}

// PHP owns package-specific prompts, configuration and API actions. The shared
// card only consumes feature controls; it never chooses commands or eligibility.
export function useLaravelPHPFeatures(getSiteId: () => string, context: PHPFeatureContext) {
  const { site, fetchDaemons, fetchCrons, fetchSite, refreshStatuses } = context;
  const { addToast } = useToast();
  const { confirm } = useConfirm();

  let active = true;
  let generation = 0;
  let readSequence = 0;
  const captureSite = () => {
    const id = getSiteId(), currentGeneration = generation;
    return { id, current: () => active && id === getSiteId() && currentGeneration === generation };
  };
  onScopeDispose(() => { active = false; generation++; readSequence++; });
  const showNightwatchModal = ref(false);
  const nightwatchToken = ref('');
  const nightwatchToggling = ref(false);

  const siteUp = ref(true);
  const maintenanceToggling = ref(false);

  const schedulerEnabled = ref(false);
  const schedulerToggling = ref(false);
  const schedulerAvailable = ref(false);
  const nightwatchEnabled = ref(false);
  const nightwatchInstalled = ref(false);
  const nightwatchAvailable = ref(false);
  const horizonEnabled = ref(false);
  const horizonInstalled = ref(false);
  const horizonAvailable = ref(false);
  const horizonToggling = ref(false);
  const queueWorkerEnabled = ref(false);
  const queueWorkerAvailable = ref(false);
  const queueWorkerToggling = ref(false);
  const showQueueWorkerModal = ref(false);
  const customQueueWorkers = ref(0);
  const savedQueueWorkerConfig = ref<any>({});
  const octaneEnabled = ref(false);
  const octaneInstalled = ref(false);
  const octaneAvailable = ref(false);
  const octaneToggling = ref(false);
  const laravelDetected = ref(false);
  const laravelVersion = ref('');
  const maintenanceAvailable = ref(false);

  const reset = () => {
    generation++; readSequence++;
    showNightwatchModal.value = false;
    nightwatchToken.value = '';
    nightwatchToggling.value = false;
    siteUp.value = true;
    maintenanceToggling.value = false;
    schedulerEnabled.value = false;
    schedulerToggling.value = false;
    schedulerAvailable.value = false;
    nightwatchEnabled.value = false;
    nightwatchInstalled.value = false;
    nightwatchAvailable.value = false;
    horizonEnabled.value = false;
    horizonInstalled.value = false;
    horizonAvailable.value = false;
    horizonToggling.value = false;
    queueWorkerEnabled.value = false;
    queueWorkerAvailable.value = false;
    queueWorkerToggling.value = false;
    showQueueWorkerModal.value = false;
    customQueueWorkers.value = 0;
    savedQueueWorkerConfig.value = {};
    octaneEnabled.value = false;
    octaneInstalled.value = false;
    octaneAvailable.value = false;
    octaneToggling.value = false;
    laravelDetected.value = false;
    laravelVersion.value = '';
    maintenanceAvailable.value = false;
  };

  const missingPackageDescription = 'Package no longer detected. Disable to remove the managed process.';
  const showLaravelFeatures = computed(() => laravelDetected.value || schedulerEnabled.value || nightwatchEnabled.value || queueWorkerEnabled.value || horizonEnabled.value || octaneEnabled.value || !siteUp.value);
  const octaneDescription = computed(() => {
    if (!octaneInstalled.value && octaneEnabled.value) return missingPackageDescription;
    if (site.value?.deployment_strategy === 'zero-downtime') return 'Unavailable with zero-downtime deployments.';
    return '';
  });

  const fetchFeatures = async () => {
    const request = captureSite();
    if (!request.current()) return;
    const sequence = ++readSequence;
    try {
      const data = await apiClient.getSiteFeatures(request.id);
      if (!request.current() || sequence !== readSequence) return;
      laravelDetected.value = Boolean(data.laravel_detected);
      laravelVersion.value = data.laravel_version || '';
      schedulerEnabled.value = data.scheduler_enabled;
      schedulerAvailable.value = Boolean(data.scheduler_available);
      nightwatchEnabled.value = data.nightwatch_enabled;
      nightwatchInstalled.value = Boolean(data.nightwatch_installed);
      nightwatchAvailable.value = Boolean(data.nightwatch_available);
      horizonEnabled.value = data.horizon_enabled;
      horizonInstalled.value = Boolean(data.horizon_installed);
      horizonAvailable.value = Boolean(data.horizon_available);
      queueWorkerEnabled.value = Boolean(data.queue_worker_enabled);
      queueWorkerAvailable.value = Boolean(data.queue_worker_available);
      customQueueWorkers.value = Number(data.custom_queue_workers || 0);
      savedQueueWorkerConfig.value = data.queue_worker_config || {};
      octaneEnabled.value = data.octane_enabled;
      octaneInstalled.value = Boolean(data.octane_installed);
      octaneAvailable.value = Boolean(data.octane_available);
      maintenanceAvailable.value = Boolean(data.maintenance_available);
      siteUp.value = !data.in_maintenance;
    } catch (e) {}
  };

  const toggleScheduler = async () => {
    const request = captureSite();
    if (!request.current()) return;
    if (schedulerToggling.value) return;
    const enabling = !schedulerEnabled.value;
    if (enabling && !schedulerAvailable.value) {
      addToast('Laravel was not found in the active composer.lock', 'error');
      return;
    }
    schedulerToggling.value = true;
    try {
      const confirmed = await confirm({
        title: enabling ? 'Enable Scheduler' : 'Disable Scheduler',
        message: enabling ? 'Enable the Laravel Scheduler? Cron jobs will run on the defined schedule.' : 'Disable the Laravel Scheduler? Cron jobs will stop running.',
        confirmText: enabling ? 'Enable' : 'Disable',
        variant: enabling ? 'info' : 'danger'
      });
      if (!confirmed || !request.current()) return;
      readSequence++;
      await apiClient.toggleSiteScheduler(request.id, enabling);
      if (!request.current()) return;
      await Promise.allSettled([fetchFeatures(), fetchCrons()]);
    } catch (e: unknown) {
      if (!request.current()) return;
      addToast(apiErrorMessage(e, 'Failed to update Scheduler'), 'error');
    } finally {
      if (request.current()) schedulerToggling.value = false;
    }
  };

  const toggleNightwatch = async () => {
    const request = captureSite();
    if (!request.current()) return;
    if (nightwatchToggling.value) return;
    if (nightwatchEnabled.value) {
      nightwatchToggling.value = true;
      try {
        const confirmed = await confirm({
          title: 'Disable Nightwatch',
          message: 'Disable Nightwatch monitoring? The daemon and ingestion endpoint will be removed.',
          confirmText: 'Disable',
          variant: 'danger'
        });
        if (!confirmed || !request.current()) return;
        readSequence++;
        await apiClient.toggleSiteNightwatch(request.id, false);
        if (!request.current()) return;
        await Promise.allSettled([fetchFeatures(), fetchDaemons()]);
      } catch (e: unknown) {
          if (!request.current()) return;
        addToast(apiErrorMessage(e, 'Failed to disable Nightwatch'), 'error');
      } finally {
        if (request.current()) nightwatchToggling.value = false;
      }
    } else {
      if (!nightwatchAvailable.value) {
        addToast('laravel/nightwatch was not found in the active composer.lock', 'error');
        return;
      }
      showNightwatchModal.value = true;
    }
  };

  const enableNightwatch = async () => {
    const request = captureSite();
    if (!request.current()) return;
    const token = nightwatchToken.value.trim();
    if (!token || nightwatchToggling.value) return;
    nightwatchToggling.value = true;
    try {
      readSequence++;
      await apiClient.toggleSiteNightwatch(request.id, true, token);
      if (!request.current()) return;
      addToast('Nightwatch enabled', 'success');
      showNightwatchModal.value = false;
      nightwatchToken.value = '';
      await Promise.allSettled([fetchFeatures(), fetchDaemons()]);
    } catch (e: unknown) {
      if (!request.current()) return;
      addToast(apiErrorMessage(e, 'Failed to enable Nightwatch'), 'error');
    } finally {
      if (request.current()) nightwatchToggling.value = false;
    }
  };

  const openQueueWorkerModal = () => {
    showQueueWorkerModal.value = true;
  };

  const onQueueWorkerSaved = async () => {
    const request = captureSite();
    if (!request.current()) return;
    await Promise.allSettled([fetchFeatures(), fetchDaemons()]);
  };

  const toggleQueueWorker = async (enabled: boolean) => {
    const request = captureSite();
    if (!request.current()) return;
    if (enabled) {
      if (horizonEnabled.value) {
        addToast('Disable Horizon before enabling the standard queue worker', 'error');
        return;
      }
      openQueueWorkerModal();
      return;
    }

    const confirmed = await confirm({
      title: 'Disable Queue Worker',
      message: 'Disable the managed Laravel queue worker? Queued jobs will stop processing unless another worker is running.',
      confirmText: 'Disable',
      variant: 'danger',
    });
    if (!confirmed || !request.current()) return;
    queueWorkerToggling.value = true;
    try {
      readSequence++;
      await apiClient.toggleSiteQueueWorker(request.id, false);
      if (!request.current()) return;
      addToast('Queue Worker disabled', 'success');
      await Promise.allSettled([fetchFeatures(), fetchDaemons()]);
    } catch (e: any) {
      if (!request.current()) return;
      addToast(apiErrorMessage(e, 'Failed to disable Queue Worker'), 'error');
    } finally {
      if (request.current()) queueWorkerToggling.value = false;
    }
  };

  const toggleHorizon = async () => {
    const request = captureSite();
    if (!request.current()) return;
    const enabling = !horizonEnabled.value;
    if (enabling && !horizonAvailable.value) {
      addToast('laravel/horizon was not found in the active composer.lock', 'error');
      return;
    }
    const confirmed = await confirm({
      title: enabling ? 'Enable Horizon' : 'Disable Horizon',
      message: enabling
        ? queueWorkerEnabled.value
          ? 'Enable Laravel Horizon? Horizon will replace the standard Queue Worker. Fluxo will restore the worker automatically if Horizon cannot start.'
          : 'Enable Laravel Horizon? Fluxo will create a managed Horizon process and restart it gracefully after deployments.'
        : 'Disable Laravel Horizon? Fluxo will remove the managed process and deployment restart hook.',
      confirmText: enabling ? 'Enable' : 'Disable',
      variant: enabling ? 'info' : 'danger'
    });
    if (!confirmed || !request.current()) return;
    horizonToggling.value = true;
    try {
      readSequence++;
      await apiClient.toggleSiteHorizon(request.id, enabling);
      if (!request.current()) return;
      addToast(`Horizon ${enabling ? 'enabled' : 'disabled'}`, 'success');
      await Promise.allSettled([fetchFeatures(), fetchDaemons(), fetchSite()]);
    } catch (e: any) {
      if (!request.current()) return;
      addToast(apiErrorMessage(e, 'Failed to update Horizon'), 'error');
    } finally {
      if (request.current()) horizonToggling.value = false;
    }
  };

  const toggleOctane = async () => {
    const request = captureSite();
    if (!request.current()) return;
    const enabling = !octaneEnabled.value;
    if (enabling && !octaneInstalled.value) {
      addToast('laravel/octane was not found in the active composer.lock', 'error');
      return;
    }
    if (enabling && site.value?.deployment_strategy === 'zero-downtime') {
      addToast('Octane is unavailable with zero-downtime deployments', 'error');
      return;
    }
    const confirmed = await confirm({
      title: enabling ? 'Enable Octane' : 'Disable Octane',
      message: enabling ? 'Enable Laravel Octane? Fluxo will create an Octane daemon, proxy traffic to it, and add an Octane reload to the deployment script.' : 'Disable Laravel Octane? Fluxo will remove the daemon and restore normal PHP-FPM routing.',
      confirmText: enabling ? 'Enable' : 'Disable',
      variant: enabling ? 'info' : 'danger'
    });
    if (!confirmed || !request.current()) return;
    octaneToggling.value = true;
    try {
      readSequence++;
      await apiClient.toggleSiteOctane(request.id, enabling);
      if (!request.current()) return;
      addToast(`Octane ${enabling ? 'enabled' : 'disabled'}`, 'success');
      await Promise.allSettled([fetchFeatures(), fetchDaemons(), fetchSite()]);
    } catch (e: any) {
      if (!request.current()) return;
      addToast(apiErrorMessage(e, 'Failed to update Octane'), 'error');
    } finally {
      if (request.current()) octaneToggling.value = false;
    }
  };

  const toggleMaintenance = async () => {
    const request = captureSite();
    if (!request.current()) return;
    const enabling = siteUp.value;
    if (enabling && !maintenanceAvailable.value) {
      addToast('Laravel was not found in the active composer.lock', 'error');
      return;
    }
    const confirmed = await confirm({
      title: enabling ? 'Enable Maintenance Mode' : 'Disable Maintenance Mode',
      message: enabling ? 'Enable maintenance mode? The site will display a 503 page to visitors.' : 'Disable maintenance mode? The site will return to normal operation.',
      confirmText: enabling ? 'Enable' : 'Disable',
      variant: enabling ? 'danger' : 'info'
    });
    if (!confirmed || !request.current()) return;
    maintenanceToggling.value = true;
    try {
      readSequence++;
      await apiClient.toggleSiteMaintenance(request.id, enabling);
      if (!request.current()) return;
      siteUp.value = !enabling;
      refreshStatuses();
      addToast(`Site ${enabling ? 'put into maintenance mode' : 'brought back online'}`, 'success');
    } catch (e: any) {
      if (!request.current()) return;
      addToast(apiErrorMessage(e, 'Request failed'), 'error');
    } finally {
      if (request.current()) maintenanceToggling.value = false;
    }
  };


  const controls = computed<LaravelFeatureControl[]>(() => [
    { id: 'scheduler', label: 'Scheduler', enabled: schedulerEnabled.value, visible: schedulerAvailable.value || schedulerEnabled.value,
      description: !schedulerAvailable.value && schedulerEnabled.value ? missingPackageDescription : '',
      disabled: schedulerToggling.value || (!schedulerEnabled.value && !schedulerAvailable.value) },
    { id: 'nightwatch', label: 'Nightwatch', enabled: nightwatchEnabled.value, visible: nightwatchInstalled.value || nightwatchEnabled.value,
      description: !nightwatchInstalled.value && nightwatchEnabled.value ? missingPackageDescription : '',
      disabled: nightwatchToggling.value || (!nightwatchEnabled.value && !nightwatchAvailable.value) },
    { id: 'queueWorker', label: 'Queue Worker', enabled: queueWorkerEnabled.value, visible: queueWorkerAvailable.value || queueWorkerEnabled.value,
      description: '', disabled: queueWorkerToggling.value || horizonToggling.value || horizonEnabled.value },
    { id: 'horizon', label: 'Horizon', enabled: horizonEnabled.value, visible: horizonInstalled.value || horizonEnabled.value,
      description: !horizonInstalled.value && horizonEnabled.value ? missingPackageDescription : '',
      disabled: horizonToggling.value || queueWorkerToggling.value || (!horizonEnabled.value && !horizonAvailable.value) },
    { id: 'octane', label: 'Octane', enabled: octaneEnabled.value, visible: octaneInstalled.value || octaneEnabled.value,
      description: octaneDescription.value, disabled: octaneToggling.value || (!octaneEnabled.value && !octaneAvailable.value) },
    { id: 'maintenance', label: 'Maintenance mode', enabled: !siteUp.value, visible: maintenanceAvailable.value || !siteUp.value,
      description: !maintenanceAvailable.value && !siteUp.value ? missingPackageDescription : '',
      disabled: maintenanceToggling.value || (siteUp.value && !maintenanceAvailable.value) },
  ].filter(feature => feature.visible) as LaravelFeatureControl[]);

  const toggleFeature = (feature: LaravelFeatureId, enabled: boolean) => {
    switch (feature) {
      case 'scheduler': return toggleScheduler();
      case 'nightwatch': return toggleNightwatch();
      case 'queueWorker': return toggleQueueWorker(enabled);
      case 'horizon': return toggleHorizon();
      case 'octane': return toggleOctane();
      case 'maintenance': return toggleMaintenance();
    }
  };

  return { siteId: getSiteId, reset, controls, showLaravelFeatures, laravelDetected, laravelVersion, fetchFeatures, toggleFeature,
    showNightwatchModal, nightwatchToken, nightwatchToggling, enableNightwatch,
    showQueueWorkerModal, queueWorkerEnabled, savedQueueWorkerConfig, customQueueWorkers, onQueueWorkerSaved };
}
export type LaravelPHPFeatureController = ReturnType<typeof useLaravelPHPFeatures>;
