<template>
  <BaseDialog
    :show="show"
    :title="t('admin.accounts.createAccount')"
    width="wide"
    @close="handleClose"
  >
    <!-- Step Indicator for OAuth accounts -->
    <div v-if="isOAuthFlow" class="mb-6 flex items-center justify-center">
      <div class="flex items-center space-x-4">
        <div class="flex items-center">
          <div
            :class="[
              'flex h-8 w-8 items-center justify-center rounded-full text-sm font-semibold',
              step >= 1 ? 'bg-primary-500 text-white' : 'bg-gray-200 text-gray-500 dark:bg-dark-600'
            ]"
          >
            1
          </div>
          <span class="ml-2 text-sm font-medium text-gray-700 dark:text-gray-300">{{
            t('admin.accounts.oauth.authMethod')
          }}</span>
        </div>
        <div class="h-0.5 w-8 bg-gray-300 dark:bg-dark-600" />
        <div class="flex items-center">
          <div
            :class="[
              'flex h-8 w-8 items-center justify-center rounded-full text-sm font-semibold',
              step >= 2 ? 'bg-primary-500 text-white' : 'bg-gray-200 text-gray-500 dark:bg-dark-600'
            ]"
          >
            2
          </div>
          <span class="ml-2 text-sm font-medium text-gray-700 dark:text-gray-300">{{
            oauthStepTitle
          }}</span>
        </div>
      </div>
    </div>

    <!-- Step 1: Basic Info -->
    <form
      v-if="step === 1"
      id="create-account-form"
      @submit.prevent="handleSubmit"
      class="space-y-5"
    >
      <div>
        <label class="input-label">{{ t('admin.accounts.accountName') }}</label>
        <input
          v-model="form.name"
          type="text"
          required
          class="input"
          :placeholder="t('admin.accounts.enterAccountName')"
          data-tour="account-form-name"
        />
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

      <div>
        <label class="input-label">{{ t('admin.accounts.platform') }}</label>
        <div class="mt-2 space-y-2" role="group" :aria-label="t('admin.accounts.platform')" data-tour="account-form-platform">
          <div v-for="row in accountPlatformRows" :key="row[0].value" class="grid grid-cols-2 gap-1 rounded-lg bg-gray-100 p-1 dark:bg-dark-700" :class="platformColumns[row.length]">
            <button
              v-for="provider in row"
              :key="provider.value"
              type="button"
              :aria-pressed="form.platform === provider.value"
              :data-testid="`platform-button-${provider.value}`"
              class="flex min-h-10 min-w-0 items-center justify-center gap-2 rounded-md px-2 py-2.5 text-center text-sm font-medium leading-tight transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500"
              :class="form.platform === provider.value
                ? ['bg-white shadow-sm dark:bg-dark-600', platformTextClass(provider.value)]
                : 'text-gray-600 hover:text-gray-900 dark:text-gray-400 dark:hover:text-gray-200'"
              @click="form.platform = provider.value"
            >
              <PlatformIcon :platform="provider.value" size="sm" />
              <span>{{ provider.label }}</span>
            </button>
          </div>
        </div>
      </div>

      <p v-if="getAdditionalProvider(form.platform)" class="rounded-lg border border-sky-200 bg-sky-50 px-3 py-2 text-sm text-sky-800 dark:border-sky-800 dark:bg-sky-950/30 dark:text-sky-200">
        {{ t(`admin.accounts.additionalProviders.${form.platform}`) }}
      </p>

      <!-- Account Type Selection (Anthropic) -->
      <div v-if="form.platform === 'anthropic'">
        <label class="input-label">{{ t('admin.accounts.accountType') }}</label>
        <div class="mt-2 grid grid-cols-2 gap-3 sm:grid-cols-4" data-tour="account-form-type">
          <button
            type="button"
            @click="accountCategory = 'oauth-based'"
            :class="[
              'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
              accountCategory === 'oauth-based'
                ? 'border-orange-500 bg-orange-50 dark:bg-orange-900/20'
                : 'border-gray-200 hover:border-orange-300 dark:border-dark-600 dark:hover:border-orange-700'
            ]"
          >
            <div
              :class="[
                'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                accountCategory === 'oauth-based'
                  ? 'bg-orange-500 text-white'
                  : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
              ]"
            >
              <Icon name="sparkles" size="sm" />
            </div>
            <div>
              <span class="block text-sm font-medium text-gray-900 dark:text-white">{{
                t('admin.accounts.claudeCode')
              }}</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{
                t('admin.accounts.oauthSetupToken')
              }}</span>
            </div>
          </button>

          <button
            type="button"
            @click="accountCategory = 'apikey'"
            :class="[
              'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
              accountCategory === 'apikey'
                ? 'border-purple-500 bg-purple-50 dark:bg-purple-900/20'
                : 'border-gray-200 hover:border-purple-300 dark:border-dark-600 dark:hover:border-purple-700'
            ]"
          >
            <div
              :class="[
                'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                accountCategory === 'apikey'
                  ? 'bg-purple-500 text-white'
                  : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
              ]"
            >
              <Icon name="key" size="sm" />
            </div>
            <div>
              <span class="block text-sm font-medium text-gray-900 dark:text-white">{{
                t('admin.accounts.claudeConsole')
              }}</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{
                t('admin.accounts.apiKey')
              }}</span>
            </div>
          </button>

          <button
            type="button"
            @click="accountCategory = 'bedrock'"
            :class="[
              'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
              accountCategory === 'bedrock'
                ? 'border-amber-500 bg-amber-50 dark:bg-amber-900/20'
                : 'border-gray-200 hover:border-amber-300 dark:border-dark-600 dark:hover:border-amber-700'
            ]"
          >
            <div
              :class="[
                'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                accountCategory === 'bedrock'
                  ? 'bg-amber-500 text-white'
                  : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
              ]"
            >
              <Icon name="cloud" size="sm" />
            </div>
            <div>
              <span class="block text-sm font-medium text-gray-900 dark:text-white">{{
                t('admin.accounts.bedrockLabel')
              }}</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{
                t('admin.accounts.bedrockDesc')
              }}</span>
            </div>
          </button>

          <button
            type="button"
            @click="accountCategory = 'service_account'"
            :class="[
              'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
              accountCategory === 'service_account'
                ? 'border-sky-500 bg-sky-50 dark:bg-sky-900/20'
                : 'border-gray-200 hover:border-sky-300 dark:border-dark-600 dark:hover:border-sky-700'
            ]"
          >
            <div
              :class="[
                'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                accountCategory === 'service_account'
                  ? 'bg-sky-500 text-white'
                  : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
              ]"
            >
              <Icon name="cloud" size="sm" />
            </div>
            <div>
              <span class="block text-sm font-medium text-gray-900 dark:text-white">Vertex</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">Service Account</span>
            </div>
          </button>

        </div>

        <div
          v-if="accountCategory === 'service_account'"
          class="mt-3 rounded-lg border border-sky-200 bg-sky-50 px-3 py-2 text-xs text-sky-800 dark:border-sky-800/40 dark:bg-sky-900/20 dark:text-sky-200"
        >
          <p>{{ t('admin.accounts.vertexAnthropicHint') }}</p>
        </div>
      </div>

      <!-- Account type and upstream protocol for CN OpenAI-compatible providers -->
      <div v-if="isCNProvider">
        <OpenCodeSettings v-if="form.platform === 'opencode_go'" :mode="openCodeMode" v-model:rules="openCodeRules" :adaptive="cnApiMode === 'adaptive'" @update:mode="selectOpenCodeMode" />
        <label v-else class="input-label">{{ t('admin.accounts.accountType') }}</label>
        <div v-if="form.platform !== 'opencode_go'" class="mt-2 grid gap-3 sm:grid-cols-2" data-testid="cn-account-type-options">
          <button
            type="button"
            data-testid="cn-billing-payg"
            :aria-pressed="cnBillingMode === 'payg'"
            @click="selectCNBillingMode('payg')"
            :class="cnBillingMode === 'payg' ? cnOptionClass('sky') : cnOptionClass('gray')"
          >
            <div :class="cnIconClass(cnBillingMode === 'payg', 'sky')"><Icon name="key" size="sm" /></div>
            <div class="min-w-0">
              <span class="block text-sm font-medium text-gray-900 dark:text-white">{{ t('admin.accounts.cnProviders.payg') }}</span>
              <span class="mt-0.5 block text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.accounts.cnProviders.paygDesc') }}</span>
            </div>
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
            <div class="min-w-0">
              <span class="block text-sm font-medium text-gray-900 dark:text-white">{{ t('admin.accounts.cnProviders.codingPlan') }}</span>
              <span class="mt-0.5 block text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.accounts.cnProviders.codingPlanDesc') }}</span>
            </div>
          </button>
        </div>

        <label class="input-label mt-5">{{ t('admin.accounts.cnProviders.apiProtocol') }}</label>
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
            <div :class="cnIconClass(cnApiMode === option.value, option.value === 'chat_completions' ? 'sky' : option.value === 'responses' ? 'emerald' : 'orange')">
              <Icon :name="option.value === 'anthropic' ? 'sparkles' : 'terminal'" size="sm" />
            </div>
            <div class="min-w-0">
              <span class="block text-sm font-medium text-gray-900 dark:text-white">{{ option.label }}</span>
              <span class="mt-0.5 block text-xs leading-5 text-gray-500 dark:text-gray-400">{{ option.description }}</span>
            </div>
          </button>
        </div>
      </div>

      <p v-if="form.platform === 'minimax' && cnBillingMode === 'coding_plan'" class="mt-3 flex items-start gap-2 rounded-lg border border-sky-200 bg-sky-50/70 px-3 py-2 text-xs leading-5 text-sky-800 dark:border-sky-800/60 dark:bg-sky-900/20 dark:text-sky-200">
        <Icon name="link" size="sm" class="mt-0.5 shrink-0" />
        <span class="min-w-0 break-words">{{ t('quotaDisplay.miniMaxRegion') }}</span>
      </p>
      <div v-if="form.platform === 'zhipu' && cnBillingMode === 'coding_plan'" class="mt-4 rounded-lg border border-violet-200 bg-violet-50/60 p-3 dark:border-violet-800/50 dark:bg-violet-900/10">
        <div class="flex items-center gap-2"><label class="input-label mb-0">{{ t('admin.accounts.cnProviders.zhipuTeam.title') }}</label><HelpTooltip trigger="click" width-class="w-80"><p class="mb-1 font-medium">{{ t('admin.accounts.cnProviders.zhipuTeam.help.title') }}</p><ol class="list-decimal space-y-1 pl-4"><li>{{ t('admin.accounts.cnProviders.zhipuTeam.help.step1') }}</li><li>{{ t('admin.accounts.cnProviders.zhipuTeam.help.step2') }}</li><li>{{ t('admin.accounts.cnProviders.zhipuTeam.help.step3') }}</li><li>{{ t('admin.accounts.cnProviders.zhipuTeam.help.step4') }}</li></ol><p class="mt-2 break-all rounded bg-black/10 p-1.5 font-mono text-[11px]">{{ t('admin.accounts.cnProviders.zhipuTeam.help.example') }}</p></HelpTooltip></div>
        <div class="mt-2 grid gap-3 sm:grid-cols-2"><label class="min-w-0"><span class="input-label">{{ t('admin.accounts.cnProviders.zhipuTeam.organization') }}</span><input v-model="zhipuOrganization" class="input" type="text" :placeholder="t('admin.accounts.cnProviders.zhipuTeam.organizationPlaceholder')" /></label><label class="min-w-0"><span class="input-label">{{ t('admin.accounts.cnProviders.zhipuTeam.project') }}</span><input v-model="zhipuProject" class="input" type="text" :placeholder="t('admin.accounts.cnProviders.zhipuTeam.projectPlaceholder')" /></label></div>
        <p class="input-hint mt-2">{{ t('admin.accounts.cnProviders.zhipuTeam.hint') }}</p>
      </div>

      <!-- Account Type Selection (OpenAI) -->
      <div v-if="form.platform === 'openai'">
        <label class="input-label">{{ t('admin.accounts.accountType') }}</label>
        <div class="mt-2 grid grid-cols-2 gap-3" data-tour="account-form-type">
          <button
            type="button"
            @click="accountCategory = 'oauth-based'"
            :class="[
              'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
              accountCategory === 'oauth-based'
                ? 'border-green-500 bg-green-50 dark:bg-green-900/20'
                : 'border-gray-200 hover:border-green-300 dark:border-dark-600 dark:hover:border-green-700'
            ]"
          >
            <div
              :class="[
                'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                accountCategory === 'oauth-based'
                  ? 'bg-green-500 text-white'
                  : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
              ]"
            >
              <Icon name="key" size="sm" />
            </div>
            <div>
              <span class="block text-sm font-medium text-gray-900 dark:text-white">OAuth</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.types.chatgptOauth') }}</span>
            </div>
          </button>

          <button
            type="button"
            @click="accountCategory = 'apikey'"
            :class="[
              'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
              accountCategory === 'apikey'
                ? 'border-purple-500 bg-purple-50 dark:bg-purple-900/20'
                : 'border-gray-200 hover:border-purple-300 dark:border-dark-600 dark:hover:border-purple-700'
            ]"
          >
            <div
              :class="[
                'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                accountCategory === 'apikey'
                  ? 'bg-purple-500 text-white'
                  : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
              ]"
            >
              <Icon name="key" size="sm" />
            </div>
            <div>
              <span class="block text-sm font-medium text-gray-900 dark:text-white">API Key</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.types.responsesApi') }}</span>
            </div>
          </button>

        </div>
      </div>

      <!-- Account Type Selection (Grok) -->
      <div v-if="form.platform === 'grok'">
        <label class="input-label">{{ t('admin.accounts.accountType') }}</label>
        <div class="mt-2 grid grid-cols-1 gap-3 sm:grid-cols-2" data-tour="account-form-type">
          <button
            type="button"
            @click="accountCategory = 'oauth-based'"
            :class="[
              'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
              accountCategory === 'oauth-based'
                ? 'border-cyan-500 bg-cyan-50 dark:bg-cyan-900/20'
                : 'border-gray-200 hover:border-cyan-300 dark:border-dark-600 dark:hover:border-cyan-700'
            ]"
          >
            <div
              :class="[
                'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                accountCategory === 'oauth-based'
                  ? 'bg-cyan-500 text-white'
                  : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
              ]"
            >
              <Icon name="key" size="sm" />
            </div>
            <div>
              <span class="block text-sm font-medium text-gray-900 dark:text-white">OAuth</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.types.grokOauth') }}</span>
            </div>
          </button>

          <button
            type="button"
            data-testid="grok-account-type-api-key"
            @click="accountCategory = 'apikey'"
            :class="[
              'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
              accountCategory === 'apikey'
                ? 'border-purple-500 bg-purple-50 dark:bg-purple-900/20'
                : 'border-gray-200 hover:border-purple-300 dark:border-dark-600 dark:hover:border-purple-700'
            ]"
          >
            <div
              :class="[
                'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                accountCategory === 'apikey'
                  ? 'bg-purple-500 text-white'
                  : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
              ]"
            >
              <Icon name="key" size="sm" />
            </div>
            <div>
              <span class="block text-sm font-medium text-gray-900 dark:text-white">API Key</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.types.responsesApi') }}</span>
            </div>
          </button>
        </div>
      </div>

      <!-- Account Type Selection (Gemini) -->
      <div v-if="form.platform === 'gemini'">
        <div class="flex items-center justify-between">
          <label class="input-label">{{ t('admin.accounts.accountType') }}</label>
          <button
            type="button"
            @click="showGeminiHelpDialog = true"
            class="flex items-center gap-1 rounded px-2 py-1 text-xs text-blue-600 hover:bg-blue-50 dark:text-blue-400 dark:hover:bg-blue-900/20"
          >
            <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
              <path stroke-linecap="round" stroke-linejoin="round" d="M9.879 7.519c1.171-1.025 3.071-1.025 4.242 0 1.172 1.025 1.172 2.687 0 3.712-.203.179-.43.326-.67.442-.745.361-1.45.999-1.45 1.827v.75M21 12a9 9 0 11-18 0 9 9 0 0118 0zm-9 5.25h.008v.008H12v-.008z" />
            </svg>
            {{ t('admin.accounts.gemini.helpButton') }}
          </button>
        </div>
        <div class="mt-2 grid grid-cols-3 gap-3" data-tour="account-form-type">
          <button
            type="button"
            @click="accountCategory = 'oauth-based'"
            :class="[
              'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
              accountCategory === 'oauth-based'
                ? 'border-blue-500 bg-blue-50 dark:bg-blue-900/20'
                : 'border-gray-200 hover:border-blue-300 dark:border-dark-600 dark:hover:border-blue-700'
            ]"
          >
            <div
              :class="[
                'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                accountCategory === 'oauth-based'
                  ? 'bg-blue-500 text-white'
                  : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
              ]"
            >
              <Icon name="key" size="sm" />
            </div>
            <div>
              <span class="block text-sm font-medium text-gray-900 dark:text-white">
                {{ t('admin.accounts.gemini.accountType.oauthTitle') }}
              </span>
              <span class="text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.gemini.accountType.oauthDesc') }}
              </span>
            </div>
          </button>

          <button
            type="button"
            @click="accountCategory = 'apikey'"
            :class="[
              'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
              accountCategory === 'apikey'
                ? 'border-purple-500 bg-purple-50 dark:bg-purple-900/20'
                : 'border-gray-200 hover:border-purple-300 dark:border-dark-600 dark:hover:border-purple-700'
            ]"
          >
            <div
              :class="[
                'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                accountCategory === 'apikey'
                  ? 'bg-purple-500 text-white'
                  : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
              ]"
            >
              <svg
                class="h-4 w-4"
                fill="none"
                viewBox="0 0 24 24"
                stroke="currentColor"
                stroke-width="1.5"
              >
                <path
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  d="M15.75 5.25a3 3 0 013 3m3 0a6 6 0 01-7.029 5.912c-.563-.097-1.159.026-1.563.43L10.5 17.25H8.25v2.25H6v2.25H2.25v-2.818c0-.597.237-1.17.659-1.591l6.499-6.499c.404-.404.527-1 .43-1.563A6 6 0 1721.75 8.25z"
                />
              </svg>
            </div>
            <div>
              <span class="block text-sm font-medium text-gray-900 dark:text-white">
                {{ t('admin.accounts.gemini.accountType.apiKeyTitle') }}
              </span>
              <span class="text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.gemini.accountType.apiKeyDesc') }}
              </span>
            </div>
          </button>

          <button
            type="button"
            @click="accountCategory = 'service_account'"
            :class="[
              'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
              accountCategory === 'service_account'
                ? 'border-sky-500 bg-sky-50 dark:bg-sky-900/20'
                : 'border-gray-200 hover:border-sky-300 dark:border-dark-600 dark:hover:border-sky-700'
            ]"
          >
            <div
              :class="[
                'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                accountCategory === 'service_account'
                  ? 'bg-sky-500 text-white'
                  : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
              ]"
            >
              <Icon name="cloud" size="sm" />
            </div>
            <div>
              <span class="block text-sm font-medium text-gray-900 dark:text-white">
                Vertex
              </span>
              <span class="text-xs text-gray-500 dark:text-gray-400">
                Service Account
              </span>
            </div>
          </button>
        </div>

        <div
          v-if="accountCategory === 'apikey'"
          class="mt-3 rounded-lg border border-purple-200 bg-purple-50 px-3 py-2 text-xs text-purple-800 dark:border-purple-800/40 dark:bg-purple-900/20 dark:text-purple-200"
        >
          <p>{{ t('admin.accounts.gemini.accountType.apiKeyNote') }}</p>
          <div class="mt-2 flex flex-wrap gap-2">
            <a
              :href="geminiHelpLinks.apiKey"
              class="font-medium text-blue-600 hover:underline dark:text-blue-400"
              target="_blank"
              rel="noreferrer"
            >
              {{ t('admin.accounts.gemini.accountType.apiKeyLink') }}
            </a>
          </div>
        </div>

        <div
          v-if="accountCategory === 'service_account'"
          class="mt-3 rounded-lg border border-sky-200 bg-sky-50 px-3 py-2 text-xs text-sky-800 dark:border-sky-800/40 dark:bg-sky-900/20 dark:text-sky-200"
        >
          <p>{{ t('admin.accounts.vertexGeminiHint') }}</p>
        </div>

        <!-- OAuth Type Selection (only show when oauth-based is selected) -->
        <div v-if="accountCategory === 'oauth-based'" class="mt-4">
          <label class="input-label">{{ t('admin.accounts.oauth.gemini.oauthTypeLabel') }}</label>
          <div class="mt-2 grid grid-cols-2 gap-3">
            <!-- Google One OAuth -->
            <button
              type="button"
              @click="handleSelectGeminiOAuthType('google_one')"
              :class="[
                'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
                geminiOAuthType === 'google_one'
                  ? 'border-purple-500 bg-purple-50 dark:bg-purple-900/20'
                  : 'border-gray-200 hover:border-purple-300 dark:border-dark-600 dark:hover:border-purple-700'
              ]"
            >
              <div
                :class="[
                  'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                  geminiOAuthType === 'google_one'
                    ? 'bg-purple-500 text-white'
                    : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
                ]"
              >
                <Icon name="user" size="sm" />
              </div>
              <div class="min-w-0">
                <span class="block text-sm font-medium text-gray-900 dark:text-white">
                  Google One
                </span>
                <span class="text-xs text-gray-500 dark:text-gray-400">
                  个人账号，享受 Google One 订阅配额
                </span>
                <div class="mt-2 flex flex-wrap gap-1">
                  <span
                    class="rounded bg-purple-100 px-2 py-0.5 text-[10px] font-semibold text-purple-700 dark:bg-purple-900/40 dark:text-purple-300"
                  >
                    推荐个人用户
                  </span>
                  <span
                    class="rounded bg-emerald-100 px-2 py-0.5 text-[10px] font-semibold text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300"
                  >
                    无需 GCP
                  </span>
                </div>
              </div>
            </button>

            <!-- GCP Code Assist OAuth -->
            <button
              type="button"
              @click="handleSelectGeminiOAuthType('code_assist')"
              :class="[
                'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
                geminiOAuthType === 'code_assist'
                  ? 'border-blue-500 bg-blue-50 dark:bg-blue-900/20'
                  : 'border-gray-200 hover:border-blue-300 dark:border-dark-600 dark:hover:border-blue-700'
              ]"
            >
              <div
                :class="[
                  'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                  geminiOAuthType === 'code_assist'
                    ? 'bg-blue-500 text-white'
                    : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
                ]"
              >
                <Icon name="cloud" size="sm" />
              </div>
              <div class="min-w-0">
                <span class="block text-sm font-medium text-gray-900 dark:text-white">
                  GCP Code Assist
                </span>
                <span class="text-xs text-gray-500 dark:text-gray-400">
                  企业级，需要 GCP 项目
                </span>
                <div class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                  需要激活 GCP 项目并绑定信用卡
                  <a
                    :href="geminiHelpLinks.gcpProject"
                    class="ml-1 text-blue-600 hover:underline dark:text-blue-400"
                    target="_blank"
                    rel="noreferrer"
                  >
                    {{ t('admin.accounts.gemini.oauthType.gcpProjectLink') }}
                  </a>
                </div>
                <div class="mt-2 flex flex-wrap gap-1">
                  <span
                    class="rounded bg-blue-100 px-2 py-0.5 text-[10px] font-semibold text-blue-700 dark:bg-blue-900/40 dark:text-blue-300"
                  >
                    企业用户
                  </span>
                  <span
                    class="rounded bg-emerald-100 px-2 py-0.5 text-[10px] font-semibold text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300"
                  >
                    高并发
                  </span>
                </div>
              </div>
            </button>
          </div>

          <!-- Advanced Options Toggle -->
          <div class="mt-3">
            <button
              type="button"
              @click="showAdvancedOAuth = !showAdvancedOAuth"
              class="flex items-center gap-2 text-sm text-gray-600 hover:text-gray-900 dark:text-gray-400 dark:hover:text-gray-200"
            >
              <svg
                :class="['h-4 w-4 transition-transform', showAdvancedOAuth ? 'rotate-90' : '']"
                fill="none"
                viewBox="0 0 24 24"
                stroke="currentColor"
                stroke-width="2"
              >
                <path stroke-linecap="round" stroke-linejoin="round" d="M9 5l7 7-7 7" />
              </svg>
              <span>{{ showAdvancedOAuth ? '隐藏' : '显示' }}高级选项（自建 OAuth Client）</span>
            </button>
          </div>

          <!-- Custom OAuth Client (Advanced) -->
          <div v-if="showAdvancedOAuth" class="mt-3 group relative">
            <button
              type="button"
              :disabled="!geminiAIStudioOAuthEnabled"
              @click="handleSelectGeminiOAuthType('ai_studio')"
              :class="[
                'flex w-full items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
                !geminiAIStudioOAuthEnabled ? 'cursor-not-allowed opacity-60' : '',
                geminiOAuthType === 'ai_studio'
                  ? 'border-amber-500 bg-amber-50 dark:bg-amber-900/20'
                  : 'border-gray-200 hover:border-amber-300 dark:border-dark-600 dark:hover:border-amber-700'
              ]"
            >
              <div
                :class="[
                  'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                  geminiOAuthType === 'ai_studio'
                    ? 'bg-amber-500 text-white'
                    : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
                ]"
              >
                <svg
                  class="h-4 w-4"
                  fill="none"
                  viewBox="0 0 24 24"
                  stroke="currentColor"
                  stroke-width="1.5"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    d="M9.813 15.904L9 18.75l-.813-2.846a4.5 4.5 0 00-3.09-3.09L2.25 12l2.846-.813a4.5 4.5 0 003.09-3.09L9 5.25l.813 2.846a4.5 4.5 0 003.09 3.09L15.75 12l-2.846.813a4.5 4.5 0 00-3.09 3.09z"
                  />
                </svg>
              </div>
              <div class="min-w-0">
                <span class="block text-sm font-medium text-gray-900 dark:text-white">
                  {{ t('admin.accounts.gemini.oauthType.customTitle') }}
                </span>
                <span class="text-xs text-gray-500 dark:text-gray-400">
                  {{ t('admin.accounts.gemini.oauthType.customDesc') }}
                </span>
                <div class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                  {{ t('admin.accounts.gemini.oauthType.customRequirement') }}
                </div>
                <div class="mt-2 flex flex-wrap gap-1">
                  <span
                    class="rounded bg-amber-100 px-2 py-0.5 text-[10px] font-semibold text-amber-700 dark:bg-amber-900/40 dark:text-amber-300"
                  >
                    {{ t('admin.accounts.gemini.oauthType.badges.orgManaged') }}
                  </span>
                  <span
                    class="rounded bg-amber-100 px-2 py-0.5 text-[10px] font-semibold text-amber-700 dark:bg-amber-900/40 dark:text-amber-300"
                  >
                    {{ t('admin.accounts.gemini.oauthType.badges.adminRequired') }}
                  </span>
                </div>
              </div>
              <span
                v-if="!geminiAIStudioOAuthEnabled"
                class="ml-auto shrink-0 rounded bg-amber-100 px-2 py-0.5 text-xs text-amber-700 dark:bg-amber-900/30 dark:text-amber-300"
              >
                {{ t('admin.accounts.oauth.gemini.aiStudioNotConfiguredShort') }}
              </span>
            </button>

            <div
              v-if="!geminiAIStudioOAuthEnabled"
              class="pointer-events-none absolute right-0 top-full z-50 mt-2 w-80 rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800 opacity-0 shadow-lg transition-opacity group-hover:opacity-100 dark:border-amber-700 dark:bg-amber-900/40 dark:text-amber-200"
            >
              {{ t('admin.accounts.oauth.gemini.aiStudioNotConfiguredTip') }}
            </div>
          </div>
        </div>

        <!-- Tier selection (used as fallback when auto-detection is unavailable/fails) -->
        <div v-if="accountCategory !== 'service_account'" class="mt-4">
          <label class="input-label">{{ t('admin.accounts.gemini.tier.label') }}</label>
          <div class="mt-2">
            <select
              v-if="geminiOAuthType === 'google_one'"
              v-model="geminiTierGoogleOne"
              class="input"
            >
              <option value="google_one_free">{{ t('admin.accounts.gemini.tier.googleOne.free') }}</option>
              <option value="google_ai_pro">{{ t('admin.accounts.gemini.tier.googleOne.pro') }}</option>
              <option value="google_ai_ultra">{{ t('admin.accounts.gemini.tier.googleOne.ultra') }}</option>
            </select>

            <select
              v-else-if="geminiOAuthType === 'code_assist'"
              v-model="geminiTierGcp"
              class="input"
            >
              <option value="gcp_standard">{{ t('admin.accounts.gemini.tier.gcp.standard') }}</option>
              <option value="gcp_enterprise">{{ t('admin.accounts.gemini.tier.gcp.enterprise') }}</option>
            </select>

            <select
              v-else
              v-model="geminiTierAIStudio"
              class="input"
            >
              <option value="aistudio_free">{{ t('admin.accounts.gemini.tier.aiStudio.free') }}</option>
              <option value="aistudio_paid">{{ t('admin.accounts.gemini.tier.aiStudio.paid') }}</option>
            </select>
          </div>
          <p class="input-hint">{{ t('admin.accounts.gemini.tier.hint') }}</p>
        </div>
      </div>

      <!-- Account Type Selection (Antigravity - OAuth or Upstream) -->
      <div v-if="form.platform === 'antigravity'">
        <label class="input-label">{{ t('admin.accounts.accountType') }}</label>
        <div class="mt-2 grid grid-cols-2 gap-3">
          <button
            type="button"
            @click="antigravityAccountType = 'oauth'"
            :class="[
              'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
              antigravityAccountType === 'oauth'
                ? 'border-purple-500 bg-purple-50 dark:bg-purple-900/20'
                : 'border-gray-200 hover:border-purple-300 dark:border-dark-600 dark:hover:border-purple-700'
            ]"
          >
            <div
              :class="[
                'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                antigravityAccountType === 'oauth'
                  ? 'bg-purple-500 text-white'
                  : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
              ]"
            >
              <Icon name="key" size="sm" />
            </div>
            <div>
              <span class="block text-sm font-medium text-gray-900 dark:text-white">OAuth</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.types.antigravityOauth') }}</span>
            </div>
          </button>

          <button
            type="button"
            @click="antigravityAccountType = 'upstream'"
            :class="[
              'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
              antigravityAccountType === 'upstream'
                ? 'border-purple-500 bg-purple-50 dark:bg-purple-900/20'
                : 'border-gray-200 hover:border-purple-300 dark:border-dark-600 dark:hover:border-purple-700'
            ]"
          >
            <div
              :class="[
                'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                antigravityAccountType === 'upstream'
                  ? 'bg-purple-500 text-white'
                  : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
              ]"
            >
              <Icon name="cloud" size="sm" />
            </div>
            <div>
              <span class="block text-sm font-medium text-gray-900 dark:text-white">API Key</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.types.antigravityApikey') }}</span>
            </div>
          </button>
        </div>
      </div>

      <!-- Upstream config (only for Antigravity upstream type) -->
      <label v-if="form.platform === 'antigravity' && antigravityAccountType === 'oauth'" class="block">
        <span class="input-label">{{ t('admin.accounts.antigravityProjectIdLabel') }}</span>
        <input v-model.trim="antigravityProjectId" type="text" class="input font-mono" autocomplete="off" />
        <span class="input-hint">{{ t('admin.accounts.antigravityProjectIdHint') }}</span>
      </label>

      <div v-if="form.platform === 'antigravity' && antigravityAccountType === 'upstream'" class="space-y-4">
        <div>
          <label class="input-label">{{ t('admin.accounts.upstream.baseUrl') }}</label>
          <input
            v-model="upstreamBaseUrl"
            type="text"
            required
            class="input"
            placeholder="https://cloudcode-pa.googleapis.com"
          />
          <p class="input-hint">{{ t('admin.accounts.upstream.baseUrlHint') }}</p>
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.upstream.apiKey') }}</label>
          <input
            v-model="upstreamApiKey"
            type="password"
            required
            class="input font-mono"
            placeholder="sk-..."
          />
          <p class="input-hint">{{ t('admin.accounts.upstream.apiKeyHint') }}</p>
        </div>
        <div class="flex flex-col gap-3 border-t border-gray-200 pt-4 dark:border-dark-600 sm:flex-row sm:items-center sm:justify-between">
          <div class="min-w-0">
            <label class="input-label mb-0">{{ t('admin.accounts.upstreamBilling.autoProbe') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.upstreamBilling.autoProbeHint') }}
            </p>
          </div>
          <button
            type="button"
            data-testid="upstream-billing-auto-probe-antigravity"
            :aria-label="t('admin.accounts.upstreamBilling.autoProbe')"
            :class="[
              'relative inline-flex h-6 w-11 flex-none rounded-full border-2 border-transparent transition-colors focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              upstreamBillingAutoProbeEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
            @click="upstreamBillingAutoProbeEnabled = !upstreamBillingAutoProbeEnabled"
          >
            <span :class="['pointer-events-none inline-block h-5 w-5 rounded-full bg-white shadow transition-transform', upstreamBillingAutoProbeEnabled ? 'translate-x-5' : 'translate-x-0']" />
          </button>
        </div>
      </div>

      <!-- Vertex Service Account -->
      <div v-if="(form.platform === 'gemini' || form.platform === 'anthropic') && accountCategory === 'service_account'" class="space-y-4">
        <VertexAuthFields v-if="form.platform === 'gemini'" v-model:mode="vertexAuthMode" v-model:api-key="vertexApiKey" />
        <div v-if="form.platform !== 'gemini' || vertexAuthMode === 'service_account'">
          <label class="input-label">Service Account JSON</label>
          <input
            ref="vertexServiceAccountFileInput"
            type="file"
            accept="application/json,.json"
            class="hidden"
            @change="handleVertexServiceAccountFile"
          />
          <div
            :class="[
              'rounded-lg border-2 border-dashed px-4 py-5 transition-colors',
              vertexServiceAccountDragActive
                ? 'border-sky-500 bg-sky-50 dark:border-sky-500 dark:bg-sky-900/20'
                : 'border-gray-300 bg-gray-50 hover:border-sky-400 hover:bg-sky-50/60 dark:border-dark-500 dark:bg-dark-700/40 dark:hover:border-sky-600 dark:hover:bg-sky-900/10'
            ]"
            @dragenter.prevent="vertexServiceAccountDragActive = true"
            @dragover.prevent="vertexServiceAccountDragActive = true"
            @dragleave.prevent="vertexServiceAccountDragActive = false"
            @drop.prevent="handleVertexServiceAccountDrop"
          >
            <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div class="min-w-0">
                <div class="flex items-center gap-2 text-sm font-medium text-gray-900 dark:text-white">
                  <Icon name="upload" size="sm" />
                  <span>{{ vertexClientEmail ? t('admin.accounts.vertexSaJsonLoaded') : t('admin.accounts.vertexSaJsonDrop') }}</span>
                </div>
                <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                  {{ vertexClientEmail ? t('admin.accounts.vertexSaJsonKeyHidden') : t('admin.accounts.vertexSaJsonDropHint') }}
                </p>
              </div>
              <button
                type="button"
                class="btn btn-secondary shrink-0"
                @click="vertexServiceAccountFileInput?.click()"
              >
                <Icon name="upload" size="sm" />
                {{ t('admin.accounts.vertexSaJsonSelectBtn') }}
              </button>
            </div>
            <div
              v-if="vertexClientEmail"
              class="mt-3 rounded-md border border-sky-200 bg-white px-3 py-2 text-xs text-sky-900 dark:border-sky-800/50 dark:bg-dark-800 dark:text-sky-200"
            >
              <div class="truncate">Project ID: <span class="font-mono">{{ vertexProjectId }}</span></div>
              <div class="truncate">Client Email: <span class="font-mono">{{ vertexClientEmail }}</span></div>
            </div>
          </div>
          <p class="input-hint">{{ t('admin.accounts.vertexSaJsonUploadHint') }}</p>
        </div>

        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div>
            <label class="input-label">Project ID</label>
            <input
              v-model="vertexProjectId"
              type="text"
              class="input font-mono"
              :readonly="vertexAuthMode !== 'apikey'"
              :placeholder="t('admin.accounts.vertexProjectIdPlaceholder')"
            />
          </div>
          <div>
            <label class="input-label">Location</label>
            <select
              v-model="vertexLocation"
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
      </div>

      <!-- Antigravity model restriction (applies to OAuth + Upstream) -->
      <!-- Antigravity 只支持模型映射模式，不支持白名单模式 -->
      <div v-if="form.platform === 'antigravity'" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <label class="input-label">{{ t('admin.accounts.modelRestriction') }}</label>

        <!-- Mapping Mode Only (no toggle for Antigravity) -->
        <div>
          <div class="mb-3 rounded-lg bg-purple-50 p-3 dark:bg-purple-900/20">
            <p class="text-xs text-purple-700 dark:text-purple-400">
              {{ t('admin.accounts.mapRequestModels') }}
            </p>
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
                    !isValidWildcardPattern(mapping.from) ? 'border-red-500 dark:border-red-500' : ''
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

      <!-- Add Method (only for Anthropic OAuth-based type) -->
      <div v-if="form.platform === 'anthropic' && isOAuthFlow">
        <label class="input-label">{{ t('admin.accounts.addMethod') }}</label>
        <div class="mt-2 flex gap-4">
          <label class="flex cursor-pointer items-center">
            <input
              v-model="addMethod"
              type="radio"
              value="oauth"
              class="mr-2 text-primary-600 focus:ring-primary-500"
            />
            <span class="text-sm text-gray-700 dark:text-gray-300">{{ t('admin.accounts.types.oauth') }}</span>
          </label>
          <label class="flex cursor-pointer items-center">
            <input
              v-model="addMethod"
              type="radio"
              value="setup-token"
              class="mr-2 text-primary-600 focus:ring-primary-500"
            />
            <span class="text-sm text-gray-700 dark:text-gray-300">{{
              t('admin.accounts.setupTokenLongLived')
            }}</span>
          </label>
        </div>
      </div>

      <div v-if="form.platform === 'grok' && isOAuthFlow" class="border-t border-gray-200 pt-4 dark:border-dark-600">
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
      </div>

      <div v-if="form.platform === 'grok' && isOAuthFlow" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between gap-4">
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
        <div v-if="headerOverrideEnabled" class="space-y-3">
          <p class="rounded-lg bg-blue-50 p-3 text-xs text-blue-700 dark:bg-blue-900/20 dark:text-blue-400">{{ t('admin.accounts.headerOverride.info') }}</p>
          <HeaderOverrideEditor
            :rows="headerOverrideRows"
            :platform="form.platform"
            @update:rows="headerOverrideRows = $event"
          />
        </div>
      </div>

      <!-- API Key input (only for apikey type, excluding Antigravity which has its own fields) -->
      <div v-if="form.type === 'apikey' && form.platform !== 'antigravity'" class="space-y-4">
        <ProviderConnectionFields v-if="getAdditionalProvider(form.platform)" :platform="form.platform" v-model="additionalConnection" />
        <GeminiCacheCapabilityFields v-if="form.platform === 'gemini'" v-model:enabled="geminiCacheEnabled" v-model:ttl="geminiCacheTTL" :base-url="apiKeyBaseUrl" :pool="poolModeEnabled" />
        <div v-if="!getAdditionalProvider(form.platform)">
          <label class="input-label">{{ t('admin.accounts.baseUrl') }}</label>
          <input
            v-model="apiKeyBaseUrl"
            type="text"
            class="input"
            @input="syncCNChatBaseUrl"
            :placeholder="
              getAdditionalProvider(form.platform)?.baseURL ?? (form.platform === 'openai'
                ? 'https://api.openai.com'
                : form.platform === 'gemini'
                  ? 'https://generativelanguage.googleapis.com'
                  : form.platform === 'grok'
                    ? 'https://api.x.ai/v1'
                    : form.platform === 'kimi'
                      ? 'https://api.moonshot.cn/v1'
                      : form.platform === 'zhipu'
                        ? 'https://open.bigmodel.cn/api/paas/v4'
                      : form.platform === 'deepseek'
                          ? cnApiMode === 'responses' ? 'https://api.deepseek.com' : 'https://api.deepseek.com/v1'
                      : form.platform === 'opencode_go'
                        ? 'https://opencode.ai/zen/go/v1'
                      : form.platform === 'minimax'
                        ? 'https://api.minimaxi.com/v1'
                      : form.platform === 'typesafe'
                        ? 'https://api.typesafe.ai'
                  : 'https://api.anthropic.com')
            "
          />
          <p class="input-hint">{{ baseUrlHint }}</p>
          <GrokBaseUrlPresets
            v-if="form.platform === 'grok'"
            class="mt-2"
            @select="apiKeyBaseUrl = $event"
          />
          <div v-if="cnBaseUrlPresets.length" class="mt-3">
            <p class="mb-2 text-xs font-medium text-gray-600 dark:text-gray-300">{{ t('admin.accounts.cnProviders.presets') }}</p>
            <div class="grid gap-2 sm:grid-cols-2">
              <button
                v-for="preset in cnBaseUrlPresets"
                :key="preset.url"
                type="button"
                :data-testid="`cn-base-url-${preset.key}`"
                class="rounded-lg border px-3 py-2 text-left transition-colors"
                :class="apiKeyBaseUrl === preset.url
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
        <div>
          <label class="input-label">{{ t('admin.accounts.apiKeyRequired') }}</label>
          <input
            v-model="apiKeyValue"
            type="password"
            required
            class="input font-mono"
            :placeholder="
              form.platform === 'openai'
                ? 'sk-proj-...'
                : form.platform === 'gemini'
                  ? 'AIza...'
                  : form.platform === 'grok'
                    ? 'xai-...'
                    : form.platform === 'kimi'
                      ? 'sk-...'
                      : form.platform === 'zhipu'
                        ? 'id.secret'
                        : form.platform === 'deepseek'
                          ? 'sk-...'
                        : form.platform === 'opencode_go'
                          ? 'sk-...'
                        : form.platform === 'typesafe'
                          ? 'ts-...'
                        : form.platform === 'minimax'
                          ? 'sk-...'
                  : getAdditionalProvider(form.platform) ? t('admin.accounts.apiKeyRequired') : 'sk-ant-...'
            "
          />
          <p class="input-hint">{{ apiKeyHint }}</p>
        </div>

        <div v-if="form.platform !== 'typesafe' && !getAdditionalProvider(form.platform)" class="flex flex-col gap-3 border-t border-gray-200 pt-4 dark:border-dark-600 sm:flex-row sm:items-center sm:justify-between">
          <div class="min-w-0">
            <label class="input-label mb-0">{{ t('admin.accounts.upstreamBilling.autoProbe') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.upstreamBilling.autoProbeHint') }}
            </p>
          </div>
          <button
            type="button"
            data-testid="upstream-billing-auto-probe"
            :aria-label="t('admin.accounts.upstreamBilling.autoProbe')"
            :class="[
              'relative inline-flex h-6 w-11 flex-none rounded-full border-2 border-transparent transition-colors focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              upstreamBillingAutoProbeEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
            @click="upstreamBillingAutoProbeEnabled = !upstreamBillingAutoProbeEnabled"
          >
            <span :class="['pointer-events-none inline-block h-5 w-5 rounded-full bg-white shadow transition-transform', upstreamBillingAutoProbeEnabled ? 'translate-x-5' : 'translate-x-0']" />
          </button>
        </div>

        <div
          v-if="form.platform === 'anthropic' && accountCategory === 'apikey'"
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

        <!-- Gemini API Key tier selection -->
        <div v-if="form.platform === 'gemini' && isOfficialGeminiBaseURL(apiKeyBaseUrl)">
          <label class="input-label">{{ t('admin.accounts.gemini.tier.label') }}</label>
          <select v-model="geminiTierAIStudio" class="input">
            <option value="aistudio_free">{{ t('admin.accounts.gemini.tier.aiStudio.free') }}</option>
            <option value="aistudio_paid">{{ t('admin.accounts.gemini.tier.aiStudio.paid') }}</option>
          </select>
          <p class="input-hint">{{ t('admin.accounts.gemini.tier.aiStudioHint') }}</p>
        </div>

        <!-- Model Restriction Section (Antigravity 已在上层条件排除) -->
        <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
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
              <ModelWhitelistSelector
                v-model="allowedModels"
                :platform="form.platform"
                :sync-active="show"
                :sync-credentials="syncPreviewCredentials"
                :sync-preview-error="syncPreviewError"
              />
              <p class="text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.selectedModels', { count: allowedModels.length }) }}
                <span v-if="allowedModels.length === 0">{{
                  t(form.platform === 'typesafe' || form.platform === 'ollama_cloud'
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
              data-testid="pool-mode-toggle"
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
          <div v-if="poolModeEnabled && form.platform === 'openai'" class="mt-3 rounded-lg bg-gray-50 p-3 dark:bg-dark-700/60">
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
            v-if="poolModeEnabled && form.platform === 'openai' && upstreamConcurrencyRaceEnabled"
            v-model="upstreamConcurrencyRaceRules"
            v-model:transport-enabled="upstreamConcurrencyRaceTransportEnabled"
            v-model:transport-retry-count="upstreamConcurrencyRaceTransportRetryCount"
            :total="upstreamConcurrencyRaceRetryCount"
          />
          <PoolModeRetryConditions
            v-else-if="poolModeEnabled && form.platform === 'openai'"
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

      <!-- Bedrock credentials (only for Anthropic Bedrock type) -->
      <div v-if="form.platform === 'anthropic' && accountCategory === 'bedrock'" class="space-y-4">
        <!-- Auth Mode Radio -->
        <div>
          <label class="input-label">{{ t('admin.accounts.bedrockAuthMode') }}</label>
          <div class="mt-2 flex gap-4">
            <label class="flex cursor-pointer items-center">
              <input
                v-model="bedrockAuthMode"
                type="radio"
                value="sigv4"
                class="mr-2 text-primary-600 focus:ring-primary-500"
              />
              <span class="text-sm text-gray-700 dark:text-gray-300">{{ t('admin.accounts.bedrockAuthModeSigv4') }}</span>
            </label>
            <label class="flex cursor-pointer items-center">
              <input
                v-model="bedrockAuthMode"
                type="radio"
                value="apikey"
                class="mr-2 text-primary-600 focus:ring-primary-500"
              />
              <span class="text-sm text-gray-700 dark:text-gray-300">{{ t('admin.accounts.bedrockAuthModeApikey') }}</span>
            </label>
          </div>
        </div>

        <!-- SigV4 fields -->
        <template v-if="bedrockAuthMode === 'sigv4'">
          <div>
            <label class="input-label">{{ t('admin.accounts.bedrockAccessKeyId') }}</label>
            <input
              v-model="bedrockAccessKeyId"
              type="text"
              required
              class="input font-mono"
              placeholder="AKIA..."
            />
          </div>
          <div>
            <label class="input-label">{{ t('admin.accounts.bedrockSecretAccessKey') }}</label>
            <input
              v-model="bedrockSecretAccessKey"
              type="password"
              required
              class="input font-mono"
            />
          </div>
          <div>
            <label class="input-label">{{ t('admin.accounts.bedrockSessionToken') }}</label>
            <input
              v-model="bedrockSessionToken"
              type="password"
              class="input font-mono"
            />
            <p class="input-hint">{{ t('admin.accounts.bedrockSessionTokenHint') }}</p>
          </div>
        </template>

        <!-- API Key field -->
        <div v-if="bedrockAuthMode === 'apikey'">
          <label class="input-label">{{ t('admin.accounts.bedrockApiKeyInput') }}</label>
          <input
            v-model="bedrockApiKeyValue"
            type="password"
            required
            class="input font-mono"
          />
        </div>

        <!-- Shared: Region -->
        <div>
          <label class="input-label">{{ t('admin.accounts.bedrockRegion') }}</label>
          <select v-model="bedrockRegion" class="input">
            <optgroup label="US">
              <option value="us-east-1">us-east-1 (N. Virginia)</option>
              <option value="us-east-2">us-east-2 (Ohio)</option>
              <option value="us-west-1">us-west-1 (N. California)</option>
              <option value="us-west-2">us-west-2 (Oregon)</option>
              <option value="us-gov-east-1">us-gov-east-1 (GovCloud US-East)</option>
              <option value="us-gov-west-1">us-gov-west-1 (GovCloud US-West)</option>
            </optgroup>
            <optgroup label="Europe">
              <option value="eu-west-1">eu-west-1 (Ireland)</option>
              <option value="eu-west-2">eu-west-2 (London)</option>
              <option value="eu-west-3">eu-west-3 (Paris)</option>
              <option value="eu-central-1">eu-central-1 (Frankfurt)</option>
              <option value="eu-central-2">eu-central-2 (Zurich)</option>
              <option value="eu-south-1">eu-south-1 (Milan)</option>
              <option value="eu-south-2">eu-south-2 (Spain)</option>
              <option value="eu-north-1">eu-north-1 (Stockholm)</option>
            </optgroup>
            <optgroup label="Asia Pacific">
              <option value="ap-northeast-1">ap-northeast-1 (Tokyo)</option>
              <option value="ap-northeast-2">ap-northeast-2 (Seoul)</option>
              <option value="ap-northeast-3">ap-northeast-3 (Osaka)</option>
              <option value="ap-south-1">ap-south-1 (Mumbai)</option>
              <option value="ap-south-2">ap-south-2 (Hyderabad)</option>
              <option value="ap-southeast-1">ap-southeast-1 (Singapore)</option>
              <option value="ap-southeast-2">ap-southeast-2 (Sydney)</option>
            </optgroup>
            <optgroup label="Canada">
              <option value="ca-central-1">ca-central-1 (Canada)</option>
            </optgroup>
            <optgroup label="South America">
              <option value="sa-east-1">sa-east-1 (São Paulo)</option>
            </optgroup>
          </select>
          <p class="input-hint">{{ t('admin.accounts.bedrockRegionHint') }}</p>
        </div>

        <!-- Shared: Force Global -->
        <div>
          <label class="flex items-center gap-2 cursor-pointer">
            <input
              v-model="bedrockForceGlobal"
              type="checkbox"
              class="rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500"
            />
            <span class="text-sm text-gray-700 dark:text-gray-300">{{ t('admin.accounts.bedrockForceGlobal') }}</span>
          </label>
          <p class="input-hint mt-1">{{ t('admin.accounts.bedrockForceGlobalHint') }}</p>
        </div>

        <!-- Model Restriction Section for Bedrock -->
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
            <ModelWhitelistSelector
              v-model="allowedModels"
              platform="anthropic"
              :sync-active="show"
              :sync-credentials="syncPreviewCredentials"
              :sync-preview-error="syncPreviewError"
            />
            <p class="text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.selectedModels', { count: allowedModels.length }) }}
              <span v-if="allowedModels.length === 0">{{ t('admin.accounts.supportsAllModels') }}</span>
            </p>
          </div>

          <!-- Mapping Mode -->
          <div v-else class="space-y-3">
            <div v-for="(mapping, index) in modelMappings" :key="index" class="flex items-center gap-2">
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
                @click="addPresetMapping(preset.from, preset.to)"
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
              data-testid="pool-mode-toggle"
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

      <!-- 配额控制 (Anthropic apikey/bedrock: 配额限制 + 亲和) -->
      <div
        v-if="form.platform === 'anthropic' && (form.type === 'apikey' || form.type === 'bedrock')"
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
          :dailyResetMode="editDailyResetMode"
          :dailyResetHour="editDailyResetHour"
          :weeklyResetMode="editWeeklyResetMode"
          :weeklyResetDay="editWeeklyResetDay"
          :weeklyResetHour="editWeeklyResetHour"
          :resetTimezone="editResetTimezone"
          @update:totalLimit="editQuotaLimit = $event"
          @update:dailyLimit="editQuotaDailyLimit = $event"
          @update:weeklyLimit="editQuotaWeeklyLimit = $event"
          @update:quotaNotifyDailyEnabled="quotaNotifyState.daily.enabled = $event"
          @update:quotaNotifyDailyThreshold="quotaNotifyState.daily.threshold = $event"
          @update:quotaNotifyDailyThresholdType="quotaNotifyState.daily.thresholdType = $event"
          @update:quotaNotifyWeeklyEnabled="quotaNotifyState.weekly.enabled = $event"
          @update:quotaNotifyWeeklyThreshold="quotaNotifyState.weekly.threshold = $event"
          @update:quotaNotifyWeeklyThresholdType="quotaNotifyState.weekly.thresholdType = $event"
          @update:quotaNotifyTotalEnabled="quotaNotifyState.total.enabled = $event"
          @update:quotaNotifyTotalThreshold="quotaNotifyState.total.threshold = $event"
          @update:quotaNotifyTotalThresholdType="quotaNotifyState.total.thresholdType = $event"
          @update:dailyResetMode="editDailyResetMode = $event"
          @update:dailyResetHour="editDailyResetHour = $event"
          @update:weeklyResetMode="editWeeklyResetMode = $event"
          @update:weeklyResetDay="editWeeklyResetDay = $event"
          @update:weeklyResetHour="editWeeklyResetHour = $event"
          @update:resetTimezone="editResetTimezone = $event"
        />
      </div>

      <!-- 配额控制 (非 Anthropic apikey/bedrock) -->
      <div
        v-else-if="supportsAccountQuota(form)"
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
          :dailyResetMode="editDailyResetMode"
          :dailyResetHour="editDailyResetHour"
          :weeklyResetMode="editWeeklyResetMode"
          :weeklyResetDay="editWeeklyResetDay"
          :weeklyResetHour="editWeeklyResetHour"
          :resetTimezone="editResetTimezone"
          @update:totalLimit="editQuotaLimit = $event"
          @update:dailyLimit="editQuotaDailyLimit = $event"
          @update:weeklyLimit="editQuotaWeeklyLimit = $event"
          @update:quotaNotifyDailyEnabled="quotaNotifyState.daily.enabled = $event"
          @update:quotaNotifyDailyThreshold="quotaNotifyState.daily.threshold = $event"
          @update:quotaNotifyDailyThresholdType="quotaNotifyState.daily.thresholdType = $event"
          @update:quotaNotifyWeeklyEnabled="quotaNotifyState.weekly.enabled = $event"
          @update:quotaNotifyWeeklyThreshold="quotaNotifyState.weekly.threshold = $event"
          @update:quotaNotifyWeeklyThresholdType="quotaNotifyState.weekly.thresholdType = $event"
          @update:quotaNotifyTotalEnabled="quotaNotifyState.total.enabled = $event"
          @update:quotaNotifyTotalThreshold="quotaNotifyState.total.threshold = $event"
          @update:quotaNotifyTotalThresholdType="quotaNotifyState.total.thresholdType = $event"
          @update:dailyResetMode="editDailyResetMode = $event"
          @update:dailyResetHour="editDailyResetHour = $event"
          @update:weeklyResetMode="editWeeklyResetMode = $event"
          @update:weeklyResetDay="editWeeklyResetDay = $event"
          @update:weeklyResetHour="editWeeklyResetHour = $event"
          @update:resetTimezone="editResetTimezone = $event"
        />
      </div>

      <!-- OpenAI OAuth Model Mapping (OAuth 类型没有 apikey 容器，需要独立的模型映射区域) -->
      <div
        v-if="isOpenAIOAuthCreate"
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
            <ModelWhitelistSelector
              v-model="allowedModels"
              :platform="form.platform"
              :sync-active="show"
              :sync-credentials="syncPreviewCredentials"
              :sync-preview-error="syncPreviewError"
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
        v-if="form.platform === 'anthropic' || form.platform === 'antigravity'"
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

      <!-- 配额控制 (Anthropic OAuth/SetupToken: 亲和 + 窗口费用 + 会话 + RPM 等) -->
      <div
        v-if="form.platform === 'anthropic' && accountCategory === 'oauth-based'"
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

      <div>
        <div class="mb-1 flex items-center gap-2">
          <label class="input-label mb-0">{{ t('admin.accounts.proxy') }}</label>
          <ProxyAdBanner />
        </div>
        <ProxySelector v-model="form.proxy_id" :proxies="proxies" />
      </div>

      <div v-if="canSyncUpstreamGroup && upstreamBillingAutoProbeEnabled" class="flex items-start justify-between gap-4 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
        <div>
          <p class="input-label mb-0">{{ t('admin.accounts.upstreamBilling.autoSyncGroup') }}</p>
          <p class="input-hint">{{ t('admin.accounts.upstreamBilling.autoSyncGroupHint') }}</p>
        </div>
        <Toggle v-model="upstreamGroupSyncEnabled" :aria-label="t('admin.accounts.upstreamBilling.autoSyncGroup')" />
      </div>

      <UpstreamRequestIdHeaderField v-model="upstreamRequestIdHeader" :platform="form.platform" :type="form.type" />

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
          <input v-model.number="form.rate_multiplier" type="number" min="0" step="0.001" class="input" />
          <p class="input-hint">{{ t('admin.accounts.billingRateMultiplierHint') }}</p>
        </div>
      </div>
      <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <label class="input-label">{{ t('admin.accounts.expiresAt') }}</label>
        <input v-model="expiresAtInput" type="datetime-local" class="input" />
        <p class="input-hint">{{ t('admin.accounts.expiresAtHint') }}</p>
      </div>

      <div
        v-if="form.platform === 'openai' && isOpenAIRequestPathCreate"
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
            @click="toggleOpenAILongContextBilling"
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
        v-if="isOpenAIAPIKeyCreate"
        v-model="openAIRelayServiceTier"
        :disabled="!isCustomOpenAIBaseUrl(apiKeyBaseUrl)"
      />
      <div v-if="isOpenAIRequestPathCreate" class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-600">
        <label v-if="isOpenAIOAuthCreate" class="flex items-start gap-3">
          <input v-model="openaiFlattenNamespacesEnabled" type="checkbox" class="mt-1 rounded border-gray-300 text-primary-600 focus:ring-primary-500" data-testid="openai-flatten-namespaces" />
          <span class="text-sm">
            {{ t('admin.accounts.openai.flattenNamespaces') }}
            <span class="mt-1 block text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.flattenNamespacesDesc') }}</span>
          </span>
        </label>
        <label v-if="isOpenAIAPIKeyCreate" class="flex items-start gap-3">
          <input v-model="openAIImagesURLToBase64Enabled" type="checkbox" class="mt-1 rounded border-gray-300 text-primary-600 focus:ring-primary-500" data-testid="openai-images-url-to-base64" />
          <span class="text-sm">
            {{ t('admin.accounts.openai.imagesUrlToB64Json') }}
            <span class="mt-1 block text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.imagesUrlToB64JsonDesc') }}</span>
          </span>
        </label>
      </div>

      <OpenAIImageSizeTiersField v-if="form.platform === 'openai'" v-model="openAIImageSizeTiers" class="border-t border-gray-200 pt-4 dark:border-dark-600" />

      <!-- OpenAI 自动透传开关（OAuth/API Key） -->
      <div
        v-if="form.platform === 'openai'"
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

        <label v-if="openaiPassthroughEnabled && !imagePoolModeEnabled" class="mt-3 flex items-start gap-3">
          <input v-model="openaiPassthroughModelFilterEnabled" type="checkbox" class="mt-1 rounded border-gray-300 text-primary-600 focus:ring-primary-500" data-testid="openai-passthrough-model-filter" />
          <span class="text-sm">
            {{ t('admin.accounts.openai.passthroughModelFilter') }}
            <span class="mt-1 block text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.passthroughModelFilterDesc') }}</span>
          </span>
        </label>

        <div
          v-if="isOpenAIRequestPathCreate && openaiPassthroughEnabled"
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

      <!-- OpenAI WS Mode 三态（off/ctx_pool/passthrough） -->
      <div
        v-if="isOpenAIRequestPathCreate"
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
            <Select v-model="openaiResponsesWebSocketV2Mode" :options="openAIWSModeOptions" />
          </div>
        </div>
        <div v-if="isOpenAIOAuthCreate" class="flex items-center justify-between">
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
        <div v-if="isOpenAIOAuthCreate" class="flex items-center justify-between">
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
        <div v-if="isOpenAIOAuthCreate" class="flex items-center justify-between">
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
          v-if="isOpenAIOAuthCreate"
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

      <!-- Anthropic API Key 自动透传开关 -->
      <div
        v-if="form.platform === 'anthropic' && accountCategory === 'apikey'"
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
        v-if="form.platform === 'anthropic' && accountCategory === 'apikey'"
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

      <!-- Anthropic API Key: Web Search Emulation (hidden when global disabled) -->
      <div
        v-if="form.platform === 'anthropic' && accountCategory === 'apikey' && webSearchGlobalEnabled"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.anthropic.webSearchEmulation') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.anthropic.webSearchEmulationDesc') }}
            </p>
          </div>
          <select v-model="webSearchEmulationMode" class="input w-24 text-sm">
            <option value="default">{{ t('admin.accounts.anthropic.webSearchDefault') }}</option>
            <option value="enabled">{{ t('admin.accounts.anthropic.webSearchEnabled') }}</option>
            <option value="disabled">{{ t('admin.accounts.anthropic.webSearchDisabled') }}</option>
          </select>
        </div>
      </div>

      <!-- OpenAI OAuth Codex 官方客户端限制开关 -->
      <div
        v-if="isOpenAIOAuthCreate"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="mb-4 rounded-lg border border-indigo-100 bg-indigo-50/60 p-4 dark:border-indigo-900/50 dark:bg-indigo-950/20">
          <div class="flex flex-wrap items-start justify-between gap-3">
            <div class="min-w-0 flex-1">
              <label class="input-label mb-0">{{ t('admin.accounts.openai.codexVideoReadBridge') }}</label>
              <p class="mt-1 text-xs leading-5 text-gray-600 dark:text-gray-300">{{ t('admin.accounts.openai.codexVideoReadBridgeDesc') }}</p>
            </div>
            <div class="w-full sm:w-52">
              <Select v-model="codexVideoReadBridgeMode" data-testid="create-codex-video-read-bridge-select" :options="codexVideoReadBridgeModeOptions" />
            </div>
          </div>
        </div>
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

      <!-- OpenAI OAuth / Setup Token account-level Codex fingerprint convergence -->
      <div v-if="isOpenAIOAuthLikeCreate" class="border-t border-gray-200 pt-4 dark:border-dark-600">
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

      <div v-if="isOpenAIOAuthLikeCreate" class="flex items-start justify-between gap-4 border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="min-w-0">
          <p class="input-label mb-0">{{ t('admin.accounts.openai.codexCompression') }}</p>
          <p class="mt-1 text-xs leading-relaxed text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.codexCompressionDesc') }}</p>
        </div>
        <Toggle v-model="codexRequestCompression" :aria-label="t('admin.accounts.openai.codexCompression')" />
      </div>

      <!-- OpenAI OAuth / Setup Token subscription tier manual override -->
      <div v-if="isOpenAIOAuthLikeCreate" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="flex items-center justify-between gap-4">
          <div class="min-w-0">
            <label class="input-label mb-0">订阅档位（默认自动识别）</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">默认自动识别，无需手动选择；也可手动指定，刷新或 429 返回真实档位时会同步更新。</p>
          </div>
          <div class="w-44 flex-shrink-0">
            <OpenAIPlanTypeSelect v-model="createPlanType" />
          </div>
        </div>
      </div>

      <!-- OpenAI Compact 能力配置 -->
      <div
        v-if="isOpenAIRequestPathCreate"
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
        <div>
          <label class="input-label">{{ t('admin.accounts.openai.compactModelMapping') }}</label>
          <p class="input-hint">{{ t('admin.accounts.openai.compactModelMappingDesc') }}</p>
          <div v-if="openAICompactModelMappings.length > 0" class="mb-3 space-y-2">
            <div
              v-for="(mapping, index) in openAICompactModelMappings"
              :key="getOpenAICompactModelMappingKey(mapping)"
              class="flex items-center gap-2"
            >
              <input v-model="mapping.from" type="text" class="input flex-1" :placeholder="t('admin.accounts.fromModel')" />
              <span class="text-gray-400">→</span>
              <input v-model="mapping.to" type="text" class="input flex-1" :placeholder="t('admin.accounts.toModel')" />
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

      <!-- OpenAI APIKey Responses API support mode -->
      <div
        v-if="isOpenAIAPIKeyCreate"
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
        <p
          v-if="!openAITextGenerationCapabilityEnabled"
          class="rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:bg-amber-900/20 dark:text-amber-300"
          data-testid="openai-responses-mode-not-applicable"
        >
          {{ t('admin.accounts.openai.responsesModeTextDisabledHint') }}
        </p>
        <div>
          <label for="openai-image-input-models-create" class="input-label">{{ t('admin.accounts.openai.imageInputModels') }}</label>
          <textarea
            id="openai-image-input-models-create"
            v-model="openAIImageInputModels"
            class="input w-full resize-y font-mono text-sm"
            rows="2"
            spellcheck="false"
            aria-describedby="openai-image-input-models-create-hint"
          />
          <p id="openai-image-input-models-create-hint" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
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

      <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <!-- Mixed Scheduling (only for antigravity accounts) -->
        <div v-if="form.platform === 'antigravity'" class="flex items-center gap-2">
          <label class="flex cursor-pointer items-center gap-2">
            <input
              type="checkbox"
              v-model="mixedScheduling"
              class="h-4 w-4 rounded border-gray-300 text-primary-500 focus:ring-primary-500 dark:border-dark-500"
            />
            <span class="text-sm font-medium text-gray-700 dark:text-gray-300">
              {{ t('admin.accounts.mixedScheduling') }}
            </span>
          </label>
          <div class="group relative">
            <span
              class="inline-flex h-4 w-4 cursor-help items-center justify-center rounded-full bg-gray-200 text-xs text-gray-500 hover:bg-gray-300 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500"
            >
              ?
            </span>
            <!-- Tooltip（向下显示避免被弹窗裁剪） -->
            <div
              class="pointer-events-none absolute left-0 top-full z-[100] mt-1.5 w-72 rounded bg-gray-900 px-3 py-2 text-xs text-white opacity-0 transition-opacity group-hover:opacity-100 dark:bg-gray-700"
            >
              {{ t('admin.accounts.mixedSchedulingTooltip') }}
              <div
                class="absolute bottom-full left-3 border-4 border-transparent border-b-gray-900 dark:border-b-gray-700"
              ></div>
            </div>
          </div>
        </div>
        <div v-if="form.platform === 'antigravity'" class="mt-3 flex items-center gap-2">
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
          <div class="group relative">
            <span
              class="inline-flex h-4 w-4 cursor-help items-center justify-center rounded-full bg-gray-200 text-xs text-gray-500 hover:bg-gray-300 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500"
            >
              ?
            </span>
            <div
              class="pointer-events-none absolute left-0 top-full z-[100] mt-1.5 w-72 rounded bg-gray-900 px-3 py-2 text-xs text-white opacity-0 transition-opacity group-hover:opacity-100 dark:bg-gray-700"
            >
              {{ t('admin.accounts.allowOveragesTooltip') }}
              <div
                class="absolute bottom-full left-3 border-4 border-transparent border-b-gray-900 dark:border-b-gray-700"
              ></div>
            </div>
          </div>
        </div>

        <!-- Group Selection - 仅标准模式显示 -->
        <GroupSelector
          v-if="!authStore.isSimpleMode"
          v-model="form.group_ids"
          :groups="groups"
          :platform="form.platform"
          :mixed-scheduling="mixedScheduling"
          data-tour="account-form-groups"
        />
      </div>

      <fieldset v-if="form.platform === 'openai' && (accountCategory === 'apikey' || accountCategory === 'oauth-based')"
        class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
        <legend class="px-1 text-sm font-medium text-gray-800 dark:text-gray-200">{{ t('admin.accounts.createQuotaThresholdTitle') }}</legend>
        <div class="grid gap-3 sm:grid-cols-2">
          <label class="space-y-1 text-sm">
            <span>{{ t('admin.accounts.autoPause5hThreshold') }}</span>
            <input v-model.number="newOpenAIQuotaThreshold5h" class="input" type="number" min="0" max="100" step="0.1" />
          </label>
          <label class="space-y-1 text-sm">
            <span>{{ t('admin.accounts.autoPause7dThreshold') }}</span>
            <input v-model.number="newOpenAIQuotaThreshold7d" class="input" type="number" min="0" max="100" step="0.1" />
          </label>
        </div>
        <p class="mt-2 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.autoPauseThresholdHint') }}</p>
      </fieldset>
    </form>

    <!-- Step 2: OAuth Authorization -->
    <div v-else class="space-y-5">
      <OAuthAuthorizationFlow
        ref="oauthFlowRef"
        :add-method="form.platform === 'anthropic' ? addMethod : 'oauth'"
        :auth-url="currentAuthUrl"
        :session-id="currentSessionId"
        :loading="currentOAuthLoading"
        :error="currentOAuthError"
        :show-help="form.platform === 'anthropic'"
        :show-proxy-warning="form.platform !== 'openai' && !!form.proxy_id"
        :allow-multiple="form.platform === 'anthropic'"
        :show-cookie-option="form.platform === 'anthropic'"
        :show-refresh-token-option="form.platform === 'openai' || form.platform === 'antigravity' || form.platform === 'grok'"
        :show-mobile-refresh-token-option="form.platform === 'openai'"
        :show-device-code-option="form.platform === 'openai'"
        :show-session-token-option="false"
        :show-access-token-option="false"
        :show-codex-pat-option="form.platform === 'openai'"
        :show-codex-session-import-option="form.platform === 'openai'"
        :show-agent-identity-option="form.platform === 'openai'"
        :device-user-code="openaiOAuth.deviceUserCode.value"
        :device-verification-url="openaiOAuth.deviceVerificationUrl.value"
        :device-expires-in="openaiOAuth.deviceExpiresIn.value"
        :platform="form.platform"
        :show-project-id="geminiOAuthType === 'code_assist'"
        @generate-url="handleGenerateUrl"
        @cookie-auth="handleCookieAuth"
        @validate-refresh-token="handleValidateRefreshToken"
        @validate-mobile-refresh-token="handleOpenAIValidateMobileRT"
        @start-device-auth="handleOpenAIStartDeviceAuth"
        @validate-session-token="handleValidateSessionToken"
        @import-codex-pat="handleOpenAIImportCodexPAT"
        @import-codex-session="handleOpenAIImportCodexSession"
      />

    </div>

    <template #footer>
      <div v-if="step === 1" class="flex justify-end gap-3">
        <button @click="handleClose" type="button" class="btn btn-secondary">
          {{ t('common.cancel') }}
        </button>
        <button
          type="submit"
          form="create-account-form"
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
          {{
            isOAuthFlow
              ? t('common.next')
              : submitting
                ? t('admin.accounts.creating')
                : t('common.create')
          }}
        </button>
      </div>
      <div v-else class="flex justify-between gap-3">
        <button type="button" class="btn btn-secondary" @click="goBackToBasicInfo">
          {{ t('common.back') }}
        </button>
        <button
          v-if="isManualInputMethod"
          type="button"
          :disabled="!canExchangeCode"
          class="btn btn-primary"
          @click="handleExchangeCode"
        >
          <svg
            v-if="currentOAuthLoading"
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
          {{
            currentOAuthLoading
              ? t('admin.accounts.oauth.verifying')
              : t('admin.accounts.oauth.completeAuth')
          }}
        </button>
      </div>
    </template>
  </BaseDialog>

  <!-- Gemini Help Dialog -->
  <BaseDialog
    :show="showGeminiHelpDialog"
    :title="t('admin.accounts.gemini.helpDialog.title')"
    @close="showGeminiHelpDialog = false"
    max-width="max-w-3xl"
  >
    <div class="space-y-6">
      <!-- Setup Guide Section -->
      <div>
        <h3 class="mb-3 text-sm font-semibold text-gray-900 dark:text-white">
          {{ t('admin.accounts.gemini.setupGuide.title') }}
        </h3>
        <div class="space-y-4">
          <div>
            <p class="mb-2 text-sm font-medium text-gray-700 dark:text-gray-300">
              {{ t('admin.accounts.gemini.setupGuide.checklistTitle') }}
            </p>
            <ul class="list-inside list-disc space-y-1 text-sm text-gray-600 dark:text-gray-400">
              <li>{{ t('admin.accounts.gemini.setupGuide.checklistItems.usIp') }}</li>
              <li>{{ t('admin.accounts.gemini.setupGuide.checklistItems.age') }}</li>
            </ul>
          </div>
          <div>
            <p class="mb-2 text-sm font-medium text-gray-700 dark:text-gray-300">
              {{ t('admin.accounts.gemini.setupGuide.activationTitle') }}
            </p>
            <ul class="list-inside list-disc space-y-1 text-sm text-gray-600 dark:text-gray-400">
              <li>{{ t('admin.accounts.gemini.setupGuide.activationItems.geminiWeb') }}</li>
              <li>{{ t('admin.accounts.gemini.setupGuide.activationItems.gcpProject') }}</li>
            </ul>
            <div class="mt-2 flex flex-wrap gap-2">
              <a
                href="https://policies.google.com/terms"
                target="_blank"
                rel="noreferrer"
                class="text-sm text-blue-600 hover:underline dark:text-blue-400"
              >
                {{ t('admin.accounts.gemini.setupGuide.links.countryCheck') }}
              </a>
              <span class="text-gray-400">·</span>
              <a
                href="https://policies.google.com/country-association-form"
                target="_blank"
                rel="noreferrer"
                class="text-sm text-blue-600 hover:underline dark:text-blue-400"
              >
                修改归属地
              </a>
              <span class="text-gray-400">·</span>
              <a
                href="https://gemini.google.com/gems/create?hl=en-US&pli=1"
                target="_blank"
                rel="noreferrer"
                class="text-sm text-blue-600 hover:underline dark:text-blue-400"
              >
                {{ t('admin.accounts.gemini.setupGuide.links.geminiWebActivation') }}
              </a>
              <span class="text-gray-400">·</span>
              <a
                href="https://console.cloud.google.com"
                target="_blank"
                rel="noreferrer"
                class="text-sm text-blue-600 hover:underline dark:text-blue-400"
              >
                {{ t('admin.accounts.gemini.setupGuide.links.gcpProject') }}
              </a>
            </div>
          </div>
        </div>
      </div>

      <!-- Quota Policy Section -->
      <div class="border-t border-gray-200 pt-6 dark:border-dark-600">
        <h3 class="mb-3 text-sm font-semibold text-gray-900 dark:text-white">
          {{ t('admin.accounts.gemini.quotaPolicy.title') }}
        </h3>
        <p class="mb-4 text-xs text-amber-600 dark:text-amber-400">
          {{ t('admin.accounts.gemini.quotaPolicy.note') }}
        </p>
        <div class="overflow-x-auto">
          <table class="w-full text-xs">
            <thead class="bg-gray-50 dark:bg-dark-600">
              <tr>
                <th class="px-3 py-2 text-left font-medium text-gray-700 dark:text-gray-300">
                  {{ t('admin.accounts.gemini.quotaPolicy.columns.channel') }}
                </th>
                <th class="px-3 py-2 text-left font-medium text-gray-700 dark:text-gray-300">
                  {{ t('admin.accounts.gemini.quotaPolicy.columns.account') }}
                </th>
                <th class="px-3 py-2 text-left font-medium text-gray-700 dark:text-gray-300">
                  {{ t('admin.accounts.gemini.quotaPolicy.columns.limits') }}
                </th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-200 dark:divide-dark-600">
              <tr>
                <td class="px-3 py-2 text-gray-900 dark:text-white">
                  {{ t('admin.accounts.gemini.quotaPolicy.rows.googleOne.channel') }}
                </td>
                <td class="px-3 py-2 text-gray-600 dark:text-gray-400">Free</td>
                <td class="px-3 py-2 text-gray-600 dark:text-gray-400">
                  {{ t('admin.accounts.gemini.quotaPolicy.rows.googleOne.limitsFree') }}
                </td>
              </tr>
              <tr>
                <td class="px-3 py-2 text-gray-900 dark:text-white"></td>
                <td class="px-3 py-2 text-gray-600 dark:text-gray-400">Pro</td>
                <td class="px-3 py-2 text-gray-600 dark:text-gray-400">
                  {{ t('admin.accounts.gemini.quotaPolicy.rows.googleOne.limitsPro') }}
                </td>
              </tr>
              <tr>
                <td class="px-3 py-2 text-gray-900 dark:text-white"></td>
                <td class="px-3 py-2 text-gray-600 dark:text-gray-400">Ultra</td>
                <td class="px-3 py-2 text-gray-600 dark:text-gray-400">
                  {{ t('admin.accounts.gemini.quotaPolicy.rows.googleOne.limitsUltra') }}
                </td>
              </tr>
              <tr>
                <td class="px-3 py-2 text-gray-900 dark:text-white">
                  {{ t('admin.accounts.gemini.quotaPolicy.rows.gcp.channel') }}
                </td>
                <td class="px-3 py-2 text-gray-600 dark:text-gray-400">Standard</td>
                <td class="px-3 py-2 text-gray-600 dark:text-gray-400">
                  {{ t('admin.accounts.gemini.quotaPolicy.rows.gcp.limitsStandard') }}
                </td>
              </tr>
              <tr>
                <td class="px-3 py-2 text-gray-900 dark:text-white"></td>
                <td class="px-3 py-2 text-gray-600 dark:text-gray-400">Enterprise</td>
                <td class="px-3 py-2 text-gray-600 dark:text-gray-400">
                  {{ t('admin.accounts.gemini.quotaPolicy.rows.gcp.limitsEnterprise') }}
                </td>
              </tr>
              <tr>
                <td class="px-3 py-2 text-gray-900 dark:text-white">
                  {{ t('admin.accounts.gemini.quotaPolicy.rows.aiStudio.channel') }}
                </td>
                <td class="px-3 py-2 text-gray-600 dark:text-gray-400">Free</td>
                <td class="px-3 py-2 text-gray-600 dark:text-gray-400">
                  {{ t('admin.accounts.gemini.quotaPolicy.rows.aiStudio.limitsFree') }}
                </td>
              </tr>
              <tr>
                <td class="px-3 py-2 text-gray-900 dark:text-white"></td>
                <td class="px-3 py-2 text-gray-600 dark:text-gray-400">Paid</td>
                <td class="px-3 py-2 text-gray-600 dark:text-gray-400">
                  {{ t('admin.accounts.gemini.quotaPolicy.rows.aiStudio.limitsPaid') }}
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div class="mt-4 flex flex-wrap gap-3">
          <a
            :href="geminiQuotaDocs.codeAssist"
            target="_blank"
            rel="noreferrer"
            class="text-sm text-blue-600 hover:underline dark:text-blue-400"
          >
            {{ t('admin.accounts.gemini.quotaPolicy.docs.codeAssist') }}
          </a>
          <a
            :href="geminiQuotaDocs.aiStudio"
            target="_blank"
            rel="noreferrer"
            class="text-sm text-blue-600 hover:underline dark:text-blue-400"
          >
            {{ t('admin.accounts.gemini.quotaPolicy.docs.aiStudio') }}
          </a>
          <a
            :href="geminiQuotaDocs.vertex"
            target="_blank"
            rel="noreferrer"
            class="text-sm text-blue-600 hover:underline dark:text-blue-400"
          >
            {{ t('admin.accounts.gemini.quotaPolicy.docs.vertex') }}
          </a>
        </div>
      </div>

      <!-- API Key Links Section -->
      <div class="border-t border-gray-200 pt-6 dark:border-dark-600">
        <h3 class="mb-3 text-sm font-semibold text-gray-900 dark:text-white">
          {{ t('admin.accounts.gemini.helpDialog.apiKeySection') }}
        </h3>
        <div class="flex flex-wrap gap-3">
          <a
            :href="geminiHelpLinks.apiKey"
            target="_blank"
            rel="noreferrer"
            class="text-sm text-blue-600 hover:underline dark:text-blue-400"
          >
            {{ t('admin.accounts.gemini.accountType.apiKeyLink') }}
          </a>
          <a
            :href="geminiHelpLinks.aiStudioPricing"
            target="_blank"
            rel="noreferrer"
            class="text-sm text-blue-600 hover:underline dark:text-blue-400"
          >
            {{ t('admin.accounts.gemini.accountType.quotaLink') }}
          </a>
        </div>
      </div>
    </div>

    <template #footer>
      <div class="flex justify-end">
        <button @click="showGeminiHelpDialog = false" type="button" class="btn btn-primary">
          {{ t('common.close') }}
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
import { additionalProviderOptions, getAdditionalProvider, applyProviderConnection, providerConnection } from '@/utils/additionalProviders'
import { platformTextClass } from '@/utils/platformColors'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import { supportsAccountQuota } from '@/utils/accountQuota'
import VertexAuthFields from './VertexAuthFields.vue'
import GeminiCacheCapabilityFields from './GeminiCacheCapabilityFields.vue'
import VideoRelayControl from './VideoRelayControl.vue'
import SeedanceControl from './SeedanceControl.vue'
import { ref, reactive, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import {
  claudeModels,
  getPresetMappingsByPlatform,
  getModelsByPlatform,
  commonErrorCodes,
  buildModelMappingObject,
  fetchAntigravityDefaultMappings,
  isValidWildcardPattern
} from '@/composables/useModelWhitelist'
import { useAuthStore } from '@/stores/auth'
import { adminAPI } from '@/api/admin'
import { useQuotaNotifyState } from '@/composables/useQuotaNotifyState'
import {
  useAccountOAuth,
  type AddMethod,
  type AuthInputMethod
} from '@/composables/useAccountOAuth'
import { useOpenAIOAuth } from '@/composables/useOpenAIOAuth'
import { useGeminiOAuth } from '@/composables/useGeminiOAuth'
import { useAntigravityOAuth } from '@/composables/useAntigravityOAuth'
import { useGrokOAuth } from '@/composables/useGrokOAuth'
import type {
  Proxy,
  AdminGroup,
  AccountPlatform,
  AccountType,
  CheckMixedChannelResponse,
  CreateAccountRequest,
  CodexSessionImportMessage,
  OpenAICompactMode,
  OpenAIResponsesMode,
  OpenAIEndpointCapability
} from '@/types'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Select from '@/components/common/Select.vue'
import OpenAIPlanTypeSelect from './OpenAIPlanTypeSelect.vue'
import HelpTooltip from '@/components/common/HelpTooltip.vue'
import Icon from '@/components/icons/Icon.vue'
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
import { extractSafeApiErrorMessage } from '@/utils/apiError'
import UpstreamRequestIdHeaderField from './UpstreamRequestIdHeaderField.vue'
import HeaderOverrideJsonTools from './HeaderOverrideJsonTools.vue'
import HeaderOverrideEditor from '@/components/account/HeaderOverrideEditor.vue'
import GrokBaseUrlPresets from '@/components/account/GrokBaseUrlPresets.vue'
import OpenAIImageSizeTiersField from './OpenAIImageSizeTiersField.vue'
import { applyOpenAIImageSizeTiersToExtra, readOpenAIImageSizeTiers } from './openaiImageSizeTiers'
import ProviderConnectionFields from '@/components/account/ProviderConnectionFields.vue'
import OpenCodeSettings from '@/components/account/OpenCodeSettings.vue'
import { openCodeBaseURL, validOpenCodeRules, type OpenCodeMode, type OpenCodeRule } from '@/utils/opencode'
import PoolModeRetryConditions from '@/components/account/PoolModeRetryConditions.vue'
import PoolModeRaceRetryConditions, { type PoolModeRaceRetryRule } from '@/components/account/PoolModeRaceRetryConditions.vue'
import {
	applyGrokOAuthBaseURL,
	applyHeaderOverride,
	applyInterceptWarmup,
	getHeaderOverrideTemplate,
	isHeaderOverrideCapable,
  isOfficialGeminiBaseURL,
	isValidHTTPBaseURL,
	validateHeaderOverrideRows,
  type HeaderOverrideRow
} from '@/components/account/credentialsBuilder'
import { formatDateTimeLocalInput, parseDateTimeLocalInput } from '@/utils/format'
import {
  type OpenAIApiKeyFirstTokenTimeoutStageConfig,
  type OpenAIApiKeyFirstTokenTimeoutStage,
  createDefaultOpenAIApiKeyFirstTokenTimeoutStageConfig,
  validateOpenAIApiKeyFirstTokenTimeoutStageConfig
} from '@/utils/openaiFirstTokenTimeoutStages'
import { createStableObjectKeyResolver } from '@/utils/stableObjectKey'
import { VERTEX_LOCATION_OPTIONS } from '@/constants/account'
import {
  OPENAI_WS_MODE_CTX_POOL,
  OPENAI_WS_MODE_HTTP_BRIDGE,
  OPENAI_WS_MODE_OFF,
  OPENAI_WS_MODE_PASSTHROUGH,
  isOpenAIWSModeEnabled,
  resolveOpenAIWSModeConcurrencyHintKey,
  type OpenAIWSMode
} from '@/utils/openaiWsMode'
import OAuthAuthorizationFlow from './OAuthAuthorizationFlow.vue'
import OpenAIApiKeyFirstTokenTimeoutStages from '@/components/account/OpenAIApiKeyFirstTokenTimeoutStages.vue'

// Type for exposed OAuthAuthorizationFlow component
// Note: defineExpose automatically unwraps refs, so we use the unwrapped types
interface OAuthFlowExposed {
  authCode: string
  oauthState: string
  projectId: string
  sessionKey: string
  refreshToken: string
  sessionToken: string
  codexSession: string
  inputMethod: AuthInputMethod
  reset: () => void
}

const { t } = useI18n()
const authStore = useAuthStore()

const oauthStepTitle = computed(() => {
  if (form.platform === 'openai') return t('admin.accounts.oauth.openai.title')
  if (form.platform === 'gemini') return t('admin.accounts.oauth.gemini.title')
  if (form.platform === 'antigravity') return t('admin.accounts.oauth.antigravity.title')
  if (form.platform === 'grok') return t('admin.accounts.oauth.grok.title')
  return t('admin.accounts.oauth.title')
})

// Platform-specific hints for API Key type
const baseUrlHint = computed(() => {
  if (getAdditionalProvider(form.platform)) return t('admin.accounts.additionalProviders.baseUrlHint')
  if (form.platform === 'openai') return t('admin.accounts.openai.baseUrlHint')
  if (form.platform === 'gemini') return t('admin.accounts.gemini.baseUrlHint')
  if (form.platform === 'grok') return ''
  if (isCNProvider.value) return t('admin.accounts.cnProviders.baseUrlHint')
  return t('admin.accounts.baseUrlHint')
})

const apiKeyHint = computed(() => {
  if (getAdditionalProvider(form.platform)) return t('admin.accounts.cnProviders.apiKeyHint')
  if (form.platform === 'openai') return t('admin.accounts.openai.apiKeyHint')
  if (form.platform === 'gemini') return t('admin.accounts.gemini.apiKeyHint')
  if (form.platform === 'grok') return ''
  if (isCNProvider.value) return t('admin.accounts.cnProviders.apiKeyHint')
  return t('admin.accounts.apiKeyHint')
})

interface Props {
  show: boolean
  proxies: Proxy[]
  groups: AdminGroup[]
  gatewayApiKeyFirstTokenTimeoutStages?: OpenAIApiKeyFirstTokenTimeoutStage[]
  gatewayOAuthFirstTokenTimeoutStages?: OpenAIApiKeyFirstTokenTimeoutStage[]
}

const props = defineProps<Props>()
const emit = defineEmits<{
  close: []
  created: []
}>()

const appStore = useAppStore()

const cloneFirstTokenStages = (stages?: OpenAIApiKeyFirstTokenTimeoutStage[]): OpenAIApiKeyFirstTokenTimeoutStageConfig => ({
  stages: (stages?.length ? stages : createDefaultOpenAIApiKeyFirstTokenTimeoutStageConfig().stages)
    .map((stage, index) => ({ ...stage, stage: index + 1 }))
})
const gatewayAPIKeyFirstTokenTimeoutStages = computed(() => cloneFirstTokenStages(props.gatewayApiKeyFirstTokenTimeoutStages))
const gatewayOAuthFirstTokenTimeoutStages = computed(() => cloneFirstTokenStages(props.gatewayOAuthFirstTokenTimeoutStages))

// OAuth composables
const oauth = useAccountOAuth() // For Anthropic OAuth
const openaiOAuth = useOpenAIOAuth() // For OpenAI OAuth
const geminiOAuth = useGeminiOAuth() // For Gemini OAuth
const antigravityOAuth = useAntigravityOAuth() // For Antigravity OAuth
const grokOAuth = useGrokOAuth() // For Grok OAuth

// Computed: current OAuth state for template binding
const currentAuthUrl = computed(() => {
  if (form.platform === 'openai') return openaiOAuth.authUrl.value
  if (form.platform === 'gemini') return geminiOAuth.authUrl.value
  if (form.platform === 'antigravity') return antigravityOAuth.authUrl.value
  if (form.platform === 'grok') return grokOAuth.authUrl.value
  return oauth.authUrl.value
})

const currentSessionId = computed(() => {
  if (form.platform === 'openai') return openaiOAuth.sessionId.value
  if (form.platform === 'gemini') return geminiOAuth.sessionId.value
  if (form.platform === 'antigravity') return antigravityOAuth.sessionId.value
  if (form.platform === 'grok') return grokOAuth.sessionId.value
  return oauth.sessionId.value
})

const currentOAuthLoading = computed(() => {
  if (form.platform === 'openai') return openaiOAuth.loading.value
  if (form.platform === 'gemini') return geminiOAuth.loading.value
  if (form.platform === 'antigravity') return antigravityOAuth.loading.value
  if (form.platform === 'grok') return grokOAuth.loading.value
  return oauth.loading.value
})

const currentOAuthError = computed(() => {
  if (form.platform === 'openai') return openaiOAuth.error.value
  if (form.platform === 'gemini') return geminiOAuth.error.value
  if (form.platform === 'antigravity') return antigravityOAuth.error.value
  if (form.platform === 'grok') return grokOAuth.error.value
  return oauth.error.value
})

// Refs
const oauthFlowRef = ref<OAuthFlowExposed | null>(null)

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
const step = ref(1)
const submitting = ref(false)
const accountCategory = ref<'oauth-based' | 'apikey' | 'bedrock' | 'service_account'>('oauth-based') // UI selection for account category
const addMethod = ref<AddMethod>('oauth') // For oauth-based: 'oauth' or 'setup-token'
const apiKeyBaseUrl = ref('https://api.anthropic.com')
const geminiCacheEnabled = ref(false)
const geminiCacheTTL = ref(86400)
const apiKeyValue = ref('')
type CNBillingMode = 'payg' | 'coding_plan'
type CNApiMode = 'adaptive' | 'chat_completions' | 'anthropic' | 'responses'
const cnBillingMode = ref<CNBillingMode>('payg')
const cnApiMode = ref<CNApiMode>('adaptive')
const openCodeMode = ref<OpenCodeMode>('go')
const openCodeRules = ref<OpenCodeRule[] | null>(null)
const additionalConnection = ref(providerConnection('command_code'))
const accountPlatformRows: ReadonlyArray<ReadonlyArray<{ value: AccountPlatform; label: string }>> = [
  [
    { value: 'anthropic', label: 'Anthropic' }, { value: 'openai', label: 'OpenAI' },
    { value: 'gemini', label: 'Gemini' }, { value: 'antigravity', label: 'Antigravity' },
    { value: 'grok', label: 'Grok' }, { value: 'typesafe', label: 'TypeSafe / Jev' }
  ],
  [
    { value: 'kimi', label: 'Kimi' }, { value: 'zhipu', label: 'Zhipu GLM' },
    { value: 'deepseek', label: 'DeepSeek' }, { value: 'minimax', label: 'MiniMax' }
  ],
  [{ value: 'opencode_go', label: 'OpenCode' }, ...additionalProviderOptions]
]
const platformColumns: Record<number, string> = {
  6: 'sm:grid-cols-3 lg:grid-cols-6',
  4: 'sm:grid-cols-4',
  3: 'sm:grid-cols-3'
}

function selectOpenCodeMode(mode: OpenCodeMode) {
  const oldDefault = openCodeBaseURL(openCodeMode.value, cnApiMode.value)
  openCodeMode.value = mode
  if (!apiKeyBaseUrl.value || apiKeyBaseUrl.value === oldDefault) apiKeyBaseUrl.value = openCodeBaseURL(mode, cnApiMode.value)
  for (const option of cnAdaptiveProtocolOptions.value) {
    if (!adaptiveBaseUrlOverrides.value[option.value]) adaptiveBaseUrls.value[option.value] = option.url
  }
}
const adaptiveBaseUrls = ref<Record<string, string>>({})
const adaptiveBaseUrlOverrides = ref<Record<string, boolean>>({})
const zhipuOrganization = ref('')
const zhipuProject = ref('')

const isCNProvider = computed(() =>
  form.platform === 'kimi' || form.platform === 'zhipu' || form.platform === 'deepseek' || form.platform === 'minimax' || form.platform === 'opencode_go'
)
const cnBillingPlanSupported = computed(() => form.platform === 'kimi' || form.platform === 'zhipu' || form.platform === 'minimax')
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
    },
  ]
  if (form.platform === 'deepseek' || form.platform === 'kimi' || form.platform === 'minimax' || form.platform === 'opencode_go') {
    options.push({
      value: 'responses',
      label: t('admin.accounts.cnProviders.responses'),
      description: t('admin.accounts.cnProviders.responsesDesc')
    })
  }
  return options
})
const cnAdaptiveProtocolOptions = computed(() => {
  const options = [
    { value: 'chat_completions', label: t('admin.accounts.cnProviders.chatCompletions'), url: form.platform === 'opencode_go' ? openCodeBaseURL(openCodeMode.value) : form.platform === 'kimi' ? (cnBillingMode.value === 'coding_plan' ? 'https://api.kimi.com/coding/v1' : 'https://api.moonshot.cn/v1') : form.platform === 'zhipu' ? (cnBillingMode.value === 'coding_plan' ? 'https://open.bigmodel.cn/api/coding/paas/v4' : 'https://open.bigmodel.cn/api/paas/v4') : form.platform === 'deepseek' ? 'https://api.deepseek.com/v1' : 'https://api.minimaxi.com/v1' },
    { value: 'anthropic', label: t('admin.accounts.cnProviders.anthropic'), url: form.platform === 'opencode_go' ? openCodeBaseURL(openCodeMode.value, 'anthropic') : form.platform === 'kimi' ? (cnBillingMode.value === 'coding_plan' ? 'https://api.kimi.com/coding' : 'https://api.moonshot.cn/anthropic') : form.platform === 'zhipu' ? 'https://open.bigmodel.cn/api/anthropic' : form.platform === 'deepseek' ? 'https://api.deepseek.com/anthropic' : 'https://api.minimaxi.com/anthropic' }
  ]
  if (form.platform === 'deepseek') options.push({ value: 'responses', label: t('admin.accounts.cnProviders.responses'), url: 'https://api.deepseek.com' })
  if (form.platform === 'kimi') options.push({ value: 'responses', label: t('admin.accounts.cnProviders.responses'), url: cnBillingMode.value === 'coding_plan' ? 'https://api.kimi.com/coding/v1' : 'https://api.moonshot.cn/v1' })
  if (form.platform === 'minimax') options.push({ value: 'responses', label: t('admin.accounts.cnProviders.responses'), url: 'https://api.minimaxi.com/v1' })
  if (form.platform === 'opencode_go') options.push({ value: 'responses', label: t('admin.accounts.cnProviders.responses'), url: openCodeBaseURL(openCodeMode.value) })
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
  adaptiveBaseUrls.value[protocol] = protocol === 'chat_completions' ? apiKeyBaseUrl.value.trim() || fallback : fallback
}
const cnBaseUrlPresets = computed(() => {
  if (form.platform === 'opencode_go') return [{ key: 'opencode', label: `OpenCode ${openCodeMode.value === 'go' ? 'Go' : 'Zen'}`, url: openCodeBaseURL(openCodeMode.value, cnApiMode.value) }]
  if (form.platform === 'kimi') {
    if (cnApiMode.value === 'anthropic') {
      return [{ key: 'kimiAnthropic', label: t('admin.accounts.cnProviders.anthropic'), url: cnBillingMode.value === 'coding_plan' ? 'https://api.kimi.com/coding' : 'https://api.moonshot.cn/anthropic' }]
    }
    if (cnApiMode.value === 'responses') {
      return [{ key: 'kimiResponses', label: t('admin.accounts.cnProviders.responses'), url: cnBillingMode.value === 'coding_plan' ? 'https://api.kimi.com/coding/v1' : 'https://api.moonshot.cn/v1' }]
    }
    return [
      { key: 'moonshot', label: t('admin.accounts.cnProviders.kimiMoonshot'), url: 'https://api.moonshot.cn/v1' },
      { key: 'coding', label: t('admin.accounts.cnProviders.kimiCoding'), url: 'https://api.kimi.com/coding/v1' }
    ]
  }
  if (form.platform === 'zhipu') {
    return [{ key: 'zhipu', label: cnApiMode.value === 'anthropic' ? t('admin.accounts.cnProviders.anthropic') : t('admin.accounts.cnProviders.zhipu'), url: cnApiMode.value === 'anthropic' ? 'https://open.bigmodel.cn/api/anthropic' : (cnBillingMode.value === 'coding_plan' ? 'https://open.bigmodel.cn/api/coding/paas/v4' : 'https://open.bigmodel.cn/api/paas/v4') }]
  }
  if (form.platform === 'deepseek') {
    return cnApiMode.value === 'responses'
      ? [{ key: 'deepseekResponses', label: t('admin.accounts.cnProviders.responses'), url: 'https://api.deepseek.com' }]
      : cnApiMode.value === 'anthropic'
        ? [{ key: 'deepseekAnthropic', label: t('admin.accounts.cnProviders.anthropic'), url: 'https://api.deepseek.com/anthropic' }]
      : [{ key: 'deepseek', label: t('admin.accounts.cnProviders.deepseek'), url: 'https://api.deepseek.com/v1' }]
  }
  if (form.platform === 'minimax') return [{ key: 'minimax', label: 'MiniMax', url: 'https://api.minimaxi.com/v1' }]
  return []
})
const cnOptionClass = (accent: 'sky' | 'violet' | 'emerald' | 'orange' | 'gray') => {
  const selected: Record<string, string> = {
    sky: 'border-sky-500 bg-sky-50 dark:bg-sky-900/20',
    violet: 'border-violet-500 bg-violet-50 dark:bg-violet-900/20',
    emerald: 'border-emerald-500 bg-emerald-50 dark:bg-emerald-900/20',
    orange: 'border-orange-500 bg-orange-50 dark:bg-orange-900/20',
    gray: 'border-gray-200 hover:border-sky-300 dark:border-dark-600 dark:hover:border-sky-700'
  }
  return `flex min-w-0 items-start gap-3 rounded-lg border-2 p-3 text-left transition-all ${selected[accent]}`
}
const cnIconClass = (selected: boolean, accent: 'sky' | 'violet' | 'emerald' | 'orange') => {
  const colors: Record<string, string> = {
    sky: 'bg-sky-500', violet: 'bg-violet-500', emerald: 'bg-emerald-500', orange: 'bg-orange-500'
  }
  return `flex h-8 w-8 shrink-0 items-center justify-center rounded-lg ${selected ? `${colors[accent]} text-white` : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'}`
}
const selectCNBillingMode = (mode: CNBillingMode) => {
  if (form.platform === 'kimi') {
    const defaultPaygUrl = 'https://api.moonshot.cn/v1'
    const codingUrl = 'https://api.kimi.com/coding/v1'
    if (mode === 'coding_plan' && apiKeyBaseUrl.value === defaultPaygUrl) apiKeyBaseUrl.value = codingUrl
    if (mode === 'payg' && apiKeyBaseUrl.value === codingUrl) apiKeyBaseUrl.value = defaultPaygUrl
    if (cnApiMode.value === 'adaptive') {
      const oldChat = mode === 'coding_plan' ? defaultPaygUrl : codingUrl
      const nextChat = mode === 'coding_plan' ? codingUrl : defaultPaygUrl
      if (adaptiveBaseUrls.value.chat_completions === oldChat) adaptiveBaseUrls.value.chat_completions = nextChat
      const oldAnthropic = mode === 'coding_plan' ? 'https://api.moonshot.cn/anthropic' : 'https://api.kimi.com/coding'
      const nextAnthropic = mode === 'coding_plan' ? 'https://api.kimi.com/coding' : 'https://api.moonshot.cn/anthropic'
      if (adaptiveBaseUrls.value.anthropic === oldAnthropic) adaptiveBaseUrls.value.anthropic = nextAnthropic
    }
  }
  if (form.platform === 'minimax' && cnApiMode.value === 'adaptive') {
    if (apiKeyBaseUrl.value === 'https://api.minimaxi.com/v1' && mode === 'coding_plan') apiKeyBaseUrl.value = 'https://api.minimaxi.com/v1'
  }
  if (form.platform === 'zhipu' && cnApiMode.value === 'adaptive') {
    const paygURL = 'https://open.bigmodel.cn/api/paas/v4'
    const codingURL = 'https://open.bigmodel.cn/api/coding/paas/v4'
    const oldURL = mode === 'coding_plan' ? paygURL : codingURL
    const nextURL = mode === 'coding_plan' ? codingURL : paygURL
    if (adaptiveBaseUrls.value.chat_completions === oldURL) adaptiveBaseUrls.value.chat_completions = nextURL
  }
  if (form.platform === 'zhipu' && cnApiMode.value !== 'adaptive' && cnApiMode.value !== 'anthropic') {
    const paygURL = 'https://open.bigmodel.cn/api/paas/v4'
    const codingURL = 'https://open.bigmodel.cn/api/coding/paas/v4'
    const oldURL = mode === 'coding_plan' ? paygURL : codingURL
    const nextURL = mode === 'coding_plan' ? codingURL : paygURL
    if (apiKeyBaseUrl.value.trim() === oldURL) apiKeyBaseUrl.value = nextURL
  }
  cnBillingMode.value = mode
}

const syncCNChatBaseUrl = () => {
  if (isCNProvider.value && cnApiMode.value === 'adaptive') {
    const primary = apiKeyBaseUrl.value.trim()
    adaptiveBaseUrls.value.chat_completions = primary
    const parsed = primary.match(/^(https?:\/\/[^/]+)(\/.*)?$/i)
    if (!parsed) return
    const root = parsed[1]
    const path = (parsed[2] || '').replace(/\/+$/, '')
    if (!adaptiveBaseUrlOverrides.value.anthropic) adaptiveBaseUrls.value.anthropic = `${root}${path.replace(/\/v1$/, '')}/anthropic`
    if (!adaptiveBaseUrlOverrides.value.responses) adaptiveBaseUrls.value.responses = primary
  }
}

const selectCNApiMode = (mode: CNApiMode) => {
  if (mode !== 'adaptive') {
    if (cnApiMode.value === 'adaptive') {
      const selectedURL = adaptiveBaseUrls.value[mode]?.trim()
      if (selectedURL) apiKeyBaseUrl.value = selectedURL
    } else {
      const current = apiKeyBaseUrl.value.trim()
      const known = cnAdaptiveProtocolOptions.value.map(option => option.url)
      const selected = cnAdaptiveProtocolOptions.value.find(option => option.value === mode)
      if (selected && known.includes(current)) apiKeyBaseUrl.value = selected.url
    }
  }
  cnApiMode.value = mode
}

const selectCNBaseUrlPreset = (url: string) => {
  apiKeyBaseUrl.value = url
  if (isCNProvider.value && cnApiMode.value === 'adaptive') {
    for (const option of cnAdaptiveProtocolOptions.value) {
      if (option.value === 'chat_completions') adaptiveBaseUrls.value[option.value] = url
      else if (!adaptiveBaseUrlOverrides.value[option.value]) adaptiveBaseUrls.value[option.value] = option.url
    }
  }
}

const syncPreviewCredentials = computed(() => {
  const apiKey = apiKeyValue.value.trim()
  if (!apiKey) return undefined
  const connection: { base_url?: string; account_mode?: string; api_protocol?: string; api_base_urls?: Record<string, string> } = {
    base_url: apiKeyBaseUrl.value.trim() || undefined
  }
  if (getAdditionalProvider(form.platform)) {
    applyProviderConnection(connection, form.platform, additionalConnection.value)
  } else if (isCNProvider.value) {
    connection.account_mode = form.platform === 'opencode_go' ? openCodeMode.value : cnBillingMode.value === 'coding_plan' ? 'coding' : 'payg'
    connection.api_protocol = cnApiMode.value
    if (cnApiMode.value === 'adaptive') {
      connection.api_base_urls = Object.fromEntries(cnAdaptiveProtocolOptions.value.map(option => [option.value, adaptiveBaseUrls.value[option.value]?.trim() || option.url]))
    }
  }
  const credentials = {
    ...connection,
    platform: form.platform,
    type: form.type,
    api_key: apiKey,
    proxy_id: form.proxy_id ?? undefined,
    anthropic_apikey_auth_scheme: form.platform === 'anthropic' ? anthropicAPIKeyAuthScheme.value : undefined
  }
  if (isHeaderOverrideCapable(form.platform, form.type)) {
    applyHeaderOverride(credentials, headerOverrideEnabled.value, headerOverrideRows.value, 'create')
  }
  return credentials
})

const syncPreviewError = computed(() => {
  if (!isHeaderOverrideCapable(form.platform, form.type) || !headerOverrideEnabled.value) return undefined
  const error = validateHeaderOverrideRows(headerOverrideRows.value)
  return error ? t(`admin.accounts.headerOverride.${error}`) : undefined
})

const editQuotaLimit = ref<number | null>(null)
const editQuotaDailyLimit = ref<number | null>(null)
const editQuotaWeeklyLimit = ref<number | null>(null)
const editDailyResetMode = ref<'rolling' | 'fixed' | null>(null)
const editDailyResetHour = ref<number | null>(null)
const editWeeklyResetMode = ref<'rolling' | 'fixed' | null>(null)
const editWeeklyResetDay = ref<number | null>(null)
const editWeeklyResetHour = ref<number | null>(null)
const editResetTimezone = ref<string | null>(null)
const modelMappings = ref<ModelMapping[]>([])
const openAICompactModelMappings = ref<ModelMapping[]>([])
const modelRestrictionMode = ref<'whitelist' | 'mapping'>('whitelist')
const allowedModels = ref<string[]>([])
const DEFAULT_POOL_MODE_RETRY_COUNT = 1
const MAX_POOL_MODE_RETRY_COUNT = 10
const DEFAULT_POOL_MODE_RETRY_STATUS_CODES = [401, 403, 429]
const DEFAULT_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD = 3
const MAX_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD = 100
const DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT = 20
const MAX_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT = 200
const DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS = 5
const MIN_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS = 1
const MAX_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS = 500
const DEFAULT_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS = 1500
const MIN_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS = 500
const MAX_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS = 30000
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
function resetUpstreamConcurrencyRaceDefaults() {
  upstreamConcurrencyRaceRules.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_RULES.map(rule => ({ ...rule }))
  upstreamConcurrencyRaceTransportEnabled.value = true
  upstreamConcurrencyRaceTransportRetryCount.value = 1
  upstreamConcurrencyRaceRetryCount.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT
  upstreamConcurrencyRaceRetryDelayMs.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS
  upstreamConcurrencyRaceMaxElapsedMs.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS
}
const poolModeRetryCountMax = computed(() =>
  upstreamConcurrencyRaceEnabled.value
    ? MAX_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT
    : MAX_POOL_MODE_RETRY_COUNT
)
const isOpenAIOAuthCreate = computed(() =>
  form.platform === 'openai' &&
  accountCategory.value === 'oauth-based' &&
  addMethod.value === 'oauth'
)
// Setup-token shares the Codex protocol for account identity and subscription
// metadata; OAuth-only controls continue using isOpenAIOAuthCreate.
const isOpenAIOAuthLikeCreate = computed(() =>
  form.platform === 'openai' &&
  accountCategory.value === 'oauth-based' &&
  (addMethod.value === 'oauth' || addMethod.value === 'setup-token')
)
const isOpenAIAPIKeyCreate = computed(() =>
  form.platform === 'openai' &&
  accountCategory.value === 'apikey'
)
const isOpenAIRequestPathCreate = computed(() =>
  isOpenAIOAuthCreate.value || isOpenAIAPIKeyCreate.value
)
const isAnthropicOAuthBasedCreate = computed(() =>
  form.platform === 'anthropic' &&
  accountCategory.value === 'oauth-based'
)
const showPromptCacheBoostToggle = computed(() =>
  (isOpenAIRequestPathCreate.value &&
    (
      isOpenAIOAuthCreate.value ||
      (isOpenAIAPIKeyCreate.value && poolModeEnabled.value && !imagePoolModeEnabled.value)
    )) ||
  (form.platform === 'anthropic' &&
    (
      accountCategory.value === 'oauth-based' ||
      (accountCategory.value === 'apikey' && poolModeEnabled.value)
    ))
)
const showPromptCacheCreationOptimizationToggle = computed(() =>
  isOpenAIRequestPathCreate.value && !imagePoolModeEnabled.value
)
const showUpstreamStrongIsolationToggle = computed(() =>
  (isOpenAIRequestPathCreate.value &&
    (
      isOpenAIOAuthCreate.value ||
      (isOpenAIAPIKeyCreate.value && poolModeEnabled.value && !imagePoolModeEnabled.value)
    )) ||
  (form.platform === 'anthropic' &&
    (
      accountCategory.value === 'oauth-based' ||
      (accountCategory.value === 'apikey' && poolModeEnabled.value)
    ))
)
const showOAuthCacheBoostAndIsolationSection = computed(() =>
  isOpenAIOAuthCreate.value || isAnthropicOAuthBasedCreate.value
)
const isAnthropicCacheBoostUI = computed(() => form.platform === 'anthropic')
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
  (form.platform === 'openai' || form.platform === 'anthropic') &&
  promptCacheBoostEnabled.value &&
  promptCacheBoostAggressiveEnabled.value
)
const showOpenAIPromptCacheAdvancedFeatures = computed(() =>
  form.platform === 'openai' &&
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
const showOpenAIAPIKeyTextStreamToggles = computed(() =>
  isOpenAIAPIKeyCreate.value &&
  !imagePoolModeEnabled.value
)
const showHeaderOverrideConfig = computed(() =>
	isHeaderOverrideCapable(form.platform, form.type) && !(form.platform === 'grok' && form.type === 'oauth')
)
const showUpstreamConcurrencyRaceToggle = computed(() =>
  showOpenAIAPIKeyTextStreamToggles.value && poolModeEnabled.value
)

function parsePoolModeRetryStatusCodes(input: string): number[] {
  if (!input || !input.trim()) return []
  const seen = new Set<number>()
  const out: number[] = []
  for (const token of input.split(/[,\s]+/)) {
    const trimmed = token.trim()
    if (!trimmed) continue
    const n = Number(trimmed)
    if (!Number.isFinite(n) || !Number.isInteger(n)) continue
    if (n < 100 || n > 599) continue
    if (seen.has(n)) continue
    seen.add(n)
    out.push(n)
  }
  return out.sort((a, b) => a - b)
}

const customErrorCodesEnabled = ref(false)
const selectedErrorCodes = ref<number[]>([])
const customErrorCodeInput = ref<number | null>(null)
const headerOverrideEnabled = ref(false)
const headerOverrideRows = ref<HeaderOverrideRow[]>([])
const grokOAuthCustomBaseUrlEnabled = ref(false)
const grokOAuthBaseUrl = ref('')

const validateGrokOAuthUpstreamConfig = (): boolean => {
	if (grokOAuthCustomBaseUrlEnabled.value) {
		const baseURL = grokOAuthBaseUrl.value.trim()
		if (!baseURL) {
			appStore.showError(t('admin.accounts.grokCustomBaseUrl.required'))
			return false
		}
		if (!isValidHTTPBaseURL(baseURL)) {
			appStore.showError(t('admin.accounts.grokCustomBaseUrl.invalid'))
			return false
		}
	}
	if (headerOverrideEnabled.value) {
		const validationError = validateHeaderOverrideRows(headerOverrideRows.value)
		if (validationError) {
			appStore.showError(t(`admin.accounts.headerOverride.${validationError}`))
			return false
		}
	}
	return true
}

const applyGrokOAuthUpstreamConfig = (credentials: Record<string, unknown>) => {
	applyGrokOAuthBaseURL(credentials, grokOAuthCustomBaseUrlEnabled.value, grokOAuthBaseUrl.value, 'create')
	applyHeaderOverride(credentials, headerOverrideEnabled.value, headerOverrideRows.value, 'create')
}
const interceptWarmupRequests = ref(false)
const autoPauseOnExpired = ref(true)
const newOpenAIQuotaThreshold5h = ref<number | null>(null)
const newOpenAIQuotaThreshold7d = ref<number | null>(null)
const upstreamBillingAutoProbeEnabled = ref(true)
const openaiPassthroughEnabled = ref(false)
const openaiPassthroughModelFilterEnabled = ref(false)
const openaiFlattenNamespacesEnabled = ref(false)
const openAIImagesURLToBase64Enabled = ref(false)
const openAIImageSizeTiers = ref(readOpenAIImageSizeTiers(undefined))
const openAILongContextBillingEnabled = ref(false)
const openAIRelayServiceTier = ref(false)
const openAILongContextBillingTouched = ref(false)
const toggleOpenAILongContextBilling = () => {
  openAILongContextBillingEnabled.value = !openAILongContextBillingEnabled.value
  openAILongContextBillingTouched.value = true
}
const openAIResponsesPassthroughCompatEnabled = ref(false)
const openAIResponsesArgumentsObjectCompatEnabled = ref(false)
const openAICompactMode = ref<OpenAICompactMode>('auto')
const openAIResponsesMode = ref<OpenAIResponsesMode>('auto')
const openAIImageInputModels = ref('')
const videoRelayEnabled = ref(false)
const videoRelayBlocked = computed(() => !/^https?:\/\/[^/]+/i.test(apiKeyBaseUrl.value.trim()) || !openAIEndpointCapabilities.value.includes('chat_completions') || imagePoolModeEnabled.value)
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
watch(openaiOAuthFirstTokenTimeoutStageConfig, config => {
  const first = config.stages[0]
  const last = config.stages[config.stages.length - 1]
  if (first) openaiOAuthChatGPTFirstTokenTimeoutPlaceholderMs.value = first.placeholder_ms ?? OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_DEFAULT_MS
  if (last) openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMs.value = last.guard_max_ms ?? OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_GUARD_DEFAULT_MAX_MS
}, { deep: true })
function resetOpenAIAPIKeyFirstTokenTimeoutStages() {
  openaiAPIKeyFirstTokenTimeoutStageConfig.value = gatewayAPIKeyFirstTokenTimeoutStages.value
}

function resetOpenAIFirstTokenTimeoutStages(kind: 'oauth' | 'apikey') {
  if (kind === 'oauth') {
    openaiOAuthFirstTokenTimeoutStageConfig.value = gatewayOAuthFirstTokenTimeoutStages.value
  } else {
    openaiAPIKeyFirstTokenTimeoutStageConfig.value = gatewayAPIKeyFirstTokenTimeoutStages.value
  }
}
watch(openaiAPIKeyFirstTokenTimeoutStageConfig, (config) => {
  const first = config.stages[0]
  const last = config.stages[config.stages.length - 1]
  if (!first) return
  if (typeof first.placeholder_ms === 'number') openaiAPIKeyFirstTokenTimeoutPlaceholderMs.value = first.placeholder_ms
  if (typeof last?.guard_max_ms === 'number') openaiAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMs.value = last.guard_max_ms
}, { deep: true, immediate: true })
const codexCLIOnlyEnabled = ref(false)
const codexCLIOnlyAllowClaudeCodeEnabled = ref(false)
type CodexVideoReadBridgeMode = 'inherit' | 'enabled' | 'disabled'
const codexVideoReadBridgeMode = ref<CodexVideoReadBridgeMode>('inherit')
const codexVideoReadBridgeModeOptions = computed(() => [
  { value: 'inherit' as CodexVideoReadBridgeMode, label: t('admin.accounts.openai.codexVideoReadBridgeInherit') },
  { value: 'enabled' as CodexVideoReadBridgeMode, label: t('admin.accounts.openai.codexVideoReadBridgeEnabled') },
  { value: 'disabled' as CodexVideoReadBridgeMode, label: t('admin.accounts.openai.codexVideoReadBridgeDisabled') }
])
const codexFingerprintMode = ref<'off' | 'device' | 'session' | 'full'>('off')
const codexRequestCompression = ref(false)
const codexFingerprintModeOptions = [
  { value: 'off', label: '关闭（透传，默认）' },
  { value: 'device', label: '设备收敛' },
  { value: 'session', label: '设备 + 会话收敛' },
  { value: 'full', label: '完全收敛' },
]
const createPlanType = ref('')
const anthropicPassthroughEnabled = ref(false)
const anthropicKiroEnabled = ref(false)
const anthropicAPIKeyAuthScheme = ref<'x_api_key' | 'authorization_bearer'>('x_api_key')
const webSearchEmulationMode = ref('default')
const webSearchGlobalEnabled = ref(false)
const {
  globalEnabled: quotaNotifyGlobalEnabled,
  state: quotaNotifyState,
  loadGlobalState: loadQuotaNotifyGlobal,
  writeToExtra: writeQuotaNotifyToExtra,
} = useQuotaNotifyState()

// Load global feature states once
adminAPI.settings.getWebSearchEmulationConfig().then(cfg => {
  webSearchGlobalEnabled.value = cfg?.enabled === true && (cfg?.providers?.length ?? 0) > 0
}).catch(() => { webSearchGlobalEnabled.value = false })

loadQuotaNotifyGlobal()
const mixedScheduling = ref(false) // For antigravity accounts: enable mixed scheduling
const allowOverages = ref(false) // For antigravity accounts: enable AI Credits overages
const antigravityProjectId = ref('')
const antigravityAccountType = ref<'oauth' | 'upstream'>('oauth') // For antigravity: oauth or upstream
const upstreamBaseUrl = ref('') // For upstream type: base URL
const upstreamApiKey = ref('') // For upstream type: API key
const antigravityModelRestrictionMode = ref<'whitelist' | 'mapping'>('whitelist')
const antigravityWhitelistModels = ref<string[]>([])
const antigravityModelMappings = ref<ModelMapping[]>([])
const antigravityPresetMappings = computed(() => getPresetMappingsByPlatform('antigravity'))
const bedrockPresets = computed(() => getPresetMappingsByPlatform('bedrock'))

// Bedrock credentials
const bedrockAuthMode = ref<'sigv4' | 'apikey'>('sigv4')
const bedrockAccessKeyId = ref('')
const bedrockSecretAccessKey = ref('')
const bedrockSessionToken = ref('')
const bedrockRegion = ref('us-east-1')
const bedrockForceGlobal = ref(false)
const bedrockApiKeyValue = ref('')
const vertexServiceAccountFileInput = ref<HTMLInputElement | null>(null)
const vertexAuthMode = ref<'service_account' | 'apikey'>('service_account')
const vertexApiKey = ref('')
const vertexServiceAccountJson = ref('')
const vertexProjectId = ref('')
const vertexClientEmail = ref('')
const vertexLocation = ref('global')
const vertexServiceAccountDragActive = ref(false)
const tempUnschedEnabled = ref(false)
const tempUnschedRules = ref<TempUnschedRuleForm[]>([])
const getModelMappingKey = createStableObjectKeyResolver<ModelMapping>('create-model-mapping')
const getOpenAICompactModelMappingKey = createStableObjectKeyResolver<ModelMapping>('create-openai-compact-model-mapping')
const getAntigravityModelMappingKey = createStableObjectKeyResolver<ModelMapping>('create-antigravity-model-mapping')
const getHeaderOverrideRowKey = createStableObjectKeyResolver<HeaderOverrideRow>('create-header-override-row')
const getTempUnschedRuleKey = createStableObjectKeyResolver<TempUnschedRuleForm>('create-temp-unsched-rule')
const geminiOAuthType = ref<'code_assist' | 'google_one' | 'ai_studio'>('google_one')
const geminiAIStudioOAuthEnabled = ref(false)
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
  return t('admin.accounts.openai.capabilityTextAuto')
})
const openAIEndpointCapabilityOptions = computed<{ value: OpenAIEndpointCapability; label: string }[]>(() => [
  { value: 'chat_completions', label: openAITextEndpointCapabilityLabel.value },
  { value: 'embeddings', label: t('admin.accounts.openai.capabilityEmbeddings') }
])
const openAITextGenerationCapabilityEnabled = computed(() =>
  openAIEndpointCapabilities.value.includes('chat_completions')
)

