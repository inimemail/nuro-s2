<template>
  <div ref="rootRef" v-if="showUsageWindows" :aria-busy="loading || activeQueryLoading">
    <div v-if="usageInfo && (loading || activeQueryLoading || error)" role="status" aria-live="polite" class="mb-1 flex items-center gap-1 text-[10px] text-gray-500 dark:text-gray-400">
      <span v-if="loading || activeQueryLoading" class="h-2 w-2 animate-pulse rounded-full bg-primary-500" aria-hidden="true" />
      {{ error ? t('admin.accounts.usageRefreshFailed') : t('common.loading') }}
    </div>
    <OllamaCloudUsageCell :account="account" />
    <OpenCodeGoUsageCell v-if="isOpenCodeUsageAccount(account)" :account="account" />
    <CNProviderUsageCell v-else-if="!ollamaUsageBaseURL(account)" :account="account" />
    <!-- Anthropic OAuth and Setup Token accounts: fetch real usage data -->
    <template
      v-if="
        account.platform === 'anthropic' &&
        (account.type === 'oauth' || account.type === 'setup-token')
      "
    >
      <!-- Loading state -->
      <div v-if="loading && !usageInfo" class="space-y-1.5">
        <!-- OAuth: 3 rows, Setup Token: 1 row -->
        <div class="flex items-center gap-1">
          <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
          <div class="h-1.5 w-8 animate-pulse rounded-full bg-gray-200 dark:bg-gray-700"></div>
          <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
        </div>
        <template v-if="account.type === 'oauth'">
          <div class="flex items-center gap-1">
            <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
            <div class="h-1.5 w-8 animate-pulse rounded-full bg-gray-200 dark:bg-gray-700"></div>
            <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
          </div>
          <div class="flex items-center gap-1">
            <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
            <div class="h-1.5 w-8 animate-pulse rounded-full bg-gray-200 dark:bg-gray-700"></div>
            <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
          </div>
        </template>
      </div>

      <!-- Error state -->
      <div v-else-if="error && !usageInfo" class="text-xs text-red-500">
        {{ error }}
      </div>

      <!-- Usage data -->
      <div v-else-if="usageInfo" class="space-y-1">
        <!-- API error (degraded response) -->
        <div v-if="usageInfo.error" class="text-xs text-amber-600 dark:text-amber-400 truncate max-w-[200px]" :title="usageInfo.error">
          {{ usageInfo.error }}
        </div>
        <!-- 5h Window -->
        <UsageProgressBar
          v-if="usageInfo.five_hour"
          label="5h"
          :utilization="usageInfo.five_hour.utilization"
          :utilization-unknown="usageInfo.five_hour.utilization_unknown"
          :resets-at="usageInfo.five_hour.resets_at"
          :window-stats="usageInfo.five_hour.window_stats"
          color="indigo"
        />

        <!-- 7d Window (OAuth only) -->
        <UsageProgressBar
          v-if="usageInfo.seven_day"
          label="7d"
          :utilization="usageInfo.seven_day.utilization"
          :utilization-unknown="usageInfo.seven_day.utilization_unknown"
          :resets-at="usageInfo.seven_day.resets_at"
          color="emerald"
        />

        <!-- 7d Sonnet Window (OAuth only) -->
        <UsageProgressBar
          v-if="usageInfo.seven_day_sonnet"
          label="7d S"
          :utilization="usageInfo.seven_day_sonnet.utilization"
          :resets-at="usageInfo.seven_day_sonnet.resets_at"
          color="purple"
        />

        <!-- 7d Fable Window (OAuth only) -->
        <UsageProgressBar
          v-if="usageInfo.seven_day_fable"
          label="7d F"
          :utilization="usageInfo.seven_day_fable.utilization"
          :resets-at="usageInfo.seven_day_fable.resets_at"
          color="rose"
        />
      </div>

      <div class="mt-1 flex flex-wrap items-start gap-x-2 gap-y-1">
        <div class="flex flex-wrap items-center gap-1.5">
          <span
            v-if="usageInfo?.source === 'passive'"
            class="text-[9px] text-gray-400 dark:text-gray-500 italic"
          >
            {{ t('admin.accounts.usageWindow.passiveSampled') }}
          </span>
          <button
            type="button"
            class="inline-flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[9px] font-medium text-blue-600 hover:bg-blue-50 dark:text-blue-400 dark:hover:bg-blue-900/30 transition-colors"
            :disabled="activeQueryLoading"
            @click="loadActiveUsage"
          >
            <svg
              class="h-2.5 w-2.5"
              :class="{ 'animate-spin': activeQueryLoading }"
              fill="none"
              stroke="currentColor"
              viewBox="0 0 24 24"
            >
              <path
                stroke-linecap="round"
                stroke-linejoin="round"
                stroke-width="2"
                d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"
              />
            </svg>
            {{ t('admin.accounts.usageWindow.activeQuery') }}
          </button>
        </div>
        <ClaudeResetCreditsCell v-if="account.type === 'oauth'" :account="account" @redeemed="loadActiveUsage" />
      </div>
    </template>

    <!-- OpenAI OAuth accounts: single source from /usage API -->
    <template v-else-if="account.platform === 'openai' && account.type === 'oauth'">
      <div v-if="hasOpenAIUsageFallback || !loading" class="space-y-1">
        <UsageProgressBar
          v-if="usageInfo?.five_hour"
          label="5h"
          :utilization="usageInfo.five_hour.utilization"
          :utilization-unknown="usageInfo.five_hour.utilization_unknown"
          :resets-at="usageInfo.five_hour.resets_at"
          :window-stats="usageInfo.five_hour.window_stats"
          :show-now-when-idle="true"
          color="indigo"
        />
        <UsageProgressBar
          v-if="usageInfo?.seven_day"
          :label="codexLongUsageWindowLabel"
          :utilization="usageInfo.seven_day.utilization"
          :utilization-unknown="usageInfo.seven_day.utilization_unknown"
          :resets-at="usageInfo.seven_day.resets_at"
          :window-stats="usageInfo.seven_day.window_stats"
          :estimated-total-cost="openAISevenDayEstimatedTotalCost"
          :show-now-when-idle="true"
          color="emerald"
        />
        <div class="mt-1 flex flex-wrap items-center gap-1.5 whitespace-nowrap">
          <span
            v-if="showCodexResetCredits"
            class="inline-flex h-6 shrink-0 items-center rounded bg-emerald-50 px-1.5 text-[10px] font-medium text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300"
          >
            {{ t('admin.accounts.usageWindow.resetCredits') }} {{ codexResetCreditsAvailable }}
          </span>
          <div v-if="primaryCodexResetCreditExpiry" class="flex shrink-0 items-center gap-1">
            <span
              class="inline-flex h-6 max-w-[118px] items-center truncate rounded bg-gray-100 px-1.5 text-[10px] leading-4 text-gray-600 tabular-nums dark:bg-gray-800 dark:text-gray-300"
              :title="formatCodexResetCreditExpiry(primaryCodexResetCreditExpiry, 'full')"
            >
              {{ formatCodexResetCreditExpiry(primaryCodexResetCreditExpiry, 'short') }}
            </span>
            <button
              v-if="hiddenCodexResetCreditExpiryCount > 0"
              type="button"
              class="inline-flex h-6 items-center rounded-full bg-gray-100 px-1.5 text-[10px] font-medium leading-4 text-gray-600 transition-colors hover:bg-gray-200 dark:bg-gray-800 dark:text-gray-300 dark:hover:bg-gray-700"
              :aria-expanded="showCodexResetCreditDetails"
              :title="codexResetCreditExpiryTitle"
              @click="toggleCodexResetCreditDetails"
            >
              +{{ hiddenCodexResetCreditExpiryCount }}
            </button>
          </div>
          <button
            type="button"
            class="inline-flex h-6 shrink-0 items-center gap-0.5 rounded px-1 text-[10px] font-medium text-blue-600 transition-colors hover:bg-blue-50 disabled:cursor-not-allowed disabled:opacity-50 dark:text-blue-400 dark:hover:bg-blue-900/30"
            :disabled="activeQueryLoading"
            @click="loadActiveUsage"
          >
            <svg
              class="h-3 w-3"
              :class="{ 'animate-spin': activeQueryLoading }"
              fill="none"
              stroke="currentColor"
              viewBox="0 0 24 24"
            >
              <path
                stroke-linecap="round"
                stroke-linejoin="round"
                stroke-width="2"
                d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"
              />
            </svg>
            {{ t('admin.accounts.usageWindow.activeQuery') }}
          </button>
          <button
            v-if="showCodexResetCredits"
            type="button"
            class="inline-flex h-6 shrink-0 items-center gap-0.5 rounded px-1 text-[10px] font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50"
            :class="codexResetConfirming ? 'text-amber-700 hover:bg-amber-50 dark:text-amber-300 dark:hover:bg-amber-900/30' : 'text-amber-600 hover:bg-amber-50 dark:text-amber-300 dark:hover:bg-amber-900/30'"
            :disabled="codexResetCreditLoading || !canConsumeCodexResetCredit"
            :title="codexResetCreditButtonTitle"
            @click="consumeCodexResetCredit"
          >
            <svg
              class="h-3 w-3"
              :class="{ 'animate-spin': codexResetCreditLoading }"
              fill="none"
              stroke="currentColor"
              viewBox="0 0 24 24"
            >
              <path
                stroke-linecap="round"
                stroke-linejoin="round"
                stroke-width="2"
                d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"
              />
            </svg>
            {{ codexResetCreditButtonText }}
          </button>
          <button
            type="button"
            data-testid="codex-credit-balance"
            class="inline-flex h-6 shrink-0 items-center gap-1 rounded px-1 text-[10px] font-medium text-emerald-700 hover:bg-emerald-50 disabled:opacity-50 dark:text-emerald-300 dark:hover:bg-emerald-900/30"
            :disabled="codexCreditLoading || activeQueryLoading || codexResetCreditLoading"
            :title="t('admin.accounts.codexCreditBalance.hint')"
            @click="loadCodexCreditBalance"
          >
            {{ t('admin.accounts.codexCreditBalance.label') }}
            <span class="tabular-nums">{{ codexCreditBalanceDisplay }}</span>
          </button>
          <button
            v-if="showCodexInviteButton"
            type="button"
            class="inline-flex h-6 shrink-0 items-center rounded px-1 text-[10px] font-medium text-emerald-600 transition-colors hover:bg-emerald-50 dark:text-emerald-300 dark:hover:bg-emerald-900/30"
            @click="openCodexInviteDialog"
          >
            邀请
          </button>
        </div>
        <p v-if="codexCreditError" class="text-[10px] text-red-600 dark:text-red-400" role="status">
          {{ codexCreditError }}
        </p>
        <div
          v-if="showCodexResetCreditDetails && codexResetCreditExpirations.length > 1"
          class="mt-1 inline-grid max-w-full gap-0.5 rounded border border-gray-200 bg-white px-1.5 py-1 text-[10px] leading-4 text-gray-600 shadow-sm dark:border-gray-700 dark:bg-gray-900 dark:text-gray-300"
        >
          <span
            v-for="(expiresAt, index) in codexResetCreditExpirations"
            :key="`${expiresAt}-${index}`"
            class="flex min-w-0 items-center gap-1 tabular-nums"
            :title="formatCodexResetCreditExpiry(expiresAt, 'full')"
          >
            <span class="h-1 w-1 shrink-0 rounded-full bg-gray-400 dark:bg-gray-500" />
            <span class="truncate">{{ formatCodexResetCreditExpiry(expiresAt, 'short') }}</span>
          </span>
        </div>
        <div
          v-if="showCodexResetCredits"
          class="mt-1 flex min-w-max items-center gap-1 whitespace-nowrap"
          :class="{ 'opacity-50': codexAutoResetDisabled }"
        >
          <span :class="['shrink-0 text-[10px] font-semibold transition-colors', codexAutoResetLabelClass]">自动重置</span>
          <div
            class="relative grid h-6 w-[124px] shrink-0 grid-cols-4 rounded-md bg-gray-50 p-0.5 text-[10px] font-semibold ring-1 ring-gray-200 dark:bg-gray-900/60 dark:ring-gray-700"
            role="radiogroup"
            aria-label="自动重置"
          >
            <span
              class="absolute left-0.5 top-0.5 h-5 w-[29px] rounded shadow-sm transition-all duration-200 ease-out"
              :class="codexAutoResetThumbClass"
              :style="{ transform: `translateX(${codexAutoResetThumbOffset}px)` }"
            ></span>
            <button
              v-for="option in codexAutoResetOptions"
              :key="option.value"
              type="button"
              class="relative z-10 h-5 shrink-0 rounded transition-colors"
              :class="codexAutoResetOptionClass(option.value)"
              :disabled="codexAutoResetDisabled || codexAutoResetModeLoading"
              role="radio"
              :aria-checked="codexAutoResetMode === option.value"
              @click="updateCodexAutoResetMode(option.value)"
            >
              {{ option.label }}
            </button>
          </div>
        </div>
      </div>
      <div v-else-if="loading && !usageInfo" class="space-y-1.5">
        <div class="flex items-center gap-1">
          <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
          <div class="h-1.5 w-8 animate-pulse rounded-full bg-gray-200 dark:bg-gray-700"></div>
          <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
        </div>
        <div class="flex items-center gap-1">
          <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
          <div class="h-1.5 w-8 animate-pulse rounded-full bg-gray-200 dark:bg-gray-700"></div>
          <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
        </div>
      </div>
      <div v-else class="text-xs text-gray-400">-</div>
    </template>

    <!-- Antigravity OAuth accounts: fetch usage from API -->
    <template v-else-if="account.platform === 'antigravity' && account.type === 'oauth'">
      <!-- 账户类型徽章 -->
      <div v-if="antigravityTierLabel" class="mb-1 flex items-center gap-1">
        <span
          :class="[
            'inline-block rounded px-1.5 py-0.5 text-[10px] font-medium',
            antigravityTierClass
          ]"
        >
          {{ antigravityTierLabel }}
        </span>
        <!-- 不合格账户警告图标 -->
        <span
          v-if="hasIneligibleTiers"
          class="group relative cursor-help"
        >
          <svg
            class="h-3.5 w-3.5 text-red-500"
            fill="currentColor"
            viewBox="0 0 20 20"
          >
            <path
              fill-rule="evenodd"
              d="M18 10a8 8 0 11-16 0 8 8 0 0116 0zm-7 4a1 1 0 11-2 0 1 1 0 012 0zm-1-9a1 1 0 00-1 1v4a1 1 0 102 0V6a1 1 0 00-1-1z"
              clip-rule="evenodd"
            />
          </svg>
          <span
            class="pointer-events-none absolute left-0 top-full z-50 mt-1 w-80 whitespace-normal break-words rounded bg-gray-900 px-3 py-2 text-xs leading-relaxed text-white opacity-0 shadow-lg transition-opacity group-hover:opacity-100 dark:bg-gray-700"
          >
            {{ t('admin.accounts.ineligibleWarning') }}
          </span>
        </span>
      </div>

      <!-- Forbidden state (403) -->
      <div v-if="isForbidden" class="space-y-1">
        <span
          :class="[
            'inline-block rounded px-1.5 py-0.5 text-[10px] font-medium',
            forbiddenBadgeClass
          ]"
        >
          {{ forbiddenLabel }}
        </span>
        <div v-if="validationURL" class="flex items-center gap-1">
          <a
            :href="validationURL"
            target="_blank"
            rel="noopener noreferrer"
            class="text-[10px] text-blue-600 hover:text-blue-800 hover:underline dark:text-blue-400 dark:hover:text-blue-300"
            :title="t('admin.accounts.openVerification')"
          >
            {{ t('admin.accounts.openVerification') }}
          </a>
          <button
            type="button"
            class="text-[10px] text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200"
            :title="t('admin.accounts.copyLink')"
            @click="copyValidationURL"
          >
            {{ linkCopied ? t('admin.accounts.linkCopied') : t('admin.accounts.copyLink') }}
          </button>
        </div>
      </div>

      <!-- Needs reauth (401) -->
      <div v-else-if="needsReauth" class="space-y-1">
        <span class="inline-block rounded px-1.5 py-0.5 text-[10px] font-medium bg-orange-100 text-orange-700 dark:bg-orange-900/40 dark:text-orange-300">
          {{ t('admin.accounts.needsReauth') }}
        </span>
      </div>

      <!-- Degraded error (non-403, non-401) -->
      <div v-else-if="usageInfo?.error && !usageInfo?.antigravity_quota_groups?.length && !hasAntigravityQuotaFromAPI" class="space-y-1">
        <span class="inline-block rounded px-1.5 py-0.5 text-[10px] font-medium bg-amber-100 text-amber-700 dark:bg-amber-900/40 dark:text-amber-300">
          {{ usageErrorLabel }}
        </span>
      </div>

      <!-- Loading state -->
      <div v-else-if="loading && !usageInfo" class="space-y-1.5">
        <div class="flex items-center gap-1">
          <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
          <div class="h-1.5 w-8 animate-pulse rounded-full bg-gray-200 dark:bg-gray-700"></div>
          <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
        </div>
      </div>

      <!-- Error state -->
      <div v-else-if="error && !usageInfo" class="text-xs text-red-500">
        {{ error }}
      </div>

      <div v-else-if="usageInfo?.antigravity_quota_groups?.length" class="space-y-1.5">
        <AntigravityQuotaWindows :groups="usageInfo.antigravity_quota_groups" :sources="usageInfo.antigravity_quota_sources" />
        <div v-if="aiCreditsDisplay" class="text-[10px] text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.aiCreditsBalance') }}: {{ aiCreditsDisplay }}
        </div>
      </div>

      <!-- Usage data from API -->
      <div v-else-if="hasAntigravityQuotaFromAPI" class="space-y-1">
        <!-- Gemini 3 Pro -->
        <UsageProgressBar
          v-if="antigravity3ProUsageFromAPI !== null"
          :label="t('admin.accounts.usageWindow.gemini3Pro')"
          :utilization="antigravity3ProUsageFromAPI.utilization"
          :resets-at="antigravity3ProUsageFromAPI.resetTime"
          color="indigo"
        />

        <!-- Gemini 3 Flash -->
        <UsageProgressBar
          v-if="antigravity3FlashUsageFromAPI !== null"
          :label="t('admin.accounts.usageWindow.gemini3Flash')"
          :utilization="antigravity3FlashUsageFromAPI.utilization"
          :resets-at="antigravity3FlashUsageFromAPI.resetTime"
          color="emerald"
        />

        <!-- Gemini 3 Image -->
        <UsageProgressBar
          v-if="antigravity3ImageUsageFromAPI !== null"
          :label="t('admin.accounts.usageWindow.gemini3Image')"
          :utilization="antigravity3ImageUsageFromAPI.utilization"
          :resets-at="antigravity3ImageUsageFromAPI.resetTime"
          color="purple"
        />

        <!-- Claude -->
        <UsageProgressBar
          v-if="antigravityClaudeUsageFromAPI !== null"
          :label="t('admin.accounts.usageWindow.claude')"
          :utilization="antigravityClaudeUsageFromAPI.utilization"
          :resets-at="antigravityClaudeUsageFromAPI.resetTime"
          color="amber"
        />

        <div v-if="aiCreditsDisplay" class="mt-1 text-[10px] text-gray-500 dark:text-gray-400">
          💳 {{ t('admin.accounts.aiCreditsBalance') }}: {{ aiCreditsDisplay }}
        </div>
      </div>
      <div v-else-if="aiCreditsDisplay" class="text-[10px] text-gray-500 dark:text-gray-400">
        💳 {{ t('admin.accounts.aiCreditsBalance') }}: {{ aiCreditsDisplay }}
      </div>
      <div v-else class="text-xs text-gray-400">-</div>
      <div class="mt-1 flex items-center">
        <button
          type="button"
          data-testid="ag-usage-query"
          class="inline-flex h-6 items-center gap-1 rounded px-1.5 text-[10px] font-medium text-blue-600 transition-colors hover:bg-blue-50 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 disabled:cursor-not-allowed disabled:opacity-50 dark:text-blue-400 dark:hover:bg-blue-900/30"
          :disabled="activeQueryLoading"
          @click="loadActiveUsage"
        >
          <svg class="h-3 w-3" :class="{ 'animate-spin': activeQueryLoading }" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m14.836 2A7.5 7.5 0 004.582 9M4.582 9H9m11 11v-5h-.582m0 0A7.5 7.5 0 015.582 16m13.836-1H15" />
          </svg>
          {{ activeQueryLoading ? t('common.loading') : t('admin.accounts.usageWindow.activeQuery') }}
        </button>
      </div>
    </template>

    <!-- Gemini platform: show quota + local usage window -->
    <template v-else-if="account.platform === 'gemini'">
      <!-- Auth Type + Tier Badge (first line) -->
      <div v-if="geminiAuthTypeLabel" class="mb-1 flex items-center gap-1">
        <span
          :class="[
            'inline-block rounded px-1.5 py-0.5 text-[10px] font-medium',
            geminiTierClass
          ]"
        >
          {{ geminiAuthTypeLabel }}
        </span>
        <!-- Help icon -->
        <span
          class="group relative cursor-help"
        >
          <svg
            class="h-3.5 w-3.5 text-gray-400 hover:text-gray-600 dark:text-gray-500 dark:hover:text-gray-300"
            fill="currentColor"
            viewBox="0 0 20 20"
          >
            <path
              fill-rule="evenodd"
              d="M18 10a8 8 0 11-16 0 8 8 0 0116 0zm-8-3a1 1 0 00-.867.5 1 1 0 11-1.731-1A3 3 0 0113 8a3.001 3.001 0 01-2 2.83V11a1 1 0 11-2 0v-1a1 1 0 011-1 1 1 0 100-2zm0 8a1 1 0 100-2 1 1 0 000 2z"
              clip-rule="evenodd"
            />
          </svg>
          <span
            class="pointer-events-none absolute left-0 top-full z-50 mt-1 w-80 whitespace-normal break-words rounded bg-gray-900 px-3 py-2 text-xs leading-relaxed text-white opacity-0 shadow-lg transition-opacity group-hover:opacity-100 dark:bg-gray-700"
          >
            <div class="font-semibold mb-1">{{ t('admin.accounts.gemini.quotaPolicy.title') }}</div>
            <div class="mb-2 text-gray-300">{{ t('admin.accounts.gemini.quotaPolicy.note') }}</div>
            <div class="space-y-1">
              <div><strong>{{ geminiQuotaPolicyChannel }}:</strong></div>
              <div class="pl-2">• {{ geminiQuotaPolicyLimits }}</div>
              <div class="mt-2">
                <a :href="geminiQuotaPolicyDocsUrl" target="_blank" rel="noopener noreferrer" class="text-blue-400 hover:text-blue-300 underline">
                  {{ t('admin.accounts.gemini.quotaPolicy.columns.docs') }} →
                </a>
              </div>
            </div>
          </span>
        </span>
      </div>

      <div v-if="hasApiKeyQuota" class="mb-1 space-y-1 rounded-md border border-indigo-100 bg-indigo-50/40 p-1.5 dark:border-indigo-900/40 dark:bg-indigo-950/20" data-testid="gemini-account-quota">
        <UsageProgressBar v-if="quotaDailyBar" label="1d" :utilization="quotaDailyBar.utilization" :resets-at="quotaDailyBar.resetsAt" color="indigo" />
        <UsageProgressBar v-if="quotaWeeklyBar" label="7d" :utilization="quotaWeeklyBar.utilization" :resets-at="quotaWeeklyBar.resetsAt" color="emerald" />
        <UsageProgressBar v-if="quotaTotalBar" label="total" :utilization="quotaTotalBar.utilization" color="purple" />
      </div>

      <!-- Usage data or unlimited flow -->
      <div class="space-y-1">
        <div
          v-if="showGeminiTodayStats && todayStats"
          class="mb-0.5 flex items-center"
        >
          <div class="flex items-center gap-1.5 text-[9px] text-gray-500 dark:text-gray-400">
            <span class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-gray-800">
              {{ formatKeyRequests }} req
            </span>
            <span class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-gray-800">
              {{ formatKeyTokens }}
            </span>
            <span class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-gray-800" :title="t('usage.accountBilled')">
              A ${{ formatKeyCost }}
            </span>
            <span
              v-if="todayStats.user_cost != null"
              class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-gray-800"
              :title="t('usage.userBilled')"
            >
              U ${{ formatKeyUserCost }}
            </span>
          </div>
        </div>
        <div
          v-else-if="showGeminiTodayStats && todayStatsLoading"
          class="mb-0.5 flex items-center gap-1"
        >
          <div class="h-3 w-10 animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
          <div class="h-3 w-8 animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
          <div class="h-3 w-12 animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
        </div>
        <div v-if="loading && !usageInfo" class="space-y-1">
          <div class="flex items-center gap-1">
            <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
            <div class="h-1.5 w-8 animate-pulse rounded-full bg-gray-200 dark:bg-gray-700"></div>
            <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
          </div>
        </div>
        <div v-else-if="error && !usageInfo" class="text-xs text-red-500">
          {{ error }}
        </div>
        <!-- Gemini: show daily usage bars when available -->
        <div v-else-if="geminiUsageAvailable" class="space-y-1">
          <UsageProgressBar
            v-for="bar in geminiUsageBars"
            :key="bar.key"
            :label="bar.label"
            :utilization="bar.utilization"
            :resets-at="bar.resetsAt"
            :window-stats="bar.windowStats"
            :color="bar.color"
          />
          <p class="mt-1 text-[9px] leading-tight text-gray-400 dark:text-gray-500 italic">
            * {{ t('admin.accounts.gemini.quotaPolicy.simulatedNote') || 'Simulated quota' }}
          </p>
        </div>
        <!-- AI Studio Client OAuth: show unlimited flow (no usage tracking) -->
        <div v-else class="text-xs text-gray-400">
          {{ t('admin.accounts.gemini.rateLimit.unlimited') }}
        </div>
      </div>
    </template>

    <!-- Grok OAuth accounts: passive quota headers + admin-triggered probe -->
    <template v-else-if="account.platform === 'grok' && account.type === 'oauth'">
      <div v-if="loading && !usageInfo" class="space-y-1.5">
        <div class="flex items-center gap-1">
          <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
          <div class="h-1.5 w-8 animate-pulse rounded-full bg-gray-200 dark:bg-gray-700"></div>
          <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
        </div>
      </div>
      <div v-else-if="error && !usageInfo" class="text-xs text-red-500">
        {{ error }}
      </div>
      <div v-else class="space-y-1">
        <div v-if="grokEntitlementLabel" class="flex items-center gap-1">
          <span :class="['inline-block rounded px-1.5 py-0.5 text-[10px] font-medium', grokEntitlementClass]">
            {{ grokEntitlementLabel }}
          </span>
          <span
            v-if="usageInfo?.grok_quota_snapshot_state"
            class="text-[9px] text-gray-400 dark:text-gray-500"
          >
            {{ usageInfo.grok_quota_snapshot_state }}
          </span>
        </div>

        <UsageProgressBar
          v-if="grokWeeklyBillingBar"
          label="7d"
          :utilization="grokWeeklyBillingBar.utilization"
          :resets-at="grokWeeklyBillingBar.resetsAt"
          color="indigo"
        />
        <UsageProgressBar
          v-if="!grokWeeklyBillingBar && !grokIsFree && grokRequestQuotaBar"
          label="req"
          :utilization="grokRequestQuotaBar.utilization"
          :resets-at="grokRequestQuotaBar.resetsAt"
          :remaining-capacity="true"
          color="indigo"
        />
        <UsageProgressBar
          v-if="!grokWeeklyBillingBar && !grokIsFree && grokTokenQuotaBar"
          label="tok"
          :utilization="grokTokenQuotaBar.utilization"
          :resets-at="grokTokenQuotaBar.resetsAt"
          :remaining-capacity="true"
          color="emerald"
        />
        <UsageProgressBar
          v-if="grokFreeTokenBar"
          label="24h"
          :title="t('admin.accounts.usageWindow.grokFreeQuota24hHint', { limit: formatCompactNumber(grokFreeTokenBar.limit) })"
          :utilization="grokFreeTokenBar.utilization"
          :show-now-when-idle="true"
          color="emerald"
        />

        <div
          v-if="grokLocalUsage"
          class="flex items-center gap-1.5 text-[9px] text-gray-500 dark:text-gray-400"
        >
          <span class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-gray-800">
            {{ formatGrokLocalRequests }} req
          </span>
          <span class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-gray-800">
            {{ formatGrokLocalTokens }}
          </span>
          <span class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-gray-800">
            ${{ formatGrokLocalCost }}
          </span>
        </div>

        <div class="mt-1 flex items-center gap-1.5">
          <button
            type="button"
            class="inline-flex h-6 shrink-0 items-center gap-0.5 rounded px-1 text-[10px] font-medium text-blue-600 transition-colors hover:bg-blue-50 disabled:cursor-not-allowed disabled:opacity-50 dark:text-blue-400 dark:hover:bg-blue-900/30"
            :disabled="activeQueryLoading"
            @click="loadGrokQuotaProbe"
          >
            <svg
              class="h-3 w-3"
              :class="{ 'animate-spin': activeQueryLoading }"
              fill="none"
              stroke="currentColor"
              viewBox="0 0 24 24"
            >
              <path
                stroke-linecap="round"
                stroke-linejoin="round"
                stroke-width="2"
                d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"
              />
            </svg>
            {{ t('admin.accounts.usageWindow.activeQuery') }}
          </button>
          <span
            v-if="grokLastSeenLabel"
            class="text-[9px] text-gray-400 dark:text-gray-500"
            :title="grokLastSeenTitle"
          >
            {{ grokLastSeenLabel }}
          </span>
        </div>

        <div
          v-if="!grokWeeklyBillingBar && !grokFreeTokenBar && !grokRequestQuotaBar && !grokTokenQuotaBar && !grokLocalUsage"
          class="text-xs text-gray-400"
        >
          -
        </div>
      </div>
    </template>

    <!-- Other accounts: no usage window -->
    <template v-else>
      <div class="text-xs text-gray-400">-</div>
    </template>
  </div>

  <!-- Non-OAuth/Setup-Token accounts -->
  <div ref="rootRef" v-else>
    <!-- Gemini API Key accounts: show quota info -->
    <AccountQuotaInfo v-if="account.platform === 'gemini'" :account="account" />
    <!-- Key/Bedrock accounts: show today stats + optional quota bars -->
    <div v-else class="space-y-1">
      <!-- Today stats row (requests, tokens, cost, user_cost) -->
      <div
        v-if="todayStats"
        class="mb-0.5 flex items-center"
      >
        <div class="flex items-center gap-1.5 text-[9px] text-gray-500 dark:text-gray-400">
          <span class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-gray-800">
            {{ formatKeyRequests }} req
          </span>
          <span class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-gray-800">
            {{ formatKeyTokens }}
          </span>
          <span class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-gray-800" :title="t('usage.accountBilled')">
            A ${{ formatKeyCost }}
          </span>
          <span
            v-if="todayStats.user_cost != null"
            class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-gray-800"
            :title="t('usage.userBilled')"
          >
            U ${{ formatKeyUserCost }}
          </span>
        </div>
      </div>
      <!-- Loading skeleton for today stats -->
      <div
        v-else-if="todayStatsLoading"
        class="mb-0.5 flex items-center gap-1"
      >
        <div class="h-3 w-10 animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
        <div class="h-3 w-8 animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
        <div class="h-3 w-12 animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
      </div>

      <!-- API Key accounts with quota limits: show progress bars -->
      <UsageProgressBar
        v-if="quotaDailyBar"
        label="1d"
        :utilization="quotaDailyBar.utilization"
        :resets-at="quotaDailyBar.resetsAt"
        color="indigo"
      />
      <UsageProgressBar
        v-if="quotaWeeklyBar"
        label="7d"
        :utilization="quotaWeeklyBar.utilization"
        :resets-at="quotaWeeklyBar.resetsAt"
        color="emerald"
      />
      <UsageProgressBar
        v-if="quotaTotalBar"
        label="total"
        :utilization="quotaTotalBar.utilization"
        color="purple"
      />

      <!-- No data at all -->
      <div v-if="!todayStats && !todayStatsLoading && !hasApiKeyQuota" class="text-xs text-gray-400">-</div>
    </div>
  </div>
  <Teleport to="body">
    <div
      v-if="codexInviteDialogOpen"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/40 px-4"
      @click.self="closeCodexInviteDialog"
    >
      <div class="w-full max-w-sm rounded-lg bg-white p-4 shadow-xl ring-1 ring-black/5 dark:bg-gray-900 dark:ring-white/10">
        <div class="mb-3 flex items-center justify-between">
          <h3 class="text-sm font-semibold text-gray-900 dark:text-gray-100">邀请</h3>
          <button
            type="button"
            class="rounded p-1 text-gray-400 hover:bg-gray-100 hover:text-gray-600 dark:hover:bg-gray-800 dark:hover:text-gray-200"
            aria-label="关闭"
            @click="closeCodexInviteDialog"
          >
            ×
          </button>
        </div>
        <div class="space-y-3">
          <div v-if="codexPendingInviteEmails.length" class="space-y-1">
            <div class="mb-1 text-xs text-gray-500 dark:text-gray-400">已邀请</div>
            <div class="max-h-24 space-y-1 overflow-y-auto rounded bg-gray-50 px-2 py-1.5 dark:bg-gray-950/60">
              <div
                v-for="email in codexPendingInviteEmails"
                :key="email"
                class="truncate text-xs text-gray-700 dark:text-gray-200"
                :title="email"
              >
                {{ email }}
              </div>
            </div>
          </div>
          <input
            v-model="codexInviteEmail"
            type="email"
            class="w-full rounded border border-gray-300 bg-white px-3 py-2 text-sm text-gray-900 outline-none transition-colors focus:border-emerald-500 dark:border-gray-700 dark:bg-gray-950 dark:text-gray-100"
            placeholder="输入邮箱"
            @keydown.enter="sendCodexInvite"
          />
          <button
            type="button"
            class="w-full rounded bg-emerald-600 px-3 py-2 text-sm font-medium text-white transition-colors hover:bg-emerald-700 disabled:cursor-not-allowed disabled:opacity-50"
            :disabled="codexInviteSending || !codexInviteEmail.trim()"
            @click="sendCodexInvite"
          >
            {{ codexInviteSending ? '发送中...' : '发送' }}
          </button>
          <div v-if="codexInviteSent" class="text-xs text-emerald-600 dark:text-emerald-300">{{ codexInviteSuccessMessage }}</div>
          <div v-if="codexInviteError" class="text-xs text-red-500">{{ codexInviteError }}</div>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { supportsAccountQuota } from '@/utils/accountQuota'
