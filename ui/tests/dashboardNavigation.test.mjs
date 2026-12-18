import test from 'node:test';import assert from 'node:assert/strict';
import * as vue from 'vue';import {createRouter,createMemoryHistory,onBeforeRouteUpdate,RouterView,useRoute} from 'vue-router';
import { readFile } from 'node:fs/promises';
import { compileScript, parse } from '@vue/compiler-sfc';
import {component,host,box,load,settle} from './helpers/componentHarness.mjs';
import {siteSummary,switchedSitePath} from '../src/utils/siteSwitcher.ts';
import {siteRuntimeLabel} from '../src/utils/sitePresentation.ts';
import { useModalScrollLock } from '../src/composables/useModalScrollLock.ts';
const sites=[{id:1,domain:'laravel.test',app_type:'laravel',php_version:'8.4',repository:'org/api',branch:'main'},{id:2,domain:'wordpress.test',app_type:'wordpress',php_version:'8.3'}];

async function loadModalLifecycle(name, bindings) {
  const source = await readFile(new URL(`../src/components/${name}.vue`, import.meta.url), 'utf8');
  const { descriptor } = parse(source);
  const { default: modal } = await load(compileScript(descriptor, { id: name }).content, {
    ...bindings,
    '../composables/useModalScrollLock': { useModalScrollLock },
  });
  return { ...modal, render: () => null };
}

async function modalScrollFixture(t) {
  const { document, window, HTMLElement } = globalThis;
  const body = { style: { overflow: 'auto' } };
  globalThis.document = { body, activeElement: null };
  globalThis.window = new EventTarget();
  globalThis.HTMLElement = class {};
  const view = host();
  let app;
  t.after(() => {
    app?.unmount();
    Object.assign(globalThis, { document, window, HTMLElement });
  });
  const BaseModal = await loadModalLifecycle('BaseModal', {
    '@heroicons/vue/24/outline': { XMarkIcon: box },
    './AppButton.vue': box,
  });
  const confirmOpen = vue.ref(false);
  const ConfirmModal = await loadModalLifecycle('ConfirmModal', {
    '@heroicons/vue/24/outline': { ExclamationTriangleIcon: box, InformationCircleIcon: box },
    '../composables/useConfirm': {
      useConfirm: () => ({ isOpen: confirmOpen, options: {}, handleConfirm() {}, handleCancel() {} }),
    },
  });
  return {
    BaseModal, ConfirmModal, body, confirmOpen,
    mount(render, router) {
      app = view.renderer.createApp({ render });
      if (router) app.use(router);
      app.mount(view.root);
    },
    unmount() {
      app?.unmount();
      app = undefined;
    },
  };
}

test('leaving a cached page releases an open dialog scroll lock', async t => {
  const { BaseModal, body, mount, unmount } = await modalScrollFixture(t);
  const open = vue.ref(false);
  const page = { render: () => vue.h(BaseModal, { modelValue: open.value, title: 'Review' }) };
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/runtime', component: page }, { path: '/overview', component: box }],
  });
  await router.push('/runtime');
  mount(() => vue.h(RouterView, null, {
    default: ({ Component }) => vue.h(vue.KeepAlive, null, { default: () => Component }),
  }), router);
  open.value = true;
  await settle();
  assert.equal(body.style.overflow, 'hidden');

  await router.push('/overview');
  await settle();
  assert.equal(body.style.overflow, 'auto');

  const escape = new Event('keydown', { cancelable: true });
  Object.defineProperty(escape, 'key', { value: 'Escape' });
  window.dispatchEvent(escape);
  assert.equal(escape.defaultPrevented, false);

  await router.push('/runtime');
  await settle();
  assert.equal(body.style.overflow, 'hidden');
  open.value = false;
  await settle();
  assert.equal(body.style.overflow, 'auto');

  open.value = true;
  await settle();
  unmount();
  assert.equal(body.style.overflow, 'auto');
});

