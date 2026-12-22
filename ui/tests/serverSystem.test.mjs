import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { stripTypeScriptTypes } from 'node:module';
import * as vue from 'vue';
import { parse, compileScript } from '@vue/compiler-sfc';
import { renderToString } from '@vue/server-renderer';
import { APIError } from '../src/utils/apiError.ts';
import { host, box, settle } from './helpers/componentHarness.mjs';
let seq=0;
async function load(source,bindings={}) {
 const key=`systemTest${++seq}`;globalThis[key]={vue,...bindings};
 const js=stripTypeScriptTypes(source).replace(/^import ([\s\S]+?) from ['"]([^'"]+)['"];?$/gm,(_,names,path)=>{if (path.endsWith('/requestID')) return `import ${names} from ${JSON.stringify(new URL('../src/utils/requestID.ts', import.meta.url).href)};`;if (path.endsWith('/apiError')) return `import ${names} from ${JSON.stringify(new URL('../src/utils/apiError.ts', import.meta.url).href)};`;
    assert.ok(path in globalThis[key],path);return `const ${names.startsWith('{')?names.replace(/\bas\b/g,':'):names} = globalThis.${key}[${JSON.stringify(path)}];`;});
 return import('data:text/javascript;base64,'+Buffer.from(js).toString('base64'));
}
const source=await readFile(new URL('../src/composables/useServerSystem.ts',import.meta.url),'utf8');
const oldBoot='00000000-0000-4000-8000-000000000001',newBoot='00000000-0000-4000-8000-000000000002';
const status=()=>({boot_id:oldBoot,updates:{state:'enabled',editable:true,automatic_reboot:'disabled',last_result:'unknown'},restart_required:{state:'required',packages:['libc6'],detail:'Ubuntu: libc6'},reboot:null});
async function fixture(options={}) {
 const store=new Map(Object.entries(options.storage||{}));globalThis.localStorage={getItem:k=>store.get(k)||null,setItem:(k,v)=>store.set(k,v),removeItem:k=>store.delete(k)};
 const data=status();let post=0;let yes=true;let invalidations=0;const confirmations=[];let resolveConfirmation;
 const api={invalidate:()=>invalidations++,getServerSystem:async()=>structuredClone(data),restartServer:async()=>{post++;return {id:'operation',boot_id:oldBoot,phase:'accepted'};},getServerRebootServices:async()=>[{unit:'nginx.service',state:'running',detail:'active/running'}],setSystemSecurityUpdates:async enabled=>({...data.updates,state:enabled?'enabled':'disabled'})};
 const mod=await load(source,{'../api/client':{apiClient:api},'./useConfirm':{useConfirm:()=>({confirm:async optionsValue=>{confirmations.push(optionsValue);if(options.deferConfirm)return new Promise(resolve=>{resolveConfirmation=resolve});return yes;}})}});
 return {flow:mod.useServerSystem(),mod,api,data,store,posts:()=>post,invalidations:()=>invalidations,cancel:()=>yes=false,confirmations,accept:()=>resolveConfirmation?.(true)};
}
async function noticeView(flow, overrides = {}) {
 const {loadVue}=await import('./helpers/loadVue.mjs');
 const toastModule=await load(await readFile(new URL('../src/composables/useToast.ts',import.meta.url),'utf8'));
 const bindings={'../composables/useToast':toastModule,'../composables/useServerSystem':{useServerSystem:()=>flow},'@heroicons/vue/24/outline':{ArrowPathIcon:{render:()=>null},CheckCircleIcon:{render:()=>null},ExclamationTriangleIcon:{render:()=>null},XMarkIcon:{render:()=>null}}};
 for(const name of ['StatusNotice','NoticeBanner','ErrorAlert','AppButton','BaseModal','DataTable','StatusBadge']) bindings[`./${name}.vue`]=(await import(await loadVue(new URL(`../src/components/${name}.vue`,import.meta.url)))).default;
 const {descriptor}=parse(await readFile(new URL('../src/components/ServerSystemNotice.vue',import.meta.url),'utf8'));
 return (await load(compileScript(descriptor,{id:'server-system-notice',inlineTemplate:true}).content,{...bindings,...overrides})).default;
}
test('confirmed restart requirement survives a failed request, reload and unknown state; only confirmed absence clears it',async()=>{
 const f=await fixture();await f.flow.refresh();assert.equal(f.flow.restartRequired.value.state,'required');
 f.api.getServerSystem=async()=>{throw Error('offline')};await f.flow.refresh();assert.equal(f.flow.restartRequired.value.state,'required');
 const second=await fixture({storage:Object.fromEntries(f.store)});assert.equal(second.flow.restartRequired.value.state,'required');second.data.restart_required.state='unknown';await second.flow.refresh();assert.equal(second.flow.restartRequired.value.state,'required');second.data.restart_required.state='not_required';await second.flow.refresh();assert.equal(second.flow.restartRequired.value,null);
});
async function submit(f) { f.flow.restart();f.flow.reviewRestart();await f.flow.confirmRestart(); }
test('opening details and cancelling confirmation have no mutation; acceptance never reports finished on same boot',async()=>{
 const f=await fixture();f.flow.restart();assert.equal(f.posts(),0);assert.equal(f.flow.restartView.value,'details');f.flow.reviewRestart();assert.equal(f.posts(),0);f.flow.restartView.value='details';await f.flow.confirmRestart();assert.equal(f.posts(),0);
 const g=await fixture();await submit(g);assert.equal(g.posts(),1);assert.equal(g.flow.stage.value,'Restarting server…');await g.flow.refresh();assert.notEqual(g.flow.stage.value,'Services running');
 g.data.reboot={id:'operation',boot_id:oldBoot,phase:'accepted'};g.data.boot_id=newBoot;await g.flow.refresh();assert.equal(g.flow.stage.value,'Services running');assert.equal(g.posts(),1);assert.equal(g.invalidations(),1);await g.flow.refresh();assert.equal(g.invalidations(),1);
});
test('ambiguous request is not resubmitted; auth expiration is distinct from offline',async()=>{
 const f=await fixture();f.api.restartServer=async()=>{throw Error('network disconnected')};await submit(f);assert.equal(f.flow.stage.value,'Restart scheduling is unconfirmed');
 f.api.getServerSystem=async()=>{throw Error('Unauthorized')};await f.flow.refresh();assert.equal(f.flow.stage.value,'Sign in again to verify the restart');assert.match(f.flow.pollError.value,/session expired/);
});
test('server reported scheduling failure retains actual diagnostic and no success claim',async()=>{
 const f=await fixture();await submit(f);f.data.reboot={id:'operation',phase:'failed',detail:'systemd scheduling failed',boot_id:oldBoot};await f.flow.refresh();assert.equal(f.flow.stage.value,'Restart not started');assert.equal(f.flow.error.value,'systemd scheduling failed');
});
test('service grace distinguishes actual running, failed and unknown; delayed returns remain waiting',async()=>{
 const f=await fixture();const flow={id:'operation',boot:oldBoot,requested:Date.now()-180000};
 assert.equal(f.mod.returnedStage(oldBoot,flow,[],180000),'Still waiting for the server');
 const failed=[{unit:'nginx.service',state:'failed'}];assert.equal(f.mod.returnedStage(newBoot,flow,failed,1000),'Server is back · Checking services');assert.match(f.mod.returnedStage(newBoot,flow,failed,100000),/need attention/);
 assert.match(f.mod.returnedStage(newBoot,flow,[{state:'unknown'}],100000),/need attention/);
 assert.match(f.mod.returnedStage(newBoot,flow,[],1000),/No managed services/);
});
test('shared warning uses existing notice frame/disclosure; no close, dismiss or arrow action',async()=>{
 const box={setup:()=>()=>vue.h('span')};
 async function component(file,bindings){const {descriptor}=parse(await readFile(new URL(`../src/components/${file}.vue`,import.meta.url),'utf8'));return (await load(compileScript(descriptor,{id:file,inlineTemplate:true}).content,bindings)).default;}
 const Notice=await component('NoticeBanner',{'@heroicons/vue/24/outline':{ArrowUpTrayIcon:box,XCircleIcon:box,ExclamationTriangleIcon:box}});
 const Status=await component('StatusNotice',{'./NoticeBanner.vue':Notice});
 const html=await renderToString(vue.createSSRApp(Status,{message:'Server restart required',tone:'warning',details:'Ubuntu: libc6'}));
 assert.match(html,/p-4 text-sm/);assert.match(html,/bg-amber-50/);assert.match(html,/Show details/);assert.match(html,/aria-expanded="false"/);assert.doesNotMatch(html,/Dismiss|aria-label="Close"|Ubuntu: libc6/);
 const f=await fixture();await f.flow.refresh();const view=await noticeView(f.flow,{'./StatusNotice.vue':Status});const output=await renderToString(vue.createSSRApp(view));assert.doesNotMatch(output,/Installed system updates require/);assert.match(output,/Show details/);assert.doesNotMatch(output,/>Restart server<|aria-expanded/);assert.doesNotMatch(output,/Dismiss|Hide notification|→/);
 f.flow.showRestartDetails();const details=await renderToString(vue.createSSRApp(view));assert.match(details,/Installed system updates require a restart to take effect/);assert.match(details,/role="dialog"/);
});

