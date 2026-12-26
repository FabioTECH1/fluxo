import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { stripTypeScriptTypes } from 'node:module';
import { parse, compileScript } from '@vue/compiler-sfc';
import * as vue from 'vue';
import * as vueRouter from 'vue-router';

const { createRenderer, h, nextTick, ref } = vue;
const { createRouter, createMemoryHistory } = vueRouter;
let moduleID = 0;
const box = { setup: (_, { slots }) => () => h('div', slots.default?.()) };
// Browser layout/transitions and modal focus management are outside this suite.
// All notification components, AppButton, RouterLink and router matching are real.
const modal = {
  props: ['modelValue', 'title'],
  setup: (props, { slots }) => () => props.modelValue
    ? h('section', { role: 'dialog', 'aria-label': props.title }, [slots.default?.(), slots.footer?.()]) : null,
};
async function loadModule(source, bindings = {}) {
  const key = `notificationTest${++moduleID}`;
  globalThis[key] = { vue: { ...vue, TransitionGroup: box }, 'vue-router': vueRouter, ...bindings };
  const javascript = stripTypeScriptTypes(source).replace(/^import ([\s\S]+?) from ['"]([^'"]+)['"];?$/gm, (_, imported, path) => {
    if (path.endsWith('/runtimeUpdateDetails')) return `import ${imported} from ${JSON.stringify(new URL('../src/utils/runtimeUpdateDetails.ts', import.meta.url).href)};`;
    if (path.endsWith('/apiError')) return `import ${imported} from ${JSON.stringify(new URL('../src/utils/apiError.ts', import.meta.url).href)};`;
    assert.ok(path in globalThis[key], `Missing test binding: ${path}`);
    if (imported.startsWith('{')) return `const ${imported.replace(/\bas\b/g, ':')} = globalThis.${key}[${JSON.stringify(path)}];`;
    return `const ${imported} = globalThis.${key}[${JSON.stringify(path)}];`;
  });
  try {
    return await import('data:text/javascript;base64,' + Buffer.from(javascript).toString('base64'));
  } finally {
    delete globalThis[key];
  }
}
const updateSource = await readFile(new URL('../src/composables/usePanelUpdates.ts', import.meta.url), 'utf8');
async function component(path, bindings = {}) {
  if (path === 'UpdateAvailableBanner' && !bindings['../composables/usePanelUpdates']) {
    bindings['../composables/usePanelUpdates'] = await loadModule(updateSource, bindings);
  }
  const { descriptor } = parse(await readFile(new URL(`../src/components/${path}.vue`, import.meta.url), 'utf8'));
  const compiled = compileScript(descriptor, { id: path, inlineTemplate: true });
  return (await loadModule(compiled.content, bindings)).default;
}
function node(type, text = '') { return { type, text, children: [], props: {}, parent: null }; }
const renderer = createRenderer({
  createElement: type => node(type), createText: text => node('#text', text), createComment: text => node('#comment', text),
  setText: (target, text) => { target.text = text; },
  setElementText: (target, text) => { target.text = text; target.children = []; },
  parentNode: target => target.parent,
  nextSibling: target => target.parent?.children[target.parent.children.indexOf(target) + 1] || null,
  patchProp: (target, key, _old, value) => { target.props[key] = value; },
  insert(target, parent, anchor = null) {
    if (target.parent) target.parent.children.splice(target.parent.children.indexOf(target), 1);
    target.parent = parent;
    const position = anchor ? parent.children.indexOf(anchor) : -1;
    parent.children.splice(position < 0 ? parent.children.length : position, 0, target);
  },
  remove(target) { target.parent?.children.splice(target.parent.children.indexOf(target), 1); target.parent = null; },
});
function nodes(root, match) { return [...(match(root) ? [root] : []), ...root.children.flatMap(child => nodes(child, match))]; }
function text(root) { return (root.type === '#comment' ? '' : root.text) + root.children.map(text).join(''); }
const buttons = (root, label) => nodes(root, item => item.type === 'button' && text(item).trim() === label);
const links = (root, label) => nodes(root, item => item.type === 'a' && text(item).trim() === label);
const labelled = (root, label) => nodes(root, item => item.props['aria-label'] === label);
async function settle() { await new Promise(resolve => setImmediate(resolve)); await nextTick(); }
async function navigate(router, to) { await router.push(to); await settle(); }
async function mount(view, path = '/overview', base = '/') {
  const router = createRouter({ history: createMemoryHistory(base), routes: [
    { path: '/overview', component: box },
    { path: '/runtime', component: box, children: [
      { path: '', redirect: '/runtime/php' },
      { path: 'php', name: 'php', alias: '/php-alias', component: box, children: [{ path: 'details', component: box }] },
      { path: 'node', component: box, children: [{ path: 'details', component: box }] },
      { path: 'php-other', component: box }, { path: 'node-other', component: box },
    ] },
    { path: '/sites/:id/deployments', name: 'deployments', alias: '/projects/:id/deployments', component: box },
    { path: '/settings/source-control', component: box },
    { path: '/:pathMatch(.*)*', component: box },
  ] });
  await navigate(router, path);
  const root = node('root');
  const app = renderer.createApp(view);
  app.use(router);
  app.mount(root);
  await settle();
  return { root, app, router };
}
const navigation = await loadModule(await readFile(new URL('../src/composables/useNotificationNavigation.ts', import.meta.url), 'utf8'));
const toast = await loadModule(await readFile(new URL('../src/composables/useToast.ts', import.meta.url), 'utf8'));
const icons = Object.fromEntries(['ArrowUpTrayIcon', 'XCircleIcon', 'XMarkIcon', 'ArrowPathIcon', 'ArrowRightIcon', 'CheckCircleIcon', 'ExclamationTriangleIcon', 'InformationCircleIcon'].map(name => [name, box]));
const common = {
  './Card.vue': box, './StatusBadge.vue': box,
  './PasswordInput.vue': box, './ErrorAlert.vue': box,
  '@heroicons/vue/24/outline': icons,
  '../composables/useNotificationNavigation': navigation,
  '../composables/useToast': toast,
  './BaseModal.vue': modal,
};
const appButton = await component('AppButton', common);
common['./AppButton.vue'] = appButton;
common['./NoticeBanner.vue'] = await component('NoticeBanner', common);
common['./RuntimeUpdateDetailsModal.vue'] = box;
common['./UpdateNotice.vue'] = await component('UpdateNotice', common);
common['./PersistentFailureBanner.vue'] = await component('PersistentFailureBanner', common);
const toastContainer = await component('ToastContainer', common);
const errorAlert = await component('ErrorAlert', common);

