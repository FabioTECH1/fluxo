import test from 'node:test';import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import {stripTypeScriptTypes} from 'node:module';
import * as vue from 'vue';import {component,host,modal,box,settle} from './helpers/componentHarness.mjs';
import * as vueRouter from 'vue-router';
import {load} from './helpers/componentHarness.mjs';
import {loadVue} from './helpers/loadVue.mjs';
import {phpSummary,nodeSummary,summaryLabel,upstreamVersion} from '../src/utils/runtimeUpdateDetails.ts';
import {demoGitHubSiteAccess} from '../../demo/src/api/githubAccessDemo.ts';
import {trafficAPISettings} from '../src/utils/trafficAnalytics.ts';

async function demoRuntimeClient(){
 const source=await readFile(new URL('../../demo/src/api/mock.ts',import.meta.url),'utf8');
 const js=stripTypeScriptTypes(`const demoGitHubSiteAccess=${demoGitHubSiteAccess.toString()};const appVersion='test';const createRequestID=()=> 'demo';const trafficAPISettings=${trafficAPISettings.toString()};\n`+source.replace(/^import .*\r?\n/gm,''));
 const {MockApiClient}=await import('data:text/javascript;base64,'+Buffer.from(js).toString('base64'));
 return new MockApiClient();
}

test('demo Node update banner stays absent across fresh sessions while Runtime updates remain available',async()=>{
 for(let opening=0;opening<2;opening++){
  const client=await demoRuntimeClient();
  for(let refresh=0;refresh<2;refresh++){
   const status=client._handle('/api/v1/server/node/updates','GET');
   assert.equal(status.snapshot.notice,false);assert.equal(status.snapshot.update_available,true);
  }
 }
});

test('demo Go and Rust list ready installed compilers with valid selected defaults',async()=>{
 const client=await demoRuntimeClient();
 const go=client._handle('/api/v1/server/go/updates','GET');
 assert.ok(go.snapshot.checked_at);assert.ok(go.snapshot.releases.length);assert.ok(go.installed.some(row=>row.release.version===go.default_version&&!row.needs_attention));assert.equal(go.default_source,'managed');
 const readiness=client._handle('/api/v1/server/go/info','GET');assert.equal(readiness.create_enabled,true);assert.ok(readiness.compilers.some(row=>row.default&&row.ready));
 const rust=client._handle('/api/v1/server/rust/updates','GET');
 assert.equal(rust.ready,true);assert.ok(rust.latest_version);assert.ok(rust.catalog.includes(rust.default_version));assert.ok(rust.installed.some(row=>row.version===rust.default_version&&row.default&&row.ready));
});

test('demo compiler routes resolve directly and never fall through to Overview',async t=>{
 const source=await readFile(new URL('../../demo/src/router.ts',import.meta.url),'utf8');
 const routes=await readFile(new URL('../src/router/dashboard.ts',import.meta.url),'utf8');
 const bindings={'vue-router':{...vueRouter,createWebHistory:()=>vueRouter.createMemoryHistory()}};
 for(const match of routes.matchAll(/import\s+\w+\s+from\s+['"](\.\.\/views\/[^'"]+)['"]/g))bindings[match[1]]=box;
 const Go={name:'DemoGo',render:()=>null},Rust={name:'DemoRust',render:()=>null};
 bindings['../views/RuntimeGo.vue']=Go;bindings['../views/RuntimeRust.vue']=Rust;
 bindings['@fluxo/router/dashboard']=await load(routes,bindings);
 const oldStorage=globalThis.localStorage,oldDocument=globalThis.document;
 globalThis.localStorage={getItem:()=> 'demo',setItem(){}};globalThis.document={title:''};
 t.after(()=>{globalThis.localStorage=oldStorage;globalThis.document=oldDocument;});
 const {demoRouter}=await load(source,bindings);
 assert.ok(demoRouter.options.routes.includes(bindings['@fluxo/router/dashboard'].dashboardRoutes[0]));
 assert.equal(demoRouter.resolve('/sites/1/settings/network').name,'site-settings-network');
 for(const [path,page,title] of [['/runtime/go',Go,'Go'],['/runtime/rust',Rust,'Rust']]){
  await demoRouter.push(path);
  assert.equal(demoRouter.currentRoute.value.path,path);assert.equal(demoRouter.currentRoute.value.matched.at(-1).components.default,page);assert.equal(globalThis.document.title,`${title} — Fluxo`);
 }
});