test('failed service observation after confirmed return remains unknown rather than server offline',async()=>{
 const f=await fixture();await submit(f);f.data.boot_id=newBoot;f.data.reboot={id:'operation',phase:'accepted',boot_id:oldBoot};f.api.getServerRebootServices=async()=>{throw Error('Service inspection unavailable')};await f.flow.refresh();assert.equal(f.flow.stage.value,'Server is back · Service status unavailable');assert.notEqual(f.flow.stage.value,'Services running');
});

test('duplicate confirmation clicks submit only once',async()=>{
 const f=await fixture();let release,posts=0;const wait=new Promise(done=>release=done);
 f.api.restartServer=async()=>{posts++;await wait;return {id:'operation',boot_id:oldBoot,phase:'accepted'};};
 f.flow.restart();f.flow.reviewRestart();const first=f.flow.confirmRestart();await new Promise(resolve=>setImmediate(resolve));await f.flow.confirmRestart();assert.equal(posts,1);release();await first;assert.equal(posts,1);
});

test('shared disclosure opens and closes actual details with accessible state',async()=>{
 const box={setup:()=>()=>vue.h('span')};
 async function component(file,bindings){const {descriptor}=parse(await readFile(new URL(`../src/components/${file}.vue`,import.meta.url),'utf8'));return (await load(compileScript(descriptor,{id:file,inlineTemplate:true}).content,bindings)).default;}
 const Notice=await component('NoticeBanner',{'@heroicons/vue/24/outline':{ArrowUpTrayIcon:box,XCircleIcon:box,ExclamationTriangleIcon:box}});
 const Status=await component('StatusNotice',{'./NoticeBanner.vue':Notice});
 const node=(type,text='')=>({type,text,children:[],props:{},parent:null});
 const renderer=vue.createRenderer({createElement:type=>node(type),createText:t=>node('#text',t),createComment:t=>node('#comment',t),setText:(n,t)=>n.text=t,setElementText:(n,t)=>{n.text=t;n.children=[]},parentNode:n=>n?.parent,nextSibling:n=>n?.parent?.children[n.parent.children.indexOf(n)+1]||null,patchProp:(n,k,_old,v)=>n.props[k]=v,insert:(n,p,anchor=null)=>{if(n.parent)n.parent.children.splice(n.parent.children.indexOf(n),1);n.parent=p;const at=anchor?p.children.indexOf(anchor):-1;p.children.splice(at<0?p.children.length:at,0,n)},remove:n=>{if(n?.parent){n.parent.children=n.parent.children.filter(x=>x!==n);n.parent=null}}});
 const root=node('root');const app=renderer.createApp(Status,{message:'Server restart required',details:'Ubuntu package libc6',tone:'warning'});app.mount(root);
 const all=n=>[n,...n.children.flatMap(all)];const text=n=>(n.type==='#comment'?'':n.text)+n.children.map(text).join('');
 const button=()=>all(root).find(n=>n.type==='button');assert.equal(button().props['aria-expanded'],false);button().props.onClick();await vue.nextTick();assert.equal(button().props['aria-expanded'],true);assert.match(text(root),/Hide details/);assert.match(text(root),/Ubuntu package libc6/);button().props.onClick();await vue.nextTick();assert.equal(button().props['aria-expanded'],false);assert.doesNotMatch(text(root),/Ubuntu package libc6/);app.unmount();
});

