import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import * as vue from 'vue';
import { createRouter, createMemoryHistory, RouterView } from 'vue-router';
import { box, component, host, load, settle } from './helpers/componentHarness.mjs';

const fixture = JSON.parse(await readFile(new URL('./fixtures/go-toolchain.json', import.meta.url)));
const source = await readFile(new URL('../src/composables/useGoCompilerUpdates.ts', import.meta.url), 'utf8');
const endpoint = '/api/v1/server/go/updates';
const notificationBindings = {
  './useToast': {useToast: () => ({showToast: () => 1, updateToast() {}, removeToast() {}})},
  './useGoCompilerNotifications': {useGoCompilerNotifications: () => ({track() {}, settle() {}, session:() => 0, snapshot:vue.ref(null), remember() {}})},
};
const button = {
  props: ['to', 'loading', 'disabled'],
  setup: (p, { slots }) => () => vue.h(p.to ? 'a' : 'button', { href: p.to, disabled: p.disabled }, slots.default?.()),
};
const dialog = {
  props: ['modelValue', 'title', 'confirmText', 'loading'],
  emits: ['update:modelValue', 'submit'],
  setup: (p, { slots, emit }) => () => p.modelValue ? vue.h('section', { role: 'dialog' }, [
    vue.h('h2', p.title), slots.default?.(),
    slots.footer?.() || vue.h('button', { onClick: () => emit('submit'), disabled: p.loading }, p.confirmText),
  ]) : null,
};
const badge = { props: ['label'], setup: p => () => vue.h('span', p.label) };
const alert = { props: ['message'], setup: p => () => vue.h('div', { role: 'alert' }, p.message) };
const form = { props: ['label'], setup: (p, { slots }) => () => vue.h('div', [vue.h('label', p.label), slots.default?.()]) };
const rowMenu = {
  props: ['items', 'ariaLabel', 'disabled'], emits: ['select'],
  setup: (p, { emit }) => () => vue.h('div', {role:'group', 'aria-label':p.ariaLabel},
    p.items.map(item => vue.h('button', {
      disabled:p.disabled || item.disabled,
      onClick:() => { if (!p.disabled && !item.disabled) emit('select', item.id); },
    }, item.label))),
};

