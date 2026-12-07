<template>
  <BaseModal
    v-model="visible"
    title="Create New Site"
    :loading="loading"
    :confirm-disabled="siteCreationBlocked"
    :dismiss-on-backdrop="false"
    :dismiss-on-escape="false"
    cancel-text="Close"
    confirm-text="Create Site"
    @submit="formRef?.requestSubmit()"
  >
    <form ref="formRef" @submit.prevent="submit">
      <ErrorAlert :message="error" />

      <div class="mb-5">
        <FormGroup label="Domain Name">
          <input v-model="form.domain" type="text" required class="w-full border border-gray-200 dark:border-gray-600 dark:bg-gray-800 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow" placeholder="example.com">
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ domainRedirectSummary }}
            <button
              v-if="!siteDomainIsSubdomain && !classifyingSiteDomain"
              type="button"
              :disabled="!form.domain.trim()"
              class="font-semibold text-blue-600 hover:text-blue-700 disabled:cursor-not-allowed disabled:text-gray-400 disabled:hover:text-gray-400 dark:text-blue-400 dark:hover:text-blue-300 dark:disabled:text-gray-600 dark:disabled:hover:text-gray-600"
              @click="showDomainConfiguration = true"
            >Change</button>
          </p>
        </FormGroup>
      </div>

      <div class="mb-5 space-y-4">
        <FormGroup label="Application Type" for-attr="create-site-app-type">
          <div class="flex items-start gap-3">
            <AppTypeIcon :app-type="form.app_type" class="mt-0.5" />
            <div class="min-w-0 flex-1">
              <select id="create-site-app-type" v-model="applicationFamily" :aria-describedby="selectedAppType.description ? 'create-site-app-type-description' : undefined" class="w-full border border-gray-200 dark:border-gray-600 dark:bg-gray-800 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow">
                <option v-for="type in appTypes" :key="type.value" :value="type.value">{{ type.label }}</option>
              </select>
              <p v-if="selectedAppType.description" id="create-site-app-type-description" class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ selectedAppType.description }}</p>
            </div>
          </div>
        </FormGroup>
        <FormGroup v-if="applicationFamily === 'laravel'" label="Language">
          <div role="radiogroup" aria-label="Language" class="grid grid-cols-3 overflow-hidden rounded-lg border border-gray-200 dark:border-gray-700">
            <label v-for="language in laravelLanguages" :key="language.value" :title="language.hint"
              class="flex items-center gap-2 border-r border-gray-200 px-3 py-3 last:border-r-0 dark:border-gray-700"
              :class="[
                language.disabled ? 'cursor-not-allowed text-gray-400 dark:text-gray-500' : 'cursor-pointer text-gray-800 dark:text-gray-100',
                form.app_type === language.value ? 'bg-blue-50 dark:bg-blue-900/30' : 'bg-white dark:bg-gray-900',
              ]">
              <input v-if="language.value === 'laravel-rust'" :checked="form.app_type === language.value" type="radio" name="create-site-laravel-language"
                @change="chooseLaravelLanguage(language.value, $event)"
                :value="language.value" :disabled="language.disabled"
                :aria-label="language.hint ? language.label + ': ' + language.hint : language.label"
                class="shrink-0 text-blue-600 focus:ring-blue-500">
              <input v-else v-model="form.app_type" type="radio" name="create-site-laravel-language"
                :value="language.value" :disabled="language.disabled"
                :aria-label="language.hint ? language.label + ': ' + language.hint : language.label"
                class="shrink-0 text-blue-600 focus:ring-blue-500">
              <span class="text-sm font-semibold">{{ language.label }}</span>
            </label>
          </div>
          <p v-if="!goReady" class="mt-2 text-xs text-gray-500 dark:text-gray-400" aria-live="polite">
            <template v-if="goRuntimeLoading">Checking Go build tools…</template>
            <span v-else-if="goRuntimeError" role="alert" class="font-medium text-red-600 dark:text-red-400">{{ goRuntimeError }}</span>
            <span v-else class="font-medium text-amber-700 dark:text-amber-400">Go build tools are required.</span>
            <template v-if="!goRuntimeLoading">
              <RouterLink to="/runtime/go" class="text-blue-600 hover:underline dark:text-blue-400">Check Go setup</RouterLink>
              <button type="button" class="ml-2 text-blue-600 hover:underline dark:text-blue-400" @click="refreshGoRuntime">Check again</button>
            </template>
          </p>
          <p v-if="!rustReady" class="mt-2 text-xs text-gray-500 dark:text-gray-400" aria-live="polite">
            <template v-if="rustRuntimeLoading">Checking Rust build tools…</template>
            <template v-else>
              <span class="font-medium text-amber-700 dark:text-amber-400">{{ rustError || 'A ready Rust compiler is required.' }}</span>
              <RouterLink to="/runtime/rust" class="ml-1 text-blue-600 hover:underline dark:text-blue-400">Check Rust setup</RouterLink>
              <button type="button" class="ml-2 text-blue-600 hover:underline dark:text-blue-400" @click="refreshRust(true)">Check again</button>
            </template>
          </p>
        </FormGroup>
        <FormGroup v-if="['laravel-go', 'laravel-rust'].includes(form.app_type)"
          :label="form.app_type === 'laravel-rust' ? 'Rust version' : 'Go version'" :for-attr="`create-site-${form.app_type === 'laravel-rust' ? 'rust' : 'go'}-version`">
          <select :id="`create-site-${form.app_type === 'laravel-rust' ? 'rust' : 'go'}-version`" v-model="selectedCompilerVersion"
            :disabled="form.app_type === 'laravel-go' ? goRuntimeLoading : rustRuntimeLoading"
            class="w-full rounded-lg border border-gray-200 px-3 py-2 text-sm dark:border-gray-600 dark:bg-gray-800">
            <option v-if="!selectedCompilerVersion" value="" disabled>Select a version</option>
            <option v-for="version in compilerVersions" :key="version.value" :value="version.value">
              {{ version.label }}{{ version.default ? ' (default)' : '' }}
            </option>
          </select>
        </FormGroup>
      </div>

      <p v-if="form.app_type === 'node' && (nodeRuntimeLoading || !nodeRuntime?.toolchain_ready)" class="mb-5 text-xs text-gray-500 dark:text-gray-400" aria-live="polite">
        <template v-if="nodeRuntimeLoading">Checking Node.js build tools…</template>
        <span v-else-if="nodeRuntimeError" role="alert" class="font-medium text-red-600 dark:text-red-400">{{ nodeRuntimeError }}</span>
        <span v-else class="font-medium text-amber-700 dark:text-amber-400">Node.js setup is incomplete.<template v-if="nodeRuntime?.missing?.length"> Required: {{ nodeRuntime.missing.join(', ') }}.</template></span>
        <template v-if="!nodeRuntimeLoading">
          <a :href="nodeRuntimeHref" target="_blank" rel="noopener noreferrer" class="text-blue-600 hover:underline dark:text-blue-400">Open Node.js Runtime</a>
          <button type="button" class="ml-2 text-blue-600 hover:underline dark:text-blue-400" @click="refreshNodeRuntime">Check again</button>
        </template>
      </p>

      <p v-if="form.app_type === 'python' && (pythonRuntimeLoading || !pythonRuntime?.toolchain_ready)" class="mb-5 text-xs text-gray-500 dark:text-gray-400" aria-live="polite">
        <template v-if="pythonRuntimeLoading">Checking Python build tools…</template>
        <span v-else-if="pythonRuntimeError" role="alert" class="font-medium text-red-600 dark:text-red-400">{{ pythonRuntimeError }}</span>
        <span v-else class="font-medium text-amber-700 dark:text-amber-400">Python setup is incomplete.<template v-if="pythonRuntime?.missing?.length"> Required: {{ pythonRuntime.missing.join(', ') }}.</template></span>
        <template v-if="!pythonRuntimeLoading">
          <a :href="pythonRuntimeHref" target="_blank" rel="noopener noreferrer" class="text-blue-600 hover:underline dark:text-blue-400">Open Python Runtime</a>
          <button type="button" class="ml-2 text-blue-600 hover:underline dark:text-blue-400" @click="refreshPythonRuntime">Check again</button>
        </template>
      </p>

      <div v-if="form.app_type === 'node'" class="mb-5 space-y-4">
        <FormGroup label="Preset">
          <div role="radiogroup" aria-label="Node.js preset" :class="{ 'opacity-50 [&_label]:cursor-not-allowed': nodeCreationBlocked }" class="grid grid-cols-1 sm:grid-cols-3 border border-gray-200 dark:border-gray-700 rounded-lg overflow-hidden">
            <label class="flex items-center gap-2 px-4 py-3 cursor-pointer border-b sm:border-b-0 sm:border-r border-gray-200 dark:border-gray-700" :class="form.node_preset === 'next' ? 'bg-blue-50 dark:bg-blue-900/30' : 'bg-white dark:bg-gray-900'">
              <input v-model="form.node_preset" :disabled="nodeCreationBlocked" type="radio" value="next" class="text-blue-600 focus:ring-blue-500">
              <span class="text-sm font-semibold text-gray-800 dark:text-gray-100">Next.js</span>
            </label>
            <label class="flex items-center gap-2 px-4 py-3 cursor-pointer border-b sm:border-b-0 sm:border-r border-gray-200 dark:border-gray-700" :class="form.node_preset === 'nuxt' ? 'bg-blue-50 dark:bg-blue-900/30' : 'bg-white dark:bg-gray-900'">
              <input v-model="form.node_preset" :disabled="nodeCreationBlocked" type="radio" value="nuxt" class="text-blue-600 focus:ring-blue-500">
              <span class="text-sm font-semibold text-gray-800 dark:text-gray-100">Nuxt</span>
            </label>
            <label class="flex items-center gap-2 px-4 py-3 cursor-pointer" :class="form.node_preset === 'generic' ? 'bg-blue-50 dark:bg-blue-900/30' : 'bg-white dark:bg-gray-900'">
              <input v-model="form.node_preset" :disabled="nodeCreationBlocked" type="radio" value="generic" class="text-blue-600 focus:ring-blue-500">
              <span class="text-sm font-semibold text-gray-800 dark:text-gray-100">Generic</span>
            </label>
          </div>
        </FormGroup>

        <FormGroup label="Mode">
          <div class="grid grid-cols-1 sm:grid-cols-2 border border-gray-200 dark:border-gray-700 rounded-lg overflow-hidden">
            <label class="flex items-start gap-3 px-4 py-3 cursor-pointer border-b sm:border-b-0 sm:border-r border-gray-200 dark:border-gray-700" :class="form.node_mode === 'server' ? 'bg-blue-50 dark:bg-blue-900/30' : 'bg-white dark:bg-gray-900'">
              <input v-model="form.node_mode" type="radio" value="server" class="mt-1 text-blue-600 focus:ring-blue-500">
              <span>
                <span class="block text-sm font-semibold text-gray-800 dark:text-gray-100">Server-rendered app</span>
                <span class="block text-xs text-gray-500 dark:text-gray-400">Run a Node process behind Nginx.</span>
              </span>
            </label>
            <label class="flex items-start gap-3 px-4 py-3 cursor-pointer" :class="form.node_mode === 'static' ? 'bg-blue-50 dark:bg-blue-900/30' : 'bg-white dark:bg-gray-900'">
              <input v-model="form.node_mode" type="radio" value="static" class="mt-1 text-blue-600 focus:ring-blue-500">
              <span>
                <span class="block text-sm font-semibold text-gray-800 dark:text-gray-100">Static build</span>
                <span class="block text-xs text-gray-500 dark:text-gray-400">Build files and serve them directly.</span>
              </span>
            </label>
          </div>
        </FormGroup>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
          <FormGroup label="Package manager">
            <select v-model="form.package_manager" class="w-full border border-gray-200 dark:border-gray-600 dark:bg-gray-800 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow">
              <option value="npm">npm</option>
              <option value="pnpm">pnpm</option>
              <option value="yarn">Yarn</option>
              <option value="bun">Bun</option>
              <option value="none">None</option>
            </select>
          </FormGroup>

          <FormGroup label="Build command">
            <input v-model="form.build_command" type="text" class="w-full border border-gray-200 dark:border-gray-600 dark:bg-gray-800 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow font-mono text-sm" placeholder="npm run build">
          </FormGroup>
        </div>

        <FormGroup v-if="form.node_mode === 'static'" label="Static output directory">
          <input v-model="form.static_output_dir" type="text" class="w-full border border-gray-200 dark:border-gray-600 dark:bg-gray-800 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow font-mono text-sm" placeholder="out">
        </FormGroup>
      </div>

      <div v-if="form.app_type === 'python'" class="mb-5 space-y-4">
        <FormGroup label="Preset">
          <div role="radiogroup" aria-label="Python preset" :class="{ 'opacity-50 [&_label]:cursor-not-allowed': pythonCreationBlocked }" class="grid grid-cols-2 overflow-hidden rounded-lg border border-gray-200 dark:border-gray-700 sm:grid-cols-4">
            <label v-for="preset in pythonPresets" :key="preset.value"
              class="flex cursor-pointer items-center gap-2 border-gray-200 px-3 py-3 dark:border-gray-700"
              :class="[preset.border, form.python_preset === preset.value ? 'bg-blue-50 dark:bg-blue-900/30' : 'bg-white dark:bg-gray-900']">
              <input v-model="form.python_preset" :disabled="pythonCreationBlocked" type="radio" :value="preset.value" class="text-blue-600 focus:ring-blue-500">
              <span class="text-sm font-semibold text-gray-800 dark:text-gray-100">{{ preset.label }}</span>
            </label>
          </div>
        </FormGroup>

        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <FormGroup label="Dependency manager">
            <select v-model="form.package_manager" class="w-full rounded-lg border border-gray-200 px-3 py-2 transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800">
              <option value="pip">pip</option>
              <option value="uv">uv</option>
            </select>
          </FormGroup>
          <FormGroup label="Application Port" for-attr="create-site-app-port" :error="applicationPortError" :hint="applicationPortHint">
            <input id="create-site-app-port" v-model.number="applicationPort" type="number" min="1" max="65535" :aria-invalid="!!applicationPortError" :aria-describedby="applicationPortError ? 'create-site-app-port-error' : 'create-site-app-port-hint'" class="w-full rounded-lg border border-gray-200 px-3 py-2 transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800">
          </FormGroup>
        </div>

        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <FormGroup label="App directory" hint="Relative to the repository root.">
            <input v-model="form.app_directory" type="text" class="w-full rounded-lg border border-gray-200 px-3 py-2 font-mono text-sm transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800" placeholder=".">
          </FormGroup>
          <FormGroup label="Application entrypoint">
            <input v-model="form.python_entrypoint" type="text" class="w-full rounded-lg border border-gray-200 px-3 py-2 font-mono text-sm transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800" :placeholder="pythonEntrypointPlaceholder">
          </FormGroup>
        </div>

        <FormGroup label="Build command" hint="Optional commands run after dependencies are installed.">
          <input v-model="form.build_command" type="text" class="w-full rounded-lg border border-gray-200 px-3 py-2 font-mono text-sm transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800" placeholder="Optional">
        </FormGroup>

        <FormGroup v-if="form.python_preset === 'generic'" label="Start command" hint="Required for a repository; use $FLUXO_APP_PORT for the managed port.">
          <input v-model="form.start_command" type="text" class="w-full rounded-lg border border-gray-200 px-3 py-2 font-mono text-sm transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800" placeholder=".venv/bin/gunicorn app:application --bind 127.0.0.1:$FLUXO_APP_PORT">
        </FormGroup>
      </div>

      <div class="mb-5" v-if="(form.app_type === 'node' && form.node_mode === 'server') || ['laravel-go', 'laravel-rust'].includes(form.app_type)">
        <FormGroup label="Application Port" for-attr="create-site-app-port" :error="applicationPortError" :hint="applicationPortHint">
          <input id="create-site-app-port" v-model.number="applicationPort" type="number" min="1" max="65535" :aria-invalid="!!applicationPortError" :aria-describedby="applicationPortError ? 'create-site-app-port-error' : 'create-site-app-port-hint'" class="w-full border border-gray-200 dark:border-gray-600 dark:bg-gray-800 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow">
        </FormGroup>
      </div>

      <div class="mb-5" v-if="form.app_type === 'laravel' || form.app_type === 'php' || form.app_type === 'wordpress'">
        <FormGroup label="PHP Version">
          <template #hint>Need a different PHP version? Install more versions in <RouterLink v-slot="{href,navigate}" to="/runtime/php" custom><a :href="href" class="text-blue-600 hover:underline dark:text-blue-400" @click="event => openPHPRuntime(event,navigate)">Runtime → PHP</a></RouterLink>.</template>
          <select v-model="form.php_version" class="w-full border border-gray-200 dark:border-gray-600 dark:bg-gray-800 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow">
            <option v-for="v in phpVersions" :key="v" :value="v">{{ v }}</option>
          </select>
        </FormGroup>
      </div>

      <div class="mb-5" v-if="form.app_type === 'laravel' || form.app_type === 'php'">
        <ToggleSwitch v-model="form.install_composer" label="Install Composer dependencies" />
      </div>

      <div v-if="supportsDatabase && selectableDbEngines.length > 0" class="mb-5">
        <ToggleSwitch v-if="form.app_type !== 'wordpress'" v-model="connectDb" label="Connect database" />

        <div v-if="connectDb" class="mt-4 space-y-4">
          <div v-if="dbEngines.length > 0" class="mb-4">
            <label class="block text-gray-700 dark:text-gray-300 text-sm font-bold mb-2">Database Engine</label>
            <div class="flex gap-4">
              <label v-for="eng in selectableDbEngines" :key="eng" class="flex items-center gap-2 cursor-pointer">
                <input type="radio" v-model="form.db_engine" :value="eng" class="text-blue-600 dark:text-blue-400 focus:ring-blue-500">
                <span class="text-sm text-gray-700 dark:text-gray-300">
                  {{ eng === 'mysql' ? 'MySQL' : (eng === 'postgres' ? 'PostgreSQL' : eng) }}
                </span>
              </label>
            </div>
          </div>

          <div>
            <label class="block text-gray-700 dark:text-gray-300 text-sm font-bold mb-2">Select or create a new database to connect to your site.</label>
            <div class="flex flex-col gap-3 sm:flex-row">
              <select v-model="selectedDb" :disabled="databaseOptionsLoading" class="w-full min-w-0 border border-gray-200 dark:border-gray-600 dark:bg-gray-800 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow text-sm disabled:cursor-wait disabled:opacity-60 sm:flex-1">
                <option value="">{{ databaseOptionsLoading ? '-- Loading databases --' : filteredDbs.length === 0 ? '-- No databases for this engine --' : '-- Select or create a database --' }}</option>
                <option v-for="db in filteredDbs" :key="db.engine + ':' + db.name" :value="(db.engine || 'mysql') + ':' + db.name" :disabled="!!Number(db.site_id || 0)">{{ db.name }}{{ Number(db.site_id || 0) ? ' — Already connected to a site' : '' }}</option>
              </select>
              <button type="button" @click="showAddDbModal = true" class="w-full px-4 py-2 text-white bg-blue-600 rounded-lg hover:bg-blue-700 font-medium shadow-sm transition-colors text-sm whitespace-nowrap sm:w-auto">Add Database</button>
            </div>
            <p v-if="databaseOptionsError" class="mt-2 text-xs text-red-600 dark:text-red-400">{{ databaseOptionsError }}</p>
          </div>

          <div v-if="selectedDb" class="grid gap-4 rounded-lg border border-gray-200 bg-gray-50 p-4 dark:border-gray-700 dark:bg-gray-800/50 sm:grid-cols-2">
            <FormGroup label="Database Username" hint="Required. Control-plane accounts cannot be connected to applications.">
              <input v-model.trim="selectedDbCredentials.user" type="text" required autocomplete="username"
                class="w-full rounded-lg border border-gray-200 px-3 py-2 font-mono text-sm transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800"
                placeholder="app_database_user">
            </FormGroup>
            <FormGroup label="Database Password" hint="Required for the dedicated database user.">
              <div class="relative">
                <input v-model="selectedDbCredentials.password" :type="showSelectedDbPass ? 'text' : 'password'"
                  required autocomplete="current-password"
                  class="w-full rounded-lg border border-gray-200 px-3 py-2 pr-10 font-mono text-sm transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-blue-500 dark:border-gray-600 dark:bg-gray-800"
                  placeholder="Enter the database user password">
                <button type="button" @click="showSelectedDbPass = !showSelectedDbPass"
                  class="absolute inset-y-0 right-0 px-3 text-gray-400 hover:text-gray-600 dark:text-gray-500 dark:hover:text-gray-300"
                  :aria-label="showSelectedDbPass ? 'Hide database password' : 'Show database password'">
                  {{ showSelectedDbPass ? '●' : '◉' }}
                </button>
              </div>
            </FormGroup>
          </div>
        </div>
      </div>

      <p v-if="form.app_type === 'wordpress' && !dbEngines.includes('mysql')" class="mb-5 rounded-lg border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-800 dark:border-amber-900 dark:bg-amber-950/30 dark:text-amber-300">
        Install MySQL or MariaDB from Runtime before creating a WordPress site.
      </p>

      <!-- Stack source controls on mobile; align their inputs on wider screens. -->
      <div v-if="form.app_type !== 'wordpress'" :class="selectedAccountId && repos.length > 0 ? 'grid grid-cols-1 items-end gap-4 mb-5 sm:grid-cols-2' : 'mb-5'">
        <!-- Source Control Account Select -->
        <div>
          <FormGroup label="Source Control Account">
            <div class="flex items-center gap-2">
              <select :disabled="refreshingGitAccounts" v-model="selectedAccountId" @change="onAccountChange" class="h-10 min-w-0 flex-1 border border-gray-200 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow">
                <option :value="null">-- Select a GitHub Account (Optional) --</option>
                <option v-for="acc in gitAccounts" :key="acc.id" :value="acc.id">{{ acc.name }}</option>
              </select>
              <AppButton variant="secondary" class="h-10 shrink-0 justify-center" :loading="refreshingGitAccounts" @click="refreshGitAccounts" aria-label="Refresh source control accounts" title="Refresh source control accounts">
                <svg class="h-4 w-4 shrink-0" :class="{ 'animate-spin': refreshingGitAccounts }" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" /></svg>
              </AppButton>
            </div>
            <p v-if="gitAccounts.length === 0" class="text-xs text-yellow-600 dark:text-yellow-400 mt-1">
              No source control accounts connected. Connect one in 
              <router-link to="/settings/source-control" class="underline font-medium hover:text-yellow-800 dark:hover:text-yellow-300" @click="visible = false">Server Settings</router-link>.
            </p>
          </FormGroup>
        </div>

        <!-- GitHub Organization Select (Optional) -->
        <div v-if="selectedAccountId && repos.length > 0">
          <FormGroup label="GitHub Organization (Optional)">
            <select v-model="selectedOrg" @change="onOrgChange" class="h-10 w-full border border-gray-200 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow">
              <option value="">All Organizations / Users</option>
              <option v-for="org in uniqueOrgs" :key="org" :value="org">{{ org }}</option>
            </select>
          </FormGroup>
        </div>
      </div>

      <div class="mb-5" v-if="form.app_type !== 'wordpress' && selectedAccountId">
        <FormGroup label="GitHub Repository">
          <SearchSelect v-model="form.repository" :options="repoOptions" placeholder="Select a repository" @update:model-value="onRepoSelect" />
        </FormGroup>
      </div>

      <div class="mb-5" v-if="form.app_type !== 'wordpress' && selectedAccountId && form.repository">
        <FormGroup label="Branch">
          <SearchSelect v-model="form.branch" :options="branchOptions" :disabled="branchLoading" :placeholder="branchLoading ? 'Loading branches...' : 'Select a branch'" />
        </FormGroup>
      </div>

      <div class="mb-5">
        <button type="button" @click="advancedOpen = !advancedOpen"
          class="flex items-center gap-2 text-sm font-medium text-gray-500 dark:text-gray-400 hover:text-gray-700 dark:hover:text-gray-200 transition-colors">
          <svg class="w-4 h-4 transition-transform" :class="advancedOpen ? 'rotate-90' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7" /></svg>
          Advanced
        </button>
      </div>

      <div v-if="advancedOpen">
        <div v-if="form.app_type !== 'wordpress' && form.app_type !== 'laravel-go'" class="mb-5">
          <ToggleSwitch :model-value="zddEnabled" label="Zero-downtime deployment"
            description="Deploy code without downtime by swapping release symlinks through the /current directory."
            @update:model-value="setZddEnabled" />
          <p v-if="form.app_type === 'laravel' && zddEnabled" class="ml-14 mt-1 text-xs text-amber-600 dark:text-amber-400">Laravel Octane is unavailable while zero-downtime deployment is enabled.</p>
        </div>

        <div class="mb-6" v-if="form.app_type !== 'node' && form.app_type !== 'python' && !['laravel-go', 'laravel-rust'].includes(form.app_type)">
          <FormGroup label="Web Directory">
            <input v-model="form.web_root" type="text" class="w-full border border-gray-200 dark:border-gray-600 dark:bg-gray-800 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow" placeholder="/public">
          </FormGroup>
        </div>
      </div>
    </form>

    <BaseModal v-model="showAddDbModal" title="New Database" :loading="creatingDb" confirm-text="Create" max-width="max-w-md" @submit="createDatabase">
      <div class="space-y-4">
        <FormGroup label="Database Name">
          <input v-model="newDb.name" type="text" required class="w-full border border-gray-200 dark:border-gray-600 dark:bg-gray-800 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow" placeholder="my_database">
        </FormGroup>
        <div>
          <label class="block text-gray-700 dark:text-gray-300 text-sm font-bold mb-2">Username</label>
          <p class="text-xs text-gray-500 dark:text-gray-400 mb-1">Create a dedicated user for this application database.</p>
          <input v-model="newDb.user" type="text" required autocomplete="username" class="w-full border border-gray-200 dark:border-gray-600 dark:bg-gray-800 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow" placeholder="app_database_user">
        </div>
        <div>
          <label class="block text-gray-700 dark:text-gray-300 text-sm font-bold mb-2">Password</label>
          <div class="relative">
            <input v-model="newDb.password" :type="showNewDbPass ? 'text' : 'password'" required autocomplete="new-password" class="w-full border border-gray-200 dark:border-gray-600 dark:bg-gray-800 rounded-lg pl-3 pr-16 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 transition-shadow font-mono" placeholder="Click Generate or enter one">
            <div class="absolute inset-y-0 right-0 flex items-center gap-1 pr-2">
              <button type="button" @click="newDb.password = generatePassword(); showNewDbPass = true" class="px-1.5 py-0.5 text-xs text-blue-600 dark:text-blue-400 hover:text-blue-800 dark:hover:text-blue-300 font-semibold">Generate</button>
              <button type="button" @click="showNewDbPass = !showNewDbPass" class="text-gray-400 dark:text-gray-500 hover:text-gray-600 dark:hover:text-gray-400">
                <span v-if="!showNewDbPass" class="text-base leading-none">&#128065;</span>
                <span v-else class="text-base leading-none">&#128064;</span>
              </button>
            </div>
          </div>
        </div>
      </div>
    </BaseModal>

    <DomainConfigurationModal
      v-model="showDomainConfiguration"
      :domain="form.domain"
      :behavior="form.www_redirect"
      title="Configure domain"
      confirm-text="Save"
      @save="saveDomainConfiguration"
    />
  </BaseModal>