test('actual demo routes simulate settings, reject malformed policy and never pretend to reboot',async()=>{
 const source=await readFile(new URL('../../ui-site/src/api/mock.ts',import.meta.url),'utf8');
 const {demoGitHubSiteAccess}=await import('../../ui-site/src/api/githubAccessDemo.ts');
 const {trafficAPISettings}=await import('../src/utils/trafficAnalytics.ts');
 const raw=stripTypeScriptTypes(`import {APIError} from ${JSON.stringify(new URL('../src/utils/apiError.ts',import.meta.url).href)};const demoGitHubSiteAccess=${demoGitHubSiteAccess.toString()};const trafficAPISettings=${trafficAPISettings.toString()};const appVersion='demo';const createRequestID=()=> 'demo-id';\n`+source.replace(/^import .*\r?\n/gm,''));
 const {MockApiClient}=await import('data:text/javascript;base64,'+Buffer.from(raw).toString('base64'));
 const api=new MockApiClient();const first=await api.get('/api/v1/server/system');assert.equal(first.restart_required.state,'not_required');assert.equal(first.updates.last_result,'unknown');
 assert.equal((await api.put('/api/v1/server/system/security-updates',{enabled:false})).state,'disabled');assert.equal((await api.get('/api/v1/server/system')).updates.state,'disabled');await assert.rejects(api.put('/api/v1/server/system/security-updates',{enabled:'true'}),/boolean/);
 await assert.rejects(api.post('/api/v1/server/system/reboots',{boot_id:first.boot_id,confirm:true}),e=>e instanceof APIError&&e.status===409&&e.payload.code==='restart_not_scheduled'&&/No server was restarted/.test(e.message));
 const f=await fixture();f.api.getServerSystem=()=>api.getServerSystem();f.api.restartServer=boot=>api.restartServer(boot);await submit(f);assert.equal(f.flow.stage.value,'Restart not started');assert.equal(f.flow.restartPending.value,false);
 assert.equal((await api.get('/api/v1/server/system')).reboot,null);
});

test('System retains Enabled, date and failures without routine success or unknown chips; kernel refreshes from actual status or unavailable',async()=>{
 const box={setup:(_,ctx)=>()=>vue.h('div',ctx.slots.default?.())};
 const badge=(await import(await (await import('./helpers/loadVue.mjs')).loadVue(new URL('../src/components/StatusBadge.vue',import.meta.url)))).default;
 const {descriptor}=parse(await readFile(new URL('../src/views/SettingsSystem.vue',import.meta.url),'utf8'));
 const live=vue.ref({...status(),running_kernel:'6.8.0-88-generic',updates:{...status().updates,last_result:'successful',last_attempt:'23 Nov2026 02:00 UTC'}});
 const view=(await load(compileScript(descriptor,{id:'system-display',inlineTemplate:true}).content,{'../composables/usePanelUpdates':{usePanelUpdates:()=>({checking:true})},'../components/Card.vue':box,'../components/ToggleSwitch.vue':box,'../components/StatusBadge.vue':badge,'../components/AppButton.vue':box,'../components/StatusNotice.vue':box,'../composables/useServerSystem':{useServerSystem:()=>({status:live,busy:vue.ref(false),pollError:vue.ref(''),restartPending:vue.ref(false),refresh(){},restart(){},setUpdates(){}})}})).default;
 let html=await renderToString(vue.createSSRApp(view));assert.match(html,/Enabled/);assert.match(html,/23 Nov2026 02:00 UTC/);assert.match(html,/6.8.0-88-generic/);assert.doesNotMatch(html,/Successful/);
 for(const last_attempt of ['23 Nov2026 02:00 UTC','']) {
  live.value={...live.value,updates:{...live.value.updates,last_result:'unknown',last_attempt}};
  html=await renderToString(vue.createSSRApp(view));assert.match(html,/Enabled/);assert.ok(html.includes(last_attempt || 'Unavailable'));assert.doesNotMatch(html,/>Unknown<|>Successful</);
 }
 live.value={...live.value,running_kernel:null,updates:{...live.value.updates,last_result:'failed'}};html=await renderToString(vue.createSSRApp(view));assert.match(html,/Unavailable/);assert.match(html,/Failed/);assert.match(html,/Enabled/);
});

test('System reconnect after a changed boot publishes the new kernel and never substitutes an installed candidate',async()=>{
 const f=await fixture();f.data.running_kernel='6.8.0-old';await f.flow.refresh();assert.equal(f.flow.status.value.running_kernel,'6.8.0-old');
 await submit(f);f.data.boot_id=newBoot;f.data.reboot={id:'operation',boot_id:oldBoot,phase:'accepted'};f.data.running_kernel='6.8.0-new';await f.flow.refresh();assert.equal(f.flow.status.value.running_kernel,'6.8.0-new');
 f.data.running_kernel=null;await f.flow.refresh();assert.equal(f.flow.status.value.running_kernel,null);
});

