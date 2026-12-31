<template>
  <AppLayout>
    <TablePageLayout>
      <template #filters>
        <div class="flex flex-wrap-reverse items-start justify-between gap-3">
          <AccountTableFilters
            v-model:searchQuery="params.search"
            :filters="params"
            :groups="groups"
            @update:filters="(newFilters) => Object.assign(params, newFilters)"
            @change="debouncedReload"
            @update:searchQuery="debouncedReload"
          />
          <AccountTableActions
            :loading="loading"
            @refresh="handleManualRefresh"
            @create="openCreateAccount"
          >
            <template #after>
              <!-- Auto Refresh Dropdown -->
              <div class="relative" ref="autoRefreshDropdownRef">
                <button
                  @click="
                    showAutoRefreshDropdown = !showAutoRefreshDropdown;
                    showAccountToolsDropdown = false
                  "
                  class="btn btn-secondary px-2 md:px-3"
                  :title="t('admin.accounts.autoRefresh')"
                >
                  <Icon name="refresh" size="sm" :class="[autoRefreshEnabled ? 'animate-spin' : '']" />
                  <span class="hidden md:inline">
                    {{
                      autoRefreshEnabled
                        ? t('admin.accounts.autoRefreshCountdown', { seconds: autoRefreshCountdown })
                        : t('admin.accounts.autoRefresh')
                    }}
                  </span>
                </button>
                <div
                  v-if="showAutoRefreshDropdown"
                  class="absolute right-0 z-50 mt-2 w-56 origin-top-right rounded-lg border border-gray-200 bg-white shadow-lg dark:border-dark-700 dark:bg-dark-800"
                >
                  <div class="p-2">
                    <button
                      @click="setAutoRefreshEnabled(!autoRefreshEnabled)"
                      class="flex w-full items-center justify-between rounded-md px-3 py-2 text-sm text-gray-700 hover:bg-gray-100 dark:text-gray-200 dark:hover:bg-dark-700"
                    >
                      <span>{{ t('admin.accounts.enableAutoRefresh') }}</span>
                      <Icon v-if="autoRefreshEnabled" name="check" size="sm" class="text-primary-500" />
                    </button>
                    <div class="my-1 border-t border-gray-100 dark:border-dark-700"></div>
                    <button
                      v-for="sec in autoRefreshIntervals"
                      :key="sec"
                      @click="setAutoRefreshInterval(sec)"
                      class="flex w-full items-center justify-between rounded-md px-3 py-2 text-sm text-gray-700 hover:bg-gray-100 dark:text-gray-200 dark:hover:bg-dark-700"
                    >
                      <span>{{ autoRefreshIntervalLabel(sec) }}</span>
                      <Icon v-if="autoRefreshIntervalSeconds === sec" name="check" size="sm" class="text-primary-500" />
                    </button>
                  </div>
                </div>
              </div>

              <!-- More Tools Dropdown -->
              <div class="relative" ref="accountToolsDropdownRef">
                <button
                  @click="toggleAccountToolsDropdown"
                  class="btn btn-secondary px-2 md:px-3"
                  :title="t('admin.accounts.moreActions')"
                >
                  <Icon name="more" size="sm" class="md:mr-1.5" />
                  <span class="hidden md:inline">{{ t('admin.accounts.moreActions') }}</span>
                  <Icon name="chevronDown" size="xs" class="ml-1 hidden md:inline" />
                </button>
                <div
                  v-if="showAccountToolsDropdown"
                  class="absolute right-0 z-50 mt-2 w-[min(20rem,calc(100vw-2rem))] origin-top-right overflow-hidden rounded-lg border border-gray-200 bg-white shadow-xl dark:border-dark-700 dark:bg-dark-800"
                >
                  <div class="max-h-[70vh] overflow-y-auto p-2">
                    <div class="px-2 py-2">
                      <div class="text-xs font-semibold uppercase tracking-wide text-gray-400 dark:text-gray-500">
                        {{ t('admin.accounts.dataActions') }}
                      </div>
                    </div>
                    <button class="account-tools-menu-item" @click="openSyncFromCrs">
                      <span class="account-tools-menu-icon bg-blue-50 text-blue-600 dark:bg-blue-900/30 dark:text-blue-300">
                        <Icon name="sync" size="sm" />
                      </span>
                      <span class="flex-1 text-left">{{ t('admin.accounts.syncFromCrs') }}</span>
                    </button>
                    <button class="account-tools-menu-item" @click="openImportData">
                      <span class="account-tools-menu-icon bg-emerald-50 text-emerald-600 dark:bg-emerald-900/30 dark:text-emerald-300">
                        <Icon name="upload" size="sm" />
                      </span>
                      <span class="flex-1 text-left">{{ t('admin.accounts.dataImport') }}</span>
                    </button>
                    <button class="account-tools-menu-item" @click="openExportDataDialogFromMenu">
                      <span class="account-tools-menu-icon bg-violet-50 text-violet-600 dark:bg-violet-900/30 dark:text-violet-300">
                        <Icon name="download" size="sm" />
                      </span>
                      <span class="flex-1 text-left">
                        {{ selIds.length ? t('admin.accounts.dataExportSelected') : t('admin.accounts.dataExport') }}
                      </span>
                      <span
                        v-if="selIds.length"
                        class="rounded-full bg-primary-100 px-2 py-0.5 text-xs font-medium text-primary-700 dark:bg-primary-900/40 dark:text-primary-300"
                      >
                        {{ t('admin.accounts.selectedCount', { count: selIds.length }) }}
                      </span>
                    </button>

                    <div class="my-2 border-t border-gray-100 dark:border-dark-700"></div>
                    <div class="px-2 py-2">
                      <div class="text-xs font-semibold uppercase tracking-wide text-gray-400 dark:text-gray-500">
                        {{ t('admin.accounts.toolActions') }}
                      </div>
                    </div>
                    <button class="account-tools-menu-item" @click="openErrorPassthrough">
                      <span class="account-tools-menu-icon bg-amber-50 text-amber-600 dark:bg-amber-900/30 dark:text-amber-300">
                        <Icon name="shield" size="sm" />
                      </span>
                      <span class="flex-1 text-left">{{ t('admin.errorPassthrough.title') }}</span>
                    </button>
                    <button class="account-tools-menu-item" @click="openTLSFingerprintProfiles">
                      <span class="account-tools-menu-icon bg-slate-100 text-slate-600 dark:bg-slate-700 dark:text-slate-200">
                        <Icon name="lock" size="sm" />
                      </span>
                      <span class="flex-1 text-left">{{ t('admin.tlsFingerprintProfiles.title') }}</span>
                    </button>

                    <div class="mt-2 border-t border-gray-100 px-3 py-3 dark:border-dark-700">
                      <div class="mb-2 flex items-center justify-between gap-3">
                        <span class="text-xs font-semibold text-gray-600 dark:text-gray-300">
                          {{ t('admin.accounts.upstreamBilling.autoProbeSettings') }}
                        </span>
                        <button
                          type="button"
                          data-testid="upstream-billing-global-toggle"
                          class="relative inline-flex h-5 w-9 rounded-full transition-colors"
                          :class="upstreamBillingProbeSettings.enabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'"
                          :aria-label="t('admin.accounts.upstreamBilling.autoProbeSettings')"
                          @click="upstreamBillingProbeSettings.enabled = !upstreamBillingProbeSettings.enabled"
                        >
                          <span
                            class="inline-block h-4 w-4 translate-y-0.5 rounded-full bg-white shadow transition-transform"
                            :class="upstreamBillingProbeSettings.enabled ? 'translate-x-4' : 'translate-x-0.5'"
                          />
                        </button>
                      </div>
                      <div class="flex items-end gap-2">
                        <label class="min-w-0 flex-1 text-[11px] text-gray-500 dark:text-gray-400">
                          {{ t('admin.accounts.upstreamBilling.intervalSeconds') }}
                          <input
                            v-model.number="upstreamBillingProbeSettings.interval_seconds"
                            data-testid="upstream-billing-global-interval"
                            type="number"
                            min="1"
                            max="36000"
                            class="input mt-1 h-8 w-full px-2 text-xs"
                          />
                        </label>
                        <button
                          type="button"
                          data-testid="upstream-billing-global-save"
                          class="btn btn-secondary h-8 px-2"
                          :disabled="upstreamBillingSettingsSaving"
                          :title="t('common.save')"
                          @click="saveUpstreamBillingProbeSettings"
                        >
                          <Icon name="check" size="xs" />
                        </button>
                      </div>
                    </div>

                    <div class="my-2 border-t border-gray-100 dark:border-dark-700"></div>
                    <div class="px-2 py-2">
                      <div class="flex items-center justify-between gap-3">
                        <span class="text-xs font-semibold uppercase tracking-wide text-gray-400 dark:text-gray-500">
                          {{ t('admin.accounts.viewColumns') }}
                        </span>
                        <Icon name="grid" size="sm" class="text-gray-400" />
                      </div>
                    </div>
                    <div class="grid grid-cols-1 gap-1">
                      <button
                        v-for="col in toggleableColumns"
                        :key="col.key"
                        @click="toggleColumn(col.key)"
                        class="flex w-full items-center justify-between rounded-md px-3 py-2 text-sm text-gray-700 transition-colors hover:bg-gray-100 dark:text-gray-200 dark:hover:bg-dark-700"
                      >
                        <span class="truncate">{{ col.label }}</span>
                        <Icon v-if="isColumnVisible(col.key)" name="check" size="sm" class="text-primary-500" />
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            </template>
          </AccountTableActions>
        </div>
        <div
          v-if="hasPendingListSync"
          class="mt-2 flex items-center justify-between rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-sm text-amber-800 dark:border-amber-700/40 dark:bg-amber-900/20 dark:text-amber-200"
        >
          <span>{{ t('admin.accounts.listPendingSyncHint') }}</span>
          <button
            class="btn btn-secondary px-2 py-1 text-xs"
            @click="syncPendingListChanges"
          >
            {{ t('admin.accounts.listPendingSyncAction') }}
          </button>
        </div>
      </template>
      <template #table>
        <AccountBulkActionsBar
          :selected-ids="selIds"
          :total-results="pagination.total"
          :selecting-all="selectingAllResults"
          :all-results-selected="allResultsSelected"
          @delete="handleBulkDelete"
          @reset-status="handleBulkResetStatus"
          :probing-upstream-billing="bulkProbingUpstreamBilling"
          @refresh-token="handleBulkRefreshToken"
          @probe-upstream-billing="handleBulkProbeUpstreamBilling"
          @edit-selected="openBulkEditSelected"
          @edit-filtered="openBulkEditFiltered"
          @clear="clearSelection"
          @select-page="selectPage"
          @select-all-results="handleSelectAllResults"
          @toggle-schedulable="handleBulkToggleSchedulable"
        />
        <div ref="accountTableRef" class="flex min-h-0 flex-1 flex-col overflow-hidden">
        <DataTable
          ref="dataTableRef"
          :columns="cols"
          :data="accounts"
          :loading="loading && accounts.length === 0"
          row-key="id"
          :server-side-sort="true"
          @sort="handleSort"
          default-sort-key="name"
          default-sort-order="asc"
          :sort-storage-key="ACCOUNT_SORT_STORAGE_KEY"
          :estimate-row-height="72"
          :overscan="5"
        >
          <template #header-select>
            <input
              type="checkbox"
              class="h-4 w-4 cursor-pointer rounded border-gray-300 text-primary-600 focus:ring-primary-500"
              :checked="allVisibleSelected"
              @click.stop
              @change="toggleSelectAllVisible($event)"
            />
          </template>
          <template #cell-select="{ row }">
            <input type="checkbox" :checked="isSelected(row.id)" @change="toggleSel(row.id)" class="rounded border-gray-300 text-primary-600 focus:ring-primary-500" />
          </template>
          <template #cell-id="{ value }">
            <span class="font-mono text-xs tabular-nums text-gray-600 dark:text-gray-300">{{ value }}</span>
          </template>
          <template #cell-name="{ row, value }">
            <div class="flex flex-col">
              <div class="flex min-w-0 items-center gap-1.5">
                <HelpTooltip
                  v-if="accountHomepageUrl(row)"
                  :content="accountHomepageUrl(row)"
                  width-class="w-max max-w-sm break-all"
                  class="-ml-1 self-start"
                >
                  <template #trigger>
                    <a
                      :href="accountHomepageUrl(row)"
                      target="_blank"
                      rel="noopener noreferrer"
                      class="border-b border-dotted border-gray-300 font-medium text-gray-900 dark:border-dark-600 dark:text-white"
                    >
                      {{ value }}
                    </a>
                  </template>
                </HelpTooltip>
                <span v-else class="font-medium text-gray-900 dark:text-white">{{ value }}</span>
                <button
                  v-if="row.type === 'apikey' && !row.parent_account_id && !isImagePoolModeAccount(row) && !getAdditionalProvider(row.platform)"
                  type="button"
                  class="shrink-0 rounded p-1 text-primary-600 hover:bg-primary-50 focus-visible:ring-2 focus-visible:ring-primary-500 dark:text-primary-400 dark:hover:bg-primary-900/30"
                  :title="t('admin.accounts.upstreamBilling.groupPreview.title')"
                  :aria-label="t('admin.accounts.upstreamBilling.groupPreview.title')"
                  @click.stop="handleEdit(row, true)"
                >
                  <Icon name="sync" size="xs" />
                </button>
              </div>
              <span
                v-if="row.extra?.email_address || row.extra?.email || row.credentials?.email"
                class="text-xs text-gray-500 dark:text-gray-400 truncate max-w-[200px]"
                :title="String(row.extra?.email_address || row.extra?.email || row.credentials?.email)"
              >
                {{ row.extra?.email_address || row.extra?.email || row.credentials?.email }}
              </span>
            </div>
          </template>
          <template #cell-notes="{ value }">
            <span v-if="value" :title="value" class="block max-w-xs truncate text-sm text-gray-600 dark:text-gray-300">{{ value }}</span>
            <span v-else class="text-sm text-gray-400 dark:text-dark-500">-</span>
          </template>
          <template #cell-platform_type="{ row }">
            <div class="flex min-w-0 flex-col gap-1">
              <div class="flex flex-wrap items-center gap-1">
                <PlatformTypeBadge :platform="row.platform" :type="row.type" :plan-type="row.credentials?.plan_type" :privacy-mode="row.extra?.privacy_mode" :subscription-expires-at="row.credentials?.subscription_expires_at" />
                <span
                  v-if="grokMediaEligibilityMeta(row)"
                  :class="[
                    'inline-flex items-center rounded px-1.5 py-0.5 text-[10px] font-medium',
                    grokMediaEligibilityMeta(row)?.className
                  ]"
                  :title="grokMediaEligibilityMeta(row)?.title"
                  data-testid="grok-media-eligibility-badge"
                >
                  {{ grokMediaEligibilityMeta(row)?.label }}
                </span>
                <span
                  v-if="getAntigravityTierLabel(row)"
                  :class="['inline-block rounded px-1.5 py-0.5 text-[10px] font-medium', getAntigravityTierClass(row)]"
                >
                  {{ getAntigravityTierLabel(row) }}
                </span>
              </div>
              <template v-for="native in [false, true]" :key="String(native)">
                <div
                  v-if="getOpenAICompactMeta(row, native)"
                  :class="[
                    'inline-flex items-center gap-1.5 pl-0.5 text-[11px] font-medium leading-4',
                    getOpenAICompactMeta(row, native)?.className
                  ]"
                  :title="getOpenAICompactTitle(row, native)"
                >
                  <span :class="['h-1.5 w-1.5 rounded-full', getOpenAICompactMeta(row, native)?.dotClass]" />
                  <span>{{ t(native ? 'admin.accounts.openai.compactNative' : 'admin.accounts.openai.compactStandalone') }}: {{ getOpenAICompactMeta(row, native)?.label }}</span>
                </div>
              </template>
            </div>
          </template>
          <template #cell-capacity="{ row }">
            <AccountCapacityCell :account="row" />
          </template>
          <template #cell-prompt_cache_boost="{ row }">
            <div class="flex flex-col items-start gap-1">
              <span
                :class="[
                  'inline-flex items-center rounded px-2 py-0.5 text-xs font-medium',
                  promptCacheBoostMeta(row).className
                ]"
                :title="promptCacheBoostMeta(row).title"
              >
                {{ promptCacheBoostMeta(row).label }}
              </span>
              <span
                :class="[
                  'inline-flex items-center rounded px-2 py-0.5 text-xs font-medium',
                  upstreamStrongIsolationMeta(row).className
                ]"
                :title="upstreamStrongIsolationMeta(row).title"
              >
                {{ upstreamStrongIsolationMeta(row).label }}
              </span>
            </div>
          </template>
          <template #cell-status="{ row }">
            <div class="flex items-center gap-1.5">
              <AccountStatusIndicator :account="row" :now-ms="uiNowMs" @show-temp-unsched="handleShowTempUnsched" />
            </div>
          </template>
          <template #cell-schedulable="{ row }">
            <button @click="handleToggleSchedulable(row)" :disabled="togglingSchedulable === row.id" class="relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50 dark:focus:ring-offset-dark-800" :class="[row.schedulable ? 'bg-primary-500 hover:bg-primary-600' : 'bg-gray-200 hover:bg-gray-300 dark:bg-dark-600 dark:hover:bg-dark-500']" :title="row.schedulable ? t('admin.accounts.schedulableEnabled') : t('admin.accounts.schedulableDisabled')">
              <span class="pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out" :class="[row.schedulable ? 'translate-x-4' : 'translate-x-0']" />
            </button>
          </template>
          <template #cell-today_stats="{ row }">
            <AccountTodayStatsCell
              :stats="todayStatsByAccountId[String(row.id)] ?? null"
              :loading="todayStatsLoading"
              :error="todayStatsError"
            />
          </template>
          <template #cell-groups="{ row }">
            <AccountGroupsCell :groups="row.groups" :max-display="4" />
          </template>
          <template #cell-usage="{ row }">
            <AccountUsageCell
              :account="row"
              :today-stats="todayStatsByAccountId[String(row.id)] ?? null"
              :today-stats-loading="todayStatsLoading"
              :manual-refresh-token="usageManualRefreshToken"
            />
          </template>
          <template #cell-proxy="{ row }">
            <div v-if="row.proxy" class="flex items-center gap-2">
              <span class="text-sm text-gray-700 dark:text-gray-300">{{ row.proxy.name }}</span>
              <span v-if="row.proxy.country_code" class="text-xs text-gray-500 dark:text-gray-400">
                ({{ row.proxy.country_code }})
              </span>
            </div>
            <span v-else class="text-sm text-gray-400 dark:text-dark-500">-</span>
          </template>
          <template #cell-rate_multiplier="{ row }">
            <span class="text-sm font-mono text-gray-700 dark:text-gray-300">
              {{ (row.rate_multiplier ?? 1).toFixed(2) }}x
            </span>
          </template>
          <template #cell-upstream_billing_rate="{ row }">
            <UpstreamBillingRateCell
              :account="row"
              :now="uiNowMs"
              :global-probe-enabled="upstreamBillingProbeSettings.enabled"
              :probing="probingUpstreamBillingIDs.has(row.id)"
              @probe="handleProbeUpstreamBilling(row)"
            />
          </template>
          <template #cell-priority="{ row }">
            <AccountPriorityCell :key="row.id" :account="row" @updated="handleAccountPriorityUpdated" @error="appStore.showError" />
          </template>
          <template #cell-last_used_at="{ value }">
            <span class="text-sm text-gray-500 dark:text-dark-400">{{ formatRelativeTime(value) }}</span>
          </template>
          <template #cell-created_at="{ value }">
            <span class="text-sm text-gray-500 dark:text-dark-400">{{ formatDateTime(value) }}</span>
          </template>
          <template #cell-expires_at="{ row, value }">
            <div class="flex flex-col items-start gap-1">
              <span class="text-sm text-gray-500 dark:text-dark-400">{{ formatExpiresAt(value) }}</span>
              <div v-if="isExpired(value) || (row.auto_pause_on_expired && value)" class="flex items-center gap-1">
                <span
                  v-if="isExpired(value)"
                  class="inline-flex items-center rounded-md bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-700 dark:bg-amber-900/30 dark:text-amber-300"
                >
                  {{ t('admin.accounts.expired') }}
                </span>
                <span
                  v-if="row.auto_pause_on_expired && value"
                  class="inline-flex items-center rounded-md bg-emerald-100 px-2 py-0.5 text-xs font-medium text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300"
                >
                  {{ t('admin.accounts.autoPauseOnExpired') }}
                </span>
              </div>
            </div>
          </template>
          <template #cell-actions="{ row }">
            <div class="flex items-center gap-1">
              <button @click="handleEdit(row)" class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700 dark:hover:text-primary-400">
                <svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" stroke-width="1.5"><path stroke-linecap="round" stroke-linejoin="round" d="M16.862 4.487l1.687-1.688a1.875 1.875 0 112.652 2.652L10.582 16.07a4.5 4.5 0 01-1.897 1.13L6 18l.8-2.685a4.5 4.5 0 011.13-1.897l8.932-8.931zm0 0L19.5 7.125M18 14v4.75A2.25 2.25 0 0115.75 21H5.25A2.25 2.25 0 013 18.75V8.25A2.25 2.25 0 015.25 6H10" /></svg>
                <span class="text-xs">{{ t('common.edit') }}</span>
              </button>
              <button @click="handleDelete(row)" class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20 dark:hover:text-red-400">
                <svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" stroke-width="1.5"><path stroke-linecap="round" stroke-linejoin="round" d="M14.74 9l-.346 9m-4.788 0L9.26 9m9.968-3.21c.342.052.682.107 1.022.166m-1.022-.165L18.16 19.673a2.25 2.25 0 01-2.244 2.077H8.084a2.25 2.25 0 01-2.244-2.077L4.772 5.79m14.456 0a48.108 48.108 0 00-3.478-.397m-12 .562c.34-.059.68-.114 1.022-.165m0 0a48.11 48.11 0 013.478-.397m7.5 0v-.916c0-1.18-.91-2.164-2.09-2.201a51.964 51.964 0 00-3.32 0c-1.18.037-2.09 1.022-2.09 2.201v.916m7.5 0a48.667 48.667 0 00-7.5 0" /></svg>
                <span class="text-xs">{{ t('common.delete') }}</span>
              </button>
              <button @click="openMenu(row, $event)" class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:hover:bg-dark-700 dark:hover:text-white">
                <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5"><path stroke-linecap="round" stroke-linejoin="round" d="M6.75 12a.75.75 0 11-1.5 0 .75.75 0 011.5 0zM12.75 12a.75.75 0 11-1.5 0 .75.75 0 011.5 0zM18.75 12a.75.75 0 11-1.5 0 .75.75 0 011.5 0z" /></svg>
                <span class="text-xs">{{ t('common.more') }}</span>
              </button>
            </div>
          </template>
        </DataTable>
        </div>
      </template>
      <template #pagination><Pagination v-if="pagination.total > 0" :page="pagination.page" :total="pagination.total" :page-size="pagination.page_size" @update:page="handlePageChange" @update:pageSize="handlePageSizeChange" /></template>
    </TablePageLayout>
    <CreateAccountModal v-if="showCreate" :show="showCreate" :proxies="proxies" :groups="groups" :gateway-api-key-first-token-timeout-stages="gatewayAPIKeyFirstTokenTimeoutStages" :gateway-o-auth-first-token-timeout-stages="gatewayOAuthFirstTokenTimeoutStages" @close="showCreate = false" @created="reload" />
    <EditAccountModal v-if="showEdit" :show="showEdit" :read-upstream-group-on-open="readUpstreamGroupOnEdit" :account="edAcc" :proxies="proxies" :groups="groups" :gateway-api-key-first-token-timeout-stages="gatewayAPIKeyFirstTokenTimeoutStages" :gateway-o-auth-first-token-timeout-stages="gatewayOAuthFirstTokenTimeoutStages" @close="showEdit = false" @updated="handleAccountUpdated" />
    <ReAuthAccountModal v-if="showReAuth" :show="showReAuth" :account="reAuthAcc" @close="closeReAuthModal" @reauthorized="handleAccountUpdated" />
    <AccountTestModal v-if="showTest" :show="showTest" :account="testingAcc" @close="closeTestModal" @account-updated="handleAccountUpdated" />
    <AccountStatsModal v-if="showStats" :show="showStats" :account="statsAcc" @close="closeStatsModal" />
    <ScheduledTestsPanel v-if="showSchedulePanel" :show="showSchedulePanel" :account-id="scheduleAcc?.id ?? null" :model-options="scheduleModelOptions" :models-loading="scheduleModelsLoading" :models-failed="scheduleModelsFailed" @retry-models="scheduleAcc && handleSchedule(scheduleAcc)" @close="closeSchedulePanel" />
    <AccountActionMenu :show="menu.show" :account="menu.acc" :position="menu.pos" :duplicating="menu.acc != null && duplicatingAccountIDs.has(menu.acc.id)" @close="menu.show = false" @test="handleTest" @stats="handleViewStats" @schedule="handleSchedule" @duplicate="handleDuplicateAccount" @reauth="handleReAuth" @refresh-token="handleRefresh" @recover-state="handleRecoverState" @revert-proxy-fallback="handleRevertProxyFallback" @reset-quota="handleResetQuota" @set-privacy="handleSetPrivacy" @create-spark-shadow="handleCreateSparkShadow" />
    <SyncFromCrsModal v-if="showSync" :show="showSync" @close="showSync = false" @synced="reload" />
    <ImportDataModal v-if="showImportData" :show="showImportData" @close="showImportData = false" @imported="handleDataImported" />
    <BulkEditAccountModal
      v-if="showBulkEdit"
      :show="showBulkEdit"
      :account-ids="selIds"
      :selected-platforms="selPlatforms"
      :selected-types="selTypes"
      :selected-image-pool-modes="selImagePoolModes"
      :target="bulkEditTarget ?? undefined"
      :proxies="proxies"
      :groups="groups"
      :gateway-api-key-first-token-timeout-stages="gatewayAPIKeyFirstTokenTimeoutStages"
      :gateway-o-auth-first-token-timeout-stages="gatewayOAuthFirstTokenTimeoutStages"
      @close="showBulkEdit = false"
      @updated="handleBulkUpdated"
    />
    <TempUnschedStatusModal v-if="showTempUnsched" :show="showTempUnsched" :account="tempUnschedAcc" @close="showTempUnsched = false" @reset="handleTempUnschedReset" />
    <ConfirmDialog :show="showDeleteDialog" :title="t('admin.accounts.deleteAccount')" :message="t('admin.accounts.deleteConfirm', { name: deletingAcc?.name })" :confirm-text="t('common.delete')" :cancel-text="t('common.cancel')" :danger="true" @confirm="confirmDelete" @cancel="showDeleteDialog = false" />
    <ConfirmDialog :show="showCreateShadowDialog" :title="t('admin.accounts.createSparkShadow')" :message="t('admin.accounts.createSparkShadowConfirm', { name: creatingShadowAcc?.name })" :confirm-text="t('admin.accounts.createSparkShadow')" :cancel-text="t('common.cancel')" @confirm="confirmCreateSparkShadow" @cancel="closeCreateSparkShadowDialog" />
    <ConfirmDialog :show="showExportDataDialog" :title="t('admin.accounts.dataExport')" :message="t('admin.accounts.dataExportConfirmMessage')" :confirm-text="t('admin.accounts.dataExportConfirm')" :cancel-text="t('common.cancel')" @confirm="handleExportData" @cancel="showExportDataDialog = false">
      <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
        <input type="checkbox" class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500" v-model="includeProxyOnExport" />
        <span>{{ t('admin.accounts.dataExportIncludeProxies') }}</span>
      </label>
    </ConfirmDialog>
    <ErrorPassthroughRulesModal v-if="showErrorPassthrough" :show="showErrorPassthrough" @close="showErrorPassthrough = false" />
    <TLSFingerprintProfilesModal v-if="showTLSFingerprintProfiles" :show="showTLSFingerprintProfiles" @close="showTLSFingerprintProfiles = false" />
    <TotpStepUpDialog :controller="exportStepUp" />
  </AppLayout>