async function harness(t, scoped, initialStatus, site = fixture.site, info = fixture.info) {
  const requests = [];
  let status = structuredClone(initialStatus || (scoped ? fixture.siteStatus : fixture.status));
  let removal = '';
  const api = {
    get: async url => url.endsWith('/go/info') ? info : status,
    getSite: async () => site,
    getPhpVersions: async () => ['8.4'],
    getGithubBranches: async () => ['main'],
    updateSite: async (...args) => requests.push(['general-save', ...args]),
    post: async (url, body) => {
      requests.push([url, body]);
      if (url.endsWith('/review')) {
        if (body.action === 'remove') {
          if (body.version === status.default_version) throw new Error('This Go compiler is the default for new sites');
          removal = body.version;
          const {release, ...plan} = fixture.plan;
          return { ...plan, request: body, candidate_version: removal };
        }
        return scoped ? fixture.sitePlan : body.action === 'default' ? fixture.defaultPlan : fixture.plan;
      }
      if (url.endsWith('/apply')) {
        status = { ...status, operation: { id: 'applied', status: 'succeeded' } };
        if (removal) status.installed = status.installed.filter(item => item.release.version !== removal);
        return status.operation;
      }
      if (url.endsWith('/check') && !status.snapshot.checked_at) {
        status = {...status, snapshot:structuredClone(fixture.status.snapshot)};
      }
      return status.snapshot;
    },
  };
  const updates = await load(source, { '../api/client': { apiClient: api }, ...notificationBindings });
  const review = await component('components/GoCompilerReviewModal.vue', { './AppButton.vue': button, './BaseModal.vue': dialog, './ErrorAlert.vue': alert });
  globalThis.ResizeObserver ||= class { observe() {} disconnect() {} };
  const table = await component('components/DataTable.vue', { './EmptyState.vue': box });
  const common = {
    '../components/AppButton.vue': button, '../components/Card.vue': box,
    '../components/DataTable.vue': table, '../components/TableActionMenu.vue': rowMenu,
    '../components/ErrorAlert.vue': alert, '../components/FormGroup.vue': form,
    '../components/GoCompilerReviewModal.vue': review,
    '../components/PageHeader.vue': { props: ['title', 'subtitle'], setup: p => () => vue.h('h1', p.title + ' ' + p.subtitle) },
    '../components/SkeletonLoader.vue': box, '../components/StatusBadge.vue': badge,
    '../composables/useGoCompilerUpdates': updates,
  };
  let view;
  if (scoped) {
    const picker = await component('components/SiteGoCompilerSettings.vue', {
      './AppButton.vue': button, './ErrorAlert.vue': box, './FormGroup.vue': form,
      './GoCompilerReviewModal.vue': review, './SkeletonLoader.vue': box,
      '../composables/useGoCompilerUpdates': updates,
    });
    view = await component('views/site/SiteSettingsGeneral.vue', {
      '@heroicons/vue/24/outline': { ClipboardDocumentIcon: box },
      '../../components/SiteRustCompilerSettings.vue': { render: () => null },
      '../../components/AppTypeIcon.vue': box, '../../components/AppButton.vue': button,
      '../../components/BaseModal.vue': dialog, '../../components/FormGroup.vue': form,
      '../../components/SearchSelect.vue': box, '../../components/ErrorAlert.vue': box,
      '../../components/NoticeBanner.vue': box, '../../components/SiteGoCompilerSettings.vue': picker,
      '../../composables/useToast': { useToast: () => ({ addToast() {}, showToast() {}, updateToast() {} }) },
      '../../composables/useConfirm': { useConfirm: () => ({ confirm: async () => true }) },
      '../../api/client': { apiClient: api }, '../../stores/site': { useSiteStore: () => ({ setActiveSite() {} }) },
    });
  } else {
    view = await component('views/RuntimeGo.vue', common);
  }
  const route = scoped ? '/sites/:id/settings/general' : '/runtime/go';
  const router = createRouter({ history: createMemoryHistory(), routes: [{path: route, component: view}] });
  await router.push(scoped ? '/sites/2/settings/general' : '/runtime/go');
  const h = host();
  const app = h.renderer.createApp({ render: () => vue.h(RouterView) });
  app.use(router);
  app.mount(h.root);
  t.after(() => app.unmount());
  await settle();
  return { h, requests };
}

test('server Go page limits edits to installing compilers and discloses sites and checksum in review', async t => {
  const {h, requests} = await harness(t, false);
  assert.doesNotMatch(h.text(), /Manage Go compilers installed on this server|Go toolchain change saved|Latest verified patch/);
  assert.match(h.text(), /The default version applies to new Laravel Go sites/);
  assert.doesNotMatch(h.text(), /Compiler for this site|go-integration\.example|Node\.js|npm/);
  assert.doesNotMatch(h.text(), /Review update|Review installation/);
  const picker = h.find(node => node.type === 'select' && node.props['aria-label'] === 'Go version to install');
  assert.ok(picker);
  const options = h.all().filter(node => node.type === 'option' && node.parent === picker);
  assert.equal(options.find(node => node.props.value === 'go1.27.4').props.disabled, false);
  assert.equal(options.find(node => node.props.value === 'go1.27.3').props.disabled, true);
  assert.match(options.find(node => node.props.value === 'go1.27.3').text, /\(installed\)/);
  assert.equal(h.all().filter(node => node.type === 'button' && node.text === 'Check for updates').length, 2,
    'each installed row has a check action; there is no extra page-wide check button');
  h.button('Install version').props.onClick();
  await settle();
  assert.deepEqual(requests[0], [endpoint + '/review', {action:'install', version:'go1.27.4'}]);
  assert.ok(h.find(n => n.type === 'details'), 'review must progressively disclose archive details');
  assert.match(h.text(), /Existing site selections/);
  assert.match(h.text(), /go-integration\.example\.test/);
  assert.match(h.text(), /Official Go archive/);
  h.button('Install compiler').props.onClick();
  await settle();
  assert.equal(requests.at(-1)[0], endpoint + '/apply');
  assert.equal(requests.at(-1)[1].plan_id, fixture.plan.id);
  assert.doesNotMatch(h.text(), /Go toolchain change saved/);
});