</template>

<script setup lang="ts">
import { apiErrorMessage } from '../utils/apiError';

import { ref, onMounted, onUnmounted, onDeactivated, computed, watch } from 'vue';
import { RouterLink, useRouter, type NavigationFailure } from 'vue-router';
import { apiClient } from '../api/client';
import { useToast } from '../composables/useToast';
import BaseModal from './BaseModal.vue';
import AppButton from './AppButton.vue';
import ErrorAlert from './ErrorAlert.vue';
import FormGroup from './FormGroup.vue';
import SearchSelect from './SearchSelect.vue';
import ToggleSwitch from './ToggleSwitch.vue';
import AppTypeIcon from './AppTypeIcon.vue';
import DomainConfigurationModal from './DomainConfigurationModal.vue';
import { classifyWWWDomain, wwwRedirectSummary } from '../types/domain';
import type { GoRuntimeStatus } from '../types/goRuntime';
import { useConfirm } from '../composables/useConfirm';
import { useRustCompiler } from '../composables/useRustCompiler';
import type { WWWRedirectBehavior } from '../types/domain';

const { addToast } = useToast();
const router = useRouter();

const visible = defineModel<boolean>({ required: true });
const emit = defineEmits<{
  'submit-create': [payload: any];
}>();

async function openPHPRuntime(event:MouseEvent,navigate:(event?:MouseEvent)=>Promise<void|NavigationFailure>){
 if(loading.value){event.preventDefault();return;}
 const failure=await navigate(event);
 if(!failure && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey && router.currentRoute.value.path==='/runtime/php')visible.value=false;
}