test('overlapping dialogs release the scroll lock only after both close', async t => {
  const { BaseModal, ConfirmModal, body, confirmOpen, mount } = await modalScrollFixture(t);
  const open = vue.ref(true);
  mount(() => [
    vue.h(BaseModal, { modelValue: open.value, title: 'Review' }),
    vue.h(ConfirmModal),
  ]);
  await settle();
  assert.equal(body.style.overflow, 'hidden');
  confirmOpen.value = true;
  await settle();
  open.value = false;
  await settle();
  assert.equal(body.style.overflow, 'hidden');
  confirmOpen.value = false;
  await settle();
  assert.equal(body.style.overflow, 'auto');
});

test('the header recovers from a failed version read and refreshes without reloading', async t => {
  const oldWindow = globalThis.window;
  const oldFetch = globalThis.fetch;
  const listeners = new Map();
  const timers = new Map();
  let timerId = 0;
  let app;
  t.after(() => {
    app?.unmount();
    globalThis.window = oldWindow;
    globalThis.fetch = oldFetch;
  });
  globalThis.window = {
    matchMedia: () => ({ matches: true, addEventListener() {}, removeEventListener() {} }),
    addEventListener: (event, listener) => listeners.set(event, listener),
    removeEventListener: event => listeners.delete(event),
    setTimeout: (callback, delay) => {
      timers.set(++timerId, { callback, delay });
      return timerId;
    },
    clearTimeout: id => timers.delete(id),
  };

  const auth = vue.reactive({ token: 'current-session', isAuthenticated: true });
  const authBinding = { useAuthStore: () => auth };
  const unexpectedAuthSideEffect = () => assert.fail('a version request must leave the session alone');
  const toastBinding = { useToast: () => ({ addToast: unexpectedAuthSideEffect }) };
  const clientSource = await readFile(new URL('../src/api/client.ts', import.meta.url), 'utf8');
  const { apiClient } = await load(clientSource, {
    '../router': { router: { push: unexpectedAuthSideEffect } },
    '../stores/auth': authBinding,
    '../composables/useToast': toastBinding,
  });
  apiClient.getBootstrapCredentialsStatus = async () => ({ available: false });

  const versions = [
    new Response('', { status: 503 }),
    Response.json({ version: '0.4.67' }),
    new Response('', { status: 401 }),
    Response.json({ version: '0.4.68' }),
  ];
  const requests = [];
  globalThis.fetch = async (url, options) => {
    requests.push({ url, options });
    return versions.shift();
  };

  const components = Object.fromEntries([
    'ToastContainer', 'ConfirmModal', 'BaseModal', 'AppButton', 'PanelSidebar',
    'UpdateAvailableBanner', 'ServerSystemNotice', 'PHPUpdateNotice', 'NodeUpdateNotice',
    'GoUpdateNotice', 'NginxUpdateNotice',
  ].map(name => [`./components/${name}.vue`, box]));
  const appSource = await readFile(new URL('../src/App.vue', import.meta.url), 'utf8');
  const { descriptor } = parse(appSource);
  const appScript = compileScript(descriptor, {
    id: 'App.vue',
    inlineTemplate: true,
    templateOptions: { compilerOptions: { hoistStatic: false } },
  });
  const { default: App } = await load(appScript.content, {
    ...components,
    vue: { ...vue, vShow: {} },
    './api/client': { apiClient },
    './stores/auth': authBinding,
    './stores/deployments': { useDeploymentsStore: () => ({ setSite() {}, stopPolling() {} }) },
    './stores/site': { useSiteStore: () => ({}) },
    './composables/useTheme': { useTheme: () => ({ theme: vue.ref('light') }) },
    './composables/useToast': toastBinding,
    './composables/useConfirm': { useConfirm: () => ({}) },
    './composables/useRustCompilerNotifications': { useRustCompilerNotifications: () => ({ setSession() {} }) },
  });
  const routes = ['/overview', '/sites', '/storage', '/processes', '/runtime', '/observe', '/settings']
    .map(path => ({ path, component: box }));
  const router = createRouter({ history: createMemoryHistory(), routes });
  await router.push('/overview');
  const view = host();
  app = view.renderer.createApp(App);
  app.use(router);
  app.mount(view.root);
  await settle();

  assert.doesNotMatch(view.text(), /v0\.0\.0/);
  assert.equal(requests.length, 1);
  assert.equal(timers.size, 1);
  const [retryId, retry] = [...timers][0];
  assert.equal(retry.delay, 5_000);
  timers.delete(retryId);
  retry.callback();
  await settle();
  assert.equal(view.text().match(/v0\.4\.67/g)?.length, 2, 'both header layouts show the installed version');
  assert.equal(timers.size, 0, 'successful reads stop the retry timer');

  await listeners.get('focus')();
  await settle();
  assert.match(view.text(), /v0\.4\.67/);
  assert.equal(auth.token, 'current-session');
  assert.equal(timers.size, 1);

  await listeners.get('online')();
  await settle();
  assert.equal(view.text().match(/v0\.4\.68/g)?.length, 2);
  assert.equal(timers.size, 0);
  assert.equal(requests.length, 4);
  for (const { url, options } of requests) {
    assert.equal(url, '/api/v1/version');
    assert.equal(options.cache, 'no-store');
    assert.equal(options.headers, undefined);
  }
});
test('site metadata includes framework/PHP/repository/branch and switching strips resource-specific state',()=>{
 assert.equal(siteSummary(sites[0]),'Laravel (PHP 8.4) · org/api:main');assert.match(siteSummary(sites[1]),/WordPress \(PHP 8.3\)/);
 assert.equal(switchedSitePath('/sites/1/domains/ssl',sites[1]),'/sites/2/domains/ssl');
 assert.equal(switchedSitePath('/sites/1/commands/tinker',sites[1]),'/sites/2/overview');
 assert.equal(switchedSitePath('/sites/2/settings/wordpress',sites[0]),'/sites/1/settings/general');
 assert.equal(switchedSitePath('/sites/2/settings/wordpress/',sites[0]),'/sites/1/settings/general');
 assert.equal(switchedSitePath('/sites/1/settings/wordpress',sites[1]),'/sites/2/settings/wordpress');
 assert.equal(switchedSitePath('/sites/1/settings/editor/123',sites[1]),'/sites/2/settings/general');
 assert.equal(switchedSitePath('/sites/1/deployments/123',sites[1]),'/sites/2/overview');
});
test('Laravel variants show the saved language in the list and switcher', () => {
 const go = { id: 3, domain: 'go.test', app_type: 'laravel-go', php_version: '8.4' };
 const rust = { id: 4, domain: 'rust.test', app_type: 'laravel-rust' };
 assert.equal(siteRuntimeLabel(go), 'Laravel (Go)');
 assert.equal(siteSummary(go), 'Laravel (Go)');
 assert.equal(siteRuntimeLabel(rust), 'Laravel (Rust)');
 assert.equal(siteSummary(rust), 'Laravel (Rust)');
 assert.equal(switchedSitePath('/sites/1/commands/tinker', go), '/sites/3/overview');
});
test('searchable switcher uses cached list API, exposes current row and respects route guards',async t=>{
 const oldWindow=globalThis.window,oldDocument=globalThis.document;const listeners={};
 globalThis.window={innerWidth:390,innerHeight:560,addEventListener(){},removeEventListener(){}};
 globalThis.document={addEventListener:(n,f)=>listeners[n]=f,removeEventListener(){},getElementById:()=>null};
 let app;t.after(()=>{app?.unmount();globalThis.window=oldWindow;globalThis.document=oldDocument});
 let reads=0,allow=false;const icons={CheckIcon:box,ChevronDownIcon:box,MagnifyingGlassIcon:box};
 const Switcher=await component('components/SiteSwitcher.vue',{'@heroicons/vue/24/outline':icons,'./AppTypeIcon.vue':box,'../api/client':{apiClient:{getSites:async()=>{reads++;return sites}}}});
 const page={setup(){onBeforeRouteUpdate(()=>allow);return()=>vue.h(Switcher,{site:sites[0]})}};
 const router=createRouter({history:createMemoryHistory(),routes:[{path:'/sites/:id/domains/ssl',component:page}]});await router.push('/sites/1/domains/ssl?certificate=123#private');
 const h=host();app=h.renderer.createApp({setup:()=>()=>vue.h(RouterView)});app.use(router);app.mount(h.root);
 const trigger=()=>h.find(n=>n.props['aria-haspopup']==='listbox');await trigger().props.onClick();await settle();
 assert.equal(reads,1);assert.equal(h.all().filter(n=>n.props.role==='option').length,2);
 assert.ok(h.find(n=>n.props.role==='option'&&n.props['aria-selected']===true));
 const input=h.find(n=>n.type==='input');input.props['onUpdate:modelValue']('PHP 8.3');await settle();
 assert.match(h.text(),/wordpress.test/);assert.doesNotMatch(h.text(),/org\/api:main/);
 assert.equal(h.find(n=>n.props.role==='option').props.title,'wordpress.test\nWordPress (PHP 8.3)');
 await h.find(n=>n.props.role==='option').props.onClick();await settle();assert.equal(router.currentRoute.value.params.id,'1','cancelled unsaved guard retains current site');
 allow=true;await trigger().props.onClick();await settle();
 const options=h.all().filter(n=>n.props.role==='option');await options[1].props.onClick();await settle();
 assert.equal(router.currentRoute.value.fullPath,'/sites/2/domains/ssl','query/hash and old resource IDs are not carried over');
});

