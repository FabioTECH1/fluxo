import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import * as vue from 'vue';
import { createRouter, createMemoryHistory, RouterView } from 'vue-router';
import { load, component, host, box, settle } from './helpers/componentHarness.mjs';
import { loadVue } from './helpers/loadVue.mjs';

const source = await readFile(new URL('../src/composables/useLaravelPHPFeatures.ts', import.meta.url), 'utf8');
const goCompilerFixture = JSON.parse(await readFile(new URL('./fixtures/go-toolchain.json', import.meta.url)));
const goCreationInfo = (status=goCompilerFixture.status, enabled=true) => ({
  ...goCompilerFixture.info, create_enabled:enabled,
  compilers:[...(status.default_source==='managed'?[]:[{version:status.default_version,source:status.default_source,default:true,ready:true}]),
    ...status.installed.map(item=>({version:item.release.version,source:'managed',ready:!item.needs_attention,default:status.default_source==='managed'&&status.default_version===item.release.version}))],
});
const core = () => ({ laravel_detected: true, laravel_version: 'v12.2.0', scheduler_available: true,
  queue_worker_available: true, maintenance_available: true, scheduler_enabled: false,
  queue_worker_enabled: false, in_maintenance: false, nightwatch_enabled: false,
  horizon_enabled: false, octane_enabled: false });
const nativeSettings=(connection,extra={})=>({connection,queues:'',concurrency:1,sleep_seconds:3,max_jobs:0,max_time_seconds:0,...extra});
const deferred = () => { let resolve, reject; const promise = new Promise((a, b) => { resolve = a; reject = b; }); return { promise, resolve, reject }; };
const appButton = { props:['disabled','loading','to'], emits:['click'], setup:(props,{slots,emit})=>()=>vue.h(props.to?'a':'button',{href:props.to,disabled:props.disabled||props.loading,onClick:()=>emit('click')},slots.default?.()) };
const queueModalShell={props:['modelValue','confirmDisabled','loading','title','confirmText'],emits:['submit'],setup:(p,{slots,emit})=>()=>p.modelValue?vue.h('section',{'data-queue-modal':true},[p.title,slots.default?.(),vue.h('button',{'data-start-worker':true,disabled:p.confirmDisabled||p.loading,onClick:()=>emit('submit')},p.confirmText)]):null};
async function queueModal(api,toasts=[]) {
  return component('components/QueueWorkerModal.vue',{
    '../api/client':{apiClient:api},'../composables/useToast':{useToast:()=>({addToast:(...args)=>toasts.push(args)})},
    './BaseModal.vue':queueModalShell,'./FormGroup.vue':box,'./ToggleSwitch.vue':box,'./AppButton.vue':appButton,
  });
}

async function fixture(t, initial = core()) {
  let id = '4', state = { ...initial }, approval = true;
  const calls = [], confirmations = [], toasts = [], refreshes = [];
  const site = vue.ref({ id: 4, app_type: 'laravel', deployment_strategy: 'standard' });
  const api = { getSiteFeatures: async key => { calls.push(['read', key]); return { ...state }; } };
  for (const [method, field] of [['Scheduler', 'scheduler_enabled'], ['Nightwatch', 'nightwatch_enabled'],
    ['Horizon', 'horizon_enabled'], ['QueueWorker', 'queue_worker_enabled'], ['Octane', 'octane_enabled'], ['Maintenance', 'in_maintenance']]) {
    api['toggleSite' + method] = async (...args) => { calls.push([method, ...args]); state[field] = args[1]; };
  }
  const mod = await load(source, {
    '../api/client': { apiClient: api },
    './useToast': { useToast: () => ({ addToast: (...args) => toasts.push(args) }) },
    './useConfirm': { useConfirm: () => ({ confirm: async options => { confirmations.push(options); return approval; } }) },
  });
  const context = { site, fetchDaemons: async () => refreshes.push('daemons'), fetchCrons: async () => refreshes.push('crons'),
    fetchSite: async () => refreshes.push('site'), refreshStatuses: () => refreshes.push('statuses') };
  const scope = vue.effectScope(); const flow = scope.run(() => mod.useLaravelPHPFeatures(() => id, context));
  t.after(() => scope.stop());
  return { flow, mod, api, calls, confirmations, toasts, refreshes, site, scope,
    state: value => { state = value; }, approve: value => { approval = value; },
    siteId: value => { id = value; flow.reset(); } };
}
const control = (f, id) => f.flow.controls.value.find(row => row.id === id);

test('Go edits application commands and shows its managed lifecycle alongside PHP and Node', async t => {
  const siteTypes = { 7: 'laravel-go', 8: 'laravel', 9: 'node', 10: 'laravel-rust' };
  const saved = [];
  const api = {
    getSite: async id => ({ app_type: siteTypes[id], deploy_script_mode: 'managed', node_mode: 'server', db_engine: 'postgres' }),
    getSiteFeatures: async id => ({ queue_worker_enabled: id !== '9' }),
    updateSite: async (...args) => saved.push(args),
  };
  const editor = {
    props: ['modelValue', 'placeholder'],
    emits: ['update:modelValue'],
    setup: (props, { emit }) => () => vue.h('textarea', {
      value: props.modelValue, placeholder: props.placeholder,
      onInput: event => emit('update:modelValue', event.target.value),
    }),
  };
  const Deployments = await component('views/site/SiteSettingsDeployments.vue', {
    ...Object.fromEntries(await Promise.all([
      'laravelgo/compile.sh', 'laravelgo/application_helpers.sh', 'laravelrust/application_helpers.sh',
    ].map(async file => [
      `../../../../internal/services/${file}?raw`,
      await readFile(new URL(`../../internal/services/${file}`, import.meta.url), 'utf8'),
    ]))),
    '../../api/client': { apiClient: api },
    '../../composables/useToast': { useToast: () => ({ addToast() {}, showToast() {}, updateToast() {} }) },
    '../../composables/useConfirm': { useConfirm: () => ({ confirm: async () => true }) },
    '../../components/ScriptEditor.vue': editor,
    '../../components/StatusBadge.vue': box,
    '../../components/ToggleSwitch.vue': box,
    '../../stores/site': { useSiteStore: () => ({ fetchSite: async () => {} }) },
  });
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/sites/:id/deployments', component: Deployments }] });
  await router.push('/sites/7/deployments');
  const h = host();
  const app = h.renderer.createApp({ setup: () => () => vue.h(RouterView) });
  app.use(router);
  app.mount(h.root);
  t.after(() => app.unmount());
  await settle();

  const textarea = () => h.find(node => node.type === 'textarea');
  assert.match(textarea().props.placeholder, /FLUXO_GO_COMPILER.* build/);
  assert.match(textarea().props.placeholder, /fluxo_build_frontend[\s\S]*fluxo_compile Go[\s\S]*fluxo_stage_release/);
  assert.match(h.text(), /Show helper commands[\s\S]*npm ci --omit=dev/);
  assert.doesNotMatch(textarea().props.placeholder, /composer|artisan/i);
  assert.match(h.text(), /Deployments are limited to 15 minutes/);
  assert.match(h.text(), /Check and activate artifact/);
  assert.match(h.text(), /Laravel Go queue worker/);
  assert.match(h.text(), /Restore the previous artifact/);
  textarea().props.onInput({ target: { value: 'npm run build' } });
  await settle();
  h.button('Save settings').props.onClick();
  await settle();
  assert.equal(saved[0][0], '7');
  assert.equal(saved[0][1].deploy_script, 'npm run build');

  await router.push('/sites/8/deployments');
  await settle();
  assert.match(textarea().props.placeholder, /artisan migrate --force/);
  assert.match(h.text(), /artisan queue:restart/);
  assert.doesNotMatch(h.text(), /Show helper commands/);
  await router.push('/sites/9/deployments');
  await settle();
  assert.match(textarea().props.placeholder, /FLUXO_NODE_BUILD_COMMAND/);
  assert.match(h.text(), /Restart managed Node.js service/);
  await router.push('/sites/10/deployments');
  await settle();
  assert.match(textarea().props.placeholder, /fluxo_compile Rust.*--release --locked --quiet/);
  assert.match(h.text(), /Show helper commands[\s\S]*laravel-rust-copy-assets/);
});

test('PHP core and optional package visibility retain their existing contract', async t => {
  const f = await fixture(t); await f.flow.fetchFeatures();
  assert.equal(f.flow.showLaravelFeatures.value, true);
  assert.deepEqual(f.flow.controls.value.map(row => row.label), ['Scheduler', 'Queue Worker', 'Maintenance mode']);
  f.state({ ...core(), nightwatch_installed: true, nightwatch_available: true, horizon_installed: true,
    horizon_available: true, octane_installed: true, octane_available: true });
  await f.flow.fetchFeatures();
  assert.deepEqual(f.flow.controls.value.map(row => row.label), ['Scheduler', 'Nightwatch', 'Queue Worker', 'Horizon', 'Octane', 'Maintenance mode']);
  assert.ok(f.flow.controls.value.every(row => !row.enabled && !row.disabled));
  f.state({}); await f.flow.fetchFeatures();
  assert.equal(f.flow.showLaravelFeatures.value, false); assert.equal(f.flow.controls.value.length, 0);
});

test('removed packages leave enabled features manageable; Octane strategy and Horizon exclusion remain', async t => {
  const f = await fixture(t, { scheduler_enabled: true, nightwatch_enabled: true, horizon_enabled: true,
    queue_worker_enabled: true, octane_enabled: true, in_maintenance: true });
  await f.flow.fetchFeatures();
  assert.equal(f.flow.controls.value.length, 6);
  for (const row of f.flow.controls.value.filter(row => row.id !== 'queueWorker')) {
    assert.equal(row.enabled, true); assert.equal(row.disabled, false);
    assert.match(row.description, /Package no longer detected/);
  }
  assert.equal(control(f, 'queueWorker').disabled, true);
  await f.flow.toggleFeature('queueWorker', true);
  assert.match(f.toasts.at(-1)[0], /Disable Horizon/);
  assert.equal(f.flow.showQueueWorkerModal.value, false);
  f.site.value.deployment_strategy = 'zero-downtime';
  f.state({ ...core(), octane_installed: true, octane_available: false }); await f.flow.fetchFeatures();
  assert.equal(control(f, 'octane').disabled, true);
  assert.match(control(f, 'octane').description, /zero-downtime/);
  await f.flow.toggleFeature('octane', true);
  assert.equal(f.calls.some(row => row[0] === 'Octane'), false);
});