async function confirmedReturn() {
 const f=await fixture();await submit(f);
 f.data.boot_id=newBoot;f.data.reboot={id:'operation',boot_id:oldBoot,phase:'accepted',requested_at:new Date().toISOString()};
 await f.flow.refresh();return f;
}
test('completed restart dismissal survives polling and reload without clearing the required warning or recovery evidence',async()=>{
 const pending=await fixture();await submit(pending);pending.flow.dismissResult();assert.equal(pending.flow.canDismissResult.value,false);assert.equal(pending.store.has('fluxo_server_restart_dismissed'),false);
 const f=await confirmedReturn();assert.equal(f.flow.canDismissResult.value,true);f.flow.dismissResult();assert.equal(f.flow.resultDismissed.value,true);
 assert.equal(f.flow.restartRequired.value.state,'required');assert.ok(f.store.has('fluxo_server_restart'));
 let finish;f.api.getServerRebootServices=()=>new Promise(resolve=>{finish=resolve});const refreshing=f.flow.refresh();await new Promise(resolve=>setImmediate(resolve));
 assert.equal(f.flow.resultDismissed.value,true,'routine polling must not flash the dismissed result');
 finish([{unit:'nginx.service',state:'running',detail:'active/running'}]);await refreshing;assert.equal(f.flow.resultDismissed.value,true);
 const restored=await fixture({storage:Object.fromEntries(f.store)});restored.data.boot_id=newBoot;restored.data.reboot={...f.data.reboot};await restored.flow.refresh();assert.equal(restored.flow.resultDismissed.value,true);assert.equal(restored.flow.restartRequired.value.state,'required');assert.equal(restored.posts(),0);
});
test('dismissed completed restarts stay hidden through disconnected reloads and notice remounts',async t=>{
 const completed=await confirmedReturn();completed.flow.dismissResult();
 const f=await fixture({storage:Object.fromEntries(completed.store)});
 f.data.boot_id=newBoot;f.data.reboot={...completed.data.reboot};
 f.api.getServerSystem=async()=>{throw new TypeError('Failed to fetch')};
 await f.flow.refresh();
 assert.equal(f.flow.resultDismissed.value,true);
 assert.equal(f.flow.restartPending.value,false,'a historical result is not a pending restart');
 assert.deepEqual(f.flow.restartSteps.value.map(step=>step.state),['complete','complete','complete']);
 const h=await mountedNotice(f,t);assert.equal(h.toast.toasts.value.length,0);
 assert.match(h.text(),/Server restart required/,'the real restart requirement stays independent');
 h.unmount();
 const remounted=await mountedNotice(f,t);assert.equal(remounted.toast.toasts.value.length,0);
 for(const failure of [new TypeError('Failed to fetch'),new APIError('',502),new APIError('',401)]) {
  f.api.getServerSystem=async()=>{throw failure};await f.flow.refresh();await settle();
  assert.equal(f.flow.resultDismissed.value,true);assert.equal(remounted.toast.toasts.value.length,0);
  assert.ok(f.flow.pollError.value,'connection and session errors remain available to the System page');
 }
 f.api.getServerSystem=async()=>structuredClone(f.data);
 await f.flow.refresh();await settle();assert.equal(f.flow.resultDismissed.value,true);assert.equal(remounted.toast.toasts.value.length,0);
 assert.equal(f.posts(),0);assert.ok(f.store.has('fluxo_server_restart'),'recovery metadata is retained');
});
test('failed service reads preserve dismissal, but a newly observed service failure stays visible after subsequent errors',async t=>{
 const f=await confirmedReturn();f.flow.dismissResult();f.flow.modalOpen.value=false;
 const h=await mountedNotice(f,t);
 f.api.getServerRebootServices=async()=>{throw new APIError('',503)};await f.flow.refresh();await settle();
 assert.equal(f.flow.resultDismissed.value,true);assert.equal(h.toast.toasts.value.length,0);
 assert.match(f.flow.pollError.value,/Could not check service status/);
 const originalNow=Date.now;Date.now=()=>originalNow()+100_000;t.after(()=>{Date.now=originalNow});
 f.api.getServerRebootServices=async()=>[{unit:'nginx.service',state:'failed',detail:'exit-code'}];await f.flow.refresh();await settle();
 assert.equal(f.flow.resultDismissed.value,false);assert.equal(f.store.has('fluxo_server_restart_dismissed'),false);
 assert.match(f.flow.stage.value,/need attention/);assert.equal(h.toast.toasts.value.length,1);
 f.api.getServerSystem=async()=>{throw new TypeError('Failed to fetch')};await f.flow.refresh();await settle();
 assert.equal(f.flow.resultDismissed.value,false);assert.equal(h.toast.toasts.value.length,1);
});

test('closing a restart warning keeps it closed through later service changes and reloads',async t=>{
 const f=await confirmedReturn();
 const originalNow=Date.now;Date.now=()=>originalNow()+100_000;t.after(()=>{Date.now=originalNow});
 const postgres=state=>({unit:'postgresql.service',state,detail:`systemd: ${state}`});
 f.api.getServerRebootServices=async()=>[postgres('unknown')];
 await f.flow.refresh();
 const h=await mountedNotice(f,t);
 assert.match(h.text(),/Some services need attention/);
 h.button('Close').props.onClick();await settle();
 for(const state of ['running','starting','stopped','failed','unknown']) {
  f.api.getServerRebootServices=async()=>[postgres(state)];
  await f.flow.refresh();await settle();
  assert.equal(f.flow.resultDismissed.value,true,state);
  assert.equal(h.toast.toasts.value.length,0,state);
  assert.equal(h.find(n=>n.props.role==='dialog'),undefined,state);
 }
 h.unmount();
 const storage=Object.fromEntries(f.store);
 // Upgrade from the previously saved service snapshot as well.
 storage.fluxo_server_restart_dismissed=JSON.stringify({id:'operation',boot:newBoot,
  result:JSON.stringify(['Server is back · Some services need attention',[['postgresql.service','unknown']]])});
 const restored=await fixture({storage});
 restored.data.boot_id=newBoot;restored.data.reboot={...f.data.reboot};
 let inspections=0;restored.api.getServerRebootServices=async()=>{inspections++;return [postgres('failed')];};
 const h2=await mountedNotice(restored,t);
 await restored.flow.refresh();await settle();
 assert.equal(restored.flow.resultDismissed.value,true);
 assert.equal(h2.toast.toasts.value.length,0);
 restored.data.boot_id='00000000-0000-4000-8000-000000000003';
 await restored.flow.refresh();await settle();
 assert.equal(restored.flow.resultDismissed.value,true);
 assert.equal(inspections,1,'an unrelated boot must not recheck the completed request');
 assert.equal(h2.toast.toasts.value.length,0);
});

test('a previously healthy result stays dismissed on an inconclusive read',async t=>{
 const f=await confirmedReturn();
 const h=await mountedNotice(f,t);
 h.button('Close').props.onClick();await settle();
 const originalNow=Date.now;Date.now=()=>originalNow()+100_000;t.after(()=>{Date.now=originalNow});
 f.api.getServerRebootServices=async()=>[{unit:'nginx.service',state:'unknown',detail:'Service state could not be read.'}];
 await f.flow.refresh();await settle();
 assert.equal(f.flow.resultDismissed.value,true);
 assert.equal(h.toast.toasts.value.length,0);
});