test('Python app support reuses the Runtime page and distinguishes host Python from managed tools',async t=>{
 const state={installed:true,managed:false,toolchain_ready:false,python_compatible:true,minimum_python_version:'3.10.0',binary:'/usr/bin/python3',version:'3.12.4',venv:false,pip:'',uv:'',missing:['venv and ensurepip','uv']};
 const calls=[],confirmations=[];
 const button=(await import(await loadVue(new URL('../src/components/AppButton.vue',import.meta.url)))).default;
 const Panel=await component('views/RuntimePython.vue',{
  '../api/client':{apiClient:{invalidate(){},get:async()=>({...state}),post:async path=>{calls.push(path);if(path.endsWith('/install'))Object.assign(state,{managed:true,toolchain_ready:true,venv:true,uv:'0.12.9',missing:[]});else if(path.endsWith('/remove'))Object.assign(state,{managed:false,toolchain_ready:false,uv:'',missing:['uv']});}}},
  '../composables/useConfirm':{useConfirm:()=>({confirm:async options=>{confirmations.push(options);return true;}})},
  '../composables/useToast':{useToast:()=>({addToast(){},showToast(){return 'toast';},updateToast(){}})},
  '../components/AppButton.vue':button,'../components/SkeletonLoader.vue':box,
  '../components/StatusBadge.vue':{props:['label'],setup:p=>()=>vue.h('span',p.label)},
 });
 const h=host(),app=h.renderer.createApp(Panel);app.mount(h.root);t.after(()=>app.unmount());await settle();
 assert.match(h.text(),/System Python3\.12\.4/);assert.match(h.text(),/Not set up/);assert.match(h.text(),/Missing: virtual environment support, package manager \(uv\)/);assert.ok(h.button('Install app support'));assert.equal(h.button('Repair app support'),undefined);
 assert.match(h.text(),/\.venv folder when deployed/);assert.match(h.text(),/pipNot available/);
 await h.button('Install app support').props.onClick();await settle();
 assert.match(confirmations[0].message,/reuse compatible Python/);assert.match(confirmations[0].message,/missing app components/);
 assert.deepEqual(calls,['/api/v1/server/python/install']);assert.ok(h.button('Remove app tools'));assert.match(h.text(),/Ready/);
 await h.button('Remove app tools').props.onClick();await settle();
 assert.match(confirmations[1].message,/System Python, shared Ubuntu packages and site environments stay/);
 assert.deepEqual(calls,['/api/v1/server/python/install','/api/v1/server/python/remove']);assert.match(h.text(),/System Python3\.12\.4/);assert.equal(h.button('Remove app tools'),undefined);assert.ok(h.button('Install app support'));
});
const branch=(changes)=>({version:'8.4',update_available:true,plan:{id:'plan',inventory:{changes}}});
const core=(installed,candidate)=>({name:'php8.4-fpm',installed,candidate,candidate_source:'php8.4',origins:[{site:'packages.example.test',origin:'Example repository',trusted:true}]});
test('exact upstream patch, Debian epoch/revision and extension-only changes remain distinct',()=>{
 const patch=phpSummary(branch([core('1:8.4.27-2+vendor','1:8.4.28-3+vendor')]));assert.match(patch.changes[0].source,/php8.4.*packages.example.test/);assert.equal(patch.before,'8.4.27');assert.equal(patch.target,'8.4.28');assert.equal(summaryLabel(patch),'PHP 8.4.28 update available');
 const revision=phpSummary(branch([core('8.4.28-1','8.4.28-2')]));assert.equal(revision.kind,'Package revision update');assert.equal(revision.target,null);assert.equal(revision.changes[0].candidate,'8.4.28-2');
 const extension=phpSummary(branch([{name:'php8.4-redis',installed:'6.1.0-1',candidate:'6.2.0-1',candidate_source:'php-redis'}]));assert.equal(extension.target,null);assert.equal(extension.kind,'Extension updates');
 assert.equal(upstreamVersion('8.4.28~rc1-1'),null);assert.equal(upstreamVersion('invalid'),null);
 const mixed=phpSummary(branch([core('8.4.27-1','8.4.28-1'),{...core('8.4.27-1','8.4.29-1'),name:'php8.4-cli'}]));assert.equal(mixed.target,null);
});
test('Node runtime and bundled npm use real snapshot values including legacy migration',()=>{
 const s=nodeSummary({discovery_id:'fresh',candidate:{version:'22.23.5',npm:'10.9.9'},legacy_source:{version:'22.23.1',npm:'10.9.8'},migration_available:true});assert.equal(s.before,'22.23.1');assert.equal(s.after,'22.23.5');assert.equal(s.changes[1].installed,'10.9.8');assert.equal(s.changes[1].candidate,'10.9.9');assert.equal(s.kind,'Node.js migration');
 assert.equal(nodeSummary({candidate:null}).target,null);
});
async function fixture(t,summary){
 const open=vue.ref(false),reviewing=vue.ref(false),summaries=vue.ref([summary]),calls=[],reviews=[],notes=vue.ref({state:'available',date:'2026-11-19',security:false,highlights:['<script>text is escaped</script>']});
 const button=(await import(await loadVue(new URL('../src/components/AppButton.vue',import.meta.url)))).default;
 const Details=await component('components/RuntimeUpdateDetailsModal.vue',{'@heroicons/vue/24/outline':{ArrowLongRightIcon:box},'../api/client':{apiClient:{get:async(path)=>{calls.push(path);return notes.value}}},'./BaseModal.vue':modal,'./AppButton.vue':button,'./AppTypeIcon.vue':box,'./DataTable.vue':{props:{scrollClass:String,stickyHeader:Boolean,items:Array},setup:p=>()=>vue.h('div',{'data-scroll':p.scrollClass,'data-sticky':p.stickyHeader},p.items.map(i=>vue.h('span',i.installed+' → '+i.candidate)))},'./StatusBadge.vue':{props:['label'],setup:p=>()=>vue.h('span',p.label)},'./FormGroup.vue':box});
 const h=host();const app=h.renderer.createApp({setup:()=>()=>vue.h(Details,{modelValue:open.value,reviewing:reviewing.value,summaries:summaries.value,'onUpdate:modelValue':v=>open.value=v,onReview:v=>reviews.push(v)})});app.mount(h.root);t.after(()=>app.unmount());await settle();
 return {...h,open,reviewing,summaries,calls,reviews,notes};
}
test('opening details fetches optional notes only, escapes them and retains bounded exact package changes',async t=>{
 const f=await fixture(t,phpSummary(branch([core('8.4.27-1','8.4.28-3')])));assert.equal(f.calls.length,0);f.open.value=true;await settle();assert.deepEqual(f.calls,['/api/v1/server/runtime-release-notes?runtime=php&version=8.4.28']);
 assert.match(f.text(),/8.4.27.*8.4.28/);assert.match(f.text(),/Target-release highlights/);assert.doesNotMatch(f.text(),/Security fixes/);assert.equal(f.all().some(n=>n.type==='script'),false);
 f.button('Show package changes (1)').props.onClick();await settle();assert.ok(f.find(n=>n.props['data-scroll']==='max-h-56 overflow-y-auto'&&n.props['data-sticky']===true));assert.match(f.text(),/8.4.27-1 → 8.4.28-3/);assert.equal(f.calls.length,1);
 f.button('Review update').props.onClick();assert.equal(f.reviews[0].id,'plan');assert.equal(f.calls.length,1,'review action does not apply or refresh APT');
});
test('the update details button stays disabled while reviewing and re-enables afterward', async t => {
 const f = await fixture(t, phpSummary(branch([core('8.4.27-1','8.4.28-3')])));
 f.open.value = true;
 await settle();
 f.button('Review update').props.onClick();
 f.reviewing.value = true;
 await settle();
 const pendingButton = f.button('Reviewing…');
 assert.equal(pendingButton.props.disabled, true);
 pendingButton.props.onClick();
 assert.equal(f.reviews.length, 1);
 f.reviewing.value = false;
 await settle();
 assert.equal(f.button('Review update').props.disabled, false);
});
test('revision-only details do not fetch irrelevant upstream notes; unknown notes never become security claims',async t=>{
 const f=await fixture(t,phpSummary(branch([core('8.4.28-1','8.4.28-2')])));f.open.value=true;await settle();assert.equal(f.calls.length,0);assert.match(f.text(),/Package revision update/);assert.match(f.text(),/upstream version is unchanged/);
 f.notes.value={state:'unavailable',security:false,highlights:[]};f.summaries.value=[phpSummary(branch([core('8.4.27-1','8.4.28-2')]))];await settle();assert.match(f.text(),/Release highlights are unavailable/);assert.doesNotMatch(f.text(),/Security fixes/);
});