const normalizeOpenAIEndpointCapabilities = (values: OpenAIEndpointCapability[]) => {
  const allowed: OpenAIEndpointCapability[] = ['chat_completions', 'embeddings']
  const selected = allowed.filter((value) => values.includes(value))
  return selected.length > 0 ? selected : allowed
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

function buildAntigravityExtra(): Record<string, unknown> | undefined {
  const extra: Record<string, unknown> = {}
  if (mixedScheduling.value) extra.mixed_scheduling = true
  if (allowOverages.value) extra.allow_overages = true
  return Object.keys(extra).length > 0 ? extra : undefined
}

const buildOpenAICompactModelMapping = () =>
  buildModelMappingObject('mapping', [], openAICompactModelMappings.value)

const showMixedChannelWarning = ref(false)
const mixedChannelWarningDetails = ref<{ groupName: string; currentPlatform: string; otherPlatform: string } | null>(
  null
)
const mixedChannelWarningRawMessage = ref('')
const mixedChannelWarningAction = ref<(() => Promise<void>) | null>(null)
const antigravityMixedChannelConfirmed = ref(false)
const showAdvancedOAuth = ref(false)
const showGeminiHelpDialog = ref(false)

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

// Gemini tier selection (used as fallback when auto-detection is unavailable/fails)
const geminiTierGoogleOne = ref<'google_one_free' | 'google_ai_pro' | 'google_ai_ultra'>('google_one_free')
const geminiTierGcp = ref<'gcp_standard' | 'gcp_enterprise'>('gcp_standard')
const geminiTierAIStudio = ref<'aistudio_free' | 'aistudio_paid'>('aistudio_free')

const geminiSelectedTier = computed(() => {
  if (form.platform !== 'gemini') return ''
  if (accountCategory.value === 'apikey') return geminiTierAIStudio.value
  switch (geminiOAuthType.value) {
    case 'google_one':
      return geminiTierGoogleOne.value
    case 'code_assist':
      return geminiTierGcp.value
    default:
      return geminiTierAIStudio.value
  }
})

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
    resetOpenAIFirstTokenTimeoutStages('oauth')
  } else {
    openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value =
      !openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value
    resetOpenAIFirstTokenTimeoutPlaceholderMs('apikey')
    resetOpenAIFirstTokenTimeoutPlaceholderGuard('apikey')
    resetOpenAIFirstTokenTimeoutStages('apikey')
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
    if (form.platform === 'openai' && accountCategory.value === 'apikey') {
      return openaiAPIKeyResponsesWebSocketV2Mode.value
    }
    return openaiOAuthResponsesWebSocketV2Mode.value
  },
  set: (mode: OpenAIWSMode) => {
    if (form.platform === 'openai' && accountCategory.value === 'apikey') {
      openaiAPIKeyResponsesWebSocketV2Mode.value = mode
      return
    }
    openaiOAuthResponsesWebSocketV2Mode.value = mode
  }
})