import { ref, computed, onMounted, onBeforeUnmount, onUnmounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { Account, AccountUsageInfo, GeminiCredentials, WindowStats } from '@/types'
import { buildPassiveAccountUsageRefreshKey } from '@/utils/accountUsageRefresh'
import { enqueueUsageRequest } from '@/utils/usageLoadQueue'
import { formatCompactNumber } from '@/utils/format'
import AntigravityQuotaWindows from './AntigravityQuotaWindows.vue'
import UsageProgressBar from './UsageProgressBar.vue'
import AccountQuotaInfo from './AccountQuotaInfo.vue'
import OllamaCloudUsageCell from './OllamaCloudUsageCell.vue'
import { ollamaUsageBaseURL } from '@/utils/additionalProviders'
import type { OpenAICodexCredits } from '@/api/admin/accounts'
import ClaudeResetCreditsCell from './ClaudeResetCreditsCell.vue'
import OpenCodeGoUsageCell from './OpenCodeGoUsageCell.vue'
import { isOpenCodeUsageAccount } from '@/api/admin/opencodeUsage'
import CNProviderUsageCell from './CNProviderUsageCell.vue'

// Module-level cache shared across all AccountUsageCell instances
const _usageCache = new Map<number, { data: AccountUsageInfo; ts: number }>()
const USAGE_CACHE_TTL = 5 * 60 * 1000 // 5 minutes
type CodexAutoResetMode = 'off' | 'short' | 'long' | 'both'

const props = withDefaults(
  defineProps<{
    account: Account
    todayStats?: WindowStats | null
    todayStatsLoading?: boolean
    manualRefreshToken?: number
  }>(),
  {
    todayStats: null,
    todayStatsLoading: false,
    manualRefreshToken: 0
  }
)

const { t } = useI18n()
const desktopViewportQuery = '(min-width: 768px)'

const unmounted = ref(false)
let usageGeneration = 0
// Successful account mutations invalidate older reads without ending their loading lifetime.
let usageRevision = 0
let accountGeneration = 0
let codexResetCreditQueryGeneration = 0
let codexInviteQueryGeneration = 0
const usageIdentity = () => `${props.account.id}:${props.account.platform}:${props.account.type}`
const ownsUsageResult = (generation: number, identity: string) =>
  !unmounted.value && generation === usageGeneration && identity === usageIdentity()
// Account actions have a separate lifetime from passive usage refreshes.
const captureAccountScope = () => {
  const generation = accountGeneration
  const identity = usageIdentity()
  return {
    accountID: props.account.id,
    isCurrent: () => !unmounted.value && generation === accountGeneration && identity === usageIdentity()
  }
}
onBeforeUnmount(() => { unmounted.value = true; usageGeneration++; accountGeneration++ })

const loading = ref(false)
const activeQueryLoading = ref(false)
const codexCreditBalance = ref<OpenAICodexCredits | null>(null)
const codexCreditLoading = ref(false)
const codexCreditError = ref('')
const codexResetCreditLoading = ref(false)
const codexAutoResetModeLoading = ref(false)
const codexResetConfirming = ref(false)
const showCodexResetCreditDetails = ref(false)
const codexInviteDialogOpen = ref(false)
const codexInviteEmail = ref('')
const codexInviteSending = ref(false)
const codexInviteSent = ref(false)
const codexInviteError = ref('')
const codexInviteSuccessMessage = ref('邀请已发送')
const error = ref<string | null>(null)
const usageInfo = ref<AccountUsageInfo | null>(null)
const rootRef = ref<HTMLElement | null>(null)
const isDesktopViewport = ref(
  typeof window === 'undefined' ? true : window.matchMedia(desktopViewportQuery).matches
)
const hasEnteredViewport = ref(false)
const pendingAutoLoad = ref(false)
const pendingAutoLoadSource = ref<'passive' | 'active' | undefined>(undefined)

let desktopViewportMediaQuery: MediaQueryList | null = null
let desktopViewportListener: ((event: MediaQueryListEvent) => void) | null = null
let visibilityObserver: IntersectionObserver | null = null

// Show usage windows for OAuth and Setup Token accounts
const showUsageWindows = computed(() => {
  if (ollamaUsageBaseURL(props.account)) return true
  if (isOpenCodeUsageAccount(props.account)) return true
  // Domestic API-key accounts expose their provider balance/quota in the
  // dedicated CNProviderUsageCell below. Keep that cell inside the same
  // viewport-gated wrapper used by the other usage panels.
  if (props.account.type === 'apikey' && ['kimi', 'zhipu', 'deepseek', 'minimax', 'opencode_go', 'command_code', 'cline'].includes(props.account.platform)) return true
  // Gemini: we can always compute local usage windows from DB logs (simulated quotas).
  if (props.account.platform === 'gemini') return true
  return props.account.type === 'oauth' || props.account.type === 'setup-token'
})

const shouldFetchUsage = computed(() => {
  if (props.account.platform === 'anthropic') {
    return props.account.type === 'oauth' || props.account.type === 'setup-token'
  }
  if (props.account.platform === 'gemini') {
    return true
  }
  if (props.account.platform === 'antigravity') {
    return props.account.type === 'oauth'
  }
  if (props.account.platform === 'grok') {
    return props.account.type === 'oauth'
  }
  if (props.account.platform === 'openai') {
    return props.account.type === 'oauth'
  }
  return false
})

const showGeminiTodayStats = computed(() => {
  return props.account.platform === 'gemini' && props.account.type === 'service_account'
})

const geminiUsageAvailable = computed(() => {
  return (
    !!usageInfo.value?.gemini_shared_daily ||
    !!usageInfo.value?.gemini_pro_daily ||
    !!usageInfo.value?.gemini_flash_daily ||
    !!usageInfo.value?.gemini_shared_minute ||
    !!usageInfo.value?.gemini_pro_minute ||
    !!usageInfo.value?.gemini_flash_minute
  )
})

const hasOpenAIUsageFallback = computed(() => {
  if (props.account.platform !== 'openai' || props.account.type !== 'oauth') return false
  return true
})

const openAISevenDayEstimatedTotalCost = computed(() => {
  const sevenDay = usageInfo.value?.seven_day
  const utilization = sevenDay?.utilization
  const currentCost = sevenDay?.window_stats?.cost
  if (
    typeof utilization !== 'number' ||
    typeof currentCost !== 'number' ||
    !Number.isFinite(utilization) ||
    !Number.isFinite(currentCost) ||
    utilization <= 0 ||
    currentCost <= 0
  ) {
    return null
  }

  const estimate = (currentCost * 100) / utilization
  return Number.isFinite(estimate) && estimate > 0 ? estimate : null
})

const isShadow = computed(() => props.account.parent_account_id != null)

const showCodexResetCredits = computed(() => {
  if (props.account.platform !== 'openai' || props.account.type !== 'oauth') return false
  return usageInfo.value?.codex_reset_credits_supported === true
})

const codexResetCreditsAvailable = computed(() => {
  const count = usageInfo.value?.codex_reset_credits_available_count
  return typeof count === 'number' && Number.isFinite(count) ? Math.max(0, count) : 0
})

const codexResetCreditExpirations = computed(() => {
  const values = usageInfo.value?.codex_reset_credit_expirations ?? []
  return values
    .map((expiresAt) => expiresAt?.trim() ?? '')
    .filter((expiresAt) => expiresAt.length > 0)
    .sort(compareCodexResetCreditExpiry)
})

const primaryCodexResetCreditExpiry = computed(() => codexResetCreditExpirations.value[0] ?? '')
const hiddenCodexResetCreditExpiryCount = computed(() => Math.max(codexResetCreditExpirations.value.length - 1, 0))
const codexResetCreditExpiryTitle = computed(() =>
  codexResetCreditExpirations.value
    .map((expiresAt) => formatCodexResetCreditExpiry(expiresAt, 'full'))
    .join('\n')
)

const canConsumeCodexResetCredit = computed(() => {
  return showCodexResetCredits.value && !isShadow.value && codexResetCreditsAvailable.value > 0
})

const codexResetCreditButtonTitle = computed(() => {
  if (isShadow.value) return '影子账号不支持重置次数消耗，请在母账号上操作'
  if (codexResetCreditsAvailable.value <= 0) return '没有可用重置次数'
  return ''
})

const codexCreditBalanceDisplay = computed(() => {
  const credits = codexCreditBalance.value
  if (!credits) return '—'
  if (credits.unlimited) return t('admin.accounts.codexCreditBalance.unlimited')
  if (!credits.has_credits) return '0'
  const balance = credits.balance?.trim()
  return balance && balance.length <= 24 && /^\d+(?:\.\d+)?$/.test(balance) ? balance : t('admin.accounts.codexCreditBalance.available')
})

const codexInvites = computed(() => usageInfo.value?.codex_invites ?? null)

const codexPendingInviteEmails = computed(() => {
  const invites = codexInvites.value
  if (!invites) return []
  const listEmails = Array.isArray(invites.list)
    ? invites.list
      .map((invite) => invite?.email)
      .filter((email): email is string => typeof email === 'string' && email.trim().length > 0)
    : []
  if (listEmails.length > 0) return listEmails
  const emails = invites.pendingEmails
  return Array.isArray(emails) ? emails.filter((email) => typeof email === 'string' && email.trim()) : []
})

const showCodexInviteButton = computed(() => {
  return props.account.platform === 'openai' && props.account.type === 'oauth' && !isShadow.value
})

const codexAutoResetDisabled = computed(() => !canConsumeCodexResetCredit.value)

const codexAutoResetMode = computed<CodexAutoResetMode>(() => {
  if (!canConsumeCodexResetCredit.value) return 'off'
  const mode = usageInfo.value?.codex_auto_reset_mode
  if (mode === 'short' || mode === '5h') return 'short'
  if (mode === 'long' || mode === '7d') return 'long'
  if (mode === 'both' || mode === 'all' || mode === '5h_7d') return 'both'
  return 'off'
})

const codexLongWindowLabel = computed(() => {
  const minutes = usageInfo.value?.seven_day?.window_minutes
  if (typeof minutes !== 'number' || !Number.isFinite(minutes) || minutes <= 0) return '周/月'
  if (minutes >= 27 * 24 * 60) return '月'
  if (minutes >= 6 * 24 * 60) return '周'
  return '长'
})

const codexLongUsageWindowLabel = computed(() => {
  const minutes = usageInfo.value?.seven_day?.window_minutes
  if (typeof minutes !== 'number' || !Number.isFinite(minutes) || minutes <= 0) return '7d'
  if (minutes >= 27 * 24 * 60) return '月'
  if (minutes >= 6 * 24 * 60) return '7d'
  return '长'
})

const codexAutoResetOptions = computed<Array<{ value: CodexAutoResetMode; label: string }>>(() => [
  { value: 'off', label: '关' },
  { value: 'short', label: '小时' },
  { value: 'long', label: codexLongWindowLabel.value },
  { value: 'both', label: '双窗' }
])

const codexAutoResetThumbOffset = computed(() => {
  const index = codexAutoResetOptions.value.findIndex(option => option.value === codexAutoResetMode.value)
  return Math.max(index, 0) * 29.5
})

const codexAutoResetThumbClass = computed(() => {
  switch (codexAutoResetMode.value) {
    case 'short':
      return 'bg-blue-500 shadow-blue-500/20'
    case 'long':
      return 'bg-violet-500 shadow-violet-500/20'
    case 'both':
      return 'bg-gradient-to-r from-blue-500 to-violet-500 shadow-blue-500/20'
    default:
      return 'translate-x-0 bg-gray-500 shadow-gray-500/20'
  }
})

const codexAutoResetOptionClass = (mode: CodexAutoResetMode) => {
  if (codexAutoResetMode.value === mode) {
    return 'text-white'
  }
  switch (mode) {
    case 'short':
      return 'text-blue-600 hover:bg-blue-50 dark:text-blue-300 dark:hover:bg-blue-500/10'
    case 'long':
      return 'text-violet-600 hover:bg-violet-50 dark:text-violet-300 dark:hover:bg-violet-500/10'
    case 'both':
      return 'text-indigo-600 hover:bg-indigo-50 dark:text-indigo-300 dark:hover:bg-indigo-500/10'
    default:
      return 'text-gray-500 hover:bg-gray-100 hover:text-gray-700 dark:text-gray-400 dark:hover:bg-gray-800 dark:hover:text-gray-200'
  }
}

const codexAutoResetLabelClass = computed(() => {
  switch (codexAutoResetMode.value) {
    case 'short':
      return 'text-blue-600 dark:text-blue-300'
    case 'long':
      return 'text-violet-600 dark:text-violet-300'
    case 'both':
      return 'text-indigo-600 dark:text-indigo-300'
    default:
      return 'text-gray-500 dark:text-gray-400'
  }
})

const codexResetCreditButtonText = computed(() => {
  if (codexResetCreditLoading.value) return '处理中'
  return codexResetConfirming.value ? '确认重置？' : '重置'
})

const getCodexResetCreditExpiryTime = (value: string): number => {
  const time = new Date(value).getTime()
  return Number.isNaN(time) ? Number.POSITIVE_INFINITY : time
}

const compareCodexResetCreditExpiry = (a: string, b: string): number => {
  const diff = getCodexResetCreditExpiryTime(a) - getCodexResetCreditExpiryTime(b)
  if (diff !== 0) return diff
  return a.localeCompare(b)
}

const formatCodexResetCreditExpiry = (value: string, style: 'short' | 'full'): string => {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  const options: Intl.DateTimeFormatOptions = {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit'
  }
  if (style === 'full') {
    options.year = 'numeric'
  }
  return new Intl.DateTimeFormat(undefined, options).format(date)
}

const toggleCodexResetCreditDetails = () => {
  if (hiddenCodexResetCreditExpiryCount.value <= 0) return
  showCodexResetCreditDetails.value = !showCodexResetCreditDetails.value
}

const mergeUsageInfo = (next: Partial<AccountUsageInfo>) => {
  const merged = {
    ...(usageInfo.value ?? {
      updated_at: null,
      five_hour: null,
      seven_day: null,
      seven_day_sonnet: null
    }),
    ...next
  } as AccountUsageInfo
  usageInfo.value = merged
  _usageCache.set(props.account.id, { data: merged, ts: Date.now() })
}

const refreshCodexResetCreditUsage = async () => {
  if (props.account.platform !== 'openai' || props.account.type !== 'oauth') return
  const scope = captureAccountScope()
  const generation = ++codexResetCreditQueryGeneration
  const inviteGeneration = ++codexInviteQueryGeneration
  const result = await adminAPI.accounts.queryOpenAIQuota(scope.accountID)
  if (!scope.isCurrent() || generation !== codexResetCreditQueryGeneration) return
  codexCreditBalance.value = result.credits ?? null
  const count = result.rate_limit_reset_credits?.available_count
  const expirations = result.rate_limit_reset_credits?.credits
    ?.map((credit) => credit.expires_at?.trim() ?? '')
    .filter((expiresAt) => expiresAt.length > 0) ?? []
  mergeUsageInfo({
    codex_reset_credits_supported: true,
    codex_reset_credits_available_count: typeof count === 'number' && Number.isFinite(count) ? Math.max(0, count) : 0,
    codex_reset_credit_expirations: expirations,
    ...(inviteGeneration === codexInviteQueryGeneration ? { codex_invites: result.invites ?? null } : {})
  })
}

const loadCodexCreditBalance = async () => {
  if (codexCreditLoading.value) return
  const scope = captureAccountScope()
  codexCreditLoading.value = true
  codexCreditError.value = ''
  try {
    await refreshCodexResetCreditUsage()
  } catch {
    if (scope.isCurrent()) codexCreditError.value = t('admin.accounts.codexCreditBalance.failed')
  } finally {
    if (scope.isCurrent()) codexCreditLoading.value = false
  }
}

const refreshCodexInviteUsage = async () => {
  if (props.account.platform !== 'openai' || props.account.type !== 'oauth') return
  const scope = captureAccountScope()
  const generation = ++codexInviteQueryGeneration
  const result = await adminAPI.accounts.queryOpenAIQuota(scope.accountID)
  if (!scope.isCurrent() || generation !== codexInviteQueryGeneration) return
  mergeUsageInfo({
    codex_invites: result.invites ?? null
  })
}

const passiveUsageRefreshKey = computed(() => buildPassiveAccountUsageRefreshKey(props.account))

const shouldAutoLoadUsageOnMount = computed(() => {
  return shouldFetchUsage.value
})

const shouldLazyLoadOnMobile = computed(() => {
  return shouldFetchUsage.value && !isDesktopViewport.value
})

// Antigravity quota types (用于 API 返回的数据)
interface AntigravityUsageResult {
  utilization: number
  resetTime: string | null
}

// ===== Antigravity quota from API (usageInfo.antigravity_quota) =====

// 检查是否有从 API 获取的配额数据
const hasAntigravityQuotaFromAPI = computed(() => {
  return usageInfo.value?.antigravity_quota && Object.keys(usageInfo.value.antigravity_quota).length > 0
})

// 从 API 配额数据中获取使用率（多模型取最高使用率）
const getAntigravityUsageFromAPI = (
  modelNames: string[]
): AntigravityUsageResult | null => {
  const quota = usageInfo.value?.antigravity_quota
  if (!quota) return null

  let maxUtilization = 0
  let earliestReset: string | null = null

  for (const model of modelNames) {
    const modelQuota = quota[model]
    if (!modelQuota) continue

    if (modelQuota.utilization > maxUtilization) {
      maxUtilization = modelQuota.utilization
    }
    if (modelQuota.reset_time) {
      if (!earliestReset || modelQuota.reset_time < earliestReset) {
        earliestReset = modelQuota.reset_time
      }
    }
  }

  // 如果没有找到任何匹配的模型
  if (maxUtilization === 0 && earliestReset === null) {
    const hasAnyData = modelNames.some((m) => quota[m])
    if (!hasAnyData) return null
  }

  return {
    utilization: maxUtilization,
    resetTime: earliestReset
  }
}

// Gemini 3 Pro from API
const antigravity3ProUsageFromAPI = computed(() =>
  getAntigravityUsageFromAPI(['gemini-3-pro-low', 'gemini-3-pro-high', 'gemini-3-pro-preview'])
)

// Gemini 3 Flash from API
const antigravity3FlashUsageFromAPI = computed(() => getAntigravityUsageFromAPI(['gemini-3-flash']))

// Gemini Image from API
const antigravity3ImageUsageFromAPI = computed(() =>
  getAntigravityUsageFromAPI(['gemini-2.5-flash-image', 'gemini-3.1-flash-image', 'gemini-3-pro-image'])
)

// Claude from API (all Claude model variants)
const antigravityClaudeUsageFromAPI = computed(() =>
  getAntigravityUsageFromAPI([
    'claude-sonnet-4-5', 'claude-opus-4-5-thinking',
    'claude-sonnet-4-6', 'claude-opus-4-6', 'claude-opus-4-6-thinking',
    'claude-opus-4-7', 'claude-opus-4-8', 'claude-opus-5',
  ])
)

const aiCreditsDisplay = computed(() => {
  const credits = usageInfo.value?.ai_credits
  if (!credits || credits.length === 0) return null
  const total = credits.reduce((sum, credit) => sum + (credit.amount ?? 0), 0)
  if (total <= 0) return null
  return total.toFixed(0)
})

// Antigravity 账户类型（从 load_code_assist 响应中提取）
const antigravityTier = computed(() => {
  const extra = props.account.extra as Record<string, unknown> | undefined
  if (!extra) return null

  const loadCodeAssist = extra.load_code_assist as Record<string, unknown> | undefined
  if (!loadCodeAssist) return null

  // 优先取 paidTier，否则取 currentTier
  const paidTier = loadCodeAssist.paidTier as Record<string, unknown> | undefined
  if (paidTier && typeof paidTier.id === 'string') {
    return paidTier.id
  }

  const currentTier = loadCodeAssist.currentTier as Record<string, unknown> | undefined
  if (currentTier && typeof currentTier.id === 'string') {
    return currentTier.id
  }

  return null
})

// Gemini 账户类型（从 credentials 中提取）
const geminiTier = computed(() => {
  if (props.account.platform !== 'gemini') return null
  const creds = props.account.credentials as GeminiCredentials | undefined
  return creds?.tier_id || null
})

const geminiOAuthType = computed(() => {
  if (props.account.platform !== 'gemini') return null
  const creds = props.account.credentials as GeminiCredentials | undefined
  return (creds?.oauth_type || '').trim() || null
})

// Gemini 是否为 Code Assist OAuth
const isGeminiCodeAssist = computed(() => {
  if (props.account.platform !== 'gemini') return false
  const creds = props.account.credentials as GeminiCredentials | undefined
  return creds?.oauth_type === 'code_assist' || (!creds?.oauth_type && !!creds?.project_id)
})

const geminiChannelShort = computed((): 'ai studio' | 'gcp' | 'google one' | 'client' | null => {
  if (props.account.platform !== 'gemini') return null

  // API Key accounts are AI Studio.
  if (props.account.type === 'apikey') return 'ai studio'

  if (geminiOAuthType.value === 'google_one') return 'google one'
  if (isGeminiCodeAssist.value) return 'gcp'
  if (geminiOAuthType.value === 'ai_studio') return 'client'

  // Fallback (unknown legacy data): treat as AI Studio.
  return 'ai studio'
})

const geminiUserLevel = computed((): string | null => {
  if (props.account.platform !== 'gemini') return null

  const tier = (geminiTier.value || '').toString().trim()
  const tierLower = tier.toLowerCase()
  const tierUpper = tier.toUpperCase()

  // Google One: free / pro / ultra
  if (geminiOAuthType.value === 'google_one') {
    if (tierLower === 'google_one_free') return 'free'
    if (tierLower === 'google_ai_pro') return 'pro'
    if (tierLower === 'google_ai_ultra') return 'ultra'

    // Backward compatibility (legacy tier markers)
    if (tierUpper === 'AI_PREMIUM' || tierUpper === 'GOOGLE_ONE_STANDARD') return 'pro'
    if (tierUpper === 'GOOGLE_ONE_UNLIMITED') return 'ultra'
    if (tierUpper === 'FREE' || tierUpper === 'GOOGLE_ONE_BASIC' || tierUpper === 'GOOGLE_ONE_UNKNOWN' || tierUpper === '') return 'free'

    return null
  }

  // GCP Code Assist: standard / enterprise
  if (isGeminiCodeAssist.value) {
    if (tierLower === 'gcp_enterprise') return 'enterprise'
    if (tierLower === 'gcp_standard') return 'standard'

    // Backward compatibility
    if (tierUpper.includes('ULTRA') || tierUpper.includes('ENTERPRISE')) return 'enterprise'
    return 'standard'
  }

  // AI Studio (API Key) and Client OAuth: free / paid
  if (props.account.type === 'apikey' || geminiOAuthType.value === 'ai_studio') {
    if (tierLower === 'aistudio_paid') return 'paid'
    if (tierLower === 'aistudio_free') return 'free'

    // Backward compatibility
    if (tierUpper.includes('PAID') || tierUpper.includes('PAYG') || tierUpper.includes('PAY')) return 'paid'
    if (tierUpper.includes('FREE')) return 'free'
    if (props.account.type === 'apikey') return 'free'
    return null
  }

  return null
})

// Gemini 认证类型（按要求：授权方式简称 + 用户等级）
const geminiAuthTypeLabel = computed(() => {
  if (props.account.platform !== 'gemini') return null
  if (!geminiChannelShort.value) return null
  return geminiUserLevel.value ? `${geminiChannelShort.value} ${geminiUserLevel.value}` : geminiChannelShort.value
})

// Gemini 账户类型徽章样式（统一样式）
const geminiTierClass = computed(() => {
  // Use channel+level to choose a stable color without depending on raw tier_id variants.
  const channel = geminiChannelShort.value
  const level = geminiUserLevel.value

  if (channel === 'client' || channel === 'ai studio') {
    return 'bg-blue-100 text-blue-600 dark:bg-blue-900/40 dark:text-blue-300'
  }

  if (channel === 'google one') {
    if (level === 'ultra') return 'bg-purple-100 text-purple-600 dark:bg-purple-900/40 dark:text-purple-300'
    if (level === 'pro') return 'bg-blue-100 text-blue-600 dark:bg-blue-900/40 dark:text-blue-300'
    return 'bg-gray-100 text-gray-600 dark:bg-gray-700 dark:text-gray-300'
  }

  if (channel === 'gcp') {
    if (level === 'enterprise') return 'bg-purple-100 text-purple-600 dark:bg-purple-900/40 dark:text-purple-300'
    return 'bg-blue-100 text-blue-600 dark:bg-blue-900/40 dark:text-blue-300'
  }

  return ''
})

// Gemini 配额政策信息
const geminiQuotaPolicyChannel = computed(() => {
  if (geminiOAuthType.value === 'google_one') {
    return t('admin.accounts.gemini.quotaPolicy.rows.googleOne.channel')
  }
  if (isGeminiCodeAssist.value) {
    return t('admin.accounts.gemini.quotaPolicy.rows.gcp.channel')
  }
  return t('admin.accounts.gemini.quotaPolicy.rows.aiStudio.channel')
})

const geminiQuotaPolicyLimits = computed(() => {
  const tierLower = (geminiTier.value || '').toString().trim().toLowerCase()

  if (geminiOAuthType.value === 'google_one') {
    if (tierLower === 'google_ai_ultra' || geminiUserLevel.value === 'ultra') {
      return t('admin.accounts.gemini.quotaPolicy.rows.googleOne.limitsUltra')
    }
    if (tierLower === 'google_ai_pro' || geminiUserLevel.value === 'pro') {
      return t('admin.accounts.gemini.quotaPolicy.rows.googleOne.limitsPro')
    }
    return t('admin.accounts.gemini.quotaPolicy.rows.googleOne.limitsFree')
  }

  if (isGeminiCodeAssist.value) {
    if (tierLower === 'gcp_enterprise' || geminiUserLevel.value === 'enterprise') {
      return t('admin.accounts.gemini.quotaPolicy.rows.gcp.limitsEnterprise')
    }
    return t('admin.accounts.gemini.quotaPolicy.rows.gcp.limitsStandard')
  }

  // AI Studio (API Key / custom OAuth)
  if (tierLower === 'aistudio_paid' || geminiUserLevel.value === 'paid') {
    return t('admin.accounts.gemini.quotaPolicy.rows.aiStudio.limitsPaid')
  }
  return t('admin.accounts.gemini.quotaPolicy.rows.aiStudio.limitsFree')
})

const geminiQuotaPolicyDocsUrl = computed(() => {
  if (geminiOAuthType.value === 'google_one' || isGeminiCodeAssist.value) {
    return 'https://developers.google.com/gemini-code-assist/resources/quotas'
  }
  return 'https://ai.google.dev/pricing'
})

const geminiUsesSharedDaily = computed(() => {
  if (props.account.platform !== 'gemini') return false
  // Per requirement: Google One & GCP are shared RPD pools (no per-model breakdown).
  return (
    !!usageInfo.value?.gemini_shared_daily ||
    !!usageInfo.value?.gemini_shared_minute ||
    geminiOAuthType.value === 'google_one' ||
    isGeminiCodeAssist.value
  )
})

const geminiUsageBars = computed(() => {
  if (props.account.platform !== 'gemini') return []
  if (!usageInfo.value) return []

  const bars: Array<{
    key: string
    label: string
    utilization: number
    resetsAt: string | null
    windowStats?: WindowStats | null
    color: 'indigo' | 'emerald'
  }> = []

  if (geminiUsesSharedDaily.value) {
    const sharedDaily = usageInfo.value.gemini_shared_daily
    if (sharedDaily) {
      bars.push({
        key: 'shared_daily',
        label: '1d',
        utilization: sharedDaily.utilization,
        resetsAt: sharedDaily.resets_at,
        windowStats: sharedDaily.window_stats,
        color: 'indigo'
      })
    }
    return bars
  }

  const pro = usageInfo.value.gemini_pro_daily
  if (pro) {
    bars.push({
      key: 'pro_daily',
      label: 'pro',
      utilization: pro.utilization,
      resetsAt: pro.resets_at,
      windowStats: pro.window_stats,
      color: 'indigo'
      })
  }

  const flash = usageInfo.value.gemini_flash_daily
  if (flash) {
    bars.push({
      key: 'flash_daily',
      label: 'flash',
      utilization: flash.utilization,
      resetsAt: flash.resets_at,
      windowStats: flash.window_stats,
      color: 'emerald'
    })
  }

  return bars
})

// 账户类型显示标签
const antigravityTierLabel = computed(() => {
  switch (antigravityTier.value) {
    case 'free-tier':
      return t('admin.accounts.tier.free')
    case 'g1-pro-tier':
      return t('admin.accounts.tier.pro')
    case 'g1-ultra-tier':
      return t('admin.accounts.tier.ultra')
    default:
      return null
  }
})

// 账户类型徽章样式
const antigravityTierClass = computed(() => {
  switch (antigravityTier.value) {
    case 'free-tier':
      return 'bg-gray-100 text-gray-600 dark:bg-gray-700 dark:text-gray-300'
    case 'g1-pro-tier':
      return 'bg-blue-100 text-blue-600 dark:bg-blue-900/40 dark:text-blue-300'
    case 'g1-ultra-tier':
      return 'bg-purple-100 text-purple-600 dark:bg-purple-900/40 dark:text-purple-300'
    default:
      return ''
  }
})

// 检测账户是否有不合格状态（ineligibleTiers）
const hasIneligibleTiers = computed(() => {
  const extra = props.account.extra as Record<string, unknown> | undefined
  if (!extra) return false

  const loadCodeAssist = extra.load_code_assist as Record<string, unknown> | undefined
  if (!loadCodeAssist) return false

  const ineligibleTiers = loadCodeAssist.ineligibleTiers as unknown[] | undefined
  return Array.isArray(ineligibleTiers) && ineligibleTiers.length > 0
})

// Antigravity 403 forbidden 状态
const isForbidden = computed(() => !!usageInfo.value?.is_forbidden)
const forbiddenType = computed(() => usageInfo.value?.forbidden_type || 'forbidden')
const validationURL = computed(() => usageInfo.value?.validation_url || '')

// 需要重新授权（401）
const needsReauth = computed(() => !!usageInfo.value?.needs_reauth)

// 降级错误标签（rate_limited / network_error）
const usageErrorLabel = computed(() => {
  const code = usageInfo.value?.error_code
  if (code === 'access_token_expired' || code === 'unauthenticated') return t('admin.accounts.antigravityAwaitingRefresh')
  if (code === 'rate_limited') return t('admin.accounts.rateLimited')
  return t('admin.accounts.usageError')
})

const forbiddenLabel = computed(() => {
  switch (forbiddenType.value) {
    case 'validation':
      return t('admin.accounts.forbiddenValidation')
    case 'violation':
      return t('admin.accounts.forbiddenViolation')
    default:
      return t('admin.accounts.forbidden')
  }
})

const forbiddenBadgeClass = computed(() => {
  if (forbiddenType.value === 'validation') {
    return 'bg-yellow-100 text-yellow-700 dark:bg-yellow-900/40 dark:text-yellow-300'
  }
  return 'bg-red-100 text-red-700 dark:bg-red-900/40 dark:text-red-300'
})

const copyTextToClipboard = async (text: string): Promise<boolean> => {
  if (!text) return false
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // Fall through to the textarea fallback.
  }
  try {
    const textarea = document.createElement('textarea')
    textarea.value = text
    textarea.setAttribute('readonly', '')
    textarea.style.position = 'fixed'
    textarea.style.left = '-9999px'
    document.body.appendChild(textarea)
    textarea.select()
    const copied = document.execCommand('copy')
    document.body.removeChild(textarea)
    return copied
  } catch {
    return false
  }
}