const formRef = ref<HTMLFormElement | null>(null);

const initialSiteForm = () => ({
  domain: '',
  www_redirect: 'none' as WWWRedirectBehavior,
  php_version: '8.4',
  web_root: '/public',
  repository: '',
  branch: 'main',
  deployment_strategy: 'zero-downtime',
  app_type: 'laravel',
  app_port: null as number | null,
  node_preset: 'next',
  node_mode: 'server',
  python_preset: 'django',
  python_entrypoint: 'config.wsgi:application',
  app_directory: '.',
  package_manager: 'npm',
  build_command: 'npm run build',
  start_command: '',
  static_output_dir: 'out',
  db_engine: '',
  install_composer: true
});

const form = ref(initialSiteForm());

const appTypes = [
  {
    value: 'laravel',
    label: 'Laravel',
    description: 'Choose the language your Laravel application uses.',
  },
  {
    value: 'php',
    label: 'PHP',
    description: 'Custom PHP site served through PHP-FPM.',
  },
  {
    value: 'html',
    label: 'HTML',
    description: 'Static files served directly by Nginx.',
  },
  {
    value: 'node',
    label: 'Node.js',
    description: 'Server-rendered app or static JavaScript build.',
  },
  {
    value: 'python',
    label: 'Python',
    description: 'Django, Flask, FastAPI, or a custom Python web service.',
  },
  {
    value: 'wordpress',
    label: 'WordPress',
    description: 'Managed WordPress site with WP-CLI and MySQL.',
  },
];

