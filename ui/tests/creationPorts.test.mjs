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
      '../composables/useRustCompiler': { useRustCompiler: () => ({ status: vue.ref(null), error: vue.ref(''), refresh: async () => {} }) },
      '../composables/useConfirm': { useConfirm: () => ({ confirm: async () => true }) },
  '../api/client':{apiClient:{getSites:bypass=>{assert.equal(bypass,true);const d=deferred();lookups.push(d);return d.promise;},
   get:async url=>url==='/api/v1/server/go/updates'?{default_version:'go1.27.3',default_source:'managed',installed:[{release:{version:'go1.27.3'}}]}:{enabled:true,toolchain_ready:true},invalidate(){},getDatabases:async()=>[],getDatabaseEngines:async()=>[],getPhpVersions:async()=>['8.4'],getSettings:async()=>({}),getGithubAccounts:async()=>[{id:1,name:'Owner'}],getGithubRepos:async()=>[{full_name:'owner/app'}],getGithubBranches:async()=>[{name:'main'}]}},
  '../types/domain':{classifyWWWDomain:async()=>({isSubdomain:false,defaultRedirect:'none'}),wwwRedirectSummary:()=>''},
  '../composables/useToast':{useToast:()=>({addToast(){}})},
  './BaseModal.vue':{props:['modelValue','confirmDisabled'],setup:(p,{slots})=>()=>p.modelValue?vue.h('section',{'data-blocked':p.confirmDisabled},slots.default?.()):null},
  './AppButton.vue':box,'./ErrorAlert.vue':box,'./FormGroup.vue':FormGroup,'./SearchSelect.vue':search,'./ToggleSwitch.vue':box,'./AppTypeIcon.vue':box,'./DomainConfigurationModal.vue':box,
 });
 const router=createRouter({history:createMemoryHistory(),routes:['/','/runtime/go','/settings/source-control'].map(path=>({path,component:box}))});await router.push('/');
 const h=host(),open=vue.ref(true);const app=h.renderer.createApp({render:()=>vue.h(Modal,{modelValue:open.value,'onUpdate:modelValue':value=>open.value=value,'onSubmit-create':p=>emitted.push(p)})});app.use(router);app.mount(h.root);
 t.after(()=>{app.unmount();globalThis.window=oldWindow;globalThis.document=oldDocument;});await settle();await settle();
 const assign=(n,value)=>{assert.ok(n);n[Object.getOwnPropertySymbols(n).find(key=>key.description==='_assign')](value);};
 const choose=async kind=>{assign(h.find(n=>n.props.id==='create-site-app-type'),kind==='laravel-go'?'laravel':kind);await settle();if(kind==='laravel-go'){assign(h.find(n=>n.props.name==='create-site-laravel-language'&&n.props.value==='laravel-go'),'laravel-go');await settle();}};
 await choose(type);
 assign(h.find(n=>n.props.placeholder==='example.com'),'port.example.test');h.find(n=>n.props.placeholder==='Select a repository').props.onInput({target:{value:'owner/app'}});await settle();
 return {h,open,lookups,emitted,assign,choose,blocked:()=>h.find(n=>n.type==='section').props['data-blocked'],port:()=>h.find(n=>n.props.id==='create-site-app-port'),submit:()=>h.find(n=>n.type==='form').props.onSubmit({preventDefault(){}})};
}
for(const type of ['node','python','laravel-go'])test(`${type} checks its prefilled port, compares all valid ports locally and guards submit`,async t=>{
 const f=await fixture(t,type),{h,lookups,assign}=f;
 assert.equal(lookups.length,1);assert.equal(f.blocked(),true);f.submit();assert.equal(f.emitted.length,0);
 const initial=type==='node'?3000:type==='python'?8000:8080;
 lookups[0].resolve([{id:1,app_port:initial},{id:2,app_port:80},{id:3,app_port:65535}]);await settle();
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
  assign(h.find(n=>n.props.type==='radio'&&n.props.value==='server'),'server');await settle();assert.equal(lookups.length,2);assert.equal(f.blocked(),true);lookups[1].resolve([]);await settle();
 }
 assign(f.port(),81);await settle();f.submit();await settle();assert.equal(f.emitted.length,1);assert.equal(f.emitted[0].app_port,81);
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