test('installed Go row checks metadata and reviews only a newer patch in its own family', async t => {
  const status = structuredClone(fixture.status);
  status.snapshot.releases.unshift({...status.snapshot.releases[0], version:'go1.28.0'});
  const {h, requests} = await harness(t, false, status);
  const menu = h.find(node => node.props['aria-label'] === 'Go 1.27.3 actions');
  assert.ok(menu);
  const action = label => h.all().find(node => node.type === 'button' && node.text === label && node.parent === menu);
  action('Check for updates').props.onClick();
  await settle();
  assert.deepEqual(requests, [[endpoint + '/check', {}]]);
  assert.equal(action('Update').props.disabled, false);
  action('Update').props.onClick();
  await settle();
  assert.deepEqual(requests[1], [endpoint + '/review', {action:'install', version:'go1.27.4'}]);
  assert.match(h.text(), /Existing site selections/);
  assert.equal(requests.some(([url]) => url.endsWith('/apply')), false, 'opening Update must not install or alter a site');
});

test('Runtime distinguishes missing frontend tools from compiler readiness with a simple amber link',async t=>{
  const f=await harness(t,false,undefined,fixture.site,{...fixture.info,compiler_ready:true,frontend_ready:false,toolchain_ready:false});
  const warning=f.h.find(n=>n.type==='p'&&n.props.class?.includes('text-amber-700'));
  assert.ok(warning);
  assert.match(f.h.text(),/Apps with frontend assets/);
  assert.match(warning.props.class,/dark:text-amber-400/);
  assert.equal(f.h.button('Install version').props.disabled,false);
  const compilerOnly=await harness(t,false,undefined,fixture.site,{...fixture.info,compiler_ready:false,frontend_ready:true,toolchain_ready:false});
  assert.doesNotMatch(compilerOnly.h.text(),/Apps with frontend assets/);
});

test('installed-only and unhealthy Go states cannot start another installation or update', async t => {
  const status = structuredClone(fixture.status);
  status.snapshot.releases = status.installed.map(item => item.release);
  status.installed[0].needs_attention = true;
  const {h, requests} = await harness(t, false, status);
  assert.equal(h.button('Install version').props.disabled, true);
  for (const node of h.all().filter(node => node.type === 'button' && node.text === 'Update')) {
    assert.equal(node.props.disabled, true);
    node.props.onClick();
  }
  const unhealthy = h.find(node => node.props['aria-label'] === 'Go 1.27.3 actions');
  assert.equal(h.all().find(node => node.parent === unhealthy && node.text === 'Check for updates').props.disabled, true);
  await settle();
  assert.deepEqual(requests, []);
});

test('empty Go inventory loads the install catalog once without installing anything', async t => {
  const status = structuredClone(fixture.status);
  status.snapshot = {checked_at:0, attempted_at:0, releases:[]};
  status.installed = [];
  status.default_version = '';
  status.default_source = 'unconfigured';
  status.sites = [];
  const {h, requests} = await harness(t, false, status);
  assert.deepEqual(requests, [[endpoint + '/check', {}]]);
  assert.equal(h.button('Install version').props.disabled, false);
  assert.doesNotMatch(h.text(), /Check for updates/);
  await settle();
  assert.deepEqual(requests, [[endpoint + '/check', {}]], 'catalog loading must not loop, install, or change a site');
});

