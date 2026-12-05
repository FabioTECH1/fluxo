import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import * as vue from 'vue';
import { load, component, host, box, settle } from './helpers/componentHarness.mjs';
const endpoint = '/api/v1/server/go/updates';
const source = await readFile(new URL('../src/composables/useGoCompilerNotifications.ts', import.meta.url), 'utf8');
const toastSource = await readFile(new URL('../src/composables/useToast.ts', import.meta.url), 'utf8');
const deferred = () => { let resolve; const promise = new Promise(yes => { resolve=yes; }); return {promise,resolve}; };
async function fixture(t, api) {
  t.mock.timers.enable({apis:['setTimeout']});
  const toast = (await load(toastSource)).useToast();
  const module = await load(source, {'../api/client':{apiClient:api},'./useToast':{useToast:()=>toast}});
  const notifications = module.useGoCompilerNotifications();
  t.after(() => { notifications.stop(); for (const item of [...toast.toasts.value]) toast.removeToast(item.id); });
  return {toast, notifications, module};
}
test('accepted Go install uses shared indefinite progress and completes independently of the Runtime view', async t => {
  let operation = null;
  const {toast,notifications} = await fixture(t,{get:async () => ({operation})});
  notifications.start(); await settle();
  operation={id:'install',status:'running'};
  const existing=toast.showToast({type:'loading',title:'Starting Go compiler change'});
  notifications.track(operation,{action:'install',version:'go1.27.4'},existing);
  assert.equal(toast.toasts.value.length,1);
  assert.equal(toast.toasts.value[0].title,'Installing Go 1.27.4');
  assert.equal(toast.toasts.value[0].duration,null);
  assert.equal(toast.toasts.value[0].dismissible,false);
  operation={id:'install',status:'succeeded'};
  t.mock.timers.tick(2000); await settle();
  assert.equal(toast.toasts.value[0].type,'success');
  assert.equal(toast.toasts.value[0].duration,4500);
  assert.equal(toast.toasts.value[0].title,'Go 1.27.4 installed');
  assert.equal(toast.toasts.value[0].dismissible,true);
});
test('Go failure remains in the shared persistent banner after its transient toast expires',async t=>{
  let operation=null;
  const {toast,notifications,module}=await fixture(t,{get:async()=>({operation})});
  const Notice=await component('components/GoUpdateNotice.vue',{
    '../composables/useGoCompilerNotifications':module,
    '../composables/useNotificationNavigation':{useNotificationNavigation:()=>({isCurrentDestination:()=>false})},
    './AppButton.vue':box,
    './PersistentFailureBanner.vue':{props:['title','reason','dismissible'],setup:p=>()=>vue.h('div',{role:'alert','data-dismissible':p.dismissible},p.title+' '+p.reason)},
  });
  const h=host();const app=h.renderer.createApp(Notice);app.mount(h.root);t.after(()=>app.unmount());await settle();
  operation={id:'remove',status:'running'};
  notifications.track(operation,{action:'remove',version:'go1.27.3'});
  operation={id:'remove',status:'failed',error:'This compiler is selected by a site.'};
  t.mock.timers.tick(2000);await settle();
  assert.equal(toast.toasts.value[0].type,'error');
  assert.equal(toast.toasts.value[0].duration,8000);
  assert.match(h.text(),/This compiler is selected by a site/);
  assert.equal(h.find(n=>n.props.role==='alert').props['data-dismissible'],false);
  t.mock.timers.tick(8000);await settle();
  assert.equal(toast.toasts.value.length,0);
  assert.equal(notifications.failure.value.id,'remove');
  assert.match(h.text(),/needs attention/);
});
test('connection loss retains Go progress and completion follows its operation ID',async t=>{
  let broken=false,latest=null,own={id:'own',status:'running'};const reads=[];
  const {toast,notifications}=await fixture(t,{get:async path=>{reads.push(path);if(broken)throw Error('Disconnected');return path===endpoint?{operation:latest}:own;}});
  notifications.start();await settle();notifications.track(own,{action:'select',version:'go1.27.3',site_id:2});
  broken=true;t.mock.timers.tick(2000);await settle();
  assert.equal(toast.toasts.value[0].type,'loading');assert.match(toast.toasts.value[0].description,/reconnecting/);
  broken=false;latest={id:'newer',status:'succeeded'};own={id:'own',status:'succeeded'};
  t.mock.timers.tick(2000);await settle();
  assert.ok(reads.includes(endpoint+'/operations/own'));assert.equal(toast.toasts.value[0].title,'Site Go version saved');
});
test('logout clears Go progress and ignores a late private response',async t=>{
  const pending=deferred();let calls=0;
  const {toast,notifications}=await fixture(t,{get:async()=>++calls===1?{}:pending.promise});
  notifications.start();await settle();notifications.track({id:'active',status:'running'},{action:'default'});
  t.mock.timers.tick(2000);await settle();notifications.stop();
  pending.resolve({operation:{id:'active',status:'failed',error:'Private failure'}});await settle();
  assert.equal(notifications.failure.value,null);assert.equal(toast.toasts.value.length,0);
  assert.equal(notifications.snapshot.value,null);
  t.mock.timers.tick(60_000);await settle();assert.equal(calls,2);
  const late=toast.showToast({type:'loading',title:'Old request'});
  notifications.track({id:'late',status:'succeeded'},{action:'install'},late);assert.equal(toast.toasts.value.length,0);
});
test('an old status response cannot replace a newly accepted action',async t=>{
  const old=deferred();let calls=0;
  const {toast,notifications}=await fixture(t,{get:async()=>++calls===1?{}:old.promise});
  notifications.start();await settle();const refresh=notifications.refresh();
  notifications.track({id:'new',status:'running'},{action:'install',version:'go1.27.4'});
  old.resolve({operation:{id:'old',status:'failed',error:'Old error'}});await refresh;
  assert.equal(notifications.failure.value,null);assert.equal(toast.toasts.value[0].title,'Installing Go 1.27.4');
});
test('a late acceptance from before logout cannot enter a new signed-in session',async t=>{
  const {toast,notifications}=await fixture(t,{get:async()=>({})});
  notifications.start();await settle();const previous=notifications.session();notifications.stop();
  notifications.start();await settle();const id=toast.showToast({type:'loading',title:'Old submission'});
  notifications.track({id:'old-account',status:'failed',error:'Previous account details'},{action:'install'},id,previous);
  assert.equal(toast.toasts.value.length,0);assert.equal(notifications.failure.value,null);
  notifications.remember({private:'old session'},previous);
  assert.deepEqual(notifications.snapshot.value,{});
});