</template>

<script setup lang="ts">
import { ref, reactive, computed, defineAsyncComponent, onMounted, onUnmounted, toRaw, watch } from 'vue'
import { useIntervalFn } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { loadAccountFilters, saveAccountFilters } from '@/utils/accountFilters'
import { useAuthStore } from '@/stores/auth'
import { adminAPI } from '@/api/admin'
import type { OpenAIFirstTokenTimeoutPlaceholderStage } from '@/api/admin/settings'
import { useTableLoader } from '@/composables/useTableLoader'
import { useSwipeSelect, type SwipeSelectVirtualContext } from '@/composables/useSwipeSelect'
import { useTableSelection } from '@/composables/useTableSelection'
import { useStepUp, isStepUpBlocked, isStepUpCancelled, stepUpBlockReason } from '@/composables/useStepUp'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import AccountTableActions from '@/components/admin/account/AccountTableActions.vue'
import AccountTableFilters from '@/components/admin/account/AccountTableFilters.vue'
import AccountPriorityCell from '@/components/account/AccountPriorityCell.vue'
import AccountBulkActionsBar from '@/components/admin/account/AccountBulkActionsBar.vue'
import AccountActionMenu from '@/components/admin/account/AccountActionMenu.vue'
import type { SelectOption } from '@/components/common/Select.vue'
import AccountStatusIndicator from '@/components/account/AccountStatusIndicator.vue'
import AccountUsageCell from '@/components/account/AccountUsageCell.vue'
import AccountTodayStatsCell from '@/components/account/AccountTodayStatsCell.vue'
import AccountGroupsCell from '@/components/account/AccountGroupsCell.vue'
import AccountCapacityCell from '@/components/account/AccountCapacityCell.vue'
import UpstreamBillingRateCell from '@/components/account/UpstreamBillingRateCell.vue'
import PlatformTypeBadge from '@/components/common/PlatformTypeBadge.vue'
import HelpTooltip from '@/components/common/HelpTooltip.vue'
import Icon from '@/components/icons/Icon.vue'
import { buildPassiveAccountUsageRefreshKey, buildUpstreamBillingGuardRefreshKey } from '@/utils/accountUsageRefresh'
import { isImagePoolModeAccount, isPoolModeAccount } from '@/utils/accountPoolMode'
import { formatDateTime, formatRelativeTime } from '@/utils/format'
import { getAdditionalProvider } from '@/utils/additionalProviders'
import { accountHomepageUrl } from '@/utils/accountHomepage'
import { resolveGrokMediaEligibility } from '@/utils/grokMediaEligibility'
import { resolveOpenAICompactState } from '@/utils/openaiCompact'
import { fetchAllAccountIds, normalizeAccountSelectionFilters } from '@/utils/accountSelection'
import type { Account, AccountPlatform, AccountType, Proxy as AccountProxy, AdminGroup, WindowStats, ClaudeModel } from '@/types'