test('a fresh session ignores completed history and still tracks a current restart request',async t=>{
 const f=await fixture();
 f.data.boot_id=newBoot;
 f.data.reboot={id:'old-request',boot_id:oldBoot,phase:'accepted',requested_at:new Date().toISOString()};
 let inspections=0;f.api.getServerRebootServices=async()=>{inspections++;return [];};
 const h=await mountedNotice(f,t);
 await f.flow.refresh();await settle();
 assert.equal(inspections,0);assert.equal(f.flow.restartPending.value,false);
 assert.equal(h.toast.toasts.value.length,0);assert.equal(h.find(n=>n.props.role==='dialog'),undefined);
 f.data.reboot={id:'current-request',boot_id:newBoot,phase:'accepted',requested_at:new Date().toISOString()};
 await f.flow.refresh();await settle();
 assert.equal(f.flow.restartPending.value,true);assert.equal(h.toast.toasts.value.length,1);
 assert.equal(f.posts(),0);
});

test('a restart dialog does not reopen when the authenticated notice remounts',async t=>{
 const f=await confirmedReturn();const h=await mountedNotice(f,t);
 assert.ok(h.find(n=>n.props.role==='dialog'));
 h.unmount();
 const restored=await mountedNotice(f,t);
 assert.equal(restored.find(n=>n.props.role==='dialog'),undefined);
 assert.equal(restored.toast.toasts.value.length,1,'an unread result remains available in the toast');
});

test('dismissal of an older result never hides a different server-recorded restart',async()=>{
 const f=await confirmedReturn();f.flow.dismissResult();
 f.data.reboot={id:'another-client',boot_id:newBoot,phase:'accepted',requested_at:new Date().toISOString()};
 await f.flow.refresh();assert.equal(f.flow.resultDismissed.value,false);assert.equal(f.flow.restartPending.value,true);
 assert.equal(f.flow.stage.value,'Restarting server…');
 assert.deepEqual(f.flow.restartSteps.value.map(step=>step.state),['complete','current','pending']);
 assert.equal(f.posts(),1,'observing a new record never submits another restart');
});
test('a dismissed offline result permits opening restart details but cannot bypass a fresh status check',async()=>{
 const f=await confirmedReturn();f.flow.dismissResult();
 f.api.getServerSystem=async()=>{throw new TypeError('Failed to fetch')};await f.flow.refresh();
 f.flow.restart();assert.equal(f.flow.restartView.value,'details');f.flow.reviewRestart();await f.flow.confirmRestart();
 assert.equal(f.posts(),1);assert.match(f.flow.error.value,/Refresh server status/);
 f.api.getServerSystem=async()=>structuredClone(f.data);await f.flow.refresh();
 f.flow.restart();f.flow.reviewRestart();
 f.data.reboot={id:'another-client',boot_id:newBoot,phase:'accepted',requested_at:new Date().toISOString()};
 await f.flow.confirmRestart();assert.equal(f.posts(),1);assert.match(f.flow.error.value,/restart is already pending/);
 assert.equal(f.flow.resultDismissed.value,false);assert.equal(f.flow.restartPending.value,true);
});
test('new failures and unavailable or unauthenticated observations are not hidden by a prior success dismissal',async t=>{
 const f=await confirmedReturn();f.flow.dismissResult();
 const originalNow=Date.now;Date.now=()=>originalNow()+100_000;t.after(()=>{Date.now=originalNow});
 f.api.getServerRebootServices=async()=>[{unit:'nginx.service',state:'failed',detail:'exit-code'}];await f.flow.refresh();assert.match(f.flow.stage.value,/need attention/);assert.equal(f.flow.resultDismissed.value,false);assert.equal(f.flow.canDismissResult.value,true);
 f.api.getServerRebootServices=async()=>{throw Error('Service inspection unavailable')};await f.flow.refresh();assert.equal(f.flow.resultDismissed.value,false);assert.equal(f.flow.canDismissResult.value,false);assert.match(f.flow.stage.value,/unavailable/);
 f.api.getServerSystem=async()=>{throw Error('Unauthorized')};await f.flow.refresh();assert.equal(f.flow.resultDismissed.value,false);assert.equal(f.flow.canDismissResult.value,false);assert.match(f.flow.stage.value,/Sign in again/);
});
test('a new restart has a new dismissal identity; empty expected-service inventory does not claim site health',async()=>{
 const f=await confirmedReturn();f.flow.dismissResult();
 f.api.restartServer=async()=>{f.data.reboot={id:'second',boot_id:newBoot,phase:'accepted',requested_at:new Date().toISOString()};return f.data.reboot};
 await submit(f);assert.equal(f.flow.resultDismissed.value,false);assert.equal(f.flow.canDismissResult.value,false);
 f.data.boot_id='00000000-0000-4000-8000-000000000003';f.api.getServerRebootServices=async()=>[];await f.flow.refresh();assert.match(f.flow.stage.value,/No managed services were expected/);assert.equal(f.flow.resultDismissed.value,false);assert.equal(f.flow.canDismissResult.value,true);
});
async function mountedNotice(f,t) {
 const toastModule=await load(await readFile(new URL('../src/composables/useToast.ts',import.meta.url),'utf8'));
 const modal={props:['modelValue','title'],setup:(p,{slots})=>()=>p.modelValue?vue.h('div',{role:'dialog'},[vue.h('h2',p.title),slots.default?.(),slots.footer?.()]):null};
 const Resize=globalThis.ResizeObserver;globalThis.ResizeObserver=class{observe(){}disconnect(){}};t.after(()=>{globalThis.ResizeObserver=Resize});
 const view=await noticeView({...f.flow,start(){},stop(){}},{'./BaseModal.vue':modal,'../composables/useToast':toastModule});
 const {descriptor}=parse(await readFile(new URL('../src/components/ToastContainer.vue',import.meta.url),'utf8'));
 const icons=Object.fromEntries(['ArrowPathIcon','CheckCircleIcon','ExclamationTriangleIcon','InformationCircleIcon','XCircleIcon','XMarkIcon'].map(name=>[name,box]));
 const Toasts=(await load(compileScript(descriptor,{id:'restart-toasts',inlineTemplate:true}).content,{'vue':{...vue,TransitionGroup:box},'vue-router':await import('vue-router'),'@heroicons/vue/24/outline':icons,'../composables/useToast':toastModule,'../composables/useNotificationNavigation':{useNotificationNavigation:()=>({isCurrentDestination:()=>false})}})).default;
 const h=host(),app=h.renderer.createApp({setup:()=>()=>vue.h('div',[vue.h(view),vue.h(Toasts)])});app.mount(h.root);let mounted=true;const unmount=()=>{if(mounted){mounted=false;app.unmount()}};t.after(unmount);await settle();return {...h,unmount,toast:toastModule.useToast()};
}

