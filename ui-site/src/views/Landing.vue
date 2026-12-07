<script setup lang="ts">
import { onMounted, ref } from 'vue'
import {
  Activity,
  ArrowRight,
  ArrowUpRight,
  Check,
  Cloud,
  Code2,
  Cpu,
  DatabaseBackup,
  Globe2,
  HeartHandshake,
  KeyRound,
  Layers3,
  Menu,
  Monitor,
  Moon,
  PlayCircle,
  Rocket,
  Server,
  ShieldCheck,
  SquareTerminal,
  Sun,
  Workflow,
  X,
  Zap,
} from '@lucide/vue'
import { useTheme } from '@fluxo/composables/useTheme'
import { version as appVersion } from '../../package.json'
import CopyCommand from '../components/CopyCommand.vue'

const { theme } = useTheme()
const mobileMenuOpen = ref(false)
const themeControlsReady = ref(false)
const activeTab = ref<'install' | 'login' | 'upgrade' | 'recovery'>('install')
const sshCommand = 'ssh root@SERVER_IP'
const prepareServerCommand = 'sudo apt update && sudo apt upgrade'
const installCommand = 'curl -fsSL https://fluxo.fabiotech.dev/install.sh | sudo bash'
const automatedInstallCommand = `${installCommand} -s -- --db-engine=mysql --redis --no-node`
const releaseUrl = `https://github.com/FabioTECH1/fluxo/releases/tag/v${appVersion}`
const loginUrl = 'https://SERVER_IP:9595'
const pinnedUpgradeCommand = 'curl -fsSL https://fluxo.fabiotech.dev/releases/RELEASE_TAG/install.sh | sudo env FLUXO_VERSION=RELEASE_TAG bash'
const showAdminUsernameCommand = 'sudo fluxo --show-admin-username'
const resetTokenCommand = 'sudo fluxo --reset-token'
const controlPanelPreviewUrl = `/og-image.png?v=${encodeURIComponent(appVersion)}-sites`

onMounted(() => {
  themeControlsReady.value = true
})

function toggleTheme() {
  if (theme.value === 'dark') {
    theme.value = 'light'
  } else if (theme.value === 'light') {
    theme.value = 'system'
  } else {
    theme.value = 'dark'
  }
}

function currentTheme() {
  return themeControlsReady.value ? theme.value : 'system'
}

function scrollTo(id: string) {
  document.getElementById(id)?.scrollIntoView({ behavior: 'smooth' })
  mobileMenuOpen.value = false
}

</script>