const CreateAccountModal = defineAsyncComponent(() => import('@/components/account/CreateAccountModal.vue'))
const EditAccountModal = defineAsyncComponent(() => import('@/components/account/EditAccountModal.vue'))
const ReAuthAccountModal = defineAsyncComponent(() => import('@/components/admin/account/ReAuthAccountModal.vue'))
const AccountTestModal = defineAsyncComponent(() => import('@/components/admin/account/AccountTestModal.vue'))
const AccountStatsModal = defineAsyncComponent(() => import('@/components/admin/account/AccountStatsModal.vue'))
const ScheduledTestsPanel = defineAsyncComponent(() => import('@/components/admin/account/ScheduledTestsPanel.vue'))
const SyncFromCrsModal = defineAsyncComponent(() => import('@/components/account/SyncFromCrsModal.vue'))
const ImportDataModal = defineAsyncComponent(() => import('@/components/admin/account/ImportDataModal.vue'))
const BulkEditAccountModal = defineAsyncComponent(() => import('@/components/account/BulkEditAccountModal.vue'))
const TempUnschedStatusModal = defineAsyncComponent(() => import('@/components/account/TempUnschedStatusModal.vue'))
const ErrorPassthroughRulesModal = defineAsyncComponent(() => import('@/components/admin/ErrorPassthroughRulesModal.vue'))
const TLSFingerprintProfilesModal = defineAsyncComponent(() => import('@/components/admin/TLSFingerprintProfilesModal.vue'))

const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const exportStepUp = useStepUp()
const filterScope = authStore.isAdmin && authStore.user?.id ? `admin:${authStore.user.id}` : null
const savedFilters = loadAccountFilters(filterScope)
let disposed = false
let listGeneration = 0
let incrementalController: AbortController | null = null
let todayStatsInFlight: { key: string; controller: AbortController; promise: Promise<void> } | null = null


const proxies = ref<AccountProxy[]>([])
const groups = ref<AdminGroup[]>([])
const accountTableRef = ref<HTMLElement | null>(null)
const dataTableRef = ref<InstanceType<typeof DataTable> | null>(null)
type AccountBulkEditTarget =
  | {
      mode: 'selected'
      accountIds: number[]
      selectedPlatforms: AccountPlatform[]
      selectedTypes: AccountType[]
      selectedImagePoolModes: boolean[]
      selectedShadowModes: boolean[]
    }
  | {
      mode: 'filtered'
      filters: {
        platform?: string
        type?: string
        status?: string
        group?: string
        search?: string
        privacy_mode?: string
        pool_mode?: string
        sort_by?: string
        sort_order?: AccountSortOrder
      }
      previewCount: number
      selectedPlatforms: AccountPlatform[]
      selectedTypes: AccountType[]
      selectedImagePoolModes: boolean[]
      selectedShadowModes: boolean[]
    }
const selPlatforms = computed<AccountPlatform[]>(() => {
  const platforms = new Set(
    accounts.value
      .filter(a => isSelected(a.id))
      .map(a => a.platform)
  )
  return [...platforms]
})
const selTypes = computed<AccountType[]>(() => {
  const types = new Set(
    accounts.value
      .filter(a => isSelected(a.id))
      .map(a => a.type)
  )
  return [...types]
})
const selImagePoolModes = computed<boolean[]>(() => {
  const modes = new Set(
    accounts.value
      .filter(a => isSelected(a.id) && a.platform === 'openai' && a.type === 'apikey')
      .map(a => isImagePoolModeAccount(a))
  )
  return [...modes]
})
const selShadowModes = computed<boolean[]>(() => {
  const modes = new Set(
    accounts.value
      .filter(a => isSelected(a.id))
      .map(a => a.parent_account_id != null)
  )
  return [...modes]
})
const showCreate = ref(false)
const showEdit = ref(false)
const readUpstreamGroupOnEdit = ref(false)
const showSync = ref(false)
const showImportData = ref(false)
const showExportDataDialog = ref(false)
const includeProxyOnExport = ref(true)
const showBulkEdit = ref(false)
const bulkEditTarget = ref<AccountBulkEditTarget | null>(null)
const showTempUnsched = ref(false)
const showDeleteDialog = ref(false)
const showReAuth = ref(false)
const showTest = ref(false)
const showStats = ref(false)
const showErrorPassthrough = ref(false)
const showTLSFingerprintProfiles = ref(false)
const edAcc = ref<Account | null>(null)
const tempUnschedAcc = ref<Account | null>(null)
const deletingAcc = ref<Account | null>(null)
const creatingShadowAcc = ref<Account | null>(null)
const reAuthAcc = ref<Account | null>(null)
const testingAcc = ref<Account | null>(null)
const statsAcc = ref<Account | null>(null)
const showSchedulePanel = ref(false)
const scheduleAcc = ref<Account | null>(null)
const scheduleModelOptions = ref<SelectOption[]>([])
const togglingSchedulable = ref<number | null>(null)
const probingUpstreamBillingIDs = ref(new Set<number>())
const bulkProbingUpstreamBilling = ref(false)
const upstreamBillingProbeSettings = reactive({ enabled: false, interval_seconds: 5 })
const upstreamBillingSettingsSaving = ref(false)
const menu = reactive<{show:boolean, acc:Account|null, pos:{top:number, left:number}|null}>({ show: false, acc: null, pos: null })
const exportingData = ref(false)
const showCreateShadowDialog = ref(false)

// Account tools dropdown
const showAccountToolsDropdown = ref(false)
const accountToolsDropdownRef = ref<HTMLElement | null>(null)
const hiddenColumns = reactive<Set<string>>(new Set())
const DEFAULT_HIDDEN_COLUMNS = ['id', 'today_stats', 'proxy', 'notes', 'priority', 'rate_multiplier']
const HIDDEN_COLUMNS_KEY = 'account-hidden-columns'

let accountToolsChunksWarmed = false
let accountRowActionChunksWarmed = false
let accountEditorChunksWarmed = false
let accountEditorWarmIdleHandle: number | null = null
let accountEditorWarmTimer: number | null = null

const cancelAccountEditorChunkWarmup = () => {
  if (accountEditorWarmIdleHandle !== null) {
    window.cancelIdleCallback?.(accountEditorWarmIdleHandle)
    accountEditorWarmIdleHandle = null
  }
  if (accountEditorWarmTimer !== null) {
    clearTimeout(accountEditorWarmTimer)
    accountEditorWarmTimer = null
  }
}

const warmAccountEditorChunks = () => {
  if (accountEditorChunksWarmed) return
  cancelAccountEditorChunkWarmup()
  accountEditorChunksWarmed = true
  void Promise.allSettled([
    import('@/components/account/CreateAccountModal.vue'),
    import('@/components/account/EditAccountModal.vue')
  ])
}

const warmAccountEditorChunksWhenIdle = () => {
  if (accountEditorChunksWarmed || accountEditorWarmIdleHandle !== null || accountEditorWarmTimer !== null) return
  if (typeof window.requestIdleCallback === 'function') {
    accountEditorWarmIdleHandle = window.requestIdleCallback(() => {
      accountEditorWarmIdleHandle = null
      warmAccountEditorChunks()
    }, { timeout: 3000 })
    return
  }
  accountEditorWarmTimer = window.setTimeout(() => {
    accountEditorWarmTimer = null
    warmAccountEditorChunks()
  }, 1500)
}

const warmAccountToolsChunks = () => {
  if (accountToolsChunksWarmed) return
  accountToolsChunksWarmed = true
  void Promise.allSettled([
    import('@/components/account/SyncFromCrsModal.vue'),
    import('@/components/admin/account/ImportDataModal.vue'),
    import('@/components/admin/ErrorPassthroughRulesModal.vue'),
    import('@/components/admin/TLSFingerprintProfilesModal.vue'),
    import('@/components/account/BulkEditAccountModal.vue')
  ])
}

const warmAccountRowActionChunks = () => {
  if (accountRowActionChunksWarmed) return
  accountRowActionChunksWarmed = true
  void Promise.allSettled([
    import('@/components/admin/account/ReAuthAccountModal.vue'),
    import('@/components/admin/account/AccountTestModal.vue'),
    import('@/components/admin/account/AccountStatsModal.vue'),
    import('@/components/admin/account/ScheduledTestsPanel.vue'),
    import('@/components/account/TempUnschedStatusModal.vue')
  ])
}

// Sorting settings
const ACCOUNT_SORT_STORAGE_KEY = 'account-table-sort'
type AccountSortOrder = 'asc' | 'desc'
type AccountSortState = {
  sort_by: string
  sort_order: AccountSortOrder
}
const ACCOUNT_SORTABLE_KEYS = new Set([
  'name',
  'status',
  'schedulable',
  'priority',
  'rate_multiplier',
  'last_used_at',
  'created_at',
  'expires_at'
])
const loadInitialAccountSortState = (): AccountSortState => {
  const fallback: AccountSortState = { sort_by: 'name', sort_order: 'asc' }
  try {
    const raw = localStorage.getItem(ACCOUNT_SORT_STORAGE_KEY)
    if (!raw) return fallback
    const parsed = JSON.parse(raw) as { key?: string; order?: string }
    const key = typeof parsed.key === 'string' ? parsed.key : ''
    if (!ACCOUNT_SORTABLE_KEYS.has(key)) return fallback
    return {
      sort_by: key,
      sort_order: parsed.order === 'desc' ? 'desc' : 'asc'
    }
  } catch {
    return fallback
  }
}
const sortState = reactive<AccountSortState>(loadInitialAccountSortState())

// Auto refresh settings
const showAutoRefreshDropdown = ref(false)
const autoRefreshDropdownRef = ref<HTMLElement | null>(null)
const AUTO_REFRESH_STORAGE_KEY = 'account-auto-refresh'
const autoRefreshIntervals = [5, 10, 15, 30] as const
const autoRefreshEnabled = ref(false)
const autoRefreshIntervalSeconds = ref<(typeof autoRefreshIntervals)[number]>(30)
const autoRefreshCountdown = ref(0)
const autoRefreshETag = ref<string | null>(null)
const autoRefreshFetching = ref(false)
const uiNowMs = ref(Date.now())
const AUTO_REFRESH_SILENT_WINDOW_MS = 15000
const autoRefreshSilentUntil = ref(0)
const hasPendingListSync = ref(false)
const todayStatsByAccountId = ref<Record<string, WindowStats>>({})
const todayStatsLoading = ref(false)
const todayStatsError = ref<string | null>(null)
const todayStatsReqSeq = ref(0)
const pendingTodayStatsRefresh = ref(false)
const usageManualRefreshToken = ref(0)
const poolSoftCooldownMaxSeconds = reactive({
  openai: 30,
  openaiImage: 30,
  anthropic: 30
})

const gatewayAPIKeyFirstTokenTimeoutStages = ref<OpenAIFirstTokenTimeoutPlaceholderStage[]>([])
const gatewayOAuthFirstTokenTimeoutStages = ref<OpenAIFirstTokenTimeoutPlaceholderStage[]>([])

type PoolSoftCooldownDisplayState = {
  rawUntil: string
  firstSeenMs: number
  displayUntil: string
}

const poolSoftCooldownDisplayState = new Map<string, PoolSoftCooldownDisplayState>()

const clampPoolSoftCooldownMaxSeconds = (value: unknown) => {
  const seconds = Number(value)
  if (!Number.isFinite(seconds)) return 30
  return Math.min(30, Math.max(1, Math.trunc(seconds)))
}