test('confirmed PHP actions keep their API payloads, refresh hooks and cancellation behavior', async t => {
  const f = await fixture(t, { ...core(), horizon_installed: true, horizon_available: true, octane_installed: true, octane_available: true });
  await f.flow.fetchFeatures(); f.approve(false);
  for (const key of ['scheduler', 'horizon', 'octane', 'maintenance', 'queueWorker']) await f.flow.toggleFeature(key, false);
  assert.deepEqual(f.calls.filter(row => row[0] !== 'read'), []);
  f.approve(true);
  for (const key of ['scheduler', 'horizon', 'octane', 'maintenance']) await f.flow.toggleFeature(key, true);
  assert.deepEqual(f.calls.filter(row => row[0] !== 'read'), [['Scheduler', '4', true], ['Horizon', '4', true], ['Octane', '4', true], ['Maintenance', '4', true]]);
  assert.ok(f.refreshes.includes('crons') && f.refreshes.includes('daemons') && f.refreshes.includes('site') && f.refreshes.includes('statuses'));
  assert.equal(control(f, 'maintenance').enabled, true);
  assert.match(f.confirmations.find(c => c.title === 'Enable Octane').message, /PHP-FPM|proxy traffic/);
});

test('Nightwatch token modal and queue configuration retain PHP-specific behavior', async t => {
  const f = await fixture(t, { ...core(), nightwatch_installed: true, nightwatch_available: true,
    queue_worker_config: { connection: 'redis', processes: 2 }, custom_queue_workers: 3 });
  await f.flow.fetchFeatures(); await f.flow.toggleFeature('nightwatch', true);
  assert.equal(f.flow.showNightwatchModal.value, true);
  assert.equal(f.calls.some(row => row[0] === 'Nightwatch'), false);
  f.flow.nightwatchToken.value = '  local-test-token  '; await f.flow.enableNightwatch();
  assert.deepEqual(f.calls.find(row => row[0] === 'Nightwatch'), ['Nightwatch', '4', true, 'local-test-token']);
  assert.equal(f.flow.nightwatchToken.value, ''); assert.equal(f.flow.showNightwatchModal.value, false);
  await f.flow.toggleFeature('nightwatch', false);
  assert.deepEqual(f.calls.filter(row => row[0] === 'Nightwatch').at(-1), ['Nightwatch', '4', false]);
  await f.flow.toggleFeature('queueWorker', true);
  assert.equal(f.flow.showQueueWorkerModal.value, true);
  assert.deepEqual(f.flow.savedQueueWorkerConfig.value, { connection: 'redis', processes: 2 });
  assert.equal(f.flow.customQueueWorkers.value, 3);
  assert.equal(f.calls.some(row => row[0] === 'QueueWorker'), false, 'enabling still requires the existing configuration dialog');
  await f.flow.toggleFeature('queueWorker', false);
  assert.deepEqual(f.calls.find(row => row[0] === 'QueueWorker'), ['QueueWorker', '4', false]);
});

test('failed reads and mutations do not invent a successful feature state', async t => {
  const f = await fixture(t); await f.flow.fetchFeatures();
  f.api.getSiteFeatures = async () => { throw Error('Status unavailable'); };
  await f.flow.fetchFeatures(); assert.equal(control(f, 'scheduler').enabled, false);
  f.api.toggleSiteScheduler = async () => { throw Error('Scheduler publication pending'); };
  await f.flow.toggleFeature('scheduler', true);
  assert.equal(control(f, 'scheduler').enabled, false); assert.equal(control(f, 'scheduler').disabled, false);
  assert.match(f.toasts.at(-1)[0], /Scheduler publication pending/);
});

test('late reads, route changes and disposed confirmations cannot update or mutate a different site', async t => {
  const f = await fixture(t); await f.flow.fetchFeatures();
  const oldRead = deferred(); f.api.getSiteFeatures = () => oldRead.promise;
  const pendingRead = f.flow.fetchFeatures(); f.siteId('5');
  f.api.getSiteFeatures = async () => ({}); await f.flow.fetchFeatures();
  oldRead.resolve(core()); await pendingRead;
  assert.equal(f.flow.showLaravelFeatures.value, false);
  f.state(core()); f.api.getSiteFeatures = async () => core(); await f.flow.fetchFeatures();
  const confirmation = deferred(); f.approve(confirmation.promise);
  const pending = f.flow.toggleFeature('scheduler', true); f.siteId('6'); confirmation.resolve(true); await pending;
  assert.equal(f.calls.some(row => row[0] === 'Scheduler'), false);
  await f.flow.fetchFeatures(); const second = deferred(); f.approve(second.promise);
  const disposed = f.flow.toggleFeature('scheduler', true); f.scope.stop(); second.resolve(true); await disposed;
  assert.equal(f.calls.some(row => row[0] === 'Scheduler'), false);
});

test('shared card renders actual switches and delegates feature actions without PHP knowledge', async t => {
  const Toggle = (await import(await loadVue(new URL('../src/components/ToggleSwitch.vue', import.meta.url)))).default;
  const Card = await component('components/LaravelFeaturesCard.vue', { './ToggleSwitch.vue': Toggle, './AppButton.vue': appButton });
  const events = [], features = [{ id: 'scheduler', label: 'Scheduler', enabled: false, disabled: false, description: '' },
    { id: 'horizon', label: 'Horizon', enabled: true, disabled: true, description: 'Waiting for current action' }];
  const h = host(), app = h.renderer.createApp(Card, { features, onToggle: (...args) => events.push(args) });
  app.mount(h.root); t.after(() => app.unmount());
  const switches = h.all().filter(n => n.props.role === 'switch'); assert.equal(switches.length, 2);
  assert.equal(switches[0].props['aria-checked'], false); assert.equal(switches[1].props.disabled, true);
  switches[0].props.onClick(); await settle(); assert.deepEqual(events, [['scheduler', true]]);
  assert.match(h.text(), /Laravel Features.*Scheduler.*Horizon/);
});

test('actual overview uses the extracted PHP controller and resets it when switching to a non-Laravel site', async t => {
  const f = await fixture(t), api = f.api;
  api.getSiteFeatures = async id => id === '4' ? core() : {};
  api.getSite = async id => ({ id: Number(id), domain: `site${id}.test`, app_type: id === '4' ? 'laravel' : 'node' });
  api.getSiteDeployments = async () => ({ data: [] }); api.getSiteDaemons = async () => [];
  api.getSiteCrons = async () => []; api.getSiteActivity = async () => ({ items: [] }); api.getMetrics = async () => ({});
  const Toggle = (await import(await loadVue(new URL('../src/components/ToggleSwitch.vue', import.meta.url)))).default;
  const Card = await component('components/LaravelFeaturesCard.vue', { './ToggleSwitch.vue': Toggle, './AppButton.vue': appButton });
  const PHP = await component('components/LaravelPHPFeatures.vue', { './LaravelFeaturesCard.vue': Card, './QueueWorkerModal.vue': box });
  const Overview = await component('views/site/SiteOverview.vue', {
    '../../api/client': { apiClient: api }, '../../composables/useLaravelPHPFeatures': f.mod,
    '../../composables/useToast': { useToast: () => ({ addToast() {} }) },
    '../../composables/useWebSocket': { useWebSocket: () => ({ logs: vue.ref([]), connect() {}, disconnect() {} }) },
    '../../components/StickySection.vue': box, '../../components/WordPressCronCard.vue': box,
    '../../components/LaravelGoFeatures.vue': { render: () => null }, '../../components/LaravelPHPFeatures.vue': PHP, '../../components/SkeletonLoader.vue': box,
    '../../components/StatusBadge.vue': box, '../AddDaemonModal.vue': box, '../AddCronModal.vue': box,
  });
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/sites/:id/overview', component: Overview }] });
  await router.push('/sites/4/overview'); const h = host();
  const app = h.renderer.createApp({ setup: () => () => vue.h(RouterView) }); app.use(router); app.mount(h.root); t.after(() => app.unmount());
  await settle(); assert.match(h.text(), /Laravel v12.2.0/); assert.match(h.text(), /Laravel \(PHP\) Features/);
  const scheduler = h.find(n => n.props.role === 'switch' && n.props['aria-checked'] === false);
  scheduler.props.onClick(); await settle(); assert.deepEqual(f.calls.find(row => row[0] === 'Scheduler'), ['Scheduler', '4', true]);
  await router.push('/sites/5/overview'); await settle();
  assert.doesNotMatch(h.text(), /Laravel \(PHP\) Features|Laravel v12.2.0/);
});

test('Go maintenance updates the site header without a reload', async t => {
  const staleHeader = deferred();
  let inMaintenance = false;
  let holdInitialHeaderRead = true;
  let rejectToggle = false;
  const site = { id: 7, domain: 'go.test', app_type: 'laravel-go' };
  const api = {
    getSite: async () => site,
    getSiteFeatures: async (_id, bypassCache) =>
      holdInitialHeaderRead && !bypassCache
        ? staleHeader.promise
        : { ...core(), in_maintenance: inMaintenance },
    toggleSiteMaintenance: async (id, enabled) => {
      assert.equal(id, '7');
      if (rejectToggle) throw new Error('Maintenance command failed');
      inMaintenance = enabled;
      holdInitialHeaderRead = false;
    },
    getSiteDeployments: async () => ({ data: [] }),
    getSiteDaemons: async () => [],
    getSiteCrons: async () => [],
    getSiteActivity: async () => ({ items: [] }),
    getMetrics: async () => ({}),
  };
  const toast = { useToast: () => ({ addToast() {} }) };
  const confirmation = { useConfirm: () => ({ confirm: async () => true }) };
  const Toggle = (await import(await loadVue(new URL('../src/components/ToggleSwitch.vue', import.meta.url)))).default;
  const Card = await component('components/LaravelFeaturesCard.vue', {
    './ToggleSwitch.vue': Toggle, './AppButton.vue': appButton,
  });
  const Go = await component('components/LaravelGoFeatures.vue', {
    '../api/client': { apiClient: api }, './LaravelFeaturesCard.vue': Card,
    './SkeletonLoader.vue': box, './QueueWorkerModal.vue': box,
    '../composables/useToast': toast, '../composables/useConfirm': confirmation,
  });
  const php = await load(source, {
    '../api/client': { apiClient: api },
    './useToast': toast, './useConfirm': confirmation,
  });
  const Overview = await component('views/site/SiteOverview.vue', {
    '../../api/client': { apiClient: api },
    '../../composables/useLaravelPHPFeatures': php,
    '../../composables/useToast': toast,
    '../../composables/useWebSocket': { useWebSocket: () => ({ logs: vue.ref([]), connect() {}, disconnect() {} }) },
    '../../components/StickySection.vue': box, '../../components/WordPressCronCard.vue': box,
    '../../components/LaravelGoFeatures.vue': Go, '../../components/LaravelPHPFeatures.vue': box,
    '../../components/SkeletonLoader.vue': box, '../../components/StatusBadge.vue': box,
    '../AddDaemonModal.vue': box, '../AddCronModal.vue': box,
  });
  const Dashboard = await component('views/SiteDashboard.vue', {
    pinia: { storeToRefs: store => store },
    '../api/client': { apiClient: api },
    '../stores/site': { useSiteStore: () => ({ activeSite: vue.ref(site), fetchSite: api.getSite }) },
    '../stores/deployments': { useDeploymentsStore: () => ({
      deploying: vue.ref(false), latestStatus: vue.ref(''), deploySignal: vue.ref(0), unresolvedFailure: vue.ref(null),
    }) },
    '../composables/useConfirm': confirmation,
    '../components/AppButton.vue': box, '../components/PersistentFailureBanner.vue': box, '../components/SiteSwitcher.vue': box,
  });
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{
      path: '/sites/:id', component: Dashboard, children: [
        { path: 'overview', component: Overview },
        { path: ':section', component: box },
      ],
    }],
  });
  await router.push('/sites/7/overview');
  const h = host();
  const app = h.renderer.createApp({ render: () => vue.h(RouterView) });
  app.use(router);
  app.mount(h.root);
  t.after(() => app.unmount());
  await settle();

  const badge = label => h.find(node => node.type === '#text' && node.text.trim() === label);
  const toggleMaintenance = async () => {
    h.find(node => node.props.role === 'switch' && node.props['aria-label'] === 'Maintenance mode').props.onClick();
    await settle();
  };

  assert.ok(badge('Active'));
  await toggleMaintenance();
  assert.ok(badge('Maintenance'), 'the header updates when the Go toggle succeeds');

  staleHeader.resolve({ in_maintenance: false });
  await settle();
  assert.ok(badge('Maintenance'), 'an older status response cannot undo the change');

  rejectToggle = true;
  await toggleMaintenance();
  assert.ok(badge('Maintenance'), 'a failed toggle preserves the header state');

  rejectToggle = false;
  await toggleMaintenance();
  assert.ok(badge('Active'), 'disabling maintenance restores the Active badge');
  assert.equal(router.currentRoute.value.path, '/sites/7/overview');
});