async function runtimeFixture(runtime) {
  let starts = 0; let stops = 0; let dismissals = 0; let closes = 0;
  const state = ref(runtime === 'php'
    ? { branches: [{ version: '8.4', notice: true, update_available: true }], failures: [] }
    : { snapshot: { notice: true, update_available: true, candidate: { version: '24.16.0' } } });
  const attention = ref(null);
  const detailsOperation = ref(null);
  const updates = { state, attention, detailsOperation, failureAction: () => null,
    updateReviewRequest:ref(null), repairReviewRequest: ref(null), busy: ref(false), locked: ref(false),
    start: () => starts++, stop: () => stops++,
    dismiss: async () => { dismissals++; }, closeDetails() { closes++; detailsOperation.value = null; } };
  const name = runtime === 'php' ? 'PHP' : 'Node';
  const view = await component(`${name}UpdateNotice`, { ...common,
    [`../composables/use${name}Updates`]: { [`use${name}Updates`]: () => updates, [`${runtime}UpdateError`]: String },
  });
  return { view, state, attention, detailsOperation, updates,
    counts: () => ({ starts, stops, dismissals, closes }),
    availability: runtime === 'php' ? 'PHP updates' : 'Node.js updates',
    dismissLabel: runtime === 'php' ? 'Dismiss PHP update notifications' : 'Dismiss Node.js update notification',
    actionLabel:'Show details',
  };
}