test('minimising uses one actual shared loading toast; opening details removes it; completed Close dismisses the result',async t=>{
 const f=await fixture();await submit(f);const h=await mountedNotice(f,t);
 assert.equal(h.toast.toasts.value.length,0);assert.ok(h.find(n=>n.props.role==='dialog'));
 h.button('Minimise').props.onClick();await settle();assert.equal(h.toast.toasts.value.length,1);assert.equal(h.toast.toasts.value[0].type,'loading');assert.equal(h.toast.toasts.value[0].duration,null);assert.equal(h.find(n=>n.props.role==='dialog'),undefined);assert.equal(h.find(n=>n.props['aria-label']==='Server system status'),undefined);
 h.button('Show details').props.onClick();await settle();assert.equal(h.toast.toasts.value.length,0);assert.ok(h.find(n=>n.props.role==='dialog'));
 h.button('Minimise').props.onClick();await settle();await f.flow.refresh();await settle();assert.equal(h.toast.toasts.value.length,1,'polling does not duplicate the toast');
 f.data.boot_id=newBoot;f.data.restart_required.state='not_required';f.data.reboot={id:'operation',boot_id:oldBoot,phase:'accepted'};await f.flow.refresh();await settle();assert.equal(h.toast.toasts.value.length,1);assert.equal(h.toast.toasts.value[0].type,'success');
 h.button('Show details').props.onClick();await settle();assert.equal(h.toast.toasts.value.length,0);assert.match(h.text(),/Server restarted successfully/);assert.match(h.text(),/Nginx/);
 const steps=h.all().filter(n=>n.type==='li'&&n.props['data-state']);assert.equal(steps.length,3);assert.ok(steps.every(n=>n.props['data-state']==='complete'));assert.ok(h.all().some(n=>typeof n.props.class==='string'&&n.props.class.includes('max-h-64')));assert.ok(h.all().some(n=>n.type==='thead'&&n.props.class.includes('sticky')));
 h.button('Close').props.onClick();await settle();assert.equal(f.flow.resultDismissed.value,true);assert.equal(h.toast.toasts.value.length,0);await f.flow.refresh();await settle();assert.equal(h.toast.toasts.value.length,0);
});

test('only authoritative failed scheduling permits another explicit confirmation; ambiguous attempts never resubmit',async()=>{
 const f=await fixture();await submit(f);f.data.reboot={id:'operation',boot_id:oldBoot,phase:'failed',detail:'Scheduling failed'};await f.flow.refresh();
 f.flow.restart();assert.equal(f.flow.restartView.value,'details');f.flow.reviewRestart();await f.flow.confirmRestart();assert.equal(f.posts(),2);
 const g=await fixture();let attempts=0;g.api.restartServer=async()=>{attempts++;throw Error('Disconnected')};await submit(g);g.flow.restart();g.flow.reviewRestart();await g.flow.confirmRestart();assert.equal(attempts,1);assert.equal(g.flow.restartView.value,'progress');
});

test('completed service results and actual reboot requirements open their own view of the same flow',async()=>{
 const f=await confirmedReturn();assert.ok(f.flow.restartRequired.value);assert.equal(f.flow.canDismissResult.value,true);
 f.flow.showRestartDetails();assert.equal(f.flow.restartView.value,'details');assert.equal(f.flow.modalOpen.value,true);
 f.flow.showRestartStatus();assert.equal(f.flow.restartView.value,'progress');assert.equal(f.posts(),1);
 f.flow.dismissResult();assert.ok(f.flow.restartRequired.value);f.flow.restart();assert.equal(f.flow.restartView.value,'details');
});

const progressStates = f => f.flow.restartSteps.value.map(step=>step.state);

test('accepted restart disconnects keep the real checklist and reconnect without a red generic request failure',async()=>{
 const f=await fixture();await submit(f);assert.deepEqual(progressStates(f),['complete','current','pending']);
 const view=await noticeView(f.flow);
 for(const failure of [new TypeError('Failed to fetch'),new DOMException('Timeout','TimeoutError'),new APIError('',502),new APIError('<html>Service Unavailable</html>',503),new APIError('Gateway Timeout',504)]) {
  f.api.getServerSystem=async()=>{throw failure};await f.flow.refresh();assert.equal(f.flow.reconnecting.value,true);assert.equal(f.flow.stage.value,'Waiting for server');assert.deepEqual(progressStates(f),['complete','current','pending']);assert.equal(f.flow.canDismissResult.value,false);
  const html=await renderToString(vue.createSSRApp(view));assert.match(html,/Fluxo is reconnecting automatically/);assert.match(html,/aria-label="Restart progress"/);for(const label of ['Restart requested','New boot confirmed','Services checked'])assert.match(html,new RegExp(label));assert.doesNotMatch(html,/Request failed|role="alert"/);assert.match(html,/Minimise/);assert.match(html,/Check status/);
 }
 assert.equal(f.posts(),1);assert.ok(f.flow.restartRequired.value,'a failed poll does not clear the actual Ubuntu requirement');
});

test('status errors outside the accepted reconnect window and real backend errors are not suppressed',async()=>{
 const before=await fixture();before.api.getServerSystem=async()=>{throw new APIError('<html>Gateway error</html>',502)};await before.flow.refresh();assert.equal(before.flow.reconnecting.value,false);assert.match(before.flow.pollError.value,/Could not read server status/);
 const f=await fixture();await submit(f);
 for(const failure of [new APIError('{"message":"Cannot inspect saved restart state"}',503),new APIError('{"message":"Permission denied"}',403),new APIError('',500)]) {
  f.api.getServerSystem=async()=>{throw failure};await f.flow.refresh();assert.equal(f.flow.reconnecting.value,false);assert.ok(f.flow.pollError.value);const html=await renderToString(vue.createSSRApp(await noticeView(f.flow)));assert.match(html,/role="alert"/);assert.doesNotMatch(html,/Request failed/);
 }
 f.api.getServerSystem=async()=>{throw new APIError('',401)};await f.flow.refresh();assert.equal(f.flow.reconnecting.value,false);assert.match(f.flow.stage.value,/Sign in again/);assert.deepEqual(progressStates(f),['complete','current','pending']);
});