async function goFixture(t, initial = core(), rust = false, options = {}) {
  let features = {queue_connection:'database',...initial}, approval = true;
  const calls = [], confirmations = [], toasts = [], changed = [];
  const props = vue.reactive({siteId:'7',deploymentStatus:'success',...options.props});
  const visible = vue.ref(true);
  const api = {getSiteFeatures:async id=>{calls.push(['read',id]);return {...features};}};
  for (const [method,field] of [['Scheduler','scheduler_enabled'],['QueueWorker','queue_worker_enabled'],['Maintenance','in_maintenance']]) {
    api['toggleSite'+method]=async(...args)=>{calls.push([method,...args]);features[field]=args[1];};
  }
  const Toggle = (await import(await loadVue(new URL('../src/components/ToggleSwitch.vue', import.meta.url)))).default;
  const Card = await component('components/LaravelFeaturesCard.vue', { './ToggleSwitch.vue': Toggle, './AppButton.vue': appButton });
  const Queue=await queueModal(api,toasts);
  const Go = await component('components/LaravelGoFeatures.vue', {
    '../api/client':{apiClient:api},'./LaravelFeaturesCard.vue':Card,'./SkeletonLoader.vue':box,'./QueueWorkerModal.vue':Queue,
    '../composables/useConfirm':{useConfirm:()=>({confirm:async options=>{confirmations.push(options);return approval;}})},
    '../composables/useToast':{useToast:()=>({addToast:(...args)=>toasts.push(args)})},
  });
  const h=host(),app=h.renderer.createApp({render:()=>visible.value?vue.h(Go,{...props,rust,onChanged:()=>changed.push(props.siteId)}):null});
  app.mount(h.root);t.after(()=>app.unmount());await settle();
  const switches=()=>h.all().filter(n=>n.props.role==='switch');
  return {h,api,props,visible,Card,switches,calls,confirmations,toasts,changed,
    saveQueue:async()=>{h.find(n=>n.props['data-start-worker']).props.onClick();await settle();},
    approve:value=>{approval=value;},state:value=>{features=value;}};
}

test('Go uses the shared switches and sends native feature requests after confirmation', async t => {
  const f = await goFixture(t, {
    maintenance_available: true, in_maintenance: false,
    queue_worker_available: true, queue_worker_enabled: false,
    scheduler_available: false, scheduler_enabled: false,
    horizon_available: true, nightwatch_available: true, octane_available: true,
  });
  assert.equal(f.switches().length, 2);
  assert.doesNotMatch(f.h.text(), /Scheduler|Horizon|Nightwatch|Octane/);
  f.switches()[0].props.onClick();
  await settle();
  await f.saveQueue();
  f.switches()[1].props.onClick();
  await settle();
  assert.deepEqual(f.calls.filter(([kind])=>kind!=='read'), [['QueueWorker', '7', true, nativeSettings('database')], ['Maintenance', '7', true]]);
  assert.equal(f.switches()[0].props['aria-checked'], true);
  assert.equal(f.switches()[1].props['aria-checked'], true);
  assert.equal(f.confirmations.length,1);
  assert.equal(f.confirmations[0].variant,'danger');
  assert.ok(f.toasts.every(([,type])=>type==='success'));
});

test('Go and PHP render identical core feature rows without routine helper text',async t=>{
  const php=await fixture(t);await php.flow.fetchFeatures();
  const go=await goFixture(t);
  const PHP=await component('components/LaravelPHPFeatures.vue',{'./LaravelFeaturesCard.vue':go.Card,'./QueueWorkerModal.vue':box});
  const h=host(),app=h.renderer.createApp(PHP,{controller:php.flow});app.mount(h.root);t.after(()=>app.unmount());await settle();
  assert.match(go.h.text(), /Laravel \(Go\) Features/);
  assert.match(h.text(), /Laravel \(PHP\) Features/);
  assert.equal(go.h.text().replace('Laravel (Go) Features', ''),h.text().replace('Laravel (PHP) Features', ''));
  assert.doesNotMatch(go.h.text(),/Run scheduled tasks|Run one worker|Show a maintenance page|Deploy the app/);
  const rows=render=>render.all().filter(n=>n.props.role==='switch').map(n=>({
    label:n.props['aria-label'],value:n.props['aria-checked'],disabled:n.props.disabled,
    classes:n.props.class,rowClasses:n.parent.props.class,
  }));
  assert.deepEqual(rows(go.h),rows(h));
  assert.deepEqual(rows(go.h).map(row=>row.label),['Scheduler','Queue Worker','Maintenance mode']);
  php.state({ ...core(), queue_worker_enabled: true });
  await php.flow.fetchFeatures(); await settle();
  assert.equal(h.button('Configure worker'), undefined);
});

test('Go cancellation keeps state unchanged and blocks duplicate actions during confirmation',async t=>{
  const f=await goFixture(t);const pending=deferred();f.approve(pending.promise);
  f.switches()[0].props.onClick();await settle();
  assert.ok(f.switches().every(n=>n.props.disabled));
  f.switches()[0].props.onClick();await settle();assert.equal(f.confirmations.length,1);
  pending.resolve(false);await settle();
  assert.deepEqual(f.calls.filter(([kind])=>kind!=='read'),[]);
  assert.ok(f.switches().every(n=>!n.props['aria-checked']&&!n.props.disabled));
  f.approve(false);f.switches()[2].props.onClick();await settle();
  assert.deepEqual(f.calls.filter(([kind])=>kind!=='read'),[]);
  assert.equal(f.changed.length,0);assert.equal(f.toasts.length,0);
});

test('Go reports read and mutation failures through shared notifications without false success',async t=>{
  const f=await goFixture(t);
  f.api.toggleSiteScheduler=async()=>{throw Error('Scheduler publication pending');};
  f.switches()[0].props.onClick();await settle();
  assert.equal(f.switches()[0].props['aria-checked'],false);
  assert.deepEqual(f.toasts,[['Scheduler publication pending','error']]);
  assert.equal(f.changed.length,0);
  f.api.getSiteFeatures=async()=>{throw Error('Unavailable');};f.props.deploymentStatus='failed';await settle();
  assert.equal(f.switches().length,0);
  assert.match(f.toasts.at(-1)[0],/Could not check Laravel features/);
  assert.doesNotMatch(f.h.text(),/Deploy the app/);
});

test('Go confirmations, reads and completions cannot affect a changed or unmounted site',async t=>{
  const f=await goFixture(t);const pending=deferred();f.approve(pending.promise);
  f.switches()[0].props.onClick();await settle();
  f.props.siteId='8';await settle();f.props.siteId='7';await settle();
  pending.resolve(true);await settle();
  assert.deepEqual(f.calls.filter(([kind])=>kind!=='read'),[]);
  const read=deferred();f.api.getSiteFeatures=()=>read.promise;f.props.deploymentStatus='running';await settle();
  f.api.getSiteFeatures=async()=>({});f.props.siteId='9';await settle();
  read.resolve(core());await settle();assert.equal(f.switches().length,0);
  f.api.getSiteFeatures=async()=>core();f.props.deploymentStatus='success';await settle();
  const completion=deferred();f.approve(true);f.api.toggleSiteMaintenance=()=>completion.promise;
  f.switches()[2].props.onClick();await settle();f.visible.value=false;await settle();
  completion.resolve();await settle();assert.equal(f.toasts.length,0);assert.equal(f.changed.length,0);
});