const openAIWSModeConcurrencyHintKey = computed(() =>
  resolveOpenAIWSModeConcurrencyHintKey(openaiResponsesWebSocketV2Mode.value)
)

const isOpenAIModelRestrictionDisabled = computed(() =>
  form.platform === 'openai' && openaiPassthroughEnabled.value && !openaiPassthroughModelFilterEnabled.value
)

const mixedChannelWarningMessageText = computed(() => {
  if (mixedChannelWarningDetails.value) {
    return t('admin.accounts.mixedChannelWarning', mixedChannelWarningDetails.value)
  }
  return mixedChannelWarningRawMessage.value
})

const geminiQuotaDocs = {
  codeAssist: 'https://developers.google.com/gemini-code-assist/resources/quotas',
  aiStudio: 'https://ai.google.dev/pricing',
  vertex: 'https://cloud.google.com/vertex-ai/generative-ai/docs/quotas'
}

const geminiHelpLinks = {
  apiKey: 'https://aistudio.google.com/app/apikey',
  aiStudioPricing: 'https://ai.google.dev/pricing',
  gcpProject: 'https://console.cloud.google.com/welcome/new',
  geminiWebActivation: 'https://gemini.google.com/gems/create?hl=en-US&pli=1',
  countryCheck: 'https://policies.google.com/terms',
  countryChange: 'https://policies.google.com/country-association-form'
}