test('Node card uses standard header actions and distinguishes fresh/current, available, stale and pending recovery',async t=>{
 const state=vue.ref({snapshot:{state:'current',checked_at:1001,update_available:false,installed:{release:{version:'24.19.0'}}},recoveries:[],active_operation:null});
 const updates={state,attention:vue.ref(null),busy:vue.ref(false),locked:vue.ref(false),repairReviewRequest:vue.ref(null),updateReviewRequest:vue.ref(null),refresh:async()=>{},check:async()=>{},review:async()=>{},finishUpdateReview(){},finishRepairReview(){}};
 const button=(await import(await loadVue(new URL('../src/components/AppButton.vue',import.meta.url)))).default;
 const badge=(await import(await loadVue(new URL('../src/components/StatusBadge.vue',import.meta.url)))).default;
 const panel=await component('components/NodeUpdatePanel.vue',{'../composables/useNodeUpdates':{useNodeUpdates:()=>updates,nodeUpdateError:String},'../utils/requestID':{createRequestID:()=> 'id'},'./Card.vue':box,'./AppButton.vue':button,'./BaseModal.vue':modal,'./ErrorAlert.vue':box,'./StatusBadge.vue':badge,'./RuntimeUpdateDetailsModal.vue':box});
 const h=host();const app=h.renderer.createApp(panel);app.mount(h.root);t.after(()=>app.unmount());await settle();
 assert.match(h.text(),/24.19.0Up to date/);assert.equal(h.button('Update').props.disabled,true);assert.match(h.button('Update').props.class,/bg-blue-600/);assert.match(h.button('Update').props.class,/px-4 py-2 text-sm/);assert.match(h.button('Check for updates').props.class,/px-4 py-2 text-sm/);assert.doesNotMatch(h.text(),/Maintain the installed|Checks run daily|No Node.js updates available/);
 state.value.snapshot={...state.value.snapshot,state:'available',candidate:{version:'24.20.0',npm:'11.20.0'},update_available:true};await settle();assert.match(h.text(),/Installed24.19.0.*Available24.20.0/);assert.ok(h.button('Show details'));assert.equal(h.button('Update').props.disabled,false);
 for(const status of ['stale','check_failed','unchecked']){state.value.snapshot.state=status;await settle();assert.doesNotMatch(h.text(),/Up to date/);assert.equal(h.button('Update').props.disabled,true);}
 state.value.snapshot.state='current';state.value.snapshot.update_available=false;state.value.recoveries=[{id:'past',state:'succeeded',plan:{after:{version:'24.19.0'},before:{release:{version:'24.18.0'}}}}];await settle();assert.match(h.text(),/Previous version24.18.0/);assert.ok(h.button('Review rollback'));assert.doesNotMatch(h.text(),/previous release remains/);
 state.value.recoveries=[{id:'pending',state:'recovery_required'}];updates.locked.value=true;await settle();assert.ok(h.button('Review repair'));assert.doesNotMatch(h.text(),/Previous version|Up to date/);
});

test('multiple PHP branches select their displayed branch and retain that choice when discovery IDs refresh',async t=>{
 const first=phpSummary(branch([core('8.4.27-1','8.4.28-1')]));
 const second=phpSummary({version:'8.5',plan:{id:'plan85',inventory:{changes:[{name:'php8.5-fpm',candidate_source:'php8.5',installed:'8.5.1-1',candidate:'8.5.2-1'}]}}});
 const f=await fixture(t,first);f.summaries.value=[first,second];f.open.value=true;await settle();
 const select=f.find(n=>n.type==='select');assert.equal(select.selectedIndex,0,'initial selector matches the displayed first branch');
 select.props['onUpdate:modelValue'](select.options[1].value);await settle();assert.match(f.text(),/8.5.1.*8.5.2/);
 f.summaries.value=[first,{...second,id:'fresh-plan85'}];await settle();assert.match(f.text(),/8.5.1.*8.5.2/);assert.equal(f.calls.length,2,'status polling does not fetch notes again for the same target');
 f.button('Review update').props.onClick();assert.equal(f.reviews[0].id,'fresh-plan85');assert.equal(f.reviews[0].branch,'8.5');
});
