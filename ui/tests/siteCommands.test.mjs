import test from 'node:test';
import assert from 'node:assert/strict';
import * as vue from 'vue';
import {box, component, host, settle} from './helpers/componentHarness.mjs';

test('Commands uses the deployed Go console while keeping other app examples and directories', async t => {
  const route=vue.reactive({params:{id:'1'}});
  const sites={
    1:{app_type:'laravel-go',path:'/home/fluxo/go.example',deployment_strategy:'standard'},
    2:{app_type:'laravel',path:'/home/fluxo/php.example',deployment_strategy:'zero-downtime'},
    3:{app_type:'node',path:'/home/fluxo/node.example',deployment_strategy:'standard'},
    4:{app_type:'python',path:'/home/fluxo/python.example',app_directory:'backend',deployment_strategy:'standard'},
  };
  const View=await component('views/site/SiteCommands.vue',{
    'vue-router':{useRoute:()=>route},
    '../../api/client':{apiClient:{getSite:async id=>sites[id],getSiteCommands:async()=>({data:[],total:0})}},
    '../../composables/useConfirm':{useConfirm:()=>({confirm:async()=>false})},
    '../../composables/useToast':{useToast:()=>({addToast(){}})},
    '../../composables/useWebSocket':{useWebSocket:()=>({logs:vue.ref([]),connect(){},disconnect(){},clear(){}})},
    '../../components/AppButton.vue':box,'../../components/BaseModal.vue':box,
    '../../components/TableActionMenu.vue':box,'../../components/TablePagination.vue':box,
  });
  const h=host(),app=h.renderer.createApp(View);app.mount(h.root);t.after(()=>app.unmount());
  for (const [id,placeholder,directory] of [
    ['1','./app route:list','/home/fluxo/go.example/.fluxo-go/current'],
    ['2','artisan route:list','/home/fluxo/php.example/current'],
    ['3','npm run build','/home/fluxo/node.example'],
    ['4','.venv/bin/python --version','/home/fluxo/python.example/backend'],
  ]) {
    route.params.id=id;await settle();
    assert.equal(h.find(n=>n.type==='input').props.placeholder,placeholder);
    assert.ok(h.text().includes(`Runs from ${directory} as fluxo`));
  }
});