for (const runtime of ['php', 'node']) {
  test(`${runtime} availability survives destination and route changes, preserving dismiss, polling and eligibility`, async t => {
    const fixture = await runtimeFixture(runtime);
    const { root, app, router } = await mount(fixture.view, '/overview', '/demo');
    t.after(() => app.unmount());
    assert.equal(labelled(root, fixture.availability).length, 1);
    assert.equal(nodes(root,n=>n.type==='button'&&text(n)===fixture.actionLabel).length,1);
    const message = text(root);
    for (const path of [`/runtime/${runtime}`, `/runtime/${runtime}/`]) {
      await navigate(router, path);
      assert.equal(labelled(root, fixture.availability).length, 1);
      assert.equal(text(root), message);
      assert.equal(links(root, fixture.actionLabel).length, 0);
      assert.equal(labelled(root, fixture.dismissLabel).length, 1);
    }
    await labelled(root, fixture.dismissLabel)[0].props.onClick(); await settle();
    assert.equal(fixture.counts().dismissals, 1);
    // Descendants are distinct pages, never hidden by a loose path prefix.
    for (const path of [`/runtime/${runtime}/details`, `/runtime/${runtime}-other`, '/overview', runtime === 'php' ? '/runtime/node' : '/runtime/php']) {
      await navigate(router, path);
      assert.equal(labelled(root, fixture.availability).length, 1);
      assert.equal(nodes(root,n=>n.type==='button'&&text(n)===fixture.actionLabel).length,1);
    }
    const saved = runtime === 'php' ? fixture.state.value.branches[0] : fixture.state.value.snapshot;
    saved.update_available = false; await nextTick();
    assert.equal(labelled(root, fixture.availability).length, 0, 'stale availability is still ineligible');
    saved.update_available = true; saved.notice = false; await nextTick();
    assert.equal(labelled(root, fixture.availability).length, 0, 'dismissed availability is still ineligible');
    assert.deepEqual(fixture.counts(), { starts: 1, stops: 0, dismissals: 1, closes: 0 });
    app.unmount();
    assert.equal(fixture.counts().stops, 1);
  });

  test(`${runtime} persistent errors retain details and controls while only destination links disappear`, async t => {
    const fixture = await runtimeFixture(runtime);
    const failure = { id: 'failed-apply', kind: 'apply', version: '8.4', status: 'recovery_required', message: 'Recovery is required after the failed update.', output: 'Original package failure' };
    if (runtime === 'php') fixture.state.value.failures.push(failure);
    else fixture.attention.value = failure;
    const { root, app, router } = await mount(fixture.view, `/runtime/${runtime}/`);
    t.after(() => app.unmount());
    const openLabel = runtime === 'php' ? 'Open PHP' : 'Open Node.js';
    assert.ok(text(root).includes('needs attention.'));
    assert.ok(text(root).includes(failure.message));
    assert.equal(links(root, openLabel).length, 0);
    assert.equal(labelled(root, fixture.availability).length, runtime === 'php' ? 1 : 0, 'existing Node attention precedence remains');
    buttons(root, 'View error')[0].props.onClick(); await nextTick();
    assert.equal(nodes(root, item => item.props.role === 'dialog').length, 1);
    assert.ok(text(root).includes(runtime === 'php' ? failure.output : failure.message));
    assert.equal(labelled(root, 'Copy error output').length, 1);
    assert.equal(buttons(root, 'Close').length, 1);
    assert.equal(buttons(root, 'Dismiss').length, 0, 'runtime failure remains nondismissible');
    assert.equal(links(root, openLabel).length, 0, 'modal destination action is also redundant');
    await navigate(router, '/overview');
    assert.equal(links(root, openLabel).length, 2, 'banner and open modal both regain navigation');
    await navigate(router, `/runtime/${runtime}`);
    assert.equal(links(root, openLabel).length, 0);
    buttons(root, 'Close')[0].props.onClick(); await nextTick();
    assert.equal(nodes(root, item => item.props.role === 'dialog').length, 0);
    assert.ok(text(root).includes(failure.message), 'closing details keeps the error banner');
  });

  test(`${runtime} destination notice keeps pending dismiss state and reports dismissal errors`, async t => {
    const fixture = await runtimeFixture(runtime);
    const api = toast.useToast();
    let reject; let calls = 0;
    fixture.updates.dismiss = () => { calls++; return new Promise((_, fail) => { reject = fail; }); };
    const view = { setup: () => () => h('div', [h(fixture.view), h(toastContainer)]) };
    const { root, app } = await mount(view, `/runtime/${runtime}`);
    t.after(() => { app.unmount(); for (const notice of [...api.toasts.value]) api.removeToast(notice.id); });
    const pending = labelled(root, fixture.dismissLabel)[0].props.onClick(); await nextTick();
    assert.equal(labelled(root, fixture.dismissLabel)[0].props.disabled, true);
    await labelled(root, fixture.dismissLabel)[0].props.onClick(); assert.equal(calls, 1, 'duplicate dismiss is guarded');
    reject(new Error('Dismissal failed')); await pending; await settle();
    assert.equal(labelled(root, fixture.dismissLabel)[0].props.disabled, false);
    assert.equal(labelled(root, fixture.availability).length, 1);
    assert.ok(text(root).includes('Dismissal failed'));
    assert.ok(nodes(root, item => item.props.role === 'alert').length, 'error toast stays visible on destination');
  });
}