test('site creation keeps PHP defaults, enables Go after readiness, and clears Go-only settings on return', async t => {
  const oldWindow = globalThis.window;
  const oldDocument = globalThis.document;
  globalThis.window = { addEventListener() {}, removeEventListener() {} };
  globalThis.document = { addEventListener() {}, removeEventListener() {} };
  let app;
  t.after(() => {
    app?.unmount();
    globalThis.window = oldWindow;
    globalThis.document = oldDocument;
  });

  const readiness = deferred();
  const FormGroup = {
    props: ['label'],
    setup: (props, { slots }) => () => vue.h('section', [props.label, slots.default?.()]),
  };
  const Modal = await component('components/CreateSiteModal.vue', {
      '../composables/useRustCompiler': { useRustCompiler: () => ({ status: vue.ref(null), error: vue.ref(''), refresh: async () => {} }) },
      '../composables/useConfirm': { useConfirm: () => ({ confirm: async () => true }) },
    '../api/client': { apiClient: {
      get: () => readiness.promise,
      getSites: async () => [],
      getDatabases: async () => [],
      getDatabaseEngines: async () => ['mysql', 'postgres'],
      getPhpVersions: async () => ['8.4', '8.5'],
      getSettings: async () => ({ default_php: '8.5' }),
      getGithubAccounts: async () => [],
    } },
    '../types/domain': { classifyWWWDomain: async () => ({ isSubdomain: false }), wwwRedirectSummary: () => '' },
    '../composables/useToast': { useToast: () => ({ addToast() {} }) },
    './BaseModal.vue': box, './AppButton.vue': box, './ErrorAlert.vue': box,
    './FormGroup.vue': FormGroup, './SearchSelect.vue': box, './ToggleSwitch.vue': box,
    './AppTypeIcon.vue': box, './DomainConfigurationModal.vue': box,
  });
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/', component: box }, { path: '/runtime/go', component: box }, { path: '/runtime/rust', component: box }],
  });
  await router.push('/');
  const h = host();
  app = h.renderer.createApp(Modal, { modelValue: true });
  app.use(router);
  app.mount(h.root);
  await settle();
  const radio = value => h.find(node => node.props.name === 'create-site-laravel-language' && node.props.value === value);
  const choose = value => {
    const input = radio(value);
    const assign = Object.getOwnPropertySymbols(input).find(symbol => symbol.description === '_assign');
    input[assign](value);
  };

  assert.equal(radio('laravel').checked, true);
  assert.equal(radio('laravel-go').props.disabled, true);
  assert.match(radio('laravel-rust').props['aria-label'], /Check Rust setup/);
  assert.match(h.text(), /PHP Version/);
  readiness.resolve(goCreationInfo());
  await settle();
  assert.equal(radio('laravel-go').props.disabled, false);
  choose('laravel-go');
  await settle();
  assert.equal(radio('laravel-go').checked, true);
  assert.match(h.text(), /Application Port/);
  const version=h.find(node => node.props.id === 'create-site-go-version');
  assert.equal(version.options[version.selectedIndex].value, 'managed:go1.27.3');
  assert.doesNotMatch(h.text(), /Laravel Go database|Select or create a PostgreSQL database/);
  assert.doesNotMatch(h.text(), /PHP Version|Install Composer dependencies/);
  assert.equal(h.find(node => node.props.value === 'postgres' && node.props.type === 'radio'), undefined, 'database connection starts off');
  choose('laravel');
  await settle();
  assert.equal(radio('laravel').checked, true);
  assert.match(h.text(), /PHP Version/);
  assert.equal(h.find(node => node.props.id === 'create-site-go-version'), undefined);
  assert.doesNotMatch(h.text(), /Laravel Go database/);
});

for (const [engines, attach, external] of [[[],false], [['mysql'],false], [['postgres'],false], [['mysql','postgres'],false], [['mysql'],true], [['postgres'],true], [[],false,true]]) {
  test(`Go creation ${attach ? 'connects' : 'does not require'} a database: ${engines.join(',') || 'none'}${external ? ' with configured default' : ''}`, async t => {
    const oldWindow=globalThis.window, oldDocument=globalThis.document;
    globalThis.window={addEventListener(){},removeEventListener(){}};
    globalThis.document={addEventListener(){},removeEventListener(){}};
    let app;
    t.after(()=>{app?.unmount();globalThis.window=oldWindow;globalThis.document=oldDocument;});
    const emitted=[];
    const toggle={props:['modelValue','label'],emits:['update:modelValue'],setup:(p,{emit})=>()=>vue.h('button',{
      'data-toggle':p.label,'aria-pressed':p.modelValue,onClick:()=>emit('update:modelValue',!p.modelValue),
    },p.label)};
    const search={props:['modelValue','placeholder'],emits:['update:modelValue'],setup:(p,{emit})=>()=>vue.h('input',{
      placeholder:p.placeholder,value:p.modelValue,onInput:event=>emit('update:modelValue',event.target.value),
    })};
    const Modal=await component('components/CreateSiteModal.vue',{
      '../composables/useRustCompiler': { useRustCompiler: () => ({ status: vue.ref(null), error: vue.ref(''), refresh: async () => {} }) },
      '../composables/useConfirm': { useConfirm: () => ({ confirm: async () => true }) },
      '../api/client':{apiClient:{
        get:async()=>({...goCreationInfo({...structuredClone(goCompilerFixture.status),...(external?{installed:[],default_source:'configured'}:{})}),frontend_ready:false,toolchain_ready:false}),
        getSites:async()=>[],
        getDatabases:async()=>engines.flatMap(engine=>[{engine,name:'app_db',site_id:0,username:'app_user'},{engine,name:'taken',site_id:99}]),
        getDatabaseEngines:async()=>engines,getPhpVersions:async()=>['8.4'],getSettings:async()=>({default_php:'8.4'}),
        getGithubAccounts:async()=>[{id:1,name:'Owner'}],getGithubRepos:async()=>[{full_name:'owner/app'}],
        getGithubBranches:async()=>[{name:'main'}],
      }},
      '../types/domain':{classifyWWWDomain:async()=>({isSubdomain:false,defaultRedirect:'none'}),wwwRedirectSummary:()=>''},
      '../composables/useToast':{useToast:()=>({addToast(){}})},
      './BaseModal.vue':box,'./AppButton.vue':box,'./ErrorAlert.vue':{props:['message'],setup:p=>()=>vue.h('p',p.message)},
      './FormGroup.vue':box,'./SearchSelect.vue':search,'./ToggleSwitch.vue':toggle,
      './AppTypeIcon.vue':box,'./DomainConfigurationModal.vue':box,
    });
    const router=createRouter({history:createMemoryHistory(),routes:[{path:'/',component:box},{path:'/runtime/go',component:box},{path:'/runtime/rust',component:box}]});
    await router.push('/');const h=host();app=h.renderer.createApp(Modal,{modelValue:true,'onSubmit-create':payload=>emitted.push(payload)});
    app.use(router);app.mount(h.root);await settle();await settle();
    const assign=(node,value)=>{assert.ok(node);node[Object.getOwnPropertySymbols(node).find(key=>key.description==='_assign')](value);};
    const go=h.find(n=>n.props.name==='create-site-laravel-language'&&n.props.value==='laravel-go');
    assert.equal(go.props.disabled,false);assign(go,'laravel-go');await settle();
    const version=h.find(n=>n.props.id==='create-site-go-version');
    assert.equal(version.options[version.selectedIndex].value,(external?'configured:':'managed:')+'go1.27.3','the server default is preselected');
    if(!engines.length&&!external) assign(version,'managed:go1.27.2');
    assign(h.find(n=>n.props.placeholder==='example.com'),'go.example.test');
    h.find(n=>n.props.placeholder==='Select a repository').props.onInput({target:{value:'owner/app'}});await settle();
    const submit=()=>h.find(n=>n.type==='form').props.onSubmit({preventDefault(){}});
    const connect=()=>h.find(n=>n.props['data-toggle']==='Connect database');
    assert.doesNotMatch(h.text(),/Laravel Go database|Select or create a PostgreSQL database|No unassigned|Databases already connected/);
    if(!engines.length){assert.equal(connect(),undefined);}else{
      assert.equal(connect().props['aria-pressed'],false);
      connect().props.onClick();await settle();
      // Both installed engines are offered. Previously only postgres appeared.
      for(const engine of engines) assert.ok(h.find(n=>n.props.type==='radio'&&n.props.value===engine));
      const picker=h.find(n=>n.type==='select'&&n.children.some(c=>c.props.value===engines[0]+':app_db'));
      assert.ok(picker);
      assert.equal(picker.children.find(n=>n.props.value===engines[0]+':taken').props.disabled,true);
      assign(picker,engines[0]+':app_db');await settle();
      assign(h.find(n=>n.props.placeholder==='Enter the database user password'),'test_password');await settle();
      // A checked connection is valid; turning it off must remove its secrets.
      assert.equal(connect().props['aria-pressed'],true);
      if(attach){
        submit();await settle();
        assert.equal(emitted.length,1);
        assert.equal(emitted[0].db_engine,engines[0]);
        assert.equal(emitted[0].database_name,'app_db');
        assert.equal(emitted[0].database_user,'app_user');
        assert.equal(emitted[0].database_password,'test_password');
        assert.equal(emitted[0].go_version,'go1.27.3');
        return;
      }
      connect().props.onClick();await settle();
    }
    submit();await settle();
    assert.equal(emitted.length,1);
    assert.equal(emitted[0].app_type,'laravel-go');
    if(external) assert.equal(Object.hasOwn(emitted[0],'go_version'),false,'the configured default keeps its existing source');
    else assert.equal(emitted[0].go_version,engines.length?'go1.27.3':'go1.27.2');
    assert.equal(emitted[0].repository,'owner/app');
    for(const field of ['database_name','database_user','database_password','db_engine']) assert.equal(field in emitted[0],false,field);
  });
}