const loadPoolSoftCooldownSettings = async () => {
  try {
    const settings = await adminAPI.settings.getSettings()
    if (disposed) return
    poolSoftCooldownMaxSeconds.openai = clampPoolSoftCooldownMaxSeconds(settings.openai_pool_soft_cooldown_max_seconds)
    poolSoftCooldownMaxSeconds.openaiImage = clampPoolSoftCooldownMaxSeconds(settings.openai_image_pool_soft_cooldown_max_seconds)
    poolSoftCooldownMaxSeconds.anthropic = clampPoolSoftCooldownMaxSeconds(settings.anthropic_pool_soft_cooldown_max_seconds)
    gatewayAPIKeyFirstTokenTimeoutStages.value = Array.isArray(settings.gateway_openai_apikey_first_token_timeout_placeholder_stages)
      ? settings.gateway_openai_apikey_first_token_timeout_placeholder_stages.map(stage => ({ ...stage }))
      : []
    gatewayOAuthFirstTokenTimeoutStages.value = Array.isArray(settings.gateway_openai_oauth_first_token_timeout_placeholder_stages)
      ? settings.gateway_openai_oauth_first_token_timeout_placeholder_stages.map(stage => ({ ...stage }))
      : []
    normalizeSoftCooldownDisplayRows(accounts.value)
  } catch (error) {
    console.error('Failed to load pool soft cooldown settings:', error)
  }
}

const normalizeSoftCooldownDisplayUntil = (
  account: Account,
  kind: 'openai' | 'anthropic',
  maxSeconds: number
) => {
  const field = kind === 'openai' ? 'openai_pool_soft_cooldown_until' : 'anthropic_pool_soft_cooldown_until'
  const dueField = kind === 'openai' ? 'openai_pool_soft_cooldown_due' : 'anthropic_pool_soft_cooldown_due'
  const probingField = kind === 'openai' ? 'openai_pool_recovery_probe_in_flight' : 'anthropic_pool_recovery_probe_in_flight'
  const stateKey = `${kind}:${account.id}`
  const currentUntil = account[field]
  const existing = poolSoftCooldownDisplayState.get(stateKey)
  const rawUntil = existing && currentUntil === existing.displayUntil ? existing.rawUntil : currentUntil

  if (!rawUntil) {
    poolSoftCooldownDisplayState.delete(stateKey)
    return
  }

  const rawUntilMs = new Date(rawUntil).getTime()
  if (!Number.isFinite(rawUntilMs)) {
    poolSoftCooldownDisplayState.delete(stateKey)
    return
  }

  if (account[dueField] || account[probingField]) {
    poolSoftCooldownDisplayState.delete(stateKey)
    return
  }

  const nowMs = Date.now()
  let state = existing
  if (!state || state.rawUntil !== rawUntil) {
    state = {
      rawUntil,
      firstSeenMs: nowMs,
      displayUntil: rawUntil
    }
    poolSoftCooldownDisplayState.set(stateKey, state)
  }

  const displayUntilMs = state.firstSeenMs + maxSeconds * 1000
  state.displayUntil = new Date(displayUntilMs).toISOString()
  account[field] = state.displayUntil
}

const normalizeSoftCooldownDisplayAccount = (account: Account) => {
  const usesOpenAIImagePool =
    isImagePoolModeAccount(account) ||
    account.openai_pool_soft_cooldown_probe_kind === 'images'
  normalizeSoftCooldownDisplayUntil(
    account,
    'openai',
    usesOpenAIImagePool ? poolSoftCooldownMaxSeconds.openaiImage : poolSoftCooldownMaxSeconds.openai
  )
  normalizeSoftCooldownDisplayUntil(account, 'anthropic', poolSoftCooldownMaxSeconds.anthropic)
}

const normalizeSoftCooldownDisplayRows = (rows: Account[]) => {
  rows.forEach(normalizeSoftCooldownDisplayAccount)
  return rows
}

const buildDefaultTodayStats = (): WindowStats => ({
  requests: 0,
  tokens: 0,
  cost: 0,
  standard_cost: 0,
  user_cost: 0
})

const refreshTodayStatsBatch = (): Promise<void> => {
  if (disposed) return Promise.resolve()
  if (hiddenColumns.has('today_stats') && hiddenColumns.has('usage')) {
    todayStatsReqSeq.value++
    todayStatsInFlight?.controller.abort()
    todayStatsInFlight = null
    todayStatsLoading.value = false
    todayStatsError.value = null
    return Promise.resolve()
  }
  const accountIDs = accounts.value.map(account => account.id)
  const key = `${listGeneration}:${[...accountIDs].sort((a, b) => a - b).join(',')}`
  if (todayStatsInFlight?.key === key) return todayStatsInFlight.promise
  todayStatsInFlight?.controller.abort()
  const reqSeq = ++todayStatsReqSeq.value
  const generation = listGeneration
  if (accountIDs.length === 0) {
    todayStatsInFlight = null
    todayStatsByAccountId.value = {}
    todayStatsError.value = null
    todayStatsLoading.value = false
    return Promise.resolve()
  }
  const controller = new AbortController()
  const current = () => !disposed && !controller.signal.aborted && reqSeq === todayStatsReqSeq.value && generation === listGeneration
  todayStatsLoading.value = true
  todayStatsError.value = null
  const promise = (async () => {
    try {
      const result = await adminAPI.accounts.getBatchTodayStats(accountIDs, { signal: controller.signal })
      if (!current()) return
      const nextStats: Record<string, WindowStats> = {}
      for (const accountID of accountIDs) nextStats[String(accountID)] = result.stats?.[String(accountID)] ?? buildDefaultTodayStats()
      todayStatsByAccountId.value = nextStats
    } catch (error) {
      if (!current()) return
      todayStatsError.value = 'Failed'
      console.error('Failed to load account today stats:', error)
    } finally {
      if (todayStatsInFlight?.controller === controller) todayStatsInFlight = null
      if (current()) todayStatsLoading.value = false
    }
  })()
  todayStatsInFlight = { key, controller, promise }
  return promise
}

const autoRefreshIntervalLabel = (sec: number) => {
  if (sec === 5) return t('admin.accounts.refreshInterval5s')
  if (sec === 10) return t('admin.accounts.refreshInterval10s')
  if (sec === 15) return t('admin.accounts.refreshInterval15s')
  if (sec === 30) return t('admin.accounts.refreshInterval30s')
  return `${sec}s`
}

const loadSavedColumns = () => {
  try {
    const saved = localStorage.getItem(HIDDEN_COLUMNS_KEY)
    if (saved) {
      const parsed = JSON.parse(saved) as string[]
      parsed.forEach(key => {
        hiddenColumns.add(key)
      })
    } else {
      DEFAULT_HIDDEN_COLUMNS.forEach(key => {
        hiddenColumns.add(key)
      })
    }
  } catch (e) {
    console.error('Failed to load saved columns:', e)
    DEFAULT_HIDDEN_COLUMNS.forEach(key => {
      hiddenColumns.add(key)
    })
  }
}

const saveColumnsToStorage = () => {
  try {
    localStorage.setItem(HIDDEN_COLUMNS_KEY, JSON.stringify([...hiddenColumns]))
  } catch (e) {
    console.error('Failed to save columns:', e)
  }
}

const loadSavedAutoRefresh = () => {
  try {
    const saved = localStorage.getItem(AUTO_REFRESH_STORAGE_KEY)
    if (!saved) return
    const parsed = JSON.parse(saved) as { enabled?: boolean; interval_seconds?: number }
    autoRefreshEnabled.value = parsed.enabled === true
    const interval = Number(parsed.interval_seconds)
    if (autoRefreshIntervals.includes(interval as any)) {
      autoRefreshIntervalSeconds.value = interval as any
    }
  } catch (e) {
    console.error('Failed to load saved auto refresh settings:', e)
  }
}

const saveAutoRefreshToStorage = () => {
  try {
    localStorage.setItem(
      AUTO_REFRESH_STORAGE_KEY,
      JSON.stringify({
        enabled: autoRefreshEnabled.value,
        interval_seconds: autoRefreshIntervalSeconds.value
      })
    )
  } catch (e) {
    console.error('Failed to save auto refresh settings:', e)
  }
}

if (typeof window !== 'undefined') {
  loadSavedColumns()
  loadSavedAutoRefresh()
}

const setAutoRefreshEnabled = (enabled: boolean) => {
  autoRefreshEnabled.value = enabled
  saveAutoRefreshToStorage()
  if (enabled) {
    autoRefreshCountdown.value = autoRefreshIntervalSeconds.value
    resumeAutoRefresh()
  } else {
    pauseAutoRefresh()
    autoRefreshCountdown.value = 0
  }
}

const setAutoRefreshInterval = (seconds: (typeof autoRefreshIntervals)[number]) => {
  autoRefreshIntervalSeconds.value = seconds
  saveAutoRefreshToStorage()
  if (autoRefreshEnabled.value) {
    autoRefreshCountdown.value = seconds
  }
}

const toggleColumn = (key: string) => {
  const wasHidden = hiddenColumns.has(key)
  if (hiddenColumns.has(key)) {
    hiddenColumns.delete(key)
  } else {
    hiddenColumns.add(key)
  }
  saveColumnsToStorage()
  if ((key === 'today_stats' || key === 'usage') && wasHidden) {
    refreshTodayStatsBatch().catch((error) => {
      console.error('Failed to load account today stats after showing column:', error)
    })
  }
}

const isColumnVisible = (key: string) => !hiddenColumns.has(key)

const {
  items: accounts,
  loading,
  params,
  pagination,
  load: baseLoad,
  cancel: cancelTableLoad,
  reload: baseReload,
  debouncedReload: baseDebouncedReload,
  handlePageChange: baseHandlePageChange,
  handlePageSizeChange: baseHandlePageSizeChange
} = useTableLoader<Account, any>({
  fetchFn: adminAPI.accounts.list,
  initialParams: {
    platform: savedFilters.platform,
    type: '',
    status: savedFilters.status,
    privacy_mode: '',
    pool_mode: '',
    group: '',
    search: '',
    sort_by: sortState.sort_by,
    sort_order: sortState.sort_order
  }
})

watch(() => [params.platform, params.status], () => {
  saveAccountFilters(filterScope, params)
})

const {
  selectedSet,
  selectedIds: selIds,
  allVisibleSelected,
  isSelected,
  setSelectedIds: replaceSelectedIds,
  select: selectAccount,
  deselect: deselectAccount,
  toggle: toggleSelectedAccount,
  clear: clearSelectedIds,
  removeMany: removeSelectedAccounts,
  toggleVisible,
  selectVisible: selectCurrentPage,
  batchUpdate: batchUpdateSelection
} = useTableSelection<Account>({
  rows: accounts,
  getId: (account) => account.id
})

const selectingAllResults = ref(false)
const selectedAllResultIDs = ref<Set<number> | null>(null)
const selectionRequestVersion = ref(0)
const allResultsSelected = computed(() => {
  const snapshot = selectedAllResultIDs.value
  if (
    !snapshot ||
    snapshot.size === 0 ||
    snapshot.size !== selectedSet.value.size ||
    snapshot.size !== pagination.total
  ) return false
  return Array.from(snapshot).every(id => selectedSet.value.has(id))
})

const invalidateAllResultsSelection = () => {
  selectionRequestVersion.value++
  selectingAllResults.value = false
  selectedAllResultIDs.value = null
}

const clearSelection = () => {
  invalidateAllResultsSelection()
  clearSelectedIds()
}

const setSelectedIds = (ids: number[]) => {
  invalidateAllResultsSelection()
  replaceSelectedIds(ids)
}

const toggleSel = (id: number) => {
  invalidateAllResultsSelection()
  toggleSelectedAccount(id)
}

const selectPage = () => {
  invalidateAllResultsSelection()
  selectCurrentPage()
}

const swipeVirtualContext: SwipeSelectVirtualContext = {
  getVirtualizer: () => dataTableRef.value?.virtualizer ?? null,
  getSortedData: () => dataTableRef.value?.sortedData ?? accounts.value,
  getRowId: (row: any) => row.id,
}

useSwipeSelect(accountTableRef, {
  isSelected,
  select: (id) => {
    invalidateAllResultsSelection()
    selectAccount(id)
  },
  deselect: (id) => {
    invalidateAllResultsSelection()
    deselectAccount(id)
  },
  batchUpdate: (updater) => {
    invalidateAllResultsSelection()
    batchUpdateSelection(updater)
  }
}, swipeVirtualContext)

const resetAutoRefreshCache = () => {
  listGeneration++
  incrementalController?.abort()
  incrementalController = null
  autoRefreshFetching.value = false
  todayStatsReqSeq.value++
  todayStatsInFlight?.controller.abort()
  todayStatsInFlight = null
  todayStatsLoading.value = false
  autoRefreshETag.value = null
}

const isFirstLoad = ref(true)

const load = async () => {
  const requestParams = params as any
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingTodayStatsRefresh.value = false
  if (isFirstLoad.value) {
    requestParams.lite = '1'
  }
  const generation = listGeneration
  await baseLoad()
  if (disposed || generation !== listGeneration) return
  normalizeSoftCooldownDisplayRows(accounts.value)
  if (isFirstLoad.value) {
    isFirstLoad.value = false
    delete requestParams.lite
  }
  await refreshTodayStatsBatch()
}

const reload = async () => {
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingTodayStatsRefresh.value = false
  const generation = listGeneration
  await baseReload()
  if (disposed || generation !== listGeneration) return
  normalizeSoftCooldownDisplayRows(accounts.value)
  await refreshTodayStatsBatch()
}

const debouncedReload = () => {
  cancelTableLoad()
  clearSelection()
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingTodayStatsRefresh.value = true
  baseDebouncedReload()
}

const handlePageChange = (page: number) => {
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingTodayStatsRefresh.value = true
  baseHandlePageChange(page)
}

const handlePageSizeChange = (size: number) => {
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingTodayStatsRefresh.value = true
  baseHandlePageSizeChange(size)
}

const handleSort = (key: string, order: AccountSortOrder) => {
  sortState.sort_by = key
  sortState.sort_order = order
  const requestParams = params as any
  requestParams.sort_by = key
  requestParams.sort_order = order
  pagination.page = 1
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingTodayStatsRefresh.value = true
  load()
}

// Cancellation also clears loading. Refresh only after rows are committed so
// aborting a request cannot consume the next query's statistics refresh.
watch(accounts, () => {
  if (pendingTodayStatsRefresh.value) {
    normalizeSoftCooldownDisplayRows(accounts.value)
    pendingTodayStatsRefresh.value = false
    refreshTodayStatsBatch().catch((error) => {
      console.error('Failed to refresh account today stats after table load:', error)
    })
  }
})

const isAnyModalOpen = computed(() => {
  return (
    showCreate.value ||
    showEdit.value ||
    showSync.value ||
    showImportData.value ||
    showExportDataDialog.value ||
    showBulkEdit.value ||
    showTempUnsched.value ||
    showDeleteDialog.value ||
    showCreateShadowDialog.value ||
    showReAuth.value ||
    showTest.value ||
    showStats.value ||
    showSchedulePanel.value ||
    showErrorPassthrough.value ||
    showTLSFingerprintProfiles.value
  )
})