test('Node recovery details preserve Close on destination and regain navigation elsewhere', async t => {
  const fixture = await runtimeFixture('node');
  fixture.detailsOperation.value = { id: 'restored', status: 'rolled_back', message: 'Previous Node.js runtime restored' };
  const { root, app, router } = await mount(fixture.view, '/runtime/node');
  t.after(() => app.unmount());
  assert.ok(text(root).includes('Previous Node.js runtime restored'));
  assert.equal(links(root, 'Open Node.js').length, 0);
  assert.equal(buttons(root, 'Close').length, 1);
  await navigate(router, '/runtime/php');
  assert.equal(links(root, 'Open Node.js').length, 1);
  await navigate(router, '/runtime/node/');
  assert.equal(links(root, 'Open Node.js').length, 0);
  buttons(root, 'Close')[0].props.onClick(); await nextTick();
  assert.equal(fixture.counts().closes, 1);
  assert.equal(nodes(root, item => item.props.role === 'dialog').length, 0);
});

test('notification destination matching follows router aliases, params and exact query/hash views', async t => {
  const to = ref('/runtime/php');
  const view = { setup: () => () => h(common['./UpdateNotice.vue'], { message: 'Saved notice', to: to.value, dismissLabel: 'Dismiss notice' }) };
  const { root, app, router } = await mount(view, '/php-alias/');
  t.after(() => app.unmount());
  const shown = () => links(root, 'Review updates').length === 1;
  assert.equal(shown(), false, 'aliases and trailing slashes resolve to the same page');
  to.value = { name: 'php' }; await nextTick(); assert.equal(shown(), false);
  to.value = '/RUNTIME/PHP/'; await nextTick(); assert.equal(shown(), false, 'router default case-insensitive matching');
  to.value = '/runtime'; await nextTick(); assert.equal(shown(), true, 'redirect links are kept conservatively without evaluating redirect functions');
  to.value = '/runtime/php/details'; await nextTick(); assert.equal(shown(), true, 'a child page is different');
  await navigate(router, '/sites/7/deployments?deployment_id=11&tab=logs#output');
  for (const [destination, expected, reason] of [
    ['/sites/7/deployments?tab=logs&deployment_id=11#output', false, 'query key order is irrelevant'],
    [{ name: 'deployments', params: { id: 7 }, query: { deployment_id: 11, tab: 'logs' }, hash: '#output' }, false, 'named routes and numeric raw values normalize'],
    ['/projects/7/deployments/?tab=logs&deployment_id=11#output', false, 'alias with params'],
    ['/sites/8/deployments?tab=logs&deployment_id=11#output', true, 'different site param'],
    ['/sites/7/deployments?tab=logs&deployment_id=12#output', true, 'different deployment log'],
    ['/sites/7/deployments?tab=summary&deployment_id=11#output', true, 'different query tab'],
    ['/sites/7/deployments?tab=logs&deployment_id=11#summary', true, 'different hash section'],
    ['/sites/7/deployments', true, 'clearing query/hash can change the selected view'],
  ]) {
    to.value = destination; await nextTick(); assert.equal(shown(), expected, reason);
    assert.ok(text(root).includes('Saved notice')); assert.equal(labelled(root, 'Dismiss notice').length, 1);
  }
  await navigate(router, '/sites/7/deployments?filter=one&filter=two');
  to.value = '/sites/7/deployments?filter=one&filter=two'; await nextTick(); assert.equal(shown(), false);
  to.value = '/sites/7/deployments?filter=two&filter=one'; await nextTick(); assert.equal(shown(), true, 'repeated-value order may be meaningful');
});