test('Python and Node setup use plain Runtime and Check again links and retain readiness blocking',async t=>{
  const oldWindow=globalThis.window,oldDocument=globalThis.document;
  globalThis.window={addEventListener(){},removeEventListener(){}};globalThis.document={addEventListener(){},removeEventListener(){}};
  let app;t.after(()=>{app?.unmount();globalThis.window=oldWindow;globalThis.document=oldDocument;});
  const readiness={python:false,node:false,go:false};const reads=[];let failing='go';
  const Modal=await component('components/CreateSiteModal.vue',{
      '../composables/useRustCompiler': { useRustCompiler: () => ({ status: vue.ref(null), error: vue.ref(''), refresh: async () => {} }) },
      '../composables/useConfirm': { useConfirm: () => ({ confirm: async () => true }) },
    '../api/client':{apiClient:{get:async path=>{reads.push(path);const kind=path.includes('/python/')?'python':path.includes('/go/')?'go':'node';if(failing===kind)throw Error('Temporary setup check failure');if(kind==='go')return goCreationInfo(goCompilerFixture.status,readiness.go);return {toolchain_ready:readiness[kind],missing:[kind==='python'?'uv':'npm']};},invalidate(){},
      getSites:async()=>[],getDatabases:async()=>[],getDatabaseEngines:async()=>['mysql'],getPhpVersions:async()=>['8.4'],getSettings:async()=>({}),getGithubAccounts:async()=>[]}},
    '../types/domain':{classifyWWWDomain:async()=>({isSubdomain:false}),wwwRedirectSummary:()=>''},
    '../composables/useToast':{useToast:()=>({addToast(){}})},
    './BaseModal.vue':{props:['confirmDisabled'],setup:(p,{slots})=>()=>vue.h('section',{'data-blocked':p.confirmDisabled},slots.default?.())},
    './AppButton.vue':box,'./ErrorAlert.vue':box,'./FormGroup.vue':box,'./SearchSelect.vue':box,'./ToggleSwitch.vue':box,'./AppTypeIcon.vue':box,'./DomainConfigurationModal.vue':box,
  });
  const router=createRouter({history:createMemoryHistory(),routes:['/','/runtime/python','/runtime/node','/settings/source-control'].map(path=>({path,component:box}))});
  await router.push('/');const h=host();app=h.renderer.createApp(Modal,{modelValue:true});app.use(router);app.mount(h.root);await settle();
  assert.match(h.text(),/Couldn’t check Go setup/);
  assert.match(h.find(n=>n.props.role==='alert').props.class,/text-red-600 dark:text-red-400/);
  failing='';h.button('Check again').props.onClick();await settle();
  const goWarning=h.find(n=>n.type==='span'&&n.text==='Go build tools are required.');
  assert.ok(goWarning);assert.match(goWarning.props.class,/text-amber-700 dark:text-amber-400/);
  readiness.go=true;h.button('Check again').props.onClick();await settle();
  assert.doesNotMatch(h.text(),/Go build tools are required/);
  for(const [kind,label] of [['python','Python'],['node','Node.js']]){
    const select=h.find(n=>n.props.id==='create-site-app-type');
    select[Object.getOwnPropertySymbols(select).find(key=>key.description==='_assign')](kind);await settle();
    const link=h.find(n=>n.type==='a'&&n.props.href==='/runtime/'+kind);
    assert.ok(link);assert.equal(link.text,`Open ${label} Runtime`);
    assert.equal(link.parent.type,'p');assert.doesNotMatch(link.props.class,/bg-amber|rounded/);
    const warning=h.find(n=>n.type==='span'&&n.props.class?.includes('text-amber-700'));
    assert.ok(warning);assert.match(warning.props.class,/dark:text-amber-400/);
    assert.match(h.text(),new RegExp(label.replace('.','\\.')+' setup is incomplete\\. Required: '+(kind==='python'?'uv':'npm')));
    assert.doesNotMatch(h.text(),/Install or repair Python, venv, pip|before creating this site \(uv\)/);

    assert.equal(h.find(n=>n.type==='section').props['data-blocked'],true);
    const presets=h.all().filter(n=>n.type==='input' && n.props.type==='radio' && n.parent?.parent?.props['aria-label']===label+' preset');
    assert.equal(presets.length,kind==='python'?4:3);
    for(const preset of presets) assert.equal(preset.props.disabled,true);
    assert.match(presets[0].parent.parent.props.class,/opacity-50/);

    failing=kind;h.button('Check again').props.onClick();await settle();
    assert.equal(h.find(n=>n.type==='section').props['data-blocked'],true);
    assert.match(h.find(n=>n.props.role==='alert').props.class,/text-red-600 dark:text-red-400/);
    failing='';
    const before=reads.filter(path=>path.endsWith('/'+kind+'/info')).length;
    readiness[kind]=true;
    h.button('Check again').props.onClick();await settle();
    assert.equal(reads.filter(path=>path.endsWith('/'+kind+'/info')).length,before+1);
    assert.equal(h.find(n=>n.type==='a'&&n.props.href==='/runtime/'+kind),undefined);
    assert.equal(h.find(n=>n.type==='section').props['data-blocked'],false);
    for(const preset of presets) assert.equal(preset.props.disabled,false);
    assert.doesNotMatch(presets[0].parent.parent.props.class,/opacity-50/);

  }
  const family=h.find(n=>n.props.id==='create-site-app-type');
  family[Object.getOwnPropertySymbols(family).find(key=>key.description==='_assign')]('wordpress');await settle();
  assert.doesNotMatch(h.text(),/WordPress database|Select or create a MySQL database for WordPress/);
  assert.ok(h.find(n=>n.type==='select'&&n.children.some(c=>String(c.text).includes('No databases for this engine'))));
  assert.equal(h.find(n=>n.type==='section').props['data-blocked'],true,'WordPress still requires its database');

});

test('Rust one-core selection preserves fields and preselects the default while allowing another installed version', async t => {
  const oldWindow=globalThis.window, oldDocument=globalThis.document;
  globalThis.window={addEventListener(){},removeEventListener(){}};
  globalThis.document={addEventListener(){},removeEventListener(){}};
  let app;
  t.after(()=>{app?.unmount();globalThis.window=oldWindow;globalThis.document=oldDocument;});
  const confirmations=[];
  const emitted=[];
  let accepted=false;
  const installed=[{version:'1.100.1',ready:true,default:true},{version:'1.99.0',ready:true,default:false},{version:'1.98.0',ready:false,default:false}];
  const status=vue.ref({ready:true,cpus:1,default_version:'1.100.1',installed});
  const Modal=await component('components/CreateSiteModal.vue',{
    '../composables/useRustCompiler':{useRustCompiler:()=>({status,error:vue.ref(''),refresh:async()=>true})},
    '../composables/useConfirm':{useConfirm:()=>({confirm:async options=>{confirmations.push(options);return accepted;}})},
    '../api/client':{apiClient:{
      get:async()=>goCreationInfo(),getSites:async()=>[],getDatabases:async()=>[],
      getDatabaseEngines:async()=>[],getPhpVersions:async()=>['8.4'],
      getSettings:async()=>({default_php:'8.4'}),getGithubAccounts:async()=>[{id:1,name:'Owner'}],
      getGithubRepos:async()=>[{full_name:'owner/app'}],getGithubBranches:async()=>[{name:'main'}],
    }},
    '../types/domain':{classifyWWWDomain:async()=>({isSubdomain:false}),wwwRedirectSummary:()=>''},
    '../composables/useToast':{useToast:()=>({addToast(){}})},
    './BaseModal.vue':box,'./AppButton.vue':box,'./ErrorAlert.vue':box,
    './FormGroup.vue':{props:['label'],setup:(p,{slots})=>()=>vue.h('section',[p.label,slots.default?.()])},
    './SearchSelect.vue':{props:['modelValue','placeholder'],emits:['update:modelValue'],setup:(p,{emit})=>()=>vue.h('input',{
      placeholder:p.placeholder,value:p.modelValue,onInput:event=>emit('update:modelValue',event.target.value),
    })},'./ToggleSwitch.vue':box,'./AppTypeIcon.vue':box,'./DomainConfigurationModal.vue':box,
  });
  const router=createRouter({history:createMemoryHistory(),routes:[{path:'/',component:box},{path:'/runtime/go',component:box},{path:'/runtime/rust',component:box}]});
  await router.push('/');
  const h=host();app=h.renderer.createApp(Modal,{modelValue:true,'onSubmit-create':payload=>emitted.push(payload)});app.use(router);app.mount(h.root);
  await settle();
  const domain=h.find(n=>n.props.placeholder==='example.com');
  domain[Object.getOwnPropertySymbols(domain).find(key=>key.description==='_assign')]('saved.example.test');
  await settle();
  const rust=h.find(n=>n.props.name==='create-site-laravel-language'&&n.props.value==='laravel-rust');
  const php=h.find(n=>n.props.name==='create-site-laravel-language'&&n.props.value==='laravel');
  const choose=()=>rust.props.onChange({target:{checked:true,closest:()=>({querySelector:()=>php})}});
  assert.equal(rust.props.disabled,false);
  await choose();await settle();
  assert.equal(confirmations[0].confirmText,'Continue with Rust');
  assert.equal(confirmations[0].cancelText,'Choose another language');
  assert.equal(domain.value,'saved.example.test');
  assert.match(h.text(),/PHP Version/);
  accepted=true;
  await choose();await settle();
  assert.equal(domain.value,'saved.example.test');
  assert.match(h.text(),/Rust version/);
  assert.match(h.text(),/Application Port/);
  assert.doesNotMatch(h.text(),/PHP Version/);
  const version=()=>h.find(n=>n.props.id==='create-site-rust-version');
  assert.equal(version().options[version().selectedIndex].value,'1.100.1','the server default is preselected');
  assert.equal(version().children.some(n=>n.props.value==='1.98.0'),false,'unready versions cannot be selected');
  status.value={...status.value,installed:[]};
  await settle();assert.equal(rust.props.disabled,true);
  status.value={...status.value,installed};
  await settle();assert.equal(rust.props.disabled,false);
  version()[Object.getOwnPropertySymbols(version()).find(key=>key.description==='_assign')]('1.99.0');
  h.find(n=>n.props.placeholder==='Select a repository').props.onInput({target:{value:'owner/app'}});
  await settle();
  h.find(n=>n.type==='form').props.onSubmit({preventDefault(){}});await settle();
  assert.equal(emitted.length,1);
  assert.equal(emitted[0].app_type,'laravel-rust');
  assert.equal(emitted[0].rust_version,'1.99.0','creation honors the chosen installed version');
  assert.equal(Object.hasOwn(emitted[0],'go_version'),false);
});

test('Rust operation notifications reattach after sign-in and ignore an older session response', async t => {
  const source=await readFile(new URL('../src/composables/useRustCompilerNotifications.ts',import.meta.url),'utf8');
  const first=deferred();
  const toasts=[],removed=[];
  const snapshots=[first.promise,Promise.resolve({ready:true,installed:[],catalog:[],operation:{id:'active-operation',version:'1.100.1',action:'install',status:'running'}})];
  const {useRustCompilerNotifications}=await load(source,{
    '../api/client':{apiClient:{get:async()=>snapshots.shift()}},
    './useToast':{useToast:()=>({
      showToast:options=>toasts.push(options),updateToast(){},removeToast:id=>removed.push(id),
    })},
  });
  const store=useRustCompilerNotifications();
  t.after(()=>store.setSession(''));
  store.setSession('old-session');
  store.setSession('current-session');
  await settle();
  first.resolve({ready:false,installed:[],catalog:[]});
  await settle();
  assert.equal(store.snapshot.value.ready,true);
  assert.equal(store.operation.value.id,'active-operation');
  assert.deepEqual(toasts.map(toast=>toast.title),['Installing Rust 1.100.1']);
  store.setSession('');
  assert.equal(store.operation.value,null);
  assert.equal(store.snapshot.value,null);
  assert.deepEqual(removed,[1]);
});

test('global Rust completion updates one site pin and deduplicates an already discovered operation', async t => {
  const source=await readFile(new URL('../src/composables/useRustCompilerNotifications.ts',import.meta.url),'utf8');
  const removed=[],pins=[];
  const discovered={id:'shared',version:'1.100.1',action:'select',site_id:42,status:'running'};
  const {useRustCompilerNotifications}=await load(source,{
    '../api/client':{apiClient:{
      get:async()=>({ready:true,installed:[],catalog:[],operation:discovered}),
      rememberRustCompiler:(id,version)=>pins.push([id,version]),
    }},
    './useToast':{useToast:()=>({showToast:()=>20,updateToast(){},removeToast:id=>removed.push(id)})},
  });
  const store=useRustCompilerNotifications();
  t.after(()=>store.setSession(''));
  store.setSession('test-user');
  await settle();
  const session=store.session();
  store.track(discovered,session,21);
  assert.deepEqual(removed,[21]);
  store.track({...discovered,status:'completed'},session);
  assert.deepEqual(pins,[[42,'1.100.1']]);
  store.setSession('');
  store.track({...discovered,status:'completed',site_id:99},session,22);
  assert.deepEqual(pins,[[42,'1.100.1']]);
  assert.deepEqual(removed,[21,22]);
});

