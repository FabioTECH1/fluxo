import test from 'node:test';
import assert from 'node:assert/strict';
import * as vue from 'vue';
import {component,host,settle} from './helpers/componentHarness.mjs';
const modal={props:['modelValue','title','maxWidth','hideFooter'],setup:(p,{slots})=>()=>p.modelValue?vue.h('section',{role:'dialog','data-title':p.title,'data-width':p.maxWidth,'data-read-only':p.hideFooter},slots.default?.()):null};
const deferred=()=>{let resolve,reject;const promise=new Promise((yes,no)=>{resolve=yes;reject=no});return {promise,resolve,reject};};
async function fixture(t,get){
 const reads=[];const version=vue.ref({version:'8.4',full_version:'8.4.26'});
 const Details=await component('components/PHPVersionDetailsModal.vue',{'../api/client':{apiClient:{get:async(...args)=>{reads.push(args);return get(...args);},post:()=>{throw Error('read-only details cannot mutate');}}},'./BaseModal.vue':modal});
 const h=host();const app=h.renderer.createApp({render:()=>vue.h(Details,{version:version.value,onClose:()=>version.value=null})});app.mount(h.root);t.after(()=>app.unmount());await settle();
 const expand=async()=>{h.find(n=>n.type==='details').props.onToggle({target:{open:true}});await settle();};
 return {h,app,version,reads,expand};
}
test('PHP details show only the exact version and leave extensions collapsed without a request',async t=>{
 const f=await fixture(t,()=>{throw Error('opening details must not fetch');});
 assert.match(f.h.text(),/Installed versionPHP 8\.4\.26Extensions/);
 const dialog=f.h.find(n=>n.props.role==='dialog');assert.equal(dialog.props['data-title'],'PHP 8.4 details');assert.equal(dialog.props['data-width'],'max-w-sm');assert.equal(dialog.props['data-read-only'],true);
 assert.equal(f.h.find(n=>n.type==='details').props.open,undefined);
 assert.doesNotMatch(f.h.text(),/Running|Stopped|Default|Used by|Package revision|SHA-256/);
 assert.equal(f.reads.length,0);
});
test('PHP extensions load once on expansion in a short keyboard-scrollable region',async t=>{
 const names=Array.from({length:60},(_,i)=>'extension_'+i);
 const f=await fixture(t,async()=>({version:'8.4',full_version:'8.4.27',extensions:names}));await f.expand();
 assert.equal(f.reads[0][0],'/api/v1/server/php/versions/8.4/details');assert.deepEqual(f.reads[0][1],{useCache:false,bypassCache:true});assert.equal(f.reads.length,1);
 assert.match(f.h.text(),/PHP 8\.4\.27/);assert.equal(f.h.all().filter(n=>n.type==='li').length,60);
 const list=f.h.find(n=>n.props.role==='region');assert.match(list.props.class,/max-h-40 overflow-y-auto/);assert.equal(list.props.tabindex,'0');
 await f.expand();assert.equal(f.reads.length,1);
});
test('an extension read failure retains the version and offers an explicit retry',async t=>{
 let calls=0;const f=await fixture(t,async()=>{if(++calls===1)throw Error('Private diagnostic');return {full_version:'8.4.26',extensions:[]};});
 await f.expand();assert.match(f.h.text(),/PHP 8\.4\.26/);assert.match(f.h.text(),/Couldn’t load extensions/);assert.doesNotMatch(f.h.text(),/Private diagnostic/);
 await f.h.button('Try again').props.onClick();await settle();assert.equal(calls,2);assert.match(f.h.text(),/No extensions listed/);
});
test('switching PHP branches and closing the modal discard late extension responses',async t=>{
 const old=deferred(),next=deferred();const f=await fixture(t,path=>path.includes('/8.4/')?old.promise:next.promise);
 await f.expand();f.version.value={version:'8.3',full_version:'8.3.30'};await settle();await f.expand();
 next.resolve({full_version:'8.3.30',extensions:['curl']});await settle();old.resolve({full_version:'8.4.99',extensions:['stale_extension']});await settle();
 assert.match(f.h.text(),/PHP 8\.3\.30/);assert.doesNotMatch(f.h.text(),/8\.4\.99|stale_extension/);
 f.version.value=null;await settle();assert.equal(f.h.find(n=>n.props.role==='dialog'),undefined);
});
test('an unknown exact patch is shown as unavailable rather than inventing one',async t=>{
 const pending=deferred();const f=await fixture(t,()=>pending.promise);f.version.value={version:'8.4',full_version:''};await settle();assert.match(f.h.text(),/Installed versionUnavailable/);
 await f.expand();f.version.value=null;await settle();pending.resolve({full_version:'8.4.99',extensions:['old']});await settle();assert.equal(f.h.find(n=>n.props.role==='dialog'),undefined);
});