const enterAutoRefreshSilentWindow = () => {
  autoRefreshSilentUntil.value = Date.now() + AUTO_REFRESH_SILENT_WINDOW_MS
  autoRefreshCountdown.value = autoRefreshIntervalSeconds.value
}

const inAutoRefreshSilentWindow = () => {
  return Date.now() < autoRefreshSilentUntil.value
}

const shouldReplaceAutoRefreshRow = (current: Account, next: Account) => {
  return (
    current.updated_at !== next.updated_at ||
    current.current_concurrency !== next.current_concurrency ||
    current.current_window_cost !== next.current_window_cost ||
    current.active_sessions !== next.active_sessions ||
    current.schedulable !== next.schedulable ||
    current.status !== next.status ||
    current.rate_limit_reset_at !== next.rate_limit_reset_at ||
    current.overload_until !== next.overload_until ||
    current.temp_unschedulable_until !== next.temp_unschedulable_until ||
    current.openai_pool_soft_cooldown_until !== next.openai_pool_soft_cooldown_until ||
    current.openai_pool_soft_cooldown_due !== next.openai_pool_soft_cooldown_due ||
    current.openai_pool_soft_cooldown_status_code !== next.openai_pool_soft_cooldown_status_code ||
    current.openai_pool_soft_cooldown_reason !== next.openai_pool_soft_cooldown_reason ||
    current.openai_pool_soft_cooldown_probe_model !== next.openai_pool_soft_cooldown_probe_model ||
    current.openai_pool_soft_cooldown_probe_kind !== next.openai_pool_soft_cooldown_probe_kind ||
    current.openai_pool_soft_cooldown_source !== next.openai_pool_soft_cooldown_source ||
    current.openai_pool_last_probe_status_code !== next.openai_pool_last_probe_status_code ||
    current.openai_pool_last_probe_reason !== next.openai_pool_last_probe_reason ||
    current.openai_pool_recovery_probe_in_flight !== next.openai_pool_recovery_probe_in_flight ||
    current.anthropic_pool_soft_cooldown_until !== next.anthropic_pool_soft_cooldown_until ||
    current.anthropic_pool_soft_cooldown_due !== next.anthropic_pool_soft_cooldown_due ||
    current.anthropic_pool_soft_cooldown_status_code !== next.anthropic_pool_soft_cooldown_status_code ||
    current.anthropic_pool_soft_cooldown_reason !== next.anthropic_pool_soft_cooldown_reason ||
    current.anthropic_pool_soft_cooldown_probe_model !== next.anthropic_pool_soft_cooldown_probe_model ||
    current.anthropic_pool_soft_cooldown_probe_kind !== next.anthropic_pool_soft_cooldown_probe_kind ||
    current.anthropic_pool_soft_cooldown_source !== next.anthropic_pool_soft_cooldown_source ||
    current.anthropic_pool_last_probe_status_code !== next.anthropic_pool_last_probe_status_code ||
    current.anthropic_pool_last_probe_reason !== next.anthropic_pool_last_probe_reason ||
    current.anthropic_pool_recovery_probe_in_flight !== next.anthropic_pool_recovery_probe_in_flight ||
    current.non_openai_pool_soft_cooldown_until !== next.non_openai_pool_soft_cooldown_until ||
    current.non_openai_pool_soft_cooldown_due !== next.non_openai_pool_soft_cooldown_due ||
    current.non_openai_pool_soft_cooldown_status_code !== next.non_openai_pool_soft_cooldown_status_code ||
    current.non_openai_pool_soft_cooldown_reason !== next.non_openai_pool_soft_cooldown_reason ||
    current.non_openai_pool_soft_cooldown_probe_model !== next.non_openai_pool_soft_cooldown_probe_model ||
    current.non_openai_pool_soft_cooldown_probe_kind !== next.non_openai_pool_soft_cooldown_probe_kind ||
    current.non_openai_pool_soft_cooldown_source !== next.non_openai_pool_soft_cooldown_source ||
    current.non_openai_pool_last_probe_status_code !== next.non_openai_pool_last_probe_status_code ||
    current.non_openai_pool_last_probe_reason !== next.non_openai_pool_last_probe_reason ||
    current.non_openai_pool_recovery_probe_in_flight !== next.non_openai_pool_recovery_probe_in_flight ||
    buildPassiveAccountUsageRefreshKey(current) !== buildPassiveAccountUsageRefreshKey(next) ||
    buildUpstreamBillingGuardRefreshKey(current) !== buildUpstreamBillingGuardRefreshKey(next)
  )
}

const syncAccountRefs = (nextAccount: Account) => {
  if (edAcc.value?.id === nextAccount.id) edAcc.value = nextAccount
  if (reAuthAcc.value?.id === nextAccount.id) reAuthAcc.value = nextAccount
  if (tempUnschedAcc.value?.id === nextAccount.id) tempUnschedAcc.value = nextAccount
  if (deletingAcc.value?.id === nextAccount.id) deletingAcc.value = nextAccount
  if (menu.acc?.id === nextAccount.id) menu.acc = nextAccount
}

const mergeAccountsIncrementally = (nextRows: Account[]) => {
  const currentRows = accounts.value
  const currentByID = new Map(currentRows.map(row => [row.id, row]))
  let changed = nextRows.length !== currentRows.length
  const mergedRows = nextRows.map((nextRow) => {
    const currentRow = currentByID.get(nextRow.id)
    if (!currentRow) {
      changed = true
      return nextRow
    }
    if (shouldReplaceAutoRefreshRow(currentRow, nextRow)) {
      changed = true
      syncAccountRefs(nextRow)
      return nextRow
    }
    return currentRow
  })
  if (!changed) {
    for (let i = 0; i < mergedRows.length; i += 1) {
      if (mergedRows[i].id !== currentRows[i]?.id) {
        changed = true
        break
      }
    }
  }
  if (changed) {
    accounts.value = mergedRows
  }
}

const refreshAccountsIncrementally = async () => {
  if (disposed || loading.value || autoRefreshFetching.value) return
  const generation = listGeneration
  const controller = new AbortController()
  incrementalController = controller
  const current = () => !disposed && generation === listGeneration && incrementalController === controller && !controller.signal.aborted
  autoRefreshFetching.value = true
  try {
    const result = await adminAPI.accounts.listWithEtag(
      pagination.page,
      pagination.page_size,
      { ...toRaw(params) } as {
        platform?: string
        type?: string
        status?: string
        privacy_mode?: string
        pool_mode?: string
        group?: string
        search?: string
        sort_by?: string
        sort_order?: AccountSortOrder

      },
      { etag: autoRefreshETag.value, signal: controller.signal }
    )

    if (!current()) return
    if (result.etag) {
      autoRefreshETag.value = result.etag
    }
    if (!result.notModified && result.data) {
      pagination.total = result.data.total || 0
      pagination.pages = result.data.pages || 0
      mergeAccountsIncrementally(normalizeSoftCooldownDisplayRows(result.data.items || []))
      hasPendingListSync.value = false
    }

    await refreshTodayStatsBatch()
  } catch (error) {
    if (current()) console.error('Auto refresh failed:', error)
  } finally {
    if (current()) {
      autoRefreshFetching.value = false
      incrementalController = null
    }
  }
}

const handleManualRefresh = async () => {
  await load()
  // Force usage cells to refetch /usage on explicit user refresh.
  usageManualRefreshToken.value += 1
}

const closeAccountToolsDropdown = () => {
  showAccountToolsDropdown.value = false
}

const toggleAccountToolsDropdown = () => {
  showAccountToolsDropdown.value = !showAccountToolsDropdown.value
  showAutoRefreshDropdown.value = false
  if (showAccountToolsDropdown.value) {
    warmAccountToolsChunks()
  }
}

const openSyncFromCrs = () => {
  warmAccountToolsChunks()
  closeAccountToolsDropdown()
  showSync.value = true
}

const openImportData = () => {
  warmAccountToolsChunks()
  closeAccountToolsDropdown()
  showImportData.value = true
}

const openExportDataDialogFromMenu = () => {
  closeAccountToolsDropdown()
  openExportDataDialog()
}

const openErrorPassthrough = () => {
  warmAccountToolsChunks()
  closeAccountToolsDropdown()
  showErrorPassthrough.value = true
}

const openTLSFingerprintProfiles = () => {
  warmAccountToolsChunks()
  closeAccountToolsDropdown()
  showTLSFingerprintProfiles.value = true
}

const syncPendingListChanges = async () => {
  hasPendingListSync.value = false
  await load()
  // Keep behavior consistent with manual refresh.
  usageManualRefreshToken.value += 1
}

const hasOpenAIPoolRecoveryWatchRows = computed(() => {
  return accounts.value.some((account) => {
    const openAIPoolUntilMs = account.openai_pool_soft_cooldown_until
      ? new Date(account.openai_pool_soft_cooldown_until).getTime()
      : NaN
    const anthropicPoolUntilMs = account.anthropic_pool_soft_cooldown_until
      ? new Date(account.anthropic_pool_soft_cooldown_until).getTime()
      : NaN
    const nonOpenAIPoolUntilMs = account.non_openai_pool_soft_cooldown_until
      ? new Date(account.non_openai_pool_soft_cooldown_until).getTime()
      : NaN
    const openAIPoolWatching =
      account.openai_pool_recovery_probe_in_flight ||
      account.openai_pool_soft_cooldown_due ||
      Number.isFinite(openAIPoolUntilMs)
    const anthropicPoolWatching =
      account.anthropic_pool_recovery_probe_in_flight ||
      account.anthropic_pool_soft_cooldown_due ||
      Number.isFinite(anthropicPoolUntilMs)
    const nonOpenAIPoolWatching =
      account.non_openai_pool_recovery_probe_in_flight ||
      account.non_openai_pool_soft_cooldown_due ||
      Number.isFinite(nonOpenAIPoolUntilMs)
    return openAIPoolWatching || anthropicPoolWatching || nonOpenAIPoolWatching
  })
})

const { pause: pauseUiTicker, resume: resumeUiTicker } = useIntervalFn(
  () => {
    uiNowMs.value = Date.now()
  },
  1000,
  { immediate: false }
)

const { pause: pauseOpenAIPoolRecoveryRefresh, resume: resumeOpenAIPoolRecoveryRefresh } = useIntervalFn(
  async () => {
    if (!hasOpenAIPoolRecoveryWatchRows.value) return
    if (document.hidden) return
    if (loading.value || autoRefreshFetching.value) return
    if (isAnyModalOpen.value) return
    if (menu.show || showAccountToolsDropdown.value || showAutoRefreshDropdown.value) return
    resetAutoRefreshCache()
    await refreshAccountsIncrementally()
  },
  2000,
  { immediate: false }
)

const { pause: pauseAutoRefresh, resume: resumeAutoRefresh } = useIntervalFn(
  async () => {
    if (!autoRefreshEnabled.value) return
    if (document.hidden) return
    if (loading.value || autoRefreshFetching.value) return
    if (isAnyModalOpen.value) return
    if (menu.show || showAccountToolsDropdown.value || showAutoRefreshDropdown.value) return
    if (inAutoRefreshSilentWindow()) {
      autoRefreshCountdown.value = Math.max(
        0,
        Math.ceil((autoRefreshSilentUntil.value - Date.now()) / 1000)
      )
      return
    }

    if (autoRefreshCountdown.value <= 0) {
      autoRefreshCountdown.value = autoRefreshIntervalSeconds.value
      await refreshAccountsIncrementally()
      return
    }

    autoRefreshCountdown.value -= 1
  },
  1000,
  { immediate: false }
)

// Antigravity 订阅等级辅助函数
function getAntigravityTierFromRow(row: any): string | null {
  if (row.platform !== 'antigravity') return null
  const extra = row.extra as Record<string, unknown> | undefined
  if (!extra) return null
  const lca = extra.load_code_assist as Record<string, unknown> | undefined
  if (!lca) return null
  const paid = lca.paidTier as Record<string, unknown> | undefined
  if (paid && typeof paid.id === 'string') return paid.id
  const current = lca.currentTier as Record<string, unknown> | undefined
  if (current && typeof current.id === 'string') return current.id
  return null
}

function getAntigravityTierLabel(row: any): string | null {
  const tier = getAntigravityTierFromRow(row)
  switch (tier) {
    case 'free-tier': return t('admin.accounts.tier.free')
    case 'g1-pro-tier': return t('admin.accounts.tier.pro')
    case 'g1-ultra-tier': return t('admin.accounts.tier.ultra')
    default: return null
  }
}

type OpenAICompactBadgeState = 'active' | 'blocked' | 'auto'

function getOpenAICompactState(row: any, native = false): OpenAICompactBadgeState | null {
  if (row.platform !== 'openai' || (row.type !== 'oauth' && row.type !== 'apikey')) return null
  const extra = row.extra as Record<string, unknown> | undefined
  return resolveOpenAICompactState(extra, native)
}

function getOpenAICompactMeta(row: any, native = false): { label: string; className: string; dotClass: string } | null {
  const state = getOpenAICompactState(row, native)
  if (!state) return null
  switch (state) {
    case 'active':
      return {
        label: t('admin.accounts.openai.compactSupported'),
        className: 'text-emerald-600 dark:text-emerald-300',
        dotClass: 'bg-emerald-500 shadow-[0_0_0_2px_rgba(16,185,129,0.14)]'
      }
    case 'blocked':
      return {
        label: t('admin.accounts.openai.compactUnsupported'),
        className: 'text-rose-600 dark:text-rose-300',
        dotClass: 'bg-rose-500 shadow-[0_0_0_2px_rgba(244,63,94,0.14)]'
      }
    case 'auto':
      return {
        label: t('admin.accounts.openai.compactAuto'),
        className: 'text-slate-500 dark:text-slate-400',
        dotClass: 'bg-slate-300 dark:bg-slate-500'
      }
  }
}

function getOpenAICompactTitle(row: any, native = false): string {
  const extra = row.extra as Record<string, unknown> | undefined
  const checkedAt = extra?.[native ? 'openai_native_compact_checked_at' : 'openai_compact_checked_at']
  const label = getOpenAICompactMeta(row, native)?.label || ''
  if (typeof checkedAt !== 'string' || !checkedAt) return label
  return `${label} | ${t('admin.accounts.openai.compactLastChecked')}: ${formatDateTime(new Date(checkedAt))}`
}