test('restart steps require an accepted request, a changed boot and a completed service check; grace and reload retain truthful history',async t=>{
 const f=await fixture();let release;f.api.restartServer=()=>new Promise(resolve=>{release=resolve});f.flow.restart();f.flow.reviewRestart();const pending=f.flow.confirmRestart();await new Promise(resolve=>setImmediate(resolve));assert.deepEqual(progressStates(f),['current','pending','pending']);release({id:'operation',boot_id:oldBoot,phase:'accepted'});await pending;
 assert.deepEqual(progressStates(f),['complete','current','pending']);await f.flow.refresh();assert.deepEqual(progressStates(f),['complete','current','pending'],'HTTP responding on the same boot does not complete the boot step');
 f.data.boot_id=newBoot;f.data.reboot={id:'operation',boot_id:oldBoot,phase:'accepted'};let inspected;f.api.getServerRebootServices=()=>new Promise(resolve=>{inspected=resolve});const checking=f.flow.refresh();await new Promise(resolve=>setImmediate(resolve));assert.deepEqual(progressStates(f),['complete','complete','current']);inspected([{unit:'nginx.service',state:'starting',detail:'starting'}]);await checking;assert.deepEqual(progressStates(f),['complete','complete','current']);assert.match(f.flow.stage.value,/Checking services/);
 const originalNow=Date.now;Date.now=()=>originalNow()+100_000;t.after(()=>{Date.now=originalNow});f.api.getServerRebootServices=async()=>[{unit:'nginx.service',state:'failed',detail:'exit-code'}];await f.flow.refresh();assert.deepEqual(progressStates(f),['complete','complete','complete']);assert.match(f.flow.stage.value,/need attention/);assert.equal(f.flow.canDismissResult.value,true);
 const restored=await fixture({storage:Object.fromEntries(f.store)});restored.api.getServerSystem=async()=>{throw new TypeError('Failed to fetch')};await restored.flow.refresh();assert.deepEqual(progressStates(restored),['complete','complete','complete'],'prior confirmed steps remain visible while reconnecting');assert.equal(restored.flow.stage.value,'Reconnecting to server');assert.equal(restored.flow.canDismissResult.value,false);assert.equal(restored.posts(),0);
});

test('lost acknowledgement never marks the request complete until the exact saved accepted record is read',async()=>{
 const f=await fixture();let attempts=0;f.api.restartServer=async()=>{attempts++;throw new TypeError('Failed to fetch')};await submit(f);assert.deepEqual(progressStates(f),['current','pending','pending']);assert.equal(f.flow.stage.value,'Restart scheduling is unconfirmed');assert.ok(f.flow.error.value);f.flow.restart();f.flow.reviewRestart();await f.flow.confirmRestart();assert.equal(attempts,1);
 f.data.reboot={id:'operation',boot_id:oldBoot,phase:'accepted'};await f.flow.refresh();assert.deepEqual(progressStates(f),['complete','current','pending']);assert.equal(f.flow.error.value,'','a confirmed accepted record resolves only the old scheduling diagnostic');assert.equal(attempts,1);
 f.data.reboot.phase='failed';f.data.reboot.detail='systemd scheduling failed';await f.flow.refresh();assert.deepEqual(progressStates(f),['failed','pending','pending']);assert.equal(f.flow.error.value,'systemd scheduling failed');
 f.api.getServerSystem=async()=>{throw new APIError('',502)};await f.flow.refresh();assert.deepEqual(progressStates(f),['failed','pending','pending']);assert.equal(f.flow.reconnecting.value,false);assert.equal(f.flow.stage.value,'Restart not started');assert.equal(f.flow.error.value,'systemd scheduling failed','a later lost connection never hides a known scheduling failure');
});

test('a service endpoint failure after a verified changed boot stays visible, without pretending the service check passed',async()=>{
 const f=await fixture();await submit(f);f.data.boot_id=newBoot;f.data.reboot={id:'operation',boot_id:oldBoot,phase:'accepted'};f.api.getServerRebootServices=async()=>{throw new APIError('<html>Service Unavailable</html>',503)};await f.flow.refresh();assert.equal(f.flow.reconnecting.value,false);assert.equal(f.flow.stage.value,'Server is back · Service status unavailable');assert.deepEqual(progressStates(f),['complete','complete','current']);assert.equal(f.flow.canDismissResult.value,false);
 const html=await renderToString(vue.createSSRApp(await noticeView(f.flow)));assert.match(html,/Could not check service status/);assert.match(html,/role="alert"/);assert.doesNotMatch(html,/Request failed/);
});

test('a refused attempt after a completed reboot is not left in a restart loop or confused with the older record',async()=>{
 const f=await confirmedReturn();const earlier={...f.data.reboot};let attempts=0;
 f.api.restartServer=async()=>{attempts++;throw new APIError(JSON.stringify({code:'restart_not_scheduled',message:'Scheduler setup is waiting for earlier cron jobs to finish. PHP has not been changed'}),409)};
 await submit(f);assert.equal(attempts,1);assert.equal(f.flow.stage.value,'Restart not started');assert.equal(f.flow.restartPending.value,false);assert.equal(f.flow.canDismissResult.value,true);assert.deepEqual(progressStates(f),['failed','pending','pending']);assert.match(f.flow.restartDescription.value,/Scheduled jobs are still running/);assert.doesNotMatch(f.flow.restartDescription.value,/PHP/);assert.ok(f.flow.restartRequired.value);
 f.flow.dismissResult();await f.flow.refresh();assert.equal(f.flow.resultDismissed.value,true);assert.equal(attempts,1);
 const restored=await fixture({storage:Object.fromEntries(f.store)});restored.data.boot_id=newBoot;restored.data.reboot=earlier;await restored.flow.refresh();assert.equal(restored.flow.stage.value,'Restart not started');assert.equal(restored.flow.resultDismissed.value,true);assert.equal(restored.posts(),0);
});