test('Rust Scheduler pending intent stays off and can be cancelled separately', async t => {
  const f = await goFixture(t, { scheduler_available: true, scheduler_configured: true, scheduler_enabled: false, scheduler_state: 'pending_loader' }, true);
  assert.match(f.h.text(), /Laravel \(Rust\) Features/);
  assert.equal(f.switches()[0].props['aria-checked'], false);
  assert.equal(f.switches()[0].props.disabled, true);
  assert.match(f.h.text(), /Enabling Scheduler/);
  f.api.toggleSiteScheduler = async (...args) => {
    f.calls.push(['Scheduler', ...args]);
    f.state({ scheduler_available: true, scheduler_configured: false, scheduler_enabled: false, scheduler_state: 'disabled' });
  };
  f.h.button('Cancel setup').props.onClick();
  await settle();
  assert.deepEqual(f.calls.find(([action]) => action === 'Scheduler'), ['Scheduler', '7', false]);
  assert.equal(f.switches()[0].props['aria-checked'], false);
  assert.equal(f.h.button('Cancel setup'), undefined);
});

test('Rust Scheduler success and enabled switch wait for readiness, then stop checking', async t => {
  t.mock.timers.enable({apis:['setTimeout']});
  const f=await goFixture(t,{scheduler_available:true,scheduler_enabled:false,scheduler_state:'disabled'},true);
  f.api.toggleSiteScheduler=async (...args)=>{
    f.calls.push(['Scheduler',...args]);
    f.state({scheduler_available:true,scheduler_configured:true,scheduler_enabled:false,scheduler_state:'pending_loader'});
  };
  f.switches()[0].props.onClick();await settle();
  assert.equal(f.switches()[0].props['aria-checked'],false);
  assert.equal(f.switches()[0].props.disabled,true);
  assert.deepEqual(f.toasts,[],'publication must not display success');
  t.mock.timers.tick(5000);await settle();
  assert.equal(f.switches()[0].props['aria-checked'],false);
  assert.deepEqual(f.toasts,[]);
  f.state({scheduler_available:true,scheduler_configured:true,scheduler_enabled:true,scheduler_state:'ready'});
  t.mock.timers.tick(5000);await settle();
  assert.equal(f.switches()[0].props['aria-checked'],true);
  assert.equal(f.switches()[0].props.disabled,false);
  assert.deepEqual(f.toasts,[['Scheduler enabled','success']]);
  const reads=f.calls.length;t.mock.timers.tick(60_000);await settle();
  assert.equal(f.calls.length,reads);
});

test('Rust Scheduler limits automatic waiting without claiming failure or success',async t=>{
  t.mock.timers.enable({apis:['setTimeout']});
  const f=await goFixture(t,{scheduler_available:true,scheduler_configured:true,scheduler_enabled:false,scheduler_state:'pending_loader'},true);
  for(let i=0;i<24;i++){t.mock.timers.tick(5000);await settle();}
  assert.equal(f.switches()[0].props['aria-checked'],false);
  assert.match(f.h.text(),/taking longer than expected/);
  assert.ok(f.h.button('Check status'));
  assert.ok(f.h.button('Cancel setup'));
  assert.deepEqual(f.toasts,[]);
  const reads=f.calls.length;t.mock.timers.tick(60_000);await settle();assert.equal(f.calls.length,reads);
  f.state({scheduler_available:true,scheduler_configured:true,scheduler_enabled:true,scheduler_state:'ready'});
  f.h.button('Check status').props.onClick();await settle();
  assert.equal(f.switches()[0].props['aria-checked'],true);
  assert.deepEqual(f.toasts,[['Scheduler enabled','success']]);
});

test('a failed Rust status check preserves cancellation and offers an explicit status retry',async t=>{
  t.mock.timers.enable({apis:['setTimeout']});
  const f=await goFixture(t,{scheduler_available:true,scheduler_configured:true,scheduler_enabled:false,scheduler_state:'pending_loader'},true);
  const original=f.api.getSiteFeatures;f.api.getSiteFeatures=async()=>{throw Error('Connection lost');};
  t.mock.timers.tick(5000);await settle();
  assert.equal(f.switches()[0].props['aria-checked'],false);
  assert.ok(f.h.button('Cancel setup'));assert.ok(f.h.button('Check status'));
  assert.equal(f.toasts.some(([,kind])=>kind==='success'),false);
  f.api.getSiteFeatures=original;
  f.state({scheduler_available:true,scheduler_configured:true,scheduler_enabled:true,scheduler_state:'ready'});
  f.h.button('Check status').props.onClick();await settle();
  assert.equal(f.switches()[0].props['aria-checked'],true);
  assert.equal(f.toasts.at(-1)[0],'Scheduler enabled');
});

test('Rust pending checks ignore a previous site response and stop after unmount',async t=>{
  t.mock.timers.enable({apis:['setTimeout']});
  const pending={scheduler_available:true,scheduler_configured:true,scheduler_enabled:false,scheduler_state:'pending_loader'};
  const f=await goFixture(t,pending,true);
  const old=deferred();f.api.getSiteFeatures=()=>old.promise;
  t.mock.timers.tick(5000);await settle();
  f.api.getSiteFeatures=async()=>({scheduler_available:true,scheduler_enabled:false,scheduler_state:'disabled'});
  f.props.siteId='8';await settle();
  old.resolve({scheduler_available:true,scheduler_enabled:true,scheduler_state:'ready'});await settle();
  assert.equal(f.switches()[0].props['aria-checked'],false);
  assert.deepEqual(f.toasts,[]);
  f.api.getSiteFeatures=async()=>pending;f.props.siteId='9';await settle();
  let reads=0;f.api.getSiteFeatures=async()=>{reads++;return pending};
  f.visible.value=false;await settle();t.mock.timers.tick(60_000);await settle();
  assert.equal(reads,0);assert.deepEqual(f.toasts,[]);
});

test('Go and Rust keep unavailable queue workers hidden and supported workers visible',async t=>{
  for(const rust of [false,true]) await t.test(rust?'Rust':'Go',async t=>{
    const f=await goFixture(t,{queue_worker_available:false,queue_worker_enabled:false,queue_connection:'sync'},rust);
    assert.equal(f.switches().length,0);
    assert.doesNotMatch(f.h.text(),/Queue Worker|QUEUE_CONNECTION/);
    f.state({queue_worker_available:true,queue_worker_enabled:false});
    f.props.deploymentStatus='running';await settle();
    assert.equal(f.switches()[0].props['aria-label'],'Queue Worker');
    assert.equal(f.switches()[0].props.disabled,false);
    f.switches()[0].props.onClick();await settle();
    f.state({queue_worker_available:true,queue_worker_enabled:false,queue_connection:'database'});
    f.h.button('Check again').props.onClick();await settle();await f.saveQueue();
    assert.deepEqual(f.calls.find(([kind])=>kind==='QueueWorker'),['QueueWorker','7',true,nativeSettings('database')]);
  });
});

test('compiled features use an overview snapshot without a second initial request',async t=>{
  const f=await goFixture(t,{},true,{props:{initialFeatures:{scheduler_available:true,scheduler_enabled:true,scheduler_state:'ready',queue_worker_available:true,queue_worker_enabled:false}}});
  assert.match(f.h.text(),/Laravel \(Rust\) Features/);
  assert.equal(f.switches()[0].props['aria-checked'],true);
  assert.equal(f.switches()[1].props['aria-label'],'Queue Worker');
  assert.deepEqual(f.calls,[]);
});

test('Go and Rust overview fetch features during initial loading and render them with the page',async t=>{
  for(const rust of [false,true])await t.test(rust?'Rust':'Go',async t=>{
    const f=await fixture(t),api=f.api,features=deferred(),metrics=deferred();
    let featureReads=0;
    api.getSiteFeatures=async()=>{featureReads++;return features.promise;};
    api.getSite=async id=>({id:Number(id),domain:'loading.test',app_type:rust?'laravel-rust':'laravel-go'});
    api.getSiteDeployments=async()=>({data:[]});api.getSiteDaemons=async()=>[];api.getSiteCrons=async()=>[];
    api.getSiteActivity=async()=>({items:[]});api.getMetrics=()=>metrics.promise;
    const Toggle=(await import(await loadVue(new URL('../src/components/ToggleSwitch.vue',import.meta.url)))).default;
    const Card=await component('components/LaravelFeaturesCard.vue',{'./ToggleSwitch.vue':Toggle,'./AppButton.vue':appButton});
    const Go=await component('components/LaravelGoFeatures.vue',{
      '../api/client':{apiClient:api},'./LaravelFeaturesCard.vue':Card,'./SkeletonLoader.vue':box,'./QueueWorkerModal.vue':box,
      '../composables/useConfirm':{useConfirm:()=>({confirm:async()=>true})},
      '../composables/useToast':{useToast:()=>({addToast(){}})},
    });
    const Overview=await component('views/site/SiteOverview.vue',{
      '../../api/client':{apiClient:api},'../../composables/useLaravelPHPFeatures':f.mod,
      '../../composables/useToast':{useToast:()=>({addToast(){}})},
      '../../composables/useWebSocket':{useWebSocket:()=>({logs:vue.ref([]),connect(){},disconnect(){}})},
      '../../components/StickySection.vue':box,'../../components/WordPressCronCard.vue':box,
      '../../components/LaravelGoFeatures.vue':Go,'../../components/LaravelPHPFeatures.vue':box,
      '../../components/SkeletonLoader.vue':box,'../../components/StatusBadge.vue':box,
      '../AddDaemonModal.vue':box,'../AddCronModal.vue':box,
    });
    const router=createRouter({history:createMemoryHistory(),routes:[{path:'/sites/:id/overview',component:Overview}]});
    await router.push('/sites/7/overview');
    const h=host(),app=h.renderer.createApp({setup:()=>()=>vue.h(RouterView)});app.use(router);app.mount(h.root);t.after(()=>app.unmount());
    await settle();assert.equal(featureReads,1,'features start while metrics are still pending');
    assert.doesNotMatch(h.text(),/Laravel \((Go|Rust)\) Features/);
    features.resolve({scheduler_available:true,scheduler_enabled:true,scheduler_state:'ready',queue_worker_available:true});
    await settle();metrics.resolve({});await settle();await settle();
    assert.match(h.text(),rust?/Laravel \(Rust\) Features/:/Laravel \(Go\) Features/);
    assert.match(h.text(),/Queue Worker/);
    assert.equal(featureReads,1,'mounting the feature card consumes its fetched snapshot');
  });
});