function grokMediaEligibilityMeta(row: Account) {
  const state = resolveGrokMediaEligibility(row)
  if (!state) return null
  switch (state) {
    case 'forced_enabled':
      return {
        label: t('admin.accounts.grokMediaEligibility.badgeForcedEnabled'),
        title: t('admin.accounts.grokMediaEligibility.forcedEnabledHint'),
        className: 'bg-blue-100 text-blue-700 dark:bg-blue-900/30 dark:text-blue-300'
      }
    case 'forced_disabled':
      return {
        label: t('admin.accounts.grokMediaEligibility.badgeForcedDisabled'),
        title: t('admin.accounts.grokMediaEligibility.forcedDisabledHint'),
        className: 'bg-gray-200 text-gray-700 dark:bg-dark-700 dark:text-gray-200'
      }
    case 'observed_forbidden':
      return {
        label: t('admin.accounts.grokMediaEligibility.badgeObservedForbidden'),
        title: t('admin.accounts.grokMediaEligibility.observedForbiddenHint'),
        className: 'bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300'
      }
    default:
      return {
        label: t('admin.accounts.grokMediaEligibility.badgeAutomatic'),
        title: t('admin.accounts.grokMediaEligibility.automaticHint'),
        className: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
      }
  }
}

function getAntigravityTierClass(row: any): string {
  const tier = getAntigravityTierFromRow(row)
  switch (tier) {
    case 'free-tier': return 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
    case 'g1-pro-tier': return 'bg-blue-100 text-blue-600 dark:bg-blue-900/40 dark:text-blue-300'
    case 'g1-ultra-tier': return 'bg-purple-100 text-purple-600 dark:bg-purple-900/40 dark:text-purple-300'
    default: return ''
  }
}

// All available columns
const allColumns = computed(() => {
  const c = [
    { key: 'select', label: '', sortable: false },
    { key: 'name', label: t('admin.accounts.columns.name'), sortable: true },
    { key: 'id', label: t('admin.accounts.columns.id'), sortable: true },
    { key: 'platform_type', label: t('admin.accounts.columns.platformType'), sortable: false },
    { key: 'capacity', label: t('admin.accounts.columns.capacity'), sortable: false },
    { key: 'prompt_cache_boost', label: t('admin.accounts.columns.promptCacheBoost'), sortable: false },
    { key: 'status', label: t('admin.accounts.columns.status'), sortable: true },
    { key: 'schedulable', label: t('admin.accounts.columns.schedulable'), sortable: true },
    { key: 'today_stats', label: t('admin.accounts.columns.todayStats'), sortable: false }
  ]
  if (!authStore.isSimpleMode) {
    c.push({ key: 'groups', label: t('admin.accounts.columns.groups'), sortable: false })
  }
  c.push(
    { key: 'usage', label: t('admin.accounts.columns.usageWindows'), sortable: false },
    { key: 'proxy', label: t('admin.accounts.columns.proxy'), sortable: false },
    { key: 'priority', label: t('admin.accounts.columns.priority'), sortable: true },
    { key: 'rate_multiplier', label: t('admin.accounts.columns.billingRateMultiplier'), sortable: true },
    { key: 'upstream_billing_rate', label: t('admin.accounts.columns.upstreamBillingRate'), sortable: false },
    { key: 'last_used_at', label: t('admin.accounts.columns.lastUsed'), sortable: true },
    { key: 'created_at', label: t('admin.accounts.columns.createdAt'), sortable: true },
    { key: 'expires_at', label: t('admin.accounts.columns.expiresAt'), sortable: true },
    { key: 'notes', label: t('admin.accounts.columns.notes'), sortable: false },
    { key: 'actions', label: t('admin.accounts.columns.actions'), sortable: false }
  )
  return c
})

// Columns that can be toggled (exclude select, name, and actions)
const toggleableColumns = computed(() =>
  allColumns.value.filter(col => col.key !== 'select' && col.key !== 'name' && col.key !== 'actions')
)

// Filtered columns based on visibility
const cols = computed(() =>
  allColumns.value.filter(col =>
    col.key === 'select' || col.key === 'name' || col.key === 'actions' || !hiddenColumns.has(col.key)
  )
)

const isOpenAITextPoolAccount = (account: Account) => {
  return account.platform === 'openai' && isPoolModeAccount(account) && !isImagePoolModeAccount(account)
}

const isAnthropicCacheControlAccount = (account: Account) => {
  if (account.platform !== 'anthropic') return false
  if (account.type === 'oauth' || account.type === 'setup-token') return true
  return account.type === 'apikey' && isPoolModeAccount(account)
}

const isPromptCacheBoostAccount = (account: Account) => {
  if (account.platform === 'openai') {
    if (account.type === 'oauth') return true
    return isOpenAITextPoolAccount(account)
  }
  return isAnthropicCacheControlAccount(account)
}

const isUpstreamStrongIsolationAccount = (account: Account) => {
  if (account.platform === 'openai') {
    if (account.type === 'oauth') return true
    return isOpenAITextPoolAccount(account)
  }
  return isAnthropicCacheControlAccount(account)
}

const promptCacheBoostEnabledForAccount = (account: Account) => {
  if (account.platform === 'anthropic') {
    return account.credentials?.anthropic_cache_boost_enabled === true
  }
  return account.credentials?.prompt_cache_boost_enabled === true
}

const upstreamStrongIsolationEnabledForAccount = (account: Account) => {
  if (account.platform === 'anthropic') {
    return account.credentials?.anthropic_upstream_strong_isolation_enabled === true
  }
  return account.credentials?.upstream_strong_isolation_enabled === true
}

const promptCacheBoostEnabledHintKey = (account: Account) =>
  account.platform === 'anthropic'
    ? 'admin.accounts.anthropicCacheBoostEnabledHint'
    : 'admin.accounts.promptCacheBoostEnabledHint'

const promptCacheBoostDisabledHintKey = (account: Account) =>
  account.platform === 'anthropic'
    ? 'admin.accounts.anthropicCacheBoostDisabledHint'
    : 'admin.accounts.promptCacheBoostDisabledHint'

const upstreamStrongIsolationEnabledHintKey = (account: Account) =>
  account.platform === 'anthropic'
    ? 'admin.accounts.anthropicUpstreamStrongIsolationEnabledHint'
    : 'admin.accounts.upstreamStrongIsolationEnabledHint'

const upstreamStrongIsolationDisabledHintKey = (account: Account) =>
  account.platform === 'anthropic'
    ? 'admin.accounts.anthropicUpstreamStrongIsolationDisabledHint'
    : 'admin.accounts.upstreamStrongIsolationDisabledHint'

const promptCacheBoostMeta = (account: Account) => {
  if (!isPromptCacheBoostAccount(account)) {
    return {
      label: t('admin.accounts.promptCacheBoostNotApplicable'),
      title: t('admin.accounts.promptCacheBoostNotApplicableHint'),
      className: 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-gray-400'
    }
  }
  if (promptCacheBoostEnabledForAccount(account)) {
    return {
      label: t('admin.accounts.promptCacheBoostEnabled'),
      title: t(promptCacheBoostEnabledHintKey(account)),
      className: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
    }
  }
  return {
    label: t('admin.accounts.promptCacheBoostDisabled'),
    title: t(promptCacheBoostDisabledHintKey(account)),
    className: 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
  }
}

const upstreamStrongIsolationMeta = (account: Account) => {
  if (!isUpstreamStrongIsolationAccount(account)) {
    return {
      label: t('admin.accounts.upstreamStrongIsolationNotApplicable'),
      title: t('admin.accounts.upstreamStrongIsolationNotApplicableHint'),
      className: 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-gray-400'
    }
  }
  if (upstreamStrongIsolationEnabledForAccount(account)) {
    return {
      label: t('admin.accounts.upstreamStrongIsolationEnabled'),
      title: t(upstreamStrongIsolationEnabledHintKey(account)),
      className: 'bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300'
    }
  }
  return {
    label: t('admin.accounts.upstreamStrongIsolationDisabled'),
    title: t(upstreamStrongIsolationDisabledHintKey(account)),
    className: 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
  }
}

const handleEdit = (a: Account, readUpstreamGroup = false) => {
  readUpstreamGroupOnEdit.value = readUpstreamGroup
  warmAccountEditorChunks()
  edAcc.value = a
  showEdit.value = true
  void refreshProxyCounts()
}
let proxyCountsRequest = 0
let latestProxyCounts = 0
const refreshProxyCounts = async () => {
  const request = ++proxyCountsRequest
  try {
    const result = await adminAPI.proxies.getAllWithCount()
    if (!disposed && Array.isArray(result) && request > latestProxyCounts) {
      latestProxyCounts = request
      proxies.value = result
    }
  } catch {
    // The regular proxy list remains available when counts cannot be loaded.
  }
}
const openCreateAccount = () => {
  warmAccountEditorChunks()
  showCreate.value = true
  void refreshProxyCounts()
}
const openMenu = (a: Account, e: MouseEvent) => {
  warmAccountRowActionChunks()
  menu.acc = a

  const target = e.currentTarget as HTMLElement
  if (target) {
    const rect = target.getBoundingClientRect()
    const menuWidth = 200
    const menuHeight = 240
    const padding = 8
    const viewportWidth = window.innerWidth
    const viewportHeight = window.innerHeight

    let left: number
    let top: number

    if (viewportWidth < 768) {
      // 居中显示,水平位置
      left = Math.max(padding, Math.min(
        rect.left + rect.width / 2 - menuWidth / 2,
        viewportWidth - menuWidth - padding
      ))

      // 优先显示在按钮下方
      top = rect.bottom + 4

      // 如果下方空间不够,显示在上方
      if (top + menuHeight > viewportHeight - padding) {
        top = rect.top - menuHeight - 4
        // 如果上方也不够,就贴在视口顶部
        if (top < padding) {
          top = padding
        }
      }
    } else {
      left = Math.max(padding, Math.min(
        e.clientX - menuWidth,
        viewportWidth - menuWidth - padding
      ))
      top = e.clientY
      if (top + menuHeight > viewportHeight - padding) {
        top = viewportHeight - menuHeight - padding
      }
    }

    menu.pos = { top, left }
  } else {
    menu.pos = { top: e.clientY, left: e.clientX - 200 }
  }

  menu.show = true
}
const toggleSelectAllVisible = (event: Event) => {
  const target = event.target as HTMLInputElement
  invalidateAllResultsSelection()
  toggleVisible(target.checked)
}
const handleBulkDelete = async () => {
  const accountIds = [...selIds.value]
  if (accountIds.length === 0) return
  if (!confirm(t('admin.accounts.bulkDeleteConfirm', { count: accountIds.length }))) return

  try {
    const result = await adminAPI.accounts.batchDelete(accountIds)
    if (result.failed > 0) {
      appStore.showError(t('admin.accounts.bulkActions.partialSuccess', {
        success: result.success,
        failed: result.failed
      }))
      if (result.errors?.length) {
        const details = result.errors
          .map(item => `#${item.account_id}: ${item.error}`)
          .join('; ')
        appStore.showError(t('admin.accounts.bulkActions.deleteFailureDetails', { details }), 10000)
      }
      setSelectedIds(result.failed_ids?.length ? result.failed_ids : accountIds)
    } else {
      appStore.showSuccess(t('admin.accounts.bulkActions.deleteSuccess', { count: result.success }))
      clearSelection()
    }
    await reload()
  } catch (error) {
    console.error('Failed to bulk delete accounts:', error)
    appStore.showError(t('admin.accounts.bulkDeleteFailed'))
  }
}
const handleBulkResetStatus = async () => {
  if (!confirm(t('common.confirm'))) return
  try {
    const result = await adminAPI.accounts.batchClearError(selIds.value)
    if (result.failed > 0) {
      appStore.showError(t('admin.accounts.bulkActions.partialSuccess', { success: result.success, failed: result.failed }))
    } else {
      appStore.showSuccess(t('admin.accounts.bulkActions.resetStatusSuccess', { count: result.success }))
      clearSelection()
    }
    reload()
  } catch (error) {
    console.error('Failed to bulk reset status:', error)
    appStore.showError(String(error))
  }
}
const handleBulkRefreshToken = async () => {
  if (!confirm(t('common.confirm'))) return
  try {
    const result = await adminAPI.accounts.batchRefresh(selIds.value)
    if (result.failed > 0) {
      appStore.showError(t('admin.accounts.bulkActions.partialSuccess', { success: result.success, failed: result.failed }))
    } else {
      appStore.showSuccess(t('admin.accounts.bulkActions.refreshTokenSuccess', { count: result.success }))
      clearSelection()
    }
    reload()
  } catch (error) {
    console.error('Failed to bulk refresh token:', error)
    appStore.showError(String(error))
  }
}
const updateSchedulableInList = (accountIds: number[], schedulable: boolean) => {
  if (accountIds.length === 0) return
  const idSet = new Set(accountIds)
  accounts.value = accounts.value.map((account) => {
    if (!idSet.has(account.id)) return account
    const updated = { ...account, schedulable }
    if (!schedulable) {
      poolSoftCooldownDisplayState.delete(`openai:${account.id}`)
      poolSoftCooldownDisplayState.delete(`anthropic:${account.id}`)
      updated.openai_pool_soft_cooldown_until = null
      updated.openai_pool_soft_cooldown_due = false
      updated.openai_pool_soft_cooldown_status_code = undefined
      updated.openai_pool_soft_cooldown_reason = undefined
      updated.openai_pool_soft_cooldown_probe_model = undefined
      updated.openai_pool_soft_cooldown_probe_kind = undefined
      updated.openai_pool_soft_cooldown_source = undefined
      updated.openai_pool_last_probe_status_code = undefined
      updated.openai_pool_last_probe_reason = undefined
      updated.openai_pool_recovery_probe_in_flight = false
      updated.anthropic_pool_soft_cooldown_until = null
      updated.anthropic_pool_soft_cooldown_due = false
      updated.anthropic_pool_soft_cooldown_status_code = undefined
      updated.anthropic_pool_soft_cooldown_reason = undefined
      updated.anthropic_pool_soft_cooldown_probe_model = undefined
      updated.anthropic_pool_soft_cooldown_probe_kind = undefined
      updated.anthropic_pool_soft_cooldown_source = undefined
      updated.anthropic_pool_last_probe_status_code = undefined
      updated.anthropic_pool_last_probe_reason = undefined
      updated.anthropic_pool_recovery_probe_in_flight = false
      updated.non_openai_pool_soft_cooldown_until = null
      updated.non_openai_pool_soft_cooldown_due = false
      updated.non_openai_pool_soft_cooldown_status_code = undefined
      updated.non_openai_pool_soft_cooldown_reason = undefined
      updated.non_openai_pool_soft_cooldown_probe_model = undefined
      updated.non_openai_pool_soft_cooldown_probe_kind = undefined
      updated.non_openai_pool_soft_cooldown_source = undefined
      updated.non_openai_pool_last_probe_status_code = undefined
      updated.non_openai_pool_last_probe_reason = undefined
      updated.non_openai_pool_recovery_probe_in_flight = false
    }
    syncAccountRefs(updated)
    return updated
  })
}
const normalizeBulkSchedulableResult = (
  result: {
    success?: number
    failed?: number
    success_ids?: number[]
    failed_ids?: number[]
    results?: Array<{ account_id: number; success: boolean }>
  },
  accountIds: number[]
) => {
  const responseSuccessIds = Array.isArray(result.success_ids) ? result.success_ids : []
  const responseFailedIds = Array.isArray(result.failed_ids) ? result.failed_ids : []
  if (responseSuccessIds.length > 0 || responseFailedIds.length > 0) {
    return {
      successIds: responseSuccessIds,
      failedIds: responseFailedIds,
      successCount: typeof result.success === 'number' ? result.success : responseSuccessIds.length,
      failedCount: typeof result.failed === 'number' ? result.failed : responseFailedIds.length,
      hasIds: true,
      hasCounts: true
    }
  }

  const results = Array.isArray(result.results) ? result.results : []
  if (results.length > 0) {
    const successIds = results.filter(item => item.success).map(item => item.account_id)
    const failedIds = results.filter(item => !item.success).map(item => item.account_id)
    return {
      successIds,
      failedIds,
      successCount: typeof result.success === 'number' ? result.success : successIds.length,
      failedCount: typeof result.failed === 'number' ? result.failed : failedIds.length,
      hasIds: true,
      hasCounts: true
    }
  }

  const hasExplicitCounts = typeof result.success === 'number' || typeof result.failed === 'number'
  const successCount = typeof result.success === 'number' ? result.success : 0
  const failedCount = typeof result.failed === 'number' ? result.failed : 0
  if (hasExplicitCounts && failedCount === 0 && successCount === accountIds.length && accountIds.length > 0) {
    return {
      successIds: accountIds,
      failedIds: [],
      successCount,
      failedCount,
      hasIds: true,
      hasCounts: true
    }
  }

  return {
    successIds: [],
    failedIds: [],
    successCount,
    failedCount,
    hasIds: false,
    hasCounts: hasExplicitCounts
  }
}
const handleBulkToggleSchedulable = async (schedulable: boolean) => {
  const accountIds = [...selIds.value]
  try {
    const result = await adminAPI.accounts.bulkUpdate(accountIds, { schedulable })
    const { successIds, failedIds, successCount, failedCount, hasIds, hasCounts } = normalizeBulkSchedulableResult(result, accountIds)
    if (!hasIds && !hasCounts) {
      appStore.showError(t('admin.accounts.bulkSchedulableResultUnknown'))
      setSelectedIds(accountIds)
      load().catch((error) => {
        console.error('Failed to refresh accounts:', error)
      })
      return
    }
    if (successIds.length > 0) {
      updateSchedulableInList(successIds, schedulable)
    }
    if (successCount > 0 && failedCount === 0) {
      const message = schedulable
        ? t('admin.accounts.bulkSchedulableEnabled', { count: successCount })
        : t('admin.accounts.bulkSchedulableDisabled', { count: successCount })
      appStore.showSuccess(message)
    }
    if (failedCount > 0) {
      const message = hasCounts || hasIds
        ? t('admin.accounts.bulkSchedulablePartial', { success: successCount, failed: failedCount })
        : t('admin.accounts.bulkSchedulableResultUnknown')
      appStore.showError(message)
      setSelectedIds(failedIds.length > 0 ? failedIds : accountIds)
    } else {
      if (hasIds) clearSelection()
      else setSelectedIds(accountIds)
    }
  } catch (error) {
    console.error('Failed to bulk toggle schedulable:', error)
    appStore.showError(t('common.error'))
  }
}
const buildBulkEditFilterSnapshot = () => {
  const rawParams = toRaw(params) as Record<string, unknown>
  const sortOrder: AccountSortOrder = rawParams.sort_order === 'desc' ? 'desc' : 'asc'
  return normalizeAccountSelectionFilters({
    platform: typeof rawParams.platform === 'string' ? rawParams.platform : '',
    type: typeof rawParams.type === 'string' ? rawParams.type : '',
    status: typeof rawParams.status === 'string' ? rawParams.status : '',
    group: typeof rawParams.group === 'string' ? rawParams.group : '',
    search: typeof rawParams.search === 'string' ? rawParams.search : '',
    privacy_mode: typeof rawParams.privacy_mode === 'string' ? rawParams.privacy_mode : '',
    pool_mode: typeof rawParams.pool_mode === 'string' ? rawParams.pool_mode : '',
    sort_by: typeof rawParams.sort_by === 'string' ? rawParams.sort_by : '',
    sort_order: sortOrder
  })
}