const linkCopied = ref(false)
const copyValidationURL = async () => {
  if (!validationURL.value) return
  if (await copyTextToClipboard(validationURL.value)) {
    linkCopied.value = true
    setTimeout(() => { linkCopied.value = false }, 2000)
  }
}

const isAnthropicOAuthOrSetupToken = computed(() => {
  return props.account.platform === 'anthropic' && (props.account.type === 'oauth' || props.account.type === 'setup-token')
})

const loadUsage = async (options?: { source?: 'passive' | 'active'; bypassCache?: boolean }) => {
  if (!shouldFetchUsage.value || activeQueryLoading.value) return
  const generation = ++usageGeneration
  const revision = usageRevision
  const account = props.account
  const accountID = account.id
  const identity = usageIdentity()

  // Check cache
  if (!options?.bypassCache) {
    const cached = _usageCache.get(accountID)
    if (cached && Date.now() - cached.ts < USAGE_CACHE_TTL) {
      usageInfo.value = cached.data
      loading.value = false
      return
    }
  }

  loading.value = true
  error.value = null

  try {
    const fetchFn = () => adminAPI.accounts.getUsage(accountID, options?.source)
    const result = await enqueueUsageRequest(account, fetchFn)
    if (ownsUsageResult(generation, identity) && revision === usageRevision) {
      usageInfo.value = result
      _usageCache.set(accountID, { data: result, ts: Date.now() })
    }
  } catch (e: any) {
    if (ownsUsageResult(generation, identity) && revision === usageRevision) {
      error.value = t('common.error')
      console.error('Failed to load usage:', e)
    }
  } finally {
    if (ownsUsageResult(generation, identity)) loading.value = false
  }
}

