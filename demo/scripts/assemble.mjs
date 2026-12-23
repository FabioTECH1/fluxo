import { copyFile, mkdir, rename } from 'node:fs/promises'

await mkdir('dist/demo', { recursive: true })
await rename('dist/index.html', 'dist/demo/index.html')
await copyFile('demo/public/_routes.json', 'dist/_routes.json')
await copyFile('demo/public/og-image.png', 'dist/og-image.png')
