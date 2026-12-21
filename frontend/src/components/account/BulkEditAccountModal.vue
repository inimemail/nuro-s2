<template>
  <BaseDialog
    :show="show"
    :title="t('admin.accounts.bulkEdit.title')"
    width="wide"
    @close="handleClose"
  >
    <form id="bulk-edit-account-form" class="space-y-5" @submit.prevent="() => handleSubmit()">
      <!-- Info -->
      <div class="rounded-lg bg-blue-50 p-4 dark:bg-blue-900/20">
        <p class="text-sm text-blue-700 dark:text-blue-400">
          <svg class="mr-1.5 inline h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path
              stroke-linecap="round"
              stroke-linejoin="round"
              stroke-width="2"
              d="M13 16h-1v-4h-1m1-4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z"
            />
          </svg>
          {{ t('admin.accounts.bulkEdit.selectionInfo', { count: targetMode === 'filtered' ? targetPreviewCount : accountIds.length }) }}
        </p>
      </div>

      <!-- Mixed platform warning -->
      <div v-if="isMixedPlatform" class="rounded-lg bg-amber-50 p-4 dark:bg-amber-900/20">
        <p class="text-sm text-amber-700 dark:text-amber-400">
          <svg class="mr-1.5 inline h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z" />
          </svg>
          {{ t('admin.accounts.bulkEdit.mixedPlatformWarning', { platforms: targetSelectedPlatforms.join(', ') }) }}
        </p>
      </div>

      <div v-if="targetIncludesShadow" class="rounded-lg bg-amber-50 p-4 dark:bg-amber-900/20">
        <p class="text-sm text-amber-700 dark:text-amber-400">
          <svg class="mr-1.5 inline h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z" />
          </svg>
          {{ t('admin.accounts.bulkEdit.shadowWarning') }}
        </p>
      </div>

      <div v-if="allOpenAIAPIKey && !targetIncludesShadow" class="space-y-3 rounded-lg border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-600 dark:bg-dark-800/50">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <label for="bulk-openai-relay-tier" class="text-sm font-medium text-gray-900 dark:text-gray-100">{{ t('admin.accounts.openai.relayServiceTier') }}</label>
          <select id="bulk-openai-relay-tier" v-model="relayServiceTierChange" class="input w-auto max-w-full">
            <option value="unchanged">{{ t('admin.accounts.openai.relayServiceTierUnchanged') }}</option>
            <option value="enabled">{{ t('common.enabled') }}</option>
            <option value="disabled">{{ t('common.disabled') }}</option>
          </select>
        </div>
        <p class="text-xs leading-relaxed text-gray-600 dark:text-gray-400">{{ t('admin.accounts.openai.relayServiceTierBulk') }}</p>
        <div class="flex flex-wrap items-center justify-between gap-3">
          <label for="bulk-video-relay" class="text-sm font-medium text-gray-900 dark:text-gray-100">{{ t('admin.accounts.openai.videoRelay') }}</label>
          <select id="bulk-video-relay" v-model="videoRelayChange" class="input w-auto max-w-full">
            <option value="unchanged">{{ t('admin.accounts.openai.relayServiceTierUnchanged') }}</option>
            <option value="enabled">{{ t('common.enabled') }}</option>
            <option value="disabled">{{ t('common.disabled') }}</option>
          </select>
        </div>
        <p class="text-xs leading-relaxed text-gray-600 dark:text-gray-400">{{ t('admin.accounts.openai.videoRelayHint') }}</p>
      </div>

      <!-- OpenAI passthrough -->
      <div
        v-if="allOpenAIPassthroughCapable"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="mb-3 flex items-center justify-between">
          <div class="flex-1 pr-4">
            <label
              id="bulk-edit-openai-passthrough-label"
              class="input-label mb-0"
              for="bulk-edit-openai-passthrough-enabled"
            >
              {{ t('admin.accounts.openai.oauthPassthrough') }}
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.oauthPassthroughDesc') }}
            </p>
          </div>
          <input
            v-model="enableOpenAIPassthrough"
            id="bulk-edit-openai-passthrough-enabled"
            type="checkbox"
            aria-controls="bulk-edit-openai-passthrough-body"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-openai-passthrough-body"
          :class="!enableOpenAIPassthrough && 'pointer-events-none opacity-50'"
          role="group"
          aria-labelledby="bulk-edit-openai-passthrough-label"
        >
          <button
            id="bulk-edit-openai-passthrough-toggle"
            type="button"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiPassthroughEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
            @click="openaiPassthroughEnabled = !openaiPassthroughEnabled"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiPassthroughEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <div v-if="allOpenAIModelFilterCapable" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <label for="bulk-edit-openai-model-filter" class="input-label">
          {{ t('admin.accounts.openai.passthroughModelFilter') }}
        </label>
        <select id="bulk-edit-openai-model-filter" v-model="openaiPassthroughModelFilter" class="input mt-1">
          <option value="unchanged">{{ t('admin.accounts.openai.passthroughModelFilterUnchanged') }}</option>
          <option value="enabled">{{ t('common.enabled') }}</option>
          <option value="disabled">{{ t('common.disabled') }}</option>
        </select>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.openai.passthroughModelFilterDesc') }}
        </p>
      </div>

      <!-- OpenAI Codex image-generation bridge -->
      <div
        v-if="allOpenAIPassthroughCapable"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="mb-3 flex items-start justify-between gap-4">
          <div class="min-w-0 flex-1">
            <label class="input-label mb-0">{{ t('admin.accounts.openai.codexImageGenerationBridge') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.codexImageGenerationBridgeBulkDesc') }}
            </p>
          </div>
          <input
            v-model="enableCodexImageGenerationBridge"
            id="bulk-edit-codex-image-generation-bridge-enabled"
            type="checkbox"
            aria-controls="bulk-edit-codex-image-generation-bridge-body"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-codex-image-generation-bridge-body"
          :class="!enableCodexImageGenerationBridge && 'pointer-events-none opacity-50'"
          role="group"
          aria-label="codex image generation bridge"
        >
          <div class="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-4">
            <button
              v-for="option in codexImageGenerationBridgeOptions"
              :key="option.value"
              type="button"
              :data-testid="`bulk-edit-codex-image-tool-${option.value}`"
              :class="[
                'rounded-md border px-3 py-2 text-left transition-all',
                codexImageGenerationBridgeMode === option.value
                  ? 'border-primary-300 bg-primary-50 text-primary-900 dark:border-primary-700 dark:bg-primary-900/25 dark:text-primary-100'
                  : 'border-gray-200 bg-white text-gray-600 hover:bg-gray-50 dark:border-dark-500 dark:bg-dark-700 dark:text-gray-300 dark:hover:bg-dark-600'
              ]"
              @click="codexImageGenerationBridgeMode = option.value"
            >
              <div class="text-sm font-medium">{{ option.label }}</div>
              <div class="mt-1 text-xs leading-5 text-gray-500 dark:text-gray-400">
                {{ option.description }}
              </div>
            </button>
          </div>
        </div>
      </div>

      <!-- Base URL (API Key only) -->
      <div v-if="!targetAllShadow" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <label
            id="bulk-edit-base-url-label"
            class="input-label mb-0"
            for="bulk-edit-base-url-enabled"
          >
            {{ t('admin.accounts.baseUrl') }}
          </label>
          <input
            v-model="enableBaseUrl"
            id="bulk-edit-base-url-enabled"
            type="checkbox"
            aria-controls="bulk-edit-base-url"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <input
          v-model="baseUrl"
          id="bulk-edit-base-url"
          type="text"
          :disabled="!enableBaseUrl"
          class="input"
          :class="!enableBaseUrl && 'cursor-not-allowed opacity-50'"
          :placeholder="t('admin.accounts.bulkEdit.baseUrlPlaceholder')"
          aria-labelledby="bulk-edit-base-url-label"
        />
        <GrokBaseUrlPresets
          v-if="allTargetsGrok"
          class="mt-2"
          @select="baseUrl = $event; enableBaseUrl = true"
        />
        <p class="input-hint">
          {{ t('admin.accounts.bulkEdit.baseUrlNotice') }}
        </p>
      </div>

      <!-- Model restriction -->
      <div v-if="!targetAllShadow" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <label
            id="bulk-edit-model-restriction-label"
            class="input-label mb-0"
            for="bulk-edit-model-restriction-enabled"
          >
            {{ t('admin.accounts.modelRestriction') }}
          </label>
          <input
            v-model="enableModelRestriction"
            id="bulk-edit-model-restriction-enabled"
            type="checkbox"
            aria-controls="bulk-edit-model-restriction-body"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>

        <div
          id="bulk-edit-model-restriction-body"
          :class="!enableModelRestriction && 'pointer-events-none opacity-50'"
          role="group"
          aria-labelledby="bulk-edit-model-restriction-label"
        >
          <div
            v-if="isOpenAIModelRestrictionDisabled"
            class="rounded-lg bg-amber-50 p-3 dark:bg-amber-900/20"
          >
            <p class="text-xs text-amber-700 dark:text-amber-400">
              {{ t('admin.accounts.openai.modelRestrictionDisabledByPassthrough') }}
            </p>
          </div>

          <template v-else>
            <!-- Mode Toggle -->
            <div class="mb-4 flex gap-2">
              <button
                type="button"
                :class="[
                  'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                  modelRestrictionMode === 'whitelist'
                    ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                    : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
                ]"
                @click="modelRestrictionMode = 'whitelist'"
              >
                <svg
                  class="mr-1.5 inline h-4 w-4"
                  fill="none"
                  viewBox="0 0 24 24"
                  stroke="currentColor"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z"
                  />
                </svg>
                {{ t('admin.accounts.modelWhitelist') }}
              </button>
              <button
                type="button"
                :class="[
                  'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                  modelRestrictionMode === 'mapping'
                    ? 'bg-purple-100 text-purple-700 dark:bg-purple-900/30 dark:text-purple-400'
                    : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
                ]"
                @click="modelRestrictionMode = 'mapping'"
              >
                <svg
                  class="mr-1.5 inline h-4 w-4"
                  fill="none"
                  viewBox="0 0 24 24"
                  stroke="currentColor"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M8 7h12m0 0l-4-4m4 4l-4 4m0 6H4m0 0l4 4m-4-4l4-4"
                  />
                </svg>
                {{ t('admin.accounts.modelMapping') }}
              </button>
            </div>

            <!-- Whitelist Mode -->
            <div v-if="modelRestrictionMode === 'whitelist'">
              <div class="mb-3 rounded-lg bg-blue-50 p-3 dark:bg-blue-900/20">
                <p class="text-xs text-blue-700 dark:text-blue-400">
                  <svg
                    class="mr-1 inline h-4 w-4"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                  >
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      stroke-width="2"
                      d="M13 16h-1v-4h-1m1-4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z"
                    />
                  </svg>
                  {{ t('admin.accounts.selectAllowedModels') }}
                </p>
              </div>

              <ModelWhitelistSelector
                v-model="allowedModels"
                :platforms="targetSelectedPlatforms"
              />

              <p class="text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.selectedModels', { count: allowedModels.length }) }}
                <span v-if="allowedModels.length === 0">{{
                  t('admin.accounts.supportsAllModels')
                }}</span>
              </p>
            </div>

            <!-- Mapping Mode -->
            <div v-else>
              <div class="mb-3 rounded-lg bg-purple-50 p-3 dark:bg-purple-900/20">
                <p class="text-xs text-purple-700 dark:text-purple-400">
                  <svg
                    class="mr-1 inline h-4 w-4"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                  >
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      stroke-width="2"
                      d="M13 16h-1v-4h-1m1-4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z"
                    />
                  </svg>
                  {{ t('admin.accounts.mapRequestModels') }}
                </p>
              </div>

              <!-- Model Mapping List -->
              <div v-if="modelMappings.length > 0" class="mb-3 space-y-2">
                <div
                  v-for="(mapping, index) in modelMappings"
                  :key="index"
                  class="flex items-center gap-2"
                >
                  <input
                    v-model="mapping.from"
                    type="text"
                    class="input flex-1"
                    :placeholder="t('admin.accounts.requestModel')"
                  />
                  <svg
                    class="h-4 w-4 flex-shrink-0 text-gray-400"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                  >
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      stroke-width="2"
                      d="M14 5l7 7m0 0l-7 7m7-7H3"
                    />
                  </svg>
                  <input
                    v-model="mapping.to"
                    type="text"
                    class="input flex-1"
                    :placeholder="t('admin.accounts.actualModel')"
                  />
                  <button
                    type="button"
                    class="rounded-lg p-2 text-red-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20"
                    @click="removeModelMapping(index)"
                  >
                    <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                      <path
                        stroke-linecap="round"
                        stroke-linejoin="round"
                        stroke-width="2"
                        d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16"
                      />
                    </svg>
                  </button>
                </div>
              </div>

              <button
                type="button"
                class="mb-3 w-full rounded-lg border-2 border-dashed border-gray-300 px-4 py-2 text-gray-600 transition-colors hover:border-gray-400 hover:text-gray-700 dark:border-dark-500 dark:text-gray-400 dark:hover:border-dark-400 dark:hover:text-gray-300"
                @click="addModelMapping"
              >
                <svg
                  class="mr-1 inline h-4 w-4"
                  fill="none"
                  viewBox="0 0 24 24"
                  stroke="currentColor"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M12 4v16m8-8H4"
                  />
                </svg>
                {{ t('admin.accounts.addMapping') }}
              </button>

              <!-- Quick Add Buttons -->
              <div class="flex flex-wrap gap-2">
                <button
                  v-for="preset in filteredPresets"
                  :key="preset.label"
                  type="button"
                  :class="['rounded-lg px-3 py-1 text-xs transition-colors', preset.color]"
                  @click="addPresetMapping(preset.from, preset.to)"
                >
                  + {{ preset.label }}
                </button>
              </div>
            </div>
          </template>
        </div>
      </div>

      <!-- Custom error codes -->
      <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <div>
            <label
              id="bulk-edit-custom-error-codes-label"
              class="input-label mb-0"
              for="bulk-edit-custom-error-codes-enabled"
            >
              {{ t('admin.accounts.customErrorCodes') }}
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.customErrorCodesHint') }}
            </p>
          </div>
          <input
            v-model="enableCustomErrorCodes"
            id="bulk-edit-custom-error-codes-enabled"
            type="checkbox"
            aria-controls="bulk-edit-custom-error-codes-body"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>

        <div v-if="enableCustomErrorCodes" id="bulk-edit-custom-error-codes-body" class="space-y-3">
          <div class="rounded-lg bg-amber-50 p-3 dark:bg-amber-900/20">
            <p class="text-xs text-amber-700 dark:text-amber-400">
              <Icon name="exclamationTriangle" size="sm" class="mr-1 inline" :stroke-width="2" />
              {{ t('admin.accounts.customErrorCodesWarning') }}
            </p>
          </div>

          <!-- Error Code Buttons -->
          <div class="flex flex-wrap gap-2">
            <button
              v-for="code in commonErrorCodes"
              :key="code.value"
              type="button"
              :class="[
                'rounded-lg px-3 py-1.5 text-sm font-medium transition-colors',
                selectedErrorCodes.includes(code.value)
                  ? 'bg-red-100 text-red-700 ring-1 ring-red-500 dark:bg-red-900/30 dark:text-red-400'
                  : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
              ]"
              @click="toggleErrorCode(code.value)"
            >
              {{ code.value }} {{ code.label }}
            </button>
          </div>

          <!-- Manual input -->
          <div class="flex items-center gap-2">
            <input
              v-model="customErrorCodeInput"
              id="bulk-edit-custom-error-code-input"
              type="number"
              min="100"
              max="599"
              class="input flex-1"
              :placeholder="t('admin.accounts.enterErrorCode')"
              aria-labelledby="bulk-edit-custom-error-codes-label"
              @keyup.enter="addCustomErrorCode"
            />
            <button type="button" class="btn btn-secondary px-3" @click="addCustomErrorCode">
              <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  stroke-width="2"
                  d="M12 4v16m8-8H4"
                />
              </svg>
            </button>
          </div>

          <!-- Selected codes summary -->
          <div class="flex flex-wrap gap-1.5">
            <span
              v-for="code in selectedErrorCodes.sort((a, b) => a - b)"
              :key="code"
              class="inline-flex items-center gap-1 rounded-full bg-red-100 px-2.5 py-0.5 text-sm font-medium text-red-700 dark:bg-red-900/30 dark:text-red-400"
            >
              {{ code }}
              <button
                type="button"
                class="hover:text-red-900 dark:hover:text-red-300"
                @click="removeErrorCode(code)"
              >
                <Icon name="x" size="xs" class="h-3.5 w-3.5" :stroke-width="2" />
              </button>
            </span>
            <span v-if="selectedErrorCodes.length === 0" class="text-xs text-gray-400">
              {{ t('admin.accounts.noneSelectedUsesDefault') }}
            </span>
          </div>
        </div>
      </div>

      <!-- Intercept warmup requests (Anthropic only) -->
      <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="flex items-center justify-between">
          <div class="flex-1 pr-4">
            <label
              id="bulk-edit-intercept-warmup-label"
              class="input-label mb-0"
              for="bulk-edit-intercept-warmup-enabled"
            >
              {{ t('admin.accounts.interceptWarmupRequests') }}
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.interceptWarmupRequestsDesc') }}
            </p>
          </div>
          <input
            v-model="enableInterceptWarmup"
            id="bulk-edit-intercept-warmup-enabled"
            type="checkbox"
            aria-controls="bulk-edit-intercept-warmup-body"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div v-if="enableInterceptWarmup" id="bulk-edit-intercept-warmup-body" class="mt-3">
          <button
            type="button"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              interceptWarmupRequests ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
            @click="interceptWarmupRequests = !interceptWarmupRequests"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                interceptWarmupRequests ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <!-- Header Override (Anthropic/OpenAI API Key only) -->
      <div v-if="allHeaderOverrideCapable" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="flex items-center justify-between">
          <div class="flex-1 pr-4">
            <label
              id="bulk-edit-header-override-label"
              class="input-label mb-0"
              for="bulk-edit-header-override-enabled"
            >
              {{ t('admin.accounts.headerOverride.title') }}
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.headerOverride.hint') }}
            </p>
          </div>
          <input
            v-model="enableHeaderOverride"
            id="bulk-edit-header-override-enabled"
            type="checkbox"
            aria-controls="bulk-edit-header-override-body"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div v-if="enableHeaderOverride" id="bulk-edit-header-override-body" class="mt-3 space-y-3">
          <button
            type="button"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              headerOverrideEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
            @click="headerOverrideEnabled = !headerOverrideEnabled"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                headerOverrideEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>

          <div v-if="headerOverrideEnabled" class="space-y-3">
            <div class="rounded-lg bg-blue-50 p-3 dark:bg-blue-900/20">
              <p class="text-xs text-blue-700 dark:text-blue-400">
                <Icon name="exclamationCircle" size="sm" class="mr-1 inline" :stroke-width="2" />
                {{ t('admin.accounts.headerOverride.info') }}
              </p>
            </div>

            <p class="text-xs text-amber-600 dark:text-amber-400">
              {{ t('admin.accounts.headerOverride.bulkReplaceHint') }}
            </p>

            <div v-if="headerOverrideRows.length > 0" class="space-y-2">
              <div
                v-for="(row, index) in headerOverrideRows"
                :key="getHeaderOverrideRowKey(row)"
                class="flex items-center gap-2"
              >
                <input
                  v-model="row.name"
                  type="text"
                  class="input flex-1"
                  :placeholder="t('admin.accounts.headerOverride.namePlaceholder')"
                />
                <input
                  v-model="row.value"
                  type="text"
                  class="input flex-1"
                  :placeholder="t('admin.accounts.headerOverride.valuePlaceholder')"
                />
                <button
                  type="button"
                  class="rounded-lg p-2 text-red-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20"
                  @click="removeHeaderOverrideRow(index)"
                >
                  <Icon name="trash" size="sm" />
                </button>
              </div>
            </div>

            <button
              type="button"
              class="w-full rounded-lg border-2 border-dashed border-gray-300 px-4 py-2 text-gray-600 transition-colors hover:border-gray-400 hover:text-gray-700 dark:border-dark-500 dark:text-gray-400 dark:hover:border-dark-400 dark:hover:text-gray-300"
              @click="addHeaderOverrideRow"
            >
              <svg class="mr-1 inline h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  stroke-width="2"
                  d="M12 4v16m8-8H4"
                />
              </svg>
              {{ t('admin.accounts.headerOverride.addRow') }}
            </button>

            <div v-if="headerOverrideTemplatePlatform" class="flex flex-wrap gap-2">
              <button
                type="button"
                class="rounded-lg bg-primary-50 px-3 py-1 text-xs text-primary-700 transition-colors hover:bg-primary-100 dark:bg-primary-900/30 dark:text-primary-400 dark:hover:bg-primary-900/50"
                @click="fillHeaderOverrideTemplate"
              >
                + {{ t('admin.accounts.headerOverride.fillTemplate') }}
              </button>
            </div>

            <p class="text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.headerOverride.emptyValueHint') }}
            </p>
          </div>
          <p v-else class="text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.headerOverride.bulkDisableHint') }}
          </p>
        </div>
      </div>

      <!-- Proxy -->
      <div v-if="!targetAllShadow" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <label
            id="bulk-edit-proxy-label"
            class="input-label mb-0"
            for="bulk-edit-proxy-enabled"
          >
            {{ t('admin.accounts.proxy') }}
          </label>
          <input
            v-model="enableProxy"
            id="bulk-edit-proxy-enabled"
            type="checkbox"
            aria-controls="bulk-edit-proxy-body"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div id="bulk-edit-proxy-body" :class="!enableProxy && 'pointer-events-none opacity-50'">
          <ProxySelector
            v-model="proxyId"
            :proxies="proxies"
            aria-labelledby="bulk-edit-proxy-label"
          />
        </div>
      </div>

      <!-- Zhipu Coding Plan team credentials -->
      <div v-if="allZhipuApiKeys" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between gap-4">
          <div class="min-w-0 flex-1">
            <label class="input-label mb-0" for="bulk-edit-zhipu-team-enabled">
              {{ t('admin.accounts.cnProviders.zhipuTeam.title') }}
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.cnProviders.zhipuTeam.hint') }}
            </p>
          </div>
          <input
            v-model="enableZhipuTeam"
            id="bulk-edit-zhipu-team-enabled"
            type="checkbox"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div v-if="enableZhipuTeam" class="grid gap-3 rounded-lg border border-violet-200 bg-violet-50/60 p-3 dark:border-violet-800/50 dark:bg-violet-900/10 sm:grid-cols-2">
          <label class="min-w-0">
            <span class="input-label">{{ t('admin.accounts.cnProviders.zhipuTeam.organization') }}</span>
            <input v-model="zhipuOrganization" class="input" type="text" :placeholder="t('admin.accounts.cnProviders.zhipuTeam.organizationPlaceholder')" />
          </label>
          <label class="min-w-0">
            <span class="input-label">{{ t('admin.accounts.cnProviders.zhipuTeam.project') }}</span>
            <input v-model="zhipuProject" class="input" type="text" :placeholder="t('admin.accounts.cnProviders.zhipuTeam.projectPlaceholder')" />
          </label>
          <p class="input-hint sm:col-span-2">{{ t('admin.accounts.cnProviders.zhipuTeam.hint') }}</p>
        </div>
      </div>

      <!-- Concurrency & Priority -->
      <div class="grid grid-cols-2 gap-4 border-t border-gray-200 pt-4 dark:border-dark-600 lg:grid-cols-4">
        <div>
          <div class="mb-3 flex items-center justify-between">
            <label
              id="bulk-edit-concurrency-label"
              class="input-label mb-0"
              for="bulk-edit-concurrency-enabled"
            >
              {{ t('admin.accounts.concurrency') }}
            </label>
            <input
              v-model="enableConcurrency"
              id="bulk-edit-concurrency-enabled"
              type="checkbox"
              aria-controls="bulk-edit-concurrency"
              class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
            />
          </div>
          <input
            v-model.number="concurrency"
            id="bulk-edit-concurrency"
            type="number"
            min="1"
            :disabled="!enableConcurrency"
            class="input"
            :class="!enableConcurrency && 'cursor-not-allowed opacity-50'"
            aria-labelledby="bulk-edit-concurrency-label"
            @input="concurrency = Math.max(1, concurrency || 1)"
          />
        </div>
        <div>
          <div class="mb-3 flex items-center justify-between">
            <label
              id="bulk-edit-load-factor-label"
              class="input-label mb-0"
              for="bulk-edit-load-factor-enabled"
            >
              {{ t('admin.accounts.loadFactor') }}
            </label>
            <input
              v-model="enableLoadFactor"
              id="bulk-edit-load-factor-enabled"
              type="checkbox"
              aria-controls="bulk-edit-load-factor"
              class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
            />
          </div>
          <input
            v-model.number="loadFactor"
            id="bulk-edit-load-factor"
            type="number"
            min="1"
            :disabled="!enableLoadFactor"
            class="input"
            :class="!enableLoadFactor && 'cursor-not-allowed opacity-50'"
            aria-labelledby="bulk-edit-load-factor-label"
            @input="loadFactor = (loadFactor &amp;&amp; loadFactor >= 1) ? loadFactor : null"
          />
          <p class="input-hint">{{ t('admin.accounts.loadFactorHint') }}</p>
        </div>
        <div>
          <div class="mb-3 flex items-center justify-between">
            <label
              id="bulk-edit-priority-label"
              class="input-label mb-0"
              for="bulk-edit-priority-enabled"
            >
              {{ t('admin.accounts.priority') }}
            </label>
            <input
              v-model="enablePriority"
              id="bulk-edit-priority-enabled"
              type="checkbox"
              aria-controls="bulk-edit-priority"
              class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
            />
          </div>
          <input
            v-model.number="priority"
            id="bulk-edit-priority"
            type="number"
            min="1"
            :disabled="!enablePriority"
            class="input"
            :class="!enablePriority && 'cursor-not-allowed opacity-50'"
            aria-labelledby="bulk-edit-priority-label"
          />
        </div>
        <div>
          <div class="mb-3 flex items-center justify-between">
            <label
              id="bulk-edit-rate-multiplier-label"
              class="input-label mb-0"
              for="bulk-edit-rate-multiplier-enabled"
            >
              {{ t('admin.accounts.billingRateMultiplier') }}
            </label>
            <input
              v-model="enableRateMultiplier"
              id="bulk-edit-rate-multiplier-enabled"
              type="checkbox"
              aria-controls="bulk-edit-rate-multiplier"
              class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
            />
          </div>
          <input
            v-model.number="rateMultiplier"
            id="bulk-edit-rate-multiplier"
            type="number"
            min="0"
            step="0.01"
            :disabled="!enableRateMultiplier"
            class="input"
            :class="!enableRateMultiplier && 'cursor-not-allowed opacity-50'"
            aria-labelledby="bulk-edit-rate-multiplier-label"
          />
          <p class="input-hint">{{ t('admin.accounts.billingRateMultiplierHint') }}</p>
        </div>
      </div>

      <!-- Status -->
      <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <label
            id="bulk-edit-status-label"
            class="input-label mb-0"
            for="bulk-edit-status-enabled"
          >
            {{ t('common.status') }}
          </label>
          <input
            v-model="enableStatus"
            id="bulk-edit-status-enabled"
            type="checkbox"
            aria-controls="bulk-edit-status"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div id="bulk-edit-status" :class="!enableStatus && 'pointer-events-none opacity-50'">
          <Select
            v-model="status"
            :options="statusOptions"
            aria-labelledby="bulk-edit-status-label"
          />
        </div>
      </div>

      <!-- OpenAI OAuth WS mode -->
      <div v-if="allOpenAIOAuth" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <label
            id="bulk-edit-openai-ws-mode-label"
            class="input-label mb-0"
            for="bulk-edit-openai-ws-mode-enabled"
          >
            {{ t('admin.accounts.openai.wsMode') }}
          </label>
          <input
            v-model="enableOpenAIWSMode"
            id="bulk-edit-openai-ws-mode-enabled"
            type="checkbox"
            aria-controls="bulk-edit-openai-ws-mode"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-openai-ws-mode"
          :class="!enableOpenAIWSMode && 'pointer-events-none opacity-50'"
        >
          <p class="mb-3 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.openai.wsModeDesc') }}
          </p>
          <p class="mb-3 text-xs text-gray-500 dark:text-gray-400">
            {{ t(openAIWSModeConcurrencyHintKey) }}
          </p>
          <Select
            v-model="openaiOAuthResponsesWebSocketV2Mode"
            data-testid="bulk-edit-openai-ws-mode-select"
            :options="openAIWSModeOptions"
            aria-labelledby="bulk-edit-openai-ws-mode-label"
          />
        </div>
      </div>

      <!-- OpenAI OAuth / Setup Token Codex fingerprint convergence -->
      <div v-if="allOpenAIOAuthLike" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <div>
            <label class="input-label mb-0">Codex 指纹收敛</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">按账号收敛设备/会话标识；选择关闭可显式清除旧设置。</p>
          </div>
          <input v-model="enableCodexFingerprintMode" data-testid="bulk-fingerprint-enabled" type="checkbox" class="rounded border-gray-300 text-primary-600 focus:ring-primary-500" />
        </div>
        <Select v-if="enableCodexFingerprintMode" data-testid="bulk-fingerprint-mode" v-model="codexFingerprintMode" :options="codexFingerprintModeOptions" />
      </div>

      <!-- OpenAI OAuth / Setup Token subscription tier override -->
      <div v-if="allOpenAIOAuthLike" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <div>
            <label class="input-label mb-0">订阅档位（默认自动识别）</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">勾选后可手动指定档位，选择“自动识别”可清除当前档位；刷新或 429 返回真实档位时会同步更新。</p>
          </div>
          <input v-model="enablePlanType" type="checkbox" class="rounded border-gray-300 text-primary-600 focus:ring-primary-500" />
        </div>
        <OpenAIPlanTypeSelect v-if="enablePlanType" v-model="planType" />
      </div>

      <!-- Anthropic API Key upstream auth scheme -->
      <div v-if="allAnthropicAPIKey" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <label
            id="bulk-edit-anthropic-apikey-auth-scheme-label"
            class="input-label mb-0"
            for="bulk-edit-anthropic-apikey-auth-scheme-enabled"
          >
            {{ t('admin.accounts.anthropic.apiKeyAuthScheme') }}
          </label>
          <input
            v-model="enableAnthropicAPIKeyAuthScheme"
            id="bulk-edit-anthropic-apikey-auth-scheme-enabled"
            type="checkbox"
            aria-controls="bulk-edit-anthropic-apikey-auth-scheme"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-anthropic-apikey-auth-scheme"
          :class="!enableAnthropicAPIKeyAuthScheme && 'pointer-events-none opacity-50'"
          role="group"
          aria-labelledby="bulk-edit-anthropic-apikey-auth-scheme-label"
        >
          <p class="mb-3 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.anthropic.apiKeyAuthSchemeDesc') }}
          </p>
          <select
            v-model="anthropicAPIKeyAuthScheme"
            class="input w-full text-sm"
            data-testid="bulk-edit-anthropic-apikey-auth-scheme-select"
          >
            <option value="x_api_key">{{ t('admin.accounts.anthropic.apiKeyAuthSchemeXApiKey') }}</option>
            <option value="authorization_bearer">{{ t('admin.accounts.anthropic.apiKeyAuthSchemeBearer') }}</option>
          </select>
        </div>
      </div>

      <!-- OpenAI OAuth first packet preamble flush -->
      <div v-if="allOpenAIOAuth" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <div class="flex-1 pr-4">
            <label
              id="bulk-edit-openai-oauth-preamble-flush-label"
              class="input-label mb-0"
              for="bulk-edit-openai-oauth-preamble-flush-enabled"
            >
              {{ t('admin.accounts.openai.oauthChatGPTPreambleFlush') }}
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.oauthChatGPTPreambleFlushDesc') }}
            </p>
          </div>
          <input
            v-model="enableOpenAIOAuthPreambleFlush"
            id="bulk-edit-openai-oauth-preamble-flush-enabled"
            type="checkbox"
            aria-controls="bulk-edit-openai-oauth-preamble-flush"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-openai-oauth-preamble-flush"
          :class="!enableOpenAIOAuthPreambleFlush && 'pointer-events-none opacity-50'"
        >
          <button
            id="bulk-edit-openai-oauth-preamble-flush-toggle"
            type="button"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiOAuthChatGPTPreambleFlushEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
            @click="openaiOAuthChatGPTPreambleFlushEnabled = !openaiOAuthChatGPTPreambleFlushEnabled"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiOAuthChatGPTPreambleFlushEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <!-- OpenAI OAuth first packet SSE comment preflush -->
      <div v-if="allOpenAIOAuth" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <div class="flex-1 pr-4">
            <label
              id="bulk-edit-openai-oauth-sse-comment-preflush-label"
              class="input-label mb-0"
              for="bulk-edit-openai-oauth-sse-comment-preflush-enabled"
            >
              {{ t('admin.accounts.openai.oauthChatGPTSSECommentPreflush') }}
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.oauthChatGPTSSECommentPreflushDesc') }}
            </p>
          </div>
          <input
            v-model="enableOpenAIOAuthSSECommentPreflush"
            id="bulk-edit-openai-oauth-sse-comment-preflush-enabled"
            type="checkbox"
            aria-controls="bulk-edit-openai-oauth-sse-comment-preflush"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-openai-oauth-sse-comment-preflush"
          :class="!enableOpenAIOAuthSSECommentPreflush && 'pointer-events-none opacity-50'"
        >
          <button
            id="bulk-edit-openai-oauth-sse-comment-preflush-toggle"
            type="button"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiOAuthChatGPTSSECommentPreflushEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
            @click="openaiOAuthChatGPTSSECommentPreflushEnabled = !openaiOAuthChatGPTSSECommentPreflushEnabled"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiOAuthChatGPTSSECommentPreflushEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <!-- OpenAI OAuth safe first token placeholder -->
      <div v-if="allOpenAIOAuth" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <div class="flex-1 pr-4">
            <label
              id="bulk-edit-openai-oauth-safe-token-placeholder-label"
              class="input-label mb-0"
              for="bulk-edit-openai-oauth-safe-token-placeholder-enabled"
            >
              {{ t('admin.accounts.openai.oauthChatGPTSafeTokenPlaceholder') }}
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.oauthChatGPTSafeTokenPlaceholderDesc') }}
            </p>
          </div>
          <input
            v-model="enableOpenAIOAuthSafeTokenPlaceholder"
            id="bulk-edit-openai-oauth-safe-token-placeholder-enabled"
            type="checkbox"
            aria-controls="bulk-edit-openai-oauth-safe-token-placeholder"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-openai-oauth-safe-token-placeholder"
          :class="!enableOpenAIOAuthSafeTokenPlaceholder && 'pointer-events-none opacity-50'"
        >
          <button
            id="bulk-edit-openai-oauth-safe-token-placeholder-toggle"
            type="button"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiOAuthChatGPTSafeTokenPlaceholderEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
            @click="openaiOAuthChatGPTSafeTokenPlaceholderEnabled = !openaiOAuthChatGPTSafeTokenPlaceholderEnabled"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiOAuthChatGPTSafeTokenPlaceholderEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <!-- OpenAI OAuth first token timeout placeholder -->
      <div v-if="allOpenAIOAuth" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <div class="flex-1 pr-4">
            <label
              id="bulk-edit-openai-oauth-first-token-timeout-placeholder-label"
              class="input-label mb-0"
              for="bulk-edit-openai-oauth-first-token-timeout-placeholder-enabled"
            >
              {{ t('admin.accounts.openai.oauthChatGPTFirstTokenTimeoutPlaceholder') }}
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.oauthChatGPTFirstTokenTimeoutPlaceholderDesc') }}
            </p>
          </div>
          <input
            v-model="enableOpenAIOAuthFirstTokenTimeoutPlaceholder"
            id="bulk-edit-openai-oauth-first-token-timeout-placeholder-enabled"
            type="checkbox"
            aria-controls="bulk-edit-openai-oauth-first-token-timeout-placeholder"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-openai-oauth-first-token-timeout-placeholder"
          class="space-y-3"
          :class="[
            !enableOpenAIOAuthFirstTokenTimeoutPlaceholder && 'pointer-events-none opacity-50',
            openAIFirstTokenTimeoutPanelClass(openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled)
          ]"
        >
          <div class="flex items-center justify-between gap-4">
            <label class="input-label mb-0 flex flex-wrap items-center gap-2">
              <span>{{ t('admin.accounts.openai.firstTokenTimeoutPlaceholderMs') }}</span>
              <span
                v-if="openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled"
                class="rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-medium text-amber-700 dark:bg-amber-900/40 dark:text-amber-300"
              >
                {{ openaiOAuthChatGPTFirstTokenTimeoutPlaceholderMs }} ms
              </span>
            </label>
            <button
              id="bulk-edit-openai-oauth-first-token-timeout-placeholder-toggle"
              type="button"
              :class="openAIFirstTokenTimeoutSwitchClass(openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled)"
              @click="toggleOpenAIFirstTokenTimeoutPlaceholder('oauth')"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <div
            v-if="openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled"
            class="rounded-md border border-amber-200/80 bg-white/70 p-3 dark:border-amber-800/70 dark:bg-dark-900/40"
          >
            <div class="flex items-center justify-between gap-4">
              <label class="input-label mb-0 flex flex-wrap items-center gap-2">
                <span>{{ t('admin.accounts.openai.firstTokenTimeoutPlaceholderGuard') }}</span>
                <span
                  v-if="openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled"
                  class="rounded-full bg-emerald-100 px-2 py-0.5 text-[11px] font-medium text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300"
                >
                  {{ openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMs }} ms
                </span>
              </label>
              <button
                type="button"
                :class="openAIFirstTokenTimeoutSwitchClass(openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled)"
                @click="
                  openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled =
                    !openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled
                "
              >
                <span
                  :class="[
                    'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                    openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled ? 'translate-x-5' : 'translate-x-0'
                  ]"
                />
              </button>
            </div>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.firstTokenTimeoutPlaceholderGuardDesc') }}
            </p>
          </div>
        </div>
      </div>

      <OpenAIApiKeyFirstTokenTimeoutStages
        v-if="openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled"
        v-model="openaiOAuthFirstTokenTimeoutStageConfig"
        :guard-enabled="openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled"
      />

      <!-- OpenAI OAuth Codex CLI only -->
      <div v-if="allOpenAIOAuth" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <label
            id="bulk-edit-openai-codex-cli-only-label"
            class="input-label mb-0"
            for="bulk-edit-openai-codex-cli-only-enabled"
          >
            {{ t('admin.accounts.openai.codexCLIOnly') }}
          </label>
          <input
            v-model="enableCodexCLIOnly"
            id="bulk-edit-openai-codex-cli-only-enabled"
            type="checkbox"
            aria-controls="bulk-edit-openai-codex-cli-only"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-openai-codex-cli-only"
          :class="!enableCodexCLIOnly && 'pointer-events-none opacity-50'"
        >
          <p class="mb-3 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.openai.codexCLIOnlyDesc') }}
          </p>
          <button
            id="bulk-edit-openai-codex-cli-only-toggle"
            type="button"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              codexCLIOnlyEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
            @click="codexCLIOnlyEnabled = !codexCLIOnlyEnabled"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                codexCLIOnlyEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <div v-if="allOpenAIOAuth && !targetIncludesShadow" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between gap-3">
          <div class="min-w-0">
            <label id="bulk-edit-codex-video-read-bridge-label" class="input-label mb-0" for="bulk-edit-codex-video-read-bridge-enabled">{{ t('admin.accounts.openai.codexVideoReadBridge') }}</label>
            <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.codexVideoReadBridgeDesc') }}</p>
          </div>
          <input id="bulk-edit-codex-video-read-bridge-enabled" v-model="enableCodexVideoReadBridge" type="checkbox" class="rounded border-gray-300 text-primary-600 focus:ring-primary-500" />
        </div>
        <div :class="!enableCodexVideoReadBridge && 'pointer-events-none opacity-50'" aria-labelledby="bulk-edit-codex-video-read-bridge-label">
          <Select v-model="codexVideoReadBridgeMode" data-testid="bulk-codex-video-read-bridge-select" :disabled="!enableCodexVideoReadBridge" :options="codexVideoReadBridgeModeOptions" />
        </div>
      </div>

      <!-- OpenAI OAuth: 额外放行 Claude Code 的 Codex 插件 -->
      <div v-if="allOpenAIOAuth" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <label
            id="bulk-edit-openai-codex-allow-claude-code-label"
            class="input-label mb-0"
            for="bulk-edit-openai-codex-allow-claude-code-enabled"
          >
            {{ t('admin.accounts.openai.codexCLIOnlyAllowClaudeCode') }}
          </label>
          <input
            v-model="enableCodexCLIOnlyAllowClaudeCode"
            id="bulk-edit-openai-codex-allow-claude-code-enabled"
            type="checkbox"
            aria-controls="bulk-edit-openai-codex-allow-claude-code"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-openai-codex-allow-claude-code"
          :class="!enableCodexCLIOnlyAllowClaudeCode && 'pointer-events-none opacity-50'"
        >
          <p class="mb-3 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.openai.codexCLIOnlyAllowClaudeCodeDesc') }}
          </p>
          <button
            id="bulk-edit-openai-codex-allow-claude-code-toggle"
            type="button"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              codexCLIOnlyAllowClaudeCodeEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
            @click="codexCLIOnlyAllowClaudeCodeEnabled = !codexCLIOnlyAllowClaudeCodeEnabled"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                codexCLIOnlyAllowClaudeCodeEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <!-- OpenAI API Key WS mode -->
      <div v-if="allOpenAIAPIKey" class="rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-600 dark:bg-dark-800/40">
        <label class="input-label">Seedance</label>
        <select v-model="seedanceChange" class="input mt-2 w-full" data-testid="bulk-seedance">
          <option value="unchanged">{{ t('admin.accounts.openai.seedanceUnchanged') }}</option>
          <option value="enabled">{{ t('admin.accounts.openai.seedanceEnabled') }}</option>
          <option value="disabled">{{ t('admin.accounts.openai.seedanceDisabled') }}</option>
        </select>
        <p class="input-hint mt-2">{{ t('admin.accounts.openai.seedanceRequirements') }}</p>
      </div>
      <div v-if="allOpenAIAPIKey" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <label
            id="bulk-edit-openai-apikey-ws-mode-label"
            class="input-label mb-0"
            for="bulk-edit-openai-apikey-ws-mode-enabled"
          >
            {{ t('admin.accounts.openai.wsMode') }}
          </label>
          <input
            v-model="enableOpenAIAPIKeyWSMode"
            id="bulk-edit-openai-apikey-ws-mode-enabled"
            type="checkbox"
            aria-controls="bulk-edit-openai-apikey-ws-mode"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-openai-apikey-ws-mode"
          :class="!enableOpenAIAPIKeyWSMode && 'pointer-events-none opacity-50'"
        >
          <p class="mb-3 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.openai.wsModeDesc') }}
          </p>
          <p class="mb-3 text-xs text-gray-500 dark:text-gray-400">
            {{ t(openAIAPIKeyWSModeConcurrencyHintKey) }}
          </p>
          <Select
            v-model="openaiAPIKeyResponsesWebSocketV2Mode"
            data-testid="bulk-edit-openai-apikey-ws-mode-select"
            :options="openAIWSModeOptions"
            aria-labelledby="bulk-edit-openai-apikey-ws-mode-label"
          />
        </div>
      </div>

      <!-- OpenAI API Key first packet preamble flush -->
      <div v-if="allOpenAITextAPIKey" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <div class="flex-1 pr-4">
            <label
              id="bulk-edit-openai-apikey-preamble-flush-label"
              class="input-label mb-0"
              for="bulk-edit-openai-apikey-preamble-flush-enabled"
            >
              {{ t('admin.accounts.openai.apiKeyPreambleFlush') }}
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.apiKeyPreambleFlushDesc') }}
            </p>
          </div>
          <input
            v-model="enableOpenAIAPIKeyPreambleFlush"
            id="bulk-edit-openai-apikey-preamble-flush-enabled"
            type="checkbox"
            aria-controls="bulk-edit-openai-apikey-preamble-flush"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-openai-apikey-preamble-flush"
          :class="!enableOpenAIAPIKeyPreambleFlush && 'pointer-events-none opacity-50'"
        >
          <button
            id="bulk-edit-openai-apikey-preamble-flush-toggle"
            type="button"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiAPIKeyPreambleFlushEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
            @click="openaiAPIKeyPreambleFlushEnabled = !openaiAPIKeyPreambleFlushEnabled"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiAPIKeyPreambleFlushEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <!-- OpenAI API Key first packet SSE comment preflush -->
      <div v-if="allOpenAITextAPIKey" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <div class="flex-1 pr-4">
            <label
              id="bulk-edit-openai-apikey-sse-comment-preflush-label"
              class="input-label mb-0"
              for="bulk-edit-openai-apikey-sse-comment-preflush-enabled"
            >
              {{ t('admin.accounts.openai.apiKeySSECommentPreflush') }}
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.apiKeySSECommentPreflushDesc') }}
            </p>
          </div>
          <input
            v-model="enableOpenAIAPIKeySSECommentPreflush"
            id="bulk-edit-openai-apikey-sse-comment-preflush-enabled"
            type="checkbox"
            aria-controls="bulk-edit-openai-apikey-sse-comment-preflush"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-openai-apikey-sse-comment-preflush"
          :class="!enableOpenAIAPIKeySSECommentPreflush && 'pointer-events-none opacity-50'"
        >
          <button
            id="bulk-edit-openai-apikey-sse-comment-preflush-toggle"
            type="button"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiAPIKeySSECommentPreflushEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
            @click="openaiAPIKeySSECommentPreflushEnabled = !openaiAPIKeySSECommentPreflushEnabled"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiAPIKeySSECommentPreflushEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <!-- OpenAI API Key safe first token placeholder -->
      <div v-if="allOpenAITextAPIKey" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <div class="flex-1 pr-4">
            <label
              id="bulk-edit-openai-apikey-safe-token-placeholder-label"
              class="input-label mb-0"
              for="bulk-edit-openai-apikey-safe-token-placeholder-enabled"
            >
              {{ t('admin.accounts.openai.apiKeySafeTokenPlaceholder') }}
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.apiKeySafeTokenPlaceholderDesc') }}
            </p>
          </div>
          <input
            v-model="enableOpenAIAPIKeySafeTokenPlaceholder"
            id="bulk-edit-openai-apikey-safe-token-placeholder-enabled"
            type="checkbox"
            aria-controls="bulk-edit-openai-apikey-safe-token-placeholder"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-openai-apikey-safe-token-placeholder"
          :class="!enableOpenAIAPIKeySafeTokenPlaceholder && 'pointer-events-none opacity-50'"
        >
          <button
            id="bulk-edit-openai-apikey-safe-token-placeholder-toggle"
            type="button"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiAPIKeySafeTokenPlaceholderEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
            @click="openaiAPIKeySafeTokenPlaceholderEnabled = !openaiAPIKeySafeTokenPlaceholderEnabled"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiAPIKeySafeTokenPlaceholderEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <!-- OpenAI API Key first token timeout placeholder -->
      <div v-if="allOpenAITextAPIKey" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <div class="flex-1 pr-4">
            <label
              id="bulk-edit-openai-apikey-first-token-timeout-placeholder-label"
              class="input-label mb-0"
              for="bulk-edit-openai-apikey-first-token-timeout-placeholder-enabled"
            >
              {{ t('admin.accounts.openai.apiKeyFirstTokenTimeoutPlaceholder') }}
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.apiKeyFirstTokenTimeoutPlaceholderDesc') }}
            </p>
          </div>
          <input
            v-model="enableOpenAIAPIKeyFirstTokenTimeoutPlaceholder"
            id="bulk-edit-openai-apikey-first-token-timeout-placeholder-enabled"
            type="checkbox"
            aria-controls="bulk-edit-openai-apikey-first-token-timeout-placeholder"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-openai-apikey-first-token-timeout-placeholder"
          class="space-y-3"
          :class="[
            !enableOpenAIAPIKeyFirstTokenTimeoutPlaceholder && 'pointer-events-none opacity-50',
            openAIFirstTokenTimeoutPanelClass(openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled)
          ]"
        >
          <div class="flex items-center justify-between gap-4">
            <label class="input-label mb-0 flex flex-wrap items-center gap-2">
              <span>{{ t('admin.accounts.openai.firstTokenTimeoutPlaceholderMs') }}</span>
              <span
                v-if="openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled"
                class="rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-medium text-amber-700 dark:bg-amber-900/40 dark:text-amber-300"
              >
                {{ openaiAPIKeyFirstTokenTimeoutStageConfig.stages[0]?.placeholder_ms }} ms
              </span>
            </label>
            <button
              id="bulk-edit-openai-apikey-first-token-timeout-placeholder-toggle"
              type="button"
              :class="openAIFirstTokenTimeoutSwitchClass(openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled)"
              @click="toggleOpenAIFirstTokenTimeoutPlaceholder('apikey')"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <div
            v-if="openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled"
            class="rounded-md border border-amber-200/80 bg-white/70 p-3 dark:border-amber-800/70 dark:bg-dark-900/40"
          >
            <div class="flex items-center justify-between gap-4">
              <label class="input-label mb-0 flex flex-wrap items-center gap-2">
                <span>{{ t('admin.accounts.openai.firstTokenTimeoutPlaceholderGuard') }}</span>
                <span
                  v-if="openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled"
                  class="rounded-full bg-emerald-100 px-2 py-0.5 text-[11px] font-medium text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300"
                >
                  {{ openaiAPIKeyFirstTokenTimeoutStageConfig.stages[openaiAPIKeyFirstTokenTimeoutStageConfig.stages.length - 1]?.guard_max_ms }} ms
                </span>
              </label>
              <button
                type="button"
                :class="openAIFirstTokenTimeoutSwitchClass(openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled)"
                @click="
                  openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled =
                    !openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled
                "
              >
                <span
                  :class="[
                    'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                    openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled ? 'translate-x-5' : 'translate-x-0'
                  ]"
                />
              </button>
            </div>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.firstTokenTimeoutPlaceholderGuardDesc') }}
            </p>
          </div>
          <OpenAIApiKeyFirstTokenTimeoutStages
            v-if="openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled"
            v-model="openaiAPIKeyFirstTokenTimeoutStageConfig"
            :guard-enabled="openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled"
          />
        </div>
      </div>

      <!-- OpenAI Compact mode -->
      <div v-if="allOpenAIPassthroughCapable" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <div class="flex-1 pr-4">
            <label
              id="bulk-edit-openai-compact-mode-label"
              class="input-label mb-0"
              for="bulk-edit-openai-compact-mode-enabled"
            >
              {{ t('admin.accounts.openai.compactMode') }}
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.compactModeDesc') }}
            </p>
          </div>
          <input
            v-model="enableOpenAICompactMode"
            id="bulk-edit-openai-compact-mode-enabled"
            type="checkbox"
            aria-controls="bulk-edit-openai-compact-mode"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-openai-compact-mode"
          :class="!enableOpenAICompactMode && 'pointer-events-none opacity-50'"
        >
          <Select
            v-model="openAICompactMode"
            data-testid="bulk-edit-openai-compact-mode-select"
            :options="openAICompactModeOptions"
            aria-labelledby="bulk-edit-openai-compact-mode-label"
          />
        </div>
      </div>

      <!-- OpenAI Compact model mapping -->
      <div v-if="allOpenAIPassthroughCapable" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <div class="flex-1 pr-4">
            <label
              id="bulk-edit-openai-compact-model-mapping-label"
              class="input-label mb-0"
              for="bulk-edit-openai-compact-model-mapping-enabled"
            >
              {{ t('admin.accounts.openai.compactModelMapping') }}
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.compactModelMappingDesc') }}
            </p>
          </div>
          <input
            v-model="enableOpenAICompactModelMapping"
            id="bulk-edit-openai-compact-model-mapping-enabled"
            type="checkbox"
            aria-controls="bulk-edit-openai-compact-model-mapping"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div
          id="bulk-edit-openai-compact-model-mapping"
          :class="!enableOpenAICompactModelMapping && 'pointer-events-none opacity-50'"
        >
          <div v-if="openAICompactModelMappings.length > 0" class="mb-3 space-y-2">
            <div
              v-for="(mapping, index) in openAICompactModelMappings"
              :key="index"
              class="flex items-center gap-2"
            >
              <input
                v-model="mapping.from"
                type="text"
                class="input flex-1"
                :placeholder="t('admin.accounts.fromModel')"
                data-testid="bulk-edit-openai-compact-model-mapping-input"
              />
              <span class="text-gray-400">→</span>
              <input
                v-model="mapping.to"
                type="text"
                class="input flex-1"
                :placeholder="t('admin.accounts.toModel')"
                data-testid="bulk-edit-openai-compact-model-mapping-input"
              />
              <button
                type="button"
                class="rounded-lg p-2 text-red-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20"
                @click="removeOpenAICompactModelMapping(index)"
              >
                <Icon name="trash" size="sm" />
              </button>
            </div>
          </div>
          <button
            type="button"
            class="mb-3 w-full rounded-lg border-2 border-dashed border-gray-300 px-4 py-2 text-gray-600 transition-colors hover:border-gray-400 hover:text-gray-700 dark:border-dark-500 dark:text-gray-400 dark:hover:border-dark-400 dark:hover:text-gray-300"
            data-testid="bulk-edit-openai-compact-model-mapping-add"
            @click="addOpenAICompactModelMapping"
          >
            + {{ t('admin.accounts.addMapping') }}
          </button>
        </div>
      </div>

      <!-- RPM Limit (仅全部为 Anthropic OAuth/SetupToken 时显示) -->
      <div v-if="allAnthropicOAuthOrSetupToken" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <label
            id="bulk-edit-rpm-limit-label"
            class="input-label mb-0"
            for="bulk-edit-rpm-limit-enabled"
          >
            {{ t('admin.accounts.quotaControl.rpmLimit.label') }}
          </label>
          <input
            v-model="enableRpmLimit"
            id="bulk-edit-rpm-limit-enabled"
            type="checkbox"
            aria-controls="bulk-edit-rpm-limit-body"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>

        <div
          id="bulk-edit-rpm-limit-body"
          :class="!enableRpmLimit && 'pointer-events-none opacity-50'"
          role="group"
          aria-labelledby="bulk-edit-rpm-limit-label"
        >
          <div class="mb-3 flex items-center justify-between">
            <span class="text-sm text-gray-700 dark:text-gray-300">{{ t('admin.accounts.quotaControl.rpmLimit.hint') }}</span>
            <button
              type="button"
              @click="rpmLimitEnabled = !rpmLimitEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                rpmLimitEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  rpmLimitEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>

          <div v-if="rpmLimitEnabled" class="space-y-3">
            <div>
              <label class="input-label text-xs">{{ t('admin.accounts.quotaControl.rpmLimit.baseRpm') }}</label>
              <input
                v-model.number="bulkBaseRpm"
                type="number"
                min="1"
                max="1000"
                step="1"
                class="input"
                :placeholder="t('admin.accounts.quotaControl.rpmLimit.baseRpmPlaceholder')"
              />
              <p class="input-hint">{{ t('admin.accounts.quotaControl.rpmLimit.baseRpmHint') }}</p>
            </div>

            <div>
              <label class="input-label text-xs">{{ t('admin.accounts.quotaControl.rpmLimit.strategy') }}</label>
              <div class="flex gap-2">
                <button
                  type="button"
                  @click="bulkRpmStrategy = 'tiered'"
                  :class="[
                    'flex-1 rounded-lg px-3 py-2 text-sm font-medium transition-all',
                    bulkRpmStrategy === 'tiered'
                      ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                      : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
                  ]"
                >
                  {{ t('admin.accounts.quotaControl.rpmLimit.strategyTiered') }}
                </button>
                <button
                  type="button"
                  @click="bulkRpmStrategy = 'sticky_exempt'"
                  :class="[
                    'flex-1 rounded-lg px-3 py-2 text-sm font-medium transition-all',
                    bulkRpmStrategy === 'sticky_exempt'
                      ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                      : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
                  ]"
                >
                  {{ t('admin.accounts.quotaControl.rpmLimit.strategyStickyExempt') }}
                </button>
              </div>
            </div>

            <div v-if="bulkRpmStrategy === 'tiered'">
              <label class="input-label text-xs">{{ t('admin.accounts.quotaControl.rpmLimit.stickyBuffer') }}</label>
              <input
                v-model.number="bulkRpmStickyBuffer"
                type="number"
                min="1"
                step="1"
                class="input"
                :placeholder="t('admin.accounts.quotaControl.rpmLimit.stickyBufferPlaceholder')"
              />
              <p class="input-hint">{{ t('admin.accounts.quotaControl.rpmLimit.stickyBufferHint') }}</p>
            </div>

            </div>
          </div>

        <!-- 用户消息限速模式（独立于 RPM 开关，始终可见） -->
        <div class="mt-4">
          <label class="input-label">{{ t('admin.accounts.quotaControl.rpmLimit.userMsgQueue') }}</label>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400 mb-2">
            {{ t('admin.accounts.quotaControl.rpmLimit.userMsgQueueHint') }}
          </p>
          <div class="flex space-x-2">
            <button type="button" v-for="opt in umqModeOptions" :key="opt.value"
              @click="userMsgQueueMode = userMsgQueueMode === opt.value ? null : opt.value"
              :class="[
                'px-3 py-1.5 text-sm rounded-md border transition-colors',
                userMsgQueueMode === opt.value
                  ? 'bg-primary-600 text-white border-primary-600'
                  : 'bg-white dark:bg-dark-700 text-gray-700 dark:text-gray-300 border-gray-300 dark:border-dark-500 hover:bg-gray-50 dark:hover:bg-dark-600'
              ]">
              {{ opt.label }}
            </button>
          </div>
        </div>
      </div>

      <!-- Groups -->
      <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <label
            id="bulk-edit-groups-label"
            class="input-label mb-0"
            for="bulk-edit-groups-enabled"
          >
            {{ t('nav.groups') }}
          </label>
          <input
            v-model="enableGroups"
            id="bulk-edit-groups-enabled"
            type="checkbox"
            aria-controls="bulk-edit-groups"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div id="bulk-edit-groups" :class="!enableGroups && 'pointer-events-none opacity-50'">
          <GroupSelector
            v-model="groupIds"
            :groups="groups"
            aria-labelledby="bulk-edit-groups-label"
          />
        </div>
      </div>
    </form>

    <template #footer>
      <div class="flex justify-end gap-3">
        <button type="button" class="btn btn-secondary" @click="handleClose">
          {{ t('common.cancel') }}
        </button>
        <button
          type="submit"
          form="bulk-edit-account-form"
          :disabled="submitting"
          class="btn btn-primary"
        >
          <svg
            v-if="submitting"
            class="-ml-1 mr-2 h-4 w-4 animate-spin"
            fill="none"
            viewBox="0 0 24 24"
          >
            <circle
              class="opacity-25"
              cx="12"
              cy="12"
              r="10"
              stroke="currentColor"
              stroke-width="4"
            />
            <path
              class="opacity-75"
              fill="currentColor"
              d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"
            />
          </svg>
          {{
            submitting ? t('admin.accounts.bulkEdit.updating') : t('admin.accounts.bulkEdit.submit')
          }}
        </button>
      </div>
    </template>
  </BaseDialog>

  <ConfirmDialog
    :show="showMixedChannelWarning"
    :title="t('admin.accounts.mixedChannelWarningTitle')"
    :message="mixedChannelWarningMessage"
    :confirm-text="t('common.confirm')"
    :cancel-text="t('common.cancel')"
    :danger="true"
    @confirm="handleMixedChannelConfirm"
    @cancel="handleMixedChannelCancel"
  />