for (const type of ['info', 'warning', 'error', 'success', 'loading']) {
  test(`${type} toast remains visible while both responsive navigation actions follow route changes`, async t => {
    const api = toast.useToast();
    const id = api.showToast({ type, title: `${type} notice`, description: 'Details '.repeat(40), duration: null,
      action: { label: 'View logs', to: '/sites/7/deployments?deployment_id=11', dismissOnClick: false } });
    const { root, app, router } = await mount(toastContainer, '/sites/7/deployments?deployment_id=11');
    t.after(() => { app.unmount(); api.removeToast(id); });
    assert.ok(text(root).includes(`${type} notice`));
    assert.equal(nodes(root, item => item.props.role === (type === 'error' ? 'alert' : 'status')).length, 1);
    assert.equal(links(root, 'View logs').length, 0);
    assert.equal(buttons(root, 'View logs').length, 0, 'hidden navigation must not fall through to a callback button');
    assert.equal(labelled(root, `Dismiss ${type} notice`).length, type === 'loading' ? 0 : 1, 'loading stays nondismissible by default');
    buttons(root, 'Show details')[0].props.onClick(); await nextTick();
    assert.equal(buttons(root, 'Hide details').length, 1, 'expansion stays available');
    for (const path of ['/sites/7/deployments?deployment_id=12', '/sites/8/deployments?deployment_id=11', '/overview']) {
      await navigate(router, path);
      assert.equal(links(root, 'View logs').length, 2, 'desktop and mobile navigation remain available for different views');
    }
    await navigate(router, '/sites/7/deployments/?deployment_id=11');
    assert.equal(links(root, 'View logs').length, 0);
    assert.ok(api.toasts.value.some(item => item.id === id), 'route changes never remove the toast');
    if (type === 'loading') api.removeToast(id);
    else labelled(root, `Dismiss ${type} notice`)[0].props.onClick();
    await nextTick();
    assert.equal(api.toasts.value.some(item => item.id === id), false);
  });
}

test('callback toast actions, failure details and ordinary controls remain usable on destination', async t => {
  const api = toast.useToast(); let clicks = 0; let dismissals = 0;
  const id = api.showToast({ type: 'warning', title: 'Previous runtime restored', duration: null,
    action: { label: 'Review details', onClick: () => clicks++, dismissOnClick: false } });
  const view = { setup: () => () => h('div', [h(toastContainer),
    h(errorAlert, { message: 'Original failure', details: 'Complete diagnostic' }),
    h(common['./PersistentFailureBanner.vue'], { title: 'Other failure', output: 'Diagnostic', onDismiss: () => dismissals++ }),
    h(appButton, { to: '/runtime/php' }, () => 'Ordinary navigation'),
  ]) };
  const { root, app, router } = await mount(view, '/runtime/php');
  t.after(() => { app.unmount(); api.removeToast(id); });
  assert.equal(buttons(root, 'Review details').length, 2);
  buttons(root, 'Review details')[0].props.onClick(); await nextTick();
  assert.equal(clicks, 1); assert.ok(api.toasts.value.some(item => item.id === id));
  assert.equal(links(root, 'Ordinary navigation').length, 1, 'AppButton navigation outside notifications is unaffected');
  buttons(root, 'Show details')[0].props.onClick(); await nextTick();
  assert.ok(text(root).includes('Complete diagnostic'));
  buttons(root, 'View error')[0].props.onClick(); await nextTick();
  buttons(root, 'Dismiss')[0].props.onClick(); assert.equal(dismissals, 1);
  await navigate(router, '/runtime/php/');
  assert.equal(buttons(root, 'Review details').length, 2);
});

