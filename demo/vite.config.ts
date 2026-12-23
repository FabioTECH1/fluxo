import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'
import path from 'node:path'
import { version } from '../ui/package.json'

export default defineConfig(({ command }) => ({
  plugins: [
    vue(),
    tailwindcss(),
    {
      name: 'fluxo-demo',
      enforce: 'pre',
      resolveId(id, importer) {
        if (id.endsWith('/composables/useWebSocket') && importer?.startsWith(path.resolve(__dirname, '../ui/src') + '/')) {
          return path.resolve(__dirname, 'src/api/logs.ts')
        }
        if (id === '../router' && importer?.endsWith('/ui/src/api/client.ts')) {
          return path.resolve(__dirname, 'src/router.ts')
        }
      },
      transformIndexHtml: {
        order: 'pre',
        handler: html => html.replaceAll('%VITE_FLUXO_VERSION%', version),
      },
    },
  ],
  base: command === 'serve' ? '/demo/' : '/',
  publicDir: '../ui/public',
  build: {
    outDir: '../dist',
    emptyOutDir: true,
    // Keep assets outside the /demo/* history fallback on Pages.
    assetsDir: 'demo-assets',
  },
  resolve: {
    alias: { '@fluxo': path.resolve(__dirname, '../ui/src') },
    dedupe: ['vue', 'vue-router', 'pinia'],
  },
  server: { fs: { allow: [path.resolve(__dirname, '..')] } },
}))