test('Remove names the verified version and makes a confirmed removal available to install', async t => {
  const status = structuredClone(fixture.status);
  status.snapshot.releases.push(...status.installed.map(item => item.release));
  const {h, requests} = await harness(t, false, status);
  const menu = h.find(node => node.props['aria-label'] === 'Go 1.27.2 actions');
  assert.ok(menu);
  h.all().find(node => node.parent === menu && node.text === 'Remove').props.onClick();
  await settle();
  assert.deepEqual(requests, [[endpoint + '/review', {action:'remove', version:'go1.27.2'}]]);
  assert.match(h.text(), /Remove Go 1\.27\.2/);
  h.button('Remove version').props.onClick();
  await settle();
  assert.equal(requests.at(-1)[0], endpoint + '/apply');
  assert.ok(!h.find(node => node.props['aria-label'] === 'Go 1.27.2 actions'));
  const option = h.find(node => node.type === 'option' && node.props.value === 'go1.27.2');
  assert.equal(option.props.disabled, false);
});

test('a blocked removal shows the server reason before confirmation', async t => {
  const {h,requests} = await harness(t,false);
  const menu = h.find(node => node.props['aria-label'] === 'Go 1.27.3 actions');
  assert.ok(menu);
  h.all().find(node => node.parent === menu && node.text === 'Remove').props.onClick();
  await settle();
  assert.deepEqual(requests, [[endpoint + '/review', {action:'remove', version:'go1.27.3'}]]);
  assert.match(h.text(), /default for new sites/);
  assert.equal(h.find(node => node.props.role === 'dialog'), undefined);
});

test('site General selects a patch for the isolated site without saving general form or deploying', async t => {
  const {h, requests} = await harness(t, true);
  assert.match(h.text(), /Environment Settings.*Laravel \(Go\).*Go version/);
  assert.match(h.text(), /Go 1\.27\.3/);
  assert.doesNotMatch(h.text(), /Select a version|Review change/);
  assert.doesNotMatch(h.text(), /Check for updates|Default for new Laravel Go sites/);
  const picker = h.find(n => n.type === 'select' && n.props.id === 'site-go-compiler');
  assert.equal(picker.options[picker.selectedIndex].props.value, 'go1.27.3');
  const assign = Object.getOwnPropertySymbols(picker).find(symbol => symbol.description === '_assign');
  picker[assign]('go1.27.4');
  await settle();
  h.button('Review change').props.onClick();
  await settle();
  assert.deepEqual(requests[0], [endpoint + '/review', {action:'select', version:'go1.27.4', site_id:2}]);
  assert.match(h.text(), /Repository minimum go1\.27\.0/);
  h.button('Save compiler selection').props.onClick();
  await settle();
  assert.deepEqual(requests.map(([path]) => path), [endpoint + '/review', endpoint + '/apply']);
  assert.equal(requests.at(-1)[1].plan_id, fixture.sitePlan.id);
  assert.doesNotMatch(h.text(), /Compiler selection saved for the next deployment/);
});

test('General keeps PHP directory editing and makes the managed Go public path read-only',async t=>{
  const go=await harness(t,true);
  assert.match(go.h.text(),/\.fluxo-go\/current\/public/);
  assert.equal(go.h.find(n=>n.type==='input'&&n.value==='/public'),undefined);
  go.h.button('Save settings').props.onClick();await settle();
  const saved=go.requests.find(([kind])=>kind==='general-save');
  assert.ok(saved);
  assert.equal('web_root' in saved[2],false);
  assert.equal('php_version' in saved[2],false);
  const php=await harness(t,true,undefined,{...fixture.site,app_type:'laravel',php_version:'8.4',web_root:'/public'});
  assert.doesNotMatch(php.h.text(),/\.fluxo-go\/current\/public|Go version/);
  assert.ok(php.h.find(n=>n.type==='input'&&n.value==='/public'));
});

test('Versions table reviews a new-site default without installing or redeploying', async t => {
  const {h,requests}=await harness(t,false);
  assert.match(h.text(),/Version.*Status.*Site default/);
  assert.match(h.text(),/Go 1\.27\.3.*Default.*Go 1\.27\.2.*Set as default/);
  h.button('Set as default').props.onClick();
  await settle();
  assert.deepEqual(requests[0],[endpoint+'/review',{action:'default',version:'go1.27.2'}]);
  const modal=h.find(node=>node.props.role==='dialog');
  assert.ok(modal);
  assert.match(h.text(),/Review default Go version/);
  assert.match(h.text(),/Existing sites keep their selected compilers/);
  const confirm=h.all().find(node=>node.type==='button' && node.text==='Set as default' && node.parent===modal);
  assert.ok(confirm);
  confirm.props.onClick();
  await settle();
  assert.deepEqual(requests.map(([path])=>path),[endpoint+'/review',endpoint+'/apply']);
  assert.equal(requests[1][1].plan_id,fixture.defaultPlan.id);
});