test('Fluxo release notice opens dismissible notes without dismissing the update', async t => {
  const storage = new Map();
  const original = globalThis.localStorage;
  globalThis.localStorage = { getItem: key => storage.get(key), setItem: (key, value) => storage.set(key, value) };
  t.after(() => { globalThis.localStorage = original; });
  const status = { check_available: true, update_available: true, current_version: '1.0.0', latest_version: '1.0.1', release_notes: '## Changes\n- Faster checks', release_url: 'https://github.com/FabioTECH1/fluxo/releases/tag/v1.0.1' };
  const view = await component('UpdateAvailableBanner', { ...common, '../api/client': { apiClient: { getUpdateStatus: async () => status } } });
  const { root, app, router } = await mount(view, '/runtime/php');
  t.after(() => app.unmount());
  assert.ok(text(root).includes('Fluxo v1.0.1 is available.'));
  assert.equal(links(root, 'View on GitHub').length, 0);
  buttons(root, 'Release notes')[0].props.onClick(); await nextTick();
  assert.match(text(root), /Faster checks/);
  assert.equal(links(root, 'View on GitHub')[0].props.href, status.release_url);
  buttons(root, 'Close')[0].props.onClick(); await nextTick();
  assert.doesNotMatch(text(root), /Faster checks/);
  await navigate(router, '/runtime/node');
  assert.equal(buttons(root, 'Release notes').length, 1);
  labelled(root, 'Dismiss Fluxo 1.0.1 update notice')[0].props.onClick(); await nextTick();
  assert.equal(labelled(root, 'Fluxo update').length, 0);
  app.unmount();
  const dismissed = await mount(view); assert.equal(labelled(dismissed.root, 'Fluxo update').length, 0); dismissed.app.unmount();
  storage.clear(); status.check_available = false;
  const unavailable = await mount(view); assert.equal(labelled(unavailable.root, 'Fluxo update').length, 0); unavailable.app.unmount();
});

test('panel update requires a password, submits once and resumes a running job without resubmitting', async t => {
  const status = {check_available:true, update_available:true, current_version:'0.4.70', latest_version:'0.4.71', release_url:'https://github.com/FabioTECH1/fluxo/releases/tag/v0.4.71'};
  let job = { phase:'idle' };
  const calls = [];
  const apiClient = {
    getUpdateStatus: async () => status,
    get: async () => job,
    post: async (path, body) => {
      calls.push([path, body]);
      job = {id:'operation',from:'0.4.70',phase:'queued', target:body.target};
      return job;
    },
  };
  const password = {setup: (_, {emit}) => () => h('input', {onInput: value => emit('update:modelValue', value)})};
  const view = await component('UpdateAvailableBanner', {...common,'../api/client':{apiClient},'./PasswordInput.vue':password});
  globalThis.location = {protocol:'http:'};
  t.after(()=>delete globalThis.location);
  const insecure = await mount(view);
  assert.equal(buttons(insecure.root,'Review update').length,0);
  insecure.app.unmount();
  globalThis.location.protocol='https:';
  const first = await mount(view);
  let checks = 0;
  apiClient.getUpdateStatus = async refresh => {
    assert.equal(refresh, true);
    checks++;
    return {...status,latest_version:'0.4.72',release_url:status.release_url.replace('0.4.71','0.4.72')};
  };
  const review = buttons(first.root, 'Review update')[0];
  review.props.onClick(); review.props.onClick(); await settle();
  assert.equal(checks,1);
  assert.match(text(first.root), /0\.4\.70\s*to v0\.4\.72/);
  apiClient.getUpdateStatus = async () => status;
  const form = nodes(first.root,n=>n.type==='form')[0];
  const submit = () => form.props.onSubmit({preventDefault(){}});
  submit(); await settle(); assert.equal(calls.length,0);
  nodes(first.root,n=>n.type==='input')[0].props.onInput('temporary');
  submit(); submit(); await settle();
  assert.deepEqual(calls,[['/api/v1/panel-update',{target:'0.4.72',password:'temporary'}]]);
  assert.match(text(first.root),/Preparing the Fluxo update/);
  assert.match(text(first.root), /0\.4\.70\s*to v0\.4\.72/);
  first.app.unmount();
  job.phase='completed';
  job.target='0.4.71';
  apiClient.getVersion=async()=>({version:'0.4.70'});
  const rolledBack=await mount(view);
  assert.match(text(rolledBack.root), /differs from the last update/);
  assert.equal(buttons(rolledBack.root,'Review update').length,1);
  rolledBack.app.unmount();
  status.update_available=false;
  job.phase='installation_failed';
  const failed=await mount(view);
  assert.match(text(failed.root), /setup did not finish/);
  failed.app.unmount();
  job.phase='verifying';
  job.scheduler_wait=true;
  const waiting=await mount(view);
  assert.match(text(waiting.root),/Waiting for scheduled tasks to finish/);
  assert.match(text(labelled(waiting.root, 'Update progress')[0]), /Waiting for scheduled tasks…/);
  assert.doesNotMatch(text(labelled(waiting.root, 'Update progress')[0]), /Installing update…/);
  assert.equal(buttons(waiting.root,'Review update').length,0);
  waiting.app.unmount();
  job.phase='blocked';
  const busy=await mount(view);
  assert.match(text(busy.root),/Try again in a minute/);
  busy.app.unmount();
  delete job.scheduler_wait;
  job.phase='installing';
  const second = await mount(view); t.after(()=>second.app.unmount());
  assert.match(text(second.root),/Installing Fluxo v0.4.71/);
  assert.equal(buttons(second.root,'Review update').length,0);
  assert.equal(calls.length,1);
});