const pythonPresets = [
  { value: 'django', label: 'Django', border: 'border-b border-r sm:border-b-0' },
  { value: 'flask', label: 'Flask', border: 'border-b sm:border-b-0 sm:border-r' },
  { value: 'fastapi', label: 'FastAPI', border: 'border-r' },
  { value: 'generic', label: 'Generic', border: '' },
];

const applicationFamily = computed({
  get: () => ['laravel-go', 'laravel-rust'].includes(form.value.app_type) ? 'laravel' : form.value.app_type,
  set: (type: string) => { form.value.app_type = type; },
});
const selectedAppType = computed(() => appTypes.find(type => type.value === applicationFamily.value) || appTypes[0]);
const nodeRuntimeHref = computed(() => router.resolve('/runtime/node').href);
const pythonRuntimeHref = computed(() => router.resolve('/runtime/python').href);

const connectDb = ref(false);
const showDomainConfiguration = ref(false);
const domainRedirectCustomized = ref(false);
const classifyingSiteDomain = ref(false);
const siteDomainIsSubdomain = ref(false);
let domainClassificationRequest = 0;
const advancedOpen = ref(false);
const showAddDbModal = ref(false);
const selectedDb = ref('');
const creatingDb = ref(false);
const showNewDbPass = ref(false);
const showSelectedDbPass = ref(false);

const newDb = ref({ name: '', user: '', password: '' });
const selectedDbCredentials = ref({ database: '', user: '', password: '' });

const error = ref('');
const loading = ref(false);
const phpVersions = ref<string[]>(['8.4']);
const preferredPHPVersion = ref('8.4');
const repos = ref<any[]>([]);
const branches = ref<any[]>([]);
const branchLoading = ref(false);
const availableDbs = ref<any[]>([]);
const databaseOptionsLoading = ref(false);
const databaseOptionsError = ref('');
const dbEngines = ref<string[]>([]);
const gitAccounts = ref<any[]>([]);
const refreshingGitAccounts = ref(false);
const refreshGitAccounts = async () => {
  if (refreshingGitAccounts.value) return;
  refreshingGitAccounts.value = true;
  const accountId = selectedAccountId.value;
  try {
    const accounts = await apiClient.getGithubAccounts(true) || [];
    if (!visible.value || selectedAccountId.value !== accountId) return;
    gitAccounts.value = accounts;
    if (accountId && !accounts.some((account: any) => account.id === accountId)) {
      selectedAccountId.value = null;
      await onAccountChange();
    } else if (accountId) {
      const repository = form.value.repository;
      const [nextRepos, nextBranches] = await Promise.all([
        apiClient.getGithubRepos(accountId, true),
        repository ? apiClient.getGithubBranches(repository, accountId, true) : Promise.resolve([]),
      ]);
      if (!visible.value || selectedAccountId.value !== accountId) return;
      repos.value = nextRepos || [];
      if (form.value.repository === repository) branches.value = nextBranches || [];
    }
    addToast('Source control accounts refreshed', 'success');
  } catch (error: any) {
    addToast(apiErrorMessage(error, 'Failed to refresh source control accounts'), 'error');
  } finally {
    refreshingGitAccounts.value = false;
  }
};
const selectedAccountId = ref<number | null>(null);
const selectedOrg = ref<string>('');
const zddEnabled = ref(true);
const nodeRuntime = ref<{ toolchain_ready: boolean; missing?: string[] } | null>(null);
const nodeRuntimeLoading = ref(false);
const nodeRuntimeError = ref('');
let nodeRuntimeRequest = 0;
let nodeRuntimeRefreshQueued = false;
const pythonRuntime = ref<{ toolchain_ready: boolean; missing?: string[] } | null>(null);
const pythonRuntimeLoading = ref(false);
const pythonRuntimeError = ref('');
let pythonRuntimeRequest = 0;
let pythonRuntimeRefreshQueued = false;

