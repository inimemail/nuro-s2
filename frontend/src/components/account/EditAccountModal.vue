<template>
  <BaseDialog
    :show="show"
    :title="t('admin.accounts.editAccount')"
    width="wide"
    @close="handleClose"
  >
    <form
      v-if="account"
      id="edit-account-form"
      @submit.prevent="handleSubmit"
      class="space-y-5"
    >
      <div>
        <label class="input-label">{{ t('common.name') }}</label>
        <input v-model="form.name" type="text" required class="input" data-tour="edit-account-form-name" />
      </div>
      <div>
        <label class="input-label">{{ t('admin.accounts.notes') }}</label>
        <textarea
          v-model="form.notes"
          rows="3"
          class="input"
          :placeholder="t('admin.accounts.notesPlaceholder')"
        ></textarea>
        <p class="input-hint">{{ t('admin.accounts.notesHint') }}</p>
      </div>
      <UpstreamGroupPreviewControl
        v-if="show && account.type === 'apikey' && !isSparkShadowAccount && !isImagePoolModeAccount(account) && !getAdditionalProvider(account.platform)"
        :key="getUpstreamGroupPreviewKey(account)"
        :account-id="account.id"
        :read-on-open="readUpstreamGroupOnOpen"
        :name="form.name"
        :notes="form.notes"
        :disabled="upstreamGroupPreviewDisabled"
        @fill="(field, value) => { if (!upstreamGroupPreviewDisabled) form[field] = value }"
      />

      <div v-if="showUpstreamBillingProbeConfig && (upstreamBillingAutoProbeEnabled || upstreamGroupSyncEnabled) && !isImagePoolModeAccount(account)" class="flex items-start justify-between gap-4 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
        <div>
          <p class="input-label mb-0">{{ t('admin.accounts.upstreamBilling.autoSyncGroup') }}</p>
          <p class="input-hint">{{ t('admin.accounts.upstreamBilling.autoSyncGroupHint') }}</p>
        </div>
        <Toggle v-model="upstreamGroupSyncEnabled" :disabled="!upstreamBillingAutoProbeEnabled && !upstreamGroupSyncEnabled" :aria-label="t('admin.accounts.upstreamBilling.autoSyncGroup')" />
      </div>

      <!-- API Key fields (only for apikey type) -->
      <div v-if="account.type === 'apikey'" class="space-y-4">
        <ProviderConnectionFields v-if="getAdditionalProvider(account.platform)" :platform="account.platform" v-model="additionalConnection" />
        <GeminiCacheCapabilityFields v-if="account.platform === 'gemini'" v-model:enabled="geminiCacheEnabled" v-model:ttl="geminiCacheTTL" :base-url="editBaseUrl" :pool="poolModeEnabled" />
        <div v-if="!getAdditionalProvider(account.platform) && (!isCNProvider || cnApiMode !== 'adaptive')">
          <label class="input-label">{{ t('admin.accounts.baseUrl') }}</label>
          <input
            v-model="editBaseUrl"
            type="text"
            class="input"
            @input="syncCNChatBaseUrl"
            :placeholder="
              getAdditionalProvider(account.platform)?.baseURL ?? (account.platform === 'openai'
                ? 'https://api.openai.com'
                : account.platform === 'gemini'
                  ? 'https://generativelanguage.googleapis.com'
                  : account.platform === 'antigravity'
                    ? 'https://cloudcode-pa.googleapis.com'
                    : account.platform === 'grok'
                      ? 'https://api.x.ai/v1'
                      : account.platform === 'kimi'
                        ? 'https://api.moonshot.cn/v1'
                        : account.platform === 'zhipu'
                          ? 'https://open.bigmodel.cn/api/paas/v4'
                          : account.platform === 'deepseek'
                            ? cnApiMode === 'responses' ? 'https://api.deepseek.com' : 'https://api.deepseek.com/v1'
                            : account.platform === 'minimax'
                              ? 'https://api.minimaxi.com/v1'
                            : account.platform === 'typesafe'
                              ? 'https://api.typesafe.ai'
                            : 'https://api.anthropic.com')
            "
          />
          <p class="input-hint">{{ baseUrlHint }}</p>
          <GrokBaseUrlPresets
            v-if="account.platform === 'grok'"
            class="mt-2"
            @select="editBaseUrl = $event"
          />
          <div v-if="isCNProvider" class="mt-3">
            <p class="mb-2 text-xs font-medium text-gray-600 dark:text-gray-300">{{ t('admin.accounts.cnProviders.presets') }}</p>
            <div class="grid gap-2 sm:grid-cols-2">
              <button
                v-for="preset in cnBaseUrlPresets"
                :key="preset.url"
                type="button"
                class="rounded-lg border px-3 py-2 text-left transition-colors"
                :class="editBaseUrl === preset.url
                  ? 'border-sky-500 bg-sky-50 text-sky-700 dark:border-sky-400 dark:bg-sky-900/20 dark:text-sky-300'
                  : 'border-gray-200 text-gray-600 hover:border-sky-300 hover:bg-gray-50 dark:border-dark-600 dark:text-gray-300 dark:hover:border-sky-700 dark:hover:bg-dark-700'"
                @click="selectCNBaseUrlPreset(preset.url)"
              >
                <span class="block text-xs font-medium">{{ preset.label }}</span>
                <span class="mt-0.5 block truncate text-[11px] opacity-75">{{ preset.url }}</span>
              </button>
            </div>
          </div>
        </div>
        <div v-if="isCNProvider && cnApiMode === 'adaptive'" class="rounded-lg border border-sky-200 bg-sky-50/70 p-3 dark:border-sky-800/50 dark:bg-sky-900/10">
          <div class="mb-2 flex items-center gap-2 text-xs font-semibold text-sky-800 dark:text-sky-200"><Icon name="swap" size="sm" />{{ t('admin.accounts.cnProviders.adaptiveEndpoints', '自适应协议端点') }}</div>
          <p class="mb-3 text-xs leading-5 text-sky-700/80 dark:text-sky-300/80">{{ t('admin.accounts.cnProviders.adaptiveEndpointsDesc', '根据下游请求协议选择对应端点，未填写时使用供应商默认地址。') }}</p>
          <div class="grid gap-3 sm:grid-cols-2">
            <label v-for="option in cnAdaptiveProtocolOptions" :key="option.value" class="min-w-0">
              <span class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-300">{{ option.label }}</span>
              <div class="flex items-center gap-2">
                <input v-model="adaptiveBaseUrls[option.value]" @input="markAdaptiveUrlOverride(option.value)" type="url" class="input min-w-0 flex-1 text-sm" :placeholder="option.url" :data-testid="`cn-adaptive-base-url-${option.value}`" />
                <button v-if="adaptiveBaseUrlOverrides[option.value]" type="button" class="shrink-0 rounded-md border border-sky-200 px-2 py-1 text-[11px] font-medium text-sky-700 hover:bg-sky-100 dark:border-sky-800 dark:text-sky-300 dark:hover:bg-sky-900/30" title="恢复主 URL 联动" @click="restoreAdaptiveUrlLink(option.value, option.url)">联动</button>
              </div>
            </label>
          </div>
        </div>
        <OpenCodeGoUsageCell v-if="show && account.platform === 'opencode_go' && openCodeMode === 'go'" :account="account" expanded />
        <label v-if="account.platform === 'gemini' && isOfficialGeminiBaseURL(editBaseUrl)" class="block">
          <span class="input-label">{{ t('admin.accounts.gemini.tier.label') }}</span>
          <select v-model="editGeminiAIStudioTier" class="input" @change="geminiAIStudioTierChanged = true">
            <option value="aistudio_free">{{ t('admin.accounts.gemini.tier.aiStudio.free') }}</option>
            <option value="aistudio_paid">{{ t('admin.accounts.gemini.tier.aiStudio.paid') }}</option>
          </select>
          <span class="input-hint">{{ t('admin.accounts.gemini.tier.aiStudioHint') }}</span>
        </label>
        <div v-if="isCNProvider" class="space-y-4 border-t border-gray-200 pt-4 dark:border-dark-600">
          <OpenCodeSettings v-if="account?.platform === 'opencode_go'" :mode="openCodeMode" v-model:rules="openCodeRules" :adaptive="cnApiMode === 'adaptive'" @update:mode="selectOpenCodeMode" />
          <div v-else>
            <label class="input-label">{{ t('admin.accounts.accountType') }}</label>
            <div class="mt-2 grid gap-3 sm:grid-cols-2" data-testid="cn-account-type-options">
              <button
                type="button"
                data-testid="cn-billing-payg"
                :aria-pressed="cnBillingMode === 'payg'"
                @click="selectCNBillingMode('payg')"
                :class="cnBillingMode === 'payg' ? cnOptionClass('sky') : cnOptionClass('gray')"
              >
                <div :class="cnIconClass(cnBillingMode === 'payg', 'sky')"><Icon name="key" size="sm" /></div>
                <div class="min-w-0"><span class="block text-sm font-medium text-gray-900 dark:text-white">{{ t('admin.accounts.cnProviders.payg') }}</span><span class="mt-0.5 block text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.accounts.cnProviders.paygDesc') }}</span></div>
              </button>
              <button
                v-if="cnBillingPlanSupported"
                type="button"
                data-testid="cn-billing-coding-plan"
                :aria-pressed="cnBillingMode === 'coding_plan'"
                @click="selectCNBillingMode('coding_plan')"
                :class="cnBillingMode === 'coding_plan' ? cnOptionClass('violet') : cnOptionClass('gray')"
              >
                <div :class="cnIconClass(cnBillingMode === 'coding_plan', 'violet')"><Icon name="sparkles" size="sm" /></div>
                <div class="min-w-0"><span class="block text-sm font-medium text-gray-900 dark:text-white">{{ t('admin.accounts.cnProviders.codingPlan') }}</span><span class="mt-0.5 block text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.accounts.cnProviders.codingPlanDesc') }}</span></div>
              </button>
            </div>
          </div>
          <div>
            <label class="input-label">{{ t('admin.accounts.cnProviders.apiProtocol') }}</label>
            <div class="mt-2 grid gap-3 sm:grid-cols-2 lg:grid-cols-3" data-testid="cn-api-protocol-options">
              <button
                v-for="option in cnApiProtocolOptions"
                :key="option.value"
                type="button"
                :data-testid="`cn-protocol-${option.value}`"
                :aria-pressed="cnApiMode === option.value"
                @click="selectCNApiMode(option.value)"
                :class="cnApiMode === option.value ? cnOptionClass(option.value === 'chat_completions' ? 'sky' : option.value === 'responses' ? 'emerald' : 'orange') : cnOptionClass('gray')"
              >
                <div :class="cnIconClass(cnApiMode === option.value, option.value === 'chat_completions' ? 'sky' : option.value === 'responses' ? 'emerald' : 'orange')"><Icon :name="option.value === 'anthropic' ? 'sparkles' : option.value === 'adaptive' ? 'swap' : 'terminal'" size="sm" /></div>
                <div class="min-w-0"><span class="block text-sm font-medium text-gray-900 dark:text-white">{{ option.label }}</span><span class="mt-0.5 block text-xs leading-5 text-gray-500 dark:text-gray-400">{{ option.description }}</span></div>
              </button>
            </div>
          </div>
        </div>
        <p v-if="account.platform === 'minimax' && cnBillingMode === 'coding_plan'" class="mt-3 flex items-start gap-2 rounded-lg border border-sky-200 bg-sky-50/70 px-3 py-2 text-xs leading-5 text-sky-800 dark:border-sky-800/60 dark:bg-sky-900/20 dark:text-sky-200">
          <Icon name="link" size="sm" class="mt-0.5 shrink-0" />
          <span class="min-w-0 break-words">{{ t('quotaDisplay.miniMaxRegion') }}</span>
        </p>
        <div v-if="account.platform === 'zhipu' && cnBillingMode === 'coding_plan'" class="rounded-lg border border-violet-200 bg-violet-50/60 p-3 dark:border-violet-800/50 dark:bg-violet-900/10">
          <div class="flex items-center gap-2"><label class="input-label mb-0">{{ t('admin.accounts.cnProviders.zhipuTeam.title') }}</label><HelpTooltip trigger="click" width-class="w-80"><p class="mb-1 font-medium">{{ t('admin.accounts.cnProviders.zhipuTeam.help.title') }}</p><ol class="list-decimal space-y-1 pl-4"><li>{{ t('admin.accounts.cnProviders.zhipuTeam.help.step1') }}</li><li>{{ t('admin.accounts.cnProviders.zhipuTeam.help.step2') }}</li><li>{{ t('admin.accounts.cnProviders.zhipuTeam.help.step3') }}</li><li>{{ t('admin.accounts.cnProviders.zhipuTeam.help.step4') }}</li></ol><p class="mt-2 break-all rounded bg-black/10 p-1.5 font-mono text-[11px]">{{ t('admin.accounts.cnProviders.zhipuTeam.help.example') }}</p></HelpTooltip></div>
          <div class="mt-2 grid gap-3 sm:grid-cols-2"><label class="min-w-0"><span class="input-label">{{ t('admin.accounts.cnProviders.zhipuTeam.organization') }}</span><input v-model="editZhipuOrganization" class="input" type="text" :placeholder="t('admin.accounts.cnProviders.zhipuTeam.organizationPlaceholder')" /></label><label class="min-w-0"><span class="input-label">{{ t('admin.accounts.cnProviders.zhipuTeam.project') }}</span><input v-model="editZhipuProject" class="input" type="text" :placeholder="t('admin.accounts.cnProviders.zhipuTeam.projectPlaceholder')" /></label></div>
          <p class="input-hint mt-2">{{ t('admin.accounts.cnProviders.zhipuTeam.hint') }}</p>
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.apiKey') }}</label>
          <input
            v-model="editApiKey"
            type="password"
            class="input font-mono"
            autocomplete="new-password"
            data-1p-ignore
            data-lpignore="true"
            data-bwignore="true"
            :placeholder="
              getAdditionalProvider(account.platform)
                ? t('admin.accounts.apiKey')
                : account.platform === 'openai'
                ? 'sk-proj-...'
                : account.platform === 'gemini'
                  ? 'AIza...'
                  : account.platform === 'antigravity'
                    ? 'sk-...'
                    : account.platform === 'grok'
                      ? 'xai-...'
                      : account.platform === 'kimi'
                        ? 'sk-...'
                        : account.platform === 'zhipu'
                          ? 'id.secret'
                            : account.platform === 'deepseek'
                              ? 'sk-...'
                            : account.platform === 'minimax'
                              ? 'sk-...'
                            : 'sk-ant-...'
            "
          />
          <p class="input-hint">{{ t('admin.accounts.leaveEmptyToKeep') }}</p>
        </div>

        <div
          v-if="account.platform === 'anthropic'"
          class="border-t border-gray-200 pt-4 dark:border-dark-600"
          data-testid="anthropic-apikey-auth-scheme-field"
        >
          <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div class="min-w-0">
              <label class="input-label mb-0">{{ t('admin.accounts.anthropic.apiKeyAuthScheme') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.anthropic.apiKeyAuthSchemeDesc') }}
              </p>
            </div>
            <select
              v-model="anthropicAPIKeyAuthScheme"
              class="input w-full text-sm sm:w-52"
              data-testid="anthropic-apikey-auth-scheme-select"
            >
              <option value="x_api_key">{{ t('admin.accounts.anthropic.apiKeyAuthSchemeXApiKey') }}</option>
              <option value="authorization_bearer">{{ t('admin.accounts.anthropic.apiKeyAuthSchemeBearer') }}</option>
            </select>
          </div>
        </div>

        <!-- Model Restriction Section (不适用于 Antigravity) -->
        <div v-if="account.platform !== 'antigravity'" class="border-t border-gray-200 pt-4 dark:border-dark-600">
          <label class="input-label">{{ t('admin.accounts.modelRestriction') }}</label>

          <div
            v-if="isOpenAIModelRestrictionDisabled"
            class="mb-3 rounded-lg bg-amber-50 p-3 dark:bg-amber-900/20"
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
                @click="modelRestrictionMode = 'whitelist'"
                :class="[
                  'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                  modelRestrictionMode === 'whitelist'
                    ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                    : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
                ]"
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
                @click="modelRestrictionMode = 'mapping'"
                :class="[
                  'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                  modelRestrictionMode === 'mapping'
                    ? 'bg-purple-100 text-purple-700 dark:bg-purple-900/30 dark:text-purple-400'
                    : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
                ]"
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
              <ModelWhitelistSelector :sync-active="show" v-model="allowedModels" :platform="account?.platform || 'anthropic'" :account-id="editSyncPreviewCredentials ? undefined : account?.id"
                :sync-credentials="editSyncPreviewCredentials"
                :sync-preview-error="editSyncPreviewError"
                :sync-disabled-reason="editSyncDisabledReason"
              />
              <p class="text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.selectedModels', { count: allowedModels.length }) }}
                <span v-if="allowedModels.length === 0 && modelMappings.length === 0">{{
                  t(account?.platform === 'typesafe' || account?.platform === 'ollama_cloud'
                    ? 'admin.accounts.emptyModelList'
                    : 'admin.accounts.supportsAllModels')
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
                :key="getModelMappingKey(mapping)"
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
                  @click="removeModelMapping(index)"
                  class="rounded-lg p-2 text-red-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20"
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
              @click="addModelMapping"
              class="mb-3 w-full rounded-lg border-2 border-dashed border-gray-300 px-4 py-2 text-gray-600 transition-colors hover:border-gray-400 hover:text-gray-700 dark:border-dark-500 dark:text-gray-400 dark:hover:border-dark-400 dark:hover:text-gray-300"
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
                  v-for="preset in presetMappings"
                  :key="preset.label"
                  type="button"
                  @click="addPresetMapping(preset.from, preset.to)"
                  :class="['rounded-lg px-3 py-1 text-xs transition-colors', preset.color]"
                >
                  + {{ preset.label }}
                </button>
              </div>
            </div>
          </template>
        </div>

        <!-- Header Override Section (Anthropic/OpenAI API Key only) -->
        <div
          v-if="showHeaderOverrideConfig"
          class="border-t border-gray-200 pt-4 dark:border-dark-600"
        >
          <div class="mb-3 flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.headerOverride.title') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.headerOverride.hint') }}
              </p>
            </div>
            <button
              type="button"
              role="switch"
              :aria-checked="headerOverrideEnabled"
              :aria-label="t('admin.accounts.headerOverride.title')"
              @click="headerOverrideEnabled = !headerOverrideEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                headerOverrideEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  headerOverrideEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>

          <div v-if="headerOverrideEnabled" class="space-y-3">
            <div class="rounded-lg bg-blue-50 p-3 dark:bg-blue-900/20">
              <p class="text-xs text-blue-700 dark:text-blue-400">
                <Icon name="exclamationCircle" size="sm" class="mr-1 inline" :stroke-width="2" />
                {{ t('admin.accounts.headerOverride.info') }}
              </p>
            </div>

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
                  @click="removeHeaderOverrideRow(index)"
                  class="rounded-lg p-2 text-red-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20"
                >
                  <Icon name="trash" size="sm" />
                </button>
              </div>
            </div>

            <button
              type="button"
              @click="addHeaderOverrideRow"
              class="w-full rounded-lg border-2 border-dashed border-gray-300 px-4 py-2 text-gray-600 transition-colors hover:border-gray-400 hover:text-gray-700 dark:border-dark-500 dark:text-gray-400 dark:hover:border-dark-400 dark:hover:text-gray-300"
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

            <div class="flex flex-wrap gap-2">
              <button
                type="button"
                @click="fillHeaderOverrideTemplate"
                class="rounded-lg bg-primary-50 px-3 py-1 text-xs text-primary-700 transition-colors hover:bg-primary-100 dark:bg-primary-900/30 dark:text-primary-400 dark:hover:bg-primary-900/50"
              >
                + {{ t('admin.accounts.headerOverride.fillTemplate') }}
              </button>
            </div>
            <HeaderOverrideJsonTools :rows="headerOverrideRows" @update:rows="headerOverrideRows = $event" />
            <p class="text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.headerOverride.emptyValueHint') }}
            </p>
          </div>
        </div>

        <div
          v-if="showUpstreamBillingProbeConfig"
          class="border-t border-gray-200 pt-4 dark:border-dark-600"
        >
          <div class="flex items-center justify-between gap-4">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.upstreamBilling.autoProbe') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.upstreamBilling.autoProbeHint') }}
              </p>
            </div>
            <button
              type="button"
              data-testid="upstream-billing-auto-probe-toggle"
              :aria-label="t('admin.accounts.upstreamBilling.autoProbe')"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                upstreamBillingAutoProbeEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
              @click="toggleUpstreamBillingAutoProbe"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow transition',
                  upstreamBillingAutoProbeEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <div class="mt-4 border-t border-gray-100 pt-4 dark:border-dark-700">
            <div class="rounded-md border border-gray-200/80 bg-gray-50/70 p-3 dark:border-dark-700 dark:bg-dark-800/40">
              <div class="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
                <div class="min-w-0">
                  <label class="input-label mb-0">{{ t('admin.accounts.upstreamBilling.adaptiveSchedulingFactor') }}</label>
                  <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                    {{ t('admin.accounts.upstreamBilling.adaptiveSchedulingFactorHint') }}
                  </p>
                </div>
                <div class="flex flex-wrap items-center gap-1.5 sm:flex-none">
                  <button
                    v-for="preset in [1, 0.1, 0.01]"
                    :key="preset"
                    type="button"
                    class="rounded border border-gray-200 bg-white px-2 py-1 text-[11px] font-medium text-gray-600 hover:border-primary-300 hover:text-primary-700 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-300"
                    @click="adaptiveUpstreamMultiplierFactor = preset"
                  >×{{ preset }}</button>
                </div>
              </div>
              <div class="mt-2 flex flex-wrap items-center gap-2">
                <span class="sr-only">{{ t('admin.accounts.upstreamBilling.adaptiveSchedulingFactor') }}</span>
                <input
                  v-model.number="adaptiveUpstreamMultiplierFactor"
                  data-testid="adaptive-upstream-multiplier-factor"
                  :aria-label="t('admin.accounts.upstreamBilling.adaptiveSchedulingFactor')"
                  type="number"
                  min="0.001"
                  max="100"
                  step="0.001"
                  class="input w-28 text-sm"
                />
                <span class="text-xs text-gray-500 dark:text-gray-400">×</span>
                <span class="text-xs text-gray-500 dark:text-gray-400">
                  {{ t('admin.accounts.upstreamBilling.adaptiveSchedulingObserved', { rate: formatAdaptiveSchedulingRate(upstreamBillingObservedRate) }) }}
                </span>
                <span class="text-xs font-medium text-emerald-700 dark:text-emerald-300">
                  {{ t('admin.accounts.upstreamBilling.adaptiveSchedulingEffective', { rate: formatAdaptiveSchedulingRate(adaptiveUpstreamSchedulingRate) }) }}
                </span>
              </div>
            </div>
          </div>
          <div class="mt-4 border-t border-gray-100 pt-4 dark:border-dark-700">
            <div
              v-if="upstreamBillingProbeStatus === 'unsupported'"
              class="rounded-md border border-amber-200 bg-amber-50/70 p-3 dark:border-amber-900/60 dark:bg-amber-950/20"
            >
              <div class="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between sm:gap-4">
                <div class="min-w-0">
                  <div class="flex flex-wrap items-center gap-2">
                    <label class="input-label mb-0">{{ t('admin.accounts.upstreamBilling.manualMultiplier') }}</label>
                    <span class="rounded px-1.5 py-0.5 text-[11px] font-medium text-amber-700 ring-1 ring-inset ring-amber-300 dark:text-amber-300 dark:ring-amber-700">
                      {{ activeManualUpstreamMultiplier != null ? t('admin.accounts.upstreamBilling.manual') : t('admin.accounts.upstreamBilling.unsupported') }}
                    </span>
                  </div>
                  <p class="mt-1 text-xs text-gray-600 dark:text-gray-400">
                    {{ t(activeManualUpstreamMultiplier != null ? 'admin.accounts.upstreamBilling.manualMultiplierHint' : 'admin.accounts.upstreamBilling.manualMultiplierUnsupportedHint') }}
                  </p>
                </div>
                <div class="flex flex-none items-center gap-2">
                  <input
                    v-model.number="manualUpstreamMultiplier"
                    data-testid="manual-upstream-multiplier"
                    :aria-label="t('admin.accounts.upstreamBilling.manualMultiplier')"
                    type="number"
                    min="0"
                    max="100"
                    step="0.001"
                    class="input w-28 border-amber-300 text-sm focus:border-amber-500 focus:ring-amber-500 dark:border-amber-800"
                    :placeholder="t('admin.accounts.upstreamBilling.manualMultiplierPlaceholder')"
                  />
                  <span class="text-xs text-amber-700 dark:text-amber-300">×</span>
                </div>
              </div>
            </div>
          </div>
          <div class="mt-4 border-t border-gray-100 pt-4 dark:border-dark-700">
            <div class="flex items-center justify-between gap-4">
              <div>
                <label class="input-label mb-0">{{ t('admin.accounts.upstreamBilling.guard') }}</label>
                <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                  {{ t('admin.accounts.upstreamBilling.groupGuardHint') }}
                </p>
              </div>
              <button
                type="button"
                data-testid="upstream-billing-guard-toggle"
                :aria-label="t('admin.accounts.upstreamBilling.guard')"
                :disabled="!upstreamBillingGuardEnabled && configuredUpstreamBillingGuardGroupCount === 0"
                :title="configuredUpstreamBillingGuardGroupCount === 0 ? t('admin.accounts.upstreamBilling.noConfiguredGroup') : undefined"
                :class="[
                  'relative inline-flex h-6 w-11 flex-shrink-0 rounded-full border-2 border-transparent transition-colors focus:outline-none focus:ring-2 focus:ring-primary-500 disabled:cursor-not-allowed disabled:opacity-50',
                  upstreamBillingGuardEnabled ? 'bg-amber-500' : 'bg-gray-200 dark:bg-dark-600'
                ]"
                @click="toggleUpstreamBillingGuard"
              >
                <span :class="['pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow transition', upstreamBillingGuardEnabled ? 'translate-x-5' : 'translate-x-0']" />
              </button>
            </div>
            <div v-if="upstreamBillingGuardGroupSummaries.length" class="mt-3 space-y-2">
              <div
                v-for="item in upstreamBillingGuardGroupSummaries"
                :key="item.group.id"
                :data-testid="`upstream-billing-guard-group-${item.group.id}`"
                class="flex items-center justify-between gap-3 rounded border border-gray-100 px-3 py-2 dark:border-dark-700"
              >
                <div class="min-w-0">
                  <div class="truncate text-sm font-medium text-gray-700 dark:text-gray-300" :title="item.group.name">{{ item.group.name }}</div>
                  <div class="text-xs text-gray-400">{{ item.limitLabel }}</div>
                </div>
                <span :class="item.badgeClass" class="flex-none rounded px-2 py-1 text-xs font-medium">{{ item.statusLabel }}</span>
              </div>
            </div>
            <details v-if="upstreamBillingGuardGroupSummaries.some((item) => item.defaultLimit != null || item.defaultMin != null)" class="mt-3 rounded border border-gray-200 dark:border-dark-700">
              <summary class="cursor-pointer px-3 py-2 text-xs font-medium text-gray-600 dark:text-gray-300">
                {{ t('admin.accounts.upstreamBilling.advancedOverrides') }}
              </summary>
              <div class="space-y-2 border-t border-gray-100 p-3 dark:border-dark-700">
                <div
                  v-for="item in upstreamBillingGuardGroupSummaries.filter((entry) => entry.defaultLimit != null || entry.defaultMin != null)"
                  :key="`override-${item.group.id}`"
                  :class="[
                    'grid grid-cols-1 items-center gap-2 rounded px-2 py-1.5 sm:grid-cols-[minmax(0,1fr)_7rem_7rem] sm:gap-3',
                    guardOverrideRangeInvalid(item.group)
                      ? 'bg-rose-50 ring-1 ring-rose-200 dark:bg-rose-950/20 dark:ring-rose-900/70'
                      : ''
                  ]"
                >
                  <div class="min-w-0">
                    <div class="truncate text-xs font-medium text-gray-700 dark:text-gray-300" :title="item.group.name">{{ item.group.name }}</div>
                    <div class="text-[11px] text-gray-400">
                      {{ t('admin.accounts.upstreamBilling.inheritDefault', { rate: formatGuardRange(item.defaultMin, item.defaultLimit) }) }}
                    </div>
                  </div>
                  <input
                    :value="guardMinOverrideInputValue(item.group.id)"
                    type="number"
                    :min="item.defaultMin ?? undefined"
                    :disabled="item.defaultMin == null"
                    step="0.001"
                    class="input py-1.5 text-xs disabled:cursor-not-allowed disabled:bg-gray-50 disabled:text-gray-400 dark:disabled:bg-dark-800"
                    :data-testid="`upstream-billing-guard-min-override-${item.group.id}`"
                    :placeholder="t(item.defaultMin == null ? 'admin.accounts.upstreamBilling.minUnavailablePlaceholder' : 'admin.accounts.upstreamBilling.minInheritPlaceholder')"
                    :aria-label="t('admin.accounts.upstreamBilling.minOverrideLabel', { group: item.group.name })"
                    :aria-invalid="guardOverrideRangeInvalid(item.group) || undefined"
                    @input="handleGuardMinOverrideInput(item.group.id, $event)"
                  />
                  <input
                    :value="guardOverrideInputValue(item.group.id)"
                    type="number"
                    min="0"
                    :max="item.defaultLimit ?? undefined"
                    :disabled="item.defaultLimit == null"
                    step="0.001"
                    class="input py-1.5 text-xs disabled:cursor-not-allowed disabled:bg-gray-50 disabled:text-gray-400 dark:disabled:bg-dark-800"
                    :data-testid="`upstream-billing-guard-max-override-${item.group.id}`"
                    :placeholder="t(item.defaultLimit == null ? 'admin.accounts.upstreamBilling.maxUnavailablePlaceholder' : 'admin.accounts.upstreamBilling.inheritPlaceholder')"
                    :aria-label="t('admin.accounts.upstreamBilling.overrideLabel', { group: item.group.name })"
                    :aria-invalid="guardOverrideRangeInvalid(item.group) || undefined"
                    @input="handleGuardOverrideInput(item.group.id, $event)"
                  />
                  <p
                    v-if="guardOverrideRangeInvalid(item.group)"
                    :data-testid="`upstream-billing-guard-override-range-error-${item.group.id}`"
                    class="text-[11px] font-medium text-rose-600 dark:text-rose-300 sm:col-span-2 sm:col-start-2"
                  >
                    {{ t('admin.accounts.upstreamBilling.overrideRangeInvalid') }}
                  </p>
                </div>
                <p class="text-[11px] text-gray-400">{{ t('admin.accounts.upstreamBilling.overrideHint') }}</p>
              </div>
            </details>
            <p v-if="!upstreamBillingGuardGroupSummaries.length" class="mt-3 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.upstreamBilling.selectGroupFirst') }}
            </p>
          </div>
        </div>

        <!-- Pool Mode Section -->
        <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
          <div class="mb-3 flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.poolMode') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.poolModeHint') }}
              </p>
            </div>
            <button
              type="button"
              @click="poolModeEnabled = !poolModeEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                poolModeEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  poolModeEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <div v-if="poolModeEnabled" class="rounded-lg bg-blue-50 p-3 dark:bg-blue-900/20">
            <p class="text-xs text-blue-700 dark:text-blue-400">
              <Icon name="exclamationCircle" size="sm" class="mr-1 inline" :stroke-width="2" />
              {{ t('admin.accounts.poolModeInfo') }}
            </p>
          </div>
          <div v-if="poolModeEnabled" class="mt-3 rounded-lg bg-gray-50 p-3 dark:bg-dark-700/60">
            <div class="flex items-center justify-between gap-4">
              <div>
                <label class="input-label mb-0">{{ t('admin.accounts.poolSoftCooldown') }}</label>
                <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                  {{ t('admin.accounts.poolSoftCooldownHint') }}
                </p>
              </div>
              <button
                type="button"
                @click="togglePoolSoftCooldown"
                :class="[
                  'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                  poolSoftCooldownEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
                ]"
              >
                <span
                  :class="[
                    'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                    poolSoftCooldownEnabled ? 'translate-x-5' : 'translate-x-0'
                  ]"
                />
              </button>
            </div>
            <div v-if="poolSoftCooldownEnabled" class="mt-3">
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.accounts.poolSoftCooldownErrorThreshold') }}</label>
              <input
                v-model.number="poolSoftCooldownErrorThreshold"
                type="number"
                min="1"
                :max="MAX_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD"
                step="1"
                class="input"
              />
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{
                  t('admin.accounts.poolSoftCooldownErrorThresholdHint', {
                    default: DEFAULT_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD,
                    max: MAX_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD
                  })
                }}
              </p>
            </div>
          </div>
          <div v-if="poolModeEnabled && account.platform === 'openai'" class="mt-3 rounded-lg bg-gray-50 p-3 dark:bg-dark-700/60">
            <div class="flex items-center justify-between gap-4">
              <div>
                <label class="input-label mb-0">{{ t('admin.accounts.imagePoolMode') }}</label>
                <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                  {{ t('admin.accounts.imagePoolModeHint') }}
                </p>
              </div>
              <button
                type="button"
                @click="imagePoolModeEnabled = !imagePoolModeEnabled"
                :class="[
                  'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                  imagePoolModeEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
                ]"
              >
                <span
                  :class="[
                    'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                    imagePoolModeEnabled ? 'translate-x-5' : 'translate-x-0'
                  ]"
                />
              </button>
            </div>
          </div>
          <div v-if="showPromptCacheBoostToggle" class="mt-3 rounded-lg bg-emerald-50 p-3 dark:bg-emerald-900/15">
            <div class="flex items-center justify-between gap-4">
              <div>
                <label class="input-label mb-0">{{ t(promptCacheBoostTitleKey) }}</label>
                <p class="mt-1 text-xs text-emerald-700 dark:text-emerald-300">
                  {{ t(promptCacheBoostHintKey) }}
                </p>
              </div>
              <button
                type="button"
                @click="promptCacheBoostEnabled = !promptCacheBoostEnabled"
                :class="[
                  'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-emerald-500 focus:ring-offset-2',
                  promptCacheBoostEnabled ? 'bg-emerald-600' : 'bg-gray-200 dark:bg-dark-600'
                ]"
              >
                <span
                  :class="[
                    'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                    promptCacheBoostEnabled ? 'translate-x-5' : 'translate-x-0'
                  ]"
                />
              </button>
            </div>
            <div v-if="promptCacheBoostEnabled" class="mt-3 flex items-center justify-between gap-4 rounded-md bg-white/70 px-3 py-2 dark:bg-dark-800/50">
              <div>
                <label class="input-label mb-0">{{ t('admin.accounts.promptCacheBoostAggressive') }}</label>
                <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                  {{ t(promptCacheBoostAggressiveHintKey) }}
                </p>
              </div>
              <button
                type="button"
                @click="promptCacheBoostAggressiveEnabled = !promptCacheBoostAggressiveEnabled"
                :class="[
                  'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-amber-500 focus:ring-offset-2',
                  promptCacheBoostAggressiveEnabled ? 'bg-amber-600' : 'bg-gray-200 dark:bg-dark-600'
                ]"
              >
                <span
                  :class="[
                    'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                    promptCacheBoostAggressiveEnabled ? 'translate-x-5' : 'translate-x-0'
                  ]"
                />
              </button>
            </div>
            <div v-if="showPromptCacheBoostUpstreamHitPriorityToggle" class="mt-3 flex items-center justify-between gap-4 rounded-md bg-white/70 px-3 py-2 dark:bg-dark-800/50">
              <div>
                <label class="input-label mb-0">{{ t('admin.accounts.promptCacheBoostUpstreamHitPriority') }}</label>
                <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                  {{ t('admin.accounts.promptCacheBoostUpstreamHitPriorityHint') }}
                </p>
              </div>
              <button
                type="button"
                @click="promptCacheBoostUpstreamHitPriorityEnabled = !promptCacheBoostUpstreamHitPriorityEnabled"
                :class="[
                  'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-teal-500 focus:ring-offset-2',
                  promptCacheBoostUpstreamHitPriorityEnabled ? 'bg-teal-600' : 'bg-gray-200 dark:bg-dark-600'
                ]"
              >
                <span
                  :class="[
                    'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                    promptCacheBoostUpstreamHitPriorityEnabled ? 'translate-x-5' : 'translate-x-0'
                  ]"
                />
              </button>
            </div>
            <div
              v-if="showOpenAIPromptCacheAdvancedFeatures"
              class="mt-3 overflow-hidden rounded-lg border border-emerald-200/80 bg-gradient-to-br from-white via-emerald-50/70 to-teal-50/80 shadow-sm dark:border-emerald-800/60 dark:from-dark-800 dark:via-emerald-950/20 dark:to-teal-950/20"
            >
              <div class="flex items-center justify-between border-b border-emerald-100 px-3 py-2.5 dark:border-emerald-900/50">
                <div class="flex items-center gap-2">
                  <span class="h-2 w-2 rounded-full bg-emerald-500 shadow-[0_0_10px_rgba(16,185,129,0.7)]" />
                  <span class="text-xs font-semibold text-emerald-800 dark:text-emerald-200">{{ t('admin.accounts.promptCacheAdvancedFeatures') }}</span>
                </div>
                <span class="rounded-full bg-emerald-100 px-2 py-0.5 text-[10px] font-semibold text-emerald-700 dark:bg-emerald-900/50 dark:text-emerald-300">4</span>
              </div>
              <div class="grid gap-2 p-2 sm:grid-cols-2">
                <button
                  v-for="option in openAIPromptCacheAdvancedOptions"
                  :key="option.key"
                  type="button"
                  :aria-pressed="option.enabled"
                  @click="toggleOpenAIPromptCacheAdvancedOption(option.key)"
                  :class="[
                    'group rounded-lg border px-3 py-2.5 text-left transition-all duration-200',
                    option.enabled
                      ? 'border-emerald-300 bg-white shadow-sm ring-1 ring-emerald-200/70 dark:border-emerald-700 dark:bg-dark-700 dark:ring-emerald-800/70'
                      : 'border-transparent bg-white/55 hover:border-emerald-200 hover:bg-white dark:bg-dark-800/55 dark:hover:border-emerald-900 dark:hover:bg-dark-800'
                  ]"
                >
                  <div class="flex items-start justify-between gap-3">
                    <span :class="['text-xs font-semibold', option.enabled ? 'text-emerald-800 dark:text-emerald-200' : 'text-gray-700 dark:text-gray-300']">{{ t(option.label) }}</span>
                    <span :class="['relative mt-0.5 inline-flex h-5 w-9 flex-shrink-0 rounded-full transition-colors', option.enabled ? 'bg-emerald-600' : 'bg-gray-300 dark:bg-dark-500']">
                      <span :class="['mt-0.5 h-4 w-4 rounded-full bg-white shadow transition-transform', option.enabled ? 'translate-x-[18px]' : 'translate-x-0.5']" />
                    </span>
                  </div>
                  <p class="mt-1.5 text-[11px] leading-4 text-gray-500 dark:text-gray-400">{{ t(option.hint) }}</p>
                </button>
              </div>
            </div>
          </div>
          <PromptCacheCreationOptimizationControl
            v-if="showPromptCacheCreationOptimizationToggle"
            class="mt-3"
            v-model:enabled="promptCacheCreationOptimizationEnabled"
            v-model:mode="promptCacheCreationOptimizationMode"
          />
          <DownstreamCacheMarkupControl
            v-if="showPromptCacheCreationOptimizationToggle"
            class="mt-3"
            v-model:enabled="downstreamCacheMarkupEnabled"
            v-model:threshold-tokens="downstreamCacheMarkupThresholdTokens"
            v-model:percent="downstreamCacheMarkupPercent"
          />
          <div v-if="showUpstreamStrongIsolationToggle" class="mt-3 rounded-lg bg-amber-50 p-3 dark:bg-amber-900/15">
            <div class="flex items-center justify-between gap-4">
              <div>
                <label class="input-label mb-0">{{ t(upstreamStrongIsolationTitleKey) }}</label>
                <p class="mt-1 text-xs text-amber-700 dark:text-amber-300">
                  {{ t(upstreamStrongIsolationHintKey) }}
                </p>
              </div>
              <button
                type="button"
                @click="upstreamStrongIsolationEnabled = !upstreamStrongIsolationEnabled"
                :class="[
                  'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-amber-500 focus:ring-offset-2',
                  upstreamStrongIsolationEnabled ? 'bg-amber-600' : 'bg-gray-200 dark:bg-dark-600'
                ]"
              >
                <span
                  :class="[
                    'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                    upstreamStrongIsolationEnabled ? 'translate-x-5' : 'translate-x-0'
                  ]"
                />
              </button>
            </div>
          </div>
          <div v-if="showUpstreamConcurrencyRaceToggle" class="mt-3 rounded-lg bg-rose-50 p-3 dark:bg-rose-900/15">
            <div class="flex items-center justify-between gap-4">
              <div>
                <label class="input-label mb-0">{{ t('admin.accounts.upstreamConcurrencyRace') }}</label>
                <p class="mt-1 text-xs text-rose-700 dark:text-rose-300">
                  {{ t('admin.accounts.upstreamConcurrencyRaceHint') }}
                </p>
              </div>
              <button
                type="button"
                data-testid="upstream-concurrency-race-toggle"
                @click="upstreamConcurrencyRaceEnabled = !upstreamConcurrencyRaceEnabled"
                :class="[
                  'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-rose-500 focus:ring-offset-2',
                  upstreamConcurrencyRaceEnabled ? 'bg-rose-600' : 'bg-gray-200 dark:bg-dark-600'
                ]"
              >
                <span
                  :class="[
                    'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                    upstreamConcurrencyRaceEnabled ? 'translate-x-5' : 'translate-x-0'
                  ]"
                />
              </button>
            </div>
            <div v-if="upstreamConcurrencyRaceEnabled" class="mt-3">
              <label class="input-label">{{ t('admin.accounts.upstreamConcurrencyRaceDelayMs') }}</label>
              <input
                v-model.number="upstreamConcurrencyRaceRetryDelayMs"
                type="number"
                :min="MIN_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS"
                :max="MAX_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS"
                step="1"
                class="input"
              />
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{
                  t('admin.accounts.upstreamConcurrencyRaceDelayMsHint', {
                    default: DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS,
                    min: MIN_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS,
                    max: MAX_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS
                  })
                }}
              </p>
              <label class="input-label mt-3">{{ t('admin.accounts.upstreamConcurrencyRaceMaxElapsedMs') }}</label>
              <input
                v-model.number="upstreamConcurrencyRaceMaxElapsedMs"
                type="number"
                :min="MIN_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS"
                :max="MAX_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS"
                step="100"
                class="input"
              />
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{
                  t('admin.accounts.upstreamConcurrencyRaceMaxElapsedMsHint', {
                    default: DEFAULT_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS,
                    min: MIN_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS,
                    max: MAX_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS
                  })
                }}
              </p>
            </div>
          </div>
          <div v-if="poolModeEnabled" class="mt-3">
            <label class="input-label" data-testid="pool-mode-retry-count-label">
              {{ t(upstreamConcurrencyRaceEnabled ? 'admin.accounts.upstreamConcurrencyRaceRetryCount' : 'admin.accounts.poolModeRetryCount') }}
            </label>
            <input
              v-model.number="activePoolModeRetryCount"
              type="number"
              :min="upstreamConcurrencyRaceEnabled ? 1 : 0"
              :max="poolModeRetryCountMax"
              step="1"
              class="input"
            />
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{
                t('admin.accounts.poolModeRetryCountHint', {
                  default: upstreamConcurrencyRaceEnabled ? DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT : DEFAULT_POOL_MODE_RETRY_COUNT,
                  min: upstreamConcurrencyRaceEnabled ? 1 : 0,
                  max: poolModeRetryCountMax
                })
              }}
            </p>
          </div>
          <PoolModeRaceRetryConditions
            v-if="poolModeEnabled && account.platform === 'openai' && upstreamConcurrencyRaceEnabled"
            v-model="upstreamConcurrencyRaceRules"
            v-model:transport-enabled="upstreamConcurrencyRaceTransportEnabled"
            v-model:transport-retry-count="upstreamConcurrencyRaceTransportRetryCount"
            :total="upstreamConcurrencyRaceRetryCount"
          />
          <PoolModeRetryConditions
            v-else-if="poolModeEnabled && account.platform === 'openai'"
            v-model="poolModeRetryStatusCodes"
            v-model:builtin-transient-enabled="poolModeBuiltinRetryEnabled"
            :show-builtin-transient="true"
          />
          <div v-else-if="poolModeEnabled" class="mt-3">
            <label class="input-label">{{ t('admin.accounts.poolModeRetryStatusCodes') }}</label>
            <input
              v-model="poolModeRetryStatusCodesInput"
              type="text"
              class="input"
              :placeholder="DEFAULT_POOL_MODE_RETRY_STATUS_CODES.join(', ')"
            />
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.poolModeRetryStatusCodesHint', { default: DEFAULT_POOL_MODE_RETRY_STATUS_CODES.join(', ') }) }}
            </p>
          </div>
        </div>

        <!-- Custom Error Codes Section -->
        <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
          <div class="mb-3 flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.customErrorCodes') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.customErrorCodesHint') }}
              </p>
            </div>
            <button
              type="button"
              @click="customErrorCodesEnabled = !customErrorCodesEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                customErrorCodesEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  customErrorCodesEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>

          <div v-if="customErrorCodesEnabled" class="space-y-3">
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
                @click="toggleErrorCode(code.value)"
                :class="[
                  'rounded-lg px-3 py-1.5 text-sm font-medium transition-colors',
                  selectedErrorCodes.includes(code.value)
                    ? 'bg-red-100 text-red-700 ring-1 ring-red-500 dark:bg-red-900/30 dark:text-red-400'
                    : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
                ]"
              >
                {{ code.value }} {{ code.label }}
              </button>
            </div>

            <!-- Manual input -->
            <div class="flex items-center gap-2">
              <input
                v-model.number="customErrorCodeInput"
                type="number"
                min="100"
                max="599"
                class="input flex-1"
                :placeholder="t('admin.accounts.enterErrorCode')"
                @keyup.enter="addCustomErrorCode"
              />
              <button type="button" @click="addCustomErrorCode" class="btn btn-secondary px-3">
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
                  @click="removeErrorCode(code)"
                  class="hover:text-red-900 dark:hover:text-red-300"
                >
                  <Icon name="x" size="sm" :stroke-width="2" />
                </button>
              </span>
              <span v-if="selectedErrorCodes.length === 0" class="text-xs text-gray-400">
                {{ t('admin.accounts.noneSelectedUsesDefault') }}
              </span>
            </div>
          </div>
        </div>

      </div>

      <div
        v-if="account.platform === 'grok' && account.type === 'oauth'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="mb-3 flex items-center justify-between gap-4">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.grokCustomBaseUrl.title') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.grokCustomBaseUrl.hint') }}</p>
          </div>
          <button
            type="button"
            data-testid="grok-custom-base-url-toggle"
            :aria-label="t('admin.accounts.grokCustomBaseUrl.title')"
            :class="['relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors', grokOAuthCustomBaseUrlEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600']"
            @click="grokOAuthCustomBaseUrlEnabled = !grokOAuthCustomBaseUrlEnabled"
          >
            <span :class="['pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow transition', grokOAuthCustomBaseUrlEnabled ? 'translate-x-5' : 'translate-x-0']" />
          </button>
        </div>
        <div v-if="grokOAuthCustomBaseUrlEnabled" class="space-y-2">
          <input
            v-model="grokOAuthBaseUrl"
            type="url"
            class="input"
            data-testid="grok-custom-base-url-input"
            :placeholder="t('admin.accounts.grokCustomBaseUrl.placeholder')"
          />
          <GrokBaseUrlPresets @select="grokOAuthBaseUrl = $event" />
        </div>
        <div class="mt-4 flex items-center justify-between gap-4 border-t border-gray-100 pt-4 dark:border-dark-700">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.grokClientToolCache.title') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.grokClientToolCache.hint') }}</p>
          </div>
          <button
            type="button"
            data-testid="grok-client-tool-cache-toggle"
            :aria-label="t('admin.accounts.grokClientToolCache.title')"
            :class="['relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors', grokClientToolCacheEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600']"
            @click="grokClientToolCacheEnabled = !grokClientToolCacheEnabled"
          >
            <span :class="['pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow transition', grokClientToolCacheEnabled ? 'translate-x-5' : 'translate-x-0']" />
          </button>
        </div>
        <div class="mt-4 flex items-center justify-between gap-4">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.headerOverride.title') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.headerOverride.hint') }}</p>
          </div>
          <button
            type="button"
            :aria-label="t('admin.accounts.headerOverride.title')"
            :class="['relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors', headerOverrideEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600']"
            @click="headerOverrideEnabled = !headerOverrideEnabled"
          >
            <span :class="['pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow transition', headerOverrideEnabled ? 'translate-x-5' : 'translate-x-0']" />
          </button>
        </div>
        <div v-if="headerOverrideEnabled" class="mt-4 space-y-3">
          <p class="rounded-lg bg-blue-50 p-3 text-xs text-blue-700 dark:bg-blue-900/20 dark:text-blue-400">{{ t('admin.accounts.headerOverride.info') }}</p>
          <HeaderOverrideEditor
            :rows="headerOverrideRows"
            :platform="account.platform"
            @update:rows="headerOverrideRows = $event"
          />
        </div>
      </div>

      <div
        v-if="showGrokMediaEligibilityConfig"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
        data-testid="grok-media-eligibility-config"
      >
        <div class="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between sm:gap-4">
          <div class="min-w-0">
            <label class="input-label mb-0">{{ t('admin.accounts.grokMediaEligibility.title') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.grokMediaEligibility.hint') }}
            </p>
          </div>
          <select
            v-model="grokMediaEligibilityMode"
            data-testid="grok-media-eligibility-select"
            class="input w-full text-sm sm:w-48"
          >
            <option value="auto">{{ t('admin.accounts.grokMediaEligibility.auto') }}</option>
            <option value="enabled">{{ t('admin.accounts.grokMediaEligibility.enabled') }}</option>
            <option value="disabled">{{ t('admin.accounts.grokMediaEligibility.disabled') }}</option>
          </select>
        </div>
      </div>

      <!-- OpenAI OAuth Model Mapping (OAuth 类型没有 apikey 容器，需要独立的模型映射区域) -->
      <div
        v-if="account.platform === 'openai' && account.type === 'oauth'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <label class="input-label">{{ t('admin.accounts.modelRestriction') }}</label>

        <div
          v-if="isOpenAIModelRestrictionDisabled"
          class="mb-3 rounded-lg bg-amber-50 p-3 dark:bg-amber-900/20"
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
              @click="modelRestrictionMode = 'whitelist'"
              :class="[
                'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                modelRestrictionMode === 'whitelist'
                  ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                  : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
              ]"
            >
              {{ t('admin.accounts.modelWhitelist') }}
            </button>
            <button
              type="button"
              @click="modelRestrictionMode = 'mapping'"
              :class="[
                'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                modelRestrictionMode === 'mapping'
                  ? 'bg-purple-100 text-purple-700 dark:bg-purple-900/30 dark:text-purple-400'
                  : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
              ]"
            >
              {{ t('admin.accounts.modelMapping') }}
            </button>
          </div>

          <!-- Whitelist Mode -->
          <div v-if="modelRestrictionMode === 'whitelist'">
            <ModelWhitelistSelector :sync-active="show" v-model="allowedModels" :platform="account?.platform || 'anthropic'" :account-id="editSyncPreviewCredentials ? undefined : account?.id"
                :sync-credentials="editSyncPreviewCredentials"
                :sync-preview-error="editSyncPreviewError"
                :sync-disabled-reason="editSyncDisabledReason"
              />
            <p class="text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.selectedModels', { count: allowedModels.length }) }}
              <span v-if="allowedModels.length === 0 && modelMappings.length === 0">{{
                t('admin.accounts.supportsAllModels')
              }}</span>
            </p>
          </div>

          <!-- Mapping Mode -->
          <div v-else>
            <div class="mb-3 rounded-lg bg-purple-50 p-3 dark:bg-purple-900/20">
              <p class="text-xs text-purple-700 dark:text-purple-400">
                {{ t('admin.accounts.mapRequestModels') }}
              </p>
            </div>

            <div v-if="modelMappings.length > 0" class="mb-3 space-y-2">
              <div
                v-for="(mapping, index) in modelMappings"
                :key="'oauth-' + getModelMappingKey(mapping)"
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
                  @click="removeModelMapping(index)"
                  class="rounded-lg p-2 text-red-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20"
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
              @click="addModelMapping"
              class="mb-3 w-full rounded-lg border-2 border-dashed border-gray-300 px-4 py-2 text-gray-600 transition-colors hover:border-gray-400 hover:text-gray-700 dark:border-dark-500 dark:text-gray-400 dark:hover:border-dark-400 dark:hover:text-gray-300"
            >
              + {{ t('admin.accounts.addMapping') }}
            </button>

            <!-- Quick Add Buttons -->
            <div class="flex flex-wrap gap-2">
              <button
                v-for="preset in presetMappings"
                :key="'oauth-' + preset.label"
                type="button"
                @click="addPresetMapping(preset.from, preset.to)"
                :class="['rounded-lg px-3 py-1 text-xs transition-colors', preset.color]"
              >
                + {{ preset.label }}
              </button>
            </div>
          </div>
        </template>
      </div>

      <div
        v-if="showOAuthCacheBoostAndIsolationSection"
        class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="rounded-lg bg-emerald-50 p-3 dark:bg-emerald-900/15">
          <div class="flex items-center justify-between gap-4">
            <div>
              <label class="input-label mb-0">{{ t(promptCacheBoostTitleKey) }}</label>
              <p class="mt-1 text-xs text-emerald-700 dark:text-emerald-300">
                {{ t(promptCacheBoostHintKey) }}
              </p>
            </div>
            <button
              type="button"
              @click="promptCacheBoostEnabled = !promptCacheBoostEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-emerald-500 focus:ring-offset-2',
                promptCacheBoostEnabled ? 'bg-emerald-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  promptCacheBoostEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <div v-if="promptCacheBoostEnabled" class="mt-3 flex items-center justify-between gap-4 rounded-md bg-white/70 px-3 py-2 dark:bg-dark-800/50">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.promptCacheBoostAggressive') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t(promptCacheBoostAggressiveHintKey) }}
              </p>
            </div>
            <button
              type="button"
              @click="promptCacheBoostAggressiveEnabled = !promptCacheBoostAggressiveEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-amber-500 focus:ring-offset-2',
                promptCacheBoostAggressiveEnabled ? 'bg-amber-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  promptCacheBoostAggressiveEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <div v-if="showPromptCacheBoostUpstreamHitPriorityToggle" class="mt-3 flex items-center justify-between gap-4 rounded-md bg-white/70 px-3 py-2 dark:bg-dark-800/50">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.promptCacheBoostUpstreamHitPriority') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.promptCacheBoostUpstreamHitPriorityHint') }}
              </p>
            </div>
            <button
              type="button"
              @click="promptCacheBoostUpstreamHitPriorityEnabled = !promptCacheBoostUpstreamHitPriorityEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-teal-500 focus:ring-offset-2',
                promptCacheBoostUpstreamHitPriorityEnabled ? 'bg-teal-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  promptCacheBoostUpstreamHitPriorityEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <div
            v-if="showOpenAIPromptCacheAdvancedFeatures"
            class="mt-3 overflow-hidden rounded-lg border border-emerald-200/80 bg-gradient-to-br from-white via-emerald-50/70 to-teal-50/80 shadow-sm dark:border-emerald-800/60 dark:from-dark-800 dark:via-emerald-950/20 dark:to-teal-950/20"
          >
            <div class="flex items-center justify-between border-b border-emerald-100 px-3 py-2.5 dark:border-emerald-900/50">
              <div class="flex items-center gap-2">
                <span class="h-2 w-2 rounded-full bg-emerald-500 shadow-[0_0_10px_rgba(16,185,129,0.7)]" />
                <span class="text-xs font-semibold text-emerald-800 dark:text-emerald-200">{{ t('admin.accounts.promptCacheAdvancedFeatures') }}</span>
              </div>
              <span class="rounded-full bg-emerald-100 px-2 py-0.5 text-[10px] font-semibold text-emerald-700 dark:bg-emerald-900/50 dark:text-emerald-300">4</span>
            </div>
            <div class="grid gap-2 p-2 sm:grid-cols-2">
              <button
                v-for="option in openAIPromptCacheAdvancedOptions"
                :key="option.key"
                type="button"
                :aria-pressed="option.enabled"
                @click="toggleOpenAIPromptCacheAdvancedOption(option.key)"
                :class="[
                  'group rounded-lg border px-3 py-2.5 text-left transition-all duration-200',
                  option.enabled
                    ? 'border-emerald-300 bg-white shadow-sm ring-1 ring-emerald-200/70 dark:border-emerald-700 dark:bg-dark-700 dark:ring-emerald-800/70'
                    : 'border-transparent bg-white/55 hover:border-emerald-200 hover:bg-white dark:bg-dark-800/55 dark:hover:border-emerald-900 dark:hover:bg-dark-800'
                ]"
              >
                <div class="flex items-start justify-between gap-3">
                  <span :class="['text-xs font-semibold', option.enabled ? 'text-emerald-800 dark:text-emerald-200' : 'text-gray-700 dark:text-gray-300']">{{ t(option.label) }}</span>
                  <span :class="['relative mt-0.5 inline-flex h-5 w-9 flex-shrink-0 rounded-full transition-colors', option.enabled ? 'bg-emerald-600' : 'bg-gray-300 dark:bg-dark-500']">
                    <span :class="['mt-0.5 h-4 w-4 rounded-full bg-white shadow transition-transform', option.enabled ? 'translate-x-[18px]' : 'translate-x-0.5']" />
                  </span>
                </div>
                <p class="mt-1.5 text-[11px] leading-4 text-gray-500 dark:text-gray-400">{{ t(option.hint) }}</p>
              </button>
            </div>
          </div>
        </div>
        <PromptCacheCreationOptimizationControl
          v-if="showPromptCacheCreationOptimizationToggle"
          v-model:enabled="promptCacheCreationOptimizationEnabled"
          v-model:mode="promptCacheCreationOptimizationMode"
        />
        <DownstreamCacheMarkupControl
          v-if="showPromptCacheCreationOptimizationToggle"
          v-model:enabled="downstreamCacheMarkupEnabled"
          v-model:threshold-tokens="downstreamCacheMarkupThresholdTokens"
          v-model:percent="downstreamCacheMarkupPercent"
        />
        <div class="rounded-lg bg-amber-50 p-3 dark:bg-amber-900/15">
          <div class="flex items-center justify-between gap-4">
            <div>
              <label class="input-label mb-0">{{ t(upstreamStrongIsolationTitleKey) }}</label>
              <p class="mt-1 text-xs text-amber-700 dark:text-amber-300">
                {{ t(upstreamStrongIsolationHintKey) }}
              </p>
            </div>
            <button
              type="button"
              @click="upstreamStrongIsolationEnabled = !upstreamStrongIsolationEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-amber-500 focus:ring-offset-2',
                upstreamStrongIsolationEnabled ? 'bg-amber-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  upstreamStrongIsolationEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
        </div>
      </div>

      <!-- Upstream fields (only for upstream type) -->
      <div v-if="account.type === 'upstream'" class="space-y-4">
        <div>
          <label class="input-label">{{ t('admin.accounts.upstream.baseUrl') }}</label>
          <input
            v-model="editBaseUrl"
            type="text"
            class="input"
            placeholder="https://cloudcode-pa.googleapis.com"
          />
          <p class="input-hint">{{ t('admin.accounts.upstream.baseUrlHint') }}</p>
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.upstream.apiKey') }}</label>
          <input
            v-model="editApiKey"
            type="password"
            class="input font-mono"
            placeholder="sk-..."
          />
          <p class="input-hint">{{ t('admin.accounts.leaveEmptyToKeep') }}</p>
        </div>
      </div>

      <!-- Vertex Service Account -->
      <div v-if="(account.platform === 'gemini' || account.platform === 'anthropic') && account.type === 'service_account'" class="space-y-4">
        <VertexAuthFields v-if="account.platform === 'gemini'" v-model:mode="editVertexAuthMode" v-model:api-key="editVertexApiKey" editing />
        <div v-if="account.platform === 'gemini' && editVertexAuthMode === 'service_account' && isGeminiVertexApiKey">
          <label class="input-label">Service Account JSON</label>
          <textarea v-model="editVertexServiceAccountJson" class="input min-h-[120px] font-mono" autocomplete="off" />
        </div>
        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div>
            <label class="input-label">Project ID</label>
            <input
              v-model="editVertexProjectId"
              type="text"
              class="input font-mono"
              :readonly="editVertexAuthMode !== 'apikey'"
              :placeholder="t('admin.accounts.vertexProjectIdPlaceholder')"
            />
            <p class="input-hint">{{ t('admin.accounts.vertexSaJsonEditHint') }}</p>
          </div>
          <div>
            <label class="input-label">Location</label>
            <select
              v-model="editVertexLocation"
              required
              class="input font-mono"
            >
              <optgroup
                v-for="group in VERTEX_LOCATION_OPTIONS"
                :key="group.label"
                :label="group.label"
              >
                <option
                  v-for="option in group.options"
                  :key="option.value"
                  :value="option.value"
                >
                  {{ option.label }}
                </option>
              </optgroup>
            </select>
            <p class="input-hint">{{ t('admin.accounts.vertexLocationHint') }}</p>
          </div>
        </div>

        <!-- Model Restriction Section for Service Account -->
        <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
          <label class="input-label">{{ t('admin.accounts.modelRestriction') }}</label>

          <!-- Mode Toggle -->
          <div class="mb-4 flex gap-2">
            <button
              type="button"
              @click="modelRestrictionMode = 'whitelist'"
              :class="[
                'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                modelRestrictionMode === 'whitelist'
                  ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                  : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
              ]"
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
              @click="modelRestrictionMode = 'mapping'"
              :class="[
                'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                modelRestrictionMode === 'mapping'
                  ? 'bg-purple-100 text-purple-700 dark:bg-purple-900/30 dark:text-purple-400'
                  : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
              ]"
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
            <ModelWhitelistSelector :sync-active="show" v-model="allowedModels" :platform="account.platform" :account-id="account.platform === 'gemini' && !isGeminiVertexApiKey && editVertexAuthMode === 'service_account' ? account.id : undefined" />
            <p class="text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.selectedModels', { count: allowedModels.length }) }}
              <span v-if="allowedModels.length === 0 && modelMappings.length === 0">{{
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
                :key="getModelMappingKey(mapping)"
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
                  @click="removeModelMapping(index)"
                  class="rounded-lg p-2 text-red-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20"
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
              @click="addModelMapping"
              class="mb-3 w-full rounded-lg border-2 border-dashed border-gray-300 px-4 py-2 text-gray-600 transition-colors hover:border-gray-400 hover:text-gray-700 dark:border-dark-500 dark:text-gray-400 dark:hover:border-dark-400 dark:hover:text-gray-300"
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
                v-for="preset in presetMappings"
                :key="preset.label"
                type="button"
                @click="addPresetMapping(preset.from, preset.to)"
                :class="['rounded-lg px-3 py-1 text-xs transition-colors', preset.color]"
              >
                + {{ preset.label }}
              </button>
            </div>
          </div>
        </div>
      </div>

      <!-- Bedrock fields (for bedrock type, both SigV4 and API Key modes) -->
      <div v-if="account.type === 'bedrock'" class="space-y-4">
        <!-- SigV4 fields -->
        <template v-if="!isBedrockAPIKeyMode">
          <div>
            <label class="input-label">{{ t('admin.accounts.bedrockAccessKeyId') }}</label>
            <input
              v-model="editBedrockAccessKeyId"
              type="text"
              class="input font-mono"
              placeholder="AKIA..."
            />
          </div>
          <div>
            <label class="input-label">{{ t('admin.accounts.bedrockSecretAccessKey') }}</label>
            <input
              v-model="editBedrockSecretAccessKey"
              type="password"
              class="input font-mono"
              :placeholder="t('admin.accounts.bedrockSecretKeyLeaveEmpty')"
            />
            <p class="input-hint">{{ t('admin.accounts.bedrockSecretKeyLeaveEmpty') }}</p>
          </div>
          <div>
            <label class="input-label">{{ t('admin.accounts.bedrockSessionToken') }}</label>
            <input
              v-model="editBedrockSessionToken"
              type="password"
              class="input font-mono"
              :placeholder="t('admin.accounts.bedrockSecretKeyLeaveEmpty')"
            />
            <p class="input-hint">{{ t('admin.accounts.bedrockSessionTokenHint') }}</p>
          </div>
        </template>

        <!-- API Key field -->
        <div v-if="isBedrockAPIKeyMode">
          <label class="input-label">{{ t('admin.accounts.bedrockApiKeyInput') }}</label>
          <input
            v-model="editBedrockApiKeyValue"
            type="password"
            class="input font-mono"
            :placeholder="t('admin.accounts.bedrockApiKeyLeaveEmpty')"
          />
          <p class="input-hint">{{ t('admin.accounts.bedrockApiKeyLeaveEmpty') }}</p>
        </div>

        <!-- Shared: Region -->
        <div>
          <label class="input-label">{{ t('admin.accounts.bedrockRegion') }}</label>
          <input
            v-model="editBedrockRegion"
            type="text"
            class="input"
            placeholder="us-east-1"
          />
          <p class="input-hint">{{ t('admin.accounts.bedrockRegionHint') }}</p>
        </div>

        <!-- Shared: Force Global -->
        <div>
          <label class="flex items-center gap-2 cursor-pointer">
            <input
              v-model="editBedrockForceGlobal"
              type="checkbox"
              class="rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500"
            />
            <span class="text-sm text-gray-700 dark:text-gray-300">{{ t('admin.accounts.bedrockForceGlobal') }}</span>
          </label>
          <p class="input-hint mt-1">{{ t('admin.accounts.bedrockForceGlobalHint') }}</p>
        </div>

        <!-- Model Restriction for Bedrock -->
        <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
          <label class="input-label">{{ t('admin.accounts.modelRestriction') }}</label>

          <!-- Mode Toggle -->
          <div class="mb-4 flex gap-2">
            <button
              type="button"
              @click="modelRestrictionMode = 'whitelist'"
              :class="[
                'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                modelRestrictionMode === 'whitelist'
                  ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                  : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
              ]"
            >
              {{ t('admin.accounts.modelWhitelist') }}
            </button>
            <button
              type="button"
              @click="modelRestrictionMode = 'mapping'"
              :class="[
                'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                modelRestrictionMode === 'mapping'
                  ? 'bg-purple-100 text-purple-700 dark:bg-purple-900/30 dark:text-purple-400'
                  : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
              ]"
            >
              {{ t('admin.accounts.modelMapping') }}
            </button>
          </div>

          <!-- Whitelist Mode -->
          <div v-if="modelRestrictionMode === 'whitelist'">
            <ModelWhitelistSelector v-model="allowedModels" platform="anthropic" />
            <p class="text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.selectedModels', { count: allowedModels.length }) }}
              <span v-if="allowedModels.length === 0 && modelMappings.length === 0">{{ t('admin.accounts.supportsAllModels') }}</span>
            </p>
          </div>

          <!-- Mapping Mode -->
          <div v-else class="space-y-3">
            <div v-for="(mapping, index) in modelMappings" :key="getModelMappingKey(mapping)" class="flex items-center gap-2">
              <input v-model="mapping.from" type="text" class="input flex-1" :placeholder="t('admin.accounts.fromModel')" />
              <span class="text-gray-400">→</span>
              <input v-model="mapping.to" type="text" class="input flex-1" :placeholder="t('admin.accounts.toModel')" />
              <button type="button" @click="modelMappings.splice(index, 1)" class="text-red-500 hover:text-red-700">
                <Icon name="trash" size="sm" />
              </button>
            </div>
            <button type="button" @click="modelMappings.push({ from: '', to: '' })" class="btn btn-secondary text-sm">
              + {{ t('admin.accounts.addMapping') }}
            </button>
            <!-- Bedrock Preset Mappings -->
            <div class="flex flex-wrap gap-2">
              <button
                v-for="preset in bedrockPresets"
                :key="preset.from"
                type="button"
                @click="modelMappings.push({ from: preset.from, to: preset.to })"
                :class="['rounded-lg px-3 py-1 text-xs transition-colors', preset.color]"
              >
                + {{ preset.label }}
              </button>
            </div>
          </div>
        </div>

        <!-- Pool Mode Section for Bedrock -->
        <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
          <div class="mb-3 flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.poolMode') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.poolModeHint') }}
              </p>
            </div>
            <button
              type="button"
              @click="poolModeEnabled = !poolModeEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                poolModeEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  poolModeEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <div v-if="poolModeEnabled" class="rounded-lg bg-blue-50 p-3 dark:bg-blue-900/20">
            <p class="text-xs text-blue-700 dark:text-blue-400">
              <Icon name="exclamationCircle" size="sm" class="mr-1 inline" :stroke-width="2" />
              {{ t('admin.accounts.poolModeInfo') }}
            </p>
          </div>
          <div v-if="poolModeEnabled" class="mt-3 rounded-lg bg-gray-50 p-3 dark:bg-dark-700/60">
            <div class="flex items-center justify-between gap-4">
              <div>
                <label class="input-label mb-0">{{ t('admin.accounts.poolSoftCooldown') }}</label>
                <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                  {{ t('admin.accounts.poolSoftCooldownHint') }}
                </p>
              </div>
              <button
                type="button"
                @click="togglePoolSoftCooldown"
                :class="[
                  'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                  poolSoftCooldownEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
                ]"
              >
                <span
                  :class="[
                    'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                    poolSoftCooldownEnabled ? 'translate-x-5' : 'translate-x-0'
                  ]"
                />
              </button>
            </div>
            <div v-if="poolSoftCooldownEnabled" class="mt-3">
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.accounts.poolSoftCooldownErrorThreshold') }}</label>
              <input
                v-model.number="poolSoftCooldownErrorThreshold"
                type="number"
                min="1"
                :max="MAX_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD"
                step="1"
                class="input"
              />
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{
                  t('admin.accounts.poolSoftCooldownErrorThresholdHint', {
                    default: DEFAULT_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD,
                    max: MAX_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD
                  })
                }}
              </p>
            </div>
          </div>
          <div v-if="poolModeEnabled" class="mt-3">
            <label class="input-label" data-testid="pool-mode-retry-count-label">
              {{ t(upstreamConcurrencyRaceEnabled ? 'admin.accounts.upstreamConcurrencyRaceRetryCount' : 'admin.accounts.poolModeRetryCount') }}
            </label>
            <input
              v-model.number="activePoolModeRetryCount"
              type="number"
              :min="upstreamConcurrencyRaceEnabled ? 1 : 0"
              :max="poolModeRetryCountMax"
              step="1"
              class="input"
            />
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{
                t('admin.accounts.poolModeRetryCountHint', {
                  default: upstreamConcurrencyRaceEnabled ? DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT : DEFAULT_POOL_MODE_RETRY_COUNT,
                  min: upstreamConcurrencyRaceEnabled ? 1 : 0,
                  max: poolModeRetryCountMax
                })
              }}
            </p>
          </div>
          <div v-if="poolModeEnabled" class="mt-3">
            <label class="input-label">{{ t('admin.accounts.poolModeRetryStatusCodes') }}</label>
            <input
              v-model="poolModeRetryStatusCodesInput"
              type="text"
              class="input"
              :placeholder="DEFAULT_POOL_MODE_RETRY_STATUS_CODES.join(', ')"
            />
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.poolModeRetryStatusCodesHint', { default: DEFAULT_POOL_MODE_RETRY_STATUS_CODES.join(', ') }) }}
            </p>
          </div>
        </div>
      </div>

      <GrokModelDiagnostics v-if="account.platform === 'grok'" :account-id="account.id" :active="show"
        :draft-changed="grokModelDraftChanged" @synced="showGrokCatalogSyncResult" />

      <!-- Antigravity model restriction (applies to all antigravity types) -->
      <!-- Antigravity 只支持模型映射模式，不支持白名单模式 -->
      <label v-if="account.platform === 'antigravity' && account.type === 'oauth'" class="block">
        <span class="input-label">{{ t('admin.accounts.antigravityProjectIdLabel') }}</span>
        <input v-model.trim="antigravityProjectId" type="text" class="input font-mono" autocomplete="off" />
        <span class="input-hint">{{ t('admin.accounts.antigravityProjectIdHint') }}</span>
      </label>

      <div v-if="account.platform === 'antigravity'" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <label class="input-label">{{ t('admin.accounts.modelRestriction') }}</label>

        <!-- Mapping Mode Only (no toggle for Antigravity) -->
        <div>
          <div class="mb-3 rounded-lg bg-purple-50 p-3 dark:bg-purple-900/20">
            <p class="text-xs text-purple-700 dark:text-purple-400">{{ t('admin.accounts.mapRequestModels') }}</p>
          </div>

          <div class="mb-3 flex flex-wrap gap-2">
            <button
              type="button"
              @click="syncAntigravityUpstreamModels"
              :disabled="isSyncingAntigravityUpstream || !account?.id"
              class="rounded-lg border border-emerald-200 px-3 py-1.5 text-sm text-emerald-600 hover:bg-emerald-50 disabled:cursor-not-allowed disabled:opacity-60 dark:border-emerald-800 dark:text-emerald-400 dark:hover:bg-emerald-900/30"
            >
              {{ isSyncingAntigravityUpstream ? t('admin.accounts.syncUpstreamModelsLoading') : t('admin.accounts.syncUpstreamModels') }}
            </button>
            <button v-if="isSyncingAntigravityUpstream" type="button" class="btn btn-secondary text-sm" @click="invalidateAntigravitySync">{{ t('common.cancel') }}</button>
          </div>

          <div v-if="pendingAntigravityModels.length" role="status" class="mb-3 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-emerald-200 bg-emerald-50 p-3 dark:border-emerald-800 dark:bg-emerald-900/20">
            <p class="min-w-0 flex-1 text-sm text-emerald-800 dark:text-emerald-200">{{ t('admin.accounts.syncUpstreamModelsPending', { count: pendingAntigravityModels.length }) }}</p>
            <button type="button" class="btn btn-secondary shrink-0 text-sm" @click="applyAntigravityModels()">{{ t('admin.accounts.applyUpstreamModels') }}</button>
          </div>
          <div v-if="antigravityModelMappings.length > 0" class="mb-3 space-y-2">
            <div
              v-for="(mapping, index) in antigravityModelMappings"
              :key="getAntigravityModelMappingKey(mapping)"
              class="space-y-1"
            >
              <div class="flex items-center gap-2">
                <input
                  v-model="mapping.from"
                  type="text"
                  :class="[
                    'input flex-1',
                    !isValidWildcardPattern(mapping.from) ? 'border-red-500 dark:border-red-500' : '',
                    mapping.to.includes('*') ? '' : ''
                  ]"
                  :placeholder="t('admin.accounts.requestModel')"
                />
                <svg class="h-4 w-4 flex-shrink-0 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M14 5l7 7m0 0l-7 7m7-7H3" />
                </svg>
                <input
                  v-model="mapping.to"
                  type="text"
                  :class="[
                    'input flex-1',
                    mapping.to.includes('*') ? 'border-red-500 dark:border-red-500' : ''
                  ]"
                  :placeholder="t('admin.accounts.actualModel')"
                />
                <button
                  type="button"
                  @click="removeAntigravityModelMapping(index)"
                  class="rounded-lg p-2 text-red-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20"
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
              <div
                v-if="antigravityModelMetadata[mapping.to]"
                class="flex flex-wrap items-center gap-1.5 rounded-lg bg-slate-50 px-2.5 py-2 text-[11px] text-slate-600 dark:bg-dark-800 dark:text-slate-300"
                data-testid="antigravity-model-capabilities"
              >
                <span v-if="antigravityModelMetadata[mapping.to]?.display_name" class="mr-1 min-w-0 max-w-full break-words font-medium">{{ antigravityModelMetadata[mapping.to]?.display_name }}</span>
                <span v-if="antigravityModelMetadata[mapping.to]?.supports_images" class="rounded-md bg-sky-100 px-2 py-0.5 text-sky-700 dark:bg-sky-900/40 dark:text-sky-300">{{ t('admin.accounts.modelCapabilityImages') }}</span>
                <span v-if="antigravityModelMetadata[mapping.to]?.supports_thinking" class="rounded-md bg-violet-100 px-2 py-0.5 text-violet-700 dark:bg-violet-900/40 dark:text-violet-300">{{ t('admin.accounts.modelCapabilityThinking') }}</span>
                <span v-if="(antigravityModelMetadata[mapping.to]?.max_tokens ?? 0) > 0" class="rounded-md bg-white px-2 py-0.5 dark:bg-dark-700">{{ t('admin.accounts.modelCapabilityContext', { count: antigravityModelMetadata[mapping.to]?.max_tokens?.toLocaleString() }) }}</span>
                <span v-if="(antigravityModelMetadata[mapping.to]?.max_output_tokens ?? 0) > 0" class="rounded-md bg-white px-2 py-0.5 dark:bg-dark-700">{{ t('admin.accounts.modelCapabilityOutput', { count: antigravityModelMetadata[mapping.to]?.max_output_tokens?.toLocaleString() }) }}</span>
              </div>
              <!-- 校验错误提示 -->
              <p v-if="!isValidWildcardPattern(mapping.from)" class="text-xs text-red-500">
                {{ t('admin.accounts.wildcardOnlyAtEnd') }}
              </p>
              <p v-if="mapping.to.includes('*')" class="text-xs text-red-500">
                {{ t('admin.accounts.targetNoWildcard') }}
              </p>
            </div>
          </div>

          <button
            type="button"
            @click="addAntigravityModelMapping"
            class="mb-3 w-full rounded-lg border-2 border-dashed border-gray-300 px-4 py-2 text-gray-600 transition-colors hover:border-gray-400 hover:text-gray-700 dark:border-dark-500 dark:text-gray-400 dark:hover:border-dark-400 dark:hover:text-gray-300"
          >
            <svg class="mr-1 inline h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4v16m8-8H4" />
            </svg>
            {{ t('admin.accounts.addMapping') }}
          </button>

          <div class="flex flex-wrap gap-2">
            <button
              v-for="preset in antigravityPresetMappings"
              :key="preset.label"
              type="button"
              @click="addAntigravityPresetMapping(preset.from, preset.to)"
              :class="['rounded-lg px-3 py-1 text-xs transition-colors', preset.color]"
            >
              + {{ preset.label }}
            </button>
          </div>
        </div>
      </div>

      <!-- Temp Unschedulable Rules -->
      <div class="border-t border-gray-200 pt-4 dark:border-dark-600 space-y-4">
        <div class="mb-3 flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.tempUnschedulable.title') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.tempUnschedulable.hint') }}
            </p>
          </div>
          <button
            type="button"
            @click="tempUnschedEnabled = !tempUnschedEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              tempUnschedEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                tempUnschedEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>

        <div v-if="tempUnschedEnabled" class="space-y-3">
          <div class="rounded-lg bg-blue-50 p-3 dark:bg-blue-900/20">
            <p class="text-xs text-blue-700 dark:text-blue-400">
              <Icon name="exclamationTriangle" size="sm" class="mr-1 inline" :stroke-width="2" />
              {{ t('admin.accounts.tempUnschedulable.notice') }}
            </p>
          </div>

          <div class="flex flex-wrap gap-2">
            <button
              v-for="preset in tempUnschedPresets"
              :key="preset.label"
              type="button"
              @click="addTempUnschedRule(preset.rule)"
              class="rounded-lg bg-gray-100 px-3 py-1.5 text-xs font-medium text-gray-600 transition-colors hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-300 dark:hover:bg-dark-500"
            >
              + {{ preset.label }}
            </button>
          </div>

          <div v-if="tempUnschedRules.length > 0" class="space-y-3">
            <div
              v-for="(rule, index) in tempUnschedRules"
              :key="getTempUnschedRuleKey(rule)"
              class="rounded-lg border border-gray-200 p-3 dark:border-dark-600"
            >
              <div class="mb-2 flex items-center justify-between">
                <span class="text-xs font-medium text-gray-500 dark:text-gray-400">
                  {{ t('admin.accounts.tempUnschedulable.ruleIndex', { index: index + 1 }) }}
                </span>
                <div class="flex items-center gap-2">
                  <button
                    type="button"
                    :disabled="index === 0"
                    @click="moveTempUnschedRule(index, -1)"
                    class="rounded p-1 text-gray-400 transition-colors hover:text-gray-600 disabled:cursor-not-allowed disabled:opacity-40 dark:hover:text-gray-200"
                  >
                    <Icon name="chevronUp" size="sm" :stroke-width="2" />
                  </button>
                  <button
                    type="button"
                    :disabled="index === tempUnschedRules.length - 1"
                    @click="moveTempUnschedRule(index, 1)"
                    class="rounded p-1 text-gray-400 transition-colors hover:text-gray-600 disabled:cursor-not-allowed disabled:opacity-40 dark:hover:text-gray-200"
                  >
                    <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
                    </svg>
                  </button>
                  <button
                    type="button"
                    @click="removeTempUnschedRule(index)"
                    class="rounded p-1 text-red-500 transition-colors hover:text-red-600"
                  >
                    <Icon name="x" size="sm" :stroke-width="2" />
                  </button>
                </div>
              </div>

              <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div>
                  <label class="input-label">{{ t('admin.accounts.tempUnschedulable.scope') }}</label>
                  <select v-model="rule.scope" class="input">
                    <option value="model">{{ t('admin.accounts.tempUnschedulable.scopeModel') }}</option>
                    <option value="account">{{ t('admin.accounts.tempUnschedulable.scopeAccount') }}</option>
                  </select>
                </div>
                <div>
                  <label class="input-label">{{ t('admin.accounts.tempUnschedulable.errorCode') }}</label>
                  <input
                    v-model.number="rule.error_code"
                    type="number"
                    min="100"
                    max="599"
                    class="input"
                    :placeholder="t('admin.accounts.tempUnschedulable.errorCodePlaceholder')"
                  />
                </div>
                <div>
                  <label class="input-label">{{ t('admin.accounts.tempUnschedulable.durationMinutes') }}</label>
                  <input
                    v-model.number="rule.duration_minutes"
                    type="number"
                    min="1"
                    class="input"
                    :placeholder="t('admin.accounts.tempUnschedulable.durationPlaceholder')"
                  />
                </div>
                <div class="sm:col-span-2">
                  <label class="input-label">{{ t('admin.accounts.tempUnschedulable.keywords') }}</label>
                  <input
                    v-model="rule.keywords"
                    type="text"
                    class="input"
                    :placeholder="t('admin.accounts.tempUnschedulable.keywordsPlaceholder')"
                  />
                  <p class="input-hint">{{ t('admin.accounts.tempUnschedulable.keywordsHint') }}</p>
                </div>
                <div class="sm:col-span-2">
                  <label class="input-label">{{ t('admin.accounts.tempUnschedulable.description') }}</label>
                  <input
                    v-model="rule.description"
                    type="text"
                    class="input"
                    :placeholder="t('admin.accounts.tempUnschedulable.descriptionPlaceholder')"
                  />
                </div>
              </div>
            </div>
          </div>

          <button
            type="button"
            @click="addTempUnschedRule()"
            class="w-full rounded-lg border-2 border-dashed border-gray-300 px-4 py-2 text-sm text-gray-600 transition-colors hover:border-gray-400 hover:text-gray-700 dark:border-dark-500 dark:text-gray-400 dark:hover:border-dark-400 dark:hover:text-gray-300"
          >
            <svg
              class="mr-1 inline h-4 w-4"
              fill="none"
              viewBox="0 0 24 24"
              stroke="currentColor"
            >
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4v16m8-8H4" />
            </svg>
            {{ t('admin.accounts.tempUnschedulable.addRule') }}
          </button>
        </div>
      </div>

      <!-- Intercept Warmup Requests (Anthropic/Antigravity) -->
      <div
        v-if="account?.platform === 'anthropic' || account?.platform === 'antigravity'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{
              t('admin.accounts.interceptWarmupRequests')
            }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.interceptWarmupRequestsDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="interceptWarmupRequests = !interceptWarmupRequests"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              interceptWarmupRequests ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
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

      <div v-if="!isSparkShadowAccount">
        <div class="mb-1 flex items-center gap-2">
          <label class="input-label mb-0">{{ t('admin.accounts.proxy') }}</label>
          <ProxyAdBanner />
        </div>
        <ProxySelector :model-value="form.proxy_id ?? null" :proxies="proxies" @update:model-value="form.proxy_id = $event" />
      </div>

      <UpstreamRequestIdHeaderField v-model="upstreamRequestIdHeader" :platform="account.platform" :type="account.type" />

      <div class="grid grid-cols-2 gap-4 lg:grid-cols-4">
        <div>
          <label class="input-label">{{ t('admin.accounts.concurrency') }}</label>
          <input v-model.number="form.concurrency" type="number" min="1" class="input"
            @input="form.concurrency = Math.max(1, form.concurrency || 1)" />
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.loadFactor') }}</label>
          <input v-model.number="form.load_factor" type="number" min="1"
            class="input" :placeholder="String(form.concurrency || 1)"
            @input="form.load_factor = (form.load_factor &amp;&amp; form.load_factor >= 1) ? form.load_factor : null" />
          <p class="input-hint">{{ t('admin.accounts.loadFactorHint') }}</p>
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.priority') }}</label>
          <input
            v-model.number="form.priority"
            type="number"
            min="1"
            class="input"
            data-tour="account-form-priority"
          />
          <p class="input-hint">{{ t('admin.accounts.priorityHint') }}</p>
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.billingRateMultiplier') }}</label>
          <input
            v-model.number="form.rate_multiplier"
            type="number"
            min="0"
            step="0.001"
            class="input disabled:cursor-not-allowed disabled:opacity-60"
            data-testid="account-rate-multiplier"
            :disabled="upstreamBillingRateSyncEnabled"
          />
          <p class="input-hint">
            {{ t(upstreamBillingRateSyncEnabled ? 'admin.accounts.upstreamBilling.syncRateManagedHint' : 'admin.accounts.billingRateMultiplierHint') }}
          </p>
          <div v-if="showUpstreamBillingProbeConfig" class="mt-3 flex items-center justify-between gap-3">
            <div class="min-w-0">
              <p class="text-xs font-medium text-gray-700 dark:text-gray-200">
                {{ t('admin.accounts.upstreamBilling.syncRate') }}
              </p>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.upstreamBilling.syncRateHint') }}
              </p>
            </div>
            <button
              type="button"
              data-testid="upstream-billing-rate-sync"
              :aria-label="t('admin.accounts.upstreamBilling.syncRate')"
              :class="[
                'relative inline-flex h-6 w-11 flex-none rounded-full border-2 border-transparent transition-colors focus:outline-none focus:ring-2 focus:ring-primary-500',
                upstreamBillingRateSyncEnabled ? 'bg-emerald-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
              @click="toggleUpstreamBillingRateSync"
            >
              <span :class="['pointer-events-none inline-block h-5 w-5 rounded-full bg-white shadow transition-transform', upstreamBillingRateSyncEnabled ? 'translate-x-5' : 'translate-x-0']" />
            </button>
          </div>
        </div>
      </div>
      <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <label class="input-label">{{ t('admin.accounts.expiresAt') }}</label>
        <input v-model="expiresAtInput" type="datetime-local" class="input" />
        <p class="input-hint">{{ t('admin.accounts.expiresAtHint') }}</p>
      </div>

      <div
        v-if="account?.platform === 'openai' && !isSparkShadowAccount && (account?.type === 'oauth' || account?.type === 'setup-token' || account?.type === 'apikey')"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between gap-4">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.longContextBilling') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.longContextBillingDesc') }}
            </p>
          </div>
          <button
            type="button"
            data-testid="openai-long-context-billing-toggle"
            role="switch"
            :aria-checked="openAILongContextBillingEnabled"
            @click="openAILongContextBillingEnabled = !openAILongContextBillingEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openAILongContextBillingEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openAILongContextBillingEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <OpenAIServiceTierBillingControl
        v-if="account.platform === 'openai' && account.type === 'apikey' && !isSparkShadowAccount"
        v-model="openAIRelayServiceTier"
        :disabled="!isCustomOpenAIBaseUrl(editBaseUrl)"
      />
      <div v-if="account.platform === 'openai' && !isSparkShadowAccount && (account.type === 'oauth' || account.type === 'apikey')" class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-600">
        <label v-if="account.type === 'oauth'" class="flex items-start gap-3">
          <input v-model="openaiFlattenNamespacesEnabled" type="checkbox" class="mt-1 rounded border-gray-300 text-primary-600 focus:ring-primary-500" data-testid="openai-flatten-namespaces" />
          <span class="text-sm">
            {{ t('admin.accounts.openai.flattenNamespaces') }}
            <span class="mt-1 block text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.flattenNamespacesDesc') }}</span>
          </span>
        </label>
        <label v-if="account.type === 'apikey'" class="flex items-start gap-3">
          <input v-model="openAIImagesURLToBase64Enabled" type="checkbox" class="mt-1 rounded border-gray-300 text-primary-600 focus:ring-primary-500" data-testid="openai-images-url-to-base64" />
          <span class="text-sm">
            {{ t('admin.accounts.openai.imagesUrlToB64Json') }}
            <span class="mt-1 block text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.imagesUrlToB64JsonDesc') }}</span>
          </span>
        </label>
      </div>

      <OpenAIImageSizeTiersField v-if="account.platform === 'openai' && !isSparkShadowAccount" v-model="openAIImageSizeTiers" class="border-t border-gray-200 pt-4 dark:border-dark-600" />

      <!-- OpenAI 自动透传开关（OAuth/API Key） -->
      <div
        v-if="account?.platform === 'openai' && (account?.type === 'oauth' || account?.type === 'apikey') && !isSparkShadowAccount"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.oauthPassthrough') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.oauthPassthroughDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="openaiPassthroughEnabled = !openaiPassthroughEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiPassthroughEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiPassthroughEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>

        <label v-if="openaiPassthroughEnabled && !isImagePoolModeAccount(account)" class="mt-3 flex items-start gap-3">
          <input v-model="openaiPassthroughModelFilterEnabled" type="checkbox" class="mt-1 rounded border-gray-300 text-primary-600 focus:ring-primary-500" data-testid="openai-passthrough-model-filter" />
          <span class="text-sm">
            {{ t('admin.accounts.openai.passthroughModelFilter') }}
            <span class="mt-1 block text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.passthroughModelFilterDesc') }}</span>
          </span>
        </label>

        <div
          v-if="(account?.type === 'oauth' || account?.type === 'apikey') && openaiPassthroughEnabled"
          class="mt-4 border-l-2 border-primary-200 pl-3 dark:border-primary-800"
        >
          <div class="flex items-center justify-between gap-4">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.openai.responsesPassthroughCompat') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.openai.responsesPassthroughCompatDesc') }}
              </p>
            </div>
            <button
              type="button"
              @click="openAIResponsesPassthroughCompatEnabled = !openAIResponsesPassthroughCompatEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                openAIResponsesPassthroughCompatEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  openAIResponsesPassthroughCompatEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>

          <div class="mt-4 flex items-center justify-between gap-4">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.openai.responsesArgumentsObjectCompat') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.openai.responsesArgumentsObjectCompatDesc') }}
              </p>
            </div>
            <button
              type="button"
              @click="openAIResponsesArgumentsObjectCompatEnabled = !openAIResponsesArgumentsObjectCompatEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                openAIResponsesArgumentsObjectCompatEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  openAIResponsesArgumentsObjectCompatEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
        </div>
      </div>

      <!-- OpenAI Codex 图片工具账号级覆盖 -->
      <div
        v-if="account?.platform === 'openai' && (account?.type === 'oauth' || account?.type === 'setup-token' || account?.type === 'apikey') && !isSparkShadowAccount"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="overflow-hidden rounded-lg border border-sky-100 bg-sky-50/60 shadow-sm dark:border-sky-900/50 dark:bg-sky-950/20">
          <div class="flex items-start gap-3 px-4 py-3">
            <div class="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-md bg-white text-sky-600 shadow-sm ring-1 ring-sky-100 dark:bg-dark-800 dark:text-sky-300 dark:ring-sky-900/60">
              <Icon name="sparkles" size="sm" />
            </div>
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-2">
                <label class="input-label mb-0">{{ t('admin.accounts.openai.codexImageTool') }}</label>
                <span
                  class="rounded-full px-2 py-0.5 text-[11px] font-medium"
                  :class="codexImageGenerationBridgeBadgeClass"
                >
                  {{ codexImageGenerationBridgeBadgeLabel }}
                </span>
              </div>
              <p class="mt-1 text-xs leading-5 text-slate-600 dark:text-slate-300">
                {{ t('admin.accounts.openai.codexImageToolDesc') }}
              </p>
            </div>
          </div>
          <div class="border-t border-sky-100 bg-white/70 p-2 dark:border-sky-900/50 dark:bg-dark-800/70">
            <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <button
                v-for="option in codexImageGenerationBridgeOptions"
                :key="option.value"
                type="button"
                :data-testid="`codex-image-tool-${option.value}`"
                @click="codexImageGenerationBridgeMode = option.value"
                :class="[
                  'group flex min-h-[62px] items-start gap-2 rounded-md border px-3 py-2 text-left transition-all',
                  codexImageGenerationBridgeMode === option.value
                    ? option.selectedCardClass
                    : 'border-transparent bg-transparent text-slate-600 hover:border-gray-200 hover:bg-gray-50 dark:text-slate-300 dark:hover:border-dark-500 dark:hover:bg-dark-700'
                ]"
              >
                <span
                  :class="[
                    'mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full border transition-colors',
                    codexImageGenerationBridgeMode === option.value
                      ? option.selectedDotClass
                      : 'border-gray-300 text-transparent group-hover:border-gray-400 dark:border-dark-500'
                  ]"
                >
                  <Icon name="check" size="xs" :stroke-width="2" />
                </span>
                <span class="min-w-0">
                  <span class="block text-sm font-medium">{{ option.label }}</span>
                  <span class="mt-0.5 block text-xs leading-4 text-slate-500 dark:text-slate-400">{{ option.description }}</span>
                </span>
              </button>
            </div>
          </div>
        </div>
      </div>

      <!-- OpenAI Codex video_read bridge account override -->
      <div v-if="account?.platform === 'openai' && account?.type === 'oauth' && !isSparkShadowAccount" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="overflow-hidden rounded-lg border border-indigo-100 bg-indigo-50/50 shadow-sm dark:border-indigo-900/50 dark:bg-indigo-950/20">
          <div class="flex flex-wrap items-start justify-between gap-3 px-4 py-3">
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-2">
                <label class="input-label mb-0">{{ t('admin.accounts.openai.codexVideoReadBridge') }}</label>
                <span class="rounded-full px-2 py-0.5 text-[11px] font-medium" :class="codexVideoReadBridgeBadgeClass">{{ codexVideoReadBridgeBadgeLabel }}</span>
              </div>
              <p class="mt-1 text-xs leading-5 text-slate-600 dark:text-slate-300">{{ t('admin.accounts.openai.codexVideoReadBridgeDesc') }}</p>
            </div>
          </div>
          <div class="border-t border-indigo-100 bg-white/70 p-2 dark:border-indigo-900/50 dark:bg-dark-800/70">
            <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
              <button v-for="option in codexVideoReadBridgeOptions" :key="option.value" type="button" :aria-pressed="codexVideoReadBridgeMode === option.value" :data-testid="`codex-video-read-bridge-${option.value}`" @click="codexVideoReadBridgeMode = option.value" :class="['group flex min-h-[62px] items-start gap-2 rounded-md border px-3 py-2 text-left transition-all', codexVideoReadBridgeMode === option.value ? option.selectedCardClass : 'border-transparent bg-transparent text-slate-600 hover:border-gray-200 hover:bg-gray-50 dark:text-slate-300 dark:hover:border-dark-500 dark:hover:bg-dark-700']">
                <span :class="['mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full border transition-colors', codexVideoReadBridgeMode === option.value ? option.selectedDotClass : 'border-gray-300 text-transparent group-hover:border-gray-400 dark:border-dark-500']"><Icon name="check" size="xs" :stroke-width="2" /></span>
                <span class="min-w-0 flex-1"><span class="block break-words text-sm font-medium">{{ option.label }}</span><span class="mt-0.5 block break-words text-xs leading-4 text-slate-500 dark:text-slate-400">{{ option.description }}</span></span>
              </button>
            </div>
          </div>
        </div>
      </div>

      <!-- OpenAI WS Mode 三态（off/ctx_pool/passthrough） -->
      <div
        v-if="account?.platform === 'openai' && (account?.type === 'oauth' || account?.type === 'apikey') && !isSparkShadowAccount"
        class="space-y-4 border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.wsMode') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.wsModeDesc') }}
            </p>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t(openAIWSModeConcurrencyHintKey) }}
            </p>
          </div>
          <div class="w-52">
            <Select v-model="openaiResponsesWebSocketV2Mode" data-testid="edit-openai-ws-mode-select" :options="openAIWSModeOptions" />
          </div>
        </div>
        <div v-if="account?.type === 'oauth'" class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.oauthChatGPTPreambleFlush') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.oauthChatGPTPreambleFlushDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="openaiOAuthChatGPTPreambleFlushEnabled = !openaiOAuthChatGPTPreambleFlushEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiOAuthChatGPTPreambleFlushEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiOAuthChatGPTPreambleFlushEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <div v-if="account?.type === 'oauth'" class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.oauthChatGPTSSECommentPreflush') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.oauthChatGPTSSECommentPreflushDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="openaiOAuthChatGPTSSECommentPreflushEnabled = !openaiOAuthChatGPTSSECommentPreflushEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiOAuthChatGPTSSECommentPreflushEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiOAuthChatGPTSSECommentPreflushEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <div v-if="account?.type === 'oauth'" class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.oauthChatGPTSafeTokenPlaceholder') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.oauthChatGPTSafeTokenPlaceholderDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="openaiOAuthChatGPTSafeTokenPlaceholderEnabled = !openaiOAuthChatGPTSafeTokenPlaceholderEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiOAuthChatGPTSafeTokenPlaceholderEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiOAuthChatGPTSafeTokenPlaceholderEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <div
          v-if="account?.type === 'oauth'"
          :class="openAIFirstTokenTimeoutPanelClass(openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled)"
        >
          <div class="flex items-center justify-between gap-4">
            <div class="min-w-0 flex-1">
              <label class="input-label mb-0 flex flex-wrap items-center gap-2">
                <span>{{ t('admin.accounts.openai.oauthChatGPTFirstTokenTimeoutPlaceholder') }}</span>
                <span
                  v-if="openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled"
                  class="rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-medium text-amber-700 dark:bg-amber-900/40 dark:text-amber-300"
                >
                  {{ openaiOAuthChatGPTFirstTokenTimeoutPlaceholderMs }} ms
                </span>
              </label>
              <p :class="openAIFirstTokenTimeoutDescClass(openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled)">
                {{ t('admin.accounts.openai.oauthChatGPTFirstTokenTimeoutPlaceholderDesc') }}
              </p>
            </div>
            <button
              type="button"
              data-testid="oauth-first-token-timeout-placeholder-toggle"
              @click="toggleOpenAIFirstTokenTimeoutPlaceholder('oauth')"
              :class="openAIFirstTokenTimeoutSwitchClass(openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled)"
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
            class="mt-3 rounded-md border border-amber-200/80 bg-white/70 p-3 dark:border-amber-800/70 dark:bg-dark-900/40"
          >
            <div class="flex items-center justify-between gap-4">
              <div class="min-w-0 flex-1">
                <label class="input-label mb-0 flex flex-wrap items-center gap-2">
                  <span>{{ t('admin.accounts.openai.firstTokenTimeoutPlaceholderGuard') }}</span>
                  <span
                    v-if="openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled"
                    class="rounded-full bg-emerald-100 px-2 py-0.5 text-[11px] font-medium text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300"
                  >
                    {{ openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMs }} ms
                  </span>
                </label>
                <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                  {{ t('admin.accounts.openai.firstTokenTimeoutPlaceholderGuardDesc') }}
                </p>
              </div>
              <button
                type="button"
                @click="
                  openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled =
                    !openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled
                "
                :class="openAIFirstTokenTimeoutSwitchClass(openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled)"
              >
                <span
                  :class="[
                    'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                    openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled ? 'translate-x-5' : 'translate-x-0'
                  ]"
                />
              </button>
            </div>
          </div>
          <div v-if="openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled" class="mt-3 flex justify-end">
            <button type="button" class="btn btn-secondary inline-flex items-center gap-1.5 text-xs" @click="resetOpenAIFirstTokenTimeoutStages('oauth')">
              <Icon name="refresh" size="xs" />
              {{ t('admin.accounts.openai.firstTokenTimeoutResetToGateway') }}
            </button>
          </div>
          <OpenAIApiKeyFirstTokenTimeoutStages
            v-if="openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled"
            v-model="openaiOAuthFirstTokenTimeoutStageConfig"
            :guard-enabled="openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled"
          />
        </div>
        <div v-if="showOpenAIAPIKeyTextStreamToggles" class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.apiKeyPreambleFlush') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.apiKeyPreambleFlushDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="openaiAPIKeyPreambleFlushEnabled = !openaiAPIKeyPreambleFlushEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiAPIKeyPreambleFlushEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiAPIKeyPreambleFlushEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <div v-if="showOpenAIAPIKeyTextStreamToggles" class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.apiKeySSECommentPreflush') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.apiKeySSECommentPreflushDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="openaiAPIKeySSECommentPreflushEnabled = !openaiAPIKeySSECommentPreflushEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiAPIKeySSECommentPreflushEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiAPIKeySSECommentPreflushEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <div v-if="showOpenAIAPIKeyTextStreamToggles" class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.apiKeySafeTokenPlaceholder') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.apiKeySafeTokenPlaceholderDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="openaiAPIKeySafeTokenPlaceholderEnabled = !openaiAPIKeySafeTokenPlaceholderEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiAPIKeySafeTokenPlaceholderEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiAPIKeySafeTokenPlaceholderEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <div
          v-if="showOpenAIAPIKeyTextStreamToggles"
          :class="openAIFirstTokenTimeoutPanelClass(openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled)"
        >
          <div class="flex items-center justify-between gap-4">
            <div class="min-w-0 flex-1">
              <label class="input-label mb-0 flex flex-wrap items-center gap-2">
                <span>{{ t('admin.accounts.openai.apiKeyFirstTokenTimeoutPlaceholder') }}</span>
                <span
                  v-if="openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled"
                  class="rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-medium text-amber-700 dark:bg-amber-900/40 dark:text-amber-300"
                >
                  {{ openaiAPIKeyFirstTokenTimeoutPlaceholderMs }} ms
                </span>
              </label>
              <p :class="openAIFirstTokenTimeoutDescClass(openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled)">
                {{ t('admin.accounts.openai.apiKeyFirstTokenTimeoutPlaceholderDesc') }}
              </p>
            </div>
            <button
              type="button"
              data-testid="apikey-first-token-timeout-placeholder-toggle"
              @click="toggleOpenAIFirstTokenTimeoutPlaceholder('apikey')"
              :class="openAIFirstTokenTimeoutSwitchClass(openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled)"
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
            class="mt-3 rounded-md border border-amber-200/80 bg-white/70 p-3 dark:border-amber-800/70 dark:bg-dark-900/40"
          >
            <div class="flex items-center justify-between gap-4">
              <div class="min-w-0 flex-1">
                <label class="input-label mb-0 flex flex-wrap items-center gap-2">
                  <span>{{ t('admin.accounts.openai.firstTokenTimeoutPlaceholderGuard') }}</span>
                  <span
                    v-if="openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled"
                    class="rounded-full bg-emerald-100 px-2 py-0.5 text-[11px] font-medium text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300"
                  >
                    {{ openaiAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMs }} ms
                  </span>
                </label>
                <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                  {{ t('admin.accounts.openai.firstTokenTimeoutPlaceholderGuardDesc') }}
                </p>
              </div>
              <button
                type="button"
                @click="
                  openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled =
                    !openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled
                "
                :class="openAIFirstTokenTimeoutSwitchClass(openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled)"
              >
                <span
                  :class="[
                    'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                    openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled ? 'translate-x-5' : 'translate-x-0'
                  ]"
                />
              </button>
            </div>
          </div>
        <div v-if="openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled" class="mt-3 flex justify-end">
          <button type="button" class="btn btn-secondary inline-flex items-center gap-1.5 text-xs" @click="resetOpenAIFirstTokenTimeoutStages('apikey')">
            <Icon name="refresh" size="xs" />
            {{ t('admin.accounts.openai.firstTokenTimeoutResetToGateway') }}
          </button>
        </div>
        <OpenAIApiKeyFirstTokenTimeoutStages
          v-if="openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled"
          v-model="openaiAPIKeyFirstTokenTimeoutStageConfig"
          :guard-enabled="openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled"
          />
        </div>
      </div>

      <!-- OpenAI APIKey Responses API support mode -->
      <div
        v-if="account?.platform === 'openai' && account?.type === 'apikey'"
        class="space-y-4 border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between gap-4">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.responsesMode') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.responsesModeDesc') }}
            </p>
          </div>
          <div class="w-56">
            <Select
              v-model="openAIResponsesMode"
              :options="openAIResponsesModeOptions"
              :disabled="!openAITextGenerationCapabilityEnabled"
              data-testid="openai-responses-mode-select"
            />
          </div>
        </div>
        <div
          v-if="openAITextGenerationCapabilityEnabled"
          class="rounded-lg bg-gray-50 px-3 py-2 text-xs text-gray-600 dark:bg-dark-700 dark:text-gray-300"
        >
          <span class="font-medium">{{ t(openAIResponsesStatusKey) }}</span>
        </div>
        <div
          v-else
          class="rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:bg-amber-900/20 dark:text-amber-300"
          data-testid="openai-responses-mode-not-applicable"
        >
          {{ t('admin.accounts.openai.responsesModeTextDisabledHint') }}
        </div>
        <div>
          <label for="openai-image-input-models-edit" class="input-label">{{ t('admin.accounts.openai.imageInputModels') }}</label>
          <textarea
            id="openai-image-input-models-edit"
            v-model="openAIImageInputModels"
            class="input w-full resize-y font-mono text-sm"
            rows="2"
            spellcheck="false"
            aria-describedby="openai-image-input-models-edit-hint"
          />
          <p id="openai-image-input-models-edit-hint" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.openai.imageInputModelsHint') }}
          </p>
        </div>
        <div>
          <label class="input-label mb-2 block">{{ t('admin.accounts.openai.endpointCapabilities') }}</label>
          <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
            <label
              v-for="option in openAIEndpointCapabilityOptions"
              :key="option.value"
              class="flex cursor-pointer items-center gap-2 rounded-lg border border-gray-200 px-3 py-2 text-sm dark:border-dark-600"
            >
              <input
                type="checkbox"
                class="rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500"
                :data-testid="`openai-endpoint-capability-${option.value}`"
                :checked="openAIEndpointCapabilities.includes(option.value)"
                @change="toggleOpenAIEndpointCapability(option.value, $event)"
              />
              <span class="text-gray-700 dark:text-gray-200">{{ option.label }}</span>
            </label>
          </div>
          <p class="input-hint">{{ t('admin.accounts.openai.endpointCapabilitiesDesc') }}</p>
          <SeedanceControl v-model="seedanceEnabled" class="mt-4" />
          <VideoRelayControl v-model="videoRelayEnabled" :disabled="videoRelayBlocked" />
        </div>
      </div>

      <!-- Anthropic API Key 自动透传开关 -->
      <div
        v-if="account?.platform === 'anthropic' && account?.type === 'apikey'"
        class="space-y-4 border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.anthropic.apiKeyPassthrough') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.anthropic.apiKeyPassthroughDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="anthropicPassthroughEnabled = !anthropicPassthroughEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              anthropicPassthroughEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                anthropicPassthroughEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <div
        v-if="account?.platform === 'anthropic' && account?.type === 'apikey'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.anthropic.kiroMode') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.anthropic.kiroModeDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="anthropicKiroEnabled = !anthropicKiroEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              anthropicKiroEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                anthropicKiroEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <!-- API Key Messages web search emulation -->
      <div
        v-if="(account?.platform === 'anthropic' || account?.platform === 'openai') && account?.type === 'apikey' && webSearchGlobalEnabled"
        class="rounded-xl border border-primary-100 bg-primary-50/40 p-4 dark:border-primary-900/50 dark:bg-primary-950/20"
      >
        <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div class="min-w-0 flex-1">
            <label class="input-label mb-0">{{ t('admin.accounts.anthropic.webSearchEmulation') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.anthropic.webSearchEmulationDesc') }}
            </p>
          </div>
          <select v-model="webSearchEmulationMode" class="input w-full shrink-0 text-sm sm:w-28"
            :aria-label="t('admin.accounts.anthropic.webSearchEmulation')">
            <option value="default">{{ t('admin.accounts.anthropic.webSearchDefault') }}</option>
            <option value="enabled">{{ t('admin.accounts.anthropic.webSearchEnabled') }}</option>
            <option value="disabled">{{ t('admin.accounts.anthropic.webSearchDisabled') }}</option>
          </select>
        </div>
      </div>

      <!-- 配额控制 (Anthropic apikey/bedrock: 配额限制 + 亲和) -->
      <div
        v-if="account?.platform === 'anthropic' && (account?.type === 'apikey' || account?.type === 'bedrock')"
        class="border-t border-gray-200 pt-4 dark:border-dark-600 space-y-4"
      >
        <div class="mb-3">
          <h3 class="input-label mb-0 text-base font-semibold">{{ t('admin.accounts.quotaControl.title') }}</h3>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.quotaControl.hint') }}
          </p>
        </div>
        <QuotaLimitCard
          :totalLimit="editQuotaLimit"
          :dailyLimit="editQuotaDailyLimit"
          :weeklyLimit="editQuotaWeeklyLimit"
          :dailyResetMode="editDailyResetMode"
          :dailyResetHour="editDailyResetHour"
          :weeklyResetMode="editWeeklyResetMode"
          :weeklyResetDay="editWeeklyResetDay"
          :weeklyResetHour="editWeeklyResetHour"
          :resetTimezone="editResetTimezone"
          :quotaNotifyGlobalEnabled="quotaNotifyGlobalEnabled"
          :quotaNotifyDailyEnabled="quotaNotifyState.daily.enabled"
          :quotaNotifyDailyThreshold="quotaNotifyState.daily.threshold"
          :quotaNotifyDailyThresholdType="quotaNotifyState.daily.thresholdType"
          :quotaNotifyWeeklyEnabled="quotaNotifyState.weekly.enabled"
          :quotaNotifyWeeklyThreshold="quotaNotifyState.weekly.threshold"
          :quotaNotifyWeeklyThresholdType="quotaNotifyState.weekly.thresholdType"
          :quotaNotifyTotalEnabled="quotaNotifyState.total.enabled"
          :quotaNotifyTotalThreshold="quotaNotifyState.total.threshold"
          :quotaNotifyTotalThresholdType="quotaNotifyState.total.thresholdType"
          @update:totalLimit="editQuotaLimit = $event"
          @update:dailyLimit="editQuotaDailyLimit = $event"
          @update:weeklyLimit="editQuotaWeeklyLimit = $event"
          @update:dailyResetMode="editDailyResetMode = $event"
          @update:dailyResetHour="editDailyResetHour = $event"
          @update:weeklyResetMode="editWeeklyResetMode = $event"
          @update:weeklyResetDay="editWeeklyResetDay = $event"
          @update:weeklyResetHour="editWeeklyResetHour = $event"
          @update:resetTimezone="editResetTimezone = $event"
          @update:quotaNotifyDailyEnabled="quotaNotifyState.daily.enabled = $event"
          @update:quotaNotifyDailyThreshold="quotaNotifyState.daily.threshold = $event"
          @update:quotaNotifyDailyThresholdType="quotaNotifyState.daily.thresholdType = $event"
          @update:quotaNotifyWeeklyEnabled="quotaNotifyState.weekly.enabled = $event"
          @update:quotaNotifyWeeklyThreshold="quotaNotifyState.weekly.threshold = $event"
          @update:quotaNotifyWeeklyThresholdType="quotaNotifyState.weekly.thresholdType = $event"
          @update:quotaNotifyTotalEnabled="quotaNotifyState.total.enabled = $event"
          @update:quotaNotifyTotalThreshold="quotaNotifyState.total.threshold = $event"
          @update:quotaNotifyTotalThresholdType="quotaNotifyState.total.thresholdType = $event"
        />
      </div>
      <!-- 配额控制 (非 Anthropic apikey/bedrock) -->
      <div
        v-else-if="supportsAccountQuota(account)"
        class="border-t border-gray-200 pt-4 dark:border-dark-600 space-y-4"
      >
        <div class="mb-3">
          <h3 class="input-label mb-0 text-base font-semibold">{{ t('admin.accounts.quotaControl.title') }}</h3>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.quotaLimitHint') }}
          </p>
        </div>
        <QuotaLimitCard
          :totalLimit="editQuotaLimit"
          :dailyLimit="editQuotaDailyLimit"
          :weeklyLimit="editQuotaWeeklyLimit"
          :dailyResetMode="editDailyResetMode"
          :dailyResetHour="editDailyResetHour"
          :weeklyResetMode="editWeeklyResetMode"
          :weeklyResetDay="editWeeklyResetDay"
          :weeklyResetHour="editWeeklyResetHour"
          :resetTimezone="editResetTimezone"
          :quotaNotifyGlobalEnabled="quotaNotifyGlobalEnabled"
          :quotaNotifyDailyEnabled="quotaNotifyState.daily.enabled"
          :quotaNotifyDailyThreshold="quotaNotifyState.daily.threshold"
          :quotaNotifyDailyThresholdType="quotaNotifyState.daily.thresholdType"
          :quotaNotifyWeeklyEnabled="quotaNotifyState.weekly.enabled"
          :quotaNotifyWeeklyThreshold="quotaNotifyState.weekly.threshold"
          :quotaNotifyWeeklyThresholdType="quotaNotifyState.weekly.thresholdType"
          :quotaNotifyTotalEnabled="quotaNotifyState.total.enabled"
          :quotaNotifyTotalThreshold="quotaNotifyState.total.threshold"
          :quotaNotifyTotalThresholdType="quotaNotifyState.total.thresholdType"
          @update:totalLimit="editQuotaLimit = $event"
          @update:dailyLimit="editQuotaDailyLimit = $event"
          @update:weeklyLimit="editQuotaWeeklyLimit = $event"
          @update:dailyResetMode="editDailyResetMode = $event"
          @update:dailyResetHour="editDailyResetHour = $event"
          @update:weeklyResetMode="editWeeklyResetMode = $event"
          @update:weeklyResetDay="editWeeklyResetDay = $event"
          @update:weeklyResetHour="editWeeklyResetHour = $event"
          @update:resetTimezone="editResetTimezone = $event"
          @update:quotaNotifyDailyEnabled="quotaNotifyState.daily.enabled = $event"
          @update:quotaNotifyDailyThreshold="quotaNotifyState.daily.threshold = $event"
          @update:quotaNotifyDailyThresholdType="quotaNotifyState.daily.thresholdType = $event"
          @update:quotaNotifyWeeklyEnabled="quotaNotifyState.weekly.enabled = $event"
          @update:quotaNotifyWeeklyThreshold="quotaNotifyState.weekly.threshold = $event"
          @update:quotaNotifyWeeklyThresholdType="quotaNotifyState.weekly.thresholdType = $event"
          @update:quotaNotifyTotalEnabled="quotaNotifyState.total.enabled = $event"
          @update:quotaNotifyTotalThreshold="quotaNotifyState.total.threshold = $event"
          @update:quotaNotifyTotalThresholdType="quotaNotifyState.total.thresholdType = $event"
        />
      </div>

      <!-- OpenAI OAuth Codex 官方客户端限制开关 -->
      <div
        v-if="account?.platform === 'openai' && (account?.type === 'oauth' || account?.type === 'setup-token') && !isSparkShadowAccount"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.codexCLIOnly') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.codexCLIOnlyDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="codexCLIOnlyEnabled = !codexCLIOnlyEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              codexCLIOnlyEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                codexCLIOnlyEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <div
          v-if="codexCLIOnlyEnabled"
          class="mt-4 flex items-center justify-between border-l-2 border-gray-200 pl-4 dark:border-dark-600"
        >
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.codexCLIOnlyAllowClaudeCode') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.codexCLIOnlyAllowClaudeCodeDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="codexCLIOnlyAllowClaudeCodeEnabled = !codexCLIOnlyAllowClaudeCodeEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              codexCLIOnlyAllowClaudeCodeEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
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

      <!-- OpenAI OAuth account-level Codex fingerprint convergence -->
      <div
        v-if="account?.platform === 'openai' && (account?.type === 'oauth' || account?.type === 'setup-token') && !isSparkShadowAccount"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between gap-4">
          <div class="min-w-0">
            <label class="input-label mb-0">Codex 指纹收敛</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">多人共享 OAuth 账号时按账号收敛设备/会话标识；默认透传。</p>
          </div>
          <div class="w-44 flex-shrink-0">
            <Select v-model="codexFingerprintMode" :options="codexFingerprintModeOptions" />
          </div>
        </div>
      </div>

      <div
        v-if="account?.platform === 'openai' && (account.type === 'oauth' || account.type === 'setup-token') && !isSparkShadowAccount"
        class="flex items-start justify-between gap-4 border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="min-w-0">
          <p class="input-label mb-0">{{ t('admin.accounts.openai.codexCompression') }}</p>
          <p class="mt-1 text-xs leading-relaxed text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.codexCompressionDesc') }}</p>
        </div>
        <Toggle v-model="codexRequestCompression" :aria-label="t('admin.accounts.openai.codexCompression')" />
      </div>

      <!-- OpenAI OAuth subscription tier manual override -->
      <div
        v-if="account?.platform === 'openai' && (account?.type === 'oauth' || account?.type === 'setup-token') && !isSparkShadowAccount"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between gap-4">
          <div class="min-w-0">
            <label class="input-label mb-0">订阅档位（默认自动识别）</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">默认自动识别，无需手动选择；也可手动指定，刷新或 429 返回真实档位时会同步更新。</p>
          </div>
          <div class="w-44 flex-shrink-0">
            <OpenAIPlanTypeSelect v-model="editPlanType" />
          </div>
        </div>
      </div>

      <div
        v-if="account?.platform === 'openai' && (account?.type === 'oauth' || account?.type === 'apikey') && !isSparkShadowAccount"
        class="border-t border-gray-200 pt-4 dark:border-dark-600 space-y-4"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.compactMode') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.compactModeDesc') }}
            </p>
          </div>
          <div class="w-44">
            <Select v-model="openAICompactMode" :options="openAICompactModeOptions" />
          </div>
        </div>
        <div v-for="state in openAICompactStates" :key="state.protocol" class="rounded-lg bg-gray-50 px-3 py-2 text-xs text-gray-600 dark:bg-dark-700 dark:text-gray-300">
          <span class="font-medium">{{ t(state.protocol) }}: {{ t(state.statusKey) }}</span>
          <span
            v-if="state.checkedAt"
            class="ml-2 text-gray-500 dark:text-gray-400"
          >
            {{ t('admin.accounts.openai.compactLastChecked') }}:
            {{ formatDateTime(new Date(String(state.checkedAt))) }}
          </span>
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.openai.compactModelMapping') }}</label>
          <p class="input-hint">{{ t('admin.accounts.openai.compactModelMappingDesc') }}</p>
          <div v-if="openAICompactModelMappings.length > 0" class="mb-3 space-y-2">
            <div
              v-for="(mapping, index) in openAICompactModelMappings"
              :key="getOpenAICompactModelMappingKey(mapping)"
              class="flex items-center gap-2"
            >
              <input
                v-model="mapping.from"
                type="text"
                class="input flex-1"
                :placeholder="t('admin.accounts.fromModel')"
              />
              <span class="text-gray-400">→</span>
              <input
                v-model="mapping.to"
                type="text"
                class="input flex-1"
                :placeholder="t('admin.accounts.toModel')"
              />
              <button type="button" @click="removeOpenAICompactModelMapping(index)" class="text-red-500 hover:text-red-700">
                <Icon name="trash" size="sm" />
              </button>
            </div>
          </div>
          <button type="button" @click="addOpenAICompactModelMapping" class="btn btn-secondary text-sm">
            + {{ t('admin.accounts.addMapping') }}
          </button>
        </div>
      </div>

      <div>
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{
              t('admin.accounts.autoPauseOnExpired')
            }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.autoPauseOnExpiredDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="autoPauseOnExpired = !autoPauseOnExpired"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              autoPauseOnExpired ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                autoPauseOnExpired ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <div
        v-if="account?.platform === 'openai'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600 space-y-4"
      >
        <div class="space-y-2">
          <div class="flex items-center justify-between">
            <label class="input-label mb-0">{{ t('admin.accounts.autoPause5hDisabled') }}</label>
            <button
              type="button"
              @click="autoPause5hDisabled = !autoPause5hDisabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                autoPause5hDisabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
              data-testid="auto-pause-5h-disabled"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  autoPause5hDisabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <p class="input-hint">{{ t('admin.accounts.autoPauseDisabledHint') }}</p>
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.autoPause5hThreshold') }}</label>
          <input
            v-model.number="autoPause5hThreshold"
            type="number"
            min="0"
            max="100"
            step="0.1"
            class="input"
            :disabled="autoPause5hDisabled"
            data-testid="auto-pause-5h-threshold"
          />
          <p class="input-hint">{{ t('admin.accounts.autoPauseThresholdHint') }}</p>
        </div>
        <div class="space-y-2">
          <div class="flex items-center justify-between">
            <label class="input-label mb-0">{{ t('admin.accounts.autoPause7dDisabled') }}</label>
            <button
              type="button"
              @click="autoPause7dDisabled = !autoPause7dDisabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                autoPause7dDisabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
              data-testid="auto-pause-7d-disabled"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  autoPause7dDisabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <p class="input-hint">{{ t('admin.accounts.autoPauseDisabledHint') }}</p>
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.autoPause7dThreshold') }}</label>
          <input
            v-model.number="autoPause7dThreshold"
            type="number"
            min="0"
            max="100"
            step="0.1"
            class="input"
            :disabled="autoPause7dDisabled"
            data-testid="auto-pause-7d-threshold"
          />
          <p class="input-hint">{{ t('admin.accounts.autoPauseThresholdHint') }}</p>
        </div>
      </div>

      <!-- 配额控制 (Anthropic OAuth/SetupToken: 亲和 + 窗口费用 + 会话 + RPM 等) -->
      <div
        v-if="account?.platform === 'anthropic' && (account?.type === 'oauth' || account?.type === 'setup-token')"
        class="border-t border-gray-200 pt-4 dark:border-dark-600 space-y-4"
      >
        <div class="mb-3">
          <h3 class="input-label mb-0 text-base font-semibold">{{ t('admin.accounts.quotaControl.title') }}</h3>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.quotaControl.hint') }}
          </p>
        </div>

        <!-- Window Cost Limit -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <div class="mb-3 flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.quotaControl.windowCost.label') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.quotaControl.windowCost.hint') }}
              </p>
            </div>
            <button
              type="button"
              @click="windowCostEnabled = !windowCostEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                windowCostEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  windowCostEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>

          <div v-if="windowCostEnabled" class="grid grid-cols-2 gap-4">
            <div>
              <label class="input-label">{{ t('admin.accounts.quotaControl.windowCost.limit') }}</label>
              <div class="relative">
                <span class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-500 dark:text-gray-400">$</span>
                <input
                  v-model.number="windowCostLimit"
                  type="number"
                  min="0"
                  step="1"
                  class="input pl-7"
                  :placeholder="t('admin.accounts.quotaControl.windowCost.limitPlaceholder')"
                />
              </div>
              <p class="input-hint">{{ t('admin.accounts.quotaControl.windowCost.limitHint') }}</p>
            </div>
            <div>
              <label class="input-label">{{ t('admin.accounts.quotaControl.windowCost.stickyReserve') }}</label>
              <div class="relative">
                <span class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-500 dark:text-gray-400">$</span>
                <input
                  v-model.number="windowCostStickyReserve"
                  type="number"
                  min="0"
                  step="1"
                  class="input pl-7"
                  :placeholder="t('admin.accounts.quotaControl.windowCost.stickyReservePlaceholder')"
                />
              </div>
              <p class="input-hint">{{ t('admin.accounts.quotaControl.windowCost.stickyReserveHint') }}</p>
            </div>
          </div>
        </div>

        <!-- Session Limit -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <div class="mb-3 flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.quotaControl.sessionLimit.label') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.quotaControl.sessionLimit.hint') }}
              </p>
            </div>
            <button
              type="button"
              @click="sessionLimitEnabled = !sessionLimitEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                sessionLimitEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  sessionLimitEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>

          <div v-if="sessionLimitEnabled" class="grid grid-cols-2 gap-4">
            <div>
              <label class="input-label">{{ t('admin.accounts.quotaControl.sessionLimit.maxSessions') }}</label>
              <input
                v-model.number="maxSessions"
                type="number"
                min="1"
                step="1"
                class="input"
                :placeholder="t('admin.accounts.quotaControl.sessionLimit.maxSessionsPlaceholder')"
              />
              <p class="input-hint">{{ t('admin.accounts.quotaControl.sessionLimit.maxSessionsHint') }}</p>
            </div>
            <div>
              <label class="input-label">{{ t('admin.accounts.quotaControl.sessionLimit.idleTimeout') }}</label>
              <div class="relative">
                <input
                  v-model.number="sessionIdleTimeout"
                  type="number"
                  min="1"
                  step="1"
                  class="input pr-12"
                  :placeholder="t('admin.accounts.quotaControl.sessionLimit.idleTimeoutPlaceholder')"
                />
                <span class="absolute right-3 top-1/2 -translate-y-1/2 text-gray-500 dark:text-gray-400">{{ t('common.minutes') }}</span>
              </div>
              <p class="input-hint">{{ t('admin.accounts.quotaControl.sessionLimit.idleTimeoutHint') }}</p>
            </div>
          </div>
        </div>

        <!-- RPM Limit -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <div class="mb-3 flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.quotaControl.rpmLimit.label') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.quotaControl.rpmLimit.hint') }}
              </p>
            </div>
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

          <div v-if="rpmLimitEnabled" class="space-y-4">
            <div>
              <label class="input-label">{{ t('admin.accounts.quotaControl.rpmLimit.baseRpm') }}</label>
              <input
                v-model.number="baseRpm"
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
              <label class="input-label">{{ t('admin.accounts.quotaControl.rpmLimit.strategy') }}</label>
              <div class="flex gap-2">
                <button
                  type="button"
                  @click="rpmStrategy = 'tiered'"
                  :class="[
                    'flex-1 rounded-lg px-3 py-2 text-sm font-medium transition-all',
                    rpmStrategy === 'tiered'
                      ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                      : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
                  ]"
                >
                  <div class="text-center">
                    <div>{{ t('admin.accounts.quotaControl.rpmLimit.strategyTiered') }}</div>
                    <div class="mt-0.5 text-[10px] opacity-70">{{ t('admin.accounts.quotaControl.rpmLimit.strategyTieredHint') }}</div>
                  </div>
                </button>
                <button
                  type="button"
                  @click="rpmStrategy = 'sticky_exempt'"
                  :class="[
                    'flex-1 rounded-lg px-3 py-2 text-sm font-medium transition-all',
                    rpmStrategy === 'sticky_exempt'
                      ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                      : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
                  ]"
                >
                  <div class="text-center">
                    <div>{{ t('admin.accounts.quotaControl.rpmLimit.strategyStickyExempt') }}</div>
                    <div class="mt-0.5 text-[10px] opacity-70">{{ t('admin.accounts.quotaControl.rpmLimit.strategyStickyExemptHint') }}</div>
                  </div>
                </button>
              </div>
            </div>

            <div v-if="rpmStrategy === 'tiered'">
              <label class="input-label">{{ t('admin.accounts.quotaControl.rpmLimit.stickyBuffer') }}</label>
              <input
                v-model.number="rpmStickyBuffer"
                type="number"
                min="1"
                step="1"
                class="input"
                :placeholder="t('admin.accounts.quotaControl.rpmLimit.stickyBufferPlaceholder')"
              />
              <p class="input-hint">{{ t('admin.accounts.quotaControl.rpmLimit.stickyBufferHint') }}</p>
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
                @click="userMsgQueueMode = opt.value"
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

        <!-- TLS Fingerprint -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <div class="flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.quotaControl.tlsFingerprint.label') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.quotaControl.tlsFingerprint.hint') }}
              </p>
            </div>
            <button
              type="button"
              @click="tlsFingerprintEnabled = !tlsFingerprintEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                tlsFingerprintEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  tlsFingerprintEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <!-- Profile selector -->
          <div v-if="tlsFingerprintEnabled" class="mt-3">
            <select v-model="tlsFingerprintProfileId" class="input">
              <option :value="null">{{ t('admin.accounts.quotaControl.tlsFingerprint.defaultProfile') }}</option>
              <option v-if="tlsFingerprintProfiles.length > 0" :value="-1">{{ t('admin.accounts.quotaControl.tlsFingerprint.randomProfile') }}</option>
              <option v-for="p in tlsFingerprintProfiles" :key="p.id" :value="p.id">{{ p.name }}</option>
            </select>
          </div>
        </div>

        <!-- Session ID Masking -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <div class="flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.quotaControl.sessionIdMasking.label') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.quotaControl.sessionIdMasking.hint') }}
              </p>
            </div>
            <button
              type="button"
              @click="sessionIdMaskingEnabled = !sessionIdMaskingEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                sessionIdMaskingEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  sessionIdMaskingEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
        </div>

        <!-- Cache TTL Override -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <div class="flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.quotaControl.cacheTTLOverride.label') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.quotaControl.cacheTTLOverride.hint') }}
              </p>
            </div>
            <button
              type="button"
              @click="cacheTTLOverrideEnabled = !cacheTTLOverrideEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                cacheTTLOverrideEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  cacheTTLOverrideEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <div v-if="cacheTTLOverrideEnabled" class="mt-3">
            <label class="input-label text-xs">{{ t('admin.accounts.quotaControl.cacheTTLOverride.target') }}</label>
            <select
              v-model="cacheTTLOverrideTarget"
              class="mt-1 block w-full rounded-md border border-gray-300 bg-white px-3 py-2 text-sm shadow-sm focus:border-primary-500 focus:outline-none focus:ring-1 focus:ring-primary-500 dark:border-dark-500 dark:bg-dark-700 dark:text-white"
            >
              <option value="5m">5m</option>
              <option value="1h">1h</option>
            </select>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.quotaControl.cacheTTLOverride.targetHint') }}
            </p>
          </div>
        </div>

        <!-- Custom Base URL Relay -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <div class="flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.quotaControl.customBaseUrl.label') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.quotaControl.customBaseUrl.hint') }}
              </p>
            </div>
            <button
              type="button"
              @click="customBaseUrlEnabled = !customBaseUrlEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                customBaseUrlEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  customBaseUrlEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <div v-if="customBaseUrlEnabled" class="mt-3">
            <input
              v-model="customBaseUrl"
              type="text"
              class="input"
              :placeholder="t('admin.accounts.quotaControl.customBaseUrl.urlHint')"
            />
          </div>
        </div>
      </div>

      <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div>
          <label class="input-label">{{ t('common.status') }}</label>
          <Select v-model="form.status" :options="statusOptions" />
        </div>

        <!-- Mixed Scheduling (only for antigravity accounts, read-only in edit mode) -->
        <div v-if="account?.platform === 'antigravity'" class="relative flex items-center gap-2">
          <label class="flex cursor-not-allowed items-center gap-2 opacity-60">
            <input
              type="checkbox"
              v-model="mixedScheduling"
              disabled
              class="h-4 w-4 cursor-not-allowed rounded border-gray-300 text-primary-500 focus:ring-primary-500 dark:border-dark-500"
            />
            <span class="text-sm font-medium text-gray-700 dark:text-gray-300">
              {{ t('admin.accounts.mixedScheduling') }}
            </span>
          </label>
          <div class="group sm:relative">
            <span
              class="inline-flex h-4 w-4 cursor-help items-center justify-center rounded-full bg-gray-200 text-xs text-gray-500 hover:bg-gray-300 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500"
            >
              ?
            </span>
            <!-- Tooltip（向下显示避免被弹窗裁剪） -->
            <div
              class="pointer-events-none absolute left-0 top-full z-[100] mt-1.5 w-72 max-w-full rounded bg-gray-900 px-3 py-2 text-xs text-white opacity-0 transition-opacity group-hover:opacity-100 dark:bg-gray-700 sm:max-w-none"
            >
              {{ t('admin.accounts.mixedSchedulingTooltip') }}
              <div
                class="absolute bottom-full left-3 hidden border-4 border-transparent border-b-gray-900 dark:border-b-gray-700 sm:block"
              ></div>
            </div>
          </div>
        </div>
        <div v-if="account?.platform === 'antigravity'" class="relative mt-3 flex items-center gap-2">
          <label class="flex cursor-pointer items-center gap-2">
            <input
              type="checkbox"
              v-model="allowOverages"
              class="h-4 w-4 rounded border-gray-300 text-primary-500 focus:ring-primary-500 dark:border-dark-500"
            />
            <span class="text-sm font-medium text-gray-700 dark:text-gray-300">
              {{ t('admin.accounts.allowOverages') }}
            </span>
          </label>
          <div class="group sm:relative">
            <span
              class="inline-flex h-4 w-4 cursor-help items-center justify-center rounded-full bg-gray-200 text-xs text-gray-500 hover:bg-gray-300 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500"
            >
              ?
            </span>
            <div
              class="pointer-events-none absolute left-0 top-full z-[100] mt-1.5 w-72 max-w-full rounded bg-gray-900 px-3 py-2 text-xs text-white opacity-0 transition-opacity group-hover:opacity-100 dark:bg-gray-700 sm:max-w-none"
            >
              {{ t('admin.accounts.allowOveragesTooltip') }}
              <div
                class="absolute bottom-full left-3 hidden border-4 border-transparent border-b-gray-900 dark:border-b-gray-700 sm:block"
              ></div>
            </div>
          </div>
        </div>
      </div>

      <!-- Group Selection - 仅标准模式显示 -->
      <OllamaCloudUsageSettings v-if="account" :account="account" />

      <GroupSelector
        v-if="!authStore.isSimpleMode"
        v-model="form.group_ids"
        :groups="groups"
        :platform="account?.platform"
        :mixed-scheduling="mixedScheduling"
        data-tour="account-form-groups"
      />

    </form>

    <template #footer>
      <div v-if="account" class="flex justify-end gap-3">
        <button @click="handleClose" type="button" class="btn btn-secondary">
          {{ t('common.cancel') }}
        </button>
        <button
          type="submit"
          form="edit-account-form"
          :disabled="submitting"
          class="btn btn-primary"
          data-tour="account-form-submit"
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
            ></circle>
            <path
              class="opacity-75"
              fill="currentColor"
              d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"
            ></path>
          </svg>
          {{ submitting ? t('admin.accounts.updating') : t('common.update') }}
        </button>
      </div>
    </template>
  </BaseDialog>

  <!-- Mixed Channel Warning Dialog -->
  <ConfirmDialog
    :show="showMixedChannelWarning"
    :title="t('admin.accounts.mixedChannelWarningTitle')"
    :message="mixedChannelWarningMessageText"
    :confirm-text="t('common.confirm')"
    :cancel-text="t('common.cancel')"
    :danger="true"
    @confirm="handleMixedChannelConfirm"
    @cancel="handleMixedChannelCancel"
  />
</template>

<script setup lang="ts">
import { getAdditionalProvider, applyProviderConnection, providerConnection } from '@/utils/additionalProviders'
import { supportsAccountQuota } from '@/utils/accountQuota'
import type { UpstreamModelMetadata } from '@/api/admin/accounts'
import VertexAuthFields from './VertexAuthFields.vue'
import GeminiCacheCapabilityFields from './GeminiCacheCapabilityFields.vue'
import VideoRelayControl from './VideoRelayControl.vue'
import SeedanceControl from './SeedanceControl.vue'
import GrokModelDiagnostics from './GrokModelDiagnostics.vue'
import { isSeedanceEnabled } from '@/utils/seedance'
import { ref, reactive, computed, watch, onBeforeUnmount } from 'vue'
import { extractSafeApiErrorMessage, isApiRequestCancelled } from '@/utils/apiError'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { adminAPI } from '@/api/admin'
import { useQuotaNotifyState } from '@/composables/useQuotaNotifyState'
import type {
  Account,
  Proxy,
  Group,
  AdminGroup,
  CheckMixedChannelResponse,
  OpenAICompactMode,
  OpenAIResponsesMode,
  OpenAIEndpointCapability
} from '@/types'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Select from '@/components/common/Select.vue'
import OpenAIPlanTypeSelect from './OpenAIPlanTypeSelect.vue'
import Icon from '@/components/icons/Icon.vue'
import HelpTooltip from '@/components/common/HelpTooltip.vue'
import ProxySelector from '@/components/common/ProxySelector.vue'
import ProxyAdBanner from '@/components/common/ProxyAdBanner.vue'
import GroupSelector from '@/components/common/GroupSelector.vue'
import ModelWhitelistSelector from '@/components/account/ModelWhitelistSelector.vue'
import QuotaLimitCard from '@/components/account/QuotaLimitCard.vue'
import PromptCacheCreationOptimizationControl from '@/components/account/PromptCacheCreationOptimizationControl.vue'
import DownstreamCacheMarkupControl from '@/components/account/DownstreamCacheMarkupControl.vue'
import Toggle from '@/components/common/Toggle.vue'
import OpenAIServiceTierBillingControl from './OpenAIServiceTierBillingControl.vue'
import { isCustomOpenAIBaseUrl, OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_EXTRA_KEY } from './openaiServiceTierBilling'
import UpstreamRequestIdHeaderField from './UpstreamRequestIdHeaderField.vue'
import HeaderOverrideJsonTools from './HeaderOverrideJsonTools.vue'
import HeaderOverrideEditor from '@/components/account/HeaderOverrideEditor.vue'
import GrokBaseUrlPresets from '@/components/account/GrokBaseUrlPresets.vue'
import OpenAIImageSizeTiersField from './OpenAIImageSizeTiersField.vue'
import { applyOpenAIImageSizeTiersToExtra, readOpenAIImageSizeTiers } from './openaiImageSizeTiers'
import ProviderConnectionFields from '@/components/account/ProviderConnectionFields.vue'
import OpenCodeGoUsageCell from './OpenCodeGoUsageCell.vue'
import OpenCodeSettings from '@/components/account/OpenCodeSettings.vue'
import { openCodeBaseURL, readOpenCodeRules, validOpenCodeRules, type OpenCodeMode, type OpenCodeRule } from '@/utils/opencode'
import OllamaCloudUsageSettings from '@/components/account/OllamaCloudUsageSettings.vue'
import PoolModeRetryConditions from '@/components/account/PoolModeRetryConditions.vue'
import PoolModeRaceRetryConditions, { type PoolModeRaceRetryRule } from '@/components/account/PoolModeRaceRetryConditions.vue'
import OpenAIApiKeyFirstTokenTimeoutStages from '@/components/account/OpenAIApiKeyFirstTokenTimeoutStages.vue'
import {
  applyHeaderOverride,
  applyGrokOAuthBaseURL,
  applyInterceptWarmup,
  getHeaderOverrideTemplate,
  isHeaderOverrideCapable,
  isOfficialGeminiBaseURL,
  isCustomGrokBaseUrl,
  isValidHTTPBaseURL,
  splitHeaderOverridesObject,
  validateHeaderOverrideRows,
  type HeaderOverrideRow
} from '@/components/account/credentialsBuilder'
import { formatDateTime, formatDateTimeLocalInput, parseDateTimeLocalInput } from '@/utils/format'
import {
  type OpenAIApiKeyFirstTokenTimeoutStageConfig,
  type OpenAIApiKeyFirstTokenTimeoutStage,
  createDefaultOpenAIApiKeyFirstTokenTimeoutStageConfig,
  readOpenAIApiKeyFirstTokenTimeoutStageConfig,
  readOpenAIOAuthFirstTokenTimeoutStageConfig,
  validateOpenAIApiKeyFirstTokenTimeoutStageConfig
} from '@/utils/openaiFirstTokenTimeoutStages'
import { createStableObjectKeyResolver } from '@/utils/stableObjectKey'
import { resolveOpenAICompactState } from '@/utils/openaiCompact'
import { manualMultiplierFromValue } from '@/utils/upstreamBilling'
import { isImagePoolModeAccount } from '@/utils/accountPoolMode'
import UpstreamGroupPreviewControl from './UpstreamGroupPreviewControl.vue'
import { VERTEX_LOCATION_OPTIONS } from '@/constants/account'
import {
  OPENAI_WS_MODE_CTX_POOL,
  OPENAI_WS_MODE_HTTP_BRIDGE,
  OPENAI_WS_MODE_OFF,
  OPENAI_WS_MODE_PASSTHROUGH,
  isOpenAIWSModeEnabled,
  resolveOpenAIWSModeConcurrencyHintKey,
  type OpenAIWSMode,
  resolveOpenAIWSModeFromExtra
} from '@/utils/openaiWsMode'
import {
  getModelsByPlatform,
  getPresetMappingsByPlatform,
  commonErrorCodes,
  buildModelMappingObject,
  splitModelMappingObject,
  isValidWildcardPattern
} from '@/composables/useModelWhitelist'

interface Props {
  readUpstreamGroupOnOpen?: boolean
  show: boolean
  account: Account | null
  proxies: Proxy[]
  groups: AdminGroup[]
  gatewayApiKeyFirstTokenTimeoutStages?: OpenAIApiKeyFirstTokenTimeoutStage[]
  gatewayOAuthFirstTokenTimeoutStages?: OpenAIApiKeyFirstTokenTimeoutStage[]
}

const props = defineProps<Props>()
const emit = defineEmits<{
  close: []
  updated: [account: Account]
}>()

const { t } = useI18n()

const cloneFirstTokenStages = (stages?: OpenAIApiKeyFirstTokenTimeoutStage[]): OpenAIApiKeyFirstTokenTimeoutStageConfig => ({
  stages: (stages?.length ? stages : createDefaultOpenAIApiKeyFirstTokenTimeoutStageConfig().stages)
    .map((stage, index) => ({ ...stage, stage: index + 1 }))
})
const gatewayAPIKeyFirstTokenTimeoutStages = computed(() => cloneFirstTokenStages(props.gatewayApiKeyFirstTokenTimeoutStages))
const gatewayOAuthFirstTokenTimeoutStages = computed(() => cloneFirstTokenStages(props.gatewayOAuthFirstTokenTimeoutStages))
const appStore = useAppStore()
const authStore = useAuthStore()

// Platform-specific hint for Base URL
const baseUrlHint = computed(() => {
  if (!props.account) return t('admin.accounts.baseUrlHint')
  if (getAdditionalProvider(props.account.platform)) return t('admin.accounts.additionalProviders.baseUrlHint')
  if (props.account.platform === 'openai') return t('admin.accounts.openai.baseUrlHint')
  if (props.account.platform === 'gemini') return t('admin.accounts.gemini.baseUrlHint')
  if (props.account.platform === 'grok') return '留空使用官方 xAI API'
  if (isCNProvider.value) return t('admin.accounts.cnProviders.baseUrlHint')
  return t('admin.accounts.baseUrlHint')
})

const antigravityPresetMappings = computed(() => getPresetMappingsByPlatform('antigravity'))
const bedrockPresets = computed(() => getPresetMappingsByPlatform('bedrock'))

// Model mapping type
interface ModelMapping {
  from: string
  to: string
}

interface TempUnschedRuleForm {
  scope?: 'model' | 'account'
  error_code: number | null
  keywords: string
  duration_minutes: number | null
  description: string
}

// State
const submitting = ref(false)
const editBaseUrl = ref('https://api.anthropic.com')
const geminiCacheEnabled = ref(false)
const geminiCacheTTL = ref(86400)
const editApiKey = ref('')
// Bedrock credentials
const editBedrockAccessKeyId = ref('')
const editBedrockSecretAccessKey = ref('')
const editBedrockSessionToken = ref('')
const editBedrockRegion = ref('')
const editBedrockForceGlobal = ref(false)
const editBedrockApiKeyValue = ref('')
const editVertexAuthMode = ref<'service_account' | 'apikey'>('service_account')
const editVertexApiKey = ref('')
const editVertexServiceAccountJson = ref('')
const isGeminiVertexApiKey = computed(() => props.account?.platform === 'gemini' && props.account?.type === 'service_account' && props.account?.credentials?.auth_mode === 'apikey')
const editVertexProjectId = ref('')
const editGeminiAIStudioTier = ref<'aistudio_free' | 'aistudio_paid'>('aistudio_free')
const geminiAIStudioTierChanged = ref(false)
const antigravityProjectId = ref('')
const editVertexClientEmail = ref('')
const editVertexLocation = ref('us-central1')
const isBedrockAPIKeyMode = computed(() =>
  props.account?.type === 'bedrock' &&
  (props.account?.credentials as Record<string, unknown>)?.auth_mode === 'apikey'
)
const modelMappings = ref<ModelMapping[]>([])
const openAICompactModelMappings = ref<ModelMapping[]>([])
const modelRestrictionMode = ref<'whitelist' | 'mapping'>('whitelist')
const allowedModels = ref<string[]>([])
const DEFAULT_POOL_MODE_RETRY_COUNT = 1
const MAX_POOL_MODE_RETRY_COUNT = 10
const DEFAULT_POOL_MODE_RETRY_STATUS_CODES = [401, 403, 429]
const DEFAULT_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD = 3
const MAX_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD = 100
const DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS = 5
const MIN_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS = 1
const MAX_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS = 500
const DEFAULT_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS = 1500
const MIN_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS = 500
const MAX_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS = 30000
const DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT = 20
const MAX_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT = 200
const NORMAL_POOL_MODE_RETRY_MAX = 10
const OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_DEFAULT_MS = 1000
const OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_MIN_MS = 1
const OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_MAX_MS = 100000
const OPENAI_APIKEY_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_MAX_MS = 100000
const OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_GUARD_DEFAULT_MAX_MS = 3000
const poolModeEnabled = ref(false)
const poolSoftCooldownEnabled = ref(true)
const poolSoftCooldownErrorThreshold = ref(DEFAULT_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD)
const imagePoolModeEnabled = ref(false)
const promptCacheBoostEnabled = ref(false)
type PromptCacheCreationOptimizationMode = 'reduce' | 'suppress' | 'free' | 'input_125'
const promptCacheCreationOptimizationEnabled = ref(false)
const promptCacheCreationOptimizationMode = ref<PromptCacheCreationOptimizationMode>('reduce')
const downstreamCacheMarkupEnabled = ref(false)
const downstreamCacheMarkupThresholdTokens = ref(100000)
const downstreamCacheMarkupPercent = ref(0)
const promptCacheBoostAggressiveEnabled = ref(false)
const promptCacheBoostUpstreamHitPriorityEnabled = ref(false)
const promptCacheSmartRoutingEnabled = ref(false)
const promptCacheAccountRelayEnabled = ref(false)
const promptCacheKeyOptimizationEnabled = ref(false)
const promptCacheLongContextEnhancementEnabled = ref(false)
const upstreamStrongIsolationEnabled = ref(false)
const upstreamConcurrencyRaceEnabled = ref(false)
const upstreamConcurrencyRaceRetryDelayMs = ref(DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS)
const upstreamConcurrencyRaceMaxElapsedMs = ref(DEFAULT_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS)
const upstreamConcurrencyRaceRetryCount = ref(DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT)
const syncingAccountState = ref(false)
const poolModeRetryCount = ref(DEFAULT_POOL_MODE_RETRY_COUNT)
const poolModeRetryStatusCodes = ref<number[]>([...DEFAULT_POOL_MODE_RETRY_STATUS_CODES])
const poolModeRetryStatusCodesInput = ref('')
const poolModeBuiltinRetryEnabled = ref(true)
const DEFAULT_UPSTREAM_CONCURRENCY_RACE_RULES: PoolModeRaceRetryRule[] = [
  { matcher: '401', max_retries: 1 }, { matcher: '403', max_retries: 1 }, { matcher: '408', max_retries: 2 },
  { matcher: '429', max_retries: 10 }, { matcher: '5xx', max_retries: 2 }, { matcher: '502', max_retries: 1 }, { matcher: '503', max_retries: 3 }
]
const upstreamConcurrencyRaceRules = ref<PoolModeRaceRetryRule[]>(DEFAULT_UPSTREAM_CONCURRENCY_RACE_RULES.map(rule => ({ ...rule })))
const upstreamConcurrencyRaceTransportEnabled = ref(true)
const upstreamConcurrencyRaceTransportRetryCount = ref(1)
const activePoolModeRetryCount = computed({
  get: () => upstreamConcurrencyRaceEnabled.value
    ? upstreamConcurrencyRaceRetryCount.value
    : poolModeRetryCount.value,
  set: (value: number) => {
    if (upstreamConcurrencyRaceEnabled.value) {
      upstreamConcurrencyRaceRetryCount.value = value
    } else {
      poolModeRetryCount.value = value
    }
  }
})
const isSparkShadowAccount = computed(() => props.account?.parent_account_id != null)
const poolModeRetryCountMax = computed(() =>
  upstreamConcurrencyRaceEnabled.value
    ? MAX_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT
    : MAX_POOL_MODE_RETRY_COUNT
)

function resetUpstreamConcurrencyRaceDefaults() {
  upstreamConcurrencyRaceRules.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_RULES.map(rule => ({ ...rule }))
  upstreamConcurrencyRaceTransportEnabled.value = true
  upstreamConcurrencyRaceTransportRetryCount.value = 1
  upstreamConcurrencyRaceRetryCount.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT
  upstreamConcurrencyRaceRetryDelayMs.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS
  upstreamConcurrencyRaceMaxElapsedMs.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS
}
const showPromptCacheBoostToggle = computed(() =>
  !isSparkShadowAccount.value &&
  (props.account?.platform === 'openai' &&
    (
      props.account?.type === 'oauth' ||
      (props.account?.type === 'apikey' && poolModeEnabled.value && !imagePoolModeEnabled.value)
    )) ||
  (props.account?.platform === 'anthropic' &&
    (
      props.account?.type === 'oauth' ||
      props.account?.type === 'setup-token' ||
      (props.account?.type === 'apikey' && poolModeEnabled.value)
    ))
)
const showPromptCacheCreationOptimizationToggle = computed(() =>
  !isSparkShadowAccount.value &&
  props.account?.platform === 'openai' &&
  (props.account?.type === 'oauth' || props.account?.type === 'apikey') &&
  !imagePoolModeEnabled.value
)
const showUpstreamStrongIsolationToggle = computed(() =>
  !isSparkShadowAccount.value &&
  (props.account?.platform === 'openai' &&
    (
      props.account?.type === 'oauth' ||
      (props.account?.type === 'apikey' && poolModeEnabled.value && !imagePoolModeEnabled.value)
    )) ||
  (props.account?.platform === 'anthropic' &&
    (
      props.account?.type === 'oauth' ||
      props.account?.type === 'setup-token' ||
      (props.account?.type === 'apikey' && poolModeEnabled.value)
    ))
)
const showOAuthCacheBoostAndIsolationSection = computed(() =>
  !isSparkShadowAccount.value &&
  (
    (props.account?.platform === 'openai' && props.account?.type === 'oauth') ||
    (props.account?.platform === 'anthropic' && (props.account?.type === 'oauth' || props.account?.type === 'setup-token'))
  )
)
const isAnthropicCacheBoostUI = computed(() => props.account?.platform === 'anthropic')
const promptCacheBoostTitleKey = computed(() =>
  isAnthropicCacheBoostUI.value ? 'admin.accounts.anthropicCacheBoost' : 'admin.accounts.promptCacheBoost'
)
const promptCacheBoostHintKey = computed(() =>
  isAnthropicCacheBoostUI.value ? 'admin.accounts.anthropicCacheBoostHint' : 'admin.accounts.promptCacheBoostHint'
)
const promptCacheBoostAggressiveHintKey = computed(() =>
  isAnthropicCacheBoostUI.value ? 'admin.accounts.anthropicCacheBoostAggressiveHint' : 'admin.accounts.promptCacheBoostAggressiveHint'
)
const showPromptCacheBoostUpstreamHitPriorityToggle = computed(() =>
  (props.account?.platform === 'openai' || props.account?.platform === 'anthropic') &&
  promptCacheBoostEnabled.value &&
  promptCacheBoostAggressiveEnabled.value
)
const showOpenAIPromptCacheAdvancedFeatures = computed(() =>
  props.account?.platform === 'openai' &&
  showPromptCacheBoostUpstreamHitPriorityToggle.value &&
  promptCacheBoostUpstreamHitPriorityEnabled.value
)
const openAIPromptCacheAdvancedOptions = computed(() => [
  { key: 'smartRouting', label: 'admin.accounts.promptCacheSmartRouting', hint: 'admin.accounts.promptCacheSmartRoutingHint', enabled: promptCacheSmartRoutingEnabled.value },
  { key: 'accountRelay', label: 'admin.accounts.promptCacheAccountRelay', hint: 'admin.accounts.promptCacheAccountRelayHint', enabled: promptCacheAccountRelayEnabled.value },
  { key: 'keyOptimization', label: 'admin.accounts.promptCacheKeyOptimization', hint: 'admin.accounts.promptCacheKeyOptimizationHint', enabled: promptCacheKeyOptimizationEnabled.value },
  { key: 'longContext', label: 'admin.accounts.promptCacheLongContextEnhancement', hint: 'admin.accounts.promptCacheLongContextEnhancementHint', enabled: promptCacheLongContextEnhancementEnabled.value }
])
const toggleOpenAIPromptCacheAdvancedOption = (key: string) => {
  if (key === 'smartRouting') promptCacheSmartRoutingEnabled.value = !promptCacheSmartRoutingEnabled.value
  if (key === 'accountRelay') {
    if (!promptCacheAccountRelayEnabled.value) promptCacheSmartRoutingEnabled.value = true
    promptCacheAccountRelayEnabled.value = !promptCacheAccountRelayEnabled.value
  }
  if (key === 'keyOptimization') promptCacheKeyOptimizationEnabled.value = !promptCacheKeyOptimizationEnabled.value
  if (key === 'longContext') promptCacheLongContextEnhancementEnabled.value = !promptCacheLongContextEnhancementEnabled.value
}
const clearOpenAIPromptCacheAdvancedOptions = () => {
  promptCacheSmartRoutingEnabled.value = false
  promptCacheAccountRelayEnabled.value = false
  promptCacheKeyOptimizationEnabled.value = false
  promptCacheLongContextEnhancementEnabled.value = false
}
const upstreamStrongIsolationTitleKey = computed(() =>
  isAnthropicCacheBoostUI.value ? 'admin.accounts.anthropicUpstreamStrongIsolation' : 'admin.accounts.upstreamStrongIsolation'
)
const upstreamStrongIsolationHintKey = computed(() =>
  isAnthropicCacheBoostUI.value ? 'admin.accounts.anthropicUpstreamStrongIsolationHint' : 'admin.accounts.upstreamStrongIsolationHint'
)
const cacheBoostCredentialKeys = computed(() => ({
  enabled: isAnthropicCacheBoostUI.value ? 'anthropic_cache_boost_enabled' : 'prompt_cache_boost_enabled',
  level: isAnthropicCacheBoostUI.value ? 'anthropic_cache_boost_level' : 'prompt_cache_boost_level',
  upstreamHitPriority: isAnthropicCacheBoostUI.value ? 'anthropic_cache_boost_upstream_hit_priority_enabled' : 'prompt_cache_boost_upstream_hit_priority_enabled',
  isolation: isAnthropicCacheBoostUI.value ? 'anthropic_upstream_strong_isolation_enabled' : 'upstream_strong_isolation_enabled'
}))

const loadCacheBoostAndIsolationFromCredentials = (credentials: Record<string, unknown>) => {
  const keys = cacheBoostCredentialKeys.value
  promptCacheBoostEnabled.value = credentials[keys.enabled] === true
  promptCacheBoostAggressiveEnabled.value = credentials[keys.level] === 'aggressive'
  promptCacheBoostUpstreamHitPriorityEnabled.value = credentials[keys.upstreamHitPriority] === true
  if (!isAnthropicCacheBoostUI.value) {
    promptCacheSmartRoutingEnabled.value = credentials.prompt_cache_smart_routing_enabled === true
    promptCacheAccountRelayEnabled.value = credentials.prompt_cache_account_relay_enabled === true
    promptCacheKeyOptimizationEnabled.value = credentials.prompt_cache_key_optimization_enabled === true
    promptCacheLongContextEnhancementEnabled.value = credentials.prompt_cache_long_context_enhancement_enabled === true
  } else {
    clearOpenAIPromptCacheAdvancedOptions()
  }
  upstreamStrongIsolationEnabled.value = credentials[keys.isolation] === true
}

const loadPromptCacheCreationOptimizationFromCredentials = (
  credentials: Record<string, unknown>,
  account: Account
) => {
  const applicable =
    account.parent_account_id == null &&
    account.platform === 'openai' &&
    (account.type === 'oauth' || account.type === 'apikey') &&
    credentials.image_pool_mode !== true
  promptCacheCreationOptimizationEnabled.value =
    applicable &&
    credentials.openai_prompt_cache_creation_optimization_enabled === true
  const rawMode = credentials.openai_prompt_cache_creation_optimization_mode
  if (rawMode === 'free' || rawMode === 'input_125') {
    promptCacheCreationOptimizationMode.value = rawMode
  } else {
    promptCacheCreationOptimizationMode.value =
      rawMode === 'suppress' || rawMode === 'explicit_suppress' ? 'suppress' : 'reduce'
  }
}

const loadDownstreamCacheMarkupFromCredentials = (
  credentials: Record<string, unknown>,
  account: Account
) => {
  const applicable =
    account.parent_account_id == null &&
    account.platform === 'openai' &&
    (account.type === 'oauth' || account.type === 'apikey') &&
    credentials.image_pool_mode !== true
  const threshold = Number(credentials.openai_downstream_cache_markup_threshold_tokens)
  const percentBps = Number(credentials.openai_downstream_cache_markup_percent_bps)
  downstreamCacheMarkupEnabled.value = applicable && credentials.openai_downstream_cache_markup_enabled === true
  downstreamCacheMarkupThresholdTokens.value = Number.isFinite(threshold) && threshold >= 0 ? Math.trunc(threshold) : 100000
  downstreamCacheMarkupPercent.value = Number.isFinite(percentBps) && percentBps >= 0 ? Math.round(percentBps) / 100 : 0
}

const applyPromptCacheCreationOptimizationCredentials = (credentials: Record<string, unknown>) => {
  delete credentials.openai_prompt_cache_creation_optimization_enabled
  delete credentials.openai_prompt_cache_creation_optimization_mode
  if (!showPromptCacheCreationOptimizationToggle.value || !promptCacheCreationOptimizationEnabled.value) {
    return
  }
  credentials.openai_prompt_cache_creation_optimization_enabled = true
  credentials.openai_prompt_cache_creation_optimization_mode = promptCacheCreationOptimizationMode.value
}

const applyDownstreamCacheMarkupCredentials = (credentials: Record<string, unknown>) => {
  delete credentials.openai_downstream_cache_markup_enabled
  delete credentials.openai_downstream_cache_markup_threshold_tokens
  delete credentials.openai_downstream_cache_markup_percent_bps
  if (!showPromptCacheCreationOptimizationToggle.value) {
    return
  }
  credentials.openai_downstream_cache_markup_enabled = downstreamCacheMarkupEnabled.value
  credentials.openai_downstream_cache_markup_threshold_tokens = Math.max(0, Math.trunc(downstreamCacheMarkupThresholdTokens.value))
  credentials.openai_downstream_cache_markup_percent_bps = Math.max(0, Math.round(downstreamCacheMarkupPercent.value * 100))
}

const applyCacheBoostAndIsolationCredentials = (credentials: Record<string, unknown>) => {
  if (!showPromptCacheBoostToggle.value && !showUpstreamStrongIsolationToggle.value) {
    return
  }
  const keys = cacheBoostCredentialKeys.value
  const staleKeys = isAnthropicCacheBoostUI.value
    ? ['prompt_cache_boost_enabled', 'prompt_cache_boost_level', 'prompt_cache_boost_upstream_hit_priority_enabled', 'prompt_cache_smart_routing_enabled', 'prompt_cache_account_relay_enabled', 'prompt_cache_key_optimization_enabled', 'prompt_cache_long_context_enhancement_enabled', 'upstream_strong_isolation_enabled']
    : ['anthropic_cache_boost_enabled', 'anthropic_cache_boost_level', 'anthropic_cache_boost_upstream_hit_priority_enabled', 'anthropic_upstream_strong_isolation_enabled']
  staleKeys.forEach((key) => {
    delete credentials[key]
  })
  if (showPromptCacheBoostToggle.value && promptCacheBoostEnabled.value) {
    credentials[keys.enabled] = true
    if (promptCacheBoostAggressiveEnabled.value) {
      credentials[keys.level] = 'aggressive'
      if (promptCacheBoostUpstreamHitPriorityEnabled.value) {
        credentials[keys.upstreamHitPriority] = true
      } else {
        delete credentials[keys.upstreamHitPriority]
      }
    } else {
      delete credentials[keys.level]
      delete credentials[keys.upstreamHitPriority]
    }
  } else {
    delete credentials[keys.enabled]
    delete credentials[keys.level]
    delete credentials[keys.upstreamHitPriority]
  }
  const openAICacheFeatureKeys = [
    'prompt_cache_smart_routing_enabled',
    'prompt_cache_account_relay_enabled',
    'prompt_cache_key_optimization_enabled',
    'prompt_cache_long_context_enhancement_enabled'
  ]
  openAICacheFeatureKeys.forEach((key) => delete credentials[key])
  if (!isAnthropicCacheBoostUI.value && promptCacheBoostEnabled.value && promptCacheBoostAggressiveEnabled.value && promptCacheBoostUpstreamHitPriorityEnabled.value) {
    if (promptCacheSmartRoutingEnabled.value) credentials.prompt_cache_smart_routing_enabled = true
    if (promptCacheSmartRoutingEnabled.value && promptCacheAccountRelayEnabled.value) credentials.prompt_cache_account_relay_enabled = true
    if (promptCacheKeyOptimizationEnabled.value) credentials.prompt_cache_key_optimization_enabled = true
    if (promptCacheLongContextEnhancementEnabled.value) credentials.prompt_cache_long_context_enhancement_enabled = true
  }
  if (showUpstreamStrongIsolationToggle.value && upstreamStrongIsolationEnabled.value) {
    credentials[keys.isolation] = true
  } else {
    delete credentials[keys.isolation]
  }
}
const showOpenAIAPIKeyTextStreamToggles = computed(() =>
  props.account?.platform === 'openai' &&
  props.account?.type === 'apikey' &&
  !imagePoolModeEnabled.value
)
const showHeaderOverrideConfig = computed(() =>
  !isSparkShadowAccount.value &&
  isHeaderOverrideCapable(props.account?.platform || '', props.account?.type || '')
)
const showUpstreamBillingProbeConfig = computed(() =>
  !isSparkShadowAccount.value &&
  props.account?.type === 'apikey' &&
  props.account?.platform !== 'typesafe' &&
  !getAdditionalProvider(props.account?.platform)
)
const upstreamBillingProbeStatus = computed(() => props.account?.extra?.upstream_billing_probe?.status)
const showGrokMediaEligibilityConfig = computed(() =>
  !isSparkShadowAccount.value && props.account?.platform === 'grok'
)
const showUpstreamConcurrencyRaceToggle = computed(() =>
  !isSparkShadowAccount.value && showOpenAIAPIKeyTextStreamToggles.value && poolModeEnabled.value
)

function normalizePoolModeRetryStatusCodes(value: unknown): number[] {
  if (!Array.isArray(value)) return [...DEFAULT_POOL_MODE_RETRY_STATUS_CODES]
  const out: number[] = []
  const seen = new Set<number>()
  for (const v of value) {
    const n = typeof v === 'string' ? Number(v.trim()) : Number(v)
    if (!Number.isFinite(n) || !Number.isInteger(n)) continue
    if (n < 100 || n > 599) continue
    if (seen.has(n)) continue
    seen.add(n)
    out.push(n)
  }
  return out.sort((a, b) => a - b)
}

function parsePoolModeRetryStatusCodes(input: string): number[] {
  if (!input || !input.trim()) return []
  return normalizePoolModeRetryStatusCodes(input.split(/[,\s]+/))
}

function formatPoolModeRetryStatusCodes(value: unknown): string {
  if (!Array.isArray(value)) return ''
  return normalizePoolModeRetryStatusCodes(value).join(', ')
}
const customErrorCodesEnabled = ref(false)
const selectedErrorCodes = ref<number[]>([])
const customErrorCodeInput = ref<number | null>(null)
const headerOverrideEnabled = ref(false)
const headerOverrideRows = ref<HeaderOverrideRow[]>([])
const grokOAuthCustomBaseUrlEnabled = ref(false)
const grokOAuthBaseUrl = ref('')
const GROK_CLIENT_TOOL_CACHE_EXTRA_KEY = 'grok_client_tool_cache_enabled'
const grokClientToolCacheEnabled = ref(true)
type GrokMediaEligibilityMode = 'auto' | 'enabled' | 'disabled'
const grokMediaEligibilityMode = ref<GrokMediaEligibilityMode>('auto')
const initialGrokMediaEligibilityMode = ref<GrokMediaEligibilityMode>('auto')
const normalizeGrokMediaEligibilityMode = (value: unknown): GrokMediaEligibilityMode => {
  if (value === true) return 'enabled'
  if (value === false) return 'disabled'
  return 'auto'
}
const upstreamBillingAutoProbeEnabled = ref(false)
const upstreamBillingRateSyncEnabled = ref(false)
const ADAPTIVE_UPSTREAM_MULTIPLIER_FACTOR_KEY = 'adaptive_upstream_multiplier_factor'
const MANUAL_UPSTREAM_MULTIPLIER_KEY = 'manual_upstream_multiplier'
const adaptiveUpstreamMultiplierFactor = ref(1)
const initialAdaptiveUpstreamMultiplierFactor = ref(1)
const manualUpstreamMultiplier = ref<number | string | null>(null)
const initialManualUpstreamMultiplier = ref<number | null>(null)
const upstreamBillingGuardEnabled = ref(false)
const initialUpstreamBillingGuardEnabled = ref(false)
const upstreamBillingGuardGroupOverrides = ref<Record<string, number | string | null>>({})
const initialUpstreamBillingGuardGroupOverrides = ref<Record<string, number>>({})
const upstreamBillingGuardGroupMinOverrides = ref<Record<string, number | string | null>>({})
const initialUpstreamBillingGuardGroupMinOverrides = ref<Record<string, number>>({})
const interceptWarmupRequests = ref(false)
const autoPauseOnExpired = ref(false)
const autoPause5hThreshold = ref<number | null>(null)
const autoPause7dThreshold = ref<number | null>(null)
const autoPause5hDisabled = ref(false)
const autoPause7dDisabled = ref(false)
const mixedScheduling = ref(false) // For antigravity accounts: enable mixed scheduling
const allowOverages = ref(false) // For antigravity accounts: enable AI Credits overages
const antigravityModelRestrictionMode = ref<'whitelist' | 'mapping'>('whitelist')
const antigravityWhitelistModels = ref<string[]>([])
const antigravityModelMappings = ref<ModelMapping[]>([])
const isSyncingAntigravityUpstream = ref(false)
const antigravityModelMetadata = ref<Record<string, UpstreamModelMetadata>>({})
const tempUnschedEnabled = ref(false)
const tempUnschedRules = ref<TempUnschedRuleForm[]>([])
const getModelMappingKey = createStableObjectKeyResolver<ModelMapping>('edit-model-mapping')
const getUpstreamGroupPreviewKey = createStableObjectKeyResolver<Account>('upstream-group-preview')
const getOpenAICompactModelMappingKey = createStableObjectKeyResolver<ModelMapping>('edit-openai-compact-model-mapping')
const getAntigravityModelMappingKey = createStableObjectKeyResolver<ModelMapping>('edit-antigravity-model-mapping')
const getHeaderOverrideRowKey = createStableObjectKeyResolver<HeaderOverrideRow>('edit-header-override-row')
const getTempUnschedRuleKey = createStableObjectKeyResolver<TempUnschedRuleForm>('edit-temp-unsched-rule')

const showMixedChannelWarning = ref(false)
const checkingMixedChannelRisk = ref(false)
const upstreamGroupPreviewDisabled = computed(() => submitting.value || checkingMixedChannelRisk.value || showMixedChannelWarning.value)
const mixedChannelWarningDetails = ref<{ groupName: string; currentPlatform: string; otherPlatform: string } | null>(
  null
)
const mixedChannelWarningRawMessage = ref('')
const mixedChannelWarningAction = ref<(() => Promise<void>) | null>(null)
const antigravityMixedChannelConfirmed = ref(false)

// Quota control state (Anthropic OAuth/SetupToken only)
const windowCostEnabled = ref(false)
const windowCostLimit = ref<number | null>(null)
const windowCostStickyReserve = ref<number | null>(null)
const sessionLimitEnabled = ref(false)
const maxSessions = ref<number | null>(null)
const sessionIdleTimeout = ref<number | null>(null)
const rpmLimitEnabled = ref(false)
const baseRpm = ref<number | null>(null)
const rpmStrategy = ref<'tiered' | 'sticky_exempt'>('tiered')
const rpmStickyBuffer = ref<number | null>(null)
const userMsgQueueMode = ref('')
const umqModeOptions = computed(() => [
  { value: '', label: t('admin.accounts.quotaControl.rpmLimit.umqModeOff') },
  { value: 'throttle', label: t('admin.accounts.quotaControl.rpmLimit.umqModeThrottle') },
  { value: 'serialize', label: t('admin.accounts.quotaControl.rpmLimit.umqModeSerialize') },
])
const tlsFingerprintEnabled = ref(false)
const tlsFingerprintProfileId = ref<number | null>(null)
const tlsFingerprintProfiles = ref<{ id: number; name: string }[]>([])
const sessionIdMaskingEnabled = ref(false)
const cacheTTLOverrideEnabled = ref(false)
const cacheTTLOverrideTarget = ref<string>('5m')
const customBaseUrlEnabled = ref(false)
const customBaseUrl = ref('')

// OpenAI 自动透传开关（OAuth/API Key）
const openaiPassthroughEnabled = ref(false)
const openaiPassthroughModelFilterEnabled = ref(false)
const openaiFlattenNamespacesEnabled = ref(false)
const openAIImagesURLToBase64Enabled = ref(false)
const openAIImageSizeTiers = ref(readOpenAIImageSizeTiers(undefined))
const codexFingerprintMode = ref<'off' | 'device' | 'session' | 'full'>('off')
const codexRequestCompression = ref(false)
const codexFingerprintModeOptions = [
  { value: 'off', label: '关闭（透传，默认）' },
  { value: 'device', label: '设备收敛' },
  { value: 'session', label: '设备 + 会话收敛' },
  { value: 'full', label: '完全收敛' },
]
const editPlanType = ref('')
const openAILongContextBillingEnabled = ref(false)
const openAIRelayServiceTier = ref(false)
watch(() => editBaseUrl.value.trim(), () => {
  openAIRelayServiceTier.value = false
}, { flush: 'sync' })
const openAIResponsesPassthroughCompatEnabled = ref(false)
const openAIResponsesArgumentsObjectCompatEnabled = ref(false)
const openAICompactMode = ref<OpenAICompactMode>('auto')
const openAIResponsesMode = ref<OpenAIResponsesMode>('auto')
const openAIImageInputModels = ref('')
const videoRelayEnabled = ref(false)
const videoRelayBlocked = computed(() => props.account?.extra?.openai_responses_supported === false ||
  !/^https?:\/\/[^/]+/i.test(editBaseUrl.value.trim()) || !openAIEndpointCapabilities.value.includes('chat_completions') || imagePoolModeEnabled.value)
const seedanceEnabled = ref(false)
const openAIEndpointCapabilities = ref<OpenAIEndpointCapability[]>(['chat_completions', 'embeddings'])
const openaiOAuthResponsesWebSocketV2Mode = ref<OpenAIWSMode>(OPENAI_WS_MODE_OFF)
const openaiAPIKeyResponsesWebSocketV2Mode = ref<OpenAIWSMode>(OPENAI_WS_MODE_OFF)
const openaiOAuthChatGPTPreambleFlushEnabled = ref(false)
const openaiAPIKeyPreambleFlushEnabled = ref(false)
const openaiOAuthChatGPTSSECommentPreflushEnabled = ref(false)
const openaiAPIKeySSECommentPreflushEnabled = ref(false)
const openaiOAuthChatGPTSafeTokenPlaceholderEnabled = ref(false)
const openaiAPIKeySafeTokenPlaceholderEnabled = ref(false)
const openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled = ref(false)
const openaiOAuthChatGPTFirstTokenTimeoutPlaceholderMs = ref(OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_DEFAULT_MS)
const openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled = ref(true)
const openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMs = ref(OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_GUARD_DEFAULT_MAX_MS)
const openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled = ref(false)
const openaiAPIKeyFirstTokenTimeoutPlaceholderMs = ref(OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_DEFAULT_MS)
const openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled = ref(true)
const openaiAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMs = ref(OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_GUARD_DEFAULT_MAX_MS)
const openaiAPIKeyFirstTokenTimeoutStageConfig = ref<OpenAIApiKeyFirstTokenTimeoutStageConfig>(gatewayAPIKeyFirstTokenTimeoutStages.value)
const openaiOAuthFirstTokenTimeoutStageConfig = ref<OpenAIApiKeyFirstTokenTimeoutStageConfig>(gatewayOAuthFirstTokenTimeoutStages.value)
function resetOpenAIAPIKeyFirstTokenTimeoutStages() {
  openaiAPIKeyFirstTokenTimeoutStageConfig.value = gatewayAPIKeyFirstTokenTimeoutStages.value
}
function resetOpenAIOAuthFirstTokenTimeoutStages() {
  openaiOAuthFirstTokenTimeoutStageConfig.value = gatewayOAuthFirstTokenTimeoutStages.value
}
function resetOpenAIFirstTokenTimeoutStages(kind: 'oauth' | 'apikey') {
  if (kind === 'oauth') resetOpenAIOAuthFirstTokenTimeoutStages()
  else resetOpenAIAPIKeyFirstTokenTimeoutStages()
}
watch(openaiOAuthFirstTokenTimeoutStageConfig, (config) => {
  const first = config.stages[0]
  const last = config.stages[config.stages.length - 1]
  if (!first) return
  if (typeof first.placeholder_ms === 'number') openaiOAuthChatGPTFirstTokenTimeoutPlaceholderMs.value = first.placeholder_ms
  if (typeof last?.guard_max_ms === 'number') openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMs.value = last.guard_max_ms
}, { deep: true, immediate: true })
watch(openaiAPIKeyFirstTokenTimeoutStageConfig, (config) => {
  const first = config.stages[0]
  const last = config.stages[config.stages.length - 1]
  if (!first) return
  if (typeof first.placeholder_ms === 'number') openaiAPIKeyFirstTokenTimeoutPlaceholderMs.value = first.placeholder_ms
  if (typeof last?.guard_max_ms === 'number') openaiAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMs.value = last.guard_max_ms
}, { deep: true, immediate: true })
const codexCLIOnlyEnabled = ref(false)
const codexCLIOnlyAllowClaudeCodeEnabled = ref(false)
type CodexImageGenerationBridgeMode = 'inherit' | 'enabled' | 'disabled' | 'block'
const codexImageGenerationBridgeMode = ref<CodexImageGenerationBridgeMode>('inherit')
type CodexVideoReadBridgeMode = 'inherit' | 'enabled' | 'disabled'
const codexVideoReadBridgeMode = ref<CodexVideoReadBridgeMode>('inherit')
const anthropicPassthroughEnabled = ref(false)
const anthropicKiroEnabled = ref(false)
const anthropicAPIKeyAuthScheme = ref<'x_api_key' | 'authorization_bearer'>('x_api_key')
const webSearchEmulationMode = ref('default')
const webSearchGlobalEnabled = ref(false)
const {
  globalEnabled: quotaNotifyGlobalEnabled,
  state: quotaNotifyState,
  loadGlobalState: loadQuotaNotifyGlobal,
  loadFromExtra: loadQuotaNotifyFromExtra,
  writeToExtra: writeQuotaNotifyToExtra,
  reset: resetQuotaNotify,
} = useQuotaNotifyState()

// Load global feature states once
adminAPI.settings.getWebSearchEmulationConfig().then(cfg => {
  webSearchGlobalEnabled.value = cfg?.enabled === true && (cfg?.providers?.length ?? 0) > 0
}).catch(() => { webSearchGlobalEnabled.value = false })

loadQuotaNotifyGlobal()
const editQuotaLimit = ref<number | null>(null)
const editQuotaDailyLimit = ref<number | null>(null)
const editQuotaWeeklyLimit = ref<number | null>(null)
const editDailyResetMode = ref<'rolling' | 'fixed' | null>(null)
const editDailyResetHour = ref<number | null>(null)
const editWeeklyResetMode = ref<'rolling' | 'fixed' | null>(null)
const editWeeklyResetDay = ref<number | null>(null)
const editWeeklyResetHour = ref<number | null>(null)
const editResetTimezone = ref<string | null>(null)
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

function normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderMs(value: unknown): number {
  const ms = Math.trunc(Number(value))
  if (!Number.isFinite(ms) || ms <= 0) return OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_DEFAULT_MS
  return Math.min(OPENAI_APIKEY_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_MAX_MS, ms)
}

function normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMs(value: unknown): number {
  const ms = Math.trunc(Number(value))
  return Number.isSafeInteger(ms) && ms > 0
    ? ms
    : OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_GUARD_DEFAULT_MAX_MS
}

function resetOpenAIFirstTokenTimeoutPlaceholderMs(kind: 'oauth' | 'apikey') {
  if (kind === 'oauth') {
    openaiOAuthChatGPTFirstTokenTimeoutPlaceholderMs.value = OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_DEFAULT_MS
  } else {
    openaiAPIKeyFirstTokenTimeoutPlaceholderMs.value = OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_DEFAULT_MS
  }
}

function resetOpenAIFirstTokenTimeoutPlaceholderGuard(kind: 'oauth' | 'apikey') {
  if (kind === 'oauth') {
    openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled.value = true
    openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMs.value =
      OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_GUARD_DEFAULT_MAX_MS
  } else {
    openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled.value = true
    openaiAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMs.value =
      OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_GUARD_DEFAULT_MAX_MS
  }
}

function toggleOpenAIFirstTokenTimeoutPlaceholder(kind: 'oauth' | 'apikey') {
  if (kind === 'oauth') {
    openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled.value =
      !openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled.value
    resetOpenAIFirstTokenTimeoutPlaceholderMs('oauth')
    resetOpenAIFirstTokenTimeoutPlaceholderGuard('oauth')
    resetOpenAIOAuthFirstTokenTimeoutStages()
  } else {
    openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value =
      !openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value
    resetOpenAIFirstTokenTimeoutPlaceholderMs('apikey')
    resetOpenAIFirstTokenTimeoutPlaceholderGuard('apikey')
    resetOpenAIAPIKeyFirstTokenTimeoutStages()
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

function openAIFirstTokenTimeoutDescClass(enabled: boolean) {
  return [
    'mt-1 text-xs',
    enabled ? 'text-amber-700 dark:text-amber-300' : 'text-gray-500 dark:text-gray-400'
  ]
}

function openAIFirstTokenTimeoutSwitchClass(enabled: boolean) {
  return [
    'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-offset-2',
    enabled ? 'bg-amber-500 shadow-sm shadow-amber-500/25 focus:ring-amber-500' : 'bg-gray-200 focus:ring-primary-500 dark:bg-dark-600'
  ]
}
const openaiResponsesWebSocketV2Mode = computed({
  get: () => {
    if (props.account?.type === 'apikey') {
      return openaiAPIKeyResponsesWebSocketV2Mode.value
    }
    return openaiOAuthResponsesWebSocketV2Mode.value
  },
  set: (mode: OpenAIWSMode) => {
    if (props.account?.type === 'apikey') {
      openaiAPIKeyResponsesWebSocketV2Mode.value = mode
      return
    }
    openaiOAuthResponsesWebSocketV2Mode.value = mode
  }
})
const openAIWSModeConcurrencyHintKey = computed(() =>
  resolveOpenAIWSModeConcurrencyHintKey(openaiResponsesWebSocketV2Mode.value)
)
const codexImageGenerationBridgeOptions = computed<Array<{
  value: CodexImageGenerationBridgeMode
  label: string
  description: string
  selectedCardClass: string
  selectedDotClass: string
}>>(() => [
  {
    value: 'inherit',
    label: t('admin.accounts.openai.codexImageToolInherit'),
    description: t('admin.accounts.openai.codexImageToolInheritDesc'),
    selectedCardClass: 'border-sky-300 bg-sky-50 text-sky-900 shadow-sm ring-1 ring-sky-200 dark:border-sky-700 dark:bg-sky-900/25 dark:text-sky-100 dark:ring-sky-800',
    selectedDotClass: 'border-sky-500 bg-sky-500 text-white'
  },
  {
    value: 'enabled',
    label: t('admin.accounts.openai.codexImageToolEnabled'),
    description: t('admin.accounts.openai.codexImageToolEnabledDesc'),
    selectedCardClass: 'border-emerald-300 bg-emerald-50 text-emerald-900 shadow-sm ring-1 ring-emerald-200 dark:border-emerald-700 dark:bg-emerald-900/25 dark:text-emerald-100 dark:ring-emerald-800',
    selectedDotClass: 'border-emerald-500 bg-emerald-500 text-white'
  },
  {
    value: 'disabled',
    label: t('admin.accounts.openai.codexImageToolDisabled'),
    description: t('admin.accounts.openai.codexImageToolDisabledDesc'),
    selectedCardClass: 'border-amber-300 bg-amber-50 text-amber-900 shadow-sm ring-1 ring-amber-200 dark:border-amber-700 dark:bg-amber-900/25 dark:text-amber-100 dark:ring-amber-800',
    selectedDotClass: 'border-amber-500 bg-amber-500 text-white'
  },
  {
    value: 'block',
    label: t('admin.accounts.openai.codexImageToolBlock'),
    description: t('admin.accounts.openai.codexImageToolBlockDesc'),
    selectedCardClass: 'border-rose-300 bg-rose-50 text-rose-900 shadow-sm ring-1 ring-rose-200 dark:border-rose-700 dark:bg-rose-900/25 dark:text-rose-100 dark:ring-rose-800',
    selectedDotClass: 'border-rose-500 bg-rose-500 text-white'
  }
])
const codexImageGenerationBridgeBadgeLabel = computed(() => {
  switch (codexImageGenerationBridgeMode.value) {
    case 'enabled':
      return t('admin.accounts.openai.codexImageToolBadgeEnabled')
    case 'disabled':
      return t('admin.accounts.openai.codexImageToolBadgeDisabled')
    case 'block':
      return t('admin.accounts.openai.codexImageToolBadgeBlock')
    default:
      return t('admin.accounts.openai.codexImageToolBadgeInherit')
  }
})
const codexImageGenerationBridgeBadgeClass = computed(() => {
  switch (codexImageGenerationBridgeMode.value) {
    case 'enabled':
      return 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300'
    case 'disabled':
      return 'bg-amber-100 text-amber-700 dark:bg-amber-900/40 dark:text-amber-300'
    case 'block':
      return 'bg-rose-100 text-rose-700 dark:bg-rose-900/40 dark:text-rose-300'
    default:
      return 'bg-slate-100 text-slate-600 dark:bg-dark-600 dark:text-slate-300'
  }
})
const codexVideoReadBridgeOptions = computed(() => [
  { value: 'inherit' as CodexVideoReadBridgeMode, label: t('admin.accounts.openai.codexVideoReadBridgeInherit'), description: t('admin.accounts.openai.codexVideoReadBridgeInheritDesc'), selectedCardClass: 'border-indigo-300 bg-indigo-50 text-indigo-900 shadow-sm ring-1 ring-indigo-200 dark:border-indigo-700 dark:bg-indigo-900/25 dark:text-indigo-100 dark:ring-indigo-800', selectedDotClass: 'border-indigo-500 bg-indigo-500 text-white' },
  { value: 'enabled' as CodexVideoReadBridgeMode, label: t('admin.accounts.openai.codexVideoReadBridgeEnabled'), description: t('admin.accounts.openai.codexVideoReadBridgeEnabledDesc'), selectedCardClass: 'border-emerald-300 bg-emerald-50 text-emerald-900 shadow-sm ring-1 ring-emerald-200 dark:border-emerald-700 dark:bg-emerald-900/25 dark:text-emerald-100 dark:ring-emerald-800', selectedDotClass: 'border-emerald-500 bg-emerald-500 text-white' },
  { value: 'disabled' as CodexVideoReadBridgeMode, label: t('admin.accounts.openai.codexVideoReadBridgeDisabled'), description: t('admin.accounts.openai.codexVideoReadBridgeDisabledDesc'), selectedCardClass: 'border-amber-300 bg-amber-50 text-amber-900 shadow-sm ring-1 ring-amber-200 dark:border-amber-700 dark:bg-amber-900/25 dark:text-amber-100 dark:ring-amber-800', selectedDotClass: 'border-amber-500 bg-amber-500 text-white' }
])
const codexVideoReadBridgeBadgeLabel = computed(() => ({ inherit: t('admin.accounts.openai.codexVideoReadBridgeBadgeInherit'), enabled: t('admin.accounts.openai.codexVideoReadBridgeBadgeEnabled'), disabled: t('admin.accounts.openai.codexVideoReadBridgeBadgeDisabled') })[codexVideoReadBridgeMode.value])
const codexVideoReadBridgeBadgeClass = computed(() => codexVideoReadBridgeMode.value === 'enabled' ? 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300' : codexVideoReadBridgeMode.value === 'disabled' ? 'bg-amber-100 text-amber-700 dark:bg-amber-900/40 dark:text-amber-300' : 'bg-slate-100 text-slate-600 dark:bg-dark-600 dark:text-slate-300')
const openAICompactModeOptions = computed(() => [
  { value: 'auto', label: t('admin.accounts.openai.compactModeAuto') },
  { value: 'force_on', label: t('admin.accounts.openai.compactModeForceOn') },
  { value: 'force_off', label: t('admin.accounts.openai.compactModeForceOff') }
])
const openAIResponsesModeOptions = computed(() => [
  { value: 'auto', label: t('admin.accounts.openai.responsesModeAuto') },
  { value: 'force_responses', label: t('admin.accounts.openai.responsesModeForceResponses') },
  { value: 'force_chat_completions', label: t('admin.accounts.openai.responsesModeForceChatCompletions') }
])
const openAITextEndpointCapabilityLabel = computed(() => {
  if (openAIResponsesMode.value === 'force_responses') {
    return t('admin.accounts.openai.capabilityResponses')
  }
  if (openAIResponsesMode.value === 'force_chat_completions') {
    return t('admin.accounts.openai.capabilityChatCompletions')
  }
  const extra = props.account?.extra as Record<string, unknown> | undefined
  if (extra?.openai_responses_supported === true) {
    return t('admin.accounts.openai.capabilityResponsesAuto')
  }
  if (extra?.openai_responses_supported === false) {
    return t('admin.accounts.openai.capabilityChatCompletionsAuto')
  }
  return t('admin.accounts.openai.capabilityTextAuto')
})
const openAIEndpointCapabilityOptions = computed<{ value: OpenAIEndpointCapability; label: string }[]>(() => [
  { value: 'chat_completions', label: openAITextEndpointCapabilityLabel.value },
  { value: 'embeddings', label: t('admin.accounts.openai.capabilityEmbeddings') }
])
const openAITextGenerationCapabilityEnabled = computed(() =>
  openAIEndpointCapabilities.value.includes('chat_completions')
)

const normalizeOpenAIEndpointCapabilities = (values: unknown[]) => {
  const enabled = new Set(
    values.filter((value): value is string => typeof value === 'string')
      .map((value) => value.trim().toLowerCase())
  )
  const allowed: OpenAIEndpointCapability[] = ['chat_completions', 'embeddings']
  return allowed.filter((value) => enabled.has(value))
}

const readOpenAIEndpointCapabilities = (credentials?: Record<string, unknown>): OpenAIEndpointCapability[] => {
  seedanceEnabled.value = isSeedanceEnabled(credentials)
  const raw = credentials?.openai_capabilities
  // Match the gateway. Only missing or null capabilities inherit both endpoints.
  if (raw == null) return ['chat_completions', 'embeddings']
  if (Array.isArray(raw)) return normalizeOpenAIEndpointCapabilities(raw)
  if (typeof raw === 'object') {
    return normalizeOpenAIEndpointCapabilities(
      Object.entries(raw).filter(([, enabled]) => enabled === true).map(([key]) => key)
    )
  }
  return []
}

const toggleOpenAIEndpointCapability = (capability: OpenAIEndpointCapability, event?: Event) => {
  if (openAIEndpointCapabilities.value.includes(capability)) {
    if (openAIEndpointCapabilities.value.length <= 1) {
      const input = event?.target as HTMLInputElement | null
      if (input) input.checked = true
      return
    }
    openAIEndpointCapabilities.value = openAIEndpointCapabilities.value.filter(
      (value) => value !== capability
    )
    if (!openAITextGenerationCapabilityEnabled.value) {
      openAIResponsesMode.value = 'auto'
    }
    return
  }
  openAIEndpointCapabilities.value = normalizeOpenAIEndpointCapabilities([
    ...openAIEndpointCapabilities.value,
    capability
  ])
}

const applyOpenAIEndpointCapabilities = (credentials: Record<string, unknown>) => {
  credentials.seedance_enabled = seedanceEnabled.value
  const capabilities = normalizeOpenAIEndpointCapabilities(openAIEndpointCapabilities.value)
  if (capabilities.length === 2) {
    delete credentials.openai_capabilities
    return
  }
  credentials.openai_capabilities = capabilities
}
const normalizeOpenAIResponsesMode = (mode: unknown): OpenAIResponsesMode => {
  if (mode === 'force_responses' || mode === 'force_chat_completions') {
    return mode
  }
  return 'auto'
}
const grokModelDraftChanged = computed(() => {
  if (props.account?.platform !== 'grok') return false
  const stored = props.account.credentials?.model_mapping ?? {}
  const mapping = buildModelMappingObject(modelRestrictionMode.value, allowedModels.value, modelMappings.value) ?? {}
  const entries = (value: object) => JSON.stringify(Object.entries(value).sort(([left], [right]) => left.localeCompare(right)))
  return entries(stored) !== entries(mapping)
})

function showGrokCatalogSyncResult(models: string[]) {
  appStore.showSuccess(t('admin.accounts.grokCatalog.count', { count: models.length }))
}

const isOpenAIModelRestrictionDisabled = computed(() =>
  props.account?.platform === 'openai' && openaiPassthroughEnabled.value && !openaiPassthroughModelFilterEnabled.value
)
const openAIResponsesStatusKey = computed(() => {
  if (openAIResponsesMode.value === 'force_responses') {
    return 'admin.accounts.openai.responsesStatusForcedResponses'
  }
  if (openAIResponsesMode.value === 'force_chat_completions') {
    return 'admin.accounts.openai.responsesStatusForcedChatCompletions'
  }
  const extra = props.account?.extra as Record<string, unknown> | undefined
  if (extra?.openai_responses_supported === true) {
    return 'admin.accounts.openai.responsesStatusAutoSupported'
  }
  if (extra?.openai_responses_supported === false) {
    return 'admin.accounts.openai.responsesStatusAutoUnsupported'
  }
  return 'admin.accounts.openai.responsesStatusAutoUnknown'
})
const openAICompactStates = computed(() => [false, true].map(native => {
  const extra = props.account?.extra as Record<string, unknown> | undefined
  const state = resolveOpenAICompactState(extra, native)
  return {
    protocol: native ? 'admin.accounts.openai.compactNative' : 'admin.accounts.openai.compactStandalone',
    statusKey: state === 'active' ? 'admin.accounts.openai.compactSupported' : state === 'blocked' ? 'admin.accounts.openai.compactUnsupported' : 'admin.accounts.openai.compactAuto',
    checkedAt: extra?.[native ? 'openai_native_compact_checked_at' : 'openai_compact_checked_at']
  }
}))

// Computed: current preset mappings based on platform
const presetMappings = computed(() => getPresetMappingsByPlatform(props.account?.platform || 'anthropic'))
const tempUnschedPresets = computed(() => [
  {
    label: t('admin.accounts.tempUnschedulable.presets.overloadLabel'),
    rule: {
      error_code: 529,
      keywords: 'overloaded, too many',
      duration_minutes: 60,
      description: t('admin.accounts.tempUnschedulable.presets.overloadDesc')
    }
  },
  {
    label: t('admin.accounts.tempUnschedulable.presets.rateLimitLabel'),
    rule: {
      error_code: 429,
      keywords: 'rate limit, too many requests',
      duration_minutes: 10,
      description: t('admin.accounts.tempUnschedulable.presets.rateLimitDesc')
    }
  },
  {
    label: t('admin.accounts.tempUnschedulable.presets.unavailableLabel'),
    rule: {
      error_code: 503,
      keywords: 'unavailable, maintenance',
      duration_minutes: 30,
      description: t('admin.accounts.tempUnschedulable.presets.unavailableDesc')
    }
  }
])

// Computed: default base URL based on platform
const defaultBaseUrl = computed(() => {
  if (props.account?.platform === 'opencode_go') return openCodeBaseURL(openCodeMode.value, cnApiMode.value)
  if (props.account?.platform === 'openai') return 'https://api.openai.com'
  if (props.account?.platform === 'gemini') return 'https://generativelanguage.googleapis.com'
  if (props.account?.platform === 'grok') return 'https://api.x.ai/v1'
  if (props.account?.platform === 'kimi') return 'https://api.moonshot.cn/v1'
  if (props.account?.platform === 'zhipu') return 'https://open.bigmodel.cn/api/paas/v4'
  if (props.account?.platform === 'deepseek') return 'https://api.deepseek.com/v1'
  if (props.account?.platform === 'minimax') return 'https://api.minimaxi.com/v1'
  if (props.account?.platform === 'typesafe') return 'https://api.typesafe.ai'
  const provider = getAdditionalProvider(props.account?.platform)
  if (provider) return provider.baseURL
  return 'https://api.anthropic.com'
})

type CNBillingMode = 'payg' | 'coding_plan'
type CNApiMode = 'adaptive' | 'chat_completions' | 'anthropic' | 'responses'
function readCNApiMode(account: Account): CNApiMode {
  const mode = account.extra?.cn_api_mode ?? account.credentials?.api_protocol ??
    (account.platform === 'opencode_go' ? 'adaptive' : 'chat_completions')
  if (mode === 'adaptive' || mode === 'anthropic') return mode
  if (mode === 'responses' && ['deepseek', 'kimi', 'minimax', 'opencode_go'].includes(account.platform)) return mode
  return 'chat_completions'
}

const cnBillingMode = ref<CNBillingMode>('payg')
const cnApiMode = ref<CNApiMode>('adaptive')
const openCodeMode = ref<OpenCodeMode>('go')
const openCodeRules = ref<OpenCodeRule[] | null>(null)
const additionalConnection = ref(providerConnection('command_code'))
function selectOpenCodeMode(mode: OpenCodeMode) {
  const oldDefault = openCodeBaseURL(openCodeMode.value, cnApiMode.value)
  openCodeMode.value = mode
  if (!editBaseUrl.value || editBaseUrl.value === oldDefault) editBaseUrl.value = openCodeBaseURL(mode, cnApiMode.value)
  for (const option of cnAdaptiveProtocolOptions.value) {
    if (!adaptiveBaseUrlOverrides.value[option.value]) adaptiveBaseUrls.value[option.value] = option.url
  }
}
const adaptiveBaseUrls = ref<Record<string, string>>({})
const adaptiveBaseUrlOverrides = ref<Record<string, boolean>>({})
const editZhipuOrganization = ref('')
const editZhipuProject = ref('')
const isCNProvider = computed(() => ['kimi', 'zhipu', 'deepseek', 'minimax', 'opencode_go'].includes(props.account?.platform || ''))
const cnBillingPlanSupported = computed(() => ['kimi', 'zhipu', 'minimax'].includes(props.account?.platform || ''))
const cnApiProtocolOptions = computed(() => {
  const options: Array<{ value: CNApiMode; label: string; description: string }> = [
    { value: 'adaptive', label: t('admin.accounts.cnProviders.adaptive', '自适应'), description: t('admin.accounts.cnProviders.adaptiveDesc', '按请求协议自动选择端点') },
    {
      value: 'chat_completions',
      label: t('admin.accounts.cnProviders.chatCompletions'),
      description: t('admin.accounts.cnProviders.chatCompletionsDesc')
    },
    {
      value: 'anthropic',
      label: t('admin.accounts.cnProviders.anthropic'),
      description: t('admin.accounts.cnProviders.anthropicDesc')
    }
  ]
  if (props.account?.platform === 'deepseek' || props.account?.platform === 'kimi' || props.account?.platform === 'minimax' || props.account?.platform === 'opencode_go') options.push({ value: 'responses', label: t('admin.accounts.cnProviders.responses'), description: t('admin.accounts.cnProviders.responsesDesc') })
  return options
})
const cnAdaptiveProtocolOptions = computed(() => {
  if (props.account?.platform === 'opencode_go') return ['chat_completions', 'anthropic', 'responses'].map(value => ({ value, label: value === 'chat_completions' ? 'Chat Completions' : value === 'anthropic' ? 'Anthropic' : 'Responses', url: openCodeBaseURL(openCodeMode.value, value) }))
  const options = [
    { value: 'chat_completions', label: t('admin.accounts.cnProviders.chatCompletions'), url: props.account?.platform === 'kimi' ? (cnBillingMode.value === 'coding_plan' ? 'https://api.kimi.com/coding/v1' : 'https://api.moonshot.cn/v1') : props.account?.platform === 'zhipu' ? (cnBillingMode.value === 'coding_plan' ? 'https://open.bigmodel.cn/api/coding/paas/v4' : 'https://open.bigmodel.cn/api/paas/v4') : props.account?.platform === 'deepseek' ? 'https://api.deepseek.com/v1' : 'https://api.minimaxi.com/v1' },
    { value: 'anthropic', label: t('admin.accounts.cnProviders.anthropic'), url: props.account?.platform === 'kimi' ? (cnBillingMode.value === 'coding_plan' ? 'https://api.kimi.com/coding' : 'https://api.moonshot.cn/anthropic') : props.account?.platform === 'zhipu' ? 'https://open.bigmodel.cn/api/anthropic' : props.account?.platform === 'deepseek' ? 'https://api.deepseek.com/anthropic' : 'https://api.minimaxi.com/anthropic' }
  ]
  if (props.account?.platform === 'deepseek') options.push({ value: 'responses', label: t('admin.accounts.cnProviders.responses'), url: 'https://api.deepseek.com' })
  if (props.account?.platform === 'kimi') options.push({ value: 'responses', label: t('admin.accounts.cnProviders.responses'), url: cnBillingMode.value === 'coding_plan' ? 'https://api.kimi.com/coding/v1' : 'https://api.moonshot.cn/v1' })
  if (props.account?.platform === 'minimax') options.push({ value: 'responses', label: t('admin.accounts.cnProviders.responses'), url: 'https://api.minimaxi.com/v1' })
  return options
})
function resetAdaptiveBaseUrls() {
  adaptiveBaseUrls.value = Object.fromEntries(cnAdaptiveProtocolOptions.value.map(option => [option.value, option.url]))
  adaptiveBaseUrlOverrides.value = Object.fromEntries(cnAdaptiveProtocolOptions.value.map(option => [option.value, false]))
}
function markAdaptiveUrlOverride(protocol: string) {
  adaptiveBaseUrlOverrides.value[protocol] = true
}
function restoreAdaptiveUrlLink(protocol: string, fallback: string) {
  adaptiveBaseUrlOverrides.value[protocol] = false
  adaptiveBaseUrls.value[protocol] = protocol === 'chat_completions' ? editBaseUrl.value.trim() || fallback : fallback
}
const cnBaseUrlPresets = computed(() => {
  if (props.account?.platform === 'opencode_go') return [{ label: `OpenCode ${openCodeMode.value === 'go' ? 'Go' : 'Zen'}`, url: openCodeBaseURL(openCodeMode.value, cnApiMode.value) }]
  if (props.account?.platform === 'kimi' && cnApiMode.value === 'anthropic') return [{ label: t('admin.accounts.cnProviders.anthropic'), url: cnBillingMode.value === 'coding_plan' ? 'https://api.kimi.com/coding' : 'https://api.moonshot.cn/anthropic' }]
  if (props.account?.platform === 'kimi' && cnApiMode.value === 'responses') return [{ label: t('admin.accounts.cnProviders.responses'), url: cnBillingMode.value === 'coding_plan' ? 'https://api.kimi.com/coding/v1' : 'https://api.moonshot.cn/v1' }]
  if (props.account?.platform === 'kimi') return [
    { label: t('admin.accounts.cnProviders.kimiMoonshot'), url: 'https://api.moonshot.cn/v1' },
    { label: t('admin.accounts.cnProviders.kimiCoding'), url: 'https://api.kimi.com/coding/v1' }
  ]
  if (props.account?.platform === 'zhipu') return [{ label: cnApiMode.value === 'anthropic' ? t('admin.accounts.cnProviders.anthropic') : t('admin.accounts.cnProviders.zhipu'), url: cnApiMode.value === 'anthropic' ? 'https://open.bigmodel.cn/api/anthropic' : (cnBillingMode.value === 'coding_plan' ? 'https://open.bigmodel.cn/api/coding/paas/v4' : 'https://open.bigmodel.cn/api/paas/v4') }]
  if (props.account?.platform === 'deepseek') {
    return cnApiMode.value === 'responses'
      ? [{ label: t('admin.accounts.cnProviders.responses'), url: 'https://api.deepseek.com' }]
      : cnApiMode.value === 'anthropic'
        ? [{ label: t('admin.accounts.cnProviders.anthropic'), url: 'https://api.deepseek.com/anthropic' }]
        : [{ label: t('admin.accounts.cnProviders.deepseek'), url: 'https://api.deepseek.com/v1' }]
  }
  if (props.account?.platform === 'minimax') return [{ label: 'MiniMax', url: 'https://api.minimaxi.com/v1' }]
  return []
})
const cnOptionClass = (accent: 'sky' | 'violet' | 'emerald' | 'orange' | 'gray') => {
  const selected: Record<string, string> = {
    sky: 'border-sky-500 bg-sky-50 dark:bg-sky-900/20', violet: 'border-violet-500 bg-violet-50 dark:bg-violet-900/20',
    emerald: 'border-emerald-500 bg-emerald-50 dark:bg-emerald-900/20', orange: 'border-orange-500 bg-orange-50 dark:bg-orange-900/20',
    gray: 'border-gray-200 hover:border-sky-300 dark:border-dark-600 dark:hover:border-sky-700'
  }
  return `flex min-w-0 items-start gap-3 rounded-lg border-2 p-3 text-left transition-all ${selected[accent]}`
}
const cnIconClass = (selected: boolean, accent: 'sky' | 'violet' | 'emerald' | 'orange') => {
  const colors: Record<string, string> = { sky: 'bg-sky-500', violet: 'bg-violet-500', emerald: 'bg-emerald-500', orange: 'bg-orange-500' }
  return `flex h-8 w-8 shrink-0 items-center justify-center rounded-lg ${selected ? `${colors[accent]} text-white` : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'}`
}
const selectCNBillingMode = (mode: CNBillingMode) => {
  if (props.account?.platform === 'kimi') {
    const defaultPaygUrl = 'https://api.moonshot.cn/v1'
    const codingUrl = 'https://api.kimi.com/coding/v1'
    if (mode === 'coding_plan' && editBaseUrl.value === defaultPaygUrl) editBaseUrl.value = codingUrl
    if (mode === 'payg' && editBaseUrl.value === codingUrl) editBaseUrl.value = defaultPaygUrl
    if (cnApiMode.value === 'adaptive') {
      const oldChat = mode === 'coding_plan' ? defaultPaygUrl : codingUrl
      const nextChat = mode === 'coding_plan' ? codingUrl : defaultPaygUrl
      if (adaptiveBaseUrls.value.chat_completions === oldChat) adaptiveBaseUrls.value.chat_completions = nextChat
      const oldAnthropic = mode === 'coding_plan' ? 'https://api.moonshot.cn/anthropic' : 'https://api.kimi.com/coding'
      const nextAnthropic = mode === 'coding_plan' ? 'https://api.kimi.com/coding' : 'https://api.moonshot.cn/anthropic'
      if (adaptiveBaseUrls.value.anthropic === oldAnthropic) adaptiveBaseUrls.value.anthropic = nextAnthropic
    }
  }
  if (props.account?.platform === 'zhipu' && cnApiMode.value === 'adaptive') {
    const paygURL = 'https://open.bigmodel.cn/api/paas/v4'
    const codingURL = 'https://open.bigmodel.cn/api/coding/paas/v4'
    const oldURL = mode === 'coding_plan' ? paygURL : codingURL
    const nextURL = mode === 'coding_plan' ? codingURL : paygURL
    if (adaptiveBaseUrls.value.chat_completions === oldURL) adaptiveBaseUrls.value.chat_completions = nextURL
  }
  if (props.account?.platform === 'zhipu' && cnApiMode.value !== 'adaptive' && cnApiMode.value !== 'anthropic') {
    const paygURL = 'https://open.bigmodel.cn/api/paas/v4'
    const codingURL = 'https://open.bigmodel.cn/api/coding/paas/v4'
    const oldURL = mode === 'coding_plan' ? paygURL : codingURL
    const nextURL = mode === 'coding_plan' ? codingURL : paygURL
    if (editBaseUrl.value.trim() === oldURL) editBaseUrl.value = nextURL
  }
  cnBillingMode.value = mode
}

const selectCNApiMode = (mode: CNApiMode) => {
  if (mode !== 'adaptive') {
    if (cnApiMode.value === 'adaptive') {
      const selectedURL = adaptiveBaseUrls.value[mode]?.trim()
      if (selectedURL) editBaseUrl.value = selectedURL
    } else {
      const current = editBaseUrl.value.trim()
      const known = cnAdaptiveProtocolOptions.value.map(option => option.url)
      const selected = cnAdaptiveProtocolOptions.value.find(option => option.value === mode)
      if (selected && known.includes(current)) editBaseUrl.value = selected.url
    }
  }
  cnApiMode.value = mode
}

const selectCNBaseUrlPreset = (url: string) => {
  editBaseUrl.value = url
  if (isCNProvider.value && cnApiMode.value === 'adaptive') {
    adaptiveBaseUrls.value.chat_completions = url
  }
}

const syncCNChatBaseUrl = () => {
  if (!isCNProvider.value || cnApiMode.value !== 'adaptive') return
  const primary = editBaseUrl.value.trim()
  adaptiveBaseUrls.value.chat_completions = primary
  const parsed = primary.match(/^(https?:\/\/[^/]+)(\/.*)?$/i)
  if (!parsed) return
  const root = parsed[1]
  const path = (parsed[2] || '').replace(/\/+$/, '')
  if (!adaptiveBaseUrlOverrides.value.anthropic) adaptiveBaseUrls.value.anthropic = `${root}${path.replace(/\/v1$/, '')}/anthropic`
  if (!adaptiveBaseUrlOverrides.value.responses) adaptiveBaseUrls.value.responses = primary
}

const mixedChannelWarningMessageText = computed(() => {
  if (mixedChannelWarningDetails.value) {
    return t('admin.accounts.mixedChannelWarning', mixedChannelWarningDetails.value)
  }
  return mixedChannelWarningRawMessage.value
})

const form = reactive({
  name: '',
  notes: '',
  proxy_id: null as number | null,
  concurrency: 1,
  load_factor: null as number | null,
  priority: 1,
  rate_multiplier: 1,
  status: 'active' as 'active' | 'inactive' | 'error',
  group_ids: [] as number[],
  expires_at: null as number | null
})

const selectedUpstreamBillingGuardGroups = computed(() => {
  const selected = new Set(form.group_ids)
  const groups = new Map<number, Group>()
  for (const group of props.account?.groups || []) groups.set(group.id, group)
  for (const group of props.groups) {
    const existing = groups.get(group.id)
    const incomingHasPolicy =
      Object.prototype.hasOwnProperty.call(group, 'upstream_billing_guard_max_multiplier') ||
      Object.prototype.hasOwnProperty.call(group, 'upstream_billing_guard_min_multiplier')
    const existingHasPolicy = existing && (
      Object.prototype.hasOwnProperty.call(existing, 'upstream_billing_guard_max_multiplier') ||
      Object.prototype.hasOwnProperty.call(existing, 'upstream_billing_guard_min_multiplier')
    )
    // Preserve a richer account response when an older groups endpoint returns
    // a shallow object without the new policy field. An explicit null from the
    // newer endpoint still intentionally overrides the old value.
    if (!existing || incomingHasPolicy || !existingHasPolicy) {
      groups.set(group.id, existing ? { ...existing, ...group } : group)
    }
  }
  for (const binding of props.account?.account_groups || []) {
    const mappedGroup = groups.get(binding.group_id)
    const group = mappedGroup || binding.group
    if (!group) continue
    const mappedHasMax = mappedGroup != null && Object.prototype.hasOwnProperty.call(mappedGroup, 'upstream_billing_guard_max_multiplier')
    const mappedHasMin = mappedGroup != null && Object.prototype.hasOwnProperty.call(mappedGroup, 'upstream_billing_guard_min_multiplier')
    const bindingGroupHasMax = binding.group != null && Object.prototype.hasOwnProperty.call(binding.group, 'upstream_billing_guard_max_multiplier')
    const bindingGroupHasMin = binding.group != null && Object.prototype.hasOwnProperty.call(binding.group, 'upstream_billing_guard_min_multiplier')
    const hasRawOverride = Object.prototype.hasOwnProperty.call(binding, 'upstream_billing_guard_override_max_multiplier')
    const rawOverride = hasRawOverride
      ? binding.upstream_billing_guard_override_max_multiplier
      : binding.upstream_billing_guard_max_multiplier
    const effectiveLimit = mappedHasMax
      ? (mappedGroup!.upstream_billing_guard_max_multiplier == null
        ? null
        : rawOverride == null
          ? mappedGroup!.upstream_billing_guard_max_multiplier
          : Math.min(rawOverride, mappedGroup!.upstream_billing_guard_max_multiplier))
      : bindingGroupHasMax
        ? (binding.group!.upstream_billing_guard_max_multiplier == null
          ? null
          : rawOverride == null
            ? binding.group!.upstream_billing_guard_max_multiplier
            : Math.min(rawOverride, binding.group!.upstream_billing_guard_max_multiplier))
        : binding.upstream_billing_guard_max_multiplier ?? null
    groups.set(binding.group_id, {
      ...group,
      upstream_billing_guard_max_multiplier: effectiveLimit,
      upstream_billing_guard_min_multiplier: (() => {
        const groupMin = mappedHasMin
          ? mappedGroup!.upstream_billing_guard_min_multiplier
          : bindingGroupHasMin
            ? binding.group!.upstream_billing_guard_min_multiplier
            : binding.upstream_billing_guard_min_multiplier
        const hasRawMinOverride = Object.prototype.hasOwnProperty.call(binding, 'upstream_billing_guard_override_min_multiplier')
        const rawMin = hasRawMinOverride
          ? binding.upstream_billing_guard_override_min_multiplier
          : binding.upstream_billing_guard_min_multiplier
        return mappedHasMin || bindingGroupHasMin
          ? groupMin == null ? null : rawMin == null ? groupMin : Math.max(rawMin, groupMin)
          : binding.upstream_billing_guard_min_multiplier ?? null
      })(),
        __upstream_billing_guard_default_multiplier: mappedHasMax
          ? mappedGroup!.upstream_billing_guard_max_multiplier ?? null
          : bindingGroupHasMax ? binding.group!.upstream_billing_guard_max_multiplier ?? null : null,
        __upstream_billing_guard_default_min_multiplier: mappedHasMin
          ? mappedGroup!.upstream_billing_guard_min_multiplier ?? null
          : bindingGroupHasMin ? binding.group!.upstream_billing_guard_min_multiplier ?? null : null
    } as GuardGroupView)
  }
  return [...groups.values()].filter((group) => selected.has(group.id))
})

type GuardGroupView = Group & { __upstream_billing_guard_default_multiplier?: number | null; __upstream_billing_guard_default_min_multiplier?: number | null }

const guardGroupDefaultLimit = (group: Group): number | null => {
  const value = (group as GuardGroupView).__upstream_billing_guard_default_multiplier
  if (typeof value === 'number' && Number.isFinite(value) && value >= 0) return value
  const fallback = group.upstream_billing_guard_max_multiplier
  return typeof fallback === 'number' && Number.isFinite(fallback) && fallback >= 0 ? fallback : null
}

const guardOverrideInputValue = (groupID: number): string | number => {
  const value = upstreamBillingGuardGroupOverrides.value[String(groupID)]
  return value == null ? '' : value
}
const guardGroupDefaultMin = (group: Group): number | null => {
  const value = (group as GuardGroupView).__upstream_billing_guard_default_min_multiplier
  if (typeof value === 'number' && Number.isFinite(value) && value >= 0) return value
  const fallback = group.upstream_billing_guard_min_multiplier
  return typeof fallback === 'number' && Number.isFinite(fallback) && fallback >= 0 ? fallback : null
}
const formatGuardRange = (min: number | null, max: number | null): string => {
  if (min == null) {
    return max == null
      ? t('admin.accounts.upstreamBilling.unlimited')
      : `${max}x`
  }
  return max == null
    ? t('admin.accounts.upstreamBilling.minimumOnlyRange', { rate: `${min}x` })
    : `${min}x ~ ${max}x`
}
const guardMinOverrideInputValue = (groupID: number): string | number => upstreamBillingGuardGroupMinOverrides.value[String(groupID)] ?? ''
const handleGuardMinOverrideInput = (groupID: number, event: Event) => {
  const target = event.target
  const raw = target instanceof HTMLInputElement ? target.value : ''
  upstreamBillingGuardGroupMinOverrides.value[String(groupID)] = raw.trim() === '' ? null : raw
}

const setGuardOverride = (groupID: number, raw: string) => {
  upstreamBillingGuardGroupOverrides.value[String(groupID)] = raw.trim() === '' ? null : raw
}

const handleGuardOverrideInput = (groupID: number, event: Event) => {
  const target = event.target
  setGuardOverride(groupID, target instanceof HTMLInputElement ? target.value : '')
}

const finiteGuardOverride = (raw: number | string | null | undefined): number | null => {
  if (raw == null || raw === '') return null
  const value = Number(raw)
  return Number.isFinite(value) && value >= 0 ? value : null
}

const guardOverrideRangeInvalid = (group: Group): boolean => {
  const defaultMin = guardGroupDefaultMin(group)
  const defaultMax = guardGroupDefaultLimit(group)
  const minOverride = finiteGuardOverride(upstreamBillingGuardGroupMinOverrides.value[String(group.id)])
  const maxOverride = finiteGuardOverride(upstreamBillingGuardGroupOverrides.value[String(group.id)])
  const effectiveMin = minOverride ?? defaultMin
  const effectiveMax = maxOverride ?? defaultMax
  return effectiveMin != null && effectiveMax != null && effectiveMin >= effectiveMax
}

const normalizedGuardOverrides = (): Record<string, number> => {
  const selected = new Set(form.group_ids)
  const configured = new Set(
    selectedUpstreamBillingGuardGroups.value
      .filter((group) => guardGroupDefaultLimit(group) != null)
      .map((group) => group.id)
  )
  const result: Record<string, number> = {}
  for (const [groupID, raw] of Object.entries(upstreamBillingGuardGroupOverrides.value)) {
    const id = Number(groupID)
    if (!selected.has(id) || !configured.has(id) || raw == null || raw === '') continue
    const value = Number(raw)
    if (Number.isFinite(value) && value >= 0) result[groupID] = value
  }
  return result
}
const normalizedGuardMinOverrides = (): Record<string, number> => {
  const selected = new Set(form.group_ids)
  const configured = new Set(
    selectedUpstreamBillingGuardGroups.value
      .filter((group) => guardGroupDefaultMin(group) != null)
      .map((group) => group.id)
  )
  const result: Record<string, number> = {}
  for (const [groupID, raw] of Object.entries(upstreamBillingGuardGroupMinOverrides.value)) {
    const value = Number(raw)
    const id = Number(groupID)
    if (selected.has(id) && configured.has(id) && raw != null && raw !== '' && Number.isFinite(value) && value >= 0) {
      result[groupID] = value
    }
  }
  return result
}

const guardOverridesChanged = (): boolean =>
  JSON.stringify(normalizedGuardOverrides()) !== JSON.stringify(initialUpstreamBillingGuardGroupOverrides.value)
const guardMinOverridesChanged = (): boolean => JSON.stringify(normalizedGuardMinOverrides()) !== JSON.stringify(initialUpstreamBillingGuardGroupMinOverrides.value)

const hasChangedInvalidGuardOverrideRange = (): boolean =>
  (guardOverridesChanged() || guardMinOverridesChanged()) &&
  selectedUpstreamBillingGuardGroups.value.some(guardOverrideRangeInvalid)

const configuredUpstreamBillingGuardGroupCount = computed(() =>
  selectedUpstreamBillingGuardGroups.value.filter((group) => {
    const min = group.upstream_billing_guard_min_multiplier
    const max = group.upstream_billing_guard_max_multiplier
    return (typeof min === 'number' && Number.isFinite(min) && min >= 0) || (typeof max === 'number' && Number.isFinite(max) && max >= 0)
  }).length
)

const activeManualUpstreamMultiplier = computed(() =>
  upstreamBillingProbeStatus.value === 'unsupported'
    ? manualMultiplierFromValue(manualUpstreamMultiplier.value)
    : null
)

const upstreamBillingGuardObservedRate = computed(() => {
  if (activeManualUpstreamMultiplier.value != null) {
    return activeManualUpstreamMultiplier.value
  }
  const value = props.account?.upstream_billing_guard_observed_multiplier
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 0) return null
  return convertedUpstreamRate(value, adaptiveFactorFromValue(props.account?.extra?.[ADAPTIVE_UPSTREAM_MULTIPLIER_FACTOR_KEY]))
})

const adaptiveFactorFromValue = (value: unknown): number => {
  const parsed = Number(value)
  return Number.isFinite(parsed) && parsed >= 0.001 && parsed <= 100 ? parsed : 1
}

const upstreamBillingObservedRate = computed<number | null>(() => {
  const value = props.account?.extra?.upstream_billing_probe?.data?.effective_rate_multiplier
  return typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : null
})

const convertedUpstreamRate = (value: number, factor: number): number | null => {
  const converted = value * factor
  return Number.isFinite(converted) && converted >= 0 ? converted : null
}

const adaptiveUpstreamSchedulingRate = computed<number | null>(() => {
  const observed = upstreamBillingObservedRate.value
  return observed == null
    ? null
    : convertedUpstreamRate(observed, adaptiveFactorFromValue(adaptiveUpstreamMultiplierFactor.value))
})

const formatAdaptiveSchedulingRate = (value: number | null): string => value == null ? '-' : `${Number(value.toPrecision(6))}x`

const upstreamBillingGuardGroupSummaries = computed(() =>
  selectedUpstreamBillingGuardGroups.value.map((group) => {
    const rawLimit = group.upstream_billing_guard_max_multiplier
    const rawMin = group.upstream_billing_guard_min_multiplier
    const configured = (typeof rawLimit === 'number' && Number.isFinite(rawLimit) && rawLimit >= 0) || (typeof rawMin === 'number' && Number.isFinite(rawMin) && rawMin >= 0)
    if (!configured) {
      return {
        group,
        defaultLimit: guardGroupDefaultLimit(group),
        defaultMin: guardGroupDefaultMin(group),
        limitLabel: t('admin.accounts.upstreamBilling.groupNotConfigured'),
        statusLabel: t('admin.accounts.upstreamBilling.unlimited'),
        badgeClass: 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
      }
    }

    const limit = typeof rawLimit === 'number' ? Number(rawLimit.toPrecision(8)) : null
    const min = typeof rawMin === 'number' ? Number(rawMin.toPrecision(8)) : null
    const range = formatGuardRange(min, limit)
    const invalidRange = min != null && limit != null && min >= limit
    if (!upstreamBillingGuardEnabled.value) {
      return {
        group,
        defaultLimit: guardGroupDefaultLimit(group),
        defaultMin: guardGroupDefaultMin(group), limitLabel: t('admin.accounts.upstreamBilling.guardLimitDetail', { rate: range }),
        statusLabel: t('admin.accounts.upstreamBilling.guardDisabled'),
        badgeClass: 'bg-gray-100 text-gray-600 dark:bg-dark-600 dark:text-gray-300'
      }
    }
    if ((!upstreamBillingAutoProbeEnabled.value && activeManualUpstreamMultiplier.value == null) || invalidRange || (upstreamBillingGuardObservedRate.value != null && ((min != null && upstreamBillingGuardObservedRate.value < min) || (limit != null && upstreamBillingGuardObservedRate.value > limit)))) {
      return {
        group,
        defaultLimit: guardGroupDefaultLimit(group),
        defaultMin: guardGroupDefaultMin(group), limitLabel: t('admin.accounts.upstreamBilling.guardLimitDetail', { rate: range }),
        statusLabel: upstreamBillingGuardObservedRate.value != null && min != null && upstreamBillingGuardObservedRate.value < min ? t('admin.accounts.upstreamBilling.guardBelowMin') : t('admin.accounts.upstreamBilling.guardPaused'),
        badgeClass: 'bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300'
      }
    }
    if (upstreamBillingGuardObservedRate.value == null) {
      return {
        group,
        defaultLimit: guardGroupDefaultLimit(group),
        defaultMin: guardGroupDefaultMin(group), limitLabel: t('admin.accounts.upstreamBilling.guardLimitDetail', { rate: range }),
        statusLabel: t('admin.accounts.upstreamBilling.guardWaitingFirstProbe'),
        badgeClass: 'bg-gray-100 text-gray-600 dark:bg-dark-600 dark:text-gray-300'
      }
    }
    return {
      group,
      defaultLimit: guardGroupDefaultLimit(group),
      defaultMin: guardGroupDefaultMin(group), limitLabel: t('admin.accounts.upstreamBilling.guardLimitDetail', { rate: range }),
      statusLabel: t('admin.accounts.upstreamBilling.guardAvailable'),
      badgeClass: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
    }
  })
)

const toggleUpstreamBillingGuard = () => {
  if (!upstreamBillingGuardEnabled.value && configuredUpstreamBillingGuardGroupCount.value === 0) return
  upstreamBillingGuardEnabled.value = !upstreamBillingGuardEnabled.value
  if (upstreamBillingGuardEnabled.value) {
    if (activeManualUpstreamMultiplier.value == null) upstreamBillingAutoProbeEnabled.value = true
  }
}

const toggleUpstreamBillingAutoProbe = () => {
  upstreamBillingAutoProbeEnabled.value = !upstreamBillingAutoProbeEnabled.value
  if (!upstreamBillingAutoProbeEnabled.value) {
    upstreamBillingRateSyncEnabled.value = false
    if (activeManualUpstreamMultiplier.value == null) upstreamBillingGuardEnabled.value = false
  }
}

const toggleUpstreamBillingRateSync = () => {
  upstreamBillingRateSyncEnabled.value = !upstreamBillingRateSyncEnabled.value
  if (upstreamBillingRateSyncEnabled.value) {
    upstreamBillingAutoProbeEnabled.value = true
  }
}

const statusOptions = computed(() => {
  const options = [
    { value: 'active', label: t('common.active') },
    { value: 'inactive', label: t('common.inactive') }
  ]
  if (form.status === 'error') {
    options.push({ value: 'error', label: t('admin.accounts.status.error') })
  }
  return options
})

const expiresAtInput = computed({
  get: () => formatDateTimeLocal(form.expires_at),
  set: (value: string) => {
    form.expires_at = parseDateTimeLocal(value)
  }
})

// Watchers
const normalizePoolModeRetryCount = (value: number) => {
  if (!Number.isFinite(value)) {
    return DEFAULT_POOL_MODE_RETRY_COUNT
  }
  const normalized = Math.trunc(value)
  if (normalized < 0) {
    return 0
  }
  if (normalized > NORMAL_POOL_MODE_RETRY_MAX) {
    return NORMAL_POOL_MODE_RETRY_MAX
  }
  return normalized
}

const normalizePoolSoftCooldownErrorThreshold = (value: number) => {
  if (!Number.isFinite(value)) {
    return DEFAULT_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD
  }
  const normalized = Math.trunc(value)
  if (normalized < 1) {
    return DEFAULT_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD
  }
  if (normalized > MAX_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD) {
    return MAX_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD
  }
  return normalized
}

const togglePoolSoftCooldown = () => {
  const next = !poolSoftCooldownEnabled.value
  poolSoftCooldownEnabled.value = next
  if (next) {
    poolSoftCooldownErrorThreshold.value = DEFAULT_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD
  }
}

const normalizeUpstreamConcurrencyRaceRetryCount = (value: number) => {
  if (!Number.isFinite(value)) {
    return DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT
  }
  const normalized = Math.trunc(value)
  if (normalized < 1) {
    return 1
  }
  if (normalized > MAX_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT) {
    return MAX_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT
  }
  return normalized
}

const normalizeUpstreamConcurrencyRaceRetryDelayMs = (value: number) => {
  if (!Number.isFinite(value)) {
    return DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS
  }
  const normalized = Math.trunc(value)
  if (normalized < MIN_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS) {
    return MIN_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS
  }
  if (normalized > MAX_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS) {
    return MAX_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS
  }
  return normalized
}

const normalizeUpstreamConcurrencyRaceMaxElapsedMs = (value: number) => {
  if (!Number.isFinite(value)) {
    return DEFAULT_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS
  }
  const normalized = Math.trunc(value)
  if (normalized < MIN_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS) {
    return MIN_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS
  }
  if (normalized > MAX_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS) {
    return MAX_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS
  }
  return normalized
}

const loadModelRestrictionFromMapping = (rawMapping?: Record<string, unknown>) => {
  const parsed = splitModelMappingObject(rawMapping)
  allowedModels.value = parsed.allowedModels
  modelMappings.value = parsed.modelMappings
  modelRestrictionMode.value =
    parsed.modelMappings.length > 0 && parsed.allowedModels.length === 0
      ? 'mapping'
      : 'whitelist'
}

const buildModelRestrictionMapping = () =>
  buildModelMappingObject('combined', allowedModels.value, modelMappings.value)

const ollamaModelsWithoutMapping = (account: Account): string[] => {
  const configured = account.extra?.allowed_models
  if (configured === undefined || configured === null) return [...getModelsByPlatform('ollama_cloud')]
  if (!Array.isArray(configured) || !configured.every(model => typeof model === 'string')) return []
  return [...new Set(configured.map(model => model.trim()))].sort()
}

const upstreamRequestIdHeader = ref('')
const upstreamGroupSyncEnabled = ref(false)
function readUpstreamRequestIdHeader(extra: Account['extra']) {
  const header = extra?.upstream_request_id_header
  return typeof header === 'string' ? header.trim() : ''
}

const syncFormFromAccount = (newAccount: Account | null) => {
  antigravityModelMetadata.value = {}
  if (!newAccount) {
    return
  }
  antigravityMixedChannelConfirmed.value = false
  showMixedChannelWarning.value = false
  mixedChannelWarningDetails.value = null
  mixedChannelWarningRawMessage.value = ''
  mixedChannelWarningAction.value = null
  upstreamRequestIdHeader.value = readUpstreamRequestIdHeader(newAccount.extra)
  upstreamGroupSyncEnabled.value = newAccount.extra?.upstream_billing_group_sync_enabled === true
  form.name = newAccount.name
  form.notes = newAccount.notes || ''
  form.proxy_id = newAccount.proxy_id
  form.concurrency = newAccount.concurrency
  form.load_factor = newAccount.load_factor ?? null
  form.priority = newAccount.priority
  form.rate_multiplier = newAccount.rate_multiplier ?? 1
  form.status = (newAccount.status === 'active' || newAccount.status === 'inactive' || newAccount.status === 'error')
    ? newAccount.status
    : 'active'
  form.group_ids = newAccount.group_ids || []
  form.expires_at = newAccount.expires_at ?? null

  // Load intercept warmup requests setting (applies to all account types)
  const credentials = newAccount.credentials as Record<string, unknown> | undefined
  additionalConnection.value = providerConnection(newAccount.platform, credentials)
  geminiAIStudioTierChanged.value = false
  editGeminiAIStudioTier.value = typeof credentials?.tier_id === 'string' && credentials.tier_id.trim().toLowerCase() === 'aistudio_paid'
    ? 'aistudio_paid'
    : 'aistudio_free'
  antigravityProjectId.value = newAccount.platform === 'antigravity' && typeof credentials?.project_id === 'string' ? credentials.project_id : ''
  geminiCacheEnabled.value = credentials?.gemini_explicit_cache_enabled === true
  geminiCacheTTL.value = Number(credentials?.gemini_explicit_cache_max_ttl_seconds ?? 86400)
  const accountExtra = (newAccount.extra as Record<string, unknown>) || {}
  openaiPassthroughModelFilterEnabled.value = accountExtra.openai_passthrough_model_filter === true
  openaiFlattenNamespacesEnabled.value = accountExtra.openai_responses_flatten_namespaces === true
  openAIImagesURLToBase64Enabled.value = accountExtra.images_url_to_b64_json === true
  openAIImageSizeTiers.value = readOpenAIImageSizeTiers(accountExtra)
  const fpMode = accountExtra.codex_fingerprint_mode
  codexFingerprintMode.value = fpMode === 'device' || fpMode === 'session' || fpMode === 'full' ? fpMode : 'off'
  codexRequestCompression.value = newAccount.extra?.codex_request_compression === true
  editPlanType.value = typeof credentials?.plan_type === 'string' ? credentials.plan_type.trim().toLowerCase() : ''
  cnBillingMode.value = accountExtra.cn_billing_mode === 'coding_plan' && ['kimi', 'zhipu', 'minimax'].includes(newAccount.platform)
    ? 'coding_plan'
    : 'payg'
  editZhipuOrganization.value =
    newAccount.platform === 'zhipu' && typeof credentials?.zhipu_organization === 'string'
      ? credentials.zhipu_organization
      : ''
  editZhipuProject.value =
    newAccount.platform === 'zhipu' && typeof credentials?.zhipu_project === 'string'
      ? credentials.zhipu_project
      : ''
  openCodeMode.value = (credentials?.account_mode ?? accountExtra.account_mode) === 'zen' ? 'zen' : 'go'
  openCodeRules.value = readOpenCodeRules(credentials?.protocol_rules)
  cnApiMode.value = readCNApiMode(newAccount)
  const configuredAdaptiveUrls = (accountExtra.cn_api_base_urls ?? credentials?.api_base_urls) as Record<string, unknown> | undefined
  resetAdaptiveBaseUrls()
  if (configuredAdaptiveUrls && typeof configuredAdaptiveUrls === 'object') {
    for (const option of cnAdaptiveProtocolOptions.value) {
      const configured = configuredAdaptiveUrls[option.value]
      if (typeof configured === 'string' && configured.trim()) adaptiveBaseUrls.value[option.value] = configured.trim()
    }
  }
  const configuredOverrides = accountExtra.cn_api_base_url_overrides as Record<string, unknown> | undefined
  if (configuredOverrides && typeof configuredOverrides === 'object') {
    for (const option of cnAdaptiveProtocolOptions.value) {
      adaptiveBaseUrlOverrides.value[option.value] = configuredOverrides[option.value] === true
    }
  }
  if ((!configuredAdaptiveUrls || typeof configuredAdaptiveUrls.chat_completions !== 'string' || !configuredAdaptiveUrls.chat_completions.trim()) && typeof credentials?.base_url === 'string' && credentials.base_url.trim()) {
    adaptiveBaseUrls.value.chat_completions = credentials.base_url.trim()
  }
  loadPromptCacheCreationOptimizationFromCredentials(credentials || {}, newAccount)
  loadDownstreamCacheMarkupFromCredentials(credentials || {}, newAccount)
  interceptWarmupRequests.value = credentials?.intercept_warmup_requests === true
  const canUseHeaderOverride =
    newAccount.parent_account_id == null &&
    isHeaderOverrideCapable(newAccount.platform, newAccount.type)
  headerOverrideEnabled.value = canUseHeaderOverride && credentials?.header_override_enabled === true
  headerOverrideRows.value = canUseHeaderOverride
    ? splitHeaderOverridesObject(credentials?.header_overrides)
    : []
  grokOAuthCustomBaseUrlEnabled.value = newAccount.platform === 'grok' && newAccount.type === 'oauth' && isCustomGrokBaseUrl(credentials?.base_url)
  grokOAuthBaseUrl.value = grokOAuthCustomBaseUrlEnabled.value ? String(credentials?.base_url || '') : ''
  autoPauseOnExpired.value = newAccount.auto_pause_on_expired === true
  editVertexProjectId.value = ''
  editVertexClientEmail.value = ''
  editVertexLocation.value = 'us-central1'

  // Load mixed scheduling setting (only for antigravity accounts)
  mixedScheduling.value = false
  allowOverages.value = false
  const extra = newAccount.extra as Record<string, unknown> | undefined
  const grokClientToolCacheSetting = extra?.[GROK_CLIENT_TOOL_CACHE_EXTRA_KEY]
  grokClientToolCacheEnabled.value =
    newAccount.platform === 'grok' &&
    newAccount.type === 'oauth' &&
    (grokClientToolCacheSetting === undefined || grokClientToolCacheSetting === true)
  const mediaEligibilityMode = normalizeGrokMediaEligibilityMode(extra?.grok_media_eligible)
  grokMediaEligibilityMode.value = mediaEligibilityMode
  initialGrokMediaEligibilityMode.value = mediaEligibilityMode
  upstreamBillingAutoProbeEnabled.value = extra?.upstream_billing_probe_enabled === true
  upstreamBillingRateSyncEnabled.value =
    upstreamBillingAutoProbeEnabled.value && extra?.upstream_billing_rate_sync_enabled === true
  adaptiveUpstreamMultiplierFactor.value = adaptiveFactorFromValue(extra?.[ADAPTIVE_UPSTREAM_MULTIPLIER_FACTOR_KEY])
  initialAdaptiveUpstreamMultiplierFactor.value = adaptiveUpstreamMultiplierFactor.value
  manualUpstreamMultiplier.value = manualMultiplierFromValue(extra?.[MANUAL_UPSTREAM_MULTIPLIER_KEY])
  initialManualUpstreamMultiplier.value = manualMultiplierFromValue(manualUpstreamMultiplier.value)
  upstreamBillingGuardEnabled.value = newAccount.upstream_billing_guard_enabled === true
  initialUpstreamBillingGuardEnabled.value = upstreamBillingGuardEnabled.value
  const overrides: Record<string, number | string | null> = {}
  const minOverrides: Record<string, number | string | null> = {}
  for (const binding of newAccount.account_groups || []) {
    const value = binding.upstream_billing_guard_override_max_multiplier
    if (typeof value === 'number' && Number.isFinite(value) && value >= 0) {
      overrides[String(binding.group_id)] = value
    }
    const minValue = binding.upstream_billing_guard_override_min_multiplier
    if (typeof minValue === 'number' && Number.isFinite(minValue) && minValue >= 0) minOverrides[String(binding.group_id)] = minValue
  }
  upstreamBillingGuardGroupOverrides.value = overrides
  initialUpstreamBillingGuardGroupOverrides.value = Object.fromEntries(
    Object.entries(overrides).filter(([, value]) => typeof value === 'number')
  ) as Record<string, number>
  upstreamBillingGuardGroupMinOverrides.value = minOverrides
  initialUpstreamBillingGuardGroupMinOverrides.value = Object.fromEntries(Object.entries(minOverrides).filter(([, value]) => typeof value === 'number')) as Record<string, number>
  mixedScheduling.value = extra?.mixed_scheduling === true
  allowOverages.value = extra?.allow_overages === true
  autoPause5hThreshold.value = typeof extra?.auto_pause_5h_threshold === 'number' ? extra.auto_pause_5h_threshold * 100 : null
  autoPause7dThreshold.value = typeof extra?.auto_pause_7d_threshold === 'number' ? extra.auto_pause_7d_threshold * 100 : null
  autoPause5hDisabled.value = extra?.auto_pause_5h_disabled === true
  autoPause7dDisabled.value = extra?.auto_pause_7d_disabled === true

  // Load OpenAI passthrough toggle (OpenAI OAuth/API Key)
  openaiPassthroughEnabled.value = false
  openAILongContextBillingEnabled.value = false
  openAIResponsesPassthroughCompatEnabled.value = false
  openAIResponsesArgumentsObjectCompatEnabled.value = false
  openAICompactMode.value = 'auto'
  openAIResponsesMode.value = 'auto'
  openAIEndpointCapabilities.value = ['chat_completions', 'embeddings']
  seedanceEnabled.value = false
  openAICompactModelMappings.value = []
  openaiOAuthResponsesWebSocketV2Mode.value = OPENAI_WS_MODE_OFF
  openaiAPIKeyResponsesWebSocketV2Mode.value = OPENAI_WS_MODE_OFF
  openaiOAuthChatGPTPreambleFlushEnabled.value = false
  openaiAPIKeyPreambleFlushEnabled.value = false
  openaiOAuthChatGPTSSECommentPreflushEnabled.value = false
  openaiAPIKeySSECommentPreflushEnabled.value = false
  openaiOAuthChatGPTSafeTokenPlaceholderEnabled.value = false
  openaiAPIKeySafeTokenPlaceholderEnabled.value = false
  openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled.value = false
  resetOpenAIFirstTokenTimeoutPlaceholderMs('oauth')
  resetOpenAIFirstTokenTimeoutPlaceholderGuard('oauth')
  resetOpenAIOAuthFirstTokenTimeoutStages()
  openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value = false
  resetOpenAIFirstTokenTimeoutPlaceholderMs('apikey')
  resetOpenAIFirstTokenTimeoutPlaceholderGuard('apikey')
  openaiAPIKeyFirstTokenTimeoutStageConfig.value = gatewayAPIKeyFirstTokenTimeoutStages.value
  openaiOAuthFirstTokenTimeoutStageConfig.value = gatewayOAuthFirstTokenTimeoutStages.value
  codexCLIOnlyEnabled.value = false
  codexCLIOnlyAllowClaudeCodeEnabled.value = false
  codexImageGenerationBridgeMode.value = 'inherit'
  codexVideoReadBridgeMode.value = 'inherit'
  anthropicPassthroughEnabled.value = false
  anthropicKiroEnabled.value = false
  anthropicAPIKeyAuthScheme.value = 'x_api_key'
  webSearchEmulationMode.value = 'default'
  if (newAccount.platform === 'openai' && (newAccount.type === 'oauth' || newAccount.type === 'setup-token' || newAccount.type === 'apikey')) {
    openaiPassthroughEnabled.value = extra?.openai_passthrough === true || extra?.openai_oauth_passthrough === true
    openAILongContextBillingEnabled.value = extra?.openai_long_context_billing_enabled === true
    openAIResponsesPassthroughCompatEnabled.value =
      (newAccount.type === 'oauth' || newAccount.type === 'apikey') &&
      openaiPassthroughEnabled.value &&
      extra?.openai_responses_passthrough_compat === true
    openAIResponsesArgumentsObjectCompatEnabled.value =
      (newAccount.type === 'oauth' || newAccount.type === 'apikey') &&
      openaiPassthroughEnabled.value &&
      extra?.openai_responses_arguments_object_compat === true
    openAICompactMode.value = (extra?.openai_compact_mode as OpenAICompactMode) || 'auto'
    if (newAccount.type === 'apikey') {
      openAIResponsesMode.value = normalizeOpenAIResponsesMode(extra?.openai_responses_mode)
      openAIImageInputModels.value = Array.isArray(extra?.image_input_models)
        ? extra.image_input_models.filter((item): item is string => typeof item === 'string').join('\n')
        : ''
      openaiAPIKeyPreambleFlushEnabled.value = extra?.openai_apikey_preamble_flush_enabled === true
      openaiAPIKeySSECommentPreflushEnabled.value = extra?.openai_apikey_sse_comment_preflush_enabled === true
      openaiAPIKeySafeTokenPlaceholderEnabled.value = extra?.openai_apikey_safe_token_placeholder_enabled === true
      openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value =
        extra?.openai_apikey_first_token_timeout_placeholder_enabled === true
      openaiAPIKeyFirstTokenTimeoutPlaceholderMs.value = normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderMs(
        extra?.openai_apikey_first_token_timeout_placeholder_ms
      )
      openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled.value =
        extra?.openai_apikey_first_token_timeout_placeholder_guard_enabled !== false
      openaiAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMs.value = normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMs(
        extra?.openai_apikey_first_token_timeout_placeholder_guard_max_ms
      )
      const hasAPIKeyStages = extra?.openai_apikey_first_token_timeout_placeholder_stages !== undefined ||
        extra?.openai_apikey_first_token_timeout_placeholder_ms !== undefined ||
        extra?.openai_apikey_first_token_timeout_placeholder_guard_max_ms !== undefined
      openaiAPIKeyFirstTokenTimeoutStageConfig.value = hasAPIKeyStages
        ? readOpenAIApiKeyFirstTokenTimeoutStageConfig(extra)
        : gatewayAPIKeyFirstTokenTimeoutStages.value
      openAIEndpointCapabilities.value = readOpenAIEndpointCapabilities(
        newAccount.credentials as Record<string, unknown> | undefined
      )
      if (!openAITextGenerationCapabilityEnabled.value) {
        openAIResponsesMode.value = 'auto'
      }
    }
    const codexImageGenerationBridgeValue = typeof extra?.codex_image_generation_bridge === 'boolean'
      ? extra.codex_image_generation_bridge
      : extra?.codex_image_generation_bridge_enabled
    if (extra?.codex_image_generation_explicit_tool_policy === 'strip') {
      codexImageGenerationBridgeMode.value = 'block'
    } else if (codexImageGenerationBridgeValue === true) {
      codexImageGenerationBridgeMode.value = 'enabled'
    } else if (codexImageGenerationBridgeValue === false) {
      codexImageGenerationBridgeMode.value = 'disabled'
    }
    if (newAccount.type === 'oauth') {
      const nestedOpenAIExtra = extra?.openai && typeof extra.openai === 'object' && !Array.isArray(extra.openai)
        ? (extra.openai as Record<string, unknown>)
        : undefined
      const videoBridgeValue = extra && Object.prototype.hasOwnProperty.call(extra, 'codex_video_read_bridge')
        ? extra.codex_video_read_bridge
        : typeof extra?.codex_video_read_bridge_enabled === 'boolean'
          ? extra.codex_video_read_bridge_enabled
          : typeof nestedOpenAIExtra?.codex_video_read_bridge === 'boolean'
            ? nestedOpenAIExtra.codex_video_read_bridge
            : nestedOpenAIExtra?.codex_video_read_bridge_enabled
      if (videoBridgeValue === true) codexVideoReadBridgeMode.value = 'enabled'
      else if (videoBridgeValue === false) codexVideoReadBridgeMode.value = 'disabled'
    }
    openaiOAuthResponsesWebSocketV2Mode.value = resolveOpenAIWSModeFromExtra(extra, {
      modeKey: 'openai_oauth_responses_websockets_v2_mode',
      enabledKey: 'openai_oauth_responses_websockets_v2_enabled',
      fallbackEnabledKeys: ['responses_websockets_v2_enabled', 'openai_ws_enabled'],
      defaultMode: OPENAI_WS_MODE_OFF
    })
    openaiAPIKeyResponsesWebSocketV2Mode.value = resolveOpenAIWSModeFromExtra(extra, {
      modeKey: 'openai_apikey_responses_websockets_v2_mode',
      enabledKey: 'openai_apikey_responses_websockets_v2_enabled',
      fallbackEnabledKeys: ['responses_websockets_v2_enabled', 'openai_ws_enabled'],
      defaultMode: OPENAI_WS_MODE_OFF
    })
    if (newAccount.type === 'oauth') {
      openaiOAuthChatGPTPreambleFlushEnabled.value = extra?.openai_oauth_chatgpt_preamble_flush_enabled === true
      openaiOAuthChatGPTSSECommentPreflushEnabled.value = extra?.openai_oauth_chatgpt_sse_comment_preflush_enabled === true
      openaiOAuthChatGPTSafeTokenPlaceholderEnabled.value =
        extra?.openai_oauth_chatgpt_safe_token_placeholder_enabled === true
      openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled.value =
        extra?.openai_oauth_chatgpt_first_token_timeout_placeholder_enabled === true
      openaiOAuthChatGPTFirstTokenTimeoutPlaceholderMs.value = normalizeOpenAIFirstTokenTimeoutPlaceholderMs(
        extra?.openai_oauth_chatgpt_first_token_timeout_placeholder_ms
      )
      openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled.value =
        extra?.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_enabled !== false
      openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMs.value = normalizeOpenAIFirstTokenTimeoutPlaceholderGuardMaxMs(
        extra?.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms
      )
      const hasOAuthStages = extra?.openai_oauth_chatgpt_first_token_timeout_placeholder_stages !== undefined ||
        extra?.openai_oauth_chatgpt_first_token_timeout_placeholder_ms !== undefined ||
        extra?.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms !== undefined
      openaiOAuthFirstTokenTimeoutStageConfig.value = hasOAuthStages
        ? readOpenAIOAuthFirstTokenTimeoutStageConfig(extra)
        : gatewayOAuthFirstTokenTimeoutStages.value
      codexCLIOnlyEnabled.value = extra?.codex_cli_only === true
      codexCLIOnlyAllowClaudeCodeEnabled.value =
        Array.isArray(extra?.codex_cli_only_allowed_clients) &&
        (extra.codex_cli_only_allowed_clients as unknown[]).includes('claude_code')
    }
    const credentials = newAccount.credentials as Record<string, unknown> | undefined
    const compactMappings = credentials?.compact_model_mapping as Record<string, string> | undefined
    if (compactMappings && typeof compactMappings === 'object') {
      openAICompactModelMappings.value = Object.entries(compactMappings).map(([from, to]) => ({ from, to }))
    }
  }
  if (newAccount.platform === 'anthropic' && newAccount.type === 'apikey') {
    anthropicPassthroughEnabled.value = extra?.anthropic_passthrough === true
    anthropicKiroEnabled.value = extra?.anthropic_kiro === true
    anthropicAPIKeyAuthScheme.value = extra?.anthropic_apikey_auth_scheme === 'authorization_bearer' ? 'authorization_bearer' : 'x_api_key'
  }
  if ((newAccount.platform === 'anthropic' || newAccount.platform === 'openai') && newAccount.type === 'apikey') {
    // 三态：string "default"/"enabled"/"disabled"，向后兼容旧 bool
    const wsVal = extra?.web_search_emulation
    if (wsVal === 'enabled' || wsVal === 'disabled') {
      webSearchEmulationMode.value = wsVal
    } else if (wsVal === true) {
      webSearchEmulationMode.value = 'enabled'
    } else {
      webSearchEmulationMode.value = 'default'
    }
  }

  // Load quota limit for apikey/bedrock accounts (bedrock quota is also loaded in its own branch above)
  if (supportsAccountQuota(newAccount)) {
    const quotaVal = extra?.quota_limit as number | undefined
    editQuotaLimit.value = (quotaVal && quotaVal > 0) ? quotaVal : null
    const dailyVal = extra?.quota_daily_limit as number | undefined
    editQuotaDailyLimit.value = (dailyVal && dailyVal > 0) ? dailyVal : null
    const weeklyVal = extra?.quota_weekly_limit as number | undefined
    editQuotaWeeklyLimit.value = (weeklyVal && weeklyVal > 0) ? weeklyVal : null
    // Load quota reset mode config
    editDailyResetMode.value = (extra?.quota_daily_reset_mode as 'rolling' | 'fixed') || null
    editDailyResetHour.value = (extra?.quota_daily_reset_hour as number) ?? null
    editWeeklyResetMode.value = (extra?.quota_weekly_reset_mode as 'rolling' | 'fixed') || null
    editWeeklyResetDay.value = (extra?.quota_weekly_reset_day as number) ?? null
    editWeeklyResetHour.value = (extra?.quota_weekly_reset_hour as number) ?? null
    editResetTimezone.value = (extra?.quota_reset_timezone as string) || null
    // Load quota notify config
    loadQuotaNotifyFromExtra(extra)
  } else {
    editQuotaLimit.value = null
    editQuotaDailyLimit.value = null
    editQuotaWeeklyLimit.value = null
    editDailyResetMode.value = null
    editDailyResetHour.value = null
    editWeeklyResetMode.value = null
    editWeeklyResetDay.value = null
    editWeeklyResetHour.value = null
    editResetTimezone.value = null
    resetQuotaNotify()
  }

  // Load antigravity model mapping (Antigravity 只支持映射模式)
  if (newAccount.platform === 'antigravity') {
    const credentials = newAccount.credentials as Record<string, unknown> | undefined

    // Antigravity 始终使用映射模式
    antigravityModelRestrictionMode.value = 'mapping'
    antigravityWhitelistModels.value = []

    // 从 model_mapping 读取映射配置
    const rawAgMapping = credentials?.model_mapping as Record<string, string> | undefined
    if (rawAgMapping && typeof rawAgMapping === 'object') {
      const entries = Object.entries(rawAgMapping)
      // 无论是白名单样式(key===value)还是真正的映射，都统一转换为映射列表
      antigravityModelMetadata.value = {}
      antigravityModelMappings.value = entries.map(([from, to]) => ({ from, to }))
    } else {
      // 兼容旧数据：从 model_whitelist 读取，转换为映射格式
      const rawWhitelist = credentials?.model_whitelist
      if (Array.isArray(rawWhitelist) && rawWhitelist.length > 0) {
        antigravityModelMappings.value = rawWhitelist
          .map((v) => String(v).trim())
          .filter((v) => v.length > 0)
          .map((m) => ({ from: m, to: m }))
      } else {
        antigravityModelMappings.value = []
      }
    }
  } else {
    antigravityModelRestrictionMode.value = 'mapping'
    antigravityWhitelistModels.value = []
    antigravityModelMappings.value = []
  }

  // Load quota control settings (Anthropic OAuth/SetupToken only)
  loadQuotaControlSettings(newAccount)

  loadTempUnschedRules(credentials)

  // Initialize API Key fields for apikey type
  if (newAccount.type === 'apikey' && newAccount.credentials) {
    const credentials = newAccount.credentials as Record<string, unknown>
      editBaseUrl.value = (credentials.base_url as string) || defaultBaseUrl.value
    openAIRelayServiceTier.value = newAccount.platform === 'openai' &&
      isCustomOpenAIBaseUrl(editBaseUrl.value) && extra?.[OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_EXTRA_KEY] === true

    // Load model mappings and detect mode
    loadModelRestrictionFromMapping(credentials.model_mapping as Record<string, unknown> | undefined)
    if (newAccount.platform === 'ollama_cloud' && allowedModels.value.length === 0 && modelMappings.value.length === 0) {
      allowedModels.value = ollamaModelsWithoutMapping(newAccount)
    }

    // Load pool mode
    poolModeEnabled.value = credentials.pool_mode === true
    poolSoftCooldownEnabled.value = credentials.pool_soft_cooldown_enabled !== false
    poolSoftCooldownErrorThreshold.value = normalizePoolSoftCooldownErrorThreshold(
      Number(credentials.pool_soft_cooldown_error_threshold ?? DEFAULT_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD)
    )
    videoRelayEnabled.value = newAccount.platform === 'openai' && extra?.codex_video_read_bridge === true
    if (newAccount.platform === 'typesafe' && !allowedModels.value.length && !modelMappings.value.length) {
      allowedModels.value = Array.isArray(extra?.allowed_models) ? extra.allowed_models.filter((id): id is string => typeof id === 'string') : ['jev-latest']
    }
    imagePoolModeEnabled.value = credentials.image_pool_mode === true
    loadCacheBoostAndIsolationFromCredentials(credentials)
    syncingAccountState.value = true
    upstreamConcurrencyRaceEnabled.value = credentials.upstream_concurrency_race_enabled === true
    syncingAccountState.value = false
    upstreamConcurrencyRaceRetryDelayMs.value = normalizeUpstreamConcurrencyRaceRetryDelayMs(
      Number(credentials.upstream_concurrency_race_retry_delay_ms ?? DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS)
    )
    upstreamConcurrencyRaceMaxElapsedMs.value = normalizeUpstreamConcurrencyRaceMaxElapsedMs(
      Number(credentials.upstream_concurrency_race_max_elapsed_ms ?? DEFAULT_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS)
    )
    const hasIndependentRaceRetryCount = credentials.upstream_concurrency_race_retry_count !== undefined
    const legacyPoolRetryCount = Number(credentials.pool_mode_retry_count ?? DEFAULT_POOL_MODE_RETRY_COUNT)
    const legacyNormalRetryCountBackup = Number(credentials.upstream_concurrency_race_retry_count_backup)
    poolModeRetryCount.value = !hasIndependentRaceRetryCount && Number.isFinite(legacyNormalRetryCountBackup)
      ? normalizePoolModeRetryCount(legacyNormalRetryCountBackup)
      : hasIndependentRaceRetryCount
        ? normalizePoolModeRetryCount(legacyPoolRetryCount)
        : upstreamConcurrencyRaceEnabled.value
          ? DEFAULT_POOL_MODE_RETRY_COUNT
          : normalizePoolModeRetryCount(legacyPoolRetryCount)
    upstreamConcurrencyRaceRetryCount.value = normalizeUpstreamConcurrencyRaceRetryCount(
      Number(
        hasIndependentRaceRetryCount
          ? credentials.upstream_concurrency_race_retry_count
          : DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT
      )
    )
    if (newAccount.platform === 'openai') {
      poolModeRetryStatusCodes.value = normalizePoolModeRetryStatusCodes(credentials.pool_mode_retry_status_codes)
      poolModeBuiltinRetryEnabled.value = credentials.pool_mode_builtin_retry_enabled !== false
      poolModeRetryStatusCodesInput.value = ''
      const configuredRaceRules = credentials.upstream_concurrency_race_http_rules
      if (Array.isArray(configuredRaceRules)) {
        const seenRaceMatchers = new Set<string>()
        upstreamConcurrencyRaceRules.value = configuredRaceRules
          .map((rule): PoolModeRaceRetryRule | null => {
            if (!rule || typeof rule !== 'object') return null
            const item = rule as Record<string, unknown>
            const matcher = String(item.matcher ?? '').trim().toLowerCase()
            const maxRetries = Number(item.max_retries)
            if ((!/^\d{3}$/.test(matcher) && matcher !== '5xx') ||
              (matcher !== '5xx' && (Number(matcher) < 100 || Number(matcher) > 599)) ||
              !Number.isFinite(maxRetries) || seenRaceMatchers.has(matcher)) return null
            seenRaceMatchers.add(matcher)
            return { matcher, max_retries: Math.max(0, Math.min(200, Math.trunc(maxRetries))) }
          })
          .filter((rule): rule is PoolModeRaceRetryRule => rule !== null)
      } else {
        upstreamConcurrencyRaceRules.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_RULES.map(rule => ({ ...rule }))
      }
      upstreamConcurrencyRaceTransportEnabled.value = credentials.upstream_concurrency_race_transport_enabled === undefined
        ? true
        : credentials.upstream_concurrency_race_transport_enabled !== false
      upstreamConcurrencyRaceTransportRetryCount.value = Number.isFinite(Number(credentials.upstream_concurrency_race_transport_retry_count))
        ? Math.max(0, Math.min(200, Math.trunc(Number(credentials.upstream_concurrency_race_transport_retry_count))))
        : upstreamConcurrencyRaceTransportEnabled.value ? 1 : 0
    } else {
      poolModeRetryStatusCodes.value = [...DEFAULT_POOL_MODE_RETRY_STATUS_CODES]
      poolModeBuiltinRetryEnabled.value = true
      poolModeRetryStatusCodesInput.value = formatPoolModeRetryStatusCodes(credentials.pool_mode_retry_status_codes)
    }

    // Load custom error codes
    customErrorCodesEnabled.value = credentials.custom_error_codes_enabled === true
    const existingErrorCodes = credentials.custom_error_codes as number[] | undefined
    if (existingErrorCodes && Array.isArray(existingErrorCodes)) {
      selectedErrorCodes.value = [...existingErrorCodes]
    } else {
      selectedErrorCodes.value = []
    }
  } else if (newAccount.type === 'bedrock' && newAccount.credentials) {
    const bedrockCreds = newAccount.credentials as Record<string, unknown>
    const authMode = (bedrockCreds.auth_mode as string) || 'sigv4'
    editBedrockRegion.value = (bedrockCreds.aws_region as string) || ''
    editBedrockForceGlobal.value = (bedrockCreds.aws_force_global as string) === 'true'

    if (authMode === 'apikey') {
      editBedrockApiKeyValue.value = ''
    } else {
      editBedrockAccessKeyId.value = (bedrockCreds.aws_access_key_id as string) || ''
      editBedrockSecretAccessKey.value = ''
      editBedrockSessionToken.value = ''
    }

    // Load pool mode for bedrock
    poolModeEnabled.value = bedrockCreds.pool_mode === true
    poolSoftCooldownEnabled.value = bedrockCreds.pool_soft_cooldown_enabled !== false
    poolSoftCooldownErrorThreshold.value = normalizePoolSoftCooldownErrorThreshold(
      Number(bedrockCreds.pool_soft_cooldown_error_threshold ?? DEFAULT_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD)
    )
    imagePoolModeEnabled.value = false
    const retryCount = bedrockCreds.pool_mode_retry_count
    poolModeRetryCount.value = (typeof retryCount === 'number' && retryCount >= 0) ? retryCount : DEFAULT_POOL_MODE_RETRY_COUNT
    poolModeRetryStatusCodes.value = [...DEFAULT_POOL_MODE_RETRY_STATUS_CODES]
    poolModeRetryStatusCodesInput.value = formatPoolModeRetryStatusCodes(bedrockCreds.pool_mode_retry_status_codes)
    poolModeBuiltinRetryEnabled.value = true

    // Load quota limits for bedrock
    const bedrockExtra = (newAccount.extra as Record<string, unknown>) || {}
    editQuotaLimit.value = typeof bedrockExtra.quota_limit === 'number' ? bedrockExtra.quota_limit : null
    editQuotaDailyLimit.value = typeof bedrockExtra.quota_daily_limit === 'number' ? bedrockExtra.quota_daily_limit : null
    editQuotaWeeklyLimit.value = typeof bedrockExtra.quota_weekly_limit === 'number' ? bedrockExtra.quota_weekly_limit : null
    // Load quota notify for bedrock
    loadQuotaNotifyFromExtra(bedrockExtra)

    // Load model mappings for bedrock
    loadModelRestrictionFromMapping(bedrockCreds.model_mapping as Record<string, unknown> | undefined)
  } else if (newAccount.type === 'upstream' && newAccount.credentials) {
    const credentials = newAccount.credentials as Record<string, unknown>
    editBaseUrl.value = (credentials.base_url as string) || ''
  } else if ((newAccount.platform === 'gemini' || newAccount.platform === 'anthropic') && newAccount.type === 'service_account' && newAccount.credentials) {
    const credentials = newAccount.credentials as Record<string, unknown>
    editVertexAuthMode.value = credentials.auth_mode === 'apikey' ? 'apikey' : 'service_account'
    editVertexApiKey.value = ''
    editVertexServiceAccountJson.value = ''
    editVertexProjectId.value = (credentials.project_id as string) || ''
    editVertexClientEmail.value = (credentials.client_email as string) || ''
    editVertexLocation.value = (credentials.location as string) || (credentials.vertex_location as string) || 'us-central1'

    // Load model mappings for service_account
    loadModelRestrictionFromMapping(credentials.model_mapping as Record<string, unknown> | undefined)
  } else {
    const platformDefaultUrl =
      newAccount.platform === 'openai'
        ? 'https://api.openai.com'
        : newAccount.platform === 'gemini'
          ? 'https://generativelanguage.googleapis.com'
          : newAccount.platform === 'grok'
            ? 'https://api.x.ai/v1'
            : newAccount.platform === 'kimi'
              ? 'https://api.moonshot.cn/v1'
              : newAccount.platform === 'zhipu'
                ? 'https://open.bigmodel.cn/api/paas/v4'
                : newAccount.platform === 'deepseek'
                  ? 'https://api.deepseek.com/v1'
                : newAccount.platform === 'typesafe'
                  ? 'https://api.typesafe.ai'
            : 'https://api.anthropic.com'
    editBaseUrl.value = platformDefaultUrl

    // Load model mappings for OpenAI OAuth accounts and platform-specific cache controls.
    if ((newAccount.platform === 'openai' || newAccount.platform === 'anthropic') && newAccount.credentials) {
      const oauthCredentials = newAccount.credentials as Record<string, unknown>
      if (newAccount.platform === 'openai') {
        loadModelRestrictionFromMapping(oauthCredentials.model_mapping as Record<string, unknown> | undefined)
      }
      loadCacheBoostAndIsolationFromCredentials(oauthCredentials)
    } else if (newAccount.platform === 'grok' && newAccount.type === 'oauth' && newAccount.credentials) {
      const grokCredentials = newAccount.credentials as Record<string, unknown>
      if (isCustomGrokBaseUrl(grokCredentials.base_url)) {
        grokOAuthCustomBaseUrlEnabled.value = true
        grokOAuthBaseUrl.value = String(grokCredentials.base_url).trim()
      }
    } else {
      modelRestrictionMode.value = 'whitelist'
      modelMappings.value = []
      allowedModels.value = []
      promptCacheBoostEnabled.value = false
      clearOpenAIPromptCacheAdvancedOptions()
      promptCacheBoostAggressiveEnabled.value = false
      promptCacheBoostUpstreamHitPriorityEnabled.value = false
      upstreamStrongIsolationEnabled.value = false
    }
    poolModeEnabled.value = false
    poolSoftCooldownEnabled.value = true
    poolSoftCooldownErrorThreshold.value = DEFAULT_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD
    imagePoolModeEnabled.value = false
    upstreamConcurrencyRaceEnabled.value = false
    upstreamConcurrencyRaceRetryDelayMs.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS
    upstreamConcurrencyRaceMaxElapsedMs.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS
    poolModeRetryCount.value = DEFAULT_POOL_MODE_RETRY_COUNT
    poolModeRetryStatusCodes.value = [...DEFAULT_POOL_MODE_RETRY_STATUS_CODES]
    poolModeRetryStatusCodesInput.value = ''
    poolModeBuiltinRetryEnabled.value = true
    upstreamConcurrencyRaceRules.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_RULES.map(rule => ({ ...rule }))
    upstreamConcurrencyRaceTransportEnabled.value = true
    upstreamConcurrencyRaceTransportRetryCount.value = 1
    customErrorCodesEnabled.value = false
    selectedErrorCodes.value = []
    upstreamConcurrencyRaceRetryCount.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT
  }
  editApiKey.value = ''
}

async function loadTLSProfiles() {
  try {
    const profiles = await adminAPI.tlsFingerprintProfiles.list()
    tlsFingerprintProfiles.value = profiles.map(p => ({ id: p.id, name: p.name }))
  } catch {
    tlsFingerprintProfiles.value = []
  }
}

watch(
  [() => props.show, () => props.account],
  ([show, newAccount], [wasShow, previousAccount]) => {
    if (!show || !newAccount) {
      return
    }
    if (!wasShow || newAccount !== previousAccount) {
      syncFormFromAccount(newAccount)
      loadTLSProfiles()
    }
  },
  { immediate: true }
)

watch([poolModeEnabled, () => props.account?.platform], ([enabled, platform]) => {
  if (!enabled) {
    poolSoftCooldownEnabled.value = true
    poolSoftCooldownErrorThreshold.value = DEFAULT_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD
  }
  if (!enabled || platform !== 'openai') {
    imagePoolModeEnabled.value = false
  }
  if (!showPromptCacheBoostToggle.value) {
    promptCacheBoostEnabled.value = false
    clearOpenAIPromptCacheAdvancedOptions()
    promptCacheBoostAggressiveEnabled.value = false
    promptCacheBoostUpstreamHitPriorityEnabled.value = false
  }
  if (!showUpstreamStrongIsolationToggle.value) {
    upstreamStrongIsolationEnabled.value = false
  }
  if (!enabled || platform !== 'openai') {
    upstreamConcurrencyRaceEnabled.value = false
  }
})

watch(imagePoolModeEnabled, (enabled) => {
  if (enabled) {
    promptCacheCreationOptimizationEnabled.value = false
    promptCacheCreationOptimizationMode.value = 'reduce'
    downstreamCacheMarkupEnabled.value = false
    downstreamCacheMarkupThresholdTokens.value = 100000
    downstreamCacheMarkupPercent.value = 0
    promptCacheBoostEnabled.value = false
    clearOpenAIPromptCacheAdvancedOptions()
    promptCacheBoostAggressiveEnabled.value = false
    promptCacheBoostUpstreamHitPriorityEnabled.value = false
    upstreamStrongIsolationEnabled.value = false
    upstreamConcurrencyRaceEnabled.value = false
    openaiAPIKeyPreambleFlushEnabled.value = false
    openaiAPIKeySSECommentPreflushEnabled.value = false
    openaiAPIKeySafeTokenPlaceholderEnabled.value = false
    openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value = false
    resetOpenAIFirstTokenTimeoutPlaceholderMs('apikey')
    resetOpenAIFirstTokenTimeoutPlaceholderGuard('apikey')
  }
})

watch(showPromptCacheCreationOptimizationToggle, (visible) => {
  if (!visible) {
    promptCacheCreationOptimizationEnabled.value = false
    promptCacheCreationOptimizationMode.value = 'reduce'
    downstreamCacheMarkupEnabled.value = false
    downstreamCacheMarkupThresholdTokens.value = 100000
    downstreamCacheMarkupPercent.value = 0
  }
})

watch(
  upstreamConcurrencyRaceEnabled,
  (enabled) => {
    if (syncingAccountState.value) {
      return
    }
    if (enabled) {
      resetUpstreamConcurrencyRaceDefaults()
    }
  },
  { flush: 'sync' }
)

// Model mapping helpers
const addModelMapping = () => {
  modelMappings.value.push({ from: '', to: '' })
}

const removeModelMapping = (index: number) => {
  modelMappings.value.splice(index, 1)
}

const addHeaderOverrideRow = () => {
  headerOverrideRows.value.push({ name: '', value: '' })
}

const removeHeaderOverrideRow = (index: number) => {
  headerOverrideRows.value.splice(index, 1)
}

const fillHeaderOverrideTemplate = () => {
  const platform = props.account?.platform || ''
  const existing = new Set(headerOverrideRows.value.map((row) => row.name.trim().toLowerCase()).filter(Boolean))
  for (const row of getHeaderOverrideTemplate(platform)) {
    if (!existing.has(row.name)) {
      headerOverrideRows.value.push(row)
      existing.add(row.name)
    }
  }
}

const applyHeaderOverrideCredentials = (credentials: Record<string, unknown>): boolean => {
  if (!showHeaderOverrideConfig.value) {
    return true
  }
  if (headerOverrideEnabled.value) {
    const validationError = validateHeaderOverrideRows(headerOverrideRows.value)
    if (validationError) {
      appStore.showError(t(`admin.accounts.headerOverride.${validationError}`))
      return false
    }
  }
  applyHeaderOverride(credentials, headerOverrideEnabled.value, headerOverrideRows.value, 'edit')
  return true
}

const applyGrokOAuthUpstreamConfig = (credentials: Record<string, unknown>): boolean => {
  if (!grokOAuthCustomBaseUrlEnabled.value) {
    delete credentials.base_url
  } else {
    const baseURL = grokOAuthBaseUrl.value.trim()
    if (!isValidHTTPBaseURL(baseURL)) {
      appStore.showError(t(baseURL ? 'admin.accounts.grokCustomBaseUrl.invalid' : 'admin.accounts.grokCustomBaseUrl.required'))
      return false
    }
    applyGrokOAuthBaseURL(credentials, true, baseURL, 'edit')
  }
  if (!applyHeaderOverrideCredentials(credentials)) return false
  return true
}

const addPresetMapping = (from: string, to: string) => {
  const exists = modelMappings.value.some((m) => m.from === from)
  if (exists) {
    appStore.showInfo(t('admin.accounts.mappingExists', { model: from }))
    return
  }
  modelMappings.value.push({ from, to })
}

const addAntigravityModelMapping = () => {
  antigravityModelMappings.value.push({ from: '', to: '' })
}

const addOpenAICompactModelMapping = () => {
  openAICompactModelMappings.value.push({ from: '', to: '' })
}

const removeOpenAICompactModelMapping = (index: number) => {
  openAICompactModelMappings.value.splice(index, 1)
}

const removeAntigravityModelMapping = (index: number) => {
  antigravityModelMappings.value.splice(index, 1)
}

const addAntigravityPresetMapping = (from: string, to: string) => {
  const exists = antigravityModelMappings.value.some((m) => m.from === from)
  if (exists) {
    appStore.showInfo(t('admin.accounts.mappingExists', { model: from }))
    return
  }
  antigravityModelMappings.value.push({ from, to })
}

let antigravitySyncGeneration = 0
let antigravitySyncController: AbortController | undefined
const pendingAntigravityModels = ref<string[]>([])
const pendingAntigravityMetadata = ref<Record<string, UpstreamModelMetadata>>({})
const editConnectionChanged = computed(() => {
  const account = props.account
  if (!account) return false
  if ((form.proxy_id ?? null) !== (account.proxy_id ?? null)) return true
  if (account.type !== 'apikey') return false
  const saved = account.credentials ?? {}
  const platform = account.platform
  if (editApiKey.value.trim()) return true
  const additional = getAdditionalProvider(platform)
  if (additional) {
    if (JSON.stringify(providerConnection(platform, saved)) !== JSON.stringify(additionalConnection.value)) return true
  } else {
    const savedBaseURL = String(saved.base_url || defaultBaseUrl.value).trim()
    if (editBaseUrl.value.trim() !== savedBaseURL) return true
  }
  if (isCNProvider.value) {
    if (cnApiMode.value !== readCNApiMode(account)) return true
    if (platform === 'opencode_go' &&
      openCodeMode.value !== ((saved.account_mode ?? account.extra?.account_mode) === 'zen' ? 'zen' : 'go')) return true
    if (cnBillingPlanSupported.value &&
      (cnBillingMode.value === 'coding_plan') !== (account.extra?.cn_billing_mode === 'coding_plan')) return true
    if (cnApiMode.value === 'adaptive') {
      const savedEndpoints = (account.extra?.cn_api_base_urls ?? saved.api_base_urls) as Record<string, unknown> | undefined
      if (cnAdaptiveProtocolOptions.value.some(option => {
        const configured = savedEndpoints?.[option.value]
        const legacyBase = option.value === 'chat_completions' && typeof saved.base_url === 'string' ? saved.base_url.trim() : ''
        const savedURL = (typeof configured === 'string' && configured.trim()) || legacyBase || option.url
        return (adaptiveBaseUrls.value[option.value]?.trim() || option.url) !== savedURL
      })) return true
    }
  }
  if (platform === 'anthropic' &&
      (account.extra?.anthropic_apikey_auth_scheme === 'authorization_bearer') !== (anthropicAPIKeyAuthScheme.value === 'authorization_bearer')) return true
  if (account.parent_account_id == null && isHeaderOverrideCapable(platform, account.type)) {
    const enabled = saved.header_override_enabled === true
    if (headerOverrideEnabled.value !== enabled) return true
    if (enabled && JSON.stringify(splitHeaderOverridesObject(saved.header_overrides)) !== JSON.stringify(
      [...headerOverrideRows.value].sort((a, b) => a.name.localeCompare(b.name))
    )) return true
  }
  return false
})

const editSyncPreviewCredentials = computed(() => {
  const account = props.account
  const apiKey = editApiKey.value.trim()
  if (!account || account.type !== 'apikey' || !apiKey) return undefined
  const connection: { base_url?: string; account_mode?: string; api_protocol?: string; api_base_urls?: Record<string, string> } = {
    base_url: editBaseUrl.value.trim() || defaultBaseUrl.value
  }
  if (getAdditionalProvider(account.platform)) {
    applyProviderConnection(connection, account.platform, additionalConnection.value)
  } else if (isCNProvider.value) {
    connection.account_mode = account.platform === 'opencode_go' ? openCodeMode.value : cnBillingMode.value === 'coding_plan' ? 'coding' : 'payg'
    connection.api_protocol = cnApiMode.value
    if (cnApiMode.value === 'adaptive') {
      connection.api_base_urls = Object.fromEntries(cnAdaptiveProtocolOptions.value.map(option => [option.value, adaptiveBaseUrls.value[option.value]?.trim() || option.url]))
      connection.base_url = connection.api_base_urls.chat_completions || connection.base_url
    }
  }
  const credentials = {
    ...connection, platform: account.platform, type: account.type, api_key: apiKey,
    proxy_id: form.proxy_id ?? undefined,
    anthropic_apikey_auth_scheme: account.platform === 'anthropic' ? anthropicAPIKeyAuthScheme.value : undefined
  }
  if (isHeaderOverrideCapable(account.platform, account.type)) {
    applyHeaderOverride(credentials, headerOverrideEnabled.value, headerOverrideRows.value, 'create')
  }
  return credentials
})

const editSyncPreviewError = computed(() => {
  if (!editSyncPreviewCredentials.value || !headerOverrideEnabled.value) return undefined
  const error = validateHeaderOverrideRows(headerOverrideRows.value)
  return error ? t(`admin.accounts.headerOverride.${error}`) : undefined
})
const editSyncDisabledReason = computed(() => editConnectionChanged.value && !editSyncPreviewCredentials.value
  ? t('admin.accounts.syncSaveConnectionFirst') : undefined)

const invalidateAntigravitySync = () => {
  antigravitySyncGeneration += 1
  antigravitySyncController?.abort()
  antigravitySyncController = undefined
  isSyncingAntigravityUpstream.value = false
  pendingAntigravityModels.value = []
  pendingAntigravityMetadata.value = {}
}
watch([() => props.show, () => props.account?.id, () => props.account?.platform, () => props.account?.type, editBaseUrl, editApiKey, () => form.proxy_id, editSyncDisabledReason, antigravityModelRestrictionMode], invalidateAntigravitySync, { flush: 'sync' })
watch([() => props.account?.credentials, editSyncPreviewCredentials, editSyncPreviewError], invalidateAntigravitySync, { deep: true, flush: 'sync' })
onBeforeUnmount(invalidateAntigravitySync)

const applyAntigravityModels = (models = pendingAntigravityModels.value) => {
  antigravityModelMetadata.value = pendingAntigravityMetadata.value
  pendingAntigravityMetadata.value = {}
  let addedCount = 0
  const seen = new Set(antigravityModelMappings.value.map(mapping => mapping.from))
  for (const model of models) {
    if (seen.has(model)) continue
    seen.add(model)
    antigravityModelMappings.value.push({ from: model, to: model })
    addedCount += 1
  }
  pendingAntigravityModels.value = []
  if (addedCount > 0) {
    appStore.showSuccess(t('admin.accounts.syncUpstreamModelsSuccess', { count: addedCount, total: models.length }))
  } else {
    appStore.showInfo(t('admin.accounts.syncUpstreamModelsNoChanges', { count: models.length }))
  }
}

const syncAntigravityUpstreamModels = async () => {
  if (!props.show || !props.account?.id || isSyncingAntigravityUpstream.value) return
  if (editSyncDisabledReason.value) {
    appStore.showInfo(editSyncDisabledReason.value)
    return
  }
  if (editSyncPreviewError.value) {
    appStore.showError(editSyncPreviewError.value)
    return
  }
  const syncingAccount = props.account
  const generation = ++antigravitySyncGeneration
  const controller = new AbortController()
  antigravitySyncController = controller
  const draft = antigravityModelMappings.value.map(mapping => ({ ...mapping }))
  isSyncingAntigravityUpstream.value = true
  pendingAntigravityModels.value = []
  pendingAntigravityMetadata.value = {}
  try {
    const result = editSyncPreviewCredentials.value
      ? await adminAPI.accounts.syncUpstreamModelsPreview(editSyncPreviewCredentials.value, { signal: controller.signal })
      : await adminAPI.accounts.syncUpstreamModels(syncingAccount.id, { signal: controller.signal })
    if (generation !== antigravitySyncGeneration || controller.signal.aborted || !props.show || props.account !== syncingAccount) return
    const models = [...new Set(result.models.map(model => model.trim()).filter(Boolean))]
    if (!models.length) {
      appStore.showInfo(t('admin.accounts.syncUpstreamModelsEmpty'))
    } else if (draft.length !== antigravityModelMappings.value.length || draft.some((mapping, index) => mapping.from !== antigravityModelMappings.value[index]?.from || mapping.to !== antigravityModelMappings.value[index]?.to)) {
      pendingAntigravityModels.value = models
      pendingAntigravityMetadata.value = result.metadata ?? {}
    } else {
      pendingAntigravityMetadata.value = result.metadata ?? {}
      applyAntigravityModels(models)
    }
  } catch (error) {
    if (generation !== antigravitySyncGeneration || controller.signal.aborted || isApiRequestCancelled(error)) return
    const message = extractSafeApiErrorMessage(error, t('admin.accounts.syncUpstreamModelsFailed'))
    appStore.showError(t('admin.accounts.syncUpstreamModelsError', { message }))
  } finally {
    if (generation === antigravitySyncGeneration) {
      isSyncingAntigravityUpstream.value = false
      antigravitySyncController = undefined
    }
  }
}

// Error code toggle helper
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

// Add custom error code from input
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

// Remove error code
const removeErrorCode = (code: number) => {
  const index = selectedErrorCodes.value.indexOf(code)
  if (index !== -1) {
    selectedErrorCodes.value.splice(index, 1)
  }
}

const addTempUnschedRule = (preset?: TempUnschedRuleForm) => {
  if (preset) {
    tempUnschedRules.value.push({ ...preset, scope: preset.scope ?? 'model' })
    return
  }
  tempUnschedRules.value.push({
    scope: 'model',
    error_code: null,
    keywords: '',
    duration_minutes: 30,
    description: ''
  })
}

const removeTempUnschedRule = (index: number) => {
  tempUnschedRules.value.splice(index, 1)
}

const moveTempUnschedRule = (index: number, direction: number) => {
  const target = index + direction
  if (target < 0 || target >= tempUnschedRules.value.length) return
  const rules = tempUnschedRules.value
  const current = rules[index]
  rules[index] = rules[target]
  rules[target] = current
}

const buildTempUnschedRules = (rules: TempUnschedRuleForm[]) => {
  const out: Array<{
    scope: 'model' | 'account'
    error_code: number
    keywords: string[]
    duration_minutes: number
    description: string
  }> = []

  for (const rule of rules) {
    const errorCode = Number(rule.error_code)
    const duration = Number(rule.duration_minutes)
    const keywords = splitTempUnschedKeywords(rule.keywords)
    if (!Number.isFinite(errorCode) || errorCode < 100 || errorCode > 599) {
      continue
    }
    if (!Number.isFinite(duration) || duration <= 0) {
      continue
    }
    if (keywords.length === 0) {
      continue
    }
    out.push({
      scope: rule.scope ?? 'account',
      error_code: Math.trunc(errorCode),
      keywords,
      duration_minutes: Math.trunc(duration),
      description: rule.description.trim()
    })
  }

  return out
}

const applyTempUnschedConfig = (credentials: Record<string, unknown>) => {
  if (!tempUnschedEnabled.value) {
    delete credentials.temp_unschedulable_enabled
    delete credentials.temp_unschedulable_rules
    return true
  }

  const rules = buildTempUnschedRules(tempUnschedRules.value)
  if (rules.length === 0) {
    appStore.showError(t('admin.accounts.tempUnschedulable.rulesInvalid'))
    return false
  }

  credentials.temp_unschedulable_enabled = true
  credentials.temp_unschedulable_rules = rules
  return true
}

function loadTempUnschedRules(credentials?: Record<string, unknown>) {
  tempUnschedEnabled.value = credentials?.temp_unschedulable_enabled === true
  const rawRules = credentials?.temp_unschedulable_rules
  if (!Array.isArray(rawRules)) {
    tempUnschedRules.value = []
    return
  }

  tempUnschedRules.value = rawRules.map((rule) => {
    const entry = rule as Record<string, unknown>
    return {
      scope: entry.scope === 'model' ? 'model' : 'account',
      error_code: toPositiveNumber(entry.error_code),
      keywords: formatTempUnschedKeywords(entry.keywords),
      duration_minutes: toPositiveNumber(entry.duration_minutes),
      description: typeof entry.description === 'string' ? entry.description : ''
    }
  })
}

// Load quota control settings from account (Anthropic OAuth/SetupToken only)
function loadQuotaControlSettings(account: Account) {
  // Reset all quota control state first
  windowCostEnabled.value = false
  windowCostLimit.value = null
  windowCostStickyReserve.value = null
  sessionLimitEnabled.value = false
  maxSessions.value = null
  sessionIdleTimeout.value = null
  rpmLimitEnabled.value = false
  baseRpm.value = null
  rpmStrategy.value = 'tiered'
  rpmStickyBuffer.value = null
  userMsgQueueMode.value = ''
  tlsFingerprintEnabled.value = false
  tlsFingerprintProfileId.value = null
  sessionIdMaskingEnabled.value = false
  cacheTTLOverrideEnabled.value = false
  cacheTTLOverrideTarget.value = '5m'
  customBaseUrlEnabled.value = false
  customBaseUrl.value = ''

  // Remaining quota control settings only apply to Anthropic accounts
  if (account.platform !== 'anthropic') {
    return
  }

  // Window cost / session limit only apply to Anthropic OAuth/SetupToken accounts
  if (account.type !== 'oauth' && account.type !== 'setup-token') {
    return
  }

  // Load from extra field (via backend DTO fields)
  if (account.window_cost_limit != null && account.window_cost_limit > 0) {
    windowCostEnabled.value = true
    windowCostLimit.value = account.window_cost_limit
    windowCostStickyReserve.value = account.window_cost_sticky_reserve ?? 10
  }

  if (account.max_sessions != null && account.max_sessions > 0) {
    sessionLimitEnabled.value = true
    maxSessions.value = account.max_sessions
    sessionIdleTimeout.value = account.session_idle_timeout_minutes ?? 5
  }

  // RPM limit
  if (account.base_rpm != null && account.base_rpm > 0) {
    rpmLimitEnabled.value = true
    baseRpm.value = account.base_rpm
    rpmStrategy.value = (account.rpm_strategy as 'tiered' | 'sticky_exempt') || 'tiered'
    rpmStickyBuffer.value = account.rpm_sticky_buffer ?? null
  }

  // UMQ mode（独立于 RPM 加载，防止编辑无 RPM 账号时丢失已有配置）
  userMsgQueueMode.value = account.user_msg_queue_mode ?? ''

  // Load TLS fingerprint setting
  if (account.enable_tls_fingerprint === true) {
    tlsFingerprintEnabled.value = true
  }
  tlsFingerprintProfileId.value = account.tls_fingerprint_profile_id ?? null

  // Load session ID masking setting
  if (account.session_id_masking_enabled === true) {
    sessionIdMaskingEnabled.value = true
  }

  // Load cache TTL override setting
  if (account.cache_ttl_override_enabled === true) {
    cacheTTLOverrideEnabled.value = true
    cacheTTLOverrideTarget.value = account.cache_ttl_override_target || '5m'
  }

  // Load custom base URL setting
  if (account.custom_base_url_enabled === true) {
    customBaseUrlEnabled.value = true
    customBaseUrl.value = account.custom_base_url || ''
  }
}

function formatTempUnschedKeywords(value: unknown) {
  if (Array.isArray(value)) {
    return value
      .filter((item): item is string => typeof item === 'string')
      .map((item) => item.trim())
      .filter((item) => item.length > 0)
      .join(', ')
  }
  if (typeof value === 'string') {
    return value
  }
  return ''
}

const splitTempUnschedKeywords = (value: string) => {
  return value
    .split(/[,;]/)
    .map((item) => item.trim())
    .filter((item) => item.length > 0)
}

function toPositiveNumber(value: unknown) {
  const num = Number(value)
  if (!Number.isFinite(num) || num <= 0) {
    return null
  }
  return Math.trunc(num)
}

const needsMixedChannelCheck = () => props.account?.platform === 'antigravity' || props.account?.platform === 'anthropic'

const buildMixedChannelDetails = (resp?: CheckMixedChannelResponse) => {
  const details = resp?.details
  if (!details) {
    return null
  }
  return {
    groupName: details.group_name || 'Unknown',
    currentPlatform: details.current_platform || 'Unknown',
    otherPlatform: details.other_platform || 'Unknown'
  }
}

const clearMixedChannelDialog = () => {
  showMixedChannelWarning.value = false
  mixedChannelWarningDetails.value = null
  mixedChannelWarningRawMessage.value = ''
  mixedChannelWarningAction.value = null
}

const openMixedChannelDialog = (opts: {
  response?: CheckMixedChannelResponse
  message?: string
  onConfirm: () => Promise<void>
}) => {
  mixedChannelWarningDetails.value = buildMixedChannelDetails(opts.response)
  mixedChannelWarningRawMessage.value =
    opts.message || opts.response?.message || t('admin.accounts.failedToUpdate')
  mixedChannelWarningAction.value = opts.onConfirm
  showMixedChannelWarning.value = true
}

const withAntigravityConfirmFlag = (payload: Record<string, unknown>) => {
  if (needsMixedChannelCheck() && antigravityMixedChannelConfirmed.value) {
    return {
      ...payload,
      confirm_mixed_channel_risk: true
    }
  }
  const cloned = { ...payload }
  delete cloned.confirm_mixed_channel_risk
  return cloned
}

const ensureAntigravityMixedChannelConfirmed = async (onConfirm: () => Promise<void>): Promise<boolean> => {
  if (!needsMixedChannelCheck()) {
    return true
  }
  if (antigravityMixedChannelConfirmed.value) {
    return true
  }
  if (!props.account) {
    return false
  }

  checkingMixedChannelRisk.value = true
  try {
    const result = await adminAPI.accounts.checkMixedChannelRisk({
      platform: props.account.platform,
      group_ids: form.group_ids,
      account_id: props.account.id
    })
    if (!result.has_risk) {
      return true
    }
    openMixedChannelDialog({
      response: result,
      onConfirm: async () => {
        antigravityMixedChannelConfirmed.value = true
        await onConfirm()
      }
    })
    return false
  } catch (error: any) {
    appStore.showError(error.message || t('admin.accounts.failedToUpdate'))
    return false
  } finally {
    checkingMixedChannelRisk.value = false
  }
}

const formatDateTimeLocal = formatDateTimeLocalInput
const parseDateTimeLocal = parseDateTimeLocalInput

// Methods
const handleClose = () => {
  antigravityMixedChannelConfirmed.value = false
  clearMixedChannelDialog()
  emit('close')
}

const submitUpdateAccount = async (accountID: number, updatePayload: Record<string, unknown>) => {
  submitting.value = true
  try {
    const updatedAccount = await adminAPI.accounts.update(accountID, withAntigravityConfirmFlag(updatePayload))
    appStore.showSuccess(t('admin.accounts.accountUpdated'))
    emit('updated', updatedAccount)
    handleClose()
  } catch (error: any) {
    if (error.status === 409 && error.error === 'mixed_channel_warning' && needsMixedChannelCheck()) {
      openMixedChannelDialog({
        message: error.message,
        onConfirm: async () => {
          antigravityMixedChannelConfirmed.value = true
          await submitUpdateAccount(accountID, updatePayload)
        }
      })
      return
    }
    appStore.showError(error.message || t('admin.accounts.failedToUpdate'))
  } finally {
    submitting.value = false
  }
}

const handleSubmit = async () => {
  if (!props.account) return
  const accountID = props.account.id

  if (form.status !== 'active' && form.status !== 'inactive' && form.status !== 'error') {
    appStore.showError(t('admin.accounts.pleaseSelectStatus'))
    return
  }
  if (
    props.account.platform === 'openai' &&
    (props.account.type === 'apikey' || props.account.type === 'oauth') &&
    !imagePoolModeEnabled.value &&
    ((props.account.type === 'apikey' && openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value && openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled.value) ||
      (props.account.type === 'oauth' && openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled.value && openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled.value))
  ) {
    const stageConfig = props.account.type === 'apikey'
      ? openaiAPIKeyFirstTokenTimeoutStageConfig.value
      : openaiOAuthFirstTokenTimeoutStageConfig.value
    const stageError = validateOpenAIApiKeyFirstTokenTimeoutStageConfig(stageConfig, t)
    if (stageError) {
      appStore.showError(stageError)
      return
    }
  }
  if (showUpstreamBillingProbeConfig.value && hasChangedInvalidGuardOverrideRange()) {
    appStore.showError(t('admin.accounts.upstreamBilling.overrideRangeInvalid'))
    return
  }

  const updatePayload: Record<string, unknown> = { ...form }
  try {
    // 后端期望 proxy_id: 0 表示清除代理，而不是 null
    if (updatePayload.proxy_id === null) {
      updatePayload.proxy_id = 0
    }
    if (form.expires_at === null) {
      updatePayload.expires_at = 0
    }
    // load_factor: 空值/NaN/0/负数 时发送 0（后端约定 <= 0 = 清除）
    const lf = form.load_factor
    if (lf == null || Number.isNaN(lf) || lf <= 0) {
      updatePayload.load_factor = 0
    }
    updatePayload.auto_pause_on_expired = autoPauseOnExpired.value

    if (isSparkShadowAccount.value) {
      delete updatePayload.proxy_id
      const modelMapping = buildModelRestrictionMapping()
      updatePayload.credentials = modelMapping ? { model_mapping: modelMapping } : {}
      await submitUpdateAccount(accountID, updatePayload)
      return
    }

    // For apikey type, handle credentials update
    if (props.account.type === 'apikey') {
      const currentCredentials = (props.account.credentials as Record<string, unknown>) || {}
      const newBaseUrl = editBaseUrl.value.trim() || defaultBaseUrl.value
      const shouldApplyModelMapping = !isOpenAIModelRestrictionDisabled.value

      // Always update credentials for apikey type to handle model mapping changes
      const newCredentials: Record<string, unknown> = {
        ...currentCredentials,
        base_url: newBaseUrl
      }
      if (props.account.platform === 'gemini') {
        if (isOfficialGeminiBaseURL(newBaseUrl) && geminiAIStudioTierChanged.value) {
          newCredentials.tier_id = editGeminiAIStudioTier.value
        }
        if (geminiCacheEnabled.value && (!Number.isInteger(geminiCacheTTL.value) || geminiCacheTTL.value < 60 || geminiCacheTTL.value > 86400)) {
          appStore.showError(t('geminiCache.capability.invalidTTL'))
          return
        }
        newCredentials.gemini_explicit_cache_enabled = geminiCacheEnabled.value
        newCredentials.gemini_explicit_cache_max_ttl_seconds = geminiCacheTTL.value
      }
      if (getAdditionalProvider(props.account.platform)) {
        if (!validOpenCodeRules(additionalConnection.value.rules)) {
          appStore.showError(t('admin.accounts.openCode.invalidRules'))
          return
        }
        const originalConnection = providerConnection(props.account.platform, currentCredentials)
        if (JSON.stringify(originalConnection) !== JSON.stringify(additionalConnection.value)) {
          applyProviderConnection(newCredentials, props.account.platform, additionalConnection.value)
        } else if (!currentCredentials.base_url) {
          delete newCredentials.base_url
        }
      }
      if (isCNProvider.value && cnApiMode.value === 'adaptive') {
        newCredentials.base_url = (adaptiveBaseUrls.value.chat_completions || cnAdaptiveProtocolOptions.value[0]?.url || newBaseUrl).trim()
        newCredentials.api_base_urls = Object.fromEntries(cnAdaptiveProtocolOptions.value.map(option => [option.value, (adaptiveBaseUrls.value[option.value] || option.url).trim()]))
      } else if (isCNProvider.value) {
        newCredentials.base_url = newBaseUrl
        delete newCredentials.api_base_urls
      }

      if (props.account.platform === 'opencode_go') {
        if (!validOpenCodeRules(openCodeRules.value)) {
          appStore.showError(t('admin.accounts.openCode.invalidRules'))
          return
        }
        newCredentials.account_mode = openCodeMode.value
        newCredentials.protocol_rules = openCodeRules.value
      }
      if (props.account.platform === 'zhipu' && cnBillingMode.value === 'coding_plan') {
        const organization = editZhipuOrganization.value.trim()
        const project = editZhipuProject.value.trim()
        if (organization) {
          newCredentials.zhipu_organization = organization
          if (project) newCredentials.zhipu_project = project
          else delete newCredentials.zhipu_project
        } else {
          delete newCredentials.zhipu_organization
          delete newCredentials.zhipu_project
        }
      } else if (props.account.platform === 'zhipu') {
        delete newCredentials.zhipu_organization
        delete newCredentials.zhipu_project
      }

      // Handle API key
      // 后端响应已脱敏：currentCredentials 不会再包含 api_key 原文。
      // 用户填入新值则覆盖；留空时优先看 credentials_status.has_api_key；
      // 若后端尚未升级（无 credentials_status），回退读旧结构 currentCredentials.api_key。
      // 两者都无才报错。
      const hasExistingApiKey =
        props.account.credentials_status?.has_api_key ?? Boolean(currentCredentials.api_key)
      if (editApiKey.value.trim()) {
        newCredentials.api_key = editApiKey.value.trim()
      } else if (!hasExistingApiKey) {
        appStore.showError(t('admin.accounts.apiKeyIsRequired'))
        return
      }

      // Add model mapping if configured（OpenAI 开启自动透传时保留现有映射，不再编辑）
      if (shouldApplyModelMapping) {
        const modelMapping = buildModelRestrictionMapping()
        let inheritedOllamaModels = false
        if (props.account.platform === 'ollama_cloud') {
          const hadMapping = Object.keys((currentCredentials.model_mapping as Record<string, unknown> | undefined) ?? {}).length > 0
          const inheritedModels = ollamaModelsWithoutMapping(props.account)
          inheritedOllamaModels = !hadMapping && modelMappings.value.length === 0 &&
            JSON.stringify([...allowedModels.value].sort()) === JSON.stringify(inheritedModels.sort())
          if (!modelMapping && !inheritedOllamaModels) {
            updatePayload.extra = { ...props.account.extra, allowed_models: [] }
          }
        }
        if (props.account.platform === 'typesafe' && !buildModelMappingObject('mapping', [], modelMappings.value)) {
          updatePayload.extra = { ...props.account.extra, allowed_models: [...allowedModels.value] }
          delete newCredentials.model_mapping
        } else if (modelMapping && !inheritedOllamaModels) {
          newCredentials.model_mapping = modelMapping
        } else {
          delete newCredentials.model_mapping
        }
      } else if (currentCredentials.model_mapping) {
        newCredentials.model_mapping = currentCredentials.model_mapping
      }
      if (props.account.platform === 'openai') {
        applyOpenAIEndpointCapabilities(newCredentials)
        const compactModelMapping = buildModelMappingObject('mapping', [], openAICompactModelMappings.value)
        if (compactModelMapping) {
          newCredentials.compact_model_mapping = compactModelMapping
        } else {
          delete newCredentials.compact_model_mapping
        }
      }

      // Add pool mode if enabled
      if (poolModeEnabled.value) {
        if (props.account.platform === 'openai' && !imagePoolModeEnabled.value && upstreamConcurrencyRaceEnabled.value) {
          const raceRetryCount = normalizeUpstreamConcurrencyRaceRetryCount(upstreamConcurrencyRaceRetryCount.value)
          const configuredRuleTotal = upstreamConcurrencyRaceRules.value.reduce(
            (sum, rule) => sum + Math.max(0, Math.trunc(Number(rule.max_retries) || 0)),
            0
          )
          if (configuredRuleTotal > raceRetryCount) {
            appStore.showError(t('admin.accounts.upstreamConcurrencyRaceRuleBudgetExceeded'))
            return
          }
          const transportRetryCount = Math.max(
            0,
            Math.trunc(Number(upstreamConcurrencyRaceTransportRetryCount.value) || 0)
          )
          if (upstreamConcurrencyRaceTransportEnabled.value && transportRetryCount > raceRetryCount) {
            appStore.showError(t('admin.accounts.upstreamConcurrencyRaceTransportBudgetExceeded'))
            return
          }
        }
        newCredentials.pool_mode = true
        newCredentials.pool_soft_cooldown_enabled = poolSoftCooldownEnabled.value
        if (poolSoftCooldownEnabled.value) {
          newCredentials.pool_soft_cooldown_error_threshold = normalizePoolSoftCooldownErrorThreshold(poolSoftCooldownErrorThreshold.value)
        } else {
          delete newCredentials.pool_soft_cooldown_error_threshold
        }
        if (props.account.platform === 'openai' && imagePoolModeEnabled.value) {
          newCredentials.image_pool_mode = true
        } else {
          delete newCredentials.image_pool_mode
        }
        if (props.account.platform === 'openai' && !imagePoolModeEnabled.value && upstreamStrongIsolationEnabled.value) {
          newCredentials.upstream_strong_isolation_enabled = true
        } else {
          delete newCredentials.upstream_strong_isolation_enabled
        }
        applyCacheBoostAndIsolationCredentials(newCredentials)
        if (props.account.platform === 'openai') {
          if (!imagePoolModeEnabled.value && upstreamConcurrencyRaceEnabled.value) {
            newCredentials.upstream_concurrency_race_enabled = true
            newCredentials.upstream_concurrency_race_retry_delay_ms = normalizeUpstreamConcurrencyRaceRetryDelayMs(
              upstreamConcurrencyRaceRetryDelayMs.value
            )
            newCredentials.upstream_concurrency_race_max_elapsed_ms = normalizeUpstreamConcurrencyRaceMaxElapsedMs(
              upstreamConcurrencyRaceMaxElapsedMs.value
            )
            newCredentials.upstream_concurrency_race_retry_count = normalizeUpstreamConcurrencyRaceRetryCount(
              upstreamConcurrencyRaceRetryCount.value
            )
            newCredentials.upstream_concurrency_race_http_rules = upstreamConcurrencyRaceRules.value.map(rule => ({ ...rule }))
            newCredentials.upstream_concurrency_race_transport_enabled = upstreamConcurrencyRaceTransportEnabled.value
            newCredentials.upstream_concurrency_race_transport_retry_count = Math.max(0, Math.min(200, Math.trunc(upstreamConcurrencyRaceTransportRetryCount.value)))
          } else {
            delete newCredentials.upstream_concurrency_race_enabled
            delete newCredentials.upstream_concurrency_race_retry_count
            delete newCredentials.upstream_concurrency_race_retry_delay_ms
            delete newCredentials.upstream_concurrency_race_max_elapsed_ms
            delete newCredentials.upstream_concurrency_race_http_rules
            delete newCredentials.upstream_concurrency_race_transport_enabled
            delete newCredentials.upstream_concurrency_race_transport_retry_count
          }
          delete newCredentials.upstream_concurrency_race_retry_count_backup
        }
        newCredentials.pool_mode_retry_count = normalizePoolModeRetryCount(poolModeRetryCount.value)
        if (props.account.platform === 'openai') {
          newCredentials.pool_mode_retry_status_codes = [...poolModeRetryStatusCodes.value]
          newCredentials.pool_mode_builtin_retry_enabled = poolModeBuiltinRetryEnabled.value
        } else {
          const parsedRetryStatusCodes = parsePoolModeRetryStatusCodes(poolModeRetryStatusCodesInput.value)
          if (parsedRetryStatusCodes.length > 0) {
            newCredentials.pool_mode_retry_status_codes = parsedRetryStatusCodes
          } else {
            delete newCredentials.pool_mode_retry_status_codes
          }
          delete newCredentials.pool_mode_builtin_retry_enabled
        }
      } else {
        delete newCredentials.pool_mode
        delete newCredentials.pool_soft_cooldown_enabled
        delete newCredentials.pool_soft_cooldown_error_threshold
        delete newCredentials.image_pool_mode
        delete newCredentials.prompt_cache_boost_enabled
        delete newCredentials.prompt_cache_boost_level
        delete newCredentials.prompt_cache_boost_upstream_hit_priority_enabled
        delete newCredentials.prompt_cache_smart_routing_enabled
        delete newCredentials.prompt_cache_account_relay_enabled
        delete newCredentials.prompt_cache_key_optimization_enabled
        delete newCredentials.prompt_cache_long_context_enhancement_enabled
        delete newCredentials.upstream_strong_isolation_enabled
        delete newCredentials.anthropic_cache_boost_enabled
        delete newCredentials.anthropic_cache_boost_level
        delete newCredentials.anthropic_cache_boost_upstream_hit_priority_enabled
        delete newCredentials.anthropic_upstream_strong_isolation_enabled
        delete newCredentials.upstream_concurrency_race_enabled
        delete newCredentials.upstream_concurrency_race_retry_delay_ms
        delete newCredentials.upstream_concurrency_race_max_elapsed_ms
        delete newCredentials.upstream_concurrency_race_retry_count
        delete newCredentials.upstream_concurrency_race_http_rules
        delete newCredentials.upstream_concurrency_race_transport_enabled
        delete newCredentials.upstream_concurrency_race_transport_retry_count
        delete newCredentials.upstream_concurrency_race_retry_count_backup
        delete newCredentials.pool_mode_retry_count
        delete newCredentials.pool_mode_retry_status_codes
        delete newCredentials.pool_mode_builtin_retry_enabled
      }
      applyCacheBoostAndIsolationCredentials(newCredentials)
      applyPromptCacheCreationOptimizationCredentials(newCredentials)
      applyDownstreamCacheMarkupCredentials(newCredentials)
      // Add custom error codes if enabled
      if (customErrorCodesEnabled.value) {
        newCredentials.custom_error_codes_enabled = true
        newCredentials.custom_error_codes = [...selectedErrorCodes.value]
      } else {
        delete newCredentials.custom_error_codes_enabled
        delete newCredentials.custom_error_codes
      }

      // Add intercept warmup requests setting
      applyInterceptWarmup(newCredentials, interceptWarmupRequests.value, 'edit')
      if (!applyHeaderOverrideCredentials(newCredentials)) {
        return
      }
      if (!applyTempUnschedConfig(newCredentials)) {
        return
      }

      updatePayload.credentials = newCredentials
    } else if (props.account.type === 'upstream') {
      const currentCredentials = (props.account.credentials as Record<string, unknown>) || {}
      const newCredentials: Record<string, unknown> = { ...currentCredentials }

      newCredentials.base_url = editBaseUrl.value.trim()

      if (editApiKey.value.trim()) {
        newCredentials.api_key = editApiKey.value.trim()
      }

      // Add intercept warmup requests setting
      applyInterceptWarmup(newCredentials, interceptWarmupRequests.value, 'edit')

      if (!applyTempUnschedConfig(newCredentials)) {
        return
      }

      updatePayload.credentials = newCredentials
    } else if ((props.account.platform === 'gemini' || props.account.platform === 'anthropic') && props.account.type === 'service_account') {
      const currentCredentials = (props.account.credentials as Record<string, unknown>) || {}
      const newCredentials: Record<string, unknown> = { ...currentCredentials }

      const keyMode = props.account.platform === 'gemini' && editVertexAuthMode.value === 'apikey'
      newCredentials.auth_mode = keyMode ? 'apikey' : 'service_account'
      if (keyMode) {
        if (editVertexApiKey.value.trim()) newCredentials.api_key = editVertexApiKey.value.trim()
        else if (!isGeminiVertexApiKey.value) { appStore.showError(t('admin.accounts.pleaseEnterApiKey')); return }
        delete newCredentials.service_account_json
        delete newCredentials.service_account
        delete newCredentials.client_email
      } else {
        if (editVertexServiceAccountJson.value.trim()) {
          try {
            const parsed = JSON.parse(editVertexServiceAccountJson.value)
            if (!parsed.project_id || !parsed.client_email || !parsed.private_key) throw new Error('invalid')
            newCredentials.service_account_json = editVertexServiceAccountJson.value.trim()
            editVertexProjectId.value = parsed.project_id
            editVertexClientEmail.value = parsed.client_email
          } catch { appStore.showError(t('admin.accounts.vertexSaJsonRequired')); return }
        }
      if (!editVertexProjectId.value.trim()) {
        appStore.showError(t('admin.accounts.vertexSaJsonMissingProjectId'))
        return
      }
      if (!editVertexClientEmail.value.trim()) {
        appStore.showError(t('admin.accounts.vertexSaJsonMissingClientEmail'))
        return
      }
      if (!editVertexLocation.value.trim()) {
        appStore.showError(t('admin.accounts.vertexLocationRequired'))
        return
      }

      // SA JSON 已脱敏不再随 credentials 返回，存在性优先读 credentials_status。
      // 若后端尚未升级（无 credentials_status），回退读旧结构 service_account_json / service_account。
      const credentialsStatus = props.account.credentials_status
      const hasExistingServiceAccountJson = credentialsStatus
        ? Boolean(
            credentialsStatus.has_service_account_json || credentialsStatus.has_service_account
          )
        : Boolean(currentCredentials.service_account_json || currentCredentials.service_account)
      if (!hasExistingServiceAccountJson && !editVertexServiceAccountJson.value.trim()) {
        appStore.showError(t('admin.accounts.vertexSaJsonRequired'))
        return
      }
      }
      newCredentials.project_id = editVertexProjectId.value.trim()
      if (!keyMode) newCredentials.client_email = editVertexClientEmail.value.trim()
      newCredentials.location = editVertexLocation.value.trim()
      newCredentials.tier_id = 'vertex'

      // Add model mapping if configured
      const modelMapping = buildModelRestrictionMapping()
      if (modelMapping) {
        newCredentials.model_mapping = modelMapping
      } else {
        delete newCredentials.model_mapping
      }

      applyInterceptWarmup(newCredentials, interceptWarmupRequests.value, 'edit')
      if (!applyTempUnschedConfig(newCredentials)) {
        return
      }
      updatePayload.credentials = newCredentials
    } else if (props.account.type === 'bedrock') {
      const currentCredentials = (props.account.credentials as Record<string, unknown>) || {}
      const newCredentials: Record<string, unknown> = { ...currentCredentials }

      newCredentials.aws_region = editBedrockRegion.value.trim()
      if (editBedrockForceGlobal.value) {
        newCredentials.aws_force_global = 'true'
      } else {
        delete newCredentials.aws_force_global
      }

      if (isBedrockAPIKeyMode.value) {
        // API Key mode: only update api_key if user provided new value
        if (editBedrockApiKeyValue.value.trim()) {
          newCredentials.api_key = editBedrockApiKeyValue.value.trim()
        }
      } else {
        // SigV4 mode
        newCredentials.aws_access_key_id = editBedrockAccessKeyId.value.trim()
        if (editBedrockSecretAccessKey.value.trim()) {
          newCredentials.aws_secret_access_key = editBedrockSecretAccessKey.value.trim()
        }
        if (editBedrockSessionToken.value.trim()) {
          newCredentials.aws_session_token = editBedrockSessionToken.value.trim()
        }
      }

      // Pool mode
      if (poolModeEnabled.value) {
        newCredentials.pool_mode = true
        newCredentials.pool_soft_cooldown_enabled = poolSoftCooldownEnabled.value
        if (poolSoftCooldownEnabled.value) {
          newCredentials.pool_soft_cooldown_error_threshold = normalizePoolSoftCooldownErrorThreshold(poolSoftCooldownErrorThreshold.value)
        } else {
          delete newCredentials.pool_soft_cooldown_error_threshold
        }
        newCredentials.pool_mode_retry_count = normalizePoolModeRetryCount(poolModeRetryCount.value)
        const parsedRetryStatusCodes = parsePoolModeRetryStatusCodes(poolModeRetryStatusCodesInput.value)
        if (parsedRetryStatusCodes.length > 0) {
          newCredentials.pool_mode_retry_status_codes = parsedRetryStatusCodes
        } else {
          delete newCredentials.pool_mode_retry_status_codes
        }
        delete newCredentials.pool_mode_builtin_retry_enabled
      } else {
        delete newCredentials.pool_mode
        delete newCredentials.pool_soft_cooldown_enabled
        delete newCredentials.pool_soft_cooldown_error_threshold
        delete newCredentials.pool_mode_retry_count
        delete newCredentials.pool_mode_retry_status_codes
        delete newCredentials.pool_mode_builtin_retry_enabled
      }

      // Model mapping
      const modelMapping = buildModelRestrictionMapping()
      if (modelMapping) {
        newCredentials.model_mapping = modelMapping
      } else {
        delete newCredentials.model_mapping
      }

      applyInterceptWarmup(newCredentials, interceptWarmupRequests.value, 'edit')
      if (!applyTempUnschedConfig(newCredentials)) {
        return
      }
      updatePayload.credentials = newCredentials
    } else {
      // For oauth/setup-token types, only update intercept_warmup_requests if changed
      const currentCredentials = (props.account.credentials as Record<string, unknown>) || {}
      const newCredentials: Record<string, unknown> = { ...currentCredentials }

      applyInterceptWarmup(newCredentials, interceptWarmupRequests.value, 'edit')
      if (!applyTempUnschedConfig(newCredentials)) {
        return
      }
      if (props.account.platform === 'grok' && props.account.type === 'oauth' && !applyGrokOAuthUpstreamConfig(newCredentials)) {
        return
      }

      updatePayload.credentials = newCredentials
    }

    if (props.account.platform === 'grok' && props.account.type === 'oauth') {
      const currentExtra = (props.account.extra as Record<string, unknown>) || {}
      const currentSetting = currentExtra[GROK_CLIENT_TOOL_CACHE_EXTRA_KEY]
      const currentEffective = currentSetting === undefined || currentSetting === true
      if (grokClientToolCacheEnabled.value !== currentEffective) {
        updatePayload.extra = {
          ...currentExtra,
          [GROK_CLIENT_TOOL_CACHE_EXTRA_KEY]: grokClientToolCacheEnabled.value
        }
      }
    }

    // OAuth/SetupToken: persist platform-specific cache boost and isolation settings.
    if (
      (props.account.platform === 'openai' && (props.account.type === 'oauth' || props.account.type === 'setup-token')) ||
      (props.account.platform === 'anthropic' && (props.account.type === 'oauth' || props.account.type === 'setup-token'))
    ) {
      const currentCredentials = (updatePayload.credentials as Record<string, unknown>) ||
        ((props.account.credentials as Record<string, unknown>) || {})
      const newCredentials: Record<string, unknown> = { ...currentCredentials }

      if (props.account.platform === 'openai' && (props.account.type === 'oauth' || props.account.type === 'setup-token')) {
        if (editPlanType.value) newCredentials.plan_type = editPlanType.value
        else delete newCredentials.plan_type
        const shouldApplyModelMapping = !isOpenAIModelRestrictionDisabled.value
        if (shouldApplyModelMapping) {
          const modelMapping = buildModelRestrictionMapping()
          if (modelMapping) {
            newCredentials.model_mapping = modelMapping
          } else {
            delete newCredentials.model_mapping
          }
        } else if (currentCredentials.model_mapping) {
          // 透传模式保留现有映射
          newCredentials.model_mapping = currentCredentials.model_mapping
        }
        const compactModelMapping = buildModelMappingObject('mapping', [], openAICompactModelMappings.value)
        if (compactModelMapping) {
          newCredentials.compact_model_mapping = compactModelMapping
        } else {
          delete newCredentials.compact_model_mapping
        }
      }
      applyCacheBoostAndIsolationCredentials(newCredentials)
      applyPromptCacheCreationOptimizationCredentials(newCredentials)
      applyDownstreamCacheMarkupCredentials(newCredentials)

      updatePayload.credentials = newCredentials
    }

    // Antigravity: persist model mapping to credentials (applies to all antigravity types)
    // Antigravity 只支持映射模式
    if (props.account.platform === 'antigravity') {
      const currentCredentials = (updatePayload.credentials as Record<string, unknown>) ||
        ((props.account.credentials as Record<string, unknown>) || {})
      const newCredentials: Record<string, unknown> = { ...currentCredentials }

      if (props.account.type === 'oauth') {
        if (antigravityProjectId.value) newCredentials.project_id = antigravityProjectId.value
        else delete newCredentials.project_id
      }

      // 移除旧字段
      delete newCredentials.model_whitelist
      delete newCredentials.model_mapping

      // 只使用映射模式
      const antigravityModelMapping = buildModelMappingObject(
        'mapping',
        [],
        antigravityModelMappings.value
      )
      if (antigravityModelMapping) {
        newCredentials.model_mapping = antigravityModelMapping
      }

      updatePayload.credentials = newCredentials
    }

    // For antigravity accounts, handle mixed_scheduling and allow_overages in extra
    if (props.account.platform === 'antigravity') {
      const currentExtra = (props.account.extra as Record<string, unknown>) || {}
      const newExtra: Record<string, unknown> = { ...currentExtra }
      if (mixedScheduling.value) {
        newExtra.mixed_scheduling = true
      } else {
        delete newExtra.mixed_scheduling
      }
      if (allowOverages.value) {
        newExtra.allow_overages = true
      } else {
        delete newExtra.allow_overages
      }
      updatePayload.extra = newExtra
    }

    // For Anthropic OAuth/SetupToken accounts, handle quota control settings in extra
    if (props.account.platform === 'anthropic' && (props.account.type === 'oauth' || props.account.type === 'setup-token')) {
      const currentExtra = (updatePayload.extra as Record<string, unknown>) || (props.account.extra as Record<string, unknown>) || {}
      const newExtra: Record<string, unknown> = { ...currentExtra }

      // Window cost limit settings
      if (windowCostEnabled.value && windowCostLimit.value != null && windowCostLimit.value > 0) {
        newExtra.window_cost_limit = windowCostLimit.value
        newExtra.window_cost_sticky_reserve = windowCostStickyReserve.value ?? 10
      } else {
        delete newExtra.window_cost_limit
        delete newExtra.window_cost_sticky_reserve
      }

      // Session limit settings
      if (sessionLimitEnabled.value && maxSessions.value != null && maxSessions.value > 0) {
        newExtra.max_sessions = maxSessions.value
        newExtra.session_idle_timeout_minutes = sessionIdleTimeout.value ?? 5
      } else {
        delete newExtra.max_sessions
        delete newExtra.session_idle_timeout_minutes
      }

      // RPM limit settings
      if (rpmLimitEnabled.value) {
        const DEFAULT_BASE_RPM = 15
        newExtra.base_rpm = (baseRpm.value != null && baseRpm.value > 0)
          ? baseRpm.value
          : DEFAULT_BASE_RPM
        newExtra.rpm_strategy = rpmStrategy.value
        if (rpmStickyBuffer.value != null && rpmStickyBuffer.value > 0) {
          newExtra.rpm_sticky_buffer = rpmStickyBuffer.value
        } else {
          delete newExtra.rpm_sticky_buffer
        }
      } else {
        delete newExtra.base_rpm
        delete newExtra.rpm_strategy
        delete newExtra.rpm_sticky_buffer
      }

      // UMQ mode（独立于 RPM 保存）
      if (userMsgQueueMode.value) {
        newExtra.user_msg_queue_mode = userMsgQueueMode.value
      } else {
        delete newExtra.user_msg_queue_mode
      }
      delete newExtra.user_msg_queue_enabled  // 清理旧字段

      // TLS fingerprint setting
      if (tlsFingerprintEnabled.value) {
        newExtra.enable_tls_fingerprint = true
        if (tlsFingerprintProfileId.value) {
          newExtra.tls_fingerprint_profile_id = tlsFingerprintProfileId.value
        } else {
          delete newExtra.tls_fingerprint_profile_id
        }
      } else {
        delete newExtra.enable_tls_fingerprint
        delete newExtra.tls_fingerprint_profile_id
      }

      // Session ID masking setting
      if (sessionIdMaskingEnabled.value) {
        newExtra.session_id_masking_enabled = true
      } else {
        delete newExtra.session_id_masking_enabled
      }

      // Cache TTL override setting
      if (cacheTTLOverrideEnabled.value) {
        newExtra.cache_ttl_override_enabled = true
        newExtra.cache_ttl_override_target = cacheTTLOverrideTarget.value
      } else {
        delete newExtra.cache_ttl_override_enabled
        delete newExtra.cache_ttl_override_target
      }

      // Custom base URL relay setting
      if (customBaseUrlEnabled.value && customBaseUrl.value.trim()) {
        newExtra.custom_base_url_enabled = true
        newExtra.custom_base_url = customBaseUrl.value.trim()
      } else {
        delete newExtra.custom_base_url_enabled
        delete newExtra.custom_base_url
      }

      updatePayload.extra = newExtra
    }

    // For Anthropic API Key accounts, handle passthrough mode + web search emulation in extra
    if (props.account.platform === 'anthropic' && props.account.type === 'apikey') {
      const currentExtra = (updatePayload.extra as Record<string, unknown>) || (props.account.extra as Record<string, unknown>) || {}
      const newExtra: Record<string, unknown> = { ...currentExtra }
      if (anthropicPassthroughEnabled.value) {
        newExtra.anthropic_passthrough = true
      } else {
        delete newExtra.anthropic_passthrough
      }
      if (anthropicKiroEnabled.value) {
        newExtra.anthropic_kiro = true
      } else {
        newExtra.anthropic_kiro = false
      }
      if (anthropicAPIKeyAuthScheme.value === 'authorization_bearer') {
        newExtra.anthropic_apikey_auth_scheme = 'authorization_bearer'
      } else {
        delete newExtra.anthropic_apikey_auth_scheme
      }
      updatePayload.extra = newExtra
    }

    if ((props.account.platform === 'anthropic' || props.account.platform === 'openai') && props.account.type === 'apikey') {
      const newExtra: Record<string, unknown> = { ...((updatePayload.extra || props.account.extra || {}) as Record<string, unknown>) }
      if (webSearchEmulationMode.value === 'default') {
        delete newExtra.web_search_emulation
      } else {
        newExtra.web_search_emulation = webSearchEmulationMode.value
      }
      updatePayload.extra = newExtra
    }

    // Preserve CN provider plan/protocol choices without changing the account
    // type or the established gateway dispatch path.
    if (isCNProvider.value && props.account.type === 'apikey') {
      const currentExtra = (updatePayload.extra as Record<string, unknown>) || (props.account.extra as Record<string, unknown>) || {}
      const newExtra: Record<string, unknown> = { ...currentExtra }
      if (props.account.platform === 'opencode_go') {
        const storedMode = (props.account.credentials?.account_mode ?? props.account.extra?.account_mode) === 'zen' ? 'zen' : 'go'
        if (openCodeMode.value !== storedMode) {
          newExtra.cn_billing_mode = openCodeMode.value === 'go' ? 'coding_plan' : 'payg'
        }
      } else {
        newExtra.cn_billing_mode = cnBillingPlanSupported.value && cnBillingMode.value === 'coding_plan' ? 'coding_plan' : 'payg'
      }
      newExtra.cn_api_mode = cnApiProtocolOptions.value.some(option => option.value === cnApiMode.value)
        ? cnApiMode.value
        : 'chat_completions'
      if (cnApiMode.value === 'adaptive') {
        newExtra.cn_api_base_urls = Object.fromEntries(cnAdaptiveProtocolOptions.value.map(option => [option.value, (adaptiveBaseUrls.value[option.value] || option.url).trim()]))
        newExtra.cn_api_base_url_overrides = Object.fromEntries(cnAdaptiveProtocolOptions.value.map(option => [option.value, adaptiveBaseUrlOverrides.value[option.value] === true]))
      } else {
        delete newExtra.cn_api_base_urls
      }
      updatePayload.extra = newExtra
    }

    // For OpenAI OAuth/SetupToken/API Key accounts, handle passthrough mode in extra
    if (props.account.platform === 'openai' && (props.account.type === 'oauth' || props.account.type === 'setup-token' || props.account.type === 'apikey')) {
      const currentExtra = (updatePayload.extra as Record<string, unknown>) || (props.account.extra as Record<string, unknown>) || {}
      const newExtra: Record<string, unknown> = { ...currentExtra }
      const hadCodexCLIOnlyEnabled = currentExtra.codex_cli_only === true
      if (props.account.type === 'oauth' || props.account.type === 'setup-token') {
        const firstTokenStage = openaiOAuthFirstTokenTimeoutStageConfig.value.stages[0]
        newExtra.openai_oauth_responses_websockets_v2_mode = openaiOAuthResponsesWebSocketV2Mode.value
        newExtra.openai_oauth_responses_websockets_v2_enabled = isOpenAIWSModeEnabled(openaiOAuthResponsesWebSocketV2Mode.value)
        if (openaiOAuthChatGPTPreambleFlushEnabled.value) {
          newExtra.openai_oauth_chatgpt_preamble_flush_enabled = true
        } else {
          delete newExtra.openai_oauth_chatgpt_preamble_flush_enabled
        }
        if (openaiOAuthChatGPTSSECommentPreflushEnabled.value) {
          newExtra.openai_oauth_chatgpt_sse_comment_preflush_enabled = true
        } else {
          delete newExtra.openai_oauth_chatgpt_sse_comment_preflush_enabled
        }
        if (openaiOAuthChatGPTSafeTokenPlaceholderEnabled.value) {
          newExtra.openai_oauth_chatgpt_safe_token_placeholder_enabled = true
        } else {
          delete newExtra.openai_oauth_chatgpt_safe_token_placeholder_enabled
        }
        if (openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled.value) {
          newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_enabled = true
          newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_enabled =
            openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled.value
          newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_ms =
            normalizeOpenAIFirstTokenTimeoutPlaceholderMs(firstTokenStage.placeholder_ms)
          newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_stages = openaiOAuthFirstTokenTimeoutStageConfig.value.stages.map(
            (stage, index) => ({ ...stage, stage: index + 1 })
          )
          if (openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled.value) {
            newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms =
              normalizeOpenAIFirstTokenTimeoutPlaceholderGuardMaxMs(
                firstTokenStage.guard_max_ms
              )
          } else {
            delete newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms
          }
        } else {
          delete newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_enabled
          delete newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_ms
          delete newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_enabled
          delete newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms
          delete newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_stages
          delete newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_use_gateway_default
        }
        delete newExtra.openai_apikey_preamble_flush_enabled
        delete newExtra.openai_apikey_sse_comment_preflush_enabled
        delete newExtra.openai_apikey_safe_token_placeholder_enabled
        delete newExtra.openai_apikey_first_token_timeout_placeholder_enabled
        delete newExtra.openai_apikey_first_token_timeout_placeholder_ms
        delete newExtra.openai_apikey_first_token_timeout_placeholder_guard_enabled
        delete newExtra.openai_apikey_first_token_timeout_placeholder_guard_max_ms
        delete newExtra.openai_apikey_first_token_timeout_placeholder_stages
        delete newExtra.openai_apikey_first_token_timeout_placeholder_use_gateway_default
      } else if (props.account.type === 'apikey') {
        const firstTokenStage = openaiAPIKeyFirstTokenTimeoutStageConfig.value.stages[0]
        if (
          !imagePoolModeEnabled.value &&
          openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value
        ) {
          newExtra.openai_apikey_first_token_timeout_placeholder_stages = openaiAPIKeyFirstTokenTimeoutStageConfig.value.stages.map(
            (stage, index) => ({ ...stage, stage: index + 1 })
          )
        } else {
          delete newExtra.openai_apikey_first_token_timeout_placeholder_stages
        }
        newExtra.openai_apikey_responses_websockets_v2_mode = openaiAPIKeyResponsesWebSocketV2Mode.value
        newExtra.openai_apikey_responses_websockets_v2_enabled = isOpenAIWSModeEnabled(openaiAPIKeyResponsesWebSocketV2Mode.value)
        if (!imagePoolModeEnabled.value && openaiAPIKeyPreambleFlushEnabled.value) {
          newExtra.openai_apikey_preamble_flush_enabled = true
        } else {
          delete newExtra.openai_apikey_preamble_flush_enabled
        }
        if (!imagePoolModeEnabled.value && openaiAPIKeySSECommentPreflushEnabled.value) {
          newExtra.openai_apikey_sse_comment_preflush_enabled = true
        } else {
          delete newExtra.openai_apikey_sse_comment_preflush_enabled
        }
        if (!imagePoolModeEnabled.value && openaiAPIKeySafeTokenPlaceholderEnabled.value) {
          newExtra.openai_apikey_safe_token_placeholder_enabled = true
        } else {
          delete newExtra.openai_apikey_safe_token_placeholder_enabled
        }
        if (!imagePoolModeEnabled.value && openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value) {
          newExtra.openai_apikey_first_token_timeout_placeholder_enabled = true
          newExtra.openai_apikey_first_token_timeout_placeholder_guard_enabled =
            openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled.value
          newExtra.openai_apikey_first_token_timeout_placeholder_ms =
            normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderMs(firstTokenStage.placeholder_ms)
          newExtra.openai_apikey_first_token_timeout_placeholder_stages = openaiAPIKeyFirstTokenTimeoutStageConfig.value.stages.map(
            (stage, index) => ({ ...stage, stage: index + 1 })
          )
          if (openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled.value) {
            newExtra.openai_apikey_first_token_timeout_placeholder_guard_max_ms =
              normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMs(firstTokenStage.guard_max_ms)
          } else {
            delete newExtra.openai_apikey_first_token_timeout_placeholder_guard_max_ms
          }
        } else {
          delete newExtra.openai_apikey_first_token_timeout_placeholder_enabled
          delete newExtra.openai_apikey_first_token_timeout_placeholder_ms
          delete newExtra.openai_apikey_first_token_timeout_placeholder_guard_enabled
          delete newExtra.openai_apikey_first_token_timeout_placeholder_guard_max_ms
          delete newExtra.openai_apikey_first_token_timeout_placeholder_use_gateway_default
        }
        delete newExtra.openai_oauth_chatgpt_preamble_flush_enabled
        delete newExtra.openai_oauth_chatgpt_sse_comment_preflush_enabled
        delete newExtra.openai_oauth_chatgpt_safe_token_placeholder_enabled
        delete newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_enabled
        delete newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_ms
        delete newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_enabled
        delete newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms
        delete newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_stages
        delete newExtra.openai_oauth_chatgpt_first_token_timeout_placeholder_use_gateway_default
      }
      delete newExtra.responses_websockets_v2_enabled
      delete newExtra.openai_ws_enabled
      if (openaiPassthroughEnabled.value) {
        newExtra.openai_passthrough = true
      } else {
        delete newExtra.openai_passthrough
        delete newExtra.openai_oauth_passthrough
      }
      if (!isSparkShadowAccount.value) applyOpenAIImageSizeTiersToExtra(newExtra, openAIImageSizeTiers.value)
      if (!isSparkShadowAccount.value && !isImagePoolModeAccount(props.account)) {
        if (openaiPassthroughEnabled.value && openaiPassthroughModelFilterEnabled.value) newExtra.openai_passthrough_model_filter = true
        else delete newExtra.openai_passthrough_model_filter
      }
      if (!isSparkShadowAccount.value && props.account.type === 'oauth') {
        if (openaiFlattenNamespacesEnabled.value) newExtra.openai_responses_flatten_namespaces = true
        else delete newExtra.openai_responses_flatten_namespaces
      }
      if (props.account.type === 'apikey') {
        if (openAIImagesURLToBase64Enabled.value) newExtra.images_url_to_b64_json = true
        else delete newExtra.images_url_to_b64_json
      }
      if (isSparkShadowAccount.value) {
        delete newExtra.openai_long_context_billing_enabled
      } else {
        newExtra.openai_long_context_billing_enabled = openAILongContextBillingEnabled.value
      }
      if (props.account.type === 'apikey' && !isSparkShadowAccount.value) {
        newExtra[OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_EXTRA_KEY] =
          isCustomOpenAIBaseUrl(editBaseUrl.value) && openAIRelayServiceTier.value
      } else {
        delete newExtra[OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_EXTRA_KEY]
      }
      if ((props.account.type === 'oauth' || props.account.type === 'apikey') && openaiPassthroughEnabled.value && openAIResponsesPassthroughCompatEnabled.value) {
        newExtra.openai_responses_passthrough_compat = true
      } else {
        delete newExtra.openai_responses_passthrough_compat
      }
      if ((props.account.type === 'oauth' || props.account.type === 'apikey') && openaiPassthroughEnabled.value && openAIResponsesArgumentsObjectCompatEnabled.value) {
        newExtra.openai_responses_arguments_object_compat = true
      } else {
        delete newExtra.openai_responses_arguments_object_compat
      }
      if (openAICompactMode.value === 'auto') {
        delete newExtra.openai_compact_mode
      } else {
        newExtra.openai_compact_mode = openAICompactMode.value
      }
      if (props.account.type === 'apikey') {
        const imageInputModels = Array.from(new Set(openAIImageInputModels.value.split(/\r?\n/).map(model => model.trim()).filter(Boolean)))
        if (imageInputModels.length > 64 || imageInputModels.some(model => model.length > 160)) {
          throw new Error(t('admin.accounts.openai.imageInputModelsLimit'))
        }
        if (imageInputModels.length > 0 || 'image_input_models' in newExtra) {
          newExtra.image_input_models = imageInputModels
        }
        if (!openAITextGenerationCapabilityEnabled.value || openAIResponsesMode.value === 'auto') {
          delete newExtra.openai_responses_mode
        } else {
          newExtra.openai_responses_mode = openAIResponsesMode.value
        }
      }
      if (autoPause5hThreshold.value != null && autoPause5hThreshold.value > 0) {
        newExtra.auto_pause_5h_threshold = autoPause5hThreshold.value / 100
      } else {
        delete newExtra.auto_pause_5h_threshold
      }
      if (autoPause7dThreshold.value != null && autoPause7dThreshold.value > 0) {
        newExtra.auto_pause_7d_threshold = autoPause7dThreshold.value / 100
      } else {
        delete newExtra.auto_pause_7d_threshold
      }
      if (autoPause5hDisabled.value) {
        newExtra.auto_pause_5h_disabled = true
      } else {
        delete newExtra.auto_pause_5h_disabled
      }
      if (autoPause7dDisabled.value) {
        newExtra.auto_pause_7d_disabled = true
      } else {
        delete newExtra.auto_pause_7d_disabled
      }

      delete newExtra.codex_image_generation_bridge_enabled
      switch (codexImageGenerationBridgeMode.value) {
        case 'enabled':
        case 'disabled':
          newExtra.codex_image_generation_bridge = codexImageGenerationBridgeMode.value === 'enabled'
          delete newExtra.codex_image_generation_explicit_tool_policy
          break
        case 'block':
          newExtra.codex_image_generation_explicit_tool_policy = 'strip'
          delete newExtra.codex_image_generation_bridge
          break
        default:
          delete newExtra.codex_image_generation_bridge
          delete newExtra.codex_image_generation_explicit_tool_policy
      }

      delete newExtra.codex_video_read_bridge_enabled
      if (newExtra.openai && typeof newExtra.openai === 'object' && !Array.isArray(newExtra.openai)) {
        const nested = { ...(newExtra.openai as Record<string, unknown>) }
        delete nested.codex_video_read_bridge
        delete nested.codex_video_read_bridge_enabled
        if (Object.keys(nested).length) newExtra.openai = nested
        else delete newExtra.openai
      }
      if (props.account.type === 'oauth' && !isSparkShadowAccount.value) {
        if (codexVideoReadBridgeMode.value === 'inherit') delete newExtra.codex_video_read_bridge
        else newExtra.codex_video_read_bridge = codexVideoReadBridgeMode.value === 'enabled'
      } else if (props.account.type === 'apikey' && !isSparkShadowAccount.value && videoRelayEnabled.value && !videoRelayBlocked.value) {
        newExtra.codex_video_read_bridge = true
      } else {
        delete newExtra.codex_video_read_bridge
      }

      if (props.account.type === 'oauth' || props.account.type === 'setup-token') {
        if (codexFingerprintMode.value === 'off') delete newExtra.codex_fingerprint_mode
        else newExtra.codex_fingerprint_mode = codexFingerprintMode.value
        if (codexRequestCompression.value || props.account.extra?.codex_request_compression === true) {
          newExtra.codex_request_compression = codexRequestCompression.value
        }
        if (codexCLIOnlyEnabled.value) {
          newExtra.codex_cli_only = true
        } else if (hadCodexCLIOnlyEnabled) {
          // 关闭时显式写 false，避免 extra 为空被后端忽略导致旧值无法清除
          newExtra.codex_cli_only = false
        } else {
          delete newExtra.codex_cli_only
        }
        // 仅当 codex_cli_only 开启且子开关开启时写入 Claude Code 插件白名单，否则清除避免孤立字段
        if (codexCLIOnlyEnabled.value && codexCLIOnlyAllowClaudeCodeEnabled.value) {
          newExtra.codex_cli_only_allowed_clients = ['claude_code']
        } else {
          delete newExtra.codex_cli_only_allowed_clients
        }
      }

      updatePayload.extra = newExtra
    }

    // Grok media eligibility is an optional three-state override. Preserve the
    // existing value when untouched; send null only when the operator changes
    // an explicit override back to automatic provider-observation mode.
    if (
      showGrokMediaEligibilityConfig.value &&
      grokMediaEligibilityMode.value !== initialGrokMediaEligibilityMode.value
    ) {
      const currentExtra = (updatePayload.extra as Record<string, unknown>) ||
        (props.account.extra as Record<string, unknown>) || {}
      const newExtra: Record<string, unknown> = { ...currentExtra }
      delete newExtra.grok_billing_snapshot
      delete newExtra.grok_quota_snapshot
      if (grokMediaEligibilityMode.value === 'auto') {
        newExtra.grok_media_eligible = null
      } else {
        newExtra.grok_media_eligible = grokMediaEligibilityMode.value === 'enabled'
      }
      updatePayload.extra = newExtra
    }

    // For apikey/bedrock accounts, handle quota_limit in extra
    if (supportsAccountQuota(props.account)) {
      const currentExtra = (updatePayload.extra as Record<string, unknown>) ||
        (props.account.extra as Record<string, unknown>) || {}
      const newExtra: Record<string, unknown> = { ...currentExtra }
      // Total quota
      if (editQuotaLimit.value != null && editQuotaLimit.value > 0) {
        newExtra.quota_limit = editQuotaLimit.value
      } else {
        delete newExtra.quota_limit
      }
      // Daily quota
      if (editQuotaDailyLimit.value != null && editQuotaDailyLimit.value > 0) {
        newExtra.quota_daily_limit = editQuotaDailyLimit.value
      } else {
        delete newExtra.quota_daily_limit
        delete newExtra.quota_daily_used
        delete newExtra.quota_daily_start
      }
      // Weekly quota
      if (editQuotaWeeklyLimit.value != null && editQuotaWeeklyLimit.value > 0) {
        newExtra.quota_weekly_limit = editQuotaWeeklyLimit.value
      } else {
        delete newExtra.quota_weekly_limit
        delete newExtra.quota_weekly_used
        delete newExtra.quota_weekly_start
      }
      // Quota reset mode config
      if (editDailyResetMode.value === 'fixed') {
        newExtra.quota_daily_reset_mode = 'fixed'
        newExtra.quota_daily_reset_hour = editDailyResetHour.value ?? 0
      } else {
        delete newExtra.quota_daily_reset_mode
        delete newExtra.quota_daily_reset_hour
      }
      if (editWeeklyResetMode.value === 'fixed') {
        newExtra.quota_weekly_reset_mode = 'fixed'
        newExtra.quota_weekly_reset_day = editWeeklyResetDay.value ?? 1
        newExtra.quota_weekly_reset_hour = editWeeklyResetHour.value ?? 0
      } else {
        delete newExtra.quota_weekly_reset_mode
        delete newExtra.quota_weekly_reset_day
        delete newExtra.quota_weekly_reset_hour
      }
      if (editDailyResetMode.value === 'fixed' || editWeeklyResetMode.value === 'fixed') {
        newExtra.quota_reset_timezone = editResetTimezone.value || 'UTC'
      } else {
        delete newExtra.quota_reset_timezone
      }
      // Quota notify config
      writeQuotaNotifyToExtra(newExtra, 'update')
      updatePayload.extra = newExtra
    }

    if (showUpstreamBillingProbeConfig.value) {
      const factor = Number(adaptiveUpstreamMultiplierFactor.value)
      if (!Number.isFinite(factor) || factor < 0.001 || factor > 100) {
        appStore.showError(t('admin.accounts.upstreamBilling.adaptiveSchedulingFactorInvalid'))
        return
      }
      updatePayload.upstream_billing_probe_enabled = upstreamBillingAutoProbeEnabled.value
      updatePayload.upstream_billing_rate_sync_enabled = upstreamBillingRateSyncEnabled.value
      if (upstreamBillingRateSyncEnabled.value) {
        delete updatePayload.rate_multiplier
      }
      const factorChanged = factor !== initialAdaptiveUpstreamMultiplierFactor.value
      const manualValue = manualMultiplierFromValue(manualUpstreamMultiplier.value)
      const manualChanged = manualValue !== initialManualUpstreamMultiplier.value
      if (factorChanged || manualChanged || (updatePayload.extra && typeof updatePayload.extra === 'object')) {
        const currentExtra = updatePayload.extra && typeof updatePayload.extra === 'object'
          ? updatePayload.extra as Record<string, unknown>
          : (props.account.extra as Record<string, unknown> || {})
        const extra = { ...currentExtra }
        delete extra.upstream_billing_probe
        delete extra.upstream_billing_probe_enabled
        delete extra.upstream_billing_rate_sync_enabled
        // Explicit null tells the backend's full-update path to clear a prior
        // non-default factor; a numeric value is used only for non-defaults.
        if (factorChanged) {
          extra[ADAPTIVE_UPSTREAM_MULTIPLIER_FACTOR_KEY] = factor === 1 ? null : factor
        }
        if (manualChanged) {
          extra[MANUAL_UPSTREAM_MULTIPLIER_KEY] = manualValue
        }
        updatePayload.extra = extra
      }
      if (upstreamBillingGuardEnabled.value && configuredUpstreamBillingGuardGroupCount.value === 0) {
        upstreamBillingGuardEnabled.value = false
      }
      if (upstreamBillingGuardEnabled.value !== initialUpstreamBillingGuardEnabled.value) {
        updatePayload.upstream_billing_guard_enabled = upstreamBillingGuardEnabled.value
      }
      if (guardOverridesChanged()) {
        updatePayload.upstream_billing_guard_group_limits = normalizedGuardOverrides()
      }
      if (guardMinOverridesChanged()) {
        updatePayload.upstream_billing_guard_group_min_limits = normalizedGuardMinOverrides()
      }
    }

    const header = upstreamRequestIdHeader.value.trim()
    const headerChanged = header !== readUpstreamRequestIdHeader(props.account.extra)
    const groupSyncChanged = showUpstreamBillingProbeConfig.value && !isImagePoolModeAccount(props.account) &&
      upstreamGroupSyncEnabled.value !== (props.account.extra?.upstream_billing_group_sync_enabled === true)
    if (headerChanged || groupSyncChanged) {
      const extra: Record<string, unknown> = { ...((updatePayload.extra ?? props.account.extra) as Record<string, unknown> | undefined) }
      if (headerChanged) {
        if (header) extra.upstream_request_id_header = header
        else delete extra.upstream_request_id_header
      }
      if (groupSyncChanged) extra.upstream_billing_group_sync_enabled = upstreamGroupSyncEnabled.value
      updatePayload.extra = extra
    }

    const canContinue = await ensureAntigravityMixedChannelConfirmed(async () => {
      await submitUpdateAccount(accountID, updatePayload)
    })
    if (!canContinue) {
      return
    }

    await submitUpdateAccount(accountID, updatePayload)
  } catch (error: any) {
    appStore.showError(error.message || t('admin.accounts.failedToUpdate'))
  }
}

// Handle mixed channel warning confirmation
const handleMixedChannelConfirm = async () => {
  const action = mixedChannelWarningAction.value
  if (!action) {
    clearMixedChannelDialog()
    return
  }
  clearMixedChannelDialog()
  submitting.value = true
  try {
    await action()
  } finally {
    submitting.value = false
  }
}

const handleMixedChannelCancel = () => {
  clearMixedChannelDialog()
}

watch(promptCacheBoostEnabled, (enabled) => {
  if (!enabled) {
    promptCacheBoostAggressiveEnabled.value = false
    promptCacheBoostUpstreamHitPriorityEnabled.value = false
    clearOpenAIPromptCacheAdvancedOptions()
  }
})

watch(promptCacheBoostAggressiveEnabled, (enabled) => {
  if (!enabled) {
    promptCacheBoostUpstreamHitPriorityEnabled.value = false
    clearOpenAIPromptCacheAdvancedOptions()
  }
})

watch(promptCacheBoostUpstreamHitPriorityEnabled, (enabled) => {
  if (!enabled) clearOpenAIPromptCacheAdvancedOptions()
})

watch(promptCacheSmartRoutingEnabled, (enabled) => {
  if (!enabled) promptCacheAccountRelayEnabled.value = false
})
</script>