async function compilerCreationFixture(t, info=goCreationInfo(), rustCompiler) {
  const oldWindow=globalThis.window,oldDocument=globalThis.document;
  globalThis.window={addEventListener(){},removeEventListener(){}};globalThis.document={addEventListener(){},removeEventListener(){}};
  const opened=vue.ref(true),status=vue.ref({ready:true,cpus:2,default_version:'1.100.1',installed:[{version:'1.100.1',ready:true,default:true},{version:'1.99.0',ready:true,default:false}]}),error=vue.ref('');
  let refresh=async()=>true;
  const payloads=[];
  const Modal=await component('components/CreateSiteModal.vue',{
    '../composables/useRustCompiler':rustCompiler??{useRustCompiler:()=>({status,error,refresh:()=>refresh()})},
    '../composables/useConfirm':{useConfirm:()=>({confirm:async()=>true})},
    '../api/client':{apiClient:{get:async()=>info,getSites:async()=>[],getDatabases:async()=>[],getDatabaseEngines:async()=>[],getPhpVersions:async()=>['8.4'],getSettings:async()=>({default_php:'8.4'}),getGithubAccounts:async()=>[{id:1,name:'Owner'}],getGithubRepos:async()=>[{full_name:'owner/app'}],getGithubBranches:async()=>[{name:'main'}]}},
    '../types/domain':{classifyWWWDomain:async()=>({isSubdomain:false}),wwwRedirectSummary:()=>''},
    '../composables/useToast':{useToast:()=>({addToast(){}})},
    './BaseModal.vue':{props:['confirmDisabled'],setup:(p,{slots})=>()=>vue.h('section',{'data-blocked':p.confirmDisabled},slots.default?.())},
    './AppButton.vue':box,'./ErrorAlert.vue':box,'./FormGroup.vue':box,
    './SearchSelect.vue':{props:['modelValue','placeholder'],emits:['update:modelValue'],setup:(p,{emit})=>()=>vue.h('input',{placeholder:p.placeholder,onInput:e=>emit('update:modelValue',e.target.value)})},
    './ToggleSwitch.vue':box,'./AppTypeIcon.vue':box,'./DomainConfigurationModal.vue':box,
  });
  const router=createRouter({history:createMemoryHistory(),routes:['/','/runtime/go','/runtime/rust'].map(path=>({path,component:box}))});await router.push('/');
  const h=host(),app=h.renderer.createApp({render:()=>vue.h(Modal,{modelValue:opened.value,'onUpdate:modelValue':v=>opened.value=v,'onSubmit-create':p=>payloads.push(p)})});app.use(router);app.mount(h.root);
  t.after(()=>{app.unmount();globalThis.window=oldWindow;globalThis.document=oldDocument});await settle();await settle();
  const assign=(n,value)=>n[Object.getOwnPropertySymbols(n).find(k=>k.description==='_assign')](value);
  const radio=kind=>h.find(n=>n.props.name==='create-site-laravel-language'&&n.props.value===kind);
  const choose=async kind=>{if(kind==='laravel-rust')await radio(kind).props.onChange({target:{}});else assign(radio(kind),kind);await settle();};
  const version=()=>h.find(n=>n.type==='select'&&String(n.props.id).endsWith('-version'));
  return {h,status,error,opened,payloads,radio,choose,version,assign,
    selected:()=>version().options[version().selectedIndex]?.value,
    setRefresh:fn=>{refresh=fn},
    submit:async()=>{assign(h.find(n=>n.props.placeholder==='example.com'),'compiler.test');h.find(n=>n.props.placeholder==='Select a repository').props.onInput({target:{value:'owner/app'}});await settle();h.find(n=>n.type==='form').props.onSubmit({preventDefault(){}});await settle();},
  };
}

test('untouched Rust creation follows fresh defaults, explicit choices survive and failed refresh cannot use cache',async t=>{
  const f=await compilerCreationFixture(t);await f.choose('laravel-rust');assert.equal(f.selected(),'1.100.1');
  f.assign(f.version(),'1.99.0');
  f.status.value={...f.status.value,installed:f.status.value.installed.map(v=>({...v,default:v.version==='1.100.1'}))};await settle();assert.equal(f.selected(),'1.99.0');
  f.opened.value=false;await settle();const fresh=deferred();f.setRefresh(()=>fresh.promise);f.opened.value=true;await settle();
  assert.equal(f.radio('laravel-rust').props.disabled,true,'cached readiness cannot authorize a new opening');
  f.status.value={...f.status.value,default_version:'1.99.0',installed:f.status.value.installed.map(v=>({...v,default:v.version==='1.99.0'}))};fresh.resolve(true);await settle();
  await f.choose('laravel-rust');assert.equal(f.selected(),'1.99.0','untouched selection tracks verified default');
  f.status.value={...f.status.value,default_version:'1.100.1',installed:f.status.value.installed.map(v=>({...v,default:v.version==='1.100.1'}))};await settle();assert.equal(f.selected(),'1.100.1');
  f.opened.value=false;await settle();f.setRefresh(async()=>{f.error.value='Could not refresh';return false;});f.opened.value=true;await settle();
  assert.equal(f.radio('laravel-rust').props.disabled,true,'failed refresh must not revive cached readiness');
});

test('the first ready Rust compiler is preselected for new sites and later installs keep its default',async t=>{
  const f=await compilerCreationFixture(t);
  f.status.value={ready:true,cpus:2,default_version:'1.100.1',installed:[{version:'1.100.1',ready:true,default:true}]};await settle();
  await f.choose('laravel-rust');assert.equal(f.selected(),'1.100.1');
  f.status.value={...f.status.value,installed:[{version:'1.101.0',ready:true,default:false},...f.status.value.installed]};await settle();
  assert.equal(f.selected(),'1.100.1','installing another compiler must not change the default selection');
  await f.submit();assert.equal(f.payloads[0].rust_version,'1.100.1');
});

test('Go external and managed same-patch choices stay distinct on the wire',async t=>{
  const info={...goCreationInfo(),compilers:[{version:'go1.27.3',source:'configured',default:true,ready:true},{version:'go1.27.3',source:'managed',default:false,ready:true},{version:'go1.27.2',source:'managed',default:false,ready:false}]};
  const f=await compilerCreationFixture(t,info);await f.choose('laravel-go');assert.equal(f.selected(),'configured:go1.27.3');
  assert.equal(f.version().options.length,2,'unusable candidate is excluded');
  f.assign(f.version(),'managed:go1.27.3');await f.submit();assert.equal(f.payloads[0].go_version,'go1.27.3');
});

test('Go can select a ready alternate with an unavailable default while disabled feature stays blocked',async t=>{
  const info={...goCreationInfo(),compiler_ready:false,compilers:[{version:'go1.27.4',source:'managed',default:true,ready:false},{version:'go1.27.3',source:'managed',default:false,ready:true}]};
  const f=await compilerCreationFixture(t,info);assert.equal(f.radio('laravel-go').props.disabled,false);await f.choose('laravel-go');assert.equal(f.selected(),'');
  f.assign(f.version(),'managed:go1.27.3');await f.submit();assert.equal(f.payloads[0].go_version,'go1.27.3');
  info.create_enabled=false;f.opened.value=true;await settle();await settle();assert.equal(f.radio('laravel-go').props.disabled,true);
});


test('Rust creation uses an accepted opening response across the real shared refresh pipeline',async t=>{
 for(const superseded of [true,false]) await t.test(superseded?'discarded response stays blocked':'accepted response selects new default',async t=>{
  const state=version=>({ready:true,cpus:2,default_version:version,catalog:[],installed:['1.100.1','1.99.0'].map(v=>({version:v,ready:true,default:v===version}))});
  const pending=[];
  const client={apiClient:{get:()=>{const response=deferred();pending.push(response);return response.promise;}}};
  const toast={useToast:()=>({showToast(){},removeToast(){},updateToast(){}})};
  const read=async file=>readFile(new URL('../src/composables/'+file+'.ts',import.meta.url),'utf8');
  const notifications=await load(await read('useRustCompilerNotifications'),{'../api/client':client,'./useToast':toast});
  const auth=vue.reactive({token:'creation-session'});
  const compiler=await load(await read('useRustCompiler'),{'../stores/auth':{useAuthStore:()=>auth},'../api/client':client,'./useRustCompilerNotifications':notifications,'./useToast':toast,'./useConfirm':{useConfirm:()=>({confirm:async()=>true})}});
  const tracker=notifications.useRustCompilerNotifications();t.after(()=>tracker.setSession(''));
  tracker.setSession(auth.token);pending.shift().resolve(state('1.100.1'));await settle();
  const f=await compilerCreationFixture(t,goCreationInfo(),compiler);
  const opening=pending.shift();assert.ok(opening);assert.equal(f.radio('laravel-rust').props.disabled,true);
  if(superseded){const later=tracker.refresh(true).catch(()=>{});pending.shift().reject(Error('unavailable'));await later;}
  opening.resolve(state('1.99.0'));await settle();await settle();
  assert.equal(f.radio('laravel-rust').props.disabled,superseded);
  await f.choose('laravel-rust');await f.submit();
  assert.equal(f.payloads.length,superseded?0:1);
  if(!superseded)assert.equal(f.payloads[0].rust_version,'1.99.0');
 });
});


test('reopened Rust dialog keeps the current diagnostic when an older request rejects',async t=>{
 const state={ready:true,cpus:2,default_version:'1.100.1',catalog:[],installed:[{version:'1.100.1',ready:true,default:true}]};
 const pending=[],client={apiClient:{get:()=>{const request=deferred();pending.push(request);return request.promise;}}};
 const toast={useToast:()=>({showToast(){},updateToast(){},removeToast(){}})};
 const read=async name=>readFile(new URL('../src/composables/'+name+'.ts',import.meta.url),'utf8');
 const notifications=await load(await read('useRustCompilerNotifications'),{'../api/client':client,'./useToast':toast});
 const auth=vue.reactive({token:'diagnostic-session'}),tracker=notifications.useRustCompilerNotifications();
 const compiler=await load(await read('useRustCompiler'),{'../stores/auth':{useAuthStore:()=>auth},'../api/client':client,'./useRustCompilerNotifications':notifications,'./useToast':toast,'./useConfirm':{useConfirm:()=>({confirm:async()=>true})}});
 tracker.setSession(auth.token);pending.shift().resolve(state);await settle();t.after(()=>tracker.setSession(''));
 const f=await compilerCreationFixture(t,goCreationInfo(),compiler),older=pending.shift();
 f.opened.value=false;await settle();f.opened.value=true;await settle();
 pending.shift().reject(Error('Current opening diagnostic'));await settle();
 assert.ok(f.h.text().includes('Current opening diagnostic'));
 older.reject(Error('Previous opening diagnostic'));await settle();
 assert.ok(f.h.text().includes('Current opening diagnostic'));
 assert.equal(f.h.text().includes('Previous opening diagnostic'),false);
 assert.equal(f.radio('laravel-rust').props.disabled,true);
});