<template>
  <div class="bg-white dark:bg-gray-950 text-gray-900 dark:text-gray-100 antialiased transition-colors"
    style="font-family: Inter, system-ui, sans-serif">
    <header
      class="fixed top-0 inset-x-0 z-50 border-b border-gray-200 dark:border-gray-800 bg-white/80 dark:bg-gray-950/80 backdrop-blur-md">
      <div class="max-w-6xl mx-auto px-4 sm:px-6 lg:px-8 h-16 flex items-center justify-between">
        <router-link to="/" class="flex items-center gap-2 font-bold text-xl">
          <img src="/logo.png" alt="fluxo" class="h-8 w-8 object-cover" />
          <span>fluxo</span>
        </router-link>
        <nav class="hidden md:flex items-center gap-8 text-sm font-medium text-gray-600 dark:text-gray-400">
          <button @click="scrollTo('features')"
            class="hover:text-gray-900 dark:hover:text-gray-100 transition-colors">Features</button>
          <a href="/docs/" target="_blank" rel="noopener noreferrer"
            class="hover:text-gray-900 dark:hover:text-gray-100 transition-colors">Documentation</a>
          <router-link to="/blog"
            class="hover:text-gray-900 dark:hover:text-gray-100 transition-colors">Blog</router-link>
          <button @click="scrollTo('install')"
            class="hover:text-gray-900 dark:hover:text-gray-100 transition-colors">Install</button>
          <a href="https://github.com/FabioTECH1/fluxo" target="_blank"
            class="hover:text-gray-900 dark:hover:text-gray-100 transition-colors">GitHub</a>
          <button @click="toggleTheme"
            class="flex h-9 w-9 items-center justify-center rounded-lg hover:bg-gray-100 dark:hover:bg-gray-800 transition-colors"
            :aria-label="`Cycle color theme. Current theme: ${currentTheme()}`"
            :title="'Theme: ' + currentTheme()">
            <Sun v-if="currentTheme() === 'light'" class="h-4 w-4" aria-hidden="true" />
            <Moon v-else-if="currentTheme() === 'dark'" class="h-4 w-4" aria-hidden="true" />
            <Monitor v-else class="h-4 w-4" aria-hidden="true" />
          </button>
          <a href="/demo/sites" target="_blank" rel="noopener noreferrer"
            class="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-blue-600 text-white font-semibold text-sm hover:bg-blue-700 transition-colors shadow-sm">
            Live Demo <ArrowRight class="h-4 w-4" aria-hidden="true" />
          </a>
        </nav>
        <div class="flex items-center gap-1 md:hidden">
          <button @click="toggleTheme"
            class="flex h-10 w-10 items-center justify-center rounded-lg hover:bg-gray-100 dark:hover:bg-gray-800 transition-colors"
            :aria-label="`Cycle color theme. Current theme: ${currentTheme()}`"
            :title="'Theme: ' + currentTheme()">
            <Sun v-if="currentTheme() === 'light'" class="h-5 w-5" aria-hidden="true" />
            <Moon v-else-if="currentTheme() === 'dark'" class="h-5 w-5" aria-hidden="true" />
            <Monitor v-else class="h-5 w-5" aria-hidden="true" />
          </button>
          <button @click="mobileMenuOpen = !mobileMenuOpen"
            class="flex h-10 w-10 items-center justify-center rounded-lg hover:bg-gray-100 dark:hover:bg-gray-800 transition-colors"
            :aria-expanded="mobileMenuOpen"
            aria-label="Toggle navigation menu">
            <X v-if="mobileMenuOpen" class="h-6 w-6" aria-hidden="true" />
            <Menu v-else class="h-6 w-6" aria-hidden="true" />
          </button>
        </div>
      </div>
      <div v-if="mobileMenuOpen"
        class="md:hidden border-t border-gray-200 dark:border-gray-800 bg-white dark:bg-gray-950 px-4 py-4 space-y-4 text-sm">
        <button @click="scrollTo('features')"
          class="block w-full text-left py-2 text-gray-600 dark:text-gray-400 hover:text-gray-900 dark:hover:text-gray-100">Features</button>
        <a href="/docs/" target="_blank" rel="noopener noreferrer"
          class="block w-full text-left py-2 text-gray-600 dark:text-gray-400 hover:text-gray-900 dark:hover:text-gray-100">Documentation</a>
        <router-link to="/blog" @click="mobileMenuOpen = false"
          class="block w-full text-left py-2 text-gray-600 dark:text-gray-400 hover:text-gray-900 dark:hover:text-gray-100">Blog</router-link>
        <button @click="scrollTo('install')"
          class="block w-full text-left py-2 text-gray-600 dark:text-gray-400 hover:text-gray-900 dark:hover:text-gray-100">Install</button>
        <a href="https://github.com/FabioTECH1/fluxo" target="_blank"
          class="block w-full text-left py-2 text-gray-600 dark:text-gray-400 hover:text-gray-900 dark:hover:text-gray-100">GitHub</a>

        <a href="/demo/sites" target="_blank" rel="noopener noreferrer"
          class="flex w-full items-center justify-center gap-2 px-4 py-2.5 rounded-lg bg-blue-600 text-white font-semibold">
          Live Demo <ArrowRight class="h-4 w-4" aria-hidden="true" />
        </a>
      </div>
    </header>

    <section class="pt-28 pb-12 px-4 sm:px-6 lg:px-8 max-w-6xl mx-auto text-center sm:pt-32 sm:pb-16">
      <div
        class="inline-flex items-center gap-2 px-4 py-1.5 rounded-full bg-blue-50 dark:bg-blue-900/30 text-blue-700 dark:text-blue-300 text-sm font-medium mb-6 border border-blue-200 dark:border-blue-800">
        <Rocket class="h-4 w-4" aria-hidden="true" />
        Open source · AGPLv3
      </div>
      <h1 class="text-4xl sm:text-5xl lg:text-6xl font-extrabold leading-tight">
        The self-hosted control panel
        <span class="block text-blue-600 dark:text-blue-400">for modern web apps</span>
      </h1>
      <p class="mt-6 text-lg sm:text-xl text-gray-600 dark:text-gray-400 max-w-2xl mx-auto leading-relaxed">
        Deploy Laravel in PHP, Go, or Rust, alongside WordPress, Python, Node.js, and static sites.
        Manage deployments, HTTPS, databases, workers, and backups on your own VPS.
      </p>
      <div class="mt-8 flex flex-col sm:flex-row items-center justify-center gap-4">
        <a href="/demo/sites" target="_blank" rel="noopener noreferrer"
          class="w-full sm:w-auto inline-flex items-center justify-center gap-2 px-8 py-3.5 rounded-lg bg-blue-600 text-white font-semibold text-lg hover:bg-blue-700 transition-colors shadow-lg shadow-blue-600/20 dark:shadow-blue-600/10">
          <PlayCircle class="h-5 w-5" aria-hidden="true" />
          Live Demo
        </a>
        <button @click="scrollTo('install')"
          class="w-full sm:w-auto inline-flex items-center justify-center gap-2 px-8 py-3.5 rounded-lg border border-gray-300 dark:border-gray-700 text-gray-700 dark:text-gray-300 font-semibold text-lg hover:bg-gray-50 dark:hover:bg-gray-800 transition-colors">
          <SquareTerminal class="h-5 w-5" aria-hidden="true" />
          Install Fluxo
        </button>
      </div>
      <a href="/docs/" target="_blank" rel="noopener noreferrer"
        class="mt-5 inline-flex items-center gap-1.5 text-sm font-semibold text-gray-600 hover:text-blue-600 dark:text-gray-400 dark:hover:text-blue-400">
        Read the documentation <ArrowUpRight class="h-4 w-4" aria-hidden="true" />
      </a>
    </section>

    <section class="px-4 pb-16 sm:px-6 sm:pb-20 lg:px-8">
      <div class="mx-auto max-w-6xl">
        <div class="mb-5 flex flex-col gap-2 sm:flex-row sm:items-end sm:justify-between">
          <div>
            <p class="text-xs font-semibold uppercase text-blue-600 dark:text-blue-400">The actual control panel</p>
            <h2 class="mt-1 text-2xl font-bold">Your apps, at a glance</h2>
          </div>
          <a href="/demo/sites" target="_blank" rel="noopener noreferrer"
            class="inline-flex items-center gap-1.5 text-sm font-semibold text-blue-600 hover:text-blue-700 dark:text-blue-400 dark:hover:text-blue-300">
            Explore the live demo <ArrowRight class="h-4 w-4" aria-hidden="true" />
          </a>
        </div>
        <a href="/demo/sites" target="_blank" rel="noopener noreferrer"
          class="block overflow-hidden rounded-lg border border-gray-200 bg-gray-950 shadow-xl dark:border-gray-800"
          aria-label="Open the Fluxo live demo">
          <img :src="controlPanelPreviewUrl"
            alt="Fluxo Sites page showing Laravel PHP, Go, and Rust sites in the desktop dashboard"
            width="1440" height="930" class="block h-auto w-full" />
        </a>
      </div>
    </section>

    <section id="features" class="py-16 px-4 sm:px-6 lg:px-8 bg-gray-50 dark:bg-gray-900/50 sm:py-20">
      <div class="max-w-6xl mx-auto">
        <div class="text-center mb-12">
          <h2 class="text-3xl sm:text-4xl font-bold">Run your apps and server from one place</h2>
          <p class="mt-4 text-lg text-gray-600 dark:text-gray-400 max-w-2xl mx-auto">No hosted control plane and no
            recurring panel fee. Fluxo runs on supported Ubuntu servers under your control.</p>
        </div>
        <div class="grid sm:grid-cols-2 lg:grid-cols-3 gap-6">
          <div
            class="p-6 rounded-lg border border-gray-200 dark:border-gray-800 bg-white dark:bg-gray-900 hover:shadow-lg transition-shadow">
            <div
              class="w-10 h-10 rounded-lg bg-blue-100 dark:bg-blue-900/40 flex items-center justify-center text-blue-600 dark:text-blue-400 text-lg mb-4">
              <Layers3 class="h-5 w-5" aria-hidden="true" />
            </div>
            <h3 class="font-semibold text-lg mb-2">Choose your application stack</h3>
            <p class="text-gray-600 dark:text-gray-400 text-sm leading-relaxed">Host Laravel PHP, Go, and Rust apps,
              WordPress, Python services, Node.js apps, and static sites with settings that fit each stack.</p>
          </div>
          <div
            class="p-6 rounded-lg border border-gray-200 dark:border-gray-800 bg-white dark:bg-gray-900 hover:shadow-lg transition-shadow">
            <div
              class="w-10 h-10 rounded-lg bg-emerald-100 dark:bg-emerald-900/40 flex items-center justify-center text-emerald-600 dark:text-emerald-400 text-lg mb-4">
              <Workflow class="h-5 w-5" aria-hidden="true" />
            </div>
            <h3 class="font-semibold text-lg mb-2">Deploy with a clear history</h3>
            <p class="text-gray-600 dark:text-gray-400 text-sm leading-relaxed">Deploy from GitHub, follow build output,
              and review failures or roll back a successful deployment. Each app type uses its managed activation flow.</p>
          </div>
          <div
            class="p-6 rounded-lg border border-gray-200 dark:border-gray-800 bg-white dark:bg-gray-900 hover:shadow-lg transition-shadow">
            <div
              class="w-10 h-10 rounded-lg bg-green-100 dark:bg-green-900/40 flex items-center justify-center text-green-600 dark:text-green-400 text-lg mb-4">
              <ShieldCheck class="h-5 w-5" aria-hidden="true" />
            </div>
            <h3 class="font-semibold text-lg mb-2">Connect domains and HTTPS</h3>
            <p class="text-gray-600 dark:text-gray-400 text-sm leading-relaxed">Connect site and panel domains,
              issue or upload certificates, and manage redirects and Nginx settings from the dashboard.</p>
          </div>
          <div
            class="p-6 rounded-lg border border-gray-200 dark:border-gray-800 bg-white dark:bg-gray-900 hover:shadow-lg transition-shadow">
            <div
              class="w-10 h-10 rounded-lg bg-purple-100 dark:bg-purple-900/40 flex items-center justify-center text-purple-600 dark:text-purple-400 text-lg mb-4">
              <DatabaseBackup class="h-5 w-5" aria-hidden="true" />
            </div>
            <h3 class="font-semibold text-lg mb-2">Keep data and backups together</h3>
            <p class="text-gray-600 dark:text-gray-400 text-sm leading-relaxed">Connect MySQL, MariaDB, or PostgreSQL
              to your apps. Schedule site and database backups to private S3 or R2 storage.</p>
          </div>
          <div
            class="p-6 rounded-lg border border-gray-200 dark:border-gray-800 bg-white dark:bg-gray-900 hover:shadow-lg transition-shadow">
            <div
              class="w-10 h-10 rounded-lg bg-orange-100 dark:bg-orange-900/40 flex items-center justify-center text-orange-600 dark:text-orange-400 text-lg mb-4">
              <Activity class="h-5 w-5" aria-hidden="true" />
            </div>
            <h3 class="font-semibold text-lg mb-2">Keep workers and schedules running</h3>
            <p class="text-gray-600 dark:text-gray-400 text-sm leading-relaxed">Run managed app processes, Laravel
              queue workers, and scheduled jobs. Check their status and logs in the same place.</p>
          </div>
          <div
            class="p-6 rounded-lg border border-gray-200 dark:border-gray-800 bg-white dark:bg-gray-900 hover:shadow-lg transition-shadow">
            <div
              class="w-10 h-10 rounded-lg bg-rose-100 dark:bg-rose-900/40 flex items-center justify-center text-rose-600 dark:text-rose-400 text-lg mb-4">
              <SquareTerminal class="h-5 w-5" aria-hidden="true" />
            </div>
            <h3 class="font-semibold text-lg mb-2">Find the cause of a problem</h3>
            <p class="text-gray-600 dark:text-gray-400 text-sm leading-relaxed">Read app and server logs, inspect
              deployment output, run commands, and check resource usage without leaving the panel.</p>
          </div>
        </div>
      </div>
    </section>

    <!-- Provisioning Section -->
    <section class="py-20 px-4 sm:px-6 lg:px-8 max-w-6xl mx-auto border-t border-gray-100 dark:border-gray-900">
      <div class="grid lg:grid-cols-2 gap-8 lg:gap-16 items-center">
        <!-- Graphic -->
        <div class="flex justify-center items-center">
          <div
            class="w-full max-w-md bg-gray-950 dark:bg-black rounded-lg border border-gray-800 shadow-xl p-4 sm:p-6 font-mono text-xs text-gray-400 space-y-4 text-left">
            <!-- Window header -->
            <div class="flex items-center gap-1.5 pb-2 border-b border-gray-900">
              <span class="w-2 h-2 rounded-full bg-rose-500"></span>
              <span class="w-2 h-2 rounded-full bg-amber-500"></span>
              <span class="w-2 h-2 rounded-full bg-emerald-500"></span>
              <span class="ml-2 text-xs text-gray-500">vps-provision.sh</span>
            </div>

            <!-- Terminal Output -->
            <div class="space-y-1 text-xs leading-relaxed">
              <p class="text-blue-400">$ curl -fsSL https://fluxo.fabiotech.dev/install.sh | sudo bash</p>
              <p class="text-gray-500"># System: Ubuntu 24.04 LTS (x86_64)</p>
              <p class="text-gray-500"># Preparing server packages...</p>
              <p class="text-green-400">✔ Nginx installed</p>
              <p class="text-green-400">✔ PHP-FPM installed</p>
              <p class="text-green-400">✔ Selected database installed</p>
              <p class="text-green-400">✔ Certbot installed</p>
              <p class="text-green-400">✔ Firewall configured</p>
              <p class="text-blue-300">✔ Fluxo is ready on port 9595</p>
            </div>

            <div class="pt-4 border-t border-gray-900 flex flex-wrap gap-2 text-xs">
              <span class="px-2 py-0.5 rounded bg-gray-900 border border-gray-850 text-gray-300">
                Ubuntu 22.04+
              </span>
              <span class="px-2 py-0.5 rounded bg-gray-900 border border-gray-850 text-gray-300">
                x86_64 / ARM64
              </span>
            </div>
          </div>
        </div>

        <!-- Text details -->
        <div class="space-y-6 text-left">
          <h2 class="text-3xl sm:text-4xl font-bold">
            Deploy on your<br />
            <span class="text-blue-600 dark:text-blue-400">preferred VPS</span>
          </h2>
          <p class="text-gray-600 dark:text-gray-400 leading-relaxed text-base">
            Fluxo runs directly on a clean supported Ubuntu server. The installer validates the host and release-pinned tools before configuring services natively,
            without requiring a hosted control plane or container runtime.
          </p>

          <div class="space-y-6 pt-2">
            <div class="flex gap-4">
              <div
                class="w-10 h-10 rounded-lg bg-blue-50 dark:bg-blue-900/20 flex items-center justify-center shrink-0 text-blue-600 dark:text-blue-400 font-semibold text-lg">
                <Zap class="h-5 w-5" aria-hidden="true" />
              </div>
              <div>
                <h3 class="font-bold text-gray-900 dark:text-gray-100 text-base">Choose what your server needs</h3>
                <p class="text-sm text-gray-500 dark:text-gray-400 mt-1 leading-relaxed">
                  Choose Node.js, a database engine, and Redis during setup. Add Python app support or
                  the Go and Rust compilers with
                  <a href="/docs/getting-started/installation#set-up-optional-runtimes"
                    class="font-medium text-blue-600 hover:underline dark:text-blue-400">installer flags</a> or later from Runtime.
                </p>
              </div>
            </div>

            <div class="flex gap-4">
              <div
                class="w-10 h-10 rounded-lg bg-blue-50 dark:bg-blue-900/20 flex items-center justify-center shrink-0 text-blue-600 dark:text-blue-400 font-semibold text-lg">
                <Cloud class="h-5 w-5" aria-hidden="true" />
              </div>
              <div>
                <h3 class="font-bold text-gray-900 dark:text-gray-100 text-base">Use your own infrastructure</h3>
                <p class="text-sm text-gray-500 dark:text-gray-400 mt-1 leading-relaxed">
                  Deploy on AWS, DigitalOcean, Hetzner Cloud, Google Cloud, Vultr, or your own dedicated bare metal
                  server using a supported operating-system image. Your applications remain on infrastructure you control.
                </p>
              </div>
            </div>
          </div>
        </div>
      </div>
    </section>

    <!-- Runtime & Apps Section -->
    <section class="py-20 px-4 sm:px-6 lg:px-8 max-w-6xl mx-auto border-t border-gray-100 dark:border-gray-900">
      <div class="grid lg:grid-cols-2 gap-8 lg:gap-16 items-center">
        <!-- Text details -->
        <div class="space-y-6 text-left">
          <h2 class="text-3xl sm:text-4xl font-bold">
            One server, multiple<br />
            <span class="text-blue-600 dark:text-blue-400">application stacks</span>
          </h2>
          <p class="text-gray-600 dark:text-gray-400 leading-relaxed text-base">
            Choose the right stack for each app. Install runtimes as you need them and choose PHP, Go, or Rust versions for each site.
            Fluxo manages the web server and app processes.
          </p>

          <div class="grid sm:grid-cols-2 gap-4 pt-2">
            <div class="p-5 rounded-lg border border-gray-200 dark:border-gray-800 bg-white dark:bg-gray-900/40">
              <Code2 class="mb-2 h-5 w-5 text-indigo-600 dark:text-indigo-400" aria-hidden="true" />
              <h4 class="font-bold text-sm text-gray-900 dark:text-gray-100">PHP and WordPress</h4>
              <p class="text-xs text-gray-500 dark:text-gray-400 mt-1 leading-relaxed">
                Choose PHP versions for Laravel, WordPress, and custom PHP apps. Manage Laravel features
                when their packages are installed.
              </p>
            </div>

            <div class="p-5 rounded-lg border border-gray-200 dark:border-gray-800 bg-white dark:bg-gray-900/40">
              <Cpu class="mb-2 h-5 w-5 text-blue-600 dark:text-blue-400" aria-hidden="true" />
              <h4 class="font-bold text-sm text-gray-900 dark:text-gray-100">Laravel Go and Rust</h4>
              <p class="text-xs text-gray-500 dark:text-gray-400 mt-1 leading-relaxed">
                Choose a compiler, build from your repository, and run a managed app with Scheduler and Queue Worker controls.
              </p>
              <a href="/docs/sites/laravel-go" target="_blank" rel="noopener noreferrer"
                class="mt-2 inline-block text-xs font-semibold text-blue-600 hover:underline dark:text-blue-400">Go setup</a>
              <span class="mx-2 text-gray-400" aria-hidden="true">·</span>
              <a href="/docs/sites/laravel-rust" target="_blank" rel="noopener noreferrer"
                class="text-xs font-semibold text-blue-600 hover:underline dark:text-blue-400">Rust setup</a>
            </div>

            <div class="p-5 rounded-lg border border-gray-200 dark:border-gray-800 bg-white dark:bg-gray-900/40">
              <Server class="mb-2 h-5 w-5 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
              <h4 class="font-bold text-sm text-gray-900 dark:text-gray-100">Node.js apps</h4>
              <p class="text-xs text-gray-500 dark:text-gray-400 mt-1 leading-relaxed">
                Host Next.js, Nuxt, or custom JavaScript and TypeScript servers. Choose npm, pnpm, Yarn, or Bun, then let
                Fluxo build and supervise the app process.
              </p>
            </div>

            <div class="p-5 rounded-lg border border-gray-200 dark:border-gray-800 bg-white dark:bg-gray-900/40">
              <Code2 class="mb-2 h-5 w-5 text-blue-600 dark:text-blue-400" aria-hidden="true" />
              <h4 class="font-bold text-sm text-gray-900 dark:text-gray-100">Python apps</h4>
              <p class="text-xs text-gray-500 dark:text-gray-400 mt-1 leading-relaxed">
                Deploy Django, Flask, FastAPI, or generic WSGI and ASGI services with an isolated virtual environment,
                pip or uv, Nginx proxying, and a supervised systemd process.
              </p>
            </div>

            <div class="p-5 rounded-lg border border-gray-200 dark:border-gray-800 bg-white dark:bg-gray-900/40">
              <DatabaseBackup class="mb-2 h-5 w-5 text-purple-600 dark:text-purple-400" aria-hidden="true" />
              <h4 class="font-bold text-sm text-gray-900 dark:text-gray-100">Databases and Redis</h4>
              <p class="text-xs text-gray-500 dark:text-gray-400 mt-1 leading-relaxed">
                Manage database engines, application accounts, and access. Add Redis for caching
                and queues when your apps need it.
              </p>
            </div>

            <div class="p-5 rounded-lg border border-gray-200 dark:border-gray-800 bg-white dark:bg-gray-900/40">
              <Globe2 class="mb-2 h-5 w-5 text-orange-600 dark:text-orange-400" aria-hidden="true" />
              <h4 class="font-bold text-sm text-gray-900 dark:text-gray-100">Static sites</h4>
              <p class="text-xs text-gray-500 dark:text-gray-400 mt-1 leading-relaxed">
                Serve single-page frontend apps (Vue, React, Vite, or simple HTML/CSS/JS) with optimized virtual host
                configurations and release-based deployments when connected to Git.
              </p>
            </div>
          </div>
        </div>

        <!-- Graphic (Site Creator Wizard mock) -->
        <div class="flex justify-center items-center">
          <div
            class="w-full max-w-sm bg-white dark:bg-gray-900 rounded-lg border border-gray-200 dark:border-gray-800 shadow-xl p-6 space-y-4 text-left">
            <h4
              class="text-xs font-bold text-gray-900 dark:text-gray-100 flex items-center gap-1.5 pb-3 border-b border-gray-100 dark:border-gray-800">
              <Layers3 class="h-4 w-4 text-blue-600 dark:text-blue-400" aria-hidden="true" /> Create a Laravel site
            </h4>

            <div class="space-y-3">
              <div>
                <label class="block text-xs uppercase text-gray-500 dark:text-gray-400 font-bold mb-1">Application
                  Type</label>
                <div class="grid grid-cols-2 gap-2">
                  <div
                    class="px-3 py-2 rounded-lg border border-blue-200 dark:border-blue-900/60 bg-blue-50 dark:bg-blue-900/20 text-xs text-blue-800 dark:text-blue-200 font-semibold">
                    Laravel
                  </div>
                  <div
                    class="px-3 py-2 rounded-lg border border-gray-250 dark:border-gray-800 bg-gray-50 dark:bg-gray-950 text-xs text-gray-600 dark:text-gray-400 font-medium">
                    Node.js
                  </div>
                </div>
              </div>

              <div>
                <p class="block text-xs uppercase text-gray-500 dark:text-gray-400 font-bold mb-1">Language</p>
                <div class="grid grid-cols-3 gap-2 text-center text-xs">
                  <span class="rounded-lg border border-blue-200 bg-blue-50 px-2 py-2 text-blue-800 dark:border-blue-900/60 dark:bg-blue-900/20 dark:text-blue-200">PHP</span>
                  <span class="rounded-lg border border-gray-200 px-2 py-2 text-gray-600 dark:border-gray-800 dark:text-gray-400">Go</span>
                  <span class="rounded-lg border border-gray-200 px-2 py-2 text-gray-600 dark:border-gray-800 dark:text-gray-400">Rust</span>
                </div>
              </div>

              <div>
                <label class="block text-xs uppercase text-gray-500 dark:text-gray-400 font-bold mb-1">PHP
                  Version</label>
                <div
                  class="w-full px-3 py-1.5 rounded-lg border border-gray-255 dark:border-gray-800 bg-gray-55/50 dark:bg-gray-950 text-xs text-gray-800 dark:text-gray-300 font-medium flex justify-between items-center">
                  <span>PHP 8.4</span>
                  <span
                    class="text-xs bg-green-100 text-green-700 dark:bg-green-950/50 dark:text-green-400 px-1.5 py-0.5 rounded font-bold">Active</span>
                </div>
              </div>

              <div>
                <label class="block text-xs uppercase text-gray-500 dark:text-gray-400 font-bold mb-1">Database
                  Engine</label>
                <div
                  class="w-full px-3 py-1.5 rounded-lg border border-gray-255 dark:border-gray-800 bg-gray-55/50 dark:bg-gray-955 text-xs text-gray-800 dark:text-gray-300 font-medium">
                  MySQL / MariaDB
                </div>
              </div>

              <div
                class="rounded-lg border border-emerald-200 dark:border-emerald-900/50 bg-emerald-50 dark:bg-emerald-900/20 px-3 py-2 text-xs text-emerald-800 dark:text-emerald-200">
                Fluxo prepares the hosting configuration for your selected language and runtime.
              </div>

              <div class="pt-2 space-y-2">
                <div class="flex items-center gap-2">
                  <span class="flex h-4 w-4 items-center justify-center rounded-full bg-blue-50 text-blue-600 dark:bg-blue-900/30 dark:text-blue-400">
                    <Check class="h-3 w-3" aria-hidden="true" />
                  </span>
                  <span class="text-xs text-gray-600 dark:text-gray-400 text-left">Install Composer dependencies</span>
                </div>
                <div class="flex items-center gap-2">
                  <span class="flex h-4 w-4 items-center justify-center rounded-full bg-blue-50 text-blue-600 dark:bg-blue-900/30 dark:text-blue-400">
                    <Check class="h-3 w-3" aria-hidden="true" />
                  </span>
                  <span class="text-xs text-gray-600 dark:text-gray-400 text-left">Provision Let's Encrypt SSL</span>
                </div>
                <div class="flex items-center gap-2">
                  <span class="flex h-4 w-4 items-center justify-center rounded-full bg-blue-50 text-blue-600 dark:bg-blue-900/30 dark:text-blue-400">
                    <Check class="h-3 w-3" aria-hidden="true" />
                  </span>
                  <span class="text-xs text-gray-600 dark:text-gray-400 text-left">Activate the completed release</span>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </section>

    <!-- Component Logos Grid -->
    <div class="py-12 bg-gray-50/50 dark:bg-gray-900/20 border-t border-b border-gray-100 dark:border-gray-900/60">
      <div class="max-w-6xl mx-auto px-4 text-center space-y-6">
        <p class="text-xs uppercase text-gray-500 dark:text-gray-400 font-bold">
          Configured Components & Integrations
        </p>
        <div
          class="flex flex-wrap items-center justify-center gap-6 md:gap-8 opacity-60 dark:opacity-50 grayscale hover:grayscale-0 transition-all duration-300">
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/nginx/009639" alt="NGINX"
              class="h-6" /><span class="font-bold text-sm">NGINX</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/mariadb/003545" alt="MariaDB"
              class="h-6" /><span class="font-bold text-sm">MariaDB</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/phpmyadmin/6C78AF" alt="phpMyAdmin"
              class="h-6" /><span class="font-bold text-sm">phpMyAdmin</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/postgresql/4169E1" alt="PostgreSQL"
              class="h-6" /><span class="font-bold text-sm">PostgreSQL</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/php/777BB4" alt="PHP"
              class="h-6" /><span class="font-bold text-sm">PHP</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/laravel/FF2D20" alt="Laravel"
              class="h-6" /><span class="font-bold text-sm">Laravel</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/go/00ADD8" alt=""
              class="h-6" /><span class="font-bold text-sm">Go</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/rust/000000" alt=""
              class="h-6 dark:invert" /><span class="font-bold text-sm">Rust</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/wordpress/21759B" alt="WordPress"
              class="h-6" /><span class="font-bold text-sm">WordPress</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/redis/DC382D" alt="Redis"
              class="h-6" /><span class="font-bold text-sm">Redis</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/nodedotjs/5FA04E" alt="Node.js"
              class="h-6" /><span class="font-bold text-sm">Node.js</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/python/3776AB" alt="Python"
              class="h-6" /><span class="font-bold text-sm">Python</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/nextdotjs/000000" alt="Next.js"
              class="h-6 dark:invert" /><span class="font-bold text-sm">Next.js</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/nuxt/00DC82" alt="Nuxt"
              class="h-6" /><span class="font-bold text-sm">Nuxt</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/letsencrypt/003A70"
              alt="Let's Encrypt" class="h-6 dark:invert" /><span class="font-bold text-sm">Let's
              Encrypt</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/github/181717" alt="GitHub"
              class="h-6 dark:invert" /><span class="font-bold text-sm">GitHub</span></div>
          <div class="flex items-center gap-2"><img src="https://cdn.simpleicons.org/ubuntu/E95420" alt="Ubuntu Linux"
              class="h-6" /><span class="font-bold text-sm">Ubuntu</span></div>
        </div>
      </div>
    </div>

    <section id="demo" class="py-20 px-4 sm:px-6 lg:px-8 max-w-6xl mx-auto text-center">
      <h2 class="text-3xl sm:text-4xl font-bold mb-4">See it in action</h2>
      <p class="text-lg text-gray-600 dark:text-gray-400 max-w-2xl mx-auto mb-10">Try the live demo to explore the
        dashboard with simulated sites and actions. No account or server required.</p>
      <a href="/demo/sites" target="_blank" rel="noopener noreferrer"
        class="inline-flex items-center gap-3 px-8 py-4 rounded-lg bg-blue-600 text-white font-semibold text-lg hover:bg-blue-700 transition-colors shadow-lg">
        <PlayCircle class="h-6 w-6" aria-hidden="true" />
        Explore the demo
      </a>
    </section>

    <section id="install"
      class="py-20 px-4 sm:px-6 lg:px-8 bg-gray-50/50 dark:bg-gray-900/10 border-t border-gray-100 dark:border-gray-900/60">
      <div class="max-w-6xl mx-auto grid lg:grid-cols-12 gap-8 lg:gap-12 items-center">
        <!-- Text Column -->
        <div class="lg:col-span-5 space-y-6 text-left">
          <h2 class="text-3xl sm:text-4xl font-extrabold">
            Set up your <span class="text-blue-600 dark:text-blue-400">server</span>
          </h2>
          <p class="text-gray-600 dark:text-gray-400 text-base leading-relaxed font-sans">
            Installation happens over SSH on the VPS you want Fluxo to manage. Open a terminal, connect to the server
            as root, paste the installer command, and follow the prompts. Your browser is used after installation to
            open the Fluxo dashboard.
          </p>

          <div class="space-y-4 pt-2">
            <div class="flex items-center gap-3">
              <span class="flex h-7 w-7 items-center justify-center rounded-full bg-blue-50 text-blue-600 dark:bg-blue-900/20 dark:text-blue-400">
                <Server class="h-4 w-4" aria-hidden="true" />
              </span>
              <span class="text-sm font-semibold text-gray-700 dark:text-gray-300">Ubuntu 22.04 or newer</span>
            </div>
            <div class="flex items-center gap-3">
              <span class="flex h-7 w-7 items-center justify-center rounded-full bg-blue-50 text-blue-600 dark:bg-blue-900/20 dark:text-blue-400">
                <Cpu class="h-4 w-4" aria-hidden="true" />
              </span>
              <span class="text-sm font-semibold text-gray-700 dark:text-gray-300">Intel/AMD x86_64 or ARM64</span>
            </div>
            <div class="flex items-center gap-3">
              <span class="flex h-7 w-7 items-center justify-center rounded-full bg-blue-50 text-blue-600 dark:bg-blue-900/20 dark:text-blue-400">
                <KeyRound class="h-4 w-4" aria-hidden="true" />
              </span>
              <span class="text-sm font-semibold text-gray-700 dark:text-gray-300">Requires root SSH access</span>
            </div>
          </div>
        </div>

        <!-- Terminal Tabbed Column -->
        <div class="lg:col-span-7 w-full min-w-0">
          <div
            class="w-full bg-gray-950 dark:bg-black rounded-lg border border-gray-800 shadow-xl p-4 sm:p-6 space-y-4 overflow-hidden">

            <!-- Window header & Tabs -->
            <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-3 pb-3 border-b border-gray-900">
              <div class="flex items-center gap-1.5">
                <span class="w-2.5 h-2.5 rounded-full bg-rose-500"></span>
                <span class="w-2.5 h-2.5 rounded-full bg-amber-500"></span>
                <span class="w-2.5 h-2.5 rounded-full bg-emerald-500"></span>
                <span class="ml-2 text-xs font-mono text-gray-500">fluxo-setup</span>
              </div>

              <!-- Tab Selectors -->
              <div
                class="grid w-full grid-cols-2 bg-gray-900 p-0.5 rounded-lg border border-gray-800 text-xs font-semibold text-gray-400 sm:flex sm:w-auto self-start sm:self-auto">
                <button @click="activeTab = 'install'" class="px-2.5 py-1.5 rounded transition-colors cursor-pointer"
                  :class="activeTab === 'install' ? 'bg-gray-850 text-white font-bold' : 'hover:text-gray-200'">
                  1. Install
                </button>
                <button @click="activeTab = 'login'" class="px-2.5 py-1.5 rounded transition-colors cursor-pointer"
                  :class="activeTab === 'login' ? 'bg-gray-850 text-white font-bold' : 'hover:text-gray-200'">
                  2. Sign in
                </button>
                <button @click="activeTab = 'upgrade'" class="px-2.5 py-1.5 rounded transition-colors cursor-pointer"
                  :class="activeTab === 'upgrade' ? 'bg-gray-850 text-white font-bold' : 'hover:text-gray-200'">
                  3. Upgrade
                </button>
                <button @click="activeTab = 'recovery'" class="px-2.5 py-1.5 rounded transition-colors cursor-pointer"
                  :class="activeTab === 'recovery' ? 'bg-gray-850 text-white font-bold' : 'hover:text-gray-200'">
                  4. Recover access
                </button>
              </div>
            </div>

            <!-- Terminal Code Display -->
            <div class="min-h-[140px] text-left">
              <div v-if="activeTab === 'install'"
                class="space-y-3 font-mono text-xs leading-relaxed text-gray-300">
                <p class="text-gray-500"># 1. Connect to your VPS as root:</p>
                <CopyCommand :command="sshCommand" />
                <p class="text-gray-500"># Replace SERVER_IP with your VPS address.</p>
                <p class="text-gray-500"># 2. Update packages on the fresh server:</p>
                <CopyCommand :command="prepareServerCommand" />
                <p class="text-gray-500"># If Ubuntu requests a restart, reboot and reconnect before continuing.</p>
                <p class="text-gray-500"># 3. Run the installer in the SSH session:</p>
                <CopyCommand :command="installCommand" />
                <p class="text-gray-500"># This command installs the latest stable release.</p>
                <div class="space-y-1 text-gray-500">
                  <p># The installer automatically provisions:</p>
                  <p># - Nginx Web Server &amp; default PHP 8.4</p>
                  <p># - Safe UFW defaults &amp; Fail2Ban</p>
                  <p># - Certbot Let's Encrypt engine</p>
                  <p>#</p>
                  <p># The installer asks about Node.js, the database engine, and Redis.</p>
                </div>
                <p class="text-gray-500"># For automated setups, you can bypass prompts using flags:</p>
                <CopyCommand :command="automatedInstallCommand" />
                <p class="text-gray-400">Add <code>--python</code> for Python app tools, <code>--go</code> for Laravel Go, or <code>--rust</code> for Laravel Rust.</p>
                <p class="flex flex-wrap gap-x-4 gap-y-1">
                  <a href="/docs/getting-started/installation#unattended-installation" class="text-blue-300 underline">See installer flags</a>
                  <a :href="releaseUrl" class="text-blue-300 underline">Read the v{{ appVersion }} release notes</a>
                </p>
              </div>

              <div v-else-if="activeTab === 'login'"
                class="space-y-3 font-mono text-xs leading-relaxed text-gray-300">
                <div class="space-y-1 text-gray-500">
                  <p># 1. Open the Fluxo Web Panel in your browser:</p>
                </div>
                <CopyCommand :command="loginUrl" />
                <p class="text-gray-500"># Replace SERVER_IP with your VPS address.</p>
                <p class="text-gray-500"># Ignore the self-signed certificate warning, then click Advanced &amp; Proceed.</p>
                <p class="text-gray-500"># 2. Use the bootstrap token displayed when provisioning completes.</p>
              </div>

              <div v-else-if="activeTab === 'upgrade'"
                class="space-y-3 font-mono text-xs leading-relaxed text-gray-300">
                <p class="text-gray-500"># Re-run the installer script to upgrade the binary:</p>
                <CopyCommand :command="installCommand" />
                <p class="text-gray-500"># Or choose a published release by its tag:</p>
                <CopyCommand :command="pinnedUpgradeCommand" />
                <p class="text-gray-500"># Replace both RELEASE_TAG values with the same tag from GitHub Releases.</p>
              </div>

              <div v-else class="space-y-3 font-mono text-xs leading-relaxed text-gray-300">
                <p class="text-gray-500"># Retrieve the admin username without changing the account:</p>
                <CopyCommand :command="showAdminUsernameCommand" />
                <p class="text-gray-500"># Generate a new admin login token if you are locked out:</p>
                <CopyCommand :command="resetTokenCommand" />
                <p class="text-gray-500"># Reset displays the username and new token. Existing sessions are invalidated.</p>
              </div>
            </div>

          </div>
        </div>
      </div>
    </section>

    <footer class="border-t border-gray-200 dark:border-gray-800 py-12 px-4 sm:px-6 lg:px-8">
      <div class="max-w-6xl mx-auto mb-8 text-center pb-8 border-b border-gray-100 dark:border-gray-850/60">
        <h3 class="font-bold text-gray-900 dark:text-gray-100 mb-2 flex items-center justify-center gap-2">
          <HeartHandshake class="h-5 w-5 text-blue-600 dark:text-blue-400" aria-hidden="true" />
          Community Contributions Welcome
        </h3>
        <p class="text-sm text-gray-600 dark:text-gray-400 max-w-2xl mx-auto">
          Fluxo is open-source software under AGPLv3. We actively welcome pull requests, bug reports, and ideas from the
          community. Help shape the future of server management.
        </p>
      </div>

      <div class="max-w-6xl mx-auto flex flex-col sm:flex-row items-center justify-between gap-4">
        <div class="flex items-center gap-2 font-bold text-lg">
          <img src="/logo.png" alt="fluxo" class="h-8 w-8 object-cover" />
          <span>fluxo</span>
        </div>
        <div class="flex items-center gap-6 text-sm text-gray-500 dark:text-gray-500">
          <a href="/docs/" target="_blank" rel="noopener noreferrer"
            class="hover:text-gray-700 dark:hover:text-gray-300 transition-colors">Documentation</a>
          <router-link to="/blog"
            class="hover:text-gray-700 dark:hover:text-gray-300 transition-colors">Blog</router-link>
          <a href="https://github.com/FabioTECH1/fluxo" target="_blank"
            class="hover:text-gray-700 dark:hover:text-gray-300 transition-colors">GitHub</a>
          <a href="https://github.com/FabioTECH1/fluxo/releases" target="_blank"
            class="hover:text-gray-700 dark:hover:text-gray-300 transition-colors">Releases</a>
          <a href="https://github.com/FabioTECH1/fluxo/issues" target="_blank"
            class="hover:text-gray-700 dark:hover:text-gray-300 transition-colors">Issues</a>
        </div>
        <p class="text-sm text-gray-400 dark:text-gray-600">Open Source · <a href="https://github.com/FabioTECH1/fluxo/blob/main/LICENSE" target="_blank" rel="noopener noreferrer">AGPLv3 License</a></p>
      </div>
    </footer>
  </div>
</template>