test('actual dashboard keeps section caches distinct and remounts only when changing sites',async t=>{
 const activeSite=vue.ref(null);let mounted=0;
 const store={activeSite,fetchSite:async id=>{activeSite.value={id,domain:`site${id}.test`,app_type:'php'}}};
 const deployments={deploying:vue.ref(false),latestStatus:vue.ref(''),deploySignal:vue.ref(0),unresolvedFailure:vue.ref(null)};
 const Dashboard=await component('views/SiteDashboard.vue',{'pinia':{storeToRefs:s=>s},'../stores/site':{useSiteStore:()=>store},'../stores/deployments':{useDeploymentsStore:()=>deployments},'../composables/useConfirm':{useConfirm:()=>({confirm:async()=>true})},'../api/client':{apiClient:{getSiteFeatures:async()=>({})}},'../components/AppButton.vue':box,'../components/PersistentFailureBanner.vue':box,'../components/SiteSwitcher.vue':box});
 const child=label=>({setup(){const site=useRoute().params.id;const instance=++mounted;return()=>vue.h('p',`${label}:${site}:${instance}`)}});
 const overview=child('overview'),settings=child('settings');
 const router=createRouter({history:createMemoryHistory(),routes:[{path:'/sites/:id',component:Dashboard,children:[{path:'overview',component:overview},{path:'settings',component:settings}]}]});
 await router.push('/sites/1/overview');const h=host();const app=h.renderer.createApp({setup:()=>()=>vue.h(RouterView)});app.use(router);app.mount(h.root);t.after(()=>app.unmount());await settle();assert.match(h.text(),/overview:1:1/);
 await router.push('/sites/1/settings');await settle();assert.match(h.text(),/settings:1:2/);
 await router.push('/sites/1/overview');await settle();assert.match(h.text(),/overview:1:1/);assert.equal(mounted,2,'ordinary tab visits reuse their own cached view');
 await router.push('/sites/2/overview');await settle();assert.match(h.text(),/overview:2:3/,'another site gets a fresh child view');
});