const flushPendingAutoLoad = () => {
  if (!pendingAutoLoad.value) return
  const source = pendingAutoLoadSource.value
  pendingAutoLoad.value = false
  pendingAutoLoadSource.value = undefined
  loadUsage({ source }).catch((e) => {
    console.error('Failed to load deferred usage:', e)
  })
}

const requestAutoLoad = (source?: 'passive' | 'active') => {
  if (!shouldFetchUsage.value) return
  if (shouldLazyLoadOnMobile.value && !hasEnteredViewport.value) {
    pendingAutoLoad.value = true
    pendingAutoLoadSource.value = source
    return
  }
  loadUsage({ source }).catch((e) => {
    console.error('Failed to auto load usage:', e)
  })
}

const detachVisibilityObserver = () => {
  visibilityObserver?.disconnect()
  visibilityObserver = null
}

const attachVisibilityObserver = () => {
  detachVisibilityObserver()
  if (!shouldLazyLoadOnMobile.value || hasEnteredViewport.value) return
  if (typeof window === 'undefined' || typeof IntersectionObserver === 'undefined') {
    hasEnteredViewport.value = true
    flushPendingAutoLoad()
    return
  }
  if (!rootRef.value) return

  visibilityObserver = new IntersectionObserver((entries) => {
    if (!entries.some((entry) => entry.isIntersecting)) return
    hasEnteredViewport.value = true
    detachVisibilityObserver()
    flushPendingAutoLoad()
  }, {
    root: null,
    rootMargin: '200px 0px',
    threshold: 0.01
  })
  visibilityObserver.observe(rootRef.value)
}