const goRuntime = ref<GoRuntimeStatus | null>(null);
const goVersion = ref('');
const rustVersion = ref('');
let goVersionChosen = false;
let rustVersionChosen = false;
const goRuntimeLoading = ref(false);
const goRuntimeError = ref('');
let goRuntimeRequest = 0;
const compilerChoiceKey = (version: { source: string; version: string }) => `${version.source}:${version.version}`;
const goVersions = computed(() => goRuntime.value?.compilers?.filter(version => version.ready) || []);
const goReady = computed(() => goRuntime.value?.create_enabled === true && goVersions.value.length > 0);
const { status: rustStatus, error: rustError, refresh: loadRustStatus } = useRustCompiler();
const rustRuntimeLoading = ref(false);
const rustStatusFresh = ref(false);
let rustRuntimeRequest = 0;
const { confirm: confirmRust } = useConfirm();
const rustVersions = computed(() => rustStatus.value?.installed.filter(version => version.ready) || []);
const rustReady = computed(() => rustStatusFresh.value && rustStatus.value?.ready === true && rustVersions.value.length > 0);
const selectedCompilerVersion = computed({
  get: () => form.value.app_type === 'laravel-rust' ? rustVersion.value : goVersion.value,
  set: (version: string) => {
    if (form.value.app_type === 'laravel-rust') { rustVersionChosen = true; rustVersion.value = version; }
    else { goVersionChosen = true; goVersion.value = version; }
  },
});
const compilerVersions = computed(() => form.value.app_type === 'laravel-rust'
  ? rustVersions.value.map(version => ({ value: version.version, label: `Rust ${version.version}`, default: version.default }))
  : goVersions.value.map(version => ({ value: compilerChoiceKey(version), label: `Go ${version.version.replace(/^go/, '')}${version.source === 'managed' ? '' : ' (server default)'}`, default: version.default && version.source === 'managed' })));
watch(goVersions, () => {
  if (!goVersionChosen || !goVersions.value.some(version => compilerChoiceKey(version) === goVersion.value)) {
    goVersionChosen = false;
    const current = goVersions.value.find(version => version.default);
    goVersion.value = current ? compilerChoiceKey(current) : '';
  }
});
watch([rustVersions, () => rustStatus.value?.default_version], () => {
  if (!rustVersionChosen || !rustVersions.value.some(version => version.version === rustVersion.value)) {
    rustVersionChosen = false;
    rustVersion.value = rustVersions.value.find(version => version.default)?.version || '';
  }
}, { immediate: true });
let rustWarningPending = false;
let rustWarningAccepted = false;

async function refreshRust(force = true) {
  const request = ++rustRuntimeRequest;
  rustStatusFresh.value = false;
  rustRuntimeLoading.value = true;
  try {
    const accepted = await loadRustStatus(force);
    if (request === rustRuntimeRequest && visible.value) rustStatusFresh.value = accepted && !rustError.value && !!rustStatus.value;
  } finally {
    if (request === rustRuntimeRequest) rustRuntimeLoading.value = false;
  }
}

async function chooseLaravelLanguage(language: string, event: Event) {
  if (language === 'laravel-rust' && rustStatus.value?.cpus === 1 && !rustWarningAccepted) {
    const input = event.target as HTMLInputElement;
    input.checked = false;
    const previous = input.closest('[role="radiogroup"]')?.querySelector<HTMLInputElement>(`input[value="${form.value.app_type}"]`);
    if (previous) previous.checked = true;
    if (rustWarningPending) return;
    rustWarningPending = true;
    try {
      rustWarningAccepted = await confirmRust({
        title: 'Rust builds on one CPU',
        message: 'Your first Rust build may take a while on this server. Later builds are usually faster.',
        confirmText: 'Continue with Rust',
        cancelText: 'Choose another language',
      });
    } finally { rustWarningPending = false; }
    if (!rustWarningAccepted || !visible.value || applicationFamily.value !== 'laravel') {
      previous?.focus();
      return;
    }
    input.checked = true;
  }
  form.value.app_type = language;
}

const rustCreationBlocked = computed(() => form.value.app_type === 'laravel-rust' &&
  (!rustReady.value || !rustVersions.value.some(version => version.version === rustVersion.value) || !form.value.repository ||
    !selectedAccountId.value || !form.value.app_port));
const laravelLanguages = computed(() => [
  { label: 'PHP', value: 'laravel', disabled: false, hint: '' },
  { label: 'Rust', value: 'laravel-rust', disabled: !rustReady.value, hint: rustReady.value ? '' : 'Check Rust setup' },
  { label: 'Go', value: 'laravel-go', disabled: !goReady.value, hint: goReady.value ? '' : 'Check Go setup' },
]);

async function refreshGoRuntime() {
  const request = ++goRuntimeRequest;
  goRuntimeLoading.value = true;
  goRuntimeError.value = '';
  try {
    const result = await apiClient.get('/api/v1/server/go/info?versions=1', { useCache: false, bypassCache: true });
    if (request === goRuntimeRequest) goRuntime.value = result;
  } catch {
    if (request === goRuntimeRequest) {
      goRuntime.value = null;
      goRuntimeError.value = 'Couldn’t check Go setup. Try again.';
    }
  } finally {
    if (request === goRuntimeRequest) goRuntimeLoading.value = false;
  }
}

const goCreationBlocked = computed(() => form.value.app_type === 'laravel-go' &&
  (!goReady.value || goRuntimeLoading.value || !goVersions.value.some(version => compilerChoiceKey(version) === goVersion.value) || !form.value.repository || !selectedAccountId.value || !form.value.app_port));

const nodeCreationBlocked = computed(() => {
  return form.value.app_type === 'node' && (nodeRuntimeLoading.value || !nodeRuntime.value?.toolchain_ready);
});

const pythonCreationBlocked = computed(() => {
  return form.value.app_type === 'python' && (pythonRuntimeLoading.value || !pythonRuntime.value?.toolchain_ready);
});

const databaseSelectionIncomplete = computed(() => {
  if (!supportsDatabase.value || !connectDb.value) return false;
  return databaseOptionsLoading.value
    || !selectedDb.value
    || !selectedDbCredentials.value.user.trim()
    || !selectedDbCredentials.value.password;
});

// Read once per opening so a suggestion is ready when an app type is selected.
// Keep manual choices and compare locally without fetching on each keystroke.
const requiresApplicationPort = computed(() => form.value.app_type === 'python' || ['laravel-go', 'laravel-rust'].includes(form.value.app_type) ||
  (form.value.app_type === 'node' && form.value.node_mode === 'server'));
const preferredApplicationPort = computed(() => form.value.app_type === 'python' ? 8000 :
  ['laravel-go', 'laravel-rust'].includes(form.value.app_type) ? 8080 : 3000);
let applicationPortChosen = false;
const applicationPort = computed({
  get: () => form.value.app_port,
  set: (value) => {
    applicationPortChosen = true;
    form.value.app_port = value;
  },
});
const assignedApplicationPorts = ref<Set<number> | null>(null);
const portSitesError = ref('');
let portSitesRequest = 0;
const applicationPortHint = computed(() => assignedApplicationPorts.value === null && !portSitesError.value
  ? 'Checking for an available port…' : 'App listening port.');