test('panel update keeps its install step during reconnects and confirms success from the running version', async t => {
  const job = { id: 'current', from: '0.4.74-test.1', target: '0.4.74-test.2', phase: 'verifying' };
  let offline = false, reloads = 0, resolveVersion;
  const apiClient = {
    getUpdateStatus: async () => ({}),
    get: async () => { if (offline) throw Error('offline'); return job; },
    getVersion: () => new Promise(resolve => { resolveVersion = resolve; }),
  };
  const view = await component('UpdateAvailableBanner', {...common,'../api/client':{apiClient}});
  t.mock.timers.enable({apis:['setTimeout']});
  const page = await mount(view);
  t.after(() => { page.app.unmount(); delete globalThis.window; });
  globalThis.window = { location: { reload: () => reloads++ } };

  const rows = () => nodes(labelled(page.root, 'Update progress')[0], n => n.type === 'li');
  const states = () => rows().map(n => text(n.children.at(-1)));
  const labels = () => rows().map(n => text(n.children.at(-2)));
  const activeStep = () => nodes(page.root, n => n.props['aria-current'] === 'step')
    .map(n => text(n.children.at(-2)));
  const advance = async () => { t.mock.timers.tick(3000); await settle(); };
  const installerRow = rows()[1];
  assert.deepEqual(activeStep(), ['Verifying installer…']);
  assert.deepEqual(labels(), ['Update requested', 'Verifying installer…', 'Update installation', 'Dashboard connection', 'Version check']);
  assert.deepEqual(states(), ['complete', 'current', 'pending', 'pending', 'pending']);

  job.phase = 'installing';
  await advance();
  assert.equal(rows()[1], installerRow, 'the same checklist row stays mounted when its wording changes');
  assert.equal(labels()[1], 'Installer verified');
  assert.deepEqual(activeStep(), ['Installing update…']);
  const installing = ['complete', 'complete', 'current', 'pending', 'pending'];
  assert.deepEqual(states(), installing);

  offline = true;
  await advance();
  assert.match(text(page.root), /Reconnecting to Fluxo/);
  assert.deepEqual(activeStep(), ['Installing update…']);
  assert.deepEqual(states(), installing);

  offline = false;
  await advance();
  assert.match(text(page.root), /Installing Fluxo v0\.4\.74-test\.2/);
  assert.deepEqual(states(), installing);

  offline = true;
  await advance();
  assert.deepEqual(states(), installing);
  offline = false;
  job.phase = 'completed';
  await advance();
  assert.match(text(page.root), /Confirming the installed version/);
  assert.deepEqual(states(), ['complete', 'complete', 'complete', 'complete', 'current']);
  assert.equal(labels()[2], 'Update installed');
  assert.equal(labels()[3], 'Dashboard reconnected');
  assert.deepEqual(activeStep(), ['Confirming installed version…']);
  assert.equal(buttons(page.root, 'Refresh dashboard').length, 0);

  resolveVersion({version: job.target});
  await settle();
  assert.equal(reloads, 0);
  assert.deepEqual(states(), ['complete', 'complete', 'complete', 'complete', 'complete']);
  assert.equal(labels()[4], 'Installed version confirmed');
  buttons(page.root,'Refresh dashboard')[0].props.onClick();
  assert.equal(reloads, 1);
});