async function controllerHarness(t, api, keepAlive = false) {
  const updates = await load(source, { '../api/client': { apiClient: api }, ...notificationBindings });
  let controller;
  const visible = vue.ref(true);
  const Page = { name:'GoStatusProbe', setup() {
    controller = updates.useGoCompilerUpdates();
    return () => vue.h('div', controller.error.value || String(controller.disabled.value));
  } };
  const Other = { name:'OtherStatusProbe', render:() => vue.h('div','other') };
  const h = host();
  const app = h.renderer.createApp({ render:() => keepAlive
    ? vue.h(vue.KeepAlive, null, {default:() => vue.h(visible.value ? Page : Other)})
    : vue.h(Page) });
  app.mount(h.root);
  t.after(() => app.unmount());
  await settle();
  return {controller, visible, h};
}

test('local operation finishes even when a different operation becomes globally latest', async t => {
  const ownID = '00000000-0000-4000-8000-000000000001';
  const otherID = '00000000-0000-4000-8000-000000000002';
  const reads = [];
  const status = structuredClone(fixture.status);
  const api = {
    get:async url => {
      reads.push(url);
      if (url === endpoint + '/operations/' + ownID) return {id:ownID,status:'succeeded'};
      if (url === endpoint) return structuredClone(status);
      throw Error('Unexpected endpoint');
    },
    post:async url => {
      if (url.endsWith('/review')) return fixture.plan;
      if (url.endsWith('/apply')) {
        status.operation = {id:otherID,status:'succeeded'};
        return {id:ownID,status:'running'};
      }
      throw Error('Unexpected mutation');
    },
  };
  const {controller} = await controllerHarness(t,api);
  await controller.review({action:'install',version:'go1.27.4'});
  await controller.apply();
  assert.equal(controller.operation.value.id,ownID);
  assert.equal(controller.operation.value.status,'succeeded');
  assert.equal(controller.status.value.operation.id,otherID);
  assert.equal(controller.disabled.value,false);
  assert.ok(reads.includes(endpoint+'/operations/'+ownID));
});

test('KeepAlive restores status after an initial failure and refreshes external changes', async t => {
  let calls = 0;
  const status = structuredClone(fixture.status);
  const api = {get:async () => {
    calls++;
    if (calls === 1) throw Error('Temporary status failure');
    return structuredClone(status);
  }};
  const {controller,visible} = await controllerHarness(t,api,true);
  assert.equal(calls,1,'initial activation must not duplicate the mount request');
  assert.equal(controller.status.value,null);
  assert.match(controller.error.value,/Temporary status failure/);
  visible.value=false; await settle();
  status.default_version='go1.27.2';
  visible.value=true; await settle();
  assert.equal(calls,2);
  assert.equal(controller.error.value,'');
  assert.equal(controller.status.value.default_version,'go1.27.2');
  visible.value=false; await settle();
  status.default_version='go1.27.3';
  visible.value=true; await settle();
  assert.equal(calls,3);
  assert.equal(controller.status.value.default_version,'go1.27.3');
});

test('explicit retry reloads failed Go status without installation or selection', async t => {
  let reads=0;
  const {controller} = await controllerHarness(t,{get:async () => {
    if (++reads===1) throw Error('Retryable read failure');
    return structuredClone(fixture.status);
  },post:async () => {throw Error('A status retry must not mutate the server');}});
  assert.equal(controller.status.value,null);
  await controller.reload();
  assert.equal(reads,2);
  assert.equal(controller.error.value,'');
  assert.ok(controller.status.value);
});