test('remounting the site compiler retains its selection while fresh status is pending',async t=>{
  const data=JSON.parse(await readFile(new URL('./fixtures/go-toolchain.json',import.meta.url)));
  const pending=deferred();let calls=0;
  const api={get:async()=>++calls<=2?structuredClone(data.siteStatus):pending.promise};
  const {toast,notifications,module}=await fixture(t,api);
  notifications.start();await settle();
  const updates=await load(await readFile(new URL('../src/composables/useGoCompilerUpdates.ts',import.meta.url),'utf8'),{
    '../api/client':{apiClient:api},'./useToast':{useToast:()=>toast},'./useGoCompilerNotifications':module,
  });
  const Picker=await component('components/SiteGoCompilerSettings.vue',{
    './AppButton.vue':box,'./ErrorAlert.vue':box,'./FormGroup.vue':box,'./GoCompilerReviewModal.vue':box,
    '../composables/useGoCompilerUpdates':updates,
  });
  const visible=vue.ref(true),h=host();
  const app=h.renderer.createApp({render:()=>visible.value?vue.h(Picker,{siteId:2}):null});
  app.mount(h.root);t.after(()=>app.unmount());await settle();
  const selected=()=>{const picker=h.find(n=>n.type==='select');return picker.options[picker.selectedIndex]?.props.value;};
  assert.equal(selected(),'go1.27.3');
  visible.value=false;await settle();visible.value=true;await settle();
  assert.equal(calls,3);
  assert.equal(selected(),'go1.27.3');
  assert.equal(h.find(n=>n.type==='select').props.disabled,false);
  const fresh=structuredClone(data.siteStatus);fresh.sites[0].version='go1.27.4';
  pending.resolve(fresh);await settle();
  assert.equal(selected(),'go1.27.4');
  assert.equal(notifications.snapshot.value.sites[0].version,'go1.27.4');
});
test('an existing server failure returns as a persistent notice without duplicate result toasts',async t=>{
  const failure={id:'retained',status:'interrupted',error:'Review the installed versions.'};
  const {toast,notifications}=await fixture(t,{get:async()=>({operation:failure})});
  notifications.start();await settle();await notifications.refresh();
  assert.equal(notifications.failure.value.id,'retained');assert.equal(toast.toasts.value.length,0);
});