test('review never opens a stale confirmation when the release disappears or the check fails', async t => {
  globalThis.location = {protocol:'https:'};
  t.after(() => delete globalThis.location);
  for (const failed of [true, false]) {
    const apiClient = {
      getUpdateStatus: async manual => {
        if (manual && failed) throw Error('unavailable');
        return {check_available:true, update_available:!manual, current_version:'0.4.71', latest_version:'0.4.72', release_url:'https://github.com/FabioTECH1/fluxo/releases/tag/v0.4.72'};
      },
      get: async () => ({phase:'idle'}),
    };
    const view = await component('UpdateAvailableBanner', {...common, '../api/client':{apiClient}});
    const page = await mount(view);
    buttons(page.root,'Review update')[0].props.onClick(); await settle();
    assert.equal(nodes(page.root,n=>n.type==='form').length,0);
    assert.equal(buttons(page.root,'Review update').length,0);
    if (failed) assert.match(text(page.root),/Couldn’t check for updates/);
    page.app.unmount();
  }
});

test('new Fluxo offers discard old pre-install warnings but identify unresolved setup failures', async t => {
  globalThis.location = {protocol:'https:'};
  t.after(() => delete globalThis.location);
  for (const phase of ['incompatible','blocked','verification_failed','installation_failed','interrupted']) {
    const apiClient = {
      getUpdateStatus: async () => ({check_available:true, update_available:true, current_version:'0.4.71', latest_version:'0.4.73', release_url:'https://github.com/FabioTECH1/fluxo/releases/tag/v0.4.73'}),
      get: async () => ({id:'previous',from:'0.4.71',target:'0.4.72',phase}),
    };
    const view = await component('UpdateAvailableBanner', {...common, '../api/client':{apiClient}});
    const page = await mount(view);
    if (['interrupted','installation_failed'].includes(phase)) assert.match(text(page.root), /v0\.4\.72/);
    else assert.match(text(page.root), /v0\.4\.73 is available/);
    assert.equal(buttons(page.root,'Review update').length,1);
    page.app.unmount();
  }
});

test('System owns the update card and shares one check and global dialogs across cached navigation', async t => {
  const status = ref(null);
  const checks = [];
  const apiClient = {
    getUpdateStatus: async manual => {
      checks.push(manual);
      return {check_available: true, current_version: '0.4.72', update_available: manual,
        latest_version: '0.4.73', release_url: 'https://github.com/FabioTECH1/fluxo/releases/tag/v0.4.73',
        release_notes: 'Shared notes'};
    },
    get: async () => ({phase:'idle'}),
  };
  const updates = await loadModule(updateSource, {'../api/client': {apiClient}});
  const system = await component('../views/SettingsSystem', {
    '../components/Card.vue': box, '../components/ToggleSwitch.vue': box,
    '../components/StatusBadge.vue': box, '../components/AppButton.vue': appButton,
    '../components/StatusNotice.vue': box, '../composables/usePanelUpdates': updates,
    '../composables/useServerSystem': { useServerSystem: () => ({status, refresh: () => {}}) },
  });
  const banner = await component('UpdateAvailableBanner', {...common, '../composables/usePanelUpdates': updates});
  const page = await mount({setup() {
    const route = vueRouter.useRoute();
    return () => h('main', [
      h(banner),
      h(vue.KeepAlive, null, {default: () => h(route.path === '/settings/system' ? system : box)}),
    ]);
  }}, '/settings/system');
  t.after(() => page.app.unmount());
  for (let i = 0; i < 3; i++) {
    assert.equal(buttons(page.root, 'Check for updates').length, 1);
    assert.match(text(page.root), /Fluxo Updates.*Security Updates/);
    await navigate(page.router, '/overview');
    status.value = {updates: {state: 'enabled', editable: true}, running_kernel: String(i)};
    await settle();
    assert.doesNotMatch(text(page.root), /Fluxo Updates/);
    await navigate(page.router, '/settings/system');
  }
  buttons(page.root, 'Check for updates')[0].props.onClick();
  await settle();
  assert.equal(buttons(page.root, 'Release notes').length, 1);
  assert.equal(labelled(page.root, 'Fluxo update').length, 0);
  buttons(page.root, 'Release notes')[0].props.onClick();
  await settle();
  assert.match(text(page.root), /Shared notes/);
  buttons(page.root, 'Close')[0].props.onClick();
  await navigate(page.router, '/overview');
  assert.equal(labelled(page.root, 'Fluxo update').length, 1);
  assert.deepEqual(checks, [false, true]);
});