</template>

<script setup lang="ts">
import { ref, watch, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { adminAPI } from '@/api/admin'
import type { Proxy as ProxyConfig, AdminGroup, AccountPlatform, AccountType, OpenAICompactMode } from '@/types'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Select from '@/components/common/Select.vue'
import OpenAIPlanTypeSelect from './OpenAIPlanTypeSelect.vue'
import { OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_EXTRA_KEY } from './openaiServiceTierBilling'
import ProxySelector from '@/components/common/ProxySelector.vue'
import GroupSelector from '@/components/common/GroupSelector.vue'
import ModelWhitelistSelector from '@/components/account/ModelWhitelistSelector.vue'
import Icon from '@/components/icons/Icon.vue'
import GrokBaseUrlPresets from '@/components/account/GrokBaseUrlPresets.vue'
import OpenAIApiKeyFirstTokenTimeoutStages from '@/components/account/OpenAIApiKeyFirstTokenTimeoutStages.vue'
import {
  buildModelMappingObject as buildModelMappingPayload,
  getPresetMappingsByPlatform
} from '@/composables/useModelWhitelist'
import {
  OPENAI_WS_MODE_CTX_POOL,
  OPENAI_WS_MODE_HTTP_BRIDGE,
  OPENAI_WS_MODE_OFF,
  OPENAI_WS_MODE_PASSTHROUGH,
  isOpenAIWSModeEnabled,
  resolveOpenAIWSModeConcurrencyHintKey
} from '@/utils/openaiWsMode'
import type { OpenAIWSMode } from '@/utils/openaiWsMode'
import {
  buildHeaderOverridesObject,
  getHeaderOverrideTemplate,
  isHeaderOverridePlatform,
  validateHeaderOverrideRows,
  HEADER_OVERRIDE_ENABLED_CREDENTIAL_KEY,
  HEADER_OVERRIDES_CREDENTIAL_KEY,
  type HeaderOverrideRow
} from '@/components/account/credentialsBuilder'
import { createStableObjectKeyResolver } from '@/utils/stableObjectKey'
import {
  type OpenAIApiKeyFirstTokenTimeoutStage,
  createDefaultOpenAIApiKeyFirstTokenTimeoutStageConfig,
  validateOpenAIApiKeyFirstTokenTimeoutStageConfig
} from '@/utils/openaiFirstTokenTimeoutStages'
interface Props {
  show: boolean
  accountIds: number[]
  selectedPlatforms: AccountPlatform[]
  selectedTypes: AccountType[]
  selectedImagePoolModes?: boolean[]
  selectedShadowModes?: boolean[]
  target?: {
    mode: 'selected' | 'filtered'
    filters?: Record<string, unknown>
    previewCount?: number
    selectedPlatforms?: AccountPlatform[]
    selectedTypes?: AccountType[]
    selectedImagePoolModes?: boolean[]
    selectedShadowModes?: boolean[]
  }
  proxies: ProxyConfig[]
  groups: AdminGroup[]
  gatewayApiKeyFirstTokenTimeoutStages?: OpenAIApiKeyFirstTokenTimeoutStage[]
  gatewayOAuthFirstTokenTimeoutStages?: OpenAIApiKeyFirstTokenTimeoutStage[]
}

const props = defineProps<Props>()
const emit = defineEmits<{
  close: []
  updated: []
}>()

const { t } = useI18n()
const appStore = useAppStore()

const cloneFirstTokenStages = (stages?: OpenAIApiKeyFirstTokenTimeoutStage[]) => ({
  stages: (stages?.length ? stages : createDefaultOpenAIApiKeyFirstTokenTimeoutStageConfig().stages)
    .map((stage, index) => ({ ...stage, stage: index + 1 }))
})
const gatewayAPIKeyFirstTokenTimeoutStages = computed(() => cloneFirstTokenStages(props.gatewayApiKeyFirstTokenTimeoutStages))
const gatewayOAuthFirstTokenTimeoutStages = computed(() => cloneFirstTokenStages(props.gatewayOAuthFirstTokenTimeoutStages))

// Platform awareness
const targetMode = computed(() => props.target?.mode ?? 'selected')
const targetPreviewCount = computed(() => props.target?.previewCount ?? props.accountIds.length)
const targetSelectedPlatforms = computed(() => props.target?.selectedPlatforms ?? props.selectedPlatforms)
const targetSelectedTypes = computed(() => props.target?.selectedTypes ?? props.selectedTypes)
const targetSelectedImagePoolModes = computed(() => props.target?.selectedImagePoolModes ?? props.selectedImagePoolModes ?? [])
const targetSelectedShadowModes = computed(() => props.target?.selectedShadowModes ?? props.selectedShadowModes ?? [])
const isMixedPlatform = computed(() => targetSelectedPlatforms.value.length > 1)
const allTargetsGrok = computed(
  () =>
    targetSelectedPlatforms.value.length > 0 &&
    targetSelectedPlatforms.value.every(platform => platform === 'grok')
)
const targetIncludesShadow = computed(() => targetSelectedShadowModes.value.includes(true))
const targetAllShadow = computed(() => targetSelectedShadowModes.value.length > 0 && targetSelectedShadowModes.value.every(Boolean))

const allOpenAIPassthroughCapable = computed(() => {
  return (
    !targetIncludesShadow.value &&
    targetSelectedPlatforms.value.length === 1 &&
    targetSelectedPlatforms.value[0] === 'openai' &&
    targetSelectedTypes.value.length > 0 &&
    targetSelectedTypes.value.every(t => t === 'oauth' || t === 'apikey')
  )
})
const allOpenAIModelFilterCapable = computed(
  () => allOpenAIPassthroughCapable.value && !targetSelectedImagePoolModes.value.includes(true)
)

const allOpenAIOAuth = computed(() => {
  return (
    !targetIncludesShadow.value &&
    targetSelectedPlatforms.value.length === 1 &&
    targetSelectedPlatforms.value[0] === 'openai' &&
    targetSelectedTypes.value.length > 0 &&
    targetSelectedTypes.value.every(t => t === 'oauth')
  )
})

const allOpenAIOAuthLike = computed(() => {
  return (
    !targetIncludesShadow.value &&
    targetSelectedPlatforms.value.length === 1 &&
    targetSelectedPlatforms.value[0] === 'openai' &&
    targetSelectedTypes.value.length > 0 &&
    targetSelectedTypes.value.every(t => t === 'oauth' || t === 'setup-token')
  )
})

const allOpenAIAPIKey = computed(() => {
  return (
    targetSelectedPlatforms.value.length === 1 &&
    targetSelectedPlatforms.value[0] === 'openai' &&
    targetSelectedTypes.value.length > 0 &&
    targetSelectedTypes.value.every(t => t === 'apikey')
  )
})

const allOpenAITextAPIKey = computed(() => (
  allOpenAIAPIKey.value &&
  !targetIncludesShadow.value &&
  !targetSelectedImagePoolModes.value.includes(true)
))

const allHeaderOverrideCapable = computed(() => {
  return (
    !targetIncludesShadow.value &&
    targetSelectedPlatforms.value.length > 0 &&
    targetSelectedPlatforms.value.every(p => isHeaderOverridePlatform(p)) &&
    targetSelectedTypes.value.length > 0 &&
    targetSelectedTypes.value.every(t => t === 'apikey')
  )
})

const allAnthropicAPIKey = computed(() => {
  return (
    targetSelectedPlatforms.value.length === 1 &&
    targetSelectedPlatforms.value[0] === 'anthropic' &&
    targetSelectedTypes.value.length > 0 &&
    targetSelectedTypes.value.every(t => t === 'apikey')
  )
})

const allZhipuApiKeys = computed(() =>
  !targetIncludesShadow.value &&
  targetSelectedPlatforms.value.length === 1 &&
  targetSelectedPlatforms.value[0] === 'zhipu' &&
  targetSelectedTypes.value.length > 0 &&
  targetSelectedTypes.value.every(t => t === 'apikey')
)

// 是否全部为 Anthropic OAuth/SetupToken（RPM 配置仅在此条件下显示）
const allAnthropicOAuthOrSetupToken = computed(() => {
  return (
    targetSelectedPlatforms.value.length === 1 &&
    targetSelectedPlatforms.value[0] === 'anthropic' &&
    targetSelectedTypes.value.every(t => t === 'oauth' || t === 'setup-token')
  )
})

const filteredPresets = computed(() => {
  if (targetSelectedPlatforms.value.length === 0) return []

  const dedupedPresets = new Map<string, ReturnType<typeof getPresetMappingsByPlatform>[number]>()
  for (const platform of targetSelectedPlatforms.value) {
    for (const preset of getPresetMappingsByPlatform(platform)) {
      const key = `${preset.from}=>${preset.to}`
      if (!dedupedPresets.has(key)) {
        dedupedPresets.set(key, preset)
      }
    }
  }

  return Array.from(dedupedPresets.values())
})

// Model mapping type
interface ModelMapping {
  from: string
  to: string
}

// State - field enable flags
const enableBaseUrl = ref(false)
const seedanceChange = ref<'unchanged' | 'enabled' | 'disabled'>('unchanged')
const videoRelayChange = ref<'unchanged' | 'enabled' | 'disabled'>('unchanged')
const relayServiceTierChange = ref<'unchanged' | 'enabled' | 'disabled'>('unchanged')
const enableModelRestriction = ref(false)
const enableCustomErrorCodes = ref(false)
const enableInterceptWarmup = ref(false)
const enableHeaderOverride = ref(false)
const enableProxy = ref(false)
const enableConcurrency = ref(false)
const enableLoadFactor = ref(false)
const enablePriority = ref(false)
const enableRateMultiplier = ref(false)
const enableStatus = ref(false)
const enableGroups = ref(false)
const enableOpenAIPassthrough = ref(false)
const enableOpenAIWSMode = ref(false)
const enableOpenAIAPIKeyWSMode = ref(false)
const enableOpenAIOAuthPreambleFlush = ref(false)
const enableOpenAIOAuthSSECommentPreflush = ref(false)
const enableOpenAIOAuthSafeTokenPlaceholder = ref(false)
const enableOpenAIOAuthFirstTokenTimeoutPlaceholder = ref(false)
const enableOpenAIAPIKeyPreambleFlush = ref(false)
const enableOpenAIAPIKeySSECommentPreflush = ref(false)
const enableOpenAIAPIKeySafeTokenPlaceholder = ref(false)
const enableOpenAIAPIKeyFirstTokenTimeoutPlaceholder = ref(false)
const enableCodexCLIOnly = ref(false)
const enableCodexCLIOnlyAllowClaudeCode = ref(false)
const enableCodexVideoReadBridge = ref(false)
type CodexVideoReadBridgeMode = 'inherit' | 'enabled' | 'disabled'
const codexVideoReadBridgeMode = ref<CodexVideoReadBridgeMode>('inherit')
const codexVideoReadBridgeModeOptions = computed(() => [
  { value: 'inherit' as CodexVideoReadBridgeMode, label: t('admin.accounts.openai.codexVideoReadBridgeInherit') },
  { value: 'enabled' as CodexVideoReadBridgeMode, label: t('admin.accounts.openai.codexVideoReadBridgeEnabled') },
  { value: 'disabled' as CodexVideoReadBridgeMode, label: t('admin.accounts.openai.codexVideoReadBridgeDisabled') }
])
const enableCodexFingerprintMode = ref(false)
const codexFingerprintMode = ref<'off' | 'device' | 'session' | 'full'>('off')
const codexFingerprintModeOptions = [
  { value: 'off', label: '关闭（透传，默认）' },
  { value: 'device', label: '设备收敛' },
  { value: 'session', label: '设备 + 会话收敛' },
  { value: 'full', label: '完全收敛' },
]
const enablePlanType = ref(false)
const planType = ref('')
const enableOpenAICompactMode = ref(false)
const enableOpenAICompactModelMapping = ref(false)
const enableAnthropicAPIKeyAuthScheme = ref(false)
const enableRpmLimit = ref(false)
const enableCodexImageGenerationBridge = ref(false)
const enableZhipuTeam = ref(false)

// State - field values
const submitting = ref(false)
const showMixedChannelWarning = ref(false)
const mixedChannelWarningMessage = ref('')
const pendingUpdatesForConfirm = ref<Record<string, unknown> | null>(null)
const baseUrl = ref('')
const modelRestrictionMode = ref<'whitelist' | 'mapping'>('whitelist')
const allowedModels = ref<string[]>([])
const modelMappings = ref<ModelMapping[]>([])
const selectedErrorCodes = ref<number[]>([])
const customErrorCodeInput = ref<number | null>(null)
const interceptWarmupRequests = ref(false)
const headerOverrideEnabled = ref(false)
const headerOverrideRows = ref<HeaderOverrideRow[]>([])
const getHeaderOverrideRowKey = createStableObjectKeyResolver<HeaderOverrideRow>('bulk-header-override-row')

const addHeaderOverrideRow = () => {
  headerOverrideRows.value.push({ name: '', value: '' })
}

const removeHeaderOverrideRow = (index: number) => {
  headerOverrideRows.value.splice(index, 1)
}

const headerOverrideTemplatePlatform = computed(() => {
  return targetSelectedPlatforms.value.length === 1 ? targetSelectedPlatforms.value[0] : null
})

const fillHeaderOverrideTemplate = () => {
  const platform = headerOverrideTemplatePlatform.value
  if (!platform) return
  const existing = new Set(
    headerOverrideRows.value.map((row) => row.name.trim().toLowerCase()).filter(Boolean)
  )
  const rows = headerOverrideRows.value.filter((row) => row.name.trim() || row.value.trim())
  for (const row of getHeaderOverrideTemplate(platform)) {
    if (!existing.has(row.name)) {
      rows.push(row)
      existing.add(row.name)
    }
  }
  headerOverrideRows.value = rows
}

const proxyId = ref<number | null>(null)
const concurrency = ref(1)
const loadFactor = ref<number | null>(null)
const priority = ref(1)
const rateMultiplier = ref(1)
const status = ref<'active' | 'inactive'>('active')
const groupIds = ref<number[]>([])
const openaiPassthroughEnabled = ref(false)
const openaiPassthroughModelFilter = ref<'unchanged' | 'enabled' | 'disabled'>('unchanged')
const openaiOAuthResponsesWebSocketV2Mode = ref<OpenAIWSMode>(OPENAI_WS_MODE_OFF)
const openaiAPIKeyResponsesWebSocketV2Mode = ref<OpenAIWSMode>(OPENAI_WS_MODE_OFF)
const openaiOAuthChatGPTPreambleFlushEnabled = ref(false)
const openaiOAuthChatGPTSSECommentPreflushEnabled = ref(false)
const openaiOAuthChatGPTSafeTokenPlaceholderEnabled = ref(false)
const openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled = ref(false)
const OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_DEFAULT_MS = 1000
const OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_MIN_MS = 1
const OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_MAX_MS = 100000
const OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_GUARD_DEFAULT_MAX_MS = 3000
const openaiOAuthChatGPTFirstTokenTimeoutPlaceholderMs = ref(OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_DEFAULT_MS)
const openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled = ref(true)
const openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMs = ref(OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_GUARD_DEFAULT_MAX_MS)
const openaiAPIKeyPreambleFlushEnabled = ref(false)
const openaiAPIKeySSECommentPreflushEnabled = ref(false)
const openaiAPIKeySafeTokenPlaceholderEnabled = ref(false)
const openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled = ref(false)
const openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled = ref(true)
const openaiAPIKeyFirstTokenTimeoutStageConfig = ref(cloneFirstTokenStages(props.gatewayApiKeyFirstTokenTimeoutStages))
const openaiOAuthFirstTokenTimeoutStageConfig = ref(cloneFirstTokenStages(props.gatewayOAuthFirstTokenTimeoutStages))
watch(openaiOAuthFirstTokenTimeoutStageConfig, config => {
  const first = config.stages[0]
  const last = config.stages[config.stages.length - 1]
  if (first) openaiOAuthChatGPTFirstTokenTimeoutPlaceholderMs.value = first.placeholder_ms ?? OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_DEFAULT_MS
  if (last) openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMs.value = last.guard_max_ms ?? OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_GUARD_DEFAULT_MAX_MS
}, { deep: true })
const codexCLIOnlyEnabled = ref(false)
const codexCLIOnlyAllowClaudeCodeEnabled = ref(false)
const openAICompactMode = ref<OpenAICompactMode>('auto')
const openAICompactModelMappings = ref<ModelMapping[]>([])
const anthropicAPIKeyAuthScheme = ref<'x_api_key' | 'authorization_bearer'>('x_api_key')
const rpmLimitEnabled = ref(false)
const bulkBaseRpm = ref<number | null>(null)
const bulkRpmStrategy = ref<'tiered' | 'sticky_exempt'>('tiered')
const bulkRpmStickyBuffer = ref<number | null>(null)
const userMsgQueueMode = ref<string | null>(null)
type CodexImageGenerationBridgeMode = 'inherit' | 'enabled' | 'disabled' | 'block'
const codexImageGenerationBridgeMode = ref<CodexImageGenerationBridgeMode>('disabled')
const zhipuOrganization = ref('')
const zhipuProject = ref('')
const codexImageGenerationBridgeOptions = computed(() => [
  {
    value: 'inherit' as const,
    label: t('admin.accounts.openai.codexImageGenerationBridgeInherit'),
    description: t('admin.accounts.openai.codexImageGenerationBridgeInheritDesc')
  },
  {
    value: 'enabled' as const,
    label: t('admin.accounts.openai.codexImageGenerationBridgeEnabled'),
    description: t('admin.accounts.openai.codexImageGenerationBridgeEnabledDesc')
  },
  {
    value: 'disabled' as const,
    label: t('admin.accounts.openai.codexImageGenerationBridgeDisabled'),
    description: t('admin.accounts.openai.codexImageGenerationBridgeDisabledDesc')
  },
  {
    value: 'block' as const,
    label: t('admin.accounts.openai.codexImageToolBlock'),
    description: t('admin.accounts.openai.codexImageToolBlockDesc')
  }
])
const umqModeOptions = computed(() => [
  { value: '', label: t('admin.accounts.quotaControl.rpmLimit.umqModeOff') },
  { value: 'throttle', label: t('admin.accounts.quotaControl.rpmLimit.umqModeThrottle') },
  { value: 'serialize', label: t('admin.accounts.quotaControl.rpmLimit.umqModeSerialize') },
])

// Common HTTP error codes
const commonErrorCodes = [
  { value: 401, label: 'Unauthorized' },
  { value: 403, label: 'Forbidden' },
  { value: 429, label: 'Rate Limit' },
  { value: 500, label: 'Server Error' },
  { value: 502, label: 'Bad Gateway' },
  { value: 503, label: 'Unavailable' },
  { value: 529, label: 'Overloaded' }
]

const statusOptions = computed(() => [
  { value: 'active', label: t('common.active') },
  { value: 'inactive', label: t('common.inactive') }
])
const isOpenAIModelRestrictionDisabled = computed(
  () =>
    allOpenAIPassthroughCapable.value &&
    enableOpenAIPassthrough.value &&
    openaiPassthroughEnabled.value &&
    openaiPassthroughModelFilter.value !== 'enabled'
)

const openAIWSModeOptions = computed(() => [
  { value: OPENAI_WS_MODE_OFF, label: t('admin.accounts.openai.wsModeOff') },
  { value: OPENAI_WS_MODE_CTX_POOL, label: t('admin.accounts.openai.wsModeCtxPool') },
  { value: OPENAI_WS_MODE_PASSTHROUGH, label: t('admin.accounts.openai.wsModePassthrough') },
  { value: OPENAI_WS_MODE_HTTP_BRIDGE, label: t('admin.accounts.openai.wsModeHttpBridge') }
])
function normalizeOpenAIFirstTokenTimeoutPlaceholderMs(value: unknown): number {
  const ms = Math.trunc(Number(value))
  if (!Number.isFinite(ms) || ms <= 0) {
    return OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_DEFAULT_MS
  }
  return Math.min(
    OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_MAX_MS,
    Math.max(OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_MIN_MS, ms)
  )
}

function normalizeOpenAIFirstTokenTimeoutPlaceholderGuardMaxMs(value: unknown): number {
  const ms = Math.trunc(Number(value))
  return Number.isSafeInteger(ms) && ms > 0
    ? ms
    : OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_GUARD_DEFAULT_MAX_MS
}

function resetOpenAIFirstTokenTimeoutPlaceholderMs(kind: 'oauth' | 'apikey') {
  if (kind === 'oauth') {
    openaiOAuthChatGPTFirstTokenTimeoutPlaceholderMs.value = OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_DEFAULT_MS
  } else {
    openaiAPIKeyFirstTokenTimeoutStageConfig.value = gatewayAPIKeyFirstTokenTimeoutStages.value
  }
}

function resetOpenAIFirstTokenTimeoutStages(kind: 'oauth' | 'apikey') {
  if (kind === 'oauth') openaiOAuthFirstTokenTimeoutStageConfig.value = gatewayOAuthFirstTokenTimeoutStages.value
  else openaiAPIKeyFirstTokenTimeoutStageConfig.value = gatewayAPIKeyFirstTokenTimeoutStages.value
}

function resetOpenAIFirstTokenTimeoutPlaceholderGuard(kind: 'oauth' | 'apikey') {
  if (kind === 'oauth') {
    openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled.value = true
    openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMs.value =
      OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_GUARD_DEFAULT_MAX_MS
  } else {
    openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled.value = true
  }
}

function toggleOpenAIFirstTokenTimeoutPlaceholder(kind: 'oauth' | 'apikey') {
  if (kind === 'oauth') {
    openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled.value =
      !openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled.value
    resetOpenAIFirstTokenTimeoutPlaceholderMs('oauth')
    resetOpenAIFirstTokenTimeoutPlaceholderGuard('oauth')
    resetOpenAIFirstTokenTimeoutStages('oauth')
  } else {
    openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value =
      !openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value
    resetOpenAIFirstTokenTimeoutPlaceholderMs('apikey')
    resetOpenAIFirstTokenTimeoutPlaceholderGuard('apikey')
  }
}
function openAIFirstTokenTimeoutPanelClass(enabled: boolean) {
  return [
    'rounded-lg border p-3 transition-colors',
    enabled
      ? 'border-amber-200 bg-amber-50/70 dark:border-amber-800 dark:bg-amber-900/20'
      : 'border-gray-200 bg-gray-50/70 dark:border-dark-600 dark:bg-dark-800/50'
  ]
}
function openAIFirstTokenTimeoutSwitchClass(enabled: boolean) {
  return [
    'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-offset-2',
    enabled ? 'bg-amber-500 shadow-sm shadow-amber-500/25 focus:ring-amber-500' : 'bg-gray-200 focus:ring-primary-500 dark:bg-dark-600'
  ]
}
const openAICompactModeOptions = computed(() => [
  { value: 'auto', label: t('admin.accounts.openai.compactModeAuto') },
  { value: 'force_on', label: t('admin.accounts.openai.compactModeForceOn') },
  { value: 'force_off', label: t('admin.accounts.openai.compactModeForceOff') }
])
const openAIWSModeConcurrencyHintKey = computed(() =>
  resolveOpenAIWSModeConcurrencyHintKey(openaiOAuthResponsesWebSocketV2Mode.value)
)
const openAIAPIKeyWSModeConcurrencyHintKey = computed(() =>
  resolveOpenAIWSModeConcurrencyHintKey(openaiAPIKeyResponsesWebSocketV2Mode.value)
)

// Model mapping helpers
const addModelMapping = () => {
  modelMappings.value.push({ from: '', to: '' })
}

const removeModelMapping = (index: number) => {
  modelMappings.value.splice(index, 1)
}

const addOpenAICompactModelMapping = () => {
  openAICompactModelMappings.value.push({ from: '', to: '' })
}

const removeOpenAICompactModelMapping = (index: number) => {
  openAICompactModelMappings.value.splice(index, 1)
}

const addPresetMapping = (from: string, to: string) => {
  const exists = modelMappings.value.some((m) => m.from === from)
  if (exists) {
    appStore.showInfo(t('admin.accounts.mappingExists', { model: from }))
    return
  }
  modelMappings.value.push({ from, to })
}

// Error code helpers
const toggleErrorCode = (code: number) => {
  const index = selectedErrorCodes.value.indexOf(code)
  if (index === -1) {
    // Adding code - check for 429/529 warning
    if (code === 429) {
      if (!confirm(t('admin.accounts.customErrorCodes429Warning'))) {
        return
      }
    } else if (code === 529) {
      if (!confirm(t('admin.accounts.customErrorCodes529Warning'))) {
        return
      }
    }
    selectedErrorCodes.value.push(code)
  } else {
    selectedErrorCodes.value.splice(index, 1)
  }
}

const addCustomErrorCode = () => {
  const code = customErrorCodeInput.value
  if (code === null || code < 100 || code > 599) {
    appStore.showError(t('admin.accounts.invalidErrorCode'))
    return
  }
  if (selectedErrorCodes.value.includes(code)) {
    appStore.showInfo(t('admin.accounts.errorCodeExists'))
    return
  }
  // Check for 429/529 warning
  if (code === 429) {
    if (!confirm(t('admin.accounts.customErrorCodes429Warning'))) {
      return
    }
  } else if (code === 529) {
    if (!confirm(t('admin.accounts.customErrorCodes529Warning'))) {
      return
    }
  }
  selectedErrorCodes.value.push(code)
  customErrorCodeInput.value = null
}

const removeErrorCode = (code: number) => {
  const index = selectedErrorCodes.value.indexOf(code)
  if (index !== -1) {
    selectedErrorCodes.value.splice(index, 1)
  }
}

const buildModelMappingObject = (): Record<string, string> | null => {
  return buildModelMappingPayload(
    modelRestrictionMode.value,
    allowedModels.value,
    modelMappings.value
  )
}

const buildOpenAICompactModelMapping = (): Record<string, string> | null => {
  return buildModelMappingPayload('mapping', [], openAICompactModelMappings.value)
}

const buildUpdatePayload = (): Record<string, unknown> | null => {
  const updates: Record<string, unknown> = {}
  const credentials: Record<string, unknown> = {}
  let credentialsChanged = false
  if (allOpenAIAPIKey.value && seedanceChange.value !== 'unchanged') {
    credentials.seedance_enabled = seedanceChange.value === 'enabled'
    credentialsChanged = true
  }
  const ensureExtra = (): Record<string, unknown> => {
    if (!updates.extra) {
      updates.extra = {}
    }
    return updates.extra as Record<string, unknown>
  }

  if (allOpenAIAPIKey.value && !targetIncludesShadow.value && videoRelayChange.value !== 'unchanged') {
    ensureExtra().codex_video_read_bridge = videoRelayChange.value === 'enabled'
  }
  if (allOpenAIAPIKey.value && !targetIncludesShadow.value && relayServiceTierChange.value !== 'unchanged') {
    ensureExtra()[OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_EXTRA_KEY] = relayServiceTierChange.value === 'enabled'
  }

  if (enableProxy.value) {
    // 后端期望 proxy_id: 0 表示清除代理，而不是 null
    updates.proxy_id = proxyId.value === null ? 0 : proxyId.value
  }

  if (enableConcurrency.value) {
    updates.concurrency = concurrency.value
  }

  if (enableLoadFactor.value) {
    // 空值/NaN/0 时发送 0（后端约定 <= 0 表示清除）
    const lf = loadFactor.value
    updates.load_factor = (lf != null && !Number.isNaN(lf) && lf > 0) ? lf : 0
  }

  if (enablePriority.value) {
    updates.priority = priority.value
  }

  if (enableRateMultiplier.value) {
    updates.rate_multiplier = rateMultiplier.value
  }

  if (enableStatus.value) {
    updates.status = status.value
  }

  if (enableGroups.value) {
    updates.group_ids = groupIds.value
  }

  if (enableBaseUrl.value) {
    const baseUrlValue = baseUrl.value.trim()
    if (baseUrlValue) {
      credentials.base_url = baseUrlValue
      credentialsChanged = true
    }
  }

  if (enableZhipuTeam.value && allZhipuApiKeys.value) {
    const organization = zhipuOrganization.value.trim()
    const project = zhipuProject.value.trim()
    if (organization) {
      credentials.zhipu_organization = organization
      if (project) credentials.zhipu_project = project
      else {
        const removeKeys = (updates.credentials_remove_keys as string[] | undefined) ?? []
        updates.credentials_remove_keys = [...removeKeys, 'zhipu_project']
      }
    } else {
      const removeKeys = (updates.credentials_remove_keys as string[] | undefined) ?? []
      updates.credentials_remove_keys = [...removeKeys, 'zhipu_organization', 'zhipu_project']
    }
    credentialsChanged = true
  }

  if (enableOpenAIPassthrough.value) {
    const extra = ensureExtra()
    extra.openai_passthrough = openaiPassthroughEnabled.value
    if (!openaiPassthroughEnabled.value) {
      extra.openai_oauth_passthrough = false
    }
  }
  if (allOpenAIModelFilterCapable.value && openaiPassthroughModelFilter.value !== 'unchanged') {
    ensureExtra().openai_passthrough_model_filter = openaiPassthroughModelFilter.value === 'enabled'
  }

  if (enableModelRestriction.value && !isOpenAIModelRestrictionDisabled.value) {
    // 统一使用 model_mapping 字段
    if (modelRestrictionMode.value === 'whitelist') {
      // 白名单模式：将模型转换为 model_mapping 格式（key=value）
      // 空白名单表示“支持所有模型”，需显式发送空对象以覆盖已有限制。
      const mapping: Record<string, string> = {}
      for (const m of allowedModels.value) {
        mapping[m] = m
      }
      credentials.model_mapping = mapping
      credentialsChanged = true
    } else {
      // 映射模式下空配置同样表示“支持所有模型”。
      const modelMapping = buildModelMappingObject()
      credentials.model_mapping = modelMapping ?? {}
      credentialsChanged = true
    }
  }

  if (enableCustomErrorCodes.value) {
    credentials.custom_error_codes_enabled = true
    credentials.custom_error_codes = [...selectedErrorCodes.value]
    credentialsChanged = true
  }

  if (enableInterceptWarmup.value) {
    credentials.intercept_warmup_requests = interceptWarmupRequests.value
    credentialsChanged = true
  }

  if (allHeaderOverrideCapable.value && enableHeaderOverride.value) {
    credentials[HEADER_OVERRIDE_ENABLED_CREDENTIAL_KEY] = headerOverrideEnabled.value
    credentials[HEADER_OVERRIDES_CREDENTIAL_KEY] = headerOverrideEnabled.value
      ? buildHeaderOverridesObject(headerOverrideRows.value)
      : {}
    credentialsChanged = true
  }

  if (enableOpenAIWSMode.value) {
    const extra = ensureExtra()
    extra.openai_oauth_responses_websockets_v2_mode = openaiOAuthResponsesWebSocketV2Mode.value
    extra.openai_oauth_responses_websockets_v2_enabled = isOpenAIWSModeEnabled(
      openaiOAuthResponsesWebSocketV2Mode.value
    )
  }

  if (enableOpenAIAPIKeyWSMode.value) {
    const extra = ensureExtra()
    extra.openai_apikey_responses_websockets_v2_mode = openaiAPIKeyResponsesWebSocketV2Mode.value
    extra.openai_apikey_responses_websockets_v2_enabled = isOpenAIWSModeEnabled(
      openaiAPIKeyResponsesWebSocketV2Mode.value
    )
  }

  if (enableOpenAIOAuthPreambleFlush.value) {
    const extra = ensureExtra()
    extra.openai_oauth_chatgpt_preamble_flush_enabled = openaiOAuthChatGPTPreambleFlushEnabled.value
  }

  if (enableOpenAIOAuthSSECommentPreflush.value) {
    const extra = ensureExtra()
    extra.openai_oauth_chatgpt_sse_comment_preflush_enabled = openaiOAuthChatGPTSSECommentPreflushEnabled.value
  }

  if (enableOpenAIOAuthSafeTokenPlaceholder.value) {
    const extra = ensureExtra()
    extra.openai_oauth_chatgpt_safe_token_placeholder_enabled = openaiOAuthChatGPTSafeTokenPlaceholderEnabled.value
  }

  if (enableOpenAIOAuthFirstTokenTimeoutPlaceholder.value) {
    const extra = ensureExtra()
    const firstTokenStage = openaiOAuthFirstTokenTimeoutStageConfig.value.stages[0]
    extra.openai_oauth_chatgpt_first_token_timeout_placeholder_enabled =
      openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled.value
    if (openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled.value) {
      extra.openai_oauth_chatgpt_first_token_timeout_placeholder_ms =
        normalizeOpenAIFirstTokenTimeoutPlaceholderMs(firstTokenStage.placeholder_ms)
      extra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_enabled =
        openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled.value
      if (openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled.value) {
        extra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms =
          normalizeOpenAIFirstTokenTimeoutPlaceholderGuardMaxMs(
            firstTokenStage.guard_max_ms
          )
        extra.openai_oauth_chatgpt_first_token_timeout_placeholder_stages = openaiOAuthFirstTokenTimeoutStageConfig.value.stages.map((stage, index) => ({ ...stage, stage: index + 1 }))
      } else {
        const removeKeys = (updates.extra_remove_keys as string[] | undefined) ?? []
        updates.extra_remove_keys = [
          ...removeKeys,
          'openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms'
        ]
        updates.extra_remove_keys = [
          ...((updates.extra_remove_keys as string[] | undefined) ?? []),
          'openai_oauth_chatgpt_first_token_timeout_placeholder_stages'
        ]
      }
    } else {
      const removeKeys = (updates.extra_remove_keys as string[] | undefined) ?? []
      updates.extra_remove_keys = [
        ...removeKeys,
        'openai_oauth_chatgpt_first_token_timeout_placeholder_enabled',
        'openai_oauth_chatgpt_first_token_timeout_placeholder_ms',
        'openai_oauth_chatgpt_first_token_timeout_placeholder_guard_enabled',
        'openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms',
        'openai_oauth_chatgpt_first_token_timeout_placeholder_stages',
        'openai_oauth_chatgpt_first_token_timeout_placeholder_use_gateway_default'
      ]
    }
  }

  if (allOpenAITextAPIKey.value && enableOpenAIAPIKeyPreambleFlush.value) {
    const extra = ensureExtra()
    extra.openai_apikey_preamble_flush_enabled = openaiAPIKeyPreambleFlushEnabled.value
  }

  if (allOpenAITextAPIKey.value && enableOpenAIAPIKeySSECommentPreflush.value) {
    const extra = ensureExtra()
    extra.openai_apikey_sse_comment_preflush_enabled = openaiAPIKeySSECommentPreflushEnabled.value
  }

  if (allOpenAITextAPIKey.value && enableOpenAIAPIKeySafeTokenPlaceholder.value) {
    const extra = ensureExtra()
    extra.openai_apikey_safe_token_placeholder_enabled = openaiAPIKeySafeTokenPlaceholderEnabled.value
  }

  if (allOpenAITextAPIKey.value && enableOpenAIAPIKeyFirstTokenTimeoutPlaceholder.value) {
    const extra = ensureExtra()
    extra.openai_apikey_first_token_timeout_placeholder_enabled =
      openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value
    if (openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value) {
      const stages = openaiAPIKeyFirstTokenTimeoutStageConfig.value.stages.map((stage, index) => ({
        ...stage,
        stage: index + 1
      }))
      const firstStage = stages[0]
      extra.openai_apikey_first_token_timeout_placeholder_ms = firstStage.placeholder_ms
      extra.openai_apikey_first_token_timeout_placeholder_guard_enabled =
        openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled.value
      if (openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled.value) {
        extra.openai_apikey_first_token_timeout_placeholder_guard_max_ms = firstStage.guard_max_ms
        extra.openai_apikey_first_token_timeout_placeholder_stages = stages
      } else {
        const removeKeys = (updates.extra_remove_keys as string[] | undefined) ?? []
        updates.extra_remove_keys = [
          ...removeKeys,
          'openai_apikey_first_token_timeout_placeholder_guard_max_ms',
          'openai_apikey_first_token_timeout_placeholder_stages',
          'openai_apikey_first_token_timeout_placeholder_use_gateway_default'
        ]
      }
    } else {
      const removeKeys = (updates.extra_remove_keys as string[] | undefined) ?? []
      updates.extra_remove_keys = [
        ...removeKeys,
        'openai_apikey_first_token_timeout_placeholder_ms',
        'openai_apikey_first_token_timeout_placeholder_guard_enabled',
        'openai_apikey_first_token_timeout_placeholder_guard_max_ms',
        'openai_apikey_first_token_timeout_placeholder_stages',
        'openai_apikey_first_token_timeout_placeholder_use_gateway_default'
      ]
    }
  }

  if (enableCodexCLIOnly.value) {
    const extra = ensureExtra()
    extra.codex_cli_only = codexCLIOnlyEnabled.value
  }

  if (enableCodexVideoReadBridge.value && allOpenAIOAuth.value && !targetIncludesShadow.value) {
    const extra = ensureExtra()
    // JSONB merge cannot remove historical aliases. Explicit null stops legacy
    // keys from reviving an account override after returning to inherit mode.
    extra.codex_video_read_bridge_enabled = null
    extra.codex_video_read_bridge = codexVideoReadBridgeMode.value === 'enabled'
      ? true
      : codexVideoReadBridgeMode.value === 'disabled' ? false : null
  }

  if (enableCodexFingerprintMode.value && allOpenAIOAuthLike.value) {
    if (codexFingerprintMode.value === 'off') {
      const removeKeys = (updates.extra_remove_keys as string[] | undefined) ?? []
      updates.extra_remove_keys = [...removeKeys, 'codex_fingerprint_mode']
    } else {
      const extra = ensureExtra()
      extra.codex_fingerprint_mode = codexFingerprintMode.value
    }
  }

  if (enablePlanType.value) {
    if (planType.value) {
      credentials.plan_type = planType.value
      credentialsChanged = true
    } else {
      const removeKeys = (updates.credentials_remove_keys as string[] | undefined) ?? []
      updates.credentials_remove_keys = [...removeKeys, 'plan_type']
      credentialsChanged = true
    }
  }

  if (enableCodexCLIOnlyAllowClaudeCode.value) {
    const extra = ensureExtra()
    extra.codex_cli_only_allowed_clients = codexCLIOnlyAllowClaudeCodeEnabled.value ? ['claude_code'] : []
  }

  if (enableOpenAICompactMode.value) {
    const extra = ensureExtra()
    extra.openai_compact_mode = openAICompactMode.value
  }

  if (enableOpenAICompactModelMapping.value) {
    credentials.compact_model_mapping = buildOpenAICompactModelMapping() ?? {}
    credentialsChanged = true
  }

  if (enableAnthropicAPIKeyAuthScheme.value) {
    const extra = ensureExtra()
    if (anthropicAPIKeyAuthScheme.value === 'authorization_bearer') {
      extra.anthropic_apikey_auth_scheme = 'authorization_bearer'
    } else {
      const removeKeys = (updates.extra_remove_keys as string[] | undefined) ?? []
      updates.extra_remove_keys = [
        ...removeKeys,
        'anthropic_apikey_auth_scheme'
      ]
    }
  }

  if (enableCodexImageGenerationBridge.value) {
    const extra = ensureExtra()
    const removeKeys = (updates.extra_remove_keys as string[] | undefined) ?? []
    switch (codexImageGenerationBridgeMode.value) {
      case 'inherit':
        updates.extra_remove_keys = [
          ...removeKeys,
          'codex_image_generation_bridge',
          'codex_image_generation_bridge_enabled',
          'codex_image_generation_explicit_tool_policy'
        ]
        break
      case 'block':
        extra.codex_image_generation_explicit_tool_policy = 'strip'
        updates.extra_remove_keys = [
          ...removeKeys,
          'codex_image_generation_bridge',
          'codex_image_generation_bridge_enabled'
        ]
        break
      default:
        extra.codex_image_generation_bridge = codexImageGenerationBridgeMode.value === 'enabled'
        updates.extra_remove_keys = [
          ...removeKeys,
          'codex_image_generation_bridge_enabled',
          'codex_image_generation_explicit_tool_policy'
        ]
    }
  }

  // RPM limit settings (写入 extra 字段)
  if (enableRpmLimit.value) {
    const extra = ensureExtra()
    if (rpmLimitEnabled.value && bulkBaseRpm.value != null && bulkBaseRpm.value > 0) {
      extra.base_rpm = bulkBaseRpm.value
      extra.rpm_strategy = bulkRpmStrategy.value
      if (bulkRpmStickyBuffer.value != null && bulkRpmStickyBuffer.value > 0) {
        extra.rpm_sticky_buffer = bulkRpmStickyBuffer.value
      }
    } else {
      // 关闭 RPM 限制 - 设置 base_rpm 为 0，并用空值覆盖关联字段
      // 后端使用 JSONB || merge 语义，不会删除已有 key，
      // 所以必须显式发送空值来重置（后端读取时会 fallback 到默认值）
      extra.base_rpm = 0
      extra.rpm_strategy = ''
      extra.rpm_sticky_buffer = 0
    }
    updates.extra = extra
  }

  // UMQ mode（独立于 RPM 保存）
  if (userMsgQueueMode.value !== null) {
    const umqExtra = ensureExtra()
    umqExtra.user_msg_queue_mode = userMsgQueueMode.value  // '' = 清除账号级覆盖
    umqExtra.user_msg_queue_enabled = false  // 清理旧字段（JSONB merge）
  }

  if (credentialsChanged) {
    updates.credentials = credentials
  }

  return Object.keys(updates).length > 0 ? updates : null
}

const mixedChannelConfirmed = ref(false)

// 是否需要预检查：改了分组 + 全是单一的 antigravity 或 anthropic 平台
// 多平台混合的情况由 submitBulkUpdate 的 409 catch 兜底
const canPreCheck = () =>
  enableGroups.value &&
  groupIds.value.length > 0 &&
  targetSelectedPlatforms.value.length === 1 &&
  (targetSelectedPlatforms.value[0] === 'antigravity' || targetSelectedPlatforms.value[0] === 'anthropic')

const handleClose = () => {
  showMixedChannelWarning.value = false
  mixedChannelWarningMessage.value = ''
  pendingUpdatesForConfirm.value = null
  mixedChannelConfirmed.value = false
  emit('close')
}

// 预检查：提交前调接口检测，有风险就弹窗阻止，返回 false 表示需要用户确认
const preCheckMixedChannelRisk = async (built: Record<string, unknown>): Promise<boolean> => {
  if (!canPreCheck()) return true
  if (mixedChannelConfirmed.value) return true

  try {
    const result = await adminAPI.accounts.checkMixedChannelRisk({
      platform: targetSelectedPlatforms.value[0],
      group_ids: groupIds.value
    })
    if (!result.has_risk) return true

    pendingUpdatesForConfirm.value = built
    mixedChannelWarningMessage.value = result.message || t('admin.accounts.bulkEdit.failed')
    showMixedChannelWarning.value = true
    return false
  } catch (error: any) {
    appStore.showError(error.message || t('admin.accounts.bulkEdit.failed'))
    return false
  }
}

const handleSubmit = async () => {
  if (targetMode.value === 'selected' && props.accountIds.length === 0) {
    appStore.showError(t('admin.accounts.bulkEdit.noSelection'))
    return
  }

  const hasAnyFieldEnabled =
    enableBaseUrl.value ||
    enableOpenAIPassthrough.value ||
    (allOpenAIModelFilterCapable.value && openaiPassthroughModelFilter.value !== 'unchanged') ||
    enableModelRestriction.value ||
    enableCustomErrorCodes.value ||
    enableInterceptWarmup.value ||
    (allHeaderOverrideCapable.value && enableHeaderOverride.value) ||
    enableProxy.value ||
    enableConcurrency.value ||
    enableLoadFactor.value ||
    enablePriority.value ||
    enableRateMultiplier.value ||
    enableStatus.value ||
    enableGroups.value ||
    enableOpenAIWSMode.value ||
    enableOpenAIAPIKeyWSMode.value ||
    enableOpenAIOAuthPreambleFlush.value ||
    enableOpenAIOAuthSSECommentPreflush.value ||
    enableOpenAIOAuthSafeTokenPlaceholder.value ||
    enableOpenAIOAuthFirstTokenTimeoutPlaceholder.value ||
    (allOpenAITextAPIKey.value && enableOpenAIAPIKeyPreambleFlush.value) ||
    (allOpenAITextAPIKey.value && enableOpenAIAPIKeySSECommentPreflush.value) ||
    (allOpenAITextAPIKey.value && enableOpenAIAPIKeySafeTokenPlaceholder.value) ||
    (allOpenAITextAPIKey.value && enableOpenAIAPIKeyFirstTokenTimeoutPlaceholder.value) ||
    enableCodexCLIOnly.value ||
    (enableCodexVideoReadBridge.value && allOpenAIOAuth.value && !targetIncludesShadow.value) ||
    enableCodexCLIOnlyAllowClaudeCode.value ||
    enableCodexFingerprintMode.value ||
    enablePlanType.value ||
    enableOpenAICompactMode.value ||
    enableOpenAICompactModelMapping.value ||
    enableAnthropicAPIKeyAuthScheme.value ||
    enableCodexImageGenerationBridge.value ||
    (allOpenAIAPIKey.value && !targetIncludesShadow.value && videoRelayChange.value !== 'unchanged') ||
    (allOpenAIAPIKey.value && !targetIncludesShadow.value && relayServiceTierChange.value !== 'unchanged') ||
    enableZhipuTeam.value ||
    enableRpmLimit.value ||
    userMsgQueueMode.value !== null

  if (!hasAnyFieldEnabled) {
    appStore.showError(t('admin.accounts.bulkEdit.noFieldsSelected'))
    return
  }

  if (allHeaderOverrideCapable.value && enableHeaderOverride.value && headerOverrideEnabled.value) {
    if (!headerOverrideRows.value.some((row) => row.name.trim())) {
      appStore.showError(t('admin.accounts.headerOverride.bulkEmptyRows'))
      return
    }
    const headerError = validateHeaderOverrideRows(headerOverrideRows.value)
    if (headerError) {
      appStore.showError(t(`admin.accounts.headerOverride.${headerError}`))
      return
    }
  }

  if (
    allOpenAITextAPIKey.value &&
    enableOpenAIAPIKeyFirstTokenTimeoutPlaceholder.value &&
    openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value &&
    openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled.value
  ) {
    const stageError = validateOpenAIApiKeyFirstTokenTimeoutStageConfig(
      openaiAPIKeyFirstTokenTimeoutStageConfig.value,
      (key, params) => t(key, params ?? {})
    )
    if (stageError) {
      appStore.showError(stageError)
      return
    }
  }

  const built = buildUpdatePayload()
  if (!built) {
    appStore.showError(t('admin.accounts.bulkEdit.noFieldsSelected'))
    return
  }

  const canContinue = await preCheckMixedChannelRisk(built)
  if (!canContinue) return

  await submitBulkUpdate(built)
}

const submitBulkUpdate = async (baseUpdates: Record<string, unknown>) => {
  // 无论是预检查确认还是 409 兜底确认，只要 mixedChannelConfirmed 为 true 就带上 flag
  const updates = mixedChannelConfirmed.value
    ? { ...baseUpdates, confirm_mixed_channel_risk: true }
    : baseUpdates

  submitting.value = true

  try {
    const res = targetMode.value === 'filtered' && props.target?.filters
      ? await adminAPI.accounts.bulkUpdate({
        filters: props.target.filters,
        ...updates
      })
      : await adminAPI.accounts.bulkUpdate(props.accountIds, updates)
    const success = res.success || 0
    const failed = res.failed || 0

    if (success > 0 && failed === 0) {
      appStore.showSuccess(t('admin.accounts.bulkEdit.success', { count: success }))
    } else if (success > 0) {
      appStore.showError(t('admin.accounts.bulkEdit.partialSuccess', { success, failed }))
    } else {
      appStore.showError(t('admin.accounts.bulkEdit.failed'))
    }

    if (success > 0) {
      pendingUpdatesForConfirm.value = null
      emit('updated')
      handleClose()
    }
  } catch (error: any) {
    // 兜底：多平台混合场景下，预检查跳过，由后端 409 触发确认框
    if (error.status === 409 && error.error === 'mixed_channel_warning') {
      pendingUpdatesForConfirm.value = baseUpdates
      mixedChannelWarningMessage.value = error.message
      showMixedChannelWarning.value = true
    } else {
      appStore.showError(error.message || t('admin.accounts.bulkEdit.failed'))
      console.error('Error bulk updating accounts:', error)
    }
  } finally {
    submitting.value = false
  }
}

const handleMixedChannelConfirm = async () => {
  showMixedChannelWarning.value = false
  mixedChannelConfirmed.value = true
  if (pendingUpdatesForConfirm.value) {
    await submitBulkUpdate(pendingUpdatesForConfirm.value)
  }
}

const handleMixedChannelCancel = () => {
  showMixedChannelWarning.value = false
  pendingUpdatesForConfirm.value = null
}

// Reset form when modal closes
watch(
  () => props.show,
  (newShow) => {
    if (!newShow) {
      // Reset all enable flags
      enableBaseUrl.value = false
      enableModelRestriction.value = false
      enableCustomErrorCodes.value = false
      enableInterceptWarmup.value = false
      enableHeaderOverride.value = false
      enableProxy.value = false
      enableConcurrency.value = false
      enableLoadFactor.value = false
      enablePriority.value = false
      seedanceChange.value = 'unchanged'
      enableRateMultiplier.value = false
      enableStatus.value = false
      enableGroups.value = false
      enableOpenAIPassthrough.value = false
      videoRelayChange.value = 'unchanged'
      relayServiceTierChange.value = 'unchanged'
      enableOpenAIWSMode.value = false
      enableOpenAIAPIKeyWSMode.value = false
      enableOpenAIOAuthPreambleFlush.value = false
      enableOpenAIOAuthSSECommentPreflush.value = false
      enableOpenAIOAuthSafeTokenPlaceholder.value = false
      enableOpenAIOAuthFirstTokenTimeoutPlaceholder.value = false
      enableOpenAIAPIKeyPreambleFlush.value = false
      enableOpenAIAPIKeySSECommentPreflush.value = false
      enableOpenAIAPIKeySafeTokenPlaceholder.value = false
      enableOpenAIAPIKeyFirstTokenTimeoutPlaceholder.value = false
      enableCodexCLIOnly.value = false
      enableCodexVideoReadBridge.value = false
      enableCodexCLIOnlyAllowClaudeCode.value = false
      enableCodexFingerprintMode.value = false
      enablePlanType.value = false
      enableOpenAICompactMode.value = false
      enableOpenAICompactModelMapping.value = false
      enableAnthropicAPIKeyAuthScheme.value = false
      enableCodexImageGenerationBridge.value = false
      enableZhipuTeam.value = false
      enableRpmLimit.value = false

      // Reset all values
      baseUrl.value = ''
      openaiPassthroughEnabled.value = false
      openaiPassthroughModelFilter.value = 'unchanged'
      modelRestrictionMode.value = 'whitelist'
      allowedModels.value = []
      modelMappings.value = []
      selectedErrorCodes.value = []
      customErrorCodeInput.value = null
      interceptWarmupRequests.value = false
      headerOverrideEnabled.value = false
      headerOverrideRows.value = []
      proxyId.value = null
      concurrency.value = 1
      loadFactor.value = null
      priority.value = 1
      rateMultiplier.value = 1
      status.value = 'active'
      groupIds.value = []
      openaiOAuthResponsesWebSocketV2Mode.value = OPENAI_WS_MODE_OFF
      openaiAPIKeyResponsesWebSocketV2Mode.value = OPENAI_WS_MODE_OFF
      openaiOAuthChatGPTPreambleFlushEnabled.value = false
      openaiOAuthChatGPTSSECommentPreflushEnabled.value = false
      openaiOAuthChatGPTSafeTokenPlaceholderEnabled.value = false
      openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled.value = false
      resetOpenAIFirstTokenTimeoutPlaceholderMs('oauth')
      resetOpenAIFirstTokenTimeoutPlaceholderGuard('oauth')
      resetOpenAIFirstTokenTimeoutStages('oauth')
      resetOpenAIFirstTokenTimeoutStages('apikey')
      openaiAPIKeyPreambleFlushEnabled.value = false
      openaiAPIKeySSECommentPreflushEnabled.value = false
      openaiAPIKeySafeTokenPlaceholderEnabled.value = false
      openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value = false
      resetOpenAIFirstTokenTimeoutPlaceholderMs('apikey')
      resetOpenAIFirstTokenTimeoutPlaceholderGuard('apikey')
      codexCLIOnlyEnabled.value = false
      codexVideoReadBridgeMode.value = 'inherit'
      codexCLIOnlyAllowClaudeCodeEnabled.value = false
      codexFingerprintMode.value = 'off'
      planType.value = ''
      openAICompactMode.value = 'auto'
      openAICompactModelMappings.value = []
      anthropicAPIKeyAuthScheme.value = 'x_api_key'
      rpmLimitEnabled.value = false
      bulkBaseRpm.value = null
      bulkRpmStrategy.value = 'tiered'
      bulkRpmStickyBuffer.value = null
      userMsgQueueMode.value = null
      codexImageGenerationBridgeMode.value = 'disabled'
      zhipuOrganization.value = ''
      zhipuProject.value = ''

      // Reset mixed channel warning state
      showMixedChannelWarning.value = false
      mixedChannelWarningMessage.value = ''
      pendingUpdatesForConfirm.value = null
      mixedChannelConfirmed.value = false
    }
  }
)

watch(allAnthropicAPIKey, (enabled) => {
  if (!enabled) {
    enableAnthropicAPIKeyAuthScheme.value = false
    anthropicAPIKeyAuthScheme.value = 'x_api_key'
  }
})
</script>