// Computed: current preset mappings based on platform
const presetMappings = computed(() => getPresetMappingsByPlatform(form.platform))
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

const form = reactive({
  name: '',
  notes: '',
  platform: 'anthropic' as AccountPlatform,
  type: 'oauth' as AccountType, // Will be 'oauth', 'setup-token', or 'apikey'
  credentials: {} as Record<string, unknown>,
  proxy_id: null as number | null,
  concurrency: 10,
  load_factor: null as number | null,
  priority: 1,
  rate_multiplier: 1,
  group_ids: [] as number[],
  expires_at: null as number | null
})

watch([() => apiKeyBaseUrl.value.trim(), isOpenAIAPIKeyCreate], () => {
  openAIRelayServiceTier.value = false
}, { flush: 'sync' })

// Helper to check if current type needs OAuth flow
const isOAuthFlow = computed(() => {
  // Antigravity upstream 类型不需要 OAuth 流程
  if (form.platform === 'antigravity' && antigravityAccountType.value === 'upstream') {
    return false
  }
  // Bedrock 类型不需要 OAuth 流程
  if (form.platform === 'anthropic' && accountCategory.value === 'bedrock') {
    return false
  }
  return accountCategory.value === 'oauth-based'
})

const isManualInputMethod = computed(() => {
  const method = oauthFlowRef.value?.inputMethod
  return method === 'manual' || method === 'device_code'
})