test('an unconfirmed shutdown record may complete only after a changed boot, not merely a reachable panel',async()=>{
 const f=await fixture();await submit(f);f.data.reboot={id:'operation',boot_id:oldBoot,phase:'unconfirmed',detail:'Shutdown could not be confirmed'};
 await f.flow.refresh();assert.equal(f.flow.stage.value,'Restart not confirmed');assert.equal(f.flow.canDismissResult.value,false);assert.deepEqual(progressStates(f),['complete','current','pending']);
 f.data.boot_id=newBoot;await f.flow.refresh();assert.equal(f.flow.stage.value,'Services running');assert.equal(f.flow.canDismissResult.value,true);assert.deepEqual(progressStates(f),['complete','complete','complete']);assert.equal(f.flow.error.value,'');assert.equal(f.posts(),1);
});

test('a rejected attempt does not reuse a previous dismissal identity on the same boot',async()=>{
 const f=await fixture();f.api.restartServer=async()=>{throw new APIError('{"code":"restart_not_scheduled","message":"Packages are busy"}',409)};
 await submit(f);f.flow.dismissResult();assert.equal(f.flow.resultDismissed.value,true);await submit(f);assert.equal(f.flow.resultDismissed.value,false);assert.equal(f.flow.stage.value,'Restart not started');
});

test('an ambiguous response with a recorded request retains that identity and never retries',async()=>{
 const f=await fixture();let attempts=0;f.api.restartServer=async()=>{attempts++;throw new APIError(JSON.stringify({code:'restart_unconfirmed',message:'Await readiness',reboot:{id:'operation',boot_id:oldBoot,phase:'preparing'}}),503)};
 await submit(f);assert.equal(f.flow.canDismissResult.value,false);assert.deepEqual(progressStates(f),['current','pending','pending']);f.flow.restart();f.flow.reviewRestart();await f.flow.confirmRestart();assert.equal(attempts,1);
 f.data.reboot={id:'operation',boot_id:oldBoot,phase:'accepted'};f.data.boot_id=newBoot;await f.flow.refresh();assert.equal(f.flow.stage.value,'Services running');assert.equal(attempts,1);
});

test('a blocked restart is closeable and never leaves a loading toast, while its actual Ubuntu requirement remains',async t=>{
 const f=await fixture();f.api.restartServer=async()=>{throw new APIError('{"code":"restart_not_scheduled","message":"Packages are busy"}',409)};await submit(f);const h=await mountedNotice(f,t);assert.equal(h.toast.toasts.value.length,0);assert.match(h.text(),/Restart not started/);assert.doesNotMatch(h.text(),/Checking automatically/);assert.ok(h.button('Close'));h.button('Close').props.onClick();await settle();assert.equal(h.toast.toasts.value.length,0);assert.match(h.text(),/Server restart required/);
});

test('the legacy empty-ID attempt after a completed older reboot can be closed without claiming another reboot',async t=>{
 const saved={id:'',boot:newBoot,requested:1795866361103};
 const f=await fixture({storage:{fluxo_server_restart:JSON.stringify(saved)}});
 f.data.boot_id=newBoot;f.data.reboot={id:'earlier',boot_id:oldBoot,phase:'accepted',requested_at:'2026-11-28T10:56:37.05406709Z'};
 let inspections=0;f.api.getServerRebootServices=async()=>{inspections++;return []};
 await f.flow.refresh();assert.equal(f.flow.stage.value,'No matching restart request');assert.equal(f.flow.canDismissResult.value,true);assert.equal(f.flow.restartPending.value,false);assert.equal(f.posts(),0);assert.equal(inspections,0);assert.deepEqual(progressStates(f),['pending','pending','pending']);assert.equal(JSON.parse(f.store.get('fluxo_server_restart')).id,'');
 f.flow.showRestartStatus();const h=await mountedNotice(f,t);assert.match(h.text(),/No server request matches this saved attempt/);assert.doesNotMatch(h.text(),/Checking automatically|Server restarted successfully/);h.button('Close').props.onClick();await settle();assert.equal(h.toast.toasts.value.length,0);assert.ok(f.flow.restartRequired.value);
 const restored=await fixture({storage:Object.fromEntries(f.store)});restored.data.boot_id=newBoot;restored.data.reboot={...f.data.reboot};await restored.flow.refresh();assert.equal(restored.flow.resultDismissed.value,true);assert.equal(restored.posts(),0);
 // A subsequently observed real request on this boot supersedes only the
 // obsolete local tracking result; it must remain pending and visible.
 restored.data.reboot={id:'actual-new-request',boot_id:newBoot,phase:'preparing',requested_at:new Date().toISOString()};await restored.flow.refresh();assert.equal(restored.flow.restartPending.value,true);assert.equal(restored.flow.canDismissResult.value,false);assert.equal(restored.flow.resultDismissed.value,false);assert.equal(restored.posts(),0);
});

test('legacy tracking recovery does not retire recorded, accepted, current-boot or unobserved uncertain requests',async()=>{
 for(const scenario of ['no-record','current-record','known-id','accepted','new-attempt','different-current-boot','invalid-record-time','newer-record','unreadable']) {
  const saved={id:'',boot:newBoot,requested:1795866361103};
  if(scenario==='known-id')saved.id='pending';if(scenario==='accepted')saved.accepted=true;if(scenario==='new-attempt')saved.attempt='local-attempt';
  const f=await fixture({storage:{fluxo_server_restart:JSON.stringify(saved)}});f.data.boot_id=newBoot;f.data.reboot={id:'earlier',boot_id:oldBoot,phase:'accepted',requested_at:'2026-11-28T10:56:37.05406709Z'};
  if(scenario==='no-record')f.data.reboot=null;
  if(scenario==='current-record')f.data.reboot={id:'pending',boot_id:newBoot,phase:'preparing',requested_at:'2026-11-28T10:56:37Z'};
  if(scenario==='different-current-boot')f.data.boot_id='third-boot';
  if(scenario==='invalid-record-time')f.data.reboot.requested_at='unknown';
  if(scenario==='newer-record')f.data.reboot.requested_at=new Date(saved.requested+1000).toISOString();
  if(scenario==='unreadable')f.api.getServerSystem=async()=>{throw Error('Status unreadable')};
  await f.flow.refresh();assert.equal(f.flow.canDismissResult.value,false,scenario);assert.notEqual(f.flow.stage.value,'No matching restart request',scenario);assert.notEqual(JSON.parse(f.store.get('fluxo_server_restart')).outcome,'not_recorded',scenario);assert.equal(f.posts(),0);
 }
});