function selectQueue(h, value) {
  const select=h.find(n=>n.props.id==='queue-worker-connection');
  select[Object.getOwnPropertySymbols(select).find(key=>key.description==='_assign')](value);
}

for (const rust of [false,true]) {
  for (const connection of ['database','redis','sqs']) {
    test(`${rust?'Rust':'Go'} queue modal explains the env change and permits ${connection} from sync`,async t=>{
      const f=await goFixture(t,{queue_worker_supported:true,queue_worker_available:false,queue_worker_enabled:false,queue_connection:'sync'},rust);
      assert.equal(f.switches().length,1);
      assert.doesNotMatch(f.h.text(),/QUEUE_CONNECTION|Current connection/,'no connection warning under the toggle');
      f.switches()[0].props.onClick();await settle();
      selectQueue(f.h,connection);await settle();
      assert.match(f.h.text(),new RegExp(`QUEUE_CONNECTION=${connection}.*in your.*\\.env.*start the worker`));
      assert.match(f.h.text(),new RegExp(`Current connection: sync\\. Saving will change it to ${connection}`));
      assert.equal(f.h.find(n=>n.props['data-start-worker']).props.disabled,false,'the notice does not block enabling');
      assert.equal(f.h.find(n=>n.props.id==='queue-worker-processes'),undefined,'PHP flags are not exposed for native commands');
      assert.doesNotMatch(f.h.text(),/Custom connection|Beanstalkd/);
      assert.ok(f.h.find(n=>n.props.id==='queue-worker-concurrency'));
      await f.saveQueue();
      assert.deepEqual(f.calls.find(([kind])=>kind==='QueueWorker'),['QueueWorker','7',true,nativeSettings(connection)]);
      assert.equal(f.switches()[0].props['aria-checked'],true);
      assert.deepEqual(f.toasts,[['Queue Worker enabled','success']]);
    });
  }
}

test('queue modal notices follow refreshed env values without replacing the chosen connection',async t=>{
  const f=await goFixture(t,{queue_worker_supported:true,queue_worker_available:true,queue_connection:'database'});
  f.switches()[0].props.onClick();await settle();selectQueue(f.h,'redis');await settle();
  f.state({queue_worker_supported:true,queue_worker_available:true,queue_connection:'sqs'});
  f.h.button('Check again').props.onClick();await settle();
  assert.match(f.h.text(),/Current connection: sqs\. Saving will change it to redis/);
  assert.match(f.h.text(),/QUEUE_CONNECTION=redis/);
  assert.equal(f.h.find(n=>n.props['data-start-worker']).props.disabled,false);
  await f.saveQueue();
  assert.deepEqual(f.calls.find(([kind])=>kind==='QueueWorker'),['QueueWorker','7',true,nativeSettings('redis')]);
});

test('failed queue status reads are informational and server failures refresh actual feature state',async t=>{
  const f=await goFixture(t,{queue_worker_supported:true,queue_worker_available:false,queue_connection:'sync'},true);
  f.api.getSiteFeatures=async()=>{throw Error('Unavailable');};
  f.switches()[0].props.onClick();await settle();
  assert.equal(f.h.find(n=>n.props['data-start-worker']).props.disabled,false);
  const attempted=[];
  f.api.toggleSiteQueueWorker=async(...args)=>{attempted.push(args);throw Error('Worker startup failed; previous setting restored');};
  f.api.getSiteFeatures=async()=>({queue_worker_supported:true,queue_worker_available:false,queue_connection:'sync',queue_worker_enabled:false});
  await f.saveQueue();
  assert.deepEqual(attempted,[['7',true,nativeSettings('database')]]);
  assert.equal(f.switches()[0].props['aria-checked'],false);
  assert.deepEqual(f.changed,['7']);
  assert.equal(f.toasts.some(([,kind])=>kind==='success'),false);
  assert.match(f.toasts.at(-1)[0],/previous setting restored/);
});

test('queue reads and saves from a previous site cannot alter the new modal or display success',async t=>{
  const f=await goFixture(t,{queue_worker_supported:true,queue_worker_available:true,queue_connection:'database'});
  const oldRead=deferred(),oldSave=deferred();
  f.api.getSiteFeatures=()=>oldRead.promise;
  f.api.toggleSiteQueueWorker=()=>oldSave.promise;
  f.switches()[0].props.onClick();await settle();selectQueue(f.h,'redis');await settle();
  await f.saveQueue();
  const current={queue_worker_supported:true,queue_worker_available:false,queue_connection:'sync',queue_worker_enabled:false};
  f.api.getSiteFeatures=async()=>current;
  f.props.siteId='8';await settle();f.switches()[0].props.onClick();await settle();
  oldRead.resolve({queue_worker_supported:true,queue_connection:'sqs'});oldSave.resolve();await settle();
  assert.match(f.h.text(),/Current connection: sync/);
  assert.match(f.h.text(),/QUEUE_CONNECTION=database/);
  assert.equal(f.h.find(n=>n.props['data-start-worker']).props.disabled,false);
  assert.deepEqual(f.toasts,[]);assert.deepEqual(f.changed,[]);
});

async function workerSettingsInProcesses(t, { siteId, managedKind, api, toasts }) {
  const previousWindow = globalThis.window;
  globalThis.window = { addEventListener() {}, removeEventListener() {} };
  let app;
  t.after(() => {
    app?.unmount();
    globalThis.window = previousWindow;
  });
  const client = {
    ...api,
    getSiteDaemons: async () => [{
      id: 1, site_id: Number(siteId), managed_kind: managedKind,
      name: 'Queue Worker', command: 'queue:work', directory: '/home/fluxo/app', status: 'running',
    }],
  };
  const Queue = await queueModal(client, toasts);
  const Processes = await component('views/site/SiteProcessesDaemons.vue', {
    '../../api/client': { apiClient: client },
    '../../composables/useToast': { useToast: () => ({ addToast: (...args) => toasts.push(args) }) },
    '../../composables/useConfirm': { useConfirm: () => ({ confirm: async () => true }) },
    '../../components/QueueWorkerModal.vue': Queue,
    '../AddDaemonModal.vue': box, '../../components/BaseModal.vue': box,
    '../../components/AppButton.vue': box, '../../components/ToggleSwitch.vue': box,
  });
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/sites/:id/processes/daemons', component: Processes }],
  });
  await router.push(`/sites/${siteId}/processes/daemons`);
  const h = host();
  app = h.renderer.createApp({ render: () => vue.h(RouterView) });
  app.use(router);
  app.mount(h.root);
  await settle();
  h.button('···').props.onClick();
  await settle();
  h.button('Configure worker').props.onClick();
  await settle();
  assert.match(h.text(), /Configure Queue Worker/);
  return h;
}

for (const connection of ['database','redis','sqs']) {
  test(`PHP queue modal names the ${connection} env change and retains its worker settings`,async t=>{
    const calls=[],toasts=[];
    const h = await workerSettingsInProcesses(t, {
      siteId: '4', managedKind: 'laravel_queue', toasts,
      api: {
        getSiteFeatures: async () => ({
          queue_worker_enabled: true,
          queue_worker_config: { connection: 'redis', processes: 2, queues: 'high,default', tries: 5 },
        }),
        toggleSiteQueueWorker: async (...args) => calls.push(args),
      },
    });
    selectQueue(h,connection); await settle();
    assert.match(h.text(),new RegExp(`QUEUE_CONNECTION=${connection}.*in your.*\\.env.*restart the worker`));
    assert.doesNotMatch(h.text(),/Your app will restart/);
    assert.ok(h.find(n=>n.props.id==='queue-worker-processes'));
    assert.match(h.text(),/Advanced settings|Custom connection/);
    assert.equal(h.find(n=>n.props['data-start-worker']).props.disabled,false);
    h.find(n=>n.props['data-start-worker']).props.onClick();await settle();
    assert.deepEqual(calls,[['4',true,{connection,queues:'high,default',processes:2,sleep_seconds:3,tries:5,timeout_seconds:60,backoff_seconds:0,memory_mb:128,max_time_seconds:3600,force:false}]]);
    assert.deepEqual(toasts,[['Queue Worker updated','success']]);
  });
}

for(const rust of [false,true]) {
 test(`${rust?'Rust':'Go'} shares queue settings controls and reopens the saved configuration`,async t=>{
  const saved=nativeSettings('redis',{queues:'high,default',concurrency:3,sleep_seconds:2,max_jobs:500,max_time_seconds:1200});
  const f=await goFixture(t,{queue_worker_supported:true,queue_worker_available:true,queue_worker_enabled:true,queue_connection:'redis',queue_worker_config:saved},rust);
  assert.equal(f.h.button('Configure worker'), undefined);
  const h = await workerSettingsInProcesses(t, {
    siteId: '7', managedKind: rust ? 'laravel_rust_queue' : 'laravel_go_queue', api: f.api, toasts: f.toasts,
  });
  const input=id=>h.find(n=>n.props.id===id);
  const assign=(id,value)=>{const node=input(id);node[Object.getOwnPropertySymbols(node).find(key=>key.description==='_assign')](value);};
  assert.equal(input('queue-worker-queues').value,'high,default');
  assert.equal(input('queue-worker-concurrency').value,3);
  assert.equal(input('queue-worker-tries'),undefined);
  assert.equal(input('queue-worker-timeout'),undefined);
  h.button('Advanced settings').props.onClick();await settle();
  assert.equal(input('queue-worker-max-jobs').value,500);
  assert.equal(input('queue-worker-max-time').value,1200);
  assert.equal(input('queue-worker-backoff'),undefined);
  assert.equal(input('queue-worker-memory'),undefined);
  assign('queue-worker-concurrency',0);await settle();
  assert.equal(h.find(n=>n.props['data-start-worker']).props.disabled,true);
  assign('queue-worker-concurrency',4);assign('queue-worker-max-jobs',1000);await settle();
  assert.equal(h.find(n=>n.props['data-start-worker']).props.disabled,false);
  h.find(n=>n.props['data-start-worker']).props.onClick(); await settle();
  assert.deepEqual(f.calls.find(([kind])=>kind==='QueueWorker'),['QueueWorker','7',true,{...saved,concurrency:4,max_jobs:1000}]);
  assert.deepEqual(f.toasts,[['Queue Worker updated','success']]);
 });
}
