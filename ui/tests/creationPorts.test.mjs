import test from 'node:test';
import assert from 'node:assert/strict';
import * as vue from 'vue';
import {createRouter,createMemoryHistory} from 'vue-router';
import {component,host,box,settle} from './helpers/componentHarness.mjs';
const deferred=()=>{let resolve,reject;const promise=new Promise((yes,no)=>{resolve=yes;reject=no});return {promise,resolve,reject};};
async function fixture(t,type){
 const oldWindow=globalThis.window,oldDocument=globalThis.document;
 globalThis.window={addEventListener(){},removeEventListener(){}};globalThis.document={addEventListener(){},removeEventListener(){}};
 const lookups=[],emitted=[];
 const FormGroup=await component('components/FormGroup.vue');
 const search={props:['modelValue','placeholder'],emits:['update:modelValue'],setup:(p,{emit})=>()=>vue.h('input',{placeholder:p.placeholder,value:p.modelValue,onInput:e=>emit('update:modelValue',e.target.value)})};
 const Modal=await component('components/CreateSiteModal.vue',{
      '../composables/useRustCompiler': { useRustCompiler: () => ({ status: vue.ref({ready:true,cpus:2,default_version:'1.100.1',installed:[{version:'1.100.1',ready:true,default:true}]}), error: vue.ref(''), refresh: async () => true }) },
      '../composables/useConfirm': { useConfirm: () => ({ confirm: async () => true }) },
  '../api/client':{apiClient:{getSites:bypass=>{assert.equal(bypass,true);const d=deferred();lookups.push(d);return d.promise;},
   get:async()=>({enabled:true,toolchain_ready:true,create_enabled:true,compilers:[{version:'go1.27.3',source:'managed',ready:true,default:true}]}),invalidate(){},getDatabases:async()=>[],getDatabaseEngines:async()=>[],getPhpVersions:async()=>['8.4'],getSettings:async()=>({}),getGithubAccounts:async()=>[{id:1,name:'Owner'}],getGithubRepos:async()=>[{full_name:'owner/app'}],getGithubBranches:async()=>[{name:'main'}]}},
  '../types/domain':{classifyWWWDomain:async()=>({isSubdomain:false,defaultRedirect:'none'}),wwwRedirectSummary:()=>''},
  '../composables/useToast':{useToast:()=>({addToast(){}})},
  './BaseModal.vue':{props:['modelValue','confirmDisabled'],setup:(p,{slots})=>()=>p.modelValue?vue.h('section',{'data-blocked':p.confirmDisabled},slots.default?.()):null},
  './AppButton.vue':box,'./ErrorAlert.vue':box,'./FormGroup.vue':FormGroup,'./SearchSelect.vue':search,'./ToggleSwitch.vue':box,'./AppTypeIcon.vue':box,'./DomainConfigurationModal.vue':box,
 });
 const router=createRouter({history:createMemoryHistory(),routes:['/','/runtime/php','/runtime/go','/runtime/rust','/settings/source-control'].map(path=>({path,component:box}))});await router.push('/');
 const h=host(),open=vue.ref(true);const app=h.renderer.createApp({render:()=>vue.h(Modal,{modelValue:open.value,'onUpdate:modelValue':value=>open.value=value,'onSubmit-create':p=>emitted.push(p)})});app.use(router);app.mount(h.root);
 t.after(()=>{app.unmount();globalThis.window=oldWindow;globalThis.document=oldDocument;});await settle();await settle();
 const assign=(n,value)=>{assert.ok(n);n[Object.getOwnPropertySymbols(n).find(key=>key.description==='_assign')](value);};
 const choose=async kind=>{assign(h.find(n=>n.props.id==='create-site-app-type'),['laravel-go','laravel-rust'].includes(kind)?'laravel':kind);await settle();if(kind==='laravel-go'){assign(h.find(n=>n.props.name==='create-site-laravel-language'&&n.props.value==='laravel-go'),'laravel-go');await settle();}else if(kind==='laravel-rust'){await h.find(n=>n.props.name==='create-site-laravel-language'&&n.props.value===kind).props.onChange({target:{}});await settle();}};
 await choose(type);
 assign(h.find(n=>n.props.placeholder==='example.com'),'port.example.test');h.find(n=>n.props.placeholder==='Select a repository').props.onInput({target:{value:'owner/app'}});await settle();
 return {h,open,lookups,emitted,assign,choose,blocked:()=>h.find(n=>n.type==='section').props['data-blocked'],port:()=>h.find(n=>n.props.id==='create-site-app-port'),submit:()=>h.find(n=>n.type==='form').props.onSubmit({preventDefault(){}})};
}
for(const type of ['node','python','laravel-go','laravel-rust'])test(`${type} suggests an unassigned port, compares manual choices locally and guards submit`,async t=>{
 const f=await fixture(t,type),{h,lookups,assign}=f;
 assert.equal(lookups.length,1);assert.equal(f.blocked(),true);f.submit();assert.equal(f.emitted.length,0);
 assert.equal(f.port().value,'','wait for the assigned ports before showing a suggestion');
 assert.equal(f.port().props['aria-invalid'],false);assert.match(h.text(),/Checking for an available port/);
 const initial=type==='node'?3000:type==='python'?8000:8080;
 lookups[0].resolve([{id:1,app_port:initial},{id:2,app_port:80},{id:3,app_port:65535},{id:4,app_port:String(initial+1)}]);await settle();
 assert.equal(f.port().value,initial+2);assert.equal(f.blocked(),false);assert.doesNotMatch(h.text(),/already in use/);
 assign(f.port(),initial);await settle();
 assert.equal(f.blocked(),true);assert.match(h.text(),/This port is already in use by another site\./);
 assert.equal(f.port().props['aria-invalid'],true);const error=h.find(n=>n.props.id==='create-site-app-port-error');assert.match(error.props.class,/text-red-600 dark:text-red-400/);
 f.submit();assert.equal(f.emitted.length,0);
 for(const [value,occupied] of [[81,false],[80,true],[65535,true],[65534,false]]){
  assign(f.port(),value);await settle();assert.equal(f.blocked(),occupied);assert.equal(f.port().props['aria-invalid'],occupied);
 }
 for(const value of [0,-1,65536,1.5,'']){assign(f.port(),value);await settle();assert.equal(f.blocked(),true);f.submit();assert.equal(f.emitted.length,0);}
 assign(f.port(),1);await settle();assert.equal(f.blocked(),false,'one-digit ports are valid');
 assert.equal(lookups.length,1,'typing must not fetch or poll');
 if(type==='node'){
  assign(f.port(),3000);await settle();
  assign(h.find(n=>n.props.type==='radio'&&n.props.value==='nuxt'),'nuxt');await settle();assert.equal(f.blocked(),true,'Nuxt default is checked too');
  assign(h.find(n=>n.props.type==='radio'&&n.props.value==='static'),'static');await settle();assert.equal(f.port(),undefined);assert.equal(f.blocked(),false);
  assign(h.find(n=>n.props.type==='radio'&&n.props.value==='server'),'server');await settle();assert.equal(lookups.length,1);assert.equal(f.blocked(),true);assert.equal(f.port().value,3000,'the manual choice survives changing Node modes');
 }
 assign(f.port(),81);await settle();f.submit();await settle();assert.equal(f.emitted.length,1);assert.equal(f.emitted[0].app_port,81);
});
test('one opening suggests the app-specific port across all port-based types',async t=>{
 const f=await fixture(t,'laravel');assert.equal(f.lookups.length,1,'prefetch when Add Site opens');assert.equal(f.port(),undefined);
 f.lookups[0].resolve([3000,3001,8000,8001,8080,8081].map(app_port=>({app_port})));await settle();
 for(const [type,expected] of [['node',3002],['python',8002],['laravel-go',8082],['laravel-rust',8082]]){
  await f.choose(type);assert.equal(f.port().value,expected,type);assert.equal(f.lookups.length,1,'reuse the opening inventory');
 }
});
test('Go creates with the suggested 8081 when another site owns 8080',async t=>{
 const f=await fixture(t,'laravel-go');
 f.lookups[0].resolve([{id:1,app_port:8080}]);await settle();
 assert.equal(f.port().value,8081);assert.equal(f.blocked(),false);
 f.submit();await settle();
 assert.equal(f.emitted.length,1);assert.equal(f.emitted[0].app_port,8081);
});
test('manual input survives a delayed inventory and switching app types',async t=>{
 const f=await fixture(t,'node');f.assign(f.port(),9123);await settle();
 f.lookups[0].resolve([{app_port:3000},{app_port:8000},{app_port:8080},{app_port:9123}]);await settle();
 assert.equal(f.port().value,9123);assert.equal(f.blocked(),true);assert.match(f.h.text(),/already in use/);
 for(const type of ['python','laravel-go','laravel-rust','node']){await f.choose(type);assert.equal(f.port().value,9123,type);}
 f.assign(f.port(),9124);await settle();assert.equal(f.blocked(),false);
 f.open.value=false;await settle();f.open.value=true;await settle();await f.choose('python');
 assert.equal(f.lookups.length,2);f.lookups[1].resolve([{app_port:8000}]);await settle();assert.equal(f.port().value,8001,'a new opening resets the manual choice');
});
test('suggestions use the normal default when free and wrap without suggesting privileged ports',async t=>{
 const f=await fixture(t,'laravel-rust');f.lookups[0].resolve([]);await settle();assert.equal(f.port().value,8080);
 f.open.value=false;await settle();f.open.value=true;await settle();await f.choose('laravel-rust');
 f.lookups[1].resolve([{app_port:1024},...Array.from({length:65536-8080},(_,i)=>({app_port:8080+i}))]);await settle();
 assert.equal(f.port().value,1025);assert.equal(f.port().props['aria-invalid'],false);
});
test('exhausted application ports block creation instead of inventing a free port',async t=>{
 const f=await fixture(t,'node');f.lookups[0].resolve(Array.from({length:65536-1024},(_,i)=>({app_port:1024+i})));await settle();
 assert.match(f.h.text(),/No unassigned port was found/);assert.equal(f.blocked(),true);f.submit();assert.equal(f.emitted.length,0);
});
test('closing/reopening ignores old port results and switching app types uses the current port',async t=>{
 const f=await fixture(t,'node');const old=f.lookups[0];
 f.open.value=false;await settle();f.open.value=true;await settle();await f.choose('python');
 assert.equal(f.lookups.length,2);f.lookups[1].resolve([]);await settle();
 assert.equal(f.port().value,8000);assert.doesNotMatch(f.h.text(),/already in use/);
 old.resolve([{app_port:8000}]);await settle();assert.doesNotMatch(f.h.text(),/already in use/);
 await f.choose('laravel');assert.equal(f.port(),undefined);
});
test('a failed port inventory is shown inline and cannot skip the pending check',async t=>{
 const f=await fixture(t,'python');f.lookups[0].reject(Error('Offline'));await settle();
 assert.match(f.h.text(),/Couldn’t check this port/);assert.equal(f.blocked(),true);f.submit();assert.equal(f.emitted.length,0);
});
