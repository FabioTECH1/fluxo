import test from 'node:test';
import assert from 'node:assert/strict';
import * as vue from 'vue';
import {createRouter,createMemoryHistory,RouterView} from 'vue-router';
import {box,component,host,settle} from './helpers/componentHarness.mjs';

test('Go environment save uses shared feedback and offers explicit processes guidance without restarting',async t=>{
  const oldWindow=globalThis.window,oldDocument=globalThis.document;
  globalThis.window={addEventListener(){},removeEventListener(){}};
  globalThis.document={addEventListener(){},removeEventListener(){},visibilityState:'visible'};
  let app;t.after(()=>{app?.unmount();globalThis.window=oldWindow;globalThis.document=oldDocument;});
  const saves=[],updates=[],reads=[];
  const api={
    getSite:async id=>({id,app_type:id==='7'?'laravel-go':'laravel'}),
    getSiteEnv:async id=>{reads.push(id);return {content:'APP_ENV=production\n',cache_config_after_save:id!=='7'};},
    saveSiteEnv:async(...args)=>{saves.push(args);return args[0]==='7'?{status:'saved',cache_status:'skipped',apply_status:'pending_restart'}:{status:'saved',cache_status:'success'};},
  };
  const editor={props:['modelValue'],setup:p=>()=>vue.h('textarea',{value:p.modelValue})};
  const View=await component('views/site/SiteSettingsEnvironment.vue',{
    '@heroicons/vue/24/outline':{EyeIcon:box,EyeSlashIcon:box},
    '../../api/client':{apiClient:api},
    '../../composables/useToast':{useToast:()=>({addToast(){},showToast:()=>1,updateToast:(_id,value)=>updates.push(value)})},
    '../../composables/useConfirm':{useConfirm:()=>({confirm:async()=>true})},
    '../../components/ScriptEditor.vue':editor,'../../components/ToggleSwitch.vue':{props:['label'],setup:p=>()=>vue.h('div',p.label)},
    '../../components/NoticeBanner.vue':{props:['message'],setup:(p,{slots})=>()=>vue.h('aside',[p.message,slots.actions?.()])},
    '../../components/AppButton.vue':{props:['to'],setup:(p,{slots})=>()=>vue.h('a',{href:p.to},slots.default?.())},
  });
  const router=createRouter({history:createMemoryHistory(),routes:[{path:'/sites/:id/settings/environment',component:View}]});
  await router.push('/sites/7/settings/environment');const h=host();app=h.renderer.createApp({render:()=>vue.h(RouterView)});app.use(router);app.mount(h.root);await settle();
  assert.doesNotMatch(h.text(),/Rebuild configuration cache/);
  assert.match(h.text(),/restart the app and its queue worker/i);
  assert.equal(h.find(n=>n.type==='a').props.href,'/sites/7/processes/daemons');
  h.button('Save environment').props.onClick();await settle();
  assert.deepEqual(saves,[['7','APP_ENV=production\n',false]]);
  assert.equal(updates[0].type,'warning');
  assert.match(updates[0].description,/Restart the app and its queue worker/);
  assert.equal(updates[0].action.to,'/sites/7/processes/daemons');
  assert.equal(updates[0].title,'Environment saved');
  // No restart/command method exists in the fixture: saving must only save.
  await router.push('/sites/8/settings/environment');await settle();
  assert.match(h.text(),/Rebuild configuration cache/);
  assert.doesNotMatch(h.text(),/restart the app and its queue worker/i);
  h.button('Save environment').props.onClick();await settle();
  assert.deepEqual(saves.at(-1),['8','APP_ENV=production\n',true]);
  assert.equal(updates.at(-1).type,'success');
  assert.match(updates.at(-1).description,/configuration cache was rebuilt/);
});