watch([visible, requiresApplicationPort, preferredApplicationPort, assignedApplicationPorts], ([open, required, preferred, assignedPorts]) => {
  if (!open || !required || applicationPortChosen || assignedPorts === null) return;
  for (let port = preferred; port <= 65535; port++) {
    if (!assignedPorts.has(port)) {
      form.value.app_port = port;
      return;
    }
  }
  for (let port = 1024; port < preferred; port++) {
    if (!assignedPorts.has(port)) {
      form.value.app_port = port;
      return;
    }
  }
  form.value.app_port = null;
}, { immediate: true });
const validApplicationPort = computed(() => typeof form.value.app_port === 'number' &&
  Number.isInteger(form.value.app_port) && form.value.app_port >= 1 && form.value.app_port <= 65535);
const applicationPortError = computed(() => {
  if (!requiresApplicationPort.value) return '';
  if (portSitesError.value) return portSitesError.value;
  const assignedPorts = assignedApplicationPorts.value;
  if (!applicationPortChosen && form.value.app_port === null) {
    return assignedPorts === null ? '' : 'No unassigned port was found. Free a port on another site, then reopen this form.';
  }
  if (!validApplicationPort.value) return 'Enter a port between 1 and 65535.';
  return assignedPorts?.has(form.value.app_port as number)
    ? 'This port is already in use by another site.' : '';
});
const applicationPortBlocked = computed(() => requiresApplicationPort.value &&
  (assignedApplicationPorts.value === null || !!applicationPortError.value));
watch(visible, async (open) => {
  const request = ++portSitesRequest;
  assignedApplicationPorts.value = null;
  portSitesError.value = '';
  if (!open) return;
  try {
    const sites = await apiClient.getSites(true);
    if (request !== portSitesRequest || !visible.value) return;
    if (!Array.isArray(sites)) throw new Error('Invalid site list');
    assignedApplicationPorts.value = new Set(sites.map(site => Number(site.app_port))
      .filter(port => Number.isInteger(port) && port >= 1 && port <= 65535));
  } catch {
    if (request === portSitesRequest && visible.value) portSitesError.value = 'Couldn’t check this port. Reopen this form to try again.';
  }
}, { immediate: true });

const siteCreationBlocked = computed(() => nodeCreationBlocked.value || pythonCreationBlocked.value || goCreationBlocked.value || rustCreationBlocked.value || applicationPortBlocked.value || databaseSelectionIncomplete.value || classifyingSiteDomain.value);
const normalizedSiteDomain = computed(() => form.value.domain.trim().toLowerCase());
const effectiveWWWRedirect = computed<WWWRedirectBehavior>(() =>
  normalizedSiteDomain.value.startsWith('www.') || siteDomainIsSubdomain.value
    ? 'none'
    : domainRedirectCustomized.value
      ? form.value.www_redirect
      : form.value.www_redirect,
);
const domainRedirectSummary = computed(() => wwwRedirectSummary(effectiveWWWRedirect.value));

const saveDomainConfiguration = (behavior: WWWRedirectBehavior) => {
  form.value.www_redirect = behavior;
  domainRedirectCustomized.value = true;
  showDomainConfiguration.value = false;
};

const refreshNodeRuntime = async () => {
  if (!visible.value || form.value.app_type !== 'node') return;
  if (nodeRuntimeLoading.value) {
    nodeRuntimeRefreshQueued = true;
    return;
  }
  const requestID = ++nodeRuntimeRequest;
  nodeRuntimeLoading.value = true;
  nodeRuntimeError.value = '';
  apiClient.invalidate('/api/v1/server/node/info');
  try {
    const runtime = await apiClient.get('/api/v1/server/node/info', { bypassCache: true, useCache: false });
    if (requestID === nodeRuntimeRequest) nodeRuntime.value = runtime;
  } catch (e: any) {
    if (requestID === nodeRuntimeRequest) {
      nodeRuntime.value = null;
      nodeRuntimeError.value = apiErrorMessage(e, 'Couldn’t check Node.js setup. Try again.');
    }
  } finally {
    if (requestID === nodeRuntimeRequest) {
      nodeRuntimeLoading.value = false;
      if (nodeRuntimeRefreshQueued) {
        nodeRuntimeRefreshQueued = false;
        void refreshNodeRuntime();
      }
    }
  }
};

const refreshPythonRuntime = async () => {
  if (!visible.value || form.value.app_type !== 'python') return;
  if (pythonRuntimeLoading.value) {
    pythonRuntimeRefreshQueued = true;
    return;
  }
  const requestID = ++pythonRuntimeRequest;
  pythonRuntimeLoading.value = true;
  pythonRuntimeError.value = '';
  apiClient.invalidate('/api/v1/server/python/info');
  try {
    const runtime = await apiClient.get('/api/v1/server/python/info', { bypassCache: true, useCache: false });
    if (requestID === pythonRuntimeRequest) pythonRuntime.value = runtime;
  } catch (e: any) {
    if (requestID === pythonRuntimeRequest) {
      pythonRuntime.value = null;
      pythonRuntimeError.value = apiErrorMessage(e, 'Couldn’t check Python setup. Try again.');
    }
  } finally {
    if (requestID === pythonRuntimeRequest) {
      pythonRuntimeLoading.value = false;
      if (pythonRuntimeRefreshQueued) {
        pythonRuntimeRefreshQueued = false;
        void refreshPythonRuntime();
      }
    }
  }
};

const refreshRuntimeOnReturn = () => {
  if (document.visibilityState !== 'visible') return;
  if (form.value.app_type === 'node') void refreshNodeRuntime();
  if (form.value.app_type === 'python') void refreshPythonRuntime();
};

const onZddToggle = () => {
  form.value.deployment_strategy = zddEnabled.value ? 'zero-downtime' : 'standard';
};

const setZddEnabled = (enabled: boolean) => {
  zddEnabled.value = enabled;
  onZddToggle();
};

const defaultBuildCommand = (pm: string) => {
  if (pm === 'pnpm') return 'pnpm build';
  if (pm === 'yarn') return 'yarn build';
  if (pm === 'bun') return 'bun run build';
  if (pm === 'none') return '';
  return 'npm run build';
};

const defaultStaticOutputDir = (preset: string) => {
  if (preset === 'nuxt') return '.output/public';
  if (preset === 'generic') return 'dist';
  return 'out';
};

const applyNodeDefaults = () => {
  form.value.build_command = defaultBuildCommand(form.value.package_manager);
  form.value.static_output_dir = defaultStaticOutputDir(form.value.node_preset);
};

const pythonEntrypoints: Record<string, string> = {
  django: 'config.wsgi:application',
  flask: 'app:app',
  fastapi: 'main:app',
  generic: '',
};

const pythonEntrypointPlaceholder = computed(() => pythonEntrypoints[form.value.python_preset] || 'module:application');

const applyPythonDefaults = () => {
  form.value.python_entrypoint = pythonEntrypoints[form.value.python_preset] || '';
  form.value.build_command = form.value.python_preset === 'django'
    ? 'if [ -f manage.py ]; then .venv/bin/python manage.py collectstatic --noinput; fi'
    : '';
  form.value.start_command = '';
};

const onAccountChange = async () => {
  form.value.repository = '';
  form.value.branch = 'main';
  selectedOrg.value = '';
  repos.value = [];
  branches.value = [];
  
  if (selectedAccountId.value) {
    try {
      repos.value = await apiClient.getGithubRepos(selectedAccountId.value) || [];
    } catch (e: any) {
      addToast(apiErrorMessage(e, 'Failed to fetch repositories for this account'), 'error');
    }
  }
};

const onOrgChange = () => {
  form.value.repository = '';
  form.value.branch = 'main';
  branches.value = [];
};

const uniqueOrgs = computed(() => {
  const orgs = new Set<string>();
  for (const r of repos.value) {
    if (r.full_name && r.full_name.includes('/')) {
      const org = r.full_name.split('/')[0];
      orgs.add(org);
    }
  }
  return Array.from(orgs).sort();
});

const repoOptions = computed(() => {
  const opts: { label: string; value: string }[] = [
    { label: '-- Select a repository --', value: '' }
  ];
  const filteredRepos = selectedOrg.value
    ? repos.value.filter(r => r.full_name && r.full_name.startsWith(selectedOrg.value + '/'))
    : repos.value;
  for (const r of filteredRepos) {
    opts.push({ label: r.full_name, value: r.full_name });
  }
  return opts;
});

const branchOptions = computed(() => {
  return branches.value.map((b: any) => ({ label: b.name, value: b.name }));
});

const filteredDbs = computed(() => {
  return availableDbs.value.filter((db: any) => {
    const engine = db.engine || 'mysql';
    const matchesEngine = !form.value.db_engine || engine === form.value.db_engine;
    return matchesEngine;
  });
});