const loadActiveUsage = async () => {
  if (activeQueryLoading.value) return
  const generation = ++usageGeneration
  const revision = usageRevision
  const accountID = props.account.id
  const identity = usageIdentity()
  activeQueryLoading.value = true
  loading.value = false
  error.value = null
  try {
    const result = await adminAPI.accounts.getUsage(accountID, 'active', true)
    if (!ownsUsageResult(generation, identity) || revision !== usageRevision) return
    usageInfo.value = result
    _usageCache.set(accountID, { data: result, ts: Date.now() })
    await refreshCodexResetCreditUsage()
  } catch (e: unknown) {
    if (ownsUsageResult(generation, identity) && revision === usageRevision) {
      error.value = t('common.error')
      console.error('Failed to load active usage:', e)
    }
  } finally {
    if (ownsUsageResult(generation, identity)) activeQueryLoading.value = false
  }
}

const consumeCodexResetCredit = async () => {
  if (codexResetCreditLoading.value || !canConsumeCodexResetCredit.value) return
  const scope = captureAccountScope()
  if (!codexResetConfirming.value) {
    codexResetConfirming.value = true
    window.setTimeout(() => {
      if (scope.isCurrent()) codexResetConfirming.value = false
    }, 3000)
    return
  }

  codexResetCreditLoading.value = true
  try {
    const result = await adminAPI.accounts.resetOpenAIQuota(scope.accountID)
    if (!scope.isCurrent()) return
    usageRevision++
    usageInfo.value = result
    _usageCache.set(scope.accountID, { data: result, ts: Date.now() })
    await refreshCodexResetCreditUsage()
    if (scope.isCurrent()) codexResetConfirming.value = false
  } catch (e: any) {
    console.error('Failed to consume Codex reset credit:', e)
  } finally {
    if (scope.isCurrent()) codexResetCreditLoading.value = false
  }
}