const handleSelectAllResults = async () => {
  if (selectingAllResults.value || pagination.total === 0) return

  const requestVersion = ++selectionRequestVersion.value
  const filters = buildBulkEditFilterSnapshot()
  selectingAllResults.value = true
  try {
    const ids = await fetchAllAccountIds(
      (page, pageSize, requestFilters) => adminAPI.accounts.list(page, pageSize, requestFilters),
      filters
    )
    if (requestVersion !== selectionRequestVersion.value) return

    replaceSelectedIds(ids)
    selectedAllResultIDs.value = new Set(ids)
  } catch (error) {
    if (requestVersion !== selectionRequestVersion.value) return
    console.error('Failed to select all account results:', error)
    appStore.showError(t('admin.accounts.bulkActions.selectAllFailed'))
  } finally {
    if (requestVersion === selectionRequestVersion.value) {
      selectingAllResults.value = false
    }
  }
}

const collectSelectionMetadata = (rows: Account[]) => {
  const selectedPlatforms = Array.from(new Set(rows.map(account => account.platform)))
  const selectedTypes = Array.from(new Set(rows.map(account => account.type)))
  const selectedImagePoolModes = Array.from(new Set(
    rows
      .filter(account => account.platform === 'openai' && account.type === 'apikey')
      .map(account => (account.credentials as Record<string, unknown> | undefined)?.image_pool_mode === true)
  ))
  const selectedShadowModes = Array.from(new Set(rows.map(account => account.parent_account_id != null)))
  return { selectedPlatforms, selectedTypes, selectedImagePoolModes, selectedShadowModes }
}

const openBulkEditSelected = () => {
  warmAccountToolsChunks()
  bulkEditTarget.value = {
    mode: 'selected',
    accountIds: [...selIds.value],
    selectedPlatforms: [...selPlatforms.value],
    selectedTypes: [...selTypes.value],
    selectedImagePoolModes: [...selImagePoolModes.value],
    selectedShadowModes: [...selShadowModes.value]
  }
  showBulkEdit.value = true
}

const openBulkEditFiltered = async () => {
  warmAccountToolsChunks()
  const filters = buildBulkEditFilterSnapshot()
  const preview = await adminAPI.accounts.list(1, 100, filters)
  const { selectedPlatforms, selectedTypes, selectedImagePoolModes, selectedShadowModes } = collectSelectionMetadata(preview.items)
  bulkEditTarget.value = {
    mode: 'filtered',
    filters,
    previewCount: preview.total,
    selectedPlatforms,
    selectedTypes,
    selectedImagePoolModes,
    selectedShadowModes
  }
  showBulkEdit.value = true
}

const handleBulkUpdated = () => {
  showBulkEdit.value = false
  bulkEditTarget.value = null
  clearSelection()
  reload()
}
const handleDataImported = () => { showImportData.value = false; reload() }
const ACCOUNT_UNGROUPED_GROUP_QUERY_VALUE = 'ungrouped'
const ACCOUNT_PRIVACY_MODE_UNSET_QUERY_VALUE = '__unset__'
const buildAccountQueryFilters = () => ({
  platform: params.platform || '',
  type: params.type || '',
  status: params.status || '',
  group: params.group || '',
  privacy_mode: params.privacy_mode || '',
  pool_mode: params.pool_mode || '',
  search: params.search || '',
  sort_by: sortState.sort_by,
  sort_order: sortState.sort_order
})
const accountMatchesCurrentFilters = (account: Account) => {
  const filters = buildAccountQueryFilters()
  if (filters.platform && account.platform !== filters.platform) return false
  if (filters.type && account.type !== filters.type) return false
  if (filters.status) {
    const now = Date.now()
    const rateLimitResetAt = account.rate_limit_reset_at ? new Date(account.rate_limit_reset_at).getTime() : Number.NaN
    const isRateLimited = Number.isFinite(rateLimitResetAt) && rateLimitResetAt > now
    const tempUnschedUntil = account.temp_unschedulable_until ? new Date(account.temp_unschedulable_until).getTime() : Number.NaN
    const isTempUnschedulable = Number.isFinite(tempUnschedUntil) && tempUnschedUntil > now

    if (filters.status === 'active') {
      if (
        account.status !== 'active' ||
        isRateLimited ||
        isTempUnschedulable ||
        !account.schedulable
      ) return false
    } else if (filters.status === 'rate_limited') {
      if (account.status !== 'active' || !isRateLimited || isTempUnschedulable) return false
    } else if (filters.status === 'temp_unschedulable') {
      if (account.status !== 'active' || !isTempUnschedulable) return false
    } else if (filters.status === 'unschedulable') {
      if (account.status !== 'active' || account.schedulable || isRateLimited || isTempUnschedulable) return false
    } else if (account.status !== filters.status) {
      return false
    }
  }
  if (filters.group) {
    const groupIds = account.group_ids ?? account.groups?.map((group) => group.id) ?? []
    if (filters.group === ACCOUNT_UNGROUPED_GROUP_QUERY_VALUE) {
      if (groupIds.length > 0) return false
    } else if (!groupIds.includes(Number(filters.group))) {
      return false
    }
  }
  const privacyMode = typeof account.extra?.privacy_mode === 'string' ? account.extra.privacy_mode : ''
  if (filters.privacy_mode) {
    if (filters.privacy_mode === ACCOUNT_PRIVACY_MODE_UNSET_QUERY_VALUE) {
      if (privacyMode.trim() !== '') return false
    } else if (privacyMode !== filters.privacy_mode) {
      return false
    }
  }
  if (filters.pool_mode) {
    const isPoolMode = isPoolModeAccount(account)
    const isImagePoolMode = isImagePoolModeAccount(account)
    if (filters.pool_mode === 'non_pool') {
      if (isPoolMode) return false
    } else if (filters.pool_mode === 'pool') {
      if (!isPoolMode) return false
    } else if (filters.pool_mode === 'image_pool') {
      if (!isImagePoolMode) return false
    } else if (filters.pool_mode === 'text_pool') {
      if (!isPoolMode || isImagePoolMode) return false
    }
  }
  const search = String(filters.search || '').trim().toLowerCase()
  if (search && !account.name.toLowerCase().includes(search)) return false
  return true
}
const mergeRuntimeFields = (oldAccount: Account, updatedAccount: Account): Account => ({
  ...updatedAccount,
  current_concurrency: updatedAccount.current_concurrency ?? oldAccount.current_concurrency,
  current_window_cost: updatedAccount.current_window_cost ?? oldAccount.current_window_cost,
  active_sessions: updatedAccount.active_sessions ?? oldAccount.active_sessions
})

const syncPaginationAfterLocalRemoval = () => {
  const nextTotal = Math.max(0, pagination.total - 1)
  pagination.total = nextTotal
  pagination.pages = nextTotal > 0 ? Math.ceil(nextTotal / pagination.page_size) : 0

  const maxPage = Math.max(1, pagination.pages || 1)

  if (pagination.page > maxPage) {
    pagination.page = maxPage
  }
  // 行被本地移除后不立刻全量补页，改为提示用户手动同步。
  hasPendingListSync.value = nextTotal > 0
}