const selectableDbs = computed(() => filteredDbs.value.filter((db: any) => !Number(db.site_id || 0)));

const selectableDbEngines = computed(() => {
  if (form.value.app_type === 'wordpress') return dbEngines.value.filter(engine => engine === 'mysql');
  return dbEngines.value;
});

const supportsDatabase = computed(() => ['laravel', 'laravel-go', 'laravel-rust', 'php', 'wordpress', 'python'].includes(form.value.app_type));

watch(() => form.value.app_type, (newType, oldType) => {
  if (oldType === 'laravel-go' || newType === 'laravel-go') {
    selectedDb.value = '';
    selectedDbCredentials.value = { database: '', user: '', password: '' };
    clearDatabaseSecrets();
    form.value.repository = '';
    form.value.branch = 'main';
    branches.value = [];
  }
  if (newType === 'laravel-rust') {
    setZddEnabled(false);
    connectDb.value = false;
    selectedDb.value = '';
    selectedDbCredentials.value = { database: '', user: '', password: '' };
    clearDatabaseSecrets();
    form.value.db_engine = dbEngines.value[0] || '';
  } else if (newType === 'laravel-go') {
    setZddEnabled(false);
    connectDb.value = false;
    form.value.db_engine = dbEngines.value[0] || '';
  } else if (oldType === 'laravel-go' || oldType === 'laravel-rust') {
    setZddEnabled(true);
    connectDb.value = false;
    form.value.db_engine = dbEngines.value[0] || '';
    form.value.php_version = preferredPHPVersion.value;
  }
  if (newType === 'wordpress') {
    setZddEnabled(false);
    connectDb.value = true;
    form.value.web_root = '/public';
    form.value.repository = '';
    form.value.branch = '';
    if (dbEngines.value.includes('mysql')) form.value.db_engine = 'mysql';
  } else if (oldType === 'wordpress') {
    setZddEnabled(true);
    form.value.branch = 'main';
  } else {
    onZddToggle();
  }
  if (newType === 'laravel' || newType === 'laravel-go' || newType === 'laravel-rust' || newType === 'wordpress') {
    form.value.web_root = '/public';
  } else if (newType === 'node') {
    form.value.web_root = '/';
    form.value.package_manager = 'npm';
    applyNodeDefaults();
    void refreshNodeRuntime();
  } else if (newType === 'python') {
    form.value.web_root = '/';
    form.value.package_manager = 'pip';
    form.value.app_directory = '.';
    applyPythonDefaults();
    void refreshPythonRuntime();
  } else {
    form.value.web_root = '/';
  }

  if (!['laravel', 'laravel-go', 'laravel-rust', 'php', 'wordpress', 'python'].includes(newType)) {
    connectDb.value = false;
    selectedDb.value = '';
    selectedDbCredentials.value = { database: '', user: '', password: '' };
    showSelectedDbPass.value = false;
  }
});

watch(() => [form.value.node_preset, form.value.package_manager], () => {
  if (form.value.app_type === 'node') {
    applyNodeDefaults();
  }
});

watch(() => form.value.python_preset, () => {
  if (form.value.app_type === 'python') applyPythonDefaults();
});

watch(() => form.value.db_engine, () => {
  selectedDb.value = '';
  selectedDbCredentials.value = { database: '', user: '', password: '' };
  showSelectedDbPass.value = false;
});

watch(selectedDb, (databaseKey) => {
  showSelectedDbPass.value = false;
  if (!databaseKey) {
    selectedDbCredentials.value = { database: '', user: '', password: '' };
    return;
  }
  if (selectedDbCredentials.value.database === databaseKey) return;

  const database = availableDbs.value.find((item: any) => `${item.engine || 'mysql'}:${item.name}` === databaseKey);
  const recordedUser = String(database?.username || '').trim();
  selectedDbCredentials.value = {
    database: databaseKey,
    user: recordedUser && recordedUser !== 'fluxo' ? recordedUser : '',
    password: '',
  };
});

watch(() => selectedDbCredentials.value.user, (user) => {
  if (!user) selectedDbCredentials.value.password = '';
});

const clearDatabaseSecrets = () => {
  selectedDbCredentials.value.password = '';
  newDb.value.password = '';
  showSelectedDbPass.value = false;
  showNewDbPass.value = false;
};

const resetSiteCreationForm = () => {
  applicationPortChosen = false;
  domainClassificationRequest++;
  nodeRuntimeRequest++;
  nodeRuntimeRefreshQueued = false;
  pythonRuntimeRequest++;
  pythonRuntimeRefreshQueued = false;
  goRuntimeRequest++;
  goRuntimeLoading.value = false;
  goRuntime.value = null;
  rustRuntimeRequest++;
  rustStatusFresh.value = false;
  rustRuntimeLoading.value = false;
  goVersionChosen = false;
  rustVersionChosen = false;
  goVersion.value = '';
  rustVersion.value = '';
  goRuntimeError.value = '';
  form.value = {
    ...initialSiteForm(),
    php_version: preferredPHPVersion.value,
    db_engine: dbEngines.value[0] || '',
  };
  domainRedirectCustomized.value = false;
  classifyingSiteDomain.value = false;
  siteDomainIsSubdomain.value = false;
  connectDb.value = false;
  zddEnabled.value = true;
  advancedOpen.value = false;
  showAddDbModal.value = false;
  showDomainConfiguration.value = false;
  selectedDb.value = '';
  selectedDbCredentials.value = { database: '', user: '', password: '' };
  newDb.value = { name: '', user: '', password: '' };
  showSelectedDbPass.value = false;
  showNewDbPass.value = false;
  selectedAccountId.value = gitAccounts.value[0]?.id || null;
  selectedOrg.value = '';
  repos.value = [];
  branches.value = [];
  branchLoading.value = false;
  databaseOptionsError.value = '';
  nodeRuntimeLoading.value = false;
  nodeRuntimeError.value = '';
  pythonRuntimeLoading.value = false;
  pythonRuntimeError.value = '';
  error.value = '';
  loading.value = false;
};

watch(connectDb, (enabled) => {
  if (!enabled) clearDatabaseSecrets();
  else if (visible.value) void refreshAvailableDatabases();
});

watch(() => form.value.domain, async domain => {
  const requestID = ++domainClassificationRequest;
  if (!domain.trim()) {
    siteDomainIsSubdomain.value = false;
    classifyingSiteDomain.value = false;
    domainRedirectCustomized.value = false;
    form.value.www_redirect = 'none';
    return;
  }

  classifyingSiteDomain.value = true;
  try {
    const classification = await classifyWWWDomain(domain);
    if (requestID !== domainClassificationRequest) return;
    siteDomainIsSubdomain.value = classification.isSubdomain;
    if (classification.isSubdomain) {
      form.value.www_redirect = 'none';
      domainRedirectCustomized.value = false;
      showDomainConfiguration.value = false;
    } else if (!domainRedirectCustomized.value) {
      form.value.www_redirect = classification.defaultRedirect;
    }
  } catch {
    if (requestID !== domainClassificationRequest) return;
    siteDomainIsSubdomain.value = false;
    form.value.www_redirect = 'none';
  } finally {
    if (requestID === domainClassificationRequest) classifyingSiteDomain.value = false;
  }
});

watch(showAddDbModal, (open) => {
  if (!open) {
    newDb.value.password = '';
    showNewDbPass.value = false;
  }
});

const fetchBranches = async (repo: string) => {
  if (!repo) {
    branches.value = [];
    return;
  }
  branchLoading.value = true;
  try {
    branches.value = await apiClient.getGithubBranches(repo, selectedAccountId.value || undefined) || [];
    if (branches.value.length > 0) {
      const hasMain = branches.value.some((b: any) => b.name === 'main');
      const hasMaster = branches.value.some((b: any) => b.name === 'master');
      if (hasMain) form.value.branch = 'main';
      else if (hasMaster) form.value.branch = 'master';
      else form.value.branch = branches.value[0].name;
    }
  } catch {
    branches.value = [];
  } finally {
    branchLoading.value = false;
  }
};

const onRepoSelect = () => {
  fetchBranches(form.value.repository);
};

const refreshAvailableDatabases = async () => {
  databaseOptionsLoading.value = true;
  databaseOptionsError.value = '';
  try {
    availableDbs.value = await apiClient.getDatabases(true) || [];
    if (selectedDb.value && !selectableDbs.value.some((db: any) => `${db.engine || 'mysql'}:${db.name}` === selectedDb.value)) {
      selectedDb.value = '';
    }
  } catch (e: any) {
    availableDbs.value = [];
    selectedDb.value = '';
    databaseOptionsError.value = apiErrorMessage(e, 'Failed to load available databases.');
  } finally {
    databaseOptionsLoading.value = false;
  }
};