const openCodexInviteDialog = async () => {
  codexInviteDialogOpen.value = true
  codexInviteSent.value = false
  codexInviteError.value = ''
  try {
    await refreshCodexInviteUsage()
  } catch (e: any) {
    console.error('Failed to refresh Codex invite state:', e)
  }
}

const closeCodexInviteDialog = () => {
  codexInviteDialogOpen.value = false
  codexInviteEmail.value = ''
  codexInviteSending.value = false
  codexInviteSent.value = false
  codexInviteError.value = ''
  codexInviteSuccessMessage.value = '邀请已发送'
}

const sendCodexInvite = async () => {
  if (codexInviteSending.value) return
  const email = codexInviteEmail.value.trim()
  if (!email) return
  const scope = captureAccountScope()
  codexInviteSending.value = true
  codexInviteSent.value = false
  codexInviteError.value = ''
  try {
    const result = await adminAPI.accounts.sendOpenAICodexInvite(scope.accountID, email)
    if (!scope.isCurrent()) return
    codexInviteSent.value = result.sent === true
    codexInviteSuccessMessage.value = result.message || '邀请已发送'
    codexInviteEmail.value = ''
  } catch (e: any) {
    console.error('Failed to send Codex invite:', e)
    if (scope.isCurrent()) codexInviteError.value = normalizeCodexInviteError(e)
  } finally {
    if (scope.isCurrent()) codexInviteSending.value = false
  }
}