const patchAccountInList = (updatedAccount: Account) => {
  const index = accounts.value.findIndex(account => account.id === updatedAccount.id)
  if (index === -1) return
  const mergedAccount = mergeRuntimeFields(accounts.value[index], updatedAccount)
  if (!accountMatchesCurrentFilters(mergedAccount)) {
    accounts.value = accounts.value.filter(account => account.id !== mergedAccount.id)
    syncPaginationAfterLocalRemoval()
    removeSelectedAccounts([mergedAccount.id])
    if (menu.acc?.id === mergedAccount.id) {
      menu.show = false
      menu.acc = null
    }
    return
  }
  const nextAccounts = [...accounts.value]
  normalizeSoftCooldownDisplayAccount(mergedAccount)
  nextAccounts[index] = mergedAccount
  accounts.value = nextAccounts
  syncAccountRefs(mergedAccount)
}
const handleAccountUpdated = (updatedAccount: Account) => {
  patchAccountInList(updatedAccount)
  enterAutoRefreshSilentWindow()
}
const handleAccountPriorityUpdated = (id: number, priority: number) => {
  const current = accounts.value.find(account => account.id === id)
  if (current) handleAccountUpdated({ ...current, priority })
}
const handleProbeUpstreamBilling = async (account: Account) => {
  if (probingUpstreamBillingIDs.value.has(account.id)) return
  probingUpstreamBillingIDs.value = new Set(probingUpstreamBillingIDs.value).add(account.id)
  try {
    const result = await adminAPI.accounts.probeUpstreamBilling(account.id)
    if (!result.snapshot) {
      throw new Error(result.error || t('admin.accounts.upstreamBilling.probeFailed'))
    }
    const latestAccount = result.account || account
    patchAccountInList({
      ...latestAccount,
      extra: {
        ...(latestAccount.extra || {}),
        upstream_billing_probe: result.snapshot
      }
    })
  } catch (error: any) {
    appStore.showError(error?.response?.data?.message || error?.message || t('admin.accounts.upstreamBilling.probeFailed'))
  } finally {
    const next = new Set(probingUpstreamBillingIDs.value)
    next.delete(account.id)
    probingUpstreamBillingIDs.value = next
  }
}
const handleBulkProbeUpstreamBilling = async () => {
  if (bulkProbingUpstreamBilling.value) return
  const ids = selIds.value.filter(id => !probingUpstreamBillingIDs.value.has(id))
  if (!ids.length) {
    appStore.showInfo(t('admin.accounts.upstreamBilling.noEligibleAccounts'))
    return
  }
  if (ids.length > 20) {
    appStore.showError(t('admin.accounts.upstreamBilling.batchLimit'))
    return
  }
  bulkProbingUpstreamBilling.value = true
  probingUpstreamBillingIDs.value = new Set([...probingUpstreamBillingIDs.value, ...ids])
  try {
    const results = await adminAPI.accounts.probeUpstreamBillingBatch(ids)
    if (disposed) return
    let success = 0
    for (const { account_id, snapshot } of results) {
      if (!snapshot) continue
      if (snapshot.status === 'ok') success++
      const current = accounts.value.find(account => account.id === account_id)
      if (!current) continue
      const currentProbe = current.extra?.upstream_billing_probe
      if (currentProbe && Date.parse(currentProbe.last_attempt_at) > Date.parse(snapshot.last_attempt_at)) continue
      const rate = current.extra?.upstream_billing_probe_enabled === true && current.extra.upstream_billing_rate_sync_enabled === true
        ? snapshot.synced_rate_multiplier ?? current.rate_multiplier
        : current.rate_multiplier
      patchAccountInList({
        ...current,
        rate_multiplier: rate,
        extra: { ...current.extra, upstream_billing_probe: snapshot }
      })
    }
    if (success < ids.length) {
      appStore.showError(t('admin.accounts.upstreamBilling.batchPartial', { success, failed: ids.length - success }))
    } else {
      appStore.showSuccess(t('admin.accounts.upstreamBilling.batchCompleted', { count: success }))
    }
  } catch {
    if (!disposed) appStore.showError(t('admin.accounts.upstreamBilling.probeFailed'))
  } finally {
    const pending = new Set(probingUpstreamBillingIDs.value)
    for (const id of ids) pending.delete(id)
    probingUpstreamBillingIDs.value = pending
    bulkProbingUpstreamBilling.value = false
  }
}

const loadUpstreamBillingProbeSettings = async () => {
  try {
    const settings = await adminAPI.accounts.getUpstreamBillingProbeSettings()
    if (disposed) return
    Object.assign(upstreamBillingProbeSettings, settings)
  } catch (error) {
    console.error('Failed to load upstream billing probe settings:', error)
  }
}
const saveUpstreamBillingProbeSettings = async () => {
  if (upstreamBillingSettingsSaving.value) return
  upstreamBillingSettingsSaving.value = true
  try {
    const rawInterval = Number(upstreamBillingProbeSettings.interval_seconds)
    const normalizedInterval = Number.isFinite(rawInterval) ? Math.trunc(rawInterval) : 5
    const saved = await adminAPI.accounts.updateUpstreamBillingProbeSettings({
      enabled: upstreamBillingProbeSettings.enabled,
      interval_seconds: Math.min(36000, Math.max(1, normalizedInterval))
    })
    Object.assign(upstreamBillingProbeSettings, saved)
    appStore.showSuccess(t('admin.accounts.upstreamBilling.settingsSaved'))
  } catch (error: any) {
    appStore.showError(error?.response?.data?.message || t('admin.accounts.upstreamBilling.settingsFailed'))
  } finally {
    upstreamBillingSettingsSaving.value = false
  }
}
const formatExportTimestamp = () => {
  const now = new Date()
  const pad2 = (value: number) => String(value).padStart(2, '0')
  return `${now.getFullYear()}${pad2(now.getMonth() + 1)}${pad2(now.getDate())}${pad2(now.getHours())}${pad2(now.getMinutes())}${pad2(now.getSeconds())}`
}
const openExportDataDialog = () => {
  includeProxyOnExport.value = true
  showExportDataDialog.value = true
}
const handleExportData = async () => {
  if (exportingData.value) return
  exportingData.value = true
  try {
    const dataPayload = await exportStepUp.run(() => adminAPI.accounts.exportData(
      selIds.value.length > 0
        ? { ids: selIds.value, includeProxies: includeProxyOnExport.value }
        : {
            includeProxies: includeProxyOnExport.value,
            filters: buildAccountQueryFilters()
          }
    ))
    const timestamp = formatExportTimestamp()
    const filename = `sub2api-account-${timestamp}.json`
    const blob = new Blob([JSON.stringify(dataPayload, null, 2)], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = filename
    link.click()
    URL.revokeObjectURL(url)
    appStore.showSuccess(t('admin.accounts.dataExported'))
  } catch (error: any) {
    if (isStepUpCancelled(error)) return
    if (isStepUpBlocked(error)) {
	  appStore.showError(stepUpBlockReason(error) === 'STEP_UP_ADMIN_API_KEY_FORBIDDEN' ? t('stepUp.adminApiKeyForbidden') : t('stepUp.notEnabled'))
	  return
	}
	appStore.showError(error?.message || t('admin.accounts.dataExportFailed'))
  } finally {
    exportingData.value = false
    showExportDataDialog.value = false
  }
}
const closeTestModal = () => { showTest.value = false; testingAcc.value = null }
const closeStatsModal = () => { showStats.value = false; statsAcc.value = null }
const closeReAuthModal = () => { showReAuth.value = false; reAuthAcc.value = null }
const handleTest = (a: Account) => { warmAccountRowActionChunks(); testingAcc.value = a; showTest.value = true }
const handleViewStats = (a: Account) => { warmAccountRowActionChunks(); statsAcc.value = a; showStats.value = true }
let scheduleRequest: AbortController | undefined
const scheduleModelsLoading = ref(false)
const scheduleModelsFailed = ref(false)
const handleSchedule = async (a: Account) => {
  scheduleRequest?.abort()
  const request = new AbortController()
  scheduleRequest = request
  const current = () => scheduleRequest === request && showSchedulePanel.value && scheduleAcc.value?.id === a.id
  scheduleModelsLoading.value = true
  scheduleModelsFailed.value = false
  warmAccountRowActionChunks()
  scheduleAcc.value = a
  scheduleModelOptions.value = []
  showSchedulePanel.value = true
  try {
    const models = await adminAPI.accounts.getAvailableModels(a.id, { signal: request.signal })
    if (!current()) return
    scheduleModelOptions.value = models.map((m: ClaudeModel) => ({ value: m.id, label: m.display_name || m.id }))
  } catch {
    if (current()) scheduleModelsFailed.value = true
  } finally {
    if (current()) scheduleModelsLoading.value = false
  }
}
const closeSchedulePanel = () => {
  scheduleRequest?.abort()
  scheduleRequest = undefined
  showSchedulePanel.value = false
  scheduleAcc.value = null
  scheduleModelOptions.value = []
}
const handleReAuth = (a: Account) => { warmAccountRowActionChunks(); reAuthAcc.value = a; showReAuth.value = true }
const duplicatingAccountIDs = ref(new Set<number>())
const handleDuplicateAccount = async (a: Account) => {
  if (duplicatingAccountIDs.value.has(a.id)) return
  duplicatingAccountIDs.value.add(a.id)
  try {
    const copy = await adminAPI.accounts.duplicate(a.id)
    appStore.showSuccess(t('admin.accounts.duplicateSuccess', { name: copy.name }))
    reload()
  } catch (error: any) {
    appStore.showError(error?.response?.data?.message || error?.message || t('admin.accounts.duplicateFailed'))
  } finally {
    duplicatingAccountIDs.value.delete(a.id)
  }
}
const handleRefresh = async (a: Account) => {
  try {
    const result = await adminAPI.accounts.refreshCredentials(a.id)
    patchAccountInList(result.account)
    if (result.warning === 'missing_project_id_temporary') {
      appStore.showWarning(t('admin.accounts.refreshProjectPending'))
    }
    enterAutoRefreshSilentWindow()
  } catch (error) {
    console.error('Failed to refresh credentials:', error)
  }
}
const handleRecoverState = async (a: Account) => {
  try {
    const updated = await adminAPI.accounts.recoverState(a.id)
    patchAccountInList(updated)
    enterAutoRefreshSilentWindow()
    appStore.showSuccess(t('admin.accounts.recoverStateSuccess'))
  } catch (error: any) {
    console.error('Failed to recover account state:', error)
    appStore.showError(error?.message || t('admin.accounts.recoverStateFailed'))
  }
}
const handleRevertProxyFallback = async (a: Account) => {
  try {
    const updated = await adminAPI.accounts.revertProxyFallback(a.id)
    patchAccountInList(updated)
    enterAutoRefreshSilentWindow()
    appStore.showSuccess(t('admin.accounts.revertProxyFallbackSuccess'))
  } catch (error: any) {
    console.error('Failed to revert proxy fallback:', error)
    appStore.showError(error?.message || t('admin.accounts.revertProxyFallbackFailed'))
  }
}
const handleResetQuota = async (a: Account) => {
  try {
    const updated = await adminAPI.accounts.resetAccountQuota(a.id)
    patchAccountInList(updated)
    enterAutoRefreshSilentWindow()
    appStore.showSuccess(t('common.success'))
  } catch (error) {
    console.error('Failed to reset quota:', error)
  }
}
const handleSetPrivacy = async (a: Account) => {
  try {
    const updated = await adminAPI.accounts.setPrivacy(a.id)
    patchAccountInList(updated)
    enterAutoRefreshSilentWindow()
    appStore.showSuccess(t('common.success'))
  } catch (error: any) {
    console.error('Failed to set privacy:', error)
    appStore.showError(error?.response?.data?.message || t('admin.accounts.privacyFailed'))
  }
}
const handleCreateSparkShadow = (a: Account) => {
  creatingShadowAcc.value = a
  showCreateShadowDialog.value = true
}
const closeCreateSparkShadowDialog = () => {
  showCreateShadowDialog.value = false
  creatingShadowAcc.value = null
}
const confirmCreateSparkShadow = async () => {
  const account = creatingShadowAcc.value
  if (!account) return
  try {
    await adminAPI.accounts.createSparkShadow(account.id, { name: `${account.name} (Spark)` })
    closeCreateSparkShadowDialog()
    appStore.showSuccess(t('admin.accounts.createSparkShadowSuccess'))
    await reload()
  } catch (error: any) {
    console.error('Failed to create spark shadow account:', error)
    appStore.showError(error?.response?.data?.message || t('admin.accounts.createSparkShadowFailed'))
  }
}
const handleDelete = (a: Account) => { deletingAcc.value = a; showDeleteDialog.value = true }
const confirmDelete = async () => { if(!deletingAcc.value) return; try { await adminAPI.accounts.delete(deletingAcc.value.id); showDeleteDialog.value = false; deletingAcc.value = null; reload() } catch (error) { console.error('Failed to delete account:', error) } }
const handleToggleSchedulable = async (a: Account) => {
  const nextSchedulable = !a.schedulable
  togglingSchedulable.value = a.id
  try {
    const updated = await adminAPI.accounts.setSchedulable(a.id, nextSchedulable)
    if (updated) {
      patchAccountInList(updated)
    } else {
      updateSchedulableInList([a.id], nextSchedulable)
    }
    enterAutoRefreshSilentWindow()
  } catch (error) {
    console.error('Failed to toggle schedulable:', error)
    appStore.showError(t('admin.accounts.failedToToggleSchedulable'))
  } finally {
    togglingSchedulable.value = null
  }
}
const handleShowTempUnsched = (a: Account) => { tempUnschedAcc.value = a; showTempUnsched.value = true }
const handleTempUnschedReset = async (updated: Account) => {
  showTempUnsched.value = false
  tempUnschedAcc.value = null
  patchAccountInList(updated)
  enterAutoRefreshSilentWindow()
}
const formatExpiresAt = (value: number | null) => {
  if (!value) return '-'
  return formatDateTime(
    new Date(value * 1000),
    {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false
    },
    'sv-SE'
  )
}
const isExpired = (value: number | null) => {
  if (!value) return false
  return value * 1000 <= Date.now()
}

// 滚动时关闭操作菜单（不关闭列设置下拉菜单）
const handleScroll = () => {
  menu.show = false
}

// 点击外部关闭顶部下拉菜单
const handleClickOutside = (event: MouseEvent) => {
  const target = event.target as HTMLElement
  if (accountToolsDropdownRef.value && !accountToolsDropdownRef.value.contains(target)) {
    showAccountToolsDropdown.value = false
  }
  if (autoRefreshDropdownRef.value && !autoRefreshDropdownRef.value.contains(target)) {
    showAutoRefreshDropdown.value = false
  }
}

onMounted(async () => {
  const references = Promise.all([adminAPI.proxies.getAll(), adminAPI.groups.getAll()])
    .then(([p, g]) => {
      if (disposed) return
      if (latestProxyCounts === 0) proxies.value = p
      groups.value = g
    })
    .catch(error => console.error('Failed to load proxies/groups:', error))
  await Promise.all([loadPoolSoftCooldownSettings(), loadUpstreamBillingProbeSettings()])
  if (disposed) return
  void load().catch(error => { if (!disposed) console.error('Failed to load accounts:', error) })
  resumeUiTicker()
  resumeOpenAIPoolRecoveryRefresh()
  await references
  if (disposed) return
  window.addEventListener('scroll', handleScroll, true)
  document.addEventListener('click', handleClickOutside)

  if (autoRefreshEnabled.value) {
    autoRefreshCountdown.value = autoRefreshIntervalSeconds.value
    resumeAutoRefresh()
  } else {
    pauseAutoRefresh()
  }

  warmAccountEditorChunksWhenIdle()
})

onUnmounted(() => {
  closeSchedulePanel()
  disposed = true
  resetAutoRefreshCache()
  cancelAccountEditorChunkWarmup()
  window.removeEventListener('scroll', handleScroll, true)
  document.removeEventListener('click', handleClickOutside)
  pauseUiTicker()
  pauseOpenAIPoolRecoveryRefresh()
  pauseAutoRefresh()
})
</script>

<style scoped>
.account-tools-menu-item {
  @apply flex w-full items-center gap-3 rounded-md px-3 py-2 text-sm text-gray-700 transition-colors hover:bg-gray-100 dark:text-gray-200 dark:hover:bg-dark-700;
}

.account-tools-menu-icon {
  @apply inline-flex h-8 w-8 flex-shrink-0 items-center justify-center rounded-md;
}

</style>