const expiresAtInput = computed({
  get: () => formatDateTimeLocal(form.expires_at),
  set: (value: string) => {
    form.expires_at = parseDateTimeLocal(value)
  }
})

const canExchangeCode = computed(() => {
  const authCode = oauthFlowRef.value?.authCode || ''
  if (form.platform === 'openai') {
    if (oauthFlowRef.value?.inputMethod === 'device_code') {
      return openaiOAuth.sessionId.value && !openaiOAuth.loading.value
    }
    return authCode.trim() && openaiOAuth.sessionId.value && !openaiOAuth.loading.value
  }
  if (form.platform === 'gemini') {
    return authCode.trim() && geminiOAuth.sessionId.value && !geminiOAuth.loading.value
  }
  if (form.platform === 'antigravity') {
    return authCode.trim() && antigravityOAuth.sessionId.value && !antigravityOAuth.loading.value
  }
  if (form.platform === 'grok') {
    return authCode.trim() && grokOAuth.sessionId.value && !grokOAuth.loading.value
  }
  return authCode.trim() && oauth.sessionId.value && !oauth.loading.value
})

// Watchers
watch(
  () => props.show,
  (newVal, oldVal) => {
    if (newVal) {
      // Load TLS fingerprint profiles
      adminAPI.tlsFingerprintProfiles.list()
        .then(profiles => { tlsFingerprintProfiles.value = profiles.map(p => ({ id: p.id, name: p.name })) })
        .catch(() => { tlsFingerprintProfiles.value = [] })
      // Modal opened - fill related models
      allowedModels.value = form.platform === 'typesafe' ? ['jev-latest'] : getAdditionalProvider(form.platform) && form.platform !== 'ollama_cloud' ? [] : [...getModelsByPlatform(form.platform)]
      // Antigravity: 默认使用映射模式并填充默认映射
      if (form.platform === 'antigravity') {
        antigravityModelRestrictionMode.value = 'mapping'
        fetchAntigravityDefaultMappings().then(mappings => {
          antigravityModelMappings.value = [...mappings]
        })
        antigravityWhitelistModels.value = []
      } else {
        antigravityWhitelistModels.value = []
        antigravityModelMappings.value = []
        antigravityModelRestrictionMode.value = 'mapping'
      }
    } else if (oldVal) {
      resetForm()
    }
  },
  { immediate: true }
)

// Sync form.type based on accountCategory, addMethod, and platform-specific type
watch(
  [accountCategory, addMethod, antigravityAccountType, () => form.platform],
  ([category, method, agType]) => {
    // Antigravity upstream 类型（实际创建为 apikey）
    if (form.platform === 'antigravity' && agType === 'upstream') {
      form.type = 'apikey'
      return
    }
    // Bedrock 类型
    if (form.platform === 'anthropic' && category === 'bedrock') {
      form.type = 'bedrock' as AccountType
      return
    }
    if ((form.platform === 'gemini' || form.platform === 'anthropic') && category === 'service_account') {
      form.type = 'service_account' as AccountType
    } else if (category === 'oauth-based') {
      form.type = method as AccountType // 'oauth' or 'setup-token'
    } else {
      form.type = 'apikey'
    }
  },
  { immediate: true }
)

// Reset platform-specific settings when platform changes
watch(
  () => form.platform,
  (newPlatform, previousPlatform) => {
    antigravityProjectId.value = ''
    if (getAdditionalProvider(newPlatform) || getAdditionalProvider(previousPlatform)) {
      additionalConnection.value = providerConnection(newPlatform)
      apiKeyValue.value = ''
      form.group_ids = []
    }
    upstreamBillingAutoProbeEnabled.value = newPlatform !== 'typesafe' && !getAdditionalProvider(newPlatform)
    if (newPlatform !== 'anthropic') {
      addMethod.value = 'oauth'
    }
    // Reset base URL based on platform
    apiKeyBaseUrl.value = getAdditionalProvider(newPlatform)?.baseURL ?? (
      (newPlatform === 'openai')
        ? 'https://api.openai.com'
        : newPlatform === 'gemini'
          ? 'https://generativelanguage.googleapis.com'
          : newPlatform === 'grok'
            ? 'https://api.x.ai/v1'
          : newPlatform === 'kimi'
            ? 'https://api.moonshot.cn/v1'
          : newPlatform === 'zhipu'
            ? 'https://open.bigmodel.cn/api/paas/v4'
          : newPlatform === 'deepseek'
            ? 'https://api.deepseek.com/v1'
          : newPlatform === 'minimax'
            ? 'https://api.minimaxi.com/v1'
          : newPlatform === 'typesafe'
            ? 'https://api.typesafe.ai'
          : 'https://api.anthropic.com')
    // Clear model-related settings
    videoRelayEnabled.value = false
    allowedModels.value = newPlatform === 'typesafe' ? ['jev-latest'] : []
    if (newPlatform === 'typesafe') modelRestrictionMode.value = 'whitelist'
    modelMappings.value = []
    headerOverrideEnabled.value = false
    headerOverrideRows.value = []
    // Antigravity: 默认使用映射模式并填充默认映射
    if (newPlatform === 'antigravity') {
      antigravityModelRestrictionMode.value = 'mapping'
      fetchAntigravityDefaultMappings().then(mappings => {
        antigravityModelMappings.value = [...mappings]
      })
      antigravityWhitelistModels.value = []
      accountCategory.value = 'oauth-based'
      antigravityAccountType.value = 'oauth'
    } else {
      if (newPlatform === 'typesafe' || getAdditionalProvider(newPlatform)) {
        openCodeRules.value = null
        accountCategory.value = 'apikey'
      } else if (newPlatform === 'kimi' || newPlatform === 'zhipu' || newPlatform === 'deepseek' || newPlatform === 'minimax' || newPlatform === 'opencode_go') {
        if (newPlatform === 'opencode_go') {
          openCodeMode.value = 'go'
          openCodeRules.value = null
          apiKeyBaseUrl.value = openCodeBaseURL('go')
        }
        accountCategory.value = 'apikey'
        cnBillingMode.value = 'payg'
        cnApiMode.value = 'adaptive'
        resetAdaptiveBaseUrls()
      }
      allowOverages.value = false
      antigravityWhitelistModels.value = []
      antigravityModelMappings.value = []
      antigravityModelRestrictionMode.value = 'mapping'
    }
    if (newPlatform === 'deepseek') {
      cnBillingMode.value = 'payg'
    }
    if (newPlatform !== 'gemini' && newPlatform !== 'anthropic' && accountCategory.value === 'service_account') {
      accountCategory.value = 'oauth-based'
    }
    if (newPlatform !== 'anthropic' && accountCategory.value === 'bedrock') {
      accountCategory.value = 'oauth-based'
    }
    // Reset Bedrock fields when switching platforms
    bedrockAccessKeyId.value = ''
    bedrockSecretAccessKey.value = ''
    bedrockSessionToken.value = ''
    bedrockRegion.value = 'us-east-1'
    bedrockForceGlobal.value = false
    bedrockAuthMode.value = 'sigv4'
    bedrockApiKeyValue.value = ''
    vertexServiceAccountJson.value = ''
    vertexApiKey.value = ''
    vertexAuthMode.value = 'service_account'
    vertexProjectId.value = ''
    vertexClientEmail.value = ''
    vertexLocation.value = 'global'
    // Reset Anthropic/Antigravity-specific settings when switching to other platforms
    if (newPlatform !== 'anthropic' && newPlatform !== 'antigravity') {
      interceptWarmupRequests.value = false
    }
    if (newPlatform !== 'openai') {
      openaiPassthroughEnabled.value = false
      openaiPassthroughModelFilterEnabled.value = false
      openaiFlattenNamespacesEnabled.value = false
      openAIImagesURLToBase64Enabled.value = false
      openAIImageSizeTiers.value = readOpenAIImageSizeTiers(undefined)
      openAILongContextBillingEnabled.value = false
      openAILongContextBillingTouched.value = false
      openAIEndpointCapabilities.value = ['chat_completions', 'embeddings']
      seedanceEnabled.value = false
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
      openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value = false
      resetOpenAIFirstTokenTimeoutPlaceholderMs('apikey')
      resetOpenAIFirstTokenTimeoutPlaceholderGuard('apikey')
      resetOpenAIAPIKeyFirstTokenTimeoutStages()
      codexCLIOnlyEnabled.value = false
      codexCLIOnlyAllowClaudeCodeEnabled.value = false
      codexRequestCompression.value = false
    }
    if (newPlatform !== 'anthropic') {
      anthropicPassthroughEnabled.value = false
      anthropicKiroEnabled.value = false
      webSearchEmulationMode.value = 'default'
    }
    // Reset OAuth states
    oauth.resetState()
    openaiOAuth.resetState()

    geminiOAuth.resetState()
    antigravityOAuth.resetState()
  }
)