const normalizeCodexInviteError = (e: any): string => {
  const raw =
    e?.response?.data?.message ||
    e?.response?.data?.detail?.message ||
    e?.response?.data?.detail ||
    e?.response?.data?.error ||
    e?.message ||
    ''
  let message = typeof raw === 'string' ? raw : JSON.stringify(raw)
  try {
    const parsed = JSON.parse(message)
    message = parsed?.detail?.message || parsed?.detail || parsed?.message || parsed?.error || message
  } catch {
    // keep upstream text
  }
  const lower = String(message).toLowerCase()
  if (lower.includes('referral invites are not available for this workspace')) {
    return '当前账号或工作区暂不支持 Codex 邀请'
  }
  if (lower.includes('only have 0 remaining') || lower.includes('"remaining_referrals":0')) {
    return 'Codex 邀请名额已用完'
  }
  if (lower.includes('already') && lower.includes('invite')) {
    return '该邮箱可能已经被邀请过'
  }
  if (lower.includes('invalid') && lower.includes('email')) {
    return '邮箱格式无效或该邮箱无法邀请'
  }
  return String(message || '发送失败')
}

const updateCodexAutoResetMode = async (mode: CodexAutoResetMode) => {
  if (codexAutoResetModeLoading.value) return
  const scope = captureAccountScope()
  const nextMode: CodexAutoResetMode = canConsumeCodexResetCredit.value ? mode : 'off'
  codexAutoResetModeLoading.value = true
  try {
    const result = await adminAPI.accounts.updateCodexAutoResetMode(scope.accountID, nextMode)
    if (!scope.isCurrent()) return
    usageRevision++
    usageInfo.value = result
    _usageCache.set(scope.accountID, { data: result, ts: Date.now() })
  } catch (e: any) {
    console.error('Failed to update Codex auto reset mode:', e)
  } finally {
    if (scope.isCurrent()) codexAutoResetModeLoading.value = false
  }
}

// ===== API Key quota progress bars =====

interface QuotaBarInfo {
  utilization: number
  resetsAt: string | null
}

const makeGrokQuotaBar = (
  quota?: { limit?: number | null; remaining?: number | null; reset_at?: string | null } | null
): QuotaBarInfo | null => {
  if (!quota) return null
  const limit = typeof quota.limit === 'number' && Number.isFinite(quota.limit) ? quota.limit : 0
  const remaining = typeof quota.remaining === 'number' && Number.isFinite(quota.remaining) ? quota.remaining : null
  if (limit <= 0 || remaining === null) return null
  const normalizedRemaining = Math.min(limit, Math.max(0, remaining))
  return {
    utilization: (normalizedRemaining / limit) * 100,
    resetsAt: quota.reset_at || null
  }
}