watch(visible, (isOpen) => {
  if (isOpen) {
    rustVersionChosen = false;
    rustVersion.value = rustVersions.value.find(version => version.default)?.version || '';
    void refreshGoRuntime();
    void refreshRust(true);
    void refreshAvailableDatabases();
    if (selectedAccountId.value) void onAccountChange();
    if (form.value.app_type === 'node') void refreshNodeRuntime();
    if (form.value.app_type === 'python') void refreshPythonRuntime();
  } else {
    rustWarningAccepted = false;
    resetSiteCreationForm();
  }
}, { immediate: true });

const fetchVersionsAndRepos = async () => {
  try {
    const versions = await apiClient.getPhpVersions();
    if (versions && versions.length > 0) {
      phpVersions.value = versions;
      try {
        const settings = await apiClient.getSettings();
        if (settings.default_php && versions.includes(settings.default_php)) {
          preferredPHPVersion.value = settings.default_php;
        } else {
          const sorted = [...versions].sort();
          preferredPHPVersion.value = sorted[sorted.length - 1];
        }
      } catch {
        const sorted = [...versions].sort();
        preferredPHPVersion.value = sorted[sorted.length - 1];
      }
      form.value.php_version = preferredPHPVersion.value;
    }
  } catch (e) { console.error(e); }

  try {
    gitAccounts.value = await apiClient.getGithubAccounts() || [];
    if (gitAccounts.value.length > 0) {
      selectedAccountId.value = gitAccounts.value[0].id;
      await onAccountChange();
    }
  } catch(e) { console.error(e); }

  try {
    const engines = await apiClient.getDatabaseEngines();
    dbEngines.value = (engines || []).filter((e: string) => e === 'mysql' || e === 'postgres');
    if (dbEngines.value.length > 0) {
      form.value.db_engine = form.value.app_type === 'wordpress' && dbEngines.value.includes('mysql') ? 'mysql' : dbEngines.value[0];
    }
  } catch(e) { console.error(e); }

};

const generatePassword = () => {
  const chars = 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789!@#$%^&*';
  let pwd = '';
  const limit = 256 - (256 % chars.length);
  while (pwd.length < 20) {
    const bytes = new Uint8Array(32);
    crypto.getRandomValues(bytes);
    for (const byte of bytes) {
      if (byte < limit) pwd += chars[byte % chars.length];
      if (pwd.length === 20) break;
    }
  }
  return pwd;
};

const createDatabase = async () => {
  const user = newDb.value.user.trim();
  if (!newDb.value.name || !user || !newDb.value.password) {
    addToast('Database name, username, and password are required', 'error');
    return;
  }
  if (['fluxo', 'root', 'postgres'].includes(user.toLowerCase())) {
    addToast('Choose a dedicated database username', 'error');
    return;
  }
  creatingDb.value = true;
  try {
    const pass = newDb.value.password;
    const created = await apiClient.createDatabase({
      name: newDb.value.name,
      engine: form.value.db_engine,
      username: user,
      password: pass,
    });

    addToast('Database created successfully', 'success');
    availableDbs.value = await apiClient.getDatabases(true) || [];
    const databaseKey = form.value.db_engine + ':' + newDb.value.name;
    selectedDbCredentials.value = {
      database: databaseKey,
      user,
      password: created?.password || pass,
    };
    selectedDb.value = databaseKey;
    showAddDbModal.value = false;
    newDb.value = { name: '', user: '', password: '' };
  } catch (e: any) {
    addToast(apiErrorMessage(e, 'Failed to create database'), 'error');
  } finally {
    creatingDb.value = false;
  }
};
const submit = () => {
  error.value = '';

  if (applicationPortBlocked.value) return;

  if (nodeCreationBlocked.value) {
    error.value = 'Install or repair the Node.js toolchain before creating this site';
    return;
  }
  if (pythonCreationBlocked.value) {
    error.value = 'Install or repair Python application support before creating this site';
    return;
  }
  if (goCreationBlocked.value) {
    error.value = 'Laravel Go needs compatible build tools, a source repository, and an application port.';
    return;
  }
  if (rustCreationBlocked.value) {
    error.value = 'Laravel Rust needs an installed compiler, a source repository, and an application port.';
    return;
  }
  if (zddEnabled.value && !form.value.repository) {
    error.value = 'Zero-downtime deployment requires a repository';
    return;
  }
  if (form.value.app_type === 'node' && form.value.node_mode === 'server' && !form.value.app_port) {
    error.value = 'Node.js server sites require an application port';
    return;
  }
  if (form.value.app_type === 'python' && !form.value.app_port) {
    error.value = 'Python sites require an application port';
    return;
  }
  if (form.value.app_type === 'python' && form.value.python_preset === 'generic' && form.value.repository && !form.value.start_command.trim()) {
    error.value = 'Generic Python repositories require a start command';
    return;
  }
  if (form.value.app_type === 'wordpress' && !selectedDb.value) {
    error.value = 'WordPress requires a MySQL database';
    return;
  }
  if (supportsDatabase.value && connectDb.value && !selectedDb.value) {
    error.value = 'Select or create a database to connect';
    return;
  }
  if (supportsDatabase.value && connectDb.value && (!selectedDbCredentials.value.user.trim() || !selectedDbCredentials.value.password)) {
    error.value = 'A dedicated database username and password are required';
    return;
  }
  if (supportsDatabase.value && connectDb.value && ['fluxo', 'root', 'postgres'].includes(selectedDbCredentials.value.user.trim().toLowerCase())) {
    error.value = 'Choose a dedicated database user instead of a control-plane account';
    return;
  }

  const payload: any = { ...form.value };
  payload.www_redirect = form.value.domain.trim().toLowerCase().startsWith('www.') || siteDomainIsSubdomain.value
    ? 'none'
    : domainRedirectCustomized.value
      ? form.value.www_redirect
      : form.value.www_redirect;
  if (payload.app_type === 'node') {
    if (payload.node_mode === 'static') {
      payload.app_port = 0;
    }
    delete payload.python_preset;
    delete payload.python_entrypoint;
    delete payload.app_directory;
  } else if (payload.app_type === 'python') {
    delete payload.node_preset;
    delete payload.node_mode;
    delete payload.static_output_dir;
    delete payload.php_version;
    delete payload.install_composer;
  } else {
    if (['laravel-go', 'laravel-rust'].includes(payload.app_type)) {
      if (payload.app_type === 'laravel-rust') payload.rust_version = rustVersion.value;
      else {
        const selected = goVersions.value.find(version => compilerChoiceKey(version) === goVersion.value);
        if (selected?.source === 'managed') payload.go_version = selected.version;
      }
      delete payload.php_version;
      delete payload.install_composer;
    } else {
      delete payload.app_port;
    }
    delete payload.node_preset;
    delete payload.node_mode;
    delete payload.package_manager;
    delete payload.build_command;
    delete payload.static_output_dir;
    delete payload.start_command;
    delete payload.python_preset;
    delete payload.python_entrypoint;
    delete payload.app_directory;
  }
  if (selectedAccountId.value && payload.app_type !== 'wordpress') {
    payload.github_account_id = selectedAccountId.value;
  }
  if (supportsDatabase.value && connectDb.value && selectedDb.value) {
    const parts = selectedDb.value.split(':');
    payload.db_engine = parts[0];
    payload.database_name = parts[1];
    const credentials = selectedDbCredentials.value.database === selectedDb.value
      ? selectedDbCredentials.value
      : { user: '', password: '' };
    payload.database_user = credentials.user;
    payload.database_password = credentials.password;
  } else {
    delete payload.db_engine;
    delete payload.database_name;
    delete payload.database_user;
    delete payload.database_password;
  }

  emit('submit-create', payload);
  visible.value = false;
};

onMounted(() => {
  void fetchVersionsAndRepos();
  window.addEventListener('focus', refreshRuntimeOnReturn);
  document.addEventListener('visibilitychange', refreshRuntimeOnReturn);
});

onUnmounted(() => {
  portSitesRequest++;
  window.removeEventListener('focus', refreshRuntimeOnReturn);
  document.removeEventListener('visibilitychange', refreshRuntimeOnReturn);
});

onDeactivated(() => {
  visible.value = false;
  resetSiteCreationForm();
});
</script>