watch([poolModeEnabled, () => form.platform], ([enabled, platform]) => {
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

watch(showPromptCacheBoostToggle, (visible) => {
  if (!visible) {
    promptCacheBoostEnabled.value = false
    clearOpenAIPromptCacheAdvancedOptions()
    promptCacheBoostAggressiveEnabled.value = false
    promptCacheBoostUpstreamHitPriorityEnabled.value = false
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

watch([promptCacheBoostEnabled, promptCacheBoostAggressiveEnabled], ([enabled, aggressive]) => {
  if (!enabled || !aggressive) {
    promptCacheBoostUpstreamHitPriorityEnabled.value = false
  }
})

watch(showUpstreamStrongIsolationToggle, (visible) => {
  if (!visible) {
    upstreamStrongIsolationEnabled.value = false
  }
})

watch(upstreamConcurrencyRaceEnabled, (enabled) => {
  if (enabled) {
    resetUpstreamConcurrencyRaceDefaults()
  }
})

// Gemini AI Studio OAuth availability (requires operator-configured OAuth client)
watch(
  [accountCategory, () => form.platform],
  ([category, platform]) => {
    if (platform === 'openai' && category !== 'oauth-based') {
      codexCLIOnlyEnabled.value = false
      codexCLIOnlyAllowClaudeCodeEnabled.value = false
    }
    if (platform !== 'anthropic' || category !== 'apikey') {
      anthropicPassthroughEnabled.value = false
      anthropicKiroEnabled.value = false
      anthropicAPIKeyAuthScheme.value = 'x_api_key'
      webSearchEmulationMode.value = 'default'
    }
  }
)

watch(
  [() => props.show, () => form.platform, accountCategory],
  async ([show, platform, category]) => {
    if (!show || platform !== 'gemini' || category !== 'oauth-based') {
      geminiAIStudioOAuthEnabled.value = false
      return
    }
    const caps = await geminiOAuth.getCapabilities()
    geminiAIStudioOAuthEnabled.value = !!caps?.ai_studio_oauth_enabled
    if (!geminiAIStudioOAuthEnabled.value && geminiOAuthType.value === 'ai_studio') {
      geminiOAuthType.value = 'code_assist'
    }
  },
  { immediate: true }
)

const handleSelectGeminiOAuthType = (oauthType: 'code_assist' | 'google_one' | 'ai_studio') => {
  if (oauthType === 'ai_studio' && !geminiAIStudioOAuthEnabled.value) {
    appStore.showError(t('admin.accounts.oauth.gemini.aiStudioNotConfigured'))
    return
  }
  geminiOAuthType.value = oauthType
}

// Auto-fill related models when switching to whitelist mode or changing platform
watch(
  [modelRestrictionMode, () => form.platform],
  ([newMode]) => {
    if (newMode === 'whitelist') {
      allowedModels.value = form.platform === 'typesafe' ? ['jev-latest'] : getAdditionalProvider(form.platform) && form.platform !== 'ollama_cloud' ? [] : [...getModelsByPlatform(form.platform)]
    }
  }
)

watch(
  [antigravityModelRestrictionMode, () => form.platform],
  ([, platform]) => {
    if (platform !== 'antigravity') return
    // Antigravity 默认不做限制：白名单留空表示允许所有（包含未来新增模型）。
    // 如果需要快速填充常用模型，可在组件内点“填充相关模型”。
  }
)

// Model mapping helpers
const addModelMapping = () => {
  modelMappings.value.push({ from: '', to: '' })
}

const addOpenAICompactModelMapping = () => {
  openAICompactModelMappings.value.push({ from: '', to: '' })
}

const removeOpenAICompactModelMapping = (index: number) => {
  openAICompactModelMappings.value.splice(index, 1)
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
  const existing = new Set(headerOverrideRows.value.map((row) => row.name.trim().toLowerCase()).filter(Boolean))
  for (const row of getHeaderOverrideTemplate(form.platform)) {
    if (!existing.has(row.name)) {
      headerOverrideRows.value.push(row)
      existing.add(row.name)
    }
  }
}

const applyHeaderOverrideCredentials = (
  credentials: Record<string, unknown>,
  platform: AccountPlatform,
  type: AccountType,
  mode: 'create' | 'edit'
): boolean => {
	if (!isHeaderOverrideCapable(platform, type)) {
    return true
  }
  if (headerOverrideEnabled.value) {
    const validationError = validateHeaderOverrideRows(headerOverrideRows.value)
    if (validationError) {
      appStore.showError(t(`admin.accounts.headerOverride.${validationError}`))
      return false
    }
  }
  applyHeaderOverride(credentials, headerOverrideEnabled.value, headerOverrideRows.value, mode)
  return true
}

const addPresetMapping = (from: string, to: string) => {
  if (modelMappings.value.some((m) => m.from === from)) {
    appStore.showInfo(t('admin.accounts.mappingExists', { model: from }))
    return
  }
  modelMappings.value.push({ from, to })
}

const addAntigravityModelMapping = () => {
  antigravityModelMappings.value.push({ from: '', to: '' })
}

const removeAntigravityModelMapping = (index: number) => {
  antigravityModelMappings.value.splice(index, 1)
}

const addAntigravityPresetMapping = (from: string, to: string) => {
  if (antigravityModelMappings.value.some((m) => m.from === from)) {
    appStore.showInfo(t('admin.accounts.mappingExists', { model: from }))
    return
  }
  antigravityModelMappings.value.push({ from, to })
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

const splitTempUnschedKeywords = (value: string) => {
  return value
    .split(/[,;]/)
    .map((item) => item.trim())
    .filter((item) => item.length > 0)
}

const needsMixedChannelCheck = (platform: AccountPlatform) => platform === 'antigravity' || platform === 'anthropic'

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
    opts.message || opts.response?.message || t('admin.accounts.failedToCreate')
  mixedChannelWarningAction.value = opts.onConfirm
  showMixedChannelWarning.value = true
}

const upstreamRequestIdHeader = ref('')
const upstreamGroupSyncEnabled = ref(false)
const canSyncUpstreamGroup = computed(() =>
  form.type === 'apikey' && form.platform !== 'typesafe' && !getAdditionalProvider(form.platform) && !imagePoolModeEnabled.value
)
watch(() => [form.platform, form.type], () => { upstreamGroupSyncEnabled.value = false })
const withUpstreamRequestIdHeader = (extra?: Record<string, unknown>) => {
  const header = upstreamRequestIdHeader.value.trim()
  return header ? { ...extra, upstream_request_id_header: header } : extra
}

const createConfiguredAccount = (payload: CreateAccountRequest) => {
  let extra = withUpstreamRequestIdHeader(payload.extra)
  if (payload.platform === 'openai' && (payload.type === 'oauth' || payload.type === 'apikey')) {
    for (const [key, value] of [
      ['auto_pause_5h_threshold', newOpenAIQuotaThreshold5h.value],
      ['auto_pause_7d_threshold', newOpenAIQuotaThreshold7d.value]
    ] as const) {
      if (typeof value === 'number' && Number.isFinite(value) && value > 0 && value <= 100) {
        extra = { ...extra, [key]: value / 100 }
      }
    }
  }
  if (canSyncUpstreamGroup.value && upstreamBillingAutoProbeEnabled.value && upstreamGroupSyncEnabled.value) {
    return adminAPI.accounts.create({ ...payload, extra: { ...extra, upstream_billing_group_sync_enabled: true } })
  }
  return adminAPI.accounts.create(extra === payload.extra ? payload : { ...payload, extra })
}

let codexPATVerification: AbortController | undefined

const withAntigravityConfirmFlag = (payload: CreateAccountRequest): CreateAccountRequest => {
  if (needsMixedChannelCheck(payload.platform) && antigravityMixedChannelConfirmed.value) {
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
  if (!needsMixedChannelCheck(form.platform)) {
    return true
  }
  if (antigravityMixedChannelConfirmed.value) {
    return true
  }

  try {
    const result = await adminAPI.accounts.checkMixedChannelRisk({
      platform: form.platform,
      group_ids: form.group_ids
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
    appStore.showError(error.response?.data?.message || error.response?.data?.detail || t('admin.accounts.failedToCreate'))
    return false
  }
}

const submitCreateAccount = async (payload: CreateAccountRequest) => {
  submitting.value = true
  try {
    await createConfiguredAccount(withAntigravityConfirmFlag(payload))
    appStore.showSuccess(t('admin.accounts.accountCreated'))
    emit('created')
    handleClose()
  } catch (error: any) {
    if (error.response?.status === 409 && error.response?.data?.error === 'mixed_channel_warning' && needsMixedChannelCheck(form.platform)) {
      openMixedChannelDialog({
        message: error.response?.data?.message,
        onConfirm: async () => {
          antigravityMixedChannelConfirmed.value = true
          await submitCreateAccount(payload)
        }
      })
      return
    }
    appStore.showError(error.response?.data?.message || error.response?.data?.detail || t('admin.accounts.failedToCreate'))
  } finally {
    submitting.value = false
  }
}

// Methods
const resetForm = () => {
  openAIRelayServiceTier.value = false
  upstreamRequestIdHeader.value = ''
  upstreamGroupSyncEnabled.value = false
  antigravityProjectId.value = ''
  step.value = 1
  form.name = ''
  form.notes = ''
  form.platform = 'anthropic'
  form.type = 'oauth'
  form.credentials = {}
  form.proxy_id = null
  form.concurrency = 10
  form.load_factor = null
  form.priority = 1
  form.rate_multiplier = 1
  form.group_ids = []
  form.expires_at = null
  accountCategory.value = 'oauth-based'
  addMethod.value = 'oauth'
  apiKeyBaseUrl.value = 'https://api.anthropic.com'
  geminiCacheEnabled.value = false
  geminiCacheTTL.value = 86400
  apiKeyValue.value = ''
  editQuotaLimit.value = null
  editQuotaDailyLimit.value = null
  editQuotaWeeklyLimit.value = null
  editDailyResetMode.value = null
  editDailyResetHour.value = null
  editWeeklyResetMode.value = null
  editWeeklyResetDay.value = null
  editWeeklyResetHour.value = null
  editResetTimezone.value = null
  modelMappings.value = []
  openAICompactModelMappings.value = []
  modelRestrictionMode.value = 'whitelist'
  allowedModels.value = [...claudeModels] // Default fill related models

  antigravityModelRestrictionMode.value = 'mapping'
  antigravityWhitelistModels.value = []
  fetchAntigravityDefaultMappings().then(mappings => {
    antigravityModelMappings.value = [...mappings]
  })
  poolModeEnabled.value = false
  poolSoftCooldownEnabled.value = true
  poolSoftCooldownErrorThreshold.value = DEFAULT_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD
  imagePoolModeEnabled.value = false
  promptCacheBoostEnabled.value = false
  promptCacheCreationOptimizationEnabled.value = false
  promptCacheCreationOptimizationMode.value = 'reduce'
  downstreamCacheMarkupEnabled.value = false
  downstreamCacheMarkupThresholdTokens.value = 100000
  downstreamCacheMarkupPercent.value = 0
  clearOpenAIPromptCacheAdvancedOptions()
  promptCacheBoostAggressiveEnabled.value = false
  promptCacheBoostUpstreamHitPriorityEnabled.value = false
  upstreamStrongIsolationEnabled.value = false
  upstreamConcurrencyRaceEnabled.value = false
  upstreamConcurrencyRaceRetryDelayMs.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_DELAY_MS
  upstreamConcurrencyRaceMaxElapsedMs.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_MAX_ELAPSED_MS
  upstreamConcurrencyRaceRetryCount.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_RETRY_COUNT
  poolModeRetryCount.value = DEFAULT_POOL_MODE_RETRY_COUNT
  poolSoftCooldownErrorThreshold.value = DEFAULT_POOL_SOFT_COOLDOWN_ERROR_THRESHOLD
  poolModeRetryStatusCodes.value = [...DEFAULT_POOL_MODE_RETRY_STATUS_CODES]
  poolModeRetryStatusCodesInput.value = ''
  poolModeBuiltinRetryEnabled.value = true
  upstreamConcurrencyRaceRules.value = DEFAULT_UPSTREAM_CONCURRENCY_RACE_RULES.map(rule => ({ ...rule }))
  upstreamConcurrencyRaceTransportEnabled.value = true
  upstreamConcurrencyRaceTransportRetryCount.value = 1
  customErrorCodesEnabled.value = false
  selectedErrorCodes.value = []
  customErrorCodeInput.value = null
  headerOverrideEnabled.value = false
  headerOverrideRows.value = []
  interceptWarmupRequests.value = false
  autoPauseOnExpired.value = true
  newOpenAIQuotaThreshold5h.value = null
  newOpenAIQuotaThreshold7d.value = null
  upstreamBillingAutoProbeEnabled.value = true
  openaiPassthroughEnabled.value = false
  openaiPassthroughModelFilterEnabled.value = false
  openaiFlattenNamespacesEnabled.value = false
  openAIImagesURLToBase64Enabled.value = false
  openAIImageSizeTiers.value = readOpenAIImageSizeTiers(undefined)
  codexFingerprintMode.value = 'off'
  codexRequestCompression.value = false
  createPlanType.value = ''
  openAILongContextBillingEnabled.value = false
  openAILongContextBillingTouched.value = false
  openAIResponsesPassthroughCompatEnabled.value = false
  openAIResponsesArgumentsObjectCompatEnabled.value = false
  openAICompactMode.value = 'auto'
  openAIResponsesMode.value = 'auto'
  openAIImageInputModels.value = ''
  openAIEndpointCapabilities.value = ['chat_completions', 'embeddings']
  seedanceEnabled.value = false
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
  resetOpenAIFirstTokenTimeoutStages('oauth')
  openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value = false
  resetOpenAIFirstTokenTimeoutPlaceholderMs('apikey')
  resetOpenAIFirstTokenTimeoutPlaceholderGuard('apikey')
  resetOpenAIAPIKeyFirstTokenTimeoutStages()
  codexCLIOnlyEnabled.value = false
  codexCLIOnlyAllowClaudeCodeEnabled.value = false
  videoRelayEnabled.value = false
  codexVideoReadBridgeMode.value = 'inherit'
  anthropicPassthroughEnabled.value = false
  anthropicKiroEnabled.value = false
  anthropicAPIKeyAuthScheme.value = 'x_api_key'
  webSearchEmulationMode.value = 'default'
  // Reset quota control state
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
  allowOverages.value = false
  antigravityAccountType.value = 'oauth'
  upstreamBaseUrl.value = ''
  upstreamApiKey.value = ''
  vertexServiceAccountJson.value = ''
  vertexProjectId.value = ''
  vertexClientEmail.value = ''
  vertexLocation.value = 'global'
  tempUnschedEnabled.value = false
  tempUnschedRules.value = []
  geminiOAuthType.value = 'code_assist'
  geminiTierGoogleOne.value = 'google_one_free'
  geminiTierGcp.value = 'gcp_standard'
  geminiTierAIStudio.value = 'aistudio_free'
  oauth.resetState()
  openaiOAuth.resetState()
  geminiOAuth.resetState()
  antigravityOAuth.resetState()
  oauthFlowRef.value?.reset()
  antigravityMixedChannelConfirmed.value = false
  clearMixedChannelDialog()
}

const handleClose = () => {
  codexPATVerification?.abort()
  antigravityMixedChannelConfirmed.value = false
  clearMixedChannelDialog()
  emit('close')
}

const buildOpenAIExtra = (base?: Record<string, unknown>): Record<string, unknown> | undefined => {
  if (form.platform !== 'openai') {
    return base
  }

  const extra: Record<string, unknown> = { ...(base || {}) }
  delete extra.codex_video_read_bridge_enabled
  if (isOpenAIAPIKeyCreate.value && videoRelayEnabled.value && !videoRelayBlocked.value) {
    extra.codex_video_read_bridge = true
  } else if (isOpenAIOAuthCreate.value && codexVideoReadBridgeMode.value !== 'inherit') {
    extra.codex_video_read_bridge = codexVideoReadBridgeMode.value === 'enabled'
  } else {
    delete extra.codex_video_read_bridge
  }
  if (isOpenAIOAuthCreate.value) {
    const firstTokenStage = openaiOAuthFirstTokenTimeoutStageConfig.value.stages[0]
    extra.openai_oauth_responses_websockets_v2_mode = openaiOAuthResponsesWebSocketV2Mode.value
    extra.openai_oauth_responses_websockets_v2_enabled = isOpenAIWSModeEnabled(openaiOAuthResponsesWebSocketV2Mode.value)
    if (openaiOAuthChatGPTPreambleFlushEnabled.value) {
      extra.openai_oauth_chatgpt_preamble_flush_enabled = true
    } else {
      delete extra.openai_oauth_chatgpt_preamble_flush_enabled
    }
    if (openaiOAuthChatGPTSSECommentPreflushEnabled.value) {
      extra.openai_oauth_chatgpt_sse_comment_preflush_enabled = true
    } else {
      delete extra.openai_oauth_chatgpt_sse_comment_preflush_enabled
    }
    if (openaiOAuthChatGPTSafeTokenPlaceholderEnabled.value) {
      extra.openai_oauth_chatgpt_safe_token_placeholder_enabled = true
    } else {
      delete extra.openai_oauth_chatgpt_safe_token_placeholder_enabled
    }
    if (openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled.value) {
      extra.openai_oauth_chatgpt_first_token_timeout_placeholder_enabled = true
      extra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_enabled =
        openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled.value
      extra.openai_oauth_chatgpt_first_token_timeout_placeholder_ms =
        normalizeOpenAIFirstTokenTimeoutPlaceholderMs(firstTokenStage.placeholder_ms)
      extra.openai_oauth_chatgpt_first_token_timeout_placeholder_stages = openaiOAuthFirstTokenTimeoutStageConfig.value.stages.map((stage, index) => ({ ...stage, stage: index + 1 }))
      if (openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled.value) {
        extra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms =
          normalizeOpenAIFirstTokenTimeoutPlaceholderGuardMaxMs(firstTokenStage.guard_max_ms)
      } else {
        delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms
      }
    } else {
      delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_enabled
      delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_ms
      delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_enabled
      delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms
      delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_stages
    }
    delete extra.openai_apikey_preamble_flush_enabled
    delete extra.openai_apikey_sse_comment_preflush_enabled
    delete extra.openai_apikey_safe_token_placeholder_enabled
    delete extra.openai_apikey_first_token_timeout_placeholder_enabled
    delete extra.openai_apikey_first_token_timeout_placeholder_ms
    delete extra.openai_apikey_first_token_timeout_placeholder_guard_enabled
    delete extra.openai_apikey_first_token_timeout_placeholder_guard_max_ms
    delete extra.openai_apikey_first_token_timeout_placeholder_stages
    delete extra.openai_apikey_responses_websockets_v2_mode
    delete extra.openai_apikey_responses_websockets_v2_enabled
  } else if (isOpenAIAPIKeyCreate.value) {
    const firstTokenStage = openaiAPIKeyFirstTokenTimeoutStageConfig.value.stages[0]
    if (
      !imagePoolModeEnabled.value &&
      openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value
    ) {
      extra.openai_apikey_first_token_timeout_placeholder_stages = openaiAPIKeyFirstTokenTimeoutStageConfig.value.stages.map(
        (stage, index) => ({ ...stage, stage: index + 1 })
      )
    } else {
      delete extra.openai_apikey_first_token_timeout_placeholder_stages
    }
    extra.openai_apikey_responses_websockets_v2_mode = openaiAPIKeyResponsesWebSocketV2Mode.value
    extra.openai_apikey_responses_websockets_v2_enabled = isOpenAIWSModeEnabled(openaiAPIKeyResponsesWebSocketV2Mode.value)
    if (!imagePoolModeEnabled.value && openaiAPIKeyPreambleFlushEnabled.value) {
      extra.openai_apikey_preamble_flush_enabled = true
    } else {
      delete extra.openai_apikey_preamble_flush_enabled
    }
    if (!imagePoolModeEnabled.value && openaiAPIKeySSECommentPreflushEnabled.value) {
      extra.openai_apikey_sse_comment_preflush_enabled = true
    } else {
      delete extra.openai_apikey_sse_comment_preflush_enabled
    }
    if (!imagePoolModeEnabled.value && openaiAPIKeySafeTokenPlaceholderEnabled.value) {
      extra.openai_apikey_safe_token_placeholder_enabled = true
    } else {
      delete extra.openai_apikey_safe_token_placeholder_enabled
    }
    if (!imagePoolModeEnabled.value && openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value) {
      extra.openai_apikey_first_token_timeout_placeholder_enabled = true
      extra.openai_apikey_first_token_timeout_placeholder_guard_enabled =
        openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled.value
      extra.openai_apikey_first_token_timeout_placeholder_ms =
        normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderMs(firstTokenStage.placeholder_ms)
      if (openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled.value) {
        extra.openai_apikey_first_token_timeout_placeholder_guard_max_ms =
          normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMs(firstTokenStage.guard_max_ms)
      } else {
        delete extra.openai_apikey_first_token_timeout_placeholder_guard_max_ms
      }
    } else {
      delete extra.openai_apikey_first_token_timeout_placeholder_enabled
      delete extra.openai_apikey_first_token_timeout_placeholder_ms
      delete extra.openai_apikey_first_token_timeout_placeholder_guard_enabled
      delete extra.openai_apikey_first_token_timeout_placeholder_guard_max_ms
    }
    delete extra.openai_oauth_chatgpt_preamble_flush_enabled
    delete extra.openai_oauth_chatgpt_sse_comment_preflush_enabled
    delete extra.openai_oauth_chatgpt_safe_token_placeholder_enabled
    delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_enabled
    delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_ms
    delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_enabled
    delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms
    delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_stages
    delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_use_gateway_default
    delete extra.openai_oauth_responses_websockets_v2_mode
    delete extra.openai_oauth_responses_websockets_v2_enabled
  } else {
    delete extra.openai_oauth_responses_websockets_v2_mode
    delete extra.openai_oauth_responses_websockets_v2_enabled
    delete extra.openai_oauth_chatgpt_preamble_flush_enabled
    delete extra.openai_oauth_chatgpt_sse_comment_preflush_enabled
    delete extra.openai_oauth_chatgpt_safe_token_placeholder_enabled
    delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_enabled
    delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_ms
    delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_enabled
    delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms
    delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_stages
    delete extra.openai_oauth_chatgpt_first_token_timeout_placeholder_use_gateway_default
    delete extra.openai_apikey_responses_websockets_v2_mode
    delete extra.openai_apikey_responses_websockets_v2_enabled
    delete extra.openai_apikey_preamble_flush_enabled
    delete extra.openai_apikey_sse_comment_preflush_enabled
    delete extra.openai_apikey_safe_token_placeholder_enabled
    delete extra.openai_apikey_first_token_timeout_placeholder_enabled
    delete extra.openai_apikey_first_token_timeout_placeholder_ms
    delete extra.openai_apikey_first_token_timeout_placeholder_guard_enabled
    delete extra.openai_apikey_first_token_timeout_placeholder_guard_max_ms
    delete extra.openai_apikey_first_token_timeout_placeholder_stages
    delete extra.openai_apikey_first_token_timeout_placeholder_use_gateway_default
  }
  // 清理兼容旧键，统一改用分类型开关。
  delete extra.responses_websockets_v2_enabled
  delete extra.openai_ws_enabled
  if (isOpenAIRequestPathCreate.value && openaiPassthroughEnabled.value) {
    extra.openai_passthrough = true
  } else {
    delete extra.openai_passthrough
    delete extra.openai_oauth_passthrough
  }
  if (isOpenAIRequestPathCreate.value && openaiPassthroughEnabled.value && !imagePoolModeEnabled.value && openaiPassthroughModelFilterEnabled.value) {
    extra.openai_passthrough_model_filter = true
  }
  if (isOpenAIOAuthCreate.value && openaiFlattenNamespacesEnabled.value) extra.openai_responses_flatten_namespaces = true
  if (isOpenAIAPIKeyCreate.value && openAIImagesURLToBase64Enabled.value) extra.images_url_to_b64_json = true
  if (isOpenAIRequestPathCreate.value) applyOpenAIImageSizeTiersToExtra(extra, openAIImageSizeTiers.value)
  if (isOpenAIRequestPathCreate.value) {
    extra.openai_long_context_billing_enabled = openAILongContextBillingEnabled.value
  } else {
    delete extra.openai_long_context_billing_enabled
  }
  if (isOpenAIAPIKeyCreate.value && isCustomOpenAIBaseUrl(apiKeyBaseUrl.value) && openAIRelayServiceTier.value) {
    extra[OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_EXTRA_KEY] = true
  } else {
    delete extra[OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_EXTRA_KEY]
  }
  if (
    isOpenAIRequestPathCreate.value &&
    openaiPassthroughEnabled.value &&
    openAIResponsesPassthroughCompatEnabled.value
  ) {
    extra.openai_responses_passthrough_compat = true
  } else {
    delete extra.openai_responses_passthrough_compat
  }
  if (
    isOpenAIRequestPathCreate.value &&
    openaiPassthroughEnabled.value &&
    openAIResponsesArgumentsObjectCompatEnabled.value
  ) {
    extra.openai_responses_arguments_object_compat = true
  } else {
    delete extra.openai_responses_arguments_object_compat
  }

  if (isOpenAIOAuthCreate.value && codexCLIOnlyEnabled.value) {
    extra.codex_cli_only = true
  } else {
    delete extra.codex_cli_only
  }
  if (isOpenAIOAuthLikeCreate.value && codexFingerprintMode.value !== 'off') {
    extra.codex_fingerprint_mode = codexFingerprintMode.value
  } else {
    delete extra.codex_fingerprint_mode
  }
  if (isOpenAIOAuthLikeCreate.value && codexRequestCompression.value) {
    extra.codex_request_compression = true
  }
  if (
    isOpenAIOAuthCreate.value &&
    codexCLIOnlyEnabled.value &&
    codexCLIOnlyAllowClaudeCodeEnabled.value
  ) {
    extra.codex_cli_only_allowed_clients = ['claude_code']
  } else {
    delete extra.codex_cli_only_allowed_clients
  }
  if (isOpenAIRequestPathCreate.value && openAICompactMode.value !== 'auto') {
    extra.openai_compact_mode = openAICompactMode.value
  } else {
    delete extra.openai_compact_mode
  }

  if (isOpenAIAPIKeyCreate.value) {
    const imageInputModels = Array.from(new Set(openAIImageInputModels.value.split(/\r?\n/).map(model => model.trim()).filter(Boolean)))
    if (imageInputModels.length > 64 || imageInputModels.some(model => model.length > 160)) {
      throw new Error(t('admin.accounts.openai.imageInputModelsLimit'))
    }
    if (imageInputModels.length > 0) {
      extra.image_input_models = imageInputModels
    }
  }

  if (
    isOpenAIAPIKeyCreate.value &&
    openAITextGenerationCapabilityEnabled.value &&
    openAIResponsesMode.value !== 'auto'
  ) {
    extra.openai_responses_mode = openAIResponsesMode.value
  } else {
    delete extra.openai_responses_mode
  }

  if (
    isOpenAIOAuthCreate.value &&
    openaiOAuthChatGPTFirstTokenTimeoutPlaceholderEnabled.value &&
    openaiOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabled.value
  ) {
    const stageError = validateOpenAIApiKeyFirstTokenTimeoutStageConfig(openaiOAuthFirstTokenTimeoutStageConfig.value, t)
    if (stageError) {
      appStore.showError(stageError)
      return
    }
  }

  return Object.keys(extra).length > 0 ? extra : undefined
}

const buildOpenAICodexImportExtra = (): Record<string, unknown> | undefined => {
  const extra = buildOpenAIExtra()
  if (!extra) return undefined
  if (!openAILongContextBillingTouched.value) {
    delete extra.openai_long_context_billing_enabled
  }
  return Object.keys(extra).length > 0 ? extra : undefined
}

const applyOpenAIPlanTypeOverride = (credentials: Record<string, unknown>) => {
  if (isOpenAIOAuthLikeCreate.value && createPlanType.value) {
    credentials.plan_type = createPlanType.value
  }
}

const applyPlatformCacheBoostAndIsolationCredentials = (credentials: Record<string, unknown>) => {
  if (!showPromptCacheBoostToggle.value && !showUpstreamStrongIsolationToggle.value) {
    return
  }
  const cacheEnabledKey = form.platform === 'anthropic' ? 'anthropic_cache_boost_enabled' : 'prompt_cache_boost_enabled'
  const cacheLevelKey = form.platform === 'anthropic' ? 'anthropic_cache_boost_level' : 'prompt_cache_boost_level'
  const upstreamHitPriorityKey = form.platform === 'anthropic' ? 'anthropic_cache_boost_upstream_hit_priority_enabled' : 'prompt_cache_boost_upstream_hit_priority_enabled'
  const isolationKey = form.platform === 'anthropic' ? 'anthropic_upstream_strong_isolation_enabled' : 'upstream_strong_isolation_enabled'
  const staleKeys = form.platform === 'anthropic'
    ? ['prompt_cache_boost_enabled', 'prompt_cache_boost_level', 'prompt_cache_boost_upstream_hit_priority_enabled', 'prompt_cache_smart_routing_enabled', 'prompt_cache_account_relay_enabled', 'prompt_cache_key_optimization_enabled', 'prompt_cache_long_context_enhancement_enabled', 'upstream_strong_isolation_enabled']
    : ['anthropic_cache_boost_enabled', 'anthropic_cache_boost_level', 'anthropic_cache_boost_upstream_hit_priority_enabled', 'anthropic_upstream_strong_isolation_enabled']
  staleKeys.forEach((key) => {
    delete credentials[key]
  })
  if (promptCacheBoostEnabled.value) {
    credentials[cacheEnabledKey] = true
    if (promptCacheBoostAggressiveEnabled.value) {
      credentials[cacheLevelKey] = 'aggressive'
      if (promptCacheBoostUpstreamHitPriorityEnabled.value) {
        credentials[upstreamHitPriorityKey] = true
      } else {
        delete credentials[upstreamHitPriorityKey]
      }
    } else {
      delete credentials[cacheLevelKey]
      delete credentials[upstreamHitPriorityKey]
    }
  } else {
    delete credentials[cacheEnabledKey]
    delete credentials[cacheLevelKey]
    delete credentials[upstreamHitPriorityKey]
  }
  const openAICacheFeatureKeys = [
    'prompt_cache_smart_routing_enabled',
    'prompt_cache_account_relay_enabled',
    'prompt_cache_key_optimization_enabled',
    'prompt_cache_long_context_enhancement_enabled'
  ]
  openAICacheFeatureKeys.forEach((key) => delete credentials[key])
  if (form.platform === 'openai' && promptCacheBoostEnabled.value && promptCacheBoostAggressiveEnabled.value && promptCacheBoostUpstreamHitPriorityEnabled.value) {
    if (promptCacheSmartRoutingEnabled.value) credentials.prompt_cache_smart_routing_enabled = true
    if (promptCacheSmartRoutingEnabled.value && promptCacheAccountRelayEnabled.value) credentials.prompt_cache_account_relay_enabled = true
    if (promptCacheKeyOptimizationEnabled.value) credentials.prompt_cache_key_optimization_enabled = true
    if (promptCacheLongContextEnhancementEnabled.value) credentials.prompt_cache_long_context_enhancement_enabled = true
  }
  if (upstreamStrongIsolationEnabled.value) {
    credentials[isolationKey] = true
  } else {
    delete credentials[isolationKey]
  }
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

const applyOpenAIOAuthPromptCacheAndIsolationCredentials = (credentials: Record<string, unknown>) => {
  if (!isOpenAIOAuthCreate.value && !isAnthropicOAuthBasedCreate.value) {
    return
  }
  applyPlatformCacheBoostAndIsolationCredentials(credentials)
  applyPromptCacheCreationOptimizationCredentials(credentials)
  applyDownstreamCacheMarkupCredentials(credentials)
}

const buildAnthropicExtra = (base?: Record<string, unknown>): Record<string, unknown> | undefined => {
  if (form.platform !== 'anthropic' || accountCategory.value !== 'apikey') {
    return base
  }

  const extra: Record<string, unknown> = { ...(base || {}) }
  if (anthropicPassthroughEnabled.value) {
    extra.anthropic_passthrough = true
  } else {
    delete extra.anthropic_passthrough
  }
  if (anthropicKiroEnabled.value) {
    extra.anthropic_kiro = true
  } else {
    extra.anthropic_kiro = false
  }
  if (anthropicAPIKeyAuthScheme.value === 'authorization_bearer') {
    extra.anthropic_apikey_auth_scheme = 'authorization_bearer'
  } else {
    delete extra.anthropic_apikey_auth_scheme
  }
  if (webSearchEmulationMode.value === 'default') {
    delete extra.web_search_emulation
  } else {
    extra.web_search_emulation = webSearchEmulationMode.value
  }

  return Object.keys(extra).length > 0 ? extra : undefined
}

// CN providers share the API-key account type, while these values describe the
// upstream plan/protocol selected in the admin UI. Keep them in `extra` so an
// edit round-trip does not lose the choice; the existing gateway still uses its
// established Chat Completions dispatch path by default.
const buildCNProviderExtra = (base?: Record<string, unknown>): Record<string, unknown> | undefined => {
  if (!isCNProvider.value) return base
  const extra: Record<string, unknown> = { ...(base || {}) }
  extra.cn_billing_mode = form.platform === 'opencode_go' && openCodeMode.value === 'go' ? 'coding_plan' : cnBillingMode.value
  extra.cn_api_mode = cnApiMode.value
  if (cnApiMode.value === 'adaptive') {
    extra.cn_api_base_urls = Object.fromEntries(cnAdaptiveProtocolOptions.value.map(option => [option.value, (adaptiveBaseUrls.value[option.value] || option.url).trim()]))
    extra.cn_api_base_url_overrides = Object.fromEntries(cnAdaptiveProtocolOptions.value.map(option => [option.value, adaptiveBaseUrlOverrides.value[option.value] === true]))
  } else {
    delete extra.cn_api_base_urls
  }
  return Object.keys(extra).length > 0 ? extra : undefined
}

// Helper function to create account with mixed channel warning handling
const doCreateAccount = async (payload: CreateAccountRequest) => {
  const canContinue = await ensureAntigravityMixedChannelConfirmed(async () => {
    await submitCreateAccount(payload)
  })
  if (!canContinue) {
    return
  }
  await submitCreateAccount(payload)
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

const normalizePoolModeRetryCount = (value: number) => {
  if (!Number.isFinite(value)) {
    return DEFAULT_POOL_MODE_RETRY_COUNT
  }
  const normalized = Math.trunc(value)
  if (normalized < 0) {
    return 0
  }
  if (normalized > MAX_POOL_MODE_RETRY_COUNT) {
    return MAX_POOL_MODE_RETRY_COUNT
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

const applyVertexServiceAccountJson = (value: string) => {
  const raw = value.trim()
  if (!raw) {
    vertexProjectId.value = ''
    vertexClientEmail.value = ''
    return false
  }
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>
    const projectId = typeof parsed.project_id === 'string' ? parsed.project_id.trim() : ''
    const clientEmail = typeof parsed.client_email === 'string' ? parsed.client_email.trim() : ''
    const privateKey = typeof parsed.private_key === 'string' ? parsed.private_key.trim() : ''
    if (!projectId || !clientEmail || !privateKey) {
      appStore.showError(t('admin.accounts.vertexSaJsonMissingFields'))
      return false
    }
    vertexProjectId.value = projectId
    vertexClientEmail.value = clientEmail
    vertexServiceAccountJson.value = JSON.stringify(parsed)
    return true
  } catch {
    appStore.showError(t('admin.accounts.vertexSaJsonInvalid'))
    return false
  }
}

const parseVertexServiceAccountJson = () => applyVertexServiceAccountJson(vertexServiceAccountJson.value)

const handleVertexServiceAccountFile = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  try {
    applyVertexServiceAccountJson(await file.text())
  } finally {
    input.value = ''
  }
}

const handleVertexServiceAccountDrop = async (event: DragEvent) => {
  vertexServiceAccountDragActive.value = false
  const file = event.dataTransfer?.files?.[0]
  if (!file) return
  applyVertexServiceAccountJson(await file.text())
}

const handleSubmit = async () => {
  if (form.platform === 'opencode_go' && !validOpenCodeRules(openCodeRules.value)) {
    appStore.showError(t('admin.accounts.openCode.invalidRules'))
    return
  }
  // For OAuth-based type, handle OAuth flow (goes to step 2)
  if (isOAuthFlow.value) {
    if (!form.name.trim()) {
      appStore.showError(t('admin.accounts.pleaseEnterAccountName'))
      return
    }
    if (form.platform === 'grok' && !validateGrokOAuthUpstreamConfig()) return
    const canContinue = await ensureAntigravityMixedChannelConfirmed(async () => {
      step.value = 2
    })
    if (!canContinue) {
      return
    }
    step.value = 2
    return
  }

  if (
    isOpenAIAPIKeyCreate.value &&
    !imagePoolModeEnabled.value &&
    openaiAPIKeyFirstTokenTimeoutPlaceholderEnabled.value &&
    openaiAPIKeyFirstTokenTimeoutPlaceholderGuardEnabled.value
  ) {
    const stageError = validateOpenAIApiKeyFirstTokenTimeoutStageConfig(openaiAPIKeyFirstTokenTimeoutStageConfig.value, t)
    if (stageError) {
      appStore.showError(stageError)
      return
    }
  }

  // For Bedrock type, create directly
  if (form.platform === 'anthropic' && accountCategory.value === 'bedrock') {
    if (!form.name.trim()) {
      appStore.showError(t('admin.accounts.pleaseEnterAccountName'))
      return
    }

    const credentials: Record<string, unknown> = {
      auth_mode: bedrockAuthMode.value,
      aws_region: bedrockRegion.value.trim() || 'us-east-1',
    }

    if (bedrockAuthMode.value === 'sigv4') {
      if (!bedrockAccessKeyId.value.trim()) {
        appStore.showError(t('admin.accounts.bedrockAccessKeyIdRequired'))
        return
      }
      if (!bedrockSecretAccessKey.value.trim()) {
        appStore.showError(t('admin.accounts.bedrockSecretAccessKeyRequired'))
        return
      }
      credentials.aws_access_key_id = bedrockAccessKeyId.value.trim()
      credentials.aws_secret_access_key = bedrockSecretAccessKey.value.trim()
      if (bedrockSessionToken.value.trim()) {
        credentials.aws_session_token = bedrockSessionToken.value.trim()
      }
    } else {
      if (!bedrockApiKeyValue.value.trim()) {
        appStore.showError(t('admin.accounts.bedrockApiKeyRequired'))
        return
      }
      credentials.api_key = bedrockApiKeyValue.value.trim()
    }

    if (bedrockForceGlobal.value) {
      credentials.aws_force_global = 'true'
    }

    // Model mapping
    const modelMapping = buildModelMappingObject(
      modelRestrictionMode.value, allowedModels.value, modelMappings.value
    )
    if (modelMapping) {
      credentials.model_mapping = modelMapping
    }

    // Pool mode
    if (poolModeEnabled.value) {
      credentials.pool_mode = true
      credentials.pool_soft_cooldown_enabled = poolSoftCooldownEnabled.value
      if (poolSoftCooldownEnabled.value) {
        credentials.pool_soft_cooldown_error_threshold = normalizePoolSoftCooldownErrorThreshold(poolSoftCooldownErrorThreshold.value)
      }
      credentials.pool_mode_retry_count = normalizePoolModeRetryCount(poolModeRetryCount.value)
      const parsedRetryStatusCodes = parsePoolModeRetryStatusCodes(poolModeRetryStatusCodesInput.value)
      if (parsedRetryStatusCodes.length > 0) {
        credentials.pool_mode_retry_status_codes = parsedRetryStatusCodes
      }
    }

    applyInterceptWarmup(credentials, interceptWarmupRequests.value, 'create')

    await createAccountAndFinish('anthropic', 'bedrock' as AccountType, credentials)
    return
  }

  // For Antigravity upstream type, create directly
  if (form.platform === 'antigravity' && antigravityAccountType.value === 'upstream') {
    if (!form.name.trim()) {
      appStore.showError(t('admin.accounts.pleaseEnterAccountName'))
      return
    }
    if (!upstreamBaseUrl.value.trim()) {
      appStore.showError(t('admin.accounts.upstream.pleaseEnterBaseUrl'))
      return
    }
    if (!upstreamApiKey.value.trim()) {
      appStore.showError(t('admin.accounts.upstream.pleaseEnterApiKey'))
      return
    }

    // Build upstream credentials (and optional model restriction)
    const credentials: Record<string, unknown> = {
      base_url: upstreamBaseUrl.value.trim(),
      api_key: upstreamApiKey.value.trim()
    }

    // Antigravity 只使用映射模式
    const antigravityModelMapping = buildModelMappingObject(
      'mapping',
      [],
      antigravityModelMappings.value
    )
    if (antigravityModelMapping) {
      credentials.model_mapping = antigravityModelMapping
    }

    applyInterceptWarmup(credentials, interceptWarmupRequests.value, 'create')

    const extra = buildAntigravityExtra()
    await createAccountAndFinish(form.platform, 'apikey', credentials, extra)
    return
  }

  if ((form.platform === 'gemini' || form.platform === 'anthropic') && accountCategory.value === 'service_account') {
    if (!form.name.trim()) {
      appStore.showError(t('admin.accounts.pleaseEnterAccountName'))
      return
    }
    if (form.platform === 'gemini' && vertexAuthMode.value === 'apikey') {
      if (!vertexApiKey.value.trim()) { appStore.showError(t('admin.accounts.pleaseEnterApiKey')); return }
      await createAccountAndFinish(form.platform, 'service_account' as AccountType, {
        auth_mode: 'apikey', api_key: vertexApiKey.value.trim(), project_id: vertexProjectId.value.trim(), location: vertexLocation.value.trim(), tier_id: 'vertex'
      })
      return
    }
    if (!parseVertexServiceAccountJson()) {
      return
    }
    if (!vertexLocation.value.trim()) {
      appStore.showError(t('admin.accounts.vertexLocationRequired'))
      return
    }
    const credentials: Record<string, unknown> = {
      auth_mode: 'service_account',
      service_account_json: vertexServiceAccountJson.value.trim(),
      project_id: vertexProjectId.value.trim(),
      client_email: vertexClientEmail.value.trim(),
      location: vertexLocation.value.trim(),
      tier_id: 'vertex'
    }
    await createAccountAndFinish(form.platform, 'service_account' as AccountType, credentials)
    return
  }

  // For apikey type, create directly
  if (!apiKeyValue.value.trim()) {
    appStore.showError(t('admin.accounts.pleaseEnterApiKey'))
    return
  }

  // Determine default base URL based on platform
  const defaultBaseUrl =
    form.platform === 'openai'
      ? 'https://api.openai.com'
      : form.platform === 'gemini'
        ? 'https://generativelanguage.googleapis.com'
        : form.platform === 'grok'
          ? 'https://api.x.ai/v1'
        : form.platform === 'kimi'
          ? 'https://api.moonshot.cn/v1'
        : form.platform === 'zhipu'
          ? 'https://open.bigmodel.cn/api/paas/v4'
        : form.platform === 'deepseek'
          ? 'https://api.deepseek.com/v1'
        : form.platform === 'typesafe'
          ? 'https://api.typesafe.ai'
        : 'https://api.anthropic.com'

  // Build credentials with optional model mapping
  const credentials: Record<string, unknown> = {
    base_url: apiKeyBaseUrl.value.trim() || getAdditionalProvider(form.platform)?.baseURL || defaultBaseUrl,
    api_key: apiKeyValue.value.trim()
  }
  if (form.platform === 'opencode_go') {
    credentials.account_mode = openCodeMode.value
    credentials.protocol_rules = openCodeRules.value
  }
  if (getAdditionalProvider(form.platform)) {
    if (!validOpenCodeRules(additionalConnection.value.rules)) {
      appStore.showError(t('admin.accounts.openCode.invalidRules'))
      return
    }
    applyProviderConnection(credentials, form.platform, additionalConnection.value)
  }
  if (isCNProvider.value && cnApiMode.value === 'adaptive') {
    credentials.base_url = (adaptiveBaseUrls.value.chat_completions || defaultBaseUrl).trim()
    credentials.api_base_urls = Object.fromEntries(cnAdaptiveProtocolOptions.value.map(option => [option.value, (adaptiveBaseUrls.value[option.value] || option.url).trim()]))
  }
  if (form.platform === 'zhipu' && cnBillingMode.value === 'coding_plan') {
    if (zhipuOrganization.value.trim()) credentials.zhipu_organization = zhipuOrganization.value.trim()
    if (zhipuProject.value.trim()) credentials.zhipu_project = zhipuProject.value.trim()
  }
  if (form.platform === 'gemini') {
    if (isOfficialGeminiBaseURL(apiKeyBaseUrl.value)) credentials.tier_id = geminiTierAIStudio.value
    if (geminiCacheEnabled.value && (!Number.isInteger(geminiCacheTTL.value) || geminiCacheTTL.value < 60 || geminiCacheTTL.value > 86400)) {
      appStore.showError(t('geminiCache.capability.invalidTTL'))
      return
    }
    credentials.gemini_explicit_cache_enabled = geminiCacheEnabled.value
    credentials.gemini_explicit_cache_max_ttl_seconds = geminiCacheTTL.value
  }

  // Add model mapping if configured（OpenAI 开启自动透传时不应用）
  if (!isOpenAIModelRestrictionDisabled.value) {
    const modelMapping = buildModelMappingObject(modelRestrictionMode.value, allowedModels.value, modelMappings.value)
    if (modelMapping) {
      credentials.model_mapping = modelMapping
    }
  }
  if (form.platform === 'openai') {
    applyOpenAIEndpointCapabilities(credentials)
    const compactModelMapping = buildOpenAICompactModelMapping()
    if (compactModelMapping) {
      credentials.compact_model_mapping = compactModelMapping
    }
  }

  // Add pool mode if enabled
  if (poolModeEnabled.value) {
    if (form.platform === 'openai' && !imagePoolModeEnabled.value && upstreamConcurrencyRaceEnabled.value) {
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
    credentials.pool_mode = true
    credentials.pool_soft_cooldown_enabled = poolSoftCooldownEnabled.value
    if (poolSoftCooldownEnabled.value) {
      credentials.pool_soft_cooldown_error_threshold = normalizePoolSoftCooldownErrorThreshold(poolSoftCooldownErrorThreshold.value)
    }
    if (form.platform === 'openai' && imagePoolModeEnabled.value) {
      credentials.image_pool_mode = true
    }
    if (form.platform === 'openai' && !imagePoolModeEnabled.value && promptCacheBoostEnabled.value) {
      credentials.prompt_cache_boost_enabled = true
      if (promptCacheBoostAggressiveEnabled.value) {
        credentials.prompt_cache_boost_level = 'aggressive'
        if (promptCacheBoostUpstreamHitPriorityEnabled.value) {
          credentials.prompt_cache_boost_upstream_hit_priority_enabled = true
        }
      }
    }
    if (form.platform === 'openai' && !imagePoolModeEnabled.value && upstreamStrongIsolationEnabled.value) {
      credentials.upstream_strong_isolation_enabled = true
    }
    if (form.platform === 'openai' && !imagePoolModeEnabled.value && upstreamConcurrencyRaceEnabled.value) {
      credentials.upstream_concurrency_race_enabled = true
      credentials.upstream_concurrency_race_retry_delay_ms = normalizeUpstreamConcurrencyRaceRetryDelayMs(
        upstreamConcurrencyRaceRetryDelayMs.value
      )
      credentials.upstream_concurrency_race_max_elapsed_ms = normalizeUpstreamConcurrencyRaceMaxElapsedMs(
        upstreamConcurrencyRaceMaxElapsedMs.value
      )
      credentials.upstream_concurrency_race_retry_count = normalizeUpstreamConcurrencyRaceRetryCount(
        upstreamConcurrencyRaceRetryCount.value
      )
      credentials.upstream_concurrency_race_http_rules = upstreamConcurrencyRaceRules.value.map(rule => ({ ...rule }))
      credentials.upstream_concurrency_race_transport_enabled = upstreamConcurrencyRaceTransportEnabled.value
      credentials.upstream_concurrency_race_transport_retry_count = Math.max(0, Math.min(200, Math.trunc(upstreamConcurrencyRaceTransportRetryCount.value)))
    }
    credentials.pool_mode_retry_count = normalizePoolModeRetryCount(poolModeRetryCount.value)
    if (form.platform === 'openai') {
      credentials.pool_mode_retry_status_codes = [...poolModeRetryStatusCodes.value]
      credentials.pool_mode_builtin_retry_enabled = poolModeBuiltinRetryEnabled.value
    } else {
      const parsedRetryStatusCodes = parsePoolModeRetryStatusCodes(poolModeRetryStatusCodesInput.value)
      if (parsedRetryStatusCodes.length > 0) {
        credentials.pool_mode_retry_status_codes = parsedRetryStatusCodes
      }
    }
  }
  applyPlatformCacheBoostAndIsolationCredentials(credentials)
  applyPromptCacheCreationOptimizationCredentials(credentials)
  applyDownstreamCacheMarkupCredentials(credentials)

  // Add custom error codes if enabled
  if (customErrorCodesEnabled.value) {
    credentials.custom_error_codes_enabled = true
    credentials.custom_error_codes = [...selectedErrorCodes.value]
  }

  applyInterceptWarmup(credentials, interceptWarmupRequests.value, 'create')
  if (!applyHeaderOverrideCredentials(credentials, form.platform, 'apikey', 'create')) {
    return
  }
  if (!applyTempUnschedConfig(credentials)) {
    return
  }

  form.credentials = credentials
  let extra = buildCNProviderExtra(buildAnthropicExtra(buildOpenAIExtra()))
  if (form.platform === 'ollama_cloud' && modelRestrictionMode.value === 'whitelist' && !credentials.model_mapping) {
    extra = { ...extra, allowed_models: [] }
  }

  if (form.platform === 'typesafe' && modelRestrictionMode.value === 'whitelist') {
    extra = { ...extra, allowed_models: [...allowedModels.value] }
    delete credentials.model_mapping
  }
  await doCreateAccount({
    ...form,
    group_ids: form.group_ids,
    extra,
    upstream_billing_probe_enabled: (form.platform === 'typesafe' || getAdditionalProvider(form.platform)) ? false : upstreamBillingAutoProbeEnabled.value,
    auto_pause_on_expired: autoPauseOnExpired.value
  })
}

const goBackToBasicInfo = () => {
  if (submitting.value) return
  codexPATVerification?.abort()
  step.value = 1
  oauth.resetState()
  openaiOAuth.resetState()
  geminiOAuth.resetState()
  antigravityOAuth.resetState()
  grokOAuth.resetState()
  oauthFlowRef.value?.reset()
}

const handleGenerateUrl = async () => {
  if (form.platform === 'openai') {
    await openaiOAuth.generateAuthUrl(form.proxy_id)
  } else if (form.platform === 'gemini') {
    await geminiOAuth.generateAuthUrl(
      form.proxy_id,
      oauthFlowRef.value?.projectId,
      geminiOAuthType.value,
      geminiSelectedTier.value
    )
  } else if (form.platform === 'antigravity') {
    await antigravityOAuth.generateAuthUrl(form.proxy_id)
  } else if (form.platform === 'grok') {
    await grokOAuth.generateAuthUrl(form.proxy_id)
  } else {
    await oauth.generateAuthUrl(addMethod.value, form.proxy_id)
  }
}

const handleOpenAIStartDeviceAuth = async () => {
  await openaiOAuth.startDeviceAuth(form.proxy_id)
}

const handleValidateRefreshToken = (rt: string) => {
  if (form.platform === 'openai') {
    handleOpenAIValidateRT(rt)
  } else if (form.platform === 'antigravity') {
    handleAntigravityValidateRT(rt)
  } else if (form.platform === 'grok') {
    handleGrokValidateRT(rt)
  }
}

const handleValidateSessionToken = (_sessionToken: string) => {
  // Session token validation removed
}

const formatDateTimeLocal = formatDateTimeLocalInput
const parseDateTimeLocal = parseDateTimeLocalInput

// Create account and handle success/failure
const createAccountAndFinish = async (
  platform: AccountPlatform,
  type: AccountType,
  credentials: Record<string, unknown>,
  extra?: Record<string, unknown>
) => {
  if (!applyTempUnschedConfig(credentials)) {
    return
  }
  // Inject quota limits for apikey/bedrock accounts
  let finalExtra = extra
  if (supportsAccountQuota({ platform, type })) {
    const quotaExtra: Record<string, unknown> = { ...(extra || {}) }
    if (editQuotaLimit.value != null && editQuotaLimit.value > 0) {
      quotaExtra.quota_limit = editQuotaLimit.value
    }
    if (editQuotaDailyLimit.value != null && editQuotaDailyLimit.value > 0) {
      quotaExtra.quota_daily_limit = editQuotaDailyLimit.value
    }
    if (editQuotaWeeklyLimit.value != null && editQuotaWeeklyLimit.value > 0) {
      quotaExtra.quota_weekly_limit = editQuotaWeeklyLimit.value
    }
    // Quota reset mode config
    if (editDailyResetMode.value === 'fixed') {
      quotaExtra.quota_daily_reset_mode = 'fixed'
      quotaExtra.quota_daily_reset_hour = editDailyResetHour.value ?? 0
    }
    if (editWeeklyResetMode.value === 'fixed') {
      quotaExtra.quota_weekly_reset_mode = 'fixed'
      quotaExtra.quota_weekly_reset_day = editWeeklyResetDay.value ?? 1
      quotaExtra.quota_weekly_reset_hour = editWeeklyResetHour.value ?? 0
    }
    if (editDailyResetMode.value === 'fixed' || editWeeklyResetMode.value === 'fixed') {
      quotaExtra.quota_reset_timezone = editResetTimezone.value || 'UTC'
    }
    // Quota notify config
    writeQuotaNotifyToExtra(quotaExtra, 'create')
    if (Object.keys(quotaExtra).length > 0) {
      finalExtra = quotaExtra
    }
  }
  if (platform === 'openai' && (type === 'oauth' || type === 'apikey')) {
    if (type === 'apikey') {
      applyOpenAIEndpointCapabilities(credentials)
    }
    const compactModelMapping = buildOpenAICompactModelMapping()
    if (compactModelMapping) {
      credentials.compact_model_mapping = compactModelMapping
    } else {
      delete credentials.compact_model_mapping
    }
  }
  if (
    (platform === 'openai' && type === 'oauth') ||
    (platform === 'anthropic' && (type === 'oauth' || type === 'setup-token'))
  ) {
    applyPlatformCacheBoostAndIsolationCredentials(credentials)
    applyPromptCacheCreationOptimizationCredentials(credentials)
    applyDownstreamCacheMarkupCredentials(credentials)
  }
  if (!applyHeaderOverrideCredentials(credentials, platform, type, 'create')) {
    return
  }
  await doCreateAccount({
    name: form.name,
    notes: form.notes,
    platform,
    type,
    credentials,
    extra: finalExtra,
    proxy_id: form.proxy_id,
    concurrency: form.concurrency,
    load_factor: form.load_factor ?? undefined,
    priority: form.priority,
    rate_multiplier: form.rate_multiplier,
    group_ids: form.group_ids,
    expires_at: form.expires_at,
    upstream_billing_probe_enabled: type === 'apikey' ? upstreamBillingAutoProbeEnabled.value : undefined,
    auto_pause_on_expired: autoPauseOnExpired.value
  })
}

// OpenAI OAuth 授权码兑换
const handleOpenAIExchange = async (authCode: string) => {
  const oauthClient = openaiOAuth
  const isDeviceCode = oauthFlowRef.value?.inputMethod === 'device_code'
  if (!oauthClient.sessionId.value) return
  if (!isDeviceCode && !authCode.trim()) return

  oauthClient.loading.value = true
  oauthClient.error.value = ''

  try {
    let tokenInfo
    if (isDeviceCode) {
      tokenInfo = await oauthClient.exchangeDeviceAuth(oauthClient.sessionId.value, form.proxy_id)
    } else {
      const stateToUse = (oauthFlowRef.value?.oauthState || oauthClient.oauthState.value || '').trim()
      if (!stateToUse) {
        oauthClient.error.value = t('admin.accounts.oauth.authFailed')
        appStore.showError(oauthClient.error.value)
        return
      }

      tokenInfo = await oauthClient.exchangeAuthCode(
        authCode.trim(),
        oauthClient.sessionId.value,
        stateToUse,
        form.proxy_id
      )
    }
    if (!tokenInfo) return

    const credentials = oauthClient.buildCredentials(tokenInfo)
    applyOpenAIPlanTypeOverride(credentials)
    const oauthExtra = oauthClient.buildExtraInfo(tokenInfo) as Record<string, unknown> | undefined
    const extra = buildOpenAIExtra(oauthExtra)
    const shouldCreateOpenAI = form.platform === 'openai'

    // Add model mapping for OpenAI OAuth accounts（透传模式下不应用）
    if (shouldCreateOpenAI && !isOpenAIModelRestrictionDisabled.value) {
      const modelMapping = buildModelMappingObject(modelRestrictionMode.value, allowedModels.value, modelMappings.value)
      if (modelMapping) {
        credentials.model_mapping = modelMapping
      }
    }
    if (shouldCreateOpenAI) {
      const compactModelMapping = buildOpenAICompactModelMapping()
      if (compactModelMapping) {
        credentials.compact_model_mapping = compactModelMapping
      }
      applyOpenAIOAuthPromptCacheAndIsolationCredentials(credentials)
    }

    // 应用临时不可调度配置
    if (!applyTempUnschedConfig(credentials)) {
      return
    }

    if (shouldCreateOpenAI) {
      await createConfiguredAccount({
        name: form.name,
        notes: form.notes,
        platform: 'openai',
        type: 'oauth',
        credentials,
        extra,
        proxy_id: form.proxy_id,
        concurrency: form.concurrency,
        load_factor: form.load_factor ?? undefined,
        priority: form.priority,
        rate_multiplier: form.rate_multiplier,
        group_ids: form.group_ids,
        expires_at: form.expires_at,
        auto_pause_on_expired: autoPauseOnExpired.value
      })
      if (!tokenInfo.refresh_token) {
        appStore.showWarning(t('admin.accounts.oauth.openai.accessTokenOnlyWarning'), 8000)
      } else {
        appStore.showSuccess(t('admin.accounts.accountCreated'))
      }
    }

    emit('created')
    handleClose()
  } catch (error: any) {
    oauthClient.error.value = error.response?.data?.detail || t('admin.accounts.oauth.authFailed')
    appStore.showError(oauthClient.error.value)
  } finally {
    oauthClient.loading.value = false
  }
}

// OpenAI 手动 RT 批量验证和创建
// OpenAI Mobile RT client_id
const OPENAI_MOBILE_RT_CLIENT_ID = 'app_LlGpXReQgckcGGUo2JrYvtJK'

const buildOpenAICodexImportCredentialExtras = (): Record<string, unknown> | null => {
  const credentials: Record<string, unknown> = {}
  if (!isOpenAIModelRestrictionDisabled.value) {
    const modelMapping = buildModelMappingObject(modelRestrictionMode.value, allowedModels.value, modelMappings.value)
    if (modelMapping) {
      credentials.model_mapping = modelMapping
    }
  }

  const compactModelMapping = buildOpenAICompactModelMapping()
  if (compactModelMapping) {
    credentials.compact_model_mapping = compactModelMapping
  }

  applyOpenAIPlanTypeOverride(credentials)

  if (!applyTempUnschedConfig(credentials)) {
    return null
  }
  applyOpenAIOAuthPromptCacheAndIsolationCredentials(credentials)
  return credentials
}

const handleOpenAIImportCodexPAT = async (token: string) => {
  const oauthClient = openaiOAuth
  if (form.platform !== 'openai' || oauthClient.loading.value) return
  const extras = buildOpenAICodexImportCredentialExtras()
  if (!extras) return

  const request = new AbortController()
  codexPATVerification = request
  oauthClient.loading.value = true
  oauthClient.error.value = ''
  try {
    const identity = await adminAPI.accounts.verifyOpenAICodexPAT(token, form.proxy_id, request.signal)
    if (request.signal.aborted || !props.show || step.value !== 2) return
    const credentials = {
      ...identity,
      ...extras,
      access_token: token,
      auth_mode: 'personalAccessToken',
      oauth_type: 'personal_access_token'
    }
    await submitCreateAccount({
      name: form.name,
      notes: form.notes,
      platform: 'openai',
      type: 'oauth',
      credentials,
      extra: buildOpenAICodexImportExtra(),
      proxy_id: form.proxy_id,
      concurrency: form.concurrency,
      load_factor: form.load_factor ?? undefined,
      priority: form.priority,
      rate_multiplier: form.rate_multiplier,
      group_ids: form.group_ids,
      expires_at: form.expires_at,
      auto_pause_on_expired: autoPauseOnExpired.value
    })
  } catch (error) {
    if (!request.signal.aborted) {
      oauthClient.error.value = extractSafeApiErrorMessage(error, t('admin.accounts.oauth.openai.codexPAT.failed'))
    }
  } finally {
    if (codexPATVerification === request) {
      codexPATVerification = undefined
      oauthClient.loading.value = false
    }
  }
}

const formatCodexImportMessages = (messages?: CodexSessionImportMessage[]) => {
  return (messages || [])
    .map((item) => {
      const name = item.name ? ` ${item.name}` : ''
      return `#${item.index}${name}: ${item.message}`
    })
    .join('\n')
}

const isAgentIdentityImportContent = (content: string) => {
  const isAgentIdentityValue = (value: unknown): boolean => {
    if (Array.isArray(value)) return value.length > 0 && value.every(isAgentIdentityValue)
    if (!value || typeof value !== 'object') return false
    const record = value as Record<string, unknown>
    const authMode = record.auth_mode ?? record.authMode
    const agentIdentity = record.agent_identity ?? record.agentIdentity
    return (typeof authMode === 'string' && authMode.toLowerCase() === 'agentidentity')
      || (!!agentIdentity && typeof agentIdentity === 'object')
  }

  try {
    return isAgentIdentityValue(JSON.parse(content))
  } catch {
    const lines = content.split('\n').map((line) => line.trim()).filter(Boolean)
    if (lines.length === 0) return false
    try {
      return lines.every((line) => isAgentIdentityValue(JSON.parse(line)))
    } catch {
      return false
    }
  }
}

const handleOpenAIImportCodexSession = async (content: string) => {
  const oauthClient = openaiOAuth
  const trimmed = content.trim()
  if (!trimmed) {
    oauthClient.error.value = t('admin.accounts.oauth.openai.codexSessionEmpty')
    return
  }
  if (oauthFlowRef.value?.inputMethod === 'agent_identity' && !isAgentIdentityImportContent(trimmed)) {
    oauthClient.error.value = t('admin.accounts.oauth.openai.agentIdentityInvalid')
    return
  }

  const credentialExtras = buildOpenAICodexImportCredentialExtras()
  if (credentialExtras === null) {
    return
  }

  oauthClient.loading.value = true
  oauthClient.error.value = ''

  try {
    const extra = withUpstreamRequestIdHeader(buildOpenAICodexImportExtra())
    const result = await adminAPI.accounts.importCodexSession({
      content: trimmed,
      name: form.name,
      notes: form.notes || null,
      proxy_id: form.proxy_id,
      concurrency: form.concurrency,
      load_factor: form.load_factor ?? undefined,
      priority: form.priority,
      rate_multiplier: form.rate_multiplier,
      group_ids: form.group_ids,
      expires_at: form.expires_at,
      auto_pause_on_expired: autoPauseOnExpired.value,
      credential_extras: Object.keys(credentialExtras).length > 0 ? credentialExtras : undefined,
      extra,
      update_existing: true
    })

    const successCount = result.created + result.updated
    const params = {
      created: result.created,
      updated: result.updated,
      skipped: result.skipped,
      failed: result.failed
    }

    if (successCount > 0 && result.failed === 0) {
      appStore.showSuccess(t('admin.accounts.oauth.openai.codexSessionImportSuccess', params))
      emit('created')
      handleClose()
      return
    }

    const errorText = formatCodexImportMessages(result.errors)
    const warningText = formatCodexImportMessages(result.warnings)
    oauthClient.error.value = [errorText, warningText].filter(Boolean).join('\n')

    if (result.failed === 0) {
      appStore.showWarning(t('admin.accounts.oauth.openai.codexSessionImportSuccess', params))
      return
    }

    if (successCount > 0) {
      appStore.showWarning(t('admin.accounts.oauth.openai.codexSessionImportPartial', params))
      emit('created')
      return
    }

    appStore.showError(t('admin.accounts.oauth.openai.codexSessionImportFailed'))
  } catch (error: any) {
    oauthClient.error.value =
      error.response?.data?.detail ||
      error.response?.data?.message ||
      error.message ||
      t('admin.accounts.oauth.openai.codexSessionImportFailed')
    appStore.showError(oauthClient.error.value)
  } finally {
    oauthClient.loading.value = false
  }
}

// OpenAI RT 批量验证和创建（共享逻辑）
const handleOpenAIBatchRT = async (refreshTokenInput: string, clientId?: string) => {
  const oauthClient = openaiOAuth
  if (!refreshTokenInput.trim()) return

  const refreshTokens = refreshTokenInput
    .split('\n')
    .map((rt) => rt.trim())
    .filter((rt) => rt)

  if (refreshTokens.length === 0) {
    oauthClient.error.value = t('admin.accounts.oauth.openai.pleaseEnterRefreshToken')
    return
  }

  oauthClient.loading.value = true
  oauthClient.error.value = ''

  let successCount = 0
  let failedCount = 0
  const errors: string[] = []
  const shouldCreateOpenAI = form.platform === 'openai'

  try {
    for (let i = 0; i < refreshTokens.length; i++) {
      try {
        const tokenInfo = await oauthClient.validateRefreshToken(
          refreshTokens[i],
          form.proxy_id,
          clientId
        )
        if (!tokenInfo) {
          failedCount++
          errors.push(`#${i + 1}: ${oauthClient.error.value || 'Validation failed'}`)
          oauthClient.error.value = ''
          continue
        }

        const credentials = oauthClient.buildCredentials(tokenInfo)
        applyOpenAIPlanTypeOverride(credentials)
        if (clientId) {
          credentials.client_id = clientId
        }
        const oauthExtra = oauthClient.buildExtraInfo(tokenInfo) as Record<string, unknown> | undefined
        const extra = buildOpenAIExtra(oauthExtra)

        // Add model mapping for OpenAI OAuth accounts（透传模式下不应用）
        if (shouldCreateOpenAI && !isOpenAIModelRestrictionDisabled.value) {
          const modelMapping = buildModelMappingObject(modelRestrictionMode.value, allowedModels.value, modelMappings.value)
          if (modelMapping) {
            credentials.model_mapping = modelMapping
          }
        }
        if (shouldCreateOpenAI) {
          const compactModelMapping = buildOpenAICompactModelMapping()
          if (compactModelMapping) {
            credentials.compact_model_mapping = compactModelMapping
          }
          applyOpenAIOAuthPromptCacheAndIsolationCredentials(credentials)
        }

        // Generate account name; fallback to email if name is empty (ent schema requires NotEmpty)
        const baseName = form.name || tokenInfo.email || 'OpenAI OAuth Account'
        const accountName = refreshTokens.length > 1 ? `${baseName} #${i + 1}` : baseName

        if (shouldCreateOpenAI) {
          await createConfiguredAccount({
            name: accountName,
            notes: form.notes,
            platform: 'openai',
            type: 'oauth',
            credentials,
            extra,
            proxy_id: form.proxy_id,
            concurrency: form.concurrency,
            load_factor: form.load_factor ?? undefined,
            priority: form.priority,
            rate_multiplier: form.rate_multiplier,
            group_ids: form.group_ids,
            expires_at: form.expires_at,
            auto_pause_on_expired: autoPauseOnExpired.value
          })
        }

        successCount++
      } catch (error: any) {
        failedCount++
        const errMsg = error.response?.data?.detail || error.message || 'Unknown error'
        errors.push(`#${i + 1}: ${errMsg}`)
      }
    }

    // Show results
    if (successCount > 0 && failedCount === 0) {
      appStore.showSuccess(
        refreshTokens.length > 1
          ? t('admin.accounts.oauth.batchSuccess', { count: successCount })
          : t('admin.accounts.accountCreated')
      )
      emit('created')
      handleClose()
    } else if (successCount > 0 && failedCount > 0) {
      appStore.showWarning(
        t('admin.accounts.oauth.batchPartialSuccess', { success: successCount, failed: failedCount })
      )
      oauthClient.error.value = errors.join('\n')
      emit('created')
    } else {
      oauthClient.error.value = errors.join('\n')
      appStore.showError(t('admin.accounts.oauth.batchFailed'))
    }
  } finally {
    oauthClient.loading.value = false
  }
}

// 手动输入 RT（Codex CLI client_id，默认）
const handleOpenAIValidateRT = (rt: string) => handleOpenAIBatchRT(rt)

// 手动输入 Mobile RT
const handleOpenAIValidateMobileRT = (rt: string) => handleOpenAIBatchRT(rt, OPENAI_MOBILE_RT_CLIENT_ID)

// Antigravity 手动 RT 批量验证和创建
const applyAntigravityOAuthOptions = (credentials: Record<string, unknown>) => {
  if (antigravityProjectId.value) credentials.project_id = antigravityProjectId.value
  applyInterceptWarmup(credentials, interceptWarmupRequests.value, 'create')
  const mapping = buildModelMappingObject('mapping', [], antigravityModelMappings.value)
  if (mapping) credentials.model_mapping = mapping
}

const handleAntigravityValidateRT = async (refreshTokenInput: string) => {
  if (!refreshTokenInput.trim()) return

  // Parse multiple refresh tokens (one per line)
  const refreshTokens = refreshTokenInput
    .split('\n')
    .map((rt) => rt.trim())
    .filter((rt) => rt)

  if (refreshTokens.length === 0) {
    antigravityOAuth.error.value = t('admin.accounts.oauth.antigravity.pleaseEnterRefreshToken')
    return
  }

  antigravityOAuth.loading.value = true
  antigravityOAuth.error.value = ''

  let successCount = 0
  let failedCount = 0
  const errors: string[] = []

  try {
    for (let i = 0; i < refreshTokens.length; i++) {
      try {
        const tokenInfo = await antigravityOAuth.validateRefreshToken(
          refreshTokens[i],
          form.proxy_id
        )
        if (!tokenInfo) {
          failedCount++
          errors.push(`#${i + 1}: ${antigravityOAuth.error.value || 'Validation failed'}`)
          antigravityOAuth.error.value = ''
          continue
        }

        const credentials = antigravityOAuth.buildCredentials(tokenInfo, refreshTokens[i])
        applyAntigravityOAuthOptions(credentials)

        // Generate account name with index for batch
        const accountName = refreshTokens.length > 1 ? `${form.name} #${i + 1}` : form.name

        const createPayload = withAntigravityConfirmFlag({
          name: accountName,
          notes: form.notes,
          platform: 'antigravity',
          type: 'oauth',
          credentials,
          extra: buildAntigravityExtra(),
          proxy_id: form.proxy_id,
          concurrency: form.concurrency,
          load_factor: form.load_factor ?? undefined,
          priority: form.priority,
          rate_multiplier: form.rate_multiplier,
          group_ids: form.group_ids,
          expires_at: form.expires_at,
          auto_pause_on_expired: autoPauseOnExpired.value
        })
        await createConfiguredAccount(createPayload)
        successCount++
      } catch (error: any) {
        failedCount++
        const errMsg = error.response?.data?.detail || error.message || 'Unknown error'
        errors.push(`#${i + 1}: ${errMsg}`)
      }
    }

    // Show results
    if (successCount > 0 && failedCount === 0) {
      appStore.showSuccess(
        refreshTokens.length > 1
          ? t('admin.accounts.oauth.batchSuccess', { count: successCount })
          : t('admin.accounts.accountCreated')
      )
      emit('created')
      handleClose()
    } else if (successCount > 0 && failedCount > 0) {
      appStore.showWarning(
        t('admin.accounts.oauth.batchPartialSuccess', { success: successCount, failed: failedCount })
      )
      antigravityOAuth.error.value = errors.join('\n')
      emit('created')
    } else {
      antigravityOAuth.error.value = errors.join('\n')
      appStore.showError(t('admin.accounts.oauth.batchFailed'))
    }
  } finally {
    antigravityOAuth.loading.value = false
  }
}

// Grok 手动 RT 批量验证和创建
const handleGrokValidateRT = async (refreshTokenInput: string) => {
  if (!refreshTokenInput.trim()) return
  if (!validateGrokOAuthUpstreamConfig()) return

  const refreshTokens = refreshTokenInput
    .split('\n')
    .map((rt) => rt.trim())
    .filter((rt) => rt)

  if (refreshTokens.length === 0) {
    grokOAuth.error.value = t('admin.accounts.oauth.grok.pleaseEnterRefreshToken')
    return
  }

  grokOAuth.loading.value = true
  grokOAuth.error.value = ''

  let successCount = 0
  let failedCount = 0
  const errors: string[] = []

  try {
    for (let i = 0; i < refreshTokens.length; i++) {
      try {
        const tokenInfo = await grokOAuth.validateRefreshToken(refreshTokens[i], form.proxy_id)
        if (!tokenInfo) {
          failedCount++
          errors.push(`#${i + 1}: ${grokOAuth.error.value || 'Validation failed'}`)
          grokOAuth.error.value = ''
          continue
        }

        const credentials = grokOAuth.buildCredentials(tokenInfo)
        applyGrokOAuthUpstreamConfig(credentials)
        applyInterceptWarmup(credentials, interceptWarmupRequests.value, 'create')
        const modelMapping = buildModelMappingObject(modelRestrictionMode.value, allowedModels.value, modelMappings.value)
        if (modelMapping) {
          credentials.model_mapping = modelMapping
        }
        const accountName = refreshTokens.length > 1
          ? `${form.name || tokenInfo.email || 'Grok OAuth Account'} #${i + 1}`
          : form.name || tokenInfo.email || 'Grok OAuth Account'

        await createConfiguredAccount({
          name: accountName,
          notes: form.notes,
          platform: 'grok',
          type: 'oauth',
          credentials,
          extra: grokOAuth.buildExtraInfo(tokenInfo),
          proxy_id: form.proxy_id,
          concurrency: form.concurrency,
          load_factor: form.load_factor ?? undefined,
          priority: form.priority,
          rate_multiplier: form.rate_multiplier,
          group_ids: form.group_ids,
          expires_at: form.expires_at,
          auto_pause_on_expired: autoPauseOnExpired.value
        })
        successCount++
      } catch (error: any) {
        failedCount++
        const errMsg = error.response?.data?.detail || error.message || 'Unknown error'
        errors.push(`#${i + 1}: ${errMsg}`)
      }
    }

    if (successCount > 0 && failedCount === 0) {
      appStore.showSuccess(
        refreshTokens.length > 1
          ? t('admin.accounts.oauth.batchSuccess', { count: successCount })
          : t('admin.accounts.accountCreated')
      )
      emit('created')
      handleClose()
    } else if (successCount > 0 && failedCount > 0) {
      appStore.showWarning(
        t('admin.accounts.oauth.batchPartialSuccess', { success: successCount, failed: failedCount })
      )
      grokOAuth.error.value = errors.join('\n')
      emit('created')
    } else {
      grokOAuth.error.value = errors.join('\n')
      appStore.showError(t('admin.accounts.oauth.batchFailed'))
    }
  } finally {
    grokOAuth.loading.value = false
  }
}

// Gemini OAuth 授权码兑换
const handleGeminiExchange = async (authCode: string) => {
  if (!authCode.trim() || !geminiOAuth.sessionId.value) return

  geminiOAuth.loading.value = true
  geminiOAuth.error.value = ''

  try {
    const stateFromInput = oauthFlowRef.value?.oauthState || ''
    const stateToUse = stateFromInput || geminiOAuth.state.value
    if (!stateToUse) {
      geminiOAuth.error.value = t('admin.accounts.oauth.authFailed')
      appStore.showError(geminiOAuth.error.value)
      return
    }

    const tokenInfo = await geminiOAuth.exchangeAuthCode({
      code: authCode.trim(),
      sessionId: geminiOAuth.sessionId.value,
      state: stateToUse,
      proxyId: form.proxy_id,
      oauthType: geminiOAuthType.value,
      tierId: geminiSelectedTier.value
    })
    if (!tokenInfo) return

    const credentials = geminiOAuth.buildCredentials(tokenInfo)
    const extra = geminiOAuth.buildExtraInfo(tokenInfo)
    await createAccountAndFinish('gemini', 'oauth', credentials, extra)
  } catch (error: any) {
    geminiOAuth.error.value = error.response?.data?.detail || t('admin.accounts.oauth.authFailed')
    appStore.showError(geminiOAuth.error.value)
  } finally {
    geminiOAuth.loading.value = false
  }
}

// Antigravity OAuth 授权码兑换
const handleAntigravityExchange = async (authCode: string) => {
  if (!authCode.trim() || !antigravityOAuth.sessionId.value) return

  antigravityOAuth.loading.value = true
  antigravityOAuth.error.value = ''

  try {
    const stateFromInput = oauthFlowRef.value?.oauthState || ''
    const stateToUse = stateFromInput || antigravityOAuth.state.value
    if (!stateToUse) {
      antigravityOAuth.error.value = t('admin.accounts.oauth.authFailed')
      appStore.showError(antigravityOAuth.error.value)
      return
    }

    const tokenInfo = await antigravityOAuth.exchangeAuthCode({
      code: authCode.trim(),
      sessionId: antigravityOAuth.sessionId.value,
      state: stateToUse,
      proxyId: form.proxy_id
    })
		if (!tokenInfo) return

		const credentials = antigravityOAuth.buildCredentials(tokenInfo)
		applyAntigravityOAuthOptions(credentials)
		const extra = buildAntigravityExtra()
		await createAccountAndFinish('antigravity', 'oauth', credentials, extra)
  } catch (error: any) {
    antigravityOAuth.error.value = error.response?.data?.detail || t('admin.accounts.oauth.authFailed')
    appStore.showError(antigravityOAuth.error.value)
  } finally {
    antigravityOAuth.loading.value = false
  }
}

// Grok OAuth 授权码兑换
const handleGrokExchange = async (authCode: string) => {
  if (!authCode.trim() || !grokOAuth.sessionId.value) return
  if (!validateGrokOAuthUpstreamConfig()) return

  grokOAuth.loading.value = true
  grokOAuth.error.value = ''

  try {
    const tokenInfo = await grokOAuth.exchangeAuthCode({
      code: authCode.trim(),
      sessionId: grokOAuth.sessionId.value,
      state: oauthFlowRef.value?.oauthState || grokOAuth.state.value,
      proxyId: form.proxy_id
    })
    if (!tokenInfo) return

    const credentials = grokOAuth.buildCredentials(tokenInfo)
    applyGrokOAuthUpstreamConfig(credentials)
    applyInterceptWarmup(credentials, interceptWarmupRequests.value, 'create')
    const modelMapping = buildModelMappingObject(modelRestrictionMode.value, allowedModels.value, modelMappings.value)
    if (modelMapping) {
      credentials.model_mapping = modelMapping
    }
    const extra = grokOAuth.buildExtraInfo(tokenInfo)
    await createAccountAndFinish('grok', 'oauth', credentials, extra)
  } catch (error: any) {
    grokOAuth.error.value = error.response?.data?.detail || t('admin.accounts.oauth.authFailed')
    appStore.showError(grokOAuth.error.value)
  } finally {
    grokOAuth.loading.value = false
  }
}

// Anthropic OAuth 授权码兑换
const handleAnthropicExchange = async (authCode: string) => {
  if (!authCode.trim() || !oauth.sessionId.value) return

  oauth.loading.value = true
  oauth.error.value = ''

  try {
    const proxyConfig = form.proxy_id ? { proxy_id: form.proxy_id } : {}
    const endpoint =
      addMethod.value === 'oauth'
        ? '/admin/accounts/exchange-code'
        : '/admin/accounts/exchange-setup-token-code'

    const tokenInfo = await adminAPI.accounts.exchangeCode(endpoint, {
      session_id: oauth.sessionId.value,
      code: authCode.trim(),
      ...proxyConfig
    })

    // Build extra with quota control settings
    const baseExtra = oauth.buildExtraInfo(tokenInfo) || {}
    const extra: Record<string, unknown> = { ...baseExtra }

    // Add window cost limit settings
    if (windowCostEnabled.value && windowCostLimit.value != null && windowCostLimit.value > 0) {
      extra.window_cost_limit = windowCostLimit.value
      extra.window_cost_sticky_reserve = windowCostStickyReserve.value ?? 10
    }

    // Add session limit settings
    if (sessionLimitEnabled.value && maxSessions.value != null && maxSessions.value > 0) {
      extra.max_sessions = maxSessions.value
      extra.session_idle_timeout_minutes = sessionIdleTimeout.value ?? 5
    }

    // Add RPM limit settings
    if (rpmLimitEnabled.value) {
      const DEFAULT_BASE_RPM = 15
      extra.base_rpm = (baseRpm.value != null && baseRpm.value > 0)
        ? baseRpm.value
        : DEFAULT_BASE_RPM
      extra.rpm_strategy = rpmStrategy.value
      if (rpmStickyBuffer.value != null && rpmStickyBuffer.value > 0) {
        extra.rpm_sticky_buffer = rpmStickyBuffer.value
      }
    }

    // UMQ mode（独立于 RPM）
    if (userMsgQueueMode.value) {
      extra.user_msg_queue_mode = userMsgQueueMode.value
    }

    // Add TLS fingerprint settings
    if (tlsFingerprintEnabled.value) {
      extra.enable_tls_fingerprint = true
      if (tlsFingerprintProfileId.value) {
        extra.tls_fingerprint_profile_id = tlsFingerprintProfileId.value
      }
    }

    // Add session ID masking settings
    if (sessionIdMaskingEnabled.value) {
      extra.session_id_masking_enabled = true
    }

    // Add cache TTL override settings
    if (cacheTTLOverrideEnabled.value) {
      extra.cache_ttl_override_enabled = true
      extra.cache_ttl_override_target = cacheTTLOverrideTarget.value
    }

    // Add custom base URL settings
    if (customBaseUrlEnabled.value && customBaseUrl.value.trim()) {
      extra.custom_base_url_enabled = true
      extra.custom_base_url = customBaseUrl.value.trim()
    }

    const credentials: Record<string, unknown> = { ...tokenInfo }
    applyInterceptWarmup(credentials, interceptWarmupRequests.value, 'create')
    await createAccountAndFinish(form.platform, addMethod.value as AccountType, credentials, extra)
  } catch (error: any) {
    oauth.error.value = error.response?.data?.detail || t('admin.accounts.oauth.authFailed')
    appStore.showError(oauth.error.value)
  } finally {
    oauth.loading.value = false
  }
}

// 主入口：根据平台路由到对应处理函数
const handleExchangeCode = async () => {
  const authCode = oauthFlowRef.value?.authCode || ''

  switch (form.platform) {
    case 'openai':
      return handleOpenAIExchange(authCode)
    case 'gemini':
      return handleGeminiExchange(authCode)
    case 'antigravity':
      return handleAntigravityExchange(authCode)
    case 'grok':
      return handleGrokExchange(authCode)
    default:
      return handleAnthropicExchange(authCode)
  }
}

const handleCookieAuth = async (sessionKey: string) => {
  oauth.loading.value = true
  oauth.error.value = ''

  try {
    const proxyConfig = form.proxy_id ? { proxy_id: form.proxy_id } : {}
    const keys = oauth.parseSessionKeys(sessionKey)

    if (keys.length === 0) {
      oauth.error.value = t('admin.accounts.oauth.pleaseEnterSessionKey')
      return
    }

    const tempUnschedPayload = tempUnschedEnabled.value
      ? buildTempUnschedRules(tempUnschedRules.value)
      : []
    if (tempUnschedEnabled.value && tempUnschedPayload.length === 0) {
      appStore.showError(t('admin.accounts.tempUnschedulable.rulesInvalid'))
      return
    }

    const endpoint =
      addMethod.value === 'oauth'
        ? '/admin/accounts/cookie-auth'
        : '/admin/accounts/setup-token-cookie-auth'

    let successCount = 0
    let failedCount = 0
    const errors: string[] = []

    for (let i = 0; i < keys.length; i++) {
      try {
        const tokenInfo = await adminAPI.accounts.exchangeCode(endpoint, {
          session_id: '',
          code: keys[i],
          ...proxyConfig
        })

        // Build extra with quota control settings
        const baseExtra = oauth.buildExtraInfo(tokenInfo) || {}
        const extra: Record<string, unknown> = { ...baseExtra }

        // Add window cost limit settings
        if (windowCostEnabled.value && windowCostLimit.value != null && windowCostLimit.value > 0) {
          extra.window_cost_limit = windowCostLimit.value
          extra.window_cost_sticky_reserve = windowCostStickyReserve.value ?? 10
        }

        // Add session limit settings
        if (sessionLimitEnabled.value && maxSessions.value != null && maxSessions.value > 0) {
          extra.max_sessions = maxSessions.value
          extra.session_idle_timeout_minutes = sessionIdleTimeout.value ?? 5
        }

        // Add RPM limit settings
        if (rpmLimitEnabled.value) {
          const DEFAULT_BASE_RPM = 15
          extra.base_rpm = (baseRpm.value != null && baseRpm.value > 0)
            ? baseRpm.value
            : DEFAULT_BASE_RPM
          extra.rpm_strategy = rpmStrategy.value
          if (rpmStickyBuffer.value != null && rpmStickyBuffer.value > 0) {
            extra.rpm_sticky_buffer = rpmStickyBuffer.value
          }
        }

        // UMQ mode（独立于 RPM）
        if (userMsgQueueMode.value) {
          extra.user_msg_queue_mode = userMsgQueueMode.value
        }

        // Add TLS fingerprint settings
        if (tlsFingerprintEnabled.value) {
          extra.enable_tls_fingerprint = true
          if (tlsFingerprintProfileId.value) {
            extra.tls_fingerprint_profile_id = tlsFingerprintProfileId.value
          }
        }

        // Add session ID masking settings
        if (sessionIdMaskingEnabled.value) {
          extra.session_id_masking_enabled = true
        }

        // Add cache TTL override settings
        if (cacheTTLOverrideEnabled.value) {
          extra.cache_ttl_override_enabled = true
          extra.cache_ttl_override_target = cacheTTLOverrideTarget.value
        }

        // Add custom base URL settings
        if (customBaseUrlEnabled.value && customBaseUrl.value.trim()) {
          extra.custom_base_url_enabled = true
          extra.custom_base_url = customBaseUrl.value.trim()
        }

        const accountName = keys.length > 1 ? `${form.name} #${i + 1}` : form.name

        const credentials: Record<string, unknown> = { ...tokenInfo }
        applyInterceptWarmup(credentials, interceptWarmupRequests.value, 'create')
        applyOpenAIOAuthPromptCacheAndIsolationCredentials(credentials)
        if (tempUnschedEnabled.value) {
          credentials.temp_unschedulable_enabled = true
          credentials.temp_unschedulable_rules = tempUnschedPayload
        }

        await createConfiguredAccount({
          name: accountName,
          notes: form.notes,
          platform: form.platform,
          type: addMethod.value, // Use addMethod as type: 'oauth' or 'setup-token'
          credentials,
          extra,
          proxy_id: form.proxy_id,
          concurrency: form.concurrency,
          load_factor: form.load_factor ?? undefined,
          priority: form.priority,
          rate_multiplier: form.rate_multiplier,
          group_ids: form.group_ids,
          expires_at: form.expires_at,
          auto_pause_on_expired: autoPauseOnExpired.value
        })

        successCount++
      } catch (error: any) {
        failedCount++
        errors.push(
          t('admin.accounts.oauth.keyAuthFailed', {
            index: i + 1,
            error: error.response?.data?.detail || t('admin.accounts.oauth.authFailed')
          })
        )
      }
    }

    if (successCount > 0) {
      appStore.showSuccess(t('admin.accounts.oauth.successCreated', { count: successCount }))
      if (failedCount === 0) {
        emit('created')
        handleClose()
      } else {
        emit('created')
      }
    }

    if (failedCount > 0) {
      oauth.error.value = errors.join('\n')
    }
  } catch (error: any) {
    oauth.error.value = error.response?.data?.detail || t('admin.accounts.oauth.cookieAuthFailed')
  } finally {
    oauth.loading.value = false
  }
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