test('Storage shows loaded tables on tab return and still loads new file pages', async t => {
  const previousWindow = globalThis.window;
  globalThis.window = { addEventListener() {}, removeEventListener() {} };
  let app;
  t.after(() => {
    app?.unmount();
    globalThis.window = previousWindow;
  });

  const initialFiles = Promise.withResolvers();
  const initialDatabases = Promise.withResolvers();
  let filesResponse = initialFiles.promise;
  let databasesResponse = initialDatabases.promise;
  const fileOffsets = [];
  const databaseRefreshes = [];
  const toasts = [];
  const listing = name => ({ path: '.', parent: '.', entries: [{ name }], total: 251 });
  const apiClient = {
    getSites: async () => sites.map(site => ({ ...site, deployment_strategy: 'standard' })),
    getSiteFiles: async (_site, _path, _hidden, offset) => {
      fileOffsets.push(offset);
      return filesResponse;
    },
    get: async (path, options) => {
      if (path === '/api/v1/databases') {
        databaseRefreshes.push(options.bypassCache);
        return databasesResponse;
      }
      if (path === '/api/v1/tools/phpmyadmin') return { mysql_available: true };
      return [];
    },
  };
  const components = Object.fromEntries(
    ['AppButton', 'BaseModal', 'Card', 'ScriptEditor', 'ErrorAlert', 'TableActionMenu', 'ToggleSwitch']
      .map(name => [`../components/${name}.vue`, box]),
  );
  const bindings = {
    ...components,
    '../components/DataTable.vue': {
      props: ['items'],
      setup: props => () => vue.h('div', props.items.map(item => item.name)),
    },
    '../components/SkeletonLoader.vue': { render: () => vue.h('div', { 'data-storage-loading': '' }) },
    '../components/TablePagination.vue': {
      props: ['page'],
      emits: ['update:page'],
      setup: (_, { emit }) => () => vue.h('button', { onClick: () => emit('update:page', 2) }, 'Next file page'),
    },
    './AddDatabaseModal.vue': box,
    './AddUserModal.vue': box,
    './RotateDatabaseUserPasswordModal.vue': box,
    '../api/client': { apiClient },
    '../composables/useConfirm': { useConfirm: () => ({ confirm: async () => true }) },
    '../composables/useToast': { useToast: () => ({ addToast: message => toasts.push(message) }) },
  };
  const Storage = await component('views/Storage.vue', { '../components/SidebarNav.vue': box });
  const Files = await component('views/StorageFiles.vue', bindings);
  const Databases = await component('views/StorageDatabases.vue', bindings);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/storage', component: Storage, children: [
      { path: 'files', component: Files },
      { path: 'databases', component: Databases },
    ] }],
  });
  const h = host();
  const loading = () => !!h.find(node => 'data-storage-loading' in node.props);
  await router.push('/storage/files');
  app = h.renderer.createApp({ render: () => vue.h(RouterView) });
  app.use(router).mount(h.root);
  await settle();
  assert.ok(loading());
  initialFiles.resolve(listing('old.txt'));
  await settle();

  await router.push('/storage/databases');
  await settle();
  assert.ok(loading());
  assert.deepEqual(databaseRefreshes, [false]);
  initialDatabases.resolve([{ name: 'old_db' }]);
  await settle();

  const refreshedFiles = Promise.withResolvers();
  filesResponse = refreshedFiles.promise;
  await router.push('/storage/files');
  await settle();
  assert.equal(loading(), false);
  assert.match(h.text(), /old\.txt/);
  assert.deepEqual(fileOffsets, [0, 0]);
  refreshedFiles.resolve(listing('new.txt'));
  await settle();
  assert.match(h.text(), /new\.txt/);

  const refreshedDatabases = Promise.withResolvers();
  databasesResponse = refreshedDatabases.promise;
  await router.push('/storage/databases');
  await settle();
  assert.equal(loading(), false);
  assert.match(h.text(), /old_db/);
  assert.deepEqual(databaseRefreshes, [false, true]);
  refreshedDatabases.resolve([{ name: 'new_db' }]);
  await settle();
  assert.match(h.text(), /new_db/);

  const failedFilesRefresh = Promise.withResolvers();
  filesResponse = failedFilesRefresh.promise;
  await router.push('/storage/files');
  await settle();
  failedFilesRefresh.reject(new Error('Files could not be refreshed'));
  await settle();
  assert.match(h.text(), /new\.txt/);
  assert.deepEqual(toasts, ['Files could not be refreshed']);

  const nextPage = Promise.withResolvers();
  filesResponse = nextPage.promise;
  h.button('Next file page').props.onClick();
  await settle();
  assert.ok(loading());
  assert.equal(fileOffsets.at(-1), 250);
  nextPage.resolve(listing('page-two.txt'));
  await settle();
  assert.match(h.text(), /page-two\.txt/);
});