const grokRequestQuotaBar = computed(() => makeGrokQuotaBar(usageInfo.value?.grok_request_quota))
const grokTokenQuotaBar = computed(() => makeGrokQuotaBar(usageInfo.value?.grok_token_quota))
const grokBilling = computed(() => usageInfo.value?.grok_billing || null)
const grokWeeklyBillingBar = computed((): QuotaBarInfo | null => {
  const billing = grokBilling.value
  if (billing?.period_type?.toLowerCase() !== 'weekly' || billing.usage_percent == null) return null
  return {
    utilization: Math.min(100, Math.max(0, billing.usage_percent)),
    resetsAt: billing.period_end || null
  }
})
const grokIsFree = computed(() => {
  const billing = grokBilling.value
  const billingPlan = (billing?.plan || '').trim().toLowerCase()
  const hasPaidPlan = Boolean(billingPlan) &&
    !billingPlan.includes('free') &&
    !billingPlan.includes('basic')
  const hasPaidBilling = billing && (
    billing.usage_percent != null ||
    billing.used_percent != null ||
    (billing.monthly_limit_cents != null && billing.monthly_limit_cents > 0) ||
    hasPaidPlan
  )
  if (hasPaidBilling) return false

  const tier = (usageInfo.value?.subscription_tier || '').trim().toLowerCase()
  if (tier) return tier.includes('free') || tier.includes('basic')
  if (!billing || billing.partial || (billing.failed_windows?.length || 0) > 0) return false

  return Boolean(
    billing.monthly_updated_at ||
    (billing.status_code != null && billing.status_code >= 200 && billing.status_code < 300)
  )
})
const grokFreeTokenBar = computed(() => {
  const stats = usageInfo.value?.grok_local_usage_24h
  if (!grokIsFree.value || !stats) return null
  const limit = usageInfo.value?.grok_free_token_limit
  if (typeof limit !== 'number' || limit <= 0) return null
  return {
    utilization: Math.min(100, Math.max(0, (stats.tokens / limit) * 100)),
    limit,
    resetsAt: null
  }
})

const grokEntitlementLabel = computed(() => {
  if (props.account.platform !== 'grok') return ''
  const status = (usageInfo.value?.grok_entitlement_status || '').trim()
  if (status) return status
  const plan = (grokBilling.value?.plan || '').trim()
  if (plan) return plan
  const extra = props.account.extra as Record<string, unknown> | undefined
  const entitlement = typeof extra?.entitlement_status === 'string' ? extra.entitlement_status : ''
  const tier = typeof extra?.subscription_tier === 'string' ? extra.subscription_tier : ''
  return entitlement || tier || 'Grok'
})

const grokEntitlementClass = computed(() => {
  const status = grokEntitlementLabel.value.toLowerCase()
  if (status.includes('denied') || status.includes('inactive') || status.includes('forbidden')) {
    return 'bg-red-100 text-red-700 dark:bg-red-900/40 dark:text-red-300'
  }
  if (status.includes('active') || status.includes('pro') || status.includes('premium')) {
    return 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300'
  }
  return 'bg-slate-100 text-slate-700 dark:bg-slate-900/40 dark:text-slate-300'
})

const grokLocalUsage = computed(() => {
  if (grokIsFree.value) return usageInfo.value?.grok_local_usage_24h || null
  return props.todayStats ||
    usageInfo.value?.grok_local_usage ||
    usageInfo.value?.grok_local_usage_7d ||
    usageInfo.value?.grok_local_usage_monthly ||
    null
})

const formatGrokLocalRequests = computed(() => {
  const stats = grokLocalUsage.value
  return stats ? formatCompactNumber(stats.requests, { allowBillions: false }) : '0'
})

const formatGrokLocalTokens = computed(() => {
  const stats = grokLocalUsage.value
  return stats ? formatCompactNumber(stats.tokens) : '0'
})

const formatGrokLocalCost = computed(() => {
  const stats = grokLocalUsage.value
  return stats ? stats.cost.toFixed(2) : '0.00'
})

const grokLastSeenTitle = computed(() => {
  return usageInfo.value?.grok_last_quota_probe_at || usageInfo.value?.grok_last_headers_seen_at || ''
})

const grokLastSeenLabel = computed(() => {
  if (!grokLastSeenTitle.value) return ''
  return usageInfo.value?.grok_last_quota_probe_at
    ? t('admin.accounts.usageWindow.activeQueried')
    : t('admin.accounts.usageWindow.passiveSampled')
})

const loadGrokQuotaProbe = async () => {
  if (props.account.platform !== 'grok' || props.account.type !== 'oauth' || activeQueryLoading.value) return
  const generation = ++usageGeneration
  const account = props.account
  const accountID = account.id
  const identity = usageIdentity()
  activeQueryLoading.value = true
  loading.value = false
  error.value = null
  try {
    await adminAPI.grok.queryQuota(accountID)
    if (!ownsUsageResult(generation, identity)) return
    _usageCache.delete(accountID)
    const result = await enqueueUsageRequest(account, () => adminAPI.accounts.getUsage(accountID, undefined))
    if (!ownsUsageResult(generation, identity)) return
    usageInfo.value = result
    _usageCache.set(accountID, { data: result, ts: Date.now() })
  } catch (e: any) {
    if (ownsUsageResult(generation, identity)) {
      error.value = t('common.error')
      console.error('Failed to probe Grok quota:', e)
    }
  } finally {
    if (ownsUsageResult(generation, identity)) activeQueryLoading.value = false
  }
}

const makeQuotaBar = (
  used: number,
  limit: number,
  startKey?: string
): QuotaBarInfo => {
  const utilization = limit > 0 ? (used / limit) * 100 : 0
  let resetsAt: string | null = null
  if (startKey) {
    const extra = props.account.extra as Record<string, unknown> | undefined
    const isDaily = startKey.includes('daily')
    const mode = isDaily
      ? (extra?.quota_daily_reset_mode as string) || 'rolling'
      : (extra?.quota_weekly_reset_mode as string) || 'rolling'

    if (mode === 'fixed') {
      // Use pre-computed next reset time for fixed mode
      const resetAtKey = isDaily ? 'quota_daily_reset_at' : 'quota_weekly_reset_at'
      resetsAt = (extra?.[resetAtKey] as string) || null
    } else {
      // Rolling mode: compute from start + period
      const startStr = extra?.[startKey] as string | undefined
      if (startStr) {
        const startDate = new Date(startStr)
        const periodMs = isDaily ? 24 * 60 * 60 * 1000 : 7 * 24 * 60 * 60 * 1000
        resetsAt = new Date(startDate.getTime() + periodMs).toISOString()
      }
    }
  }
  return { utilization, resetsAt }
}

const hasApiKeyQuota = computed(() => {
  if (!supportsAccountQuota(props.account)) return false
  return (
    (props.account.quota_daily_limit ?? 0) > 0 ||
    (props.account.quota_weekly_limit ?? 0) > 0 ||
    (props.account.quota_limit ?? 0) > 0
  )
})

const quotaDailyBar = computed((): QuotaBarInfo | null => {
  const limit = props.account.quota_daily_limit ?? 0
  if (limit <= 0) return null
  return makeQuotaBar(props.account.quota_daily_used ?? 0, limit, 'quota_daily_start')
})

const quotaWeeklyBar = computed((): QuotaBarInfo | null => {
  const limit = props.account.quota_weekly_limit ?? 0
  if (limit <= 0) return null
  return makeQuotaBar(props.account.quota_weekly_used ?? 0, limit, 'quota_weekly_start')
})

const quotaTotalBar = computed((): QuotaBarInfo | null => {
  const limit = props.account.quota_limit ?? 0
  if (limit <= 0) return null
  return makeQuotaBar(props.account.quota_used ?? 0, limit)
})

// ===== Key account today stats formatters =====

const formatKeyRequests = computed(() => {
  if (!props.todayStats) return ''
  return formatCompactNumber(props.todayStats.requests, { allowBillions: false })
})

const formatKeyTokens = computed(() => {
  if (!props.todayStats) return ''
  return formatCompactNumber(props.todayStats.tokens)
})

const formatKeyCost = computed(() => {
  if (!props.todayStats) return '0.00'
  return props.todayStats.cost.toFixed(2)
})

const formatKeyUserCost = computed(() => {
  if (!props.todayStats || props.todayStats.user_cost == null) return '0.00'
  return props.todayStats.user_cost.toFixed(2)
})

onMounted(() => {
  if (typeof window !== 'undefined') {
    desktopViewportMediaQuery = window.matchMedia(desktopViewportQuery)
    isDesktopViewport.value = desktopViewportMediaQuery.matches
    desktopViewportListener = (event: MediaQueryListEvent) => {
      isDesktopViewport.value = event.matches
    }
    if (typeof desktopViewportMediaQuery.addEventListener === 'function') {
      desktopViewportMediaQuery.addEventListener('change', desktopViewportListener)
    } else {
      desktopViewportMediaQuery.addListener(desktopViewportListener)
    }
  }

  if (!shouldAutoLoadUsageOnMount.value) return
  const source = isAnthropicOAuthOrSetupToken.value ? 'passive' : undefined
  requestAutoLoad(source)
})

watch(usageIdentity, () => {
  usageGeneration++
  accountGeneration++
  loading.value = false
  activeQueryLoading.value = false
  usageInfo.value = null
  error.value = null
  codexResetCreditLoading.value = false
  codexCreditBalance.value = null
  codexCreditLoading.value = false
  codexCreditError.value = ''
  codexResetConfirming.value = false
  codexAutoResetModeLoading.value = false
  showCodexResetCreditDetails.value = false
  closeCodexInviteDialog()
  pendingAutoLoad.value = false
  pendingAutoLoadSource.value = undefined
  _usageCache.delete(props.account.id)
  if (shouldAutoLoadUsageOnMount.value) requestAutoLoad(isAnthropicOAuthOrSetupToken.value ? 'passive' : undefined)
}, { flush: 'sync' })

watch([passiveUsageRefreshKey, usageIdentity], ([nextKey, identity], [prevKey, previousIdentity]) => {
  if (!prevKey || nextKey === prevKey || identity !== previousIdentity) return
  if (!nextKey || !shouldFetchUsage.value) return

  _usageCache.delete(props.account.id)
  const source = isAnthropicOAuthOrSetupToken.value ? 'passive' : undefined
  requestAutoLoad(source)
})

watch(
  () => props.manualRefreshToken,
  (nextToken, prevToken) => {
    if (nextToken === prevToken) return
    if (!shouldFetchUsage.value) return

    const source = isAnthropicOAuthOrSetupToken.value ? 'passive' : undefined
    _usageCache.delete(props.account.id)
    loadUsage({ source, bypassCache: true }).catch((e) => {
      console.error('Failed to refresh usage after manual refresh:', e)
    })
  }
)

watch(
  [rootRef, shouldLazyLoadOnMobile],
  () => {
    if (shouldLazyLoadOnMobile.value) {
      attachVisibilityObserver()
      return
    }
    detachVisibilityObserver()
  },
  { immediate: true, flush: 'post' }
)

watch(isDesktopViewport, (isDesktop) => {
  if (isDesktop) {
    detachVisibilityObserver()
    hasEnteredViewport.value = true
    flushPendingAutoLoad()
    return
  }
  hasEnteredViewport.value = false
  attachVisibilityObserver()
})

watch(codexResetCreditExpirations, () => {
  if (hiddenCodexResetCreditExpiryCount.value <= 0) {
    showCodexResetCreditDetails.value = false
  }
})

onUnmounted(() => {
  detachVisibilityObserver()
  if (desktopViewportMediaQuery && desktopViewportListener) {
    if (typeof desktopViewportMediaQuery.removeEventListener === 'function') {
      desktopViewportMediaQuery.removeEventListener('change', desktopViewportListener)
    } else {
      desktopViewportMediaQuery.removeListener(desktopViewportListener)
    }
  }
  desktopViewportListener = null
  desktopViewportMediaQuery = null
})
</script>
