<template>
  <section class="rounded-2xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-600 dark:bg-dark-800/50">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div class="min-w-0">
        <h4 class="text-sm font-semibold text-gray-900 dark:text-gray-100">{{ t('admin.accounts.grokCatalog.title') }}</h4>
        <p class="mt-1 text-xs leading-relaxed text-gray-500 dark:text-gray-400">{{ t('admin.accounts.grokCatalog.hint') }}</p>
        <p v-if="draftChanged" class="mt-1 text-xs leading-relaxed text-amber-700 dark:text-amber-300">{{ t('admin.accounts.grokCatalog.draft') }}</p>
      </div>
      <div class="flex flex-wrap gap-2">
        <button type="button" class="btn btn-secondary shrink-0 text-xs" :disabled="loading" @click="load()">{{ t(loading ? 'common.loading' : 'admin.accounts.grokCatalog.inspect') }}</button>
        <button type="button" class="btn btn-secondary shrink-0 text-xs" :disabled="loading" @click="load(true)">{{ t('admin.accounts.syncUpstreamModels') }}</button>
        <button v-if="loading" type="button" class="btn btn-secondary text-xs" @click="invalidate">{{ t('common.cancel') }}</button>
      </div>
    </div>
    <p v-if="error" role="alert" class="mt-3 break-words text-xs text-red-600 dark:text-red-400">{{ error }}</p>
    <div v-if="data" class="mt-4 space-y-3" aria-live="polite">
      <div class="flex flex-wrap gap-x-5 gap-y-2 rounded-xl bg-white p-3 text-xs dark:bg-dark-900">
        <span class="font-medium text-gray-800 dark:text-gray-200">{{ t(`admin.accounts.grokCatalog.${data.status}`) }}</span>
        <span v-if="data.catalog_count" class="text-gray-500 dark:text-gray-400">{{ t('admin.accounts.grokCatalog.count', { count: data.catalog_count }) }}</span>
        <span v-if="validDate(data.attempted_at)" class="text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.grokCatalog.lastAttempt', { time: new Date(data.attempted_at).toLocaleString() }) }}
        </span>
        <span v-if="data.succeeded_at && validDate(data.succeeded_at)" class="text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.grokCatalog.lastSuccess', { time: new Date(data.succeeded_at).toLocaleString() }) }}
        </span>
      </div>
      <details v-if="data.catalog_models?.length" class="rounded-xl border border-gray-200 p-3 dark:border-dark-600">
        <summary class="cursor-pointer text-xs font-medium text-gray-700 dark:text-gray-300">
          {{ t(data.catalog_count ? 'admin.accounts.grokCatalog.upstreamList' : 'admin.accounts.grokCatalog.historicalList', { count: data.catalog_models.length }) }}
        </summary>
        <ul class="mt-3 grid max-h-52 gap-1.5 overflow-y-auto text-xs sm:grid-cols-2">
          <li v-for="id in data.catalog_models" :key="id" class="min-w-0 break-all rounded-md bg-white px-2 py-1 font-mono text-gray-700 dark:bg-dark-900 dark:text-gray-300">{{ id }}</li>
        </ul>
      </details>
      <details v-if="data.models.length" class="rounded-xl border border-gray-200 p-3 dark:border-dark-600">
        <summary class="cursor-pointer text-xs font-medium text-gray-700 focus-visible:outline-blue-500 dark:text-gray-300">{{ t('admin.accounts.grokCatalog.details', { count: data.models.length }) }}</summary>
        <ul class="mt-3 divide-y divide-gray-100 dark:divide-dark-600">
          <li v-for="model in data.models" :key="model.model" class="flex flex-wrap items-center justify-between gap-2 py-2 text-xs">
            <div class="flex min-w-0 flex-wrap items-baseline gap-x-1.5 break-all text-gray-700 dark:text-gray-300">
              <code>{{ model.model }}</code>
              <template v-if="model.target && model.target !== model.model">
                <span aria-hidden="true">→</span>
                <code>{{ model.target }}</code>
              </template>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <span class="rounded-md bg-gray-100 px-2 py-1 text-gray-600 dark:bg-dark-700 dark:text-gray-300">{{ t(`admin.accounts.grokCatalog.${model.status}`) }}</span>
              <button type="button" class="btn btn-secondary text-xs" :aria-label="t('admin.accounts.grokCatalog.copyModel', { model: model.model })" @click="copyToClipboard(model.model)">{{ t('common.copy') }}</button>
            </div>
          </li>
        </ul>
      </details>
    </div>
  </section>
</template>
<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getGrokModelDiagnostics, syncUpstreamModels, type GrokModelDiagnosticsResult } from '@/api/admin/accounts'
import { extractSafeApiErrorMessage, isApiRequestCancelled } from '@/utils/apiError'
import { useClipboard } from '@/composables/useClipboard'
const props = defineProps<{ accountId: number; active: boolean; draftChanged?: boolean }>()
const emit = defineEmits<{ synced: [models: string[]] }>()
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const data = ref<GrokModelDiagnosticsResult>()
const error = ref('')
const loading = ref(false)
const validDate = (value: string) => Number.isFinite(Date.parse(value)) && Date.parse(value) > 0
let generation = 0
let controller: AbortController | undefined
function invalidate() { generation++; controller?.abort(); controller = undefined; loading.value = false; data.value = undefined; error.value = '' }
watch(() => [props.accountId, props.active], invalidate, { flush: 'sync' })
onBeforeUnmount(invalidate)
async function load(sync = false) {
  if (!props.active || loading.value) return
  const current = ++generation
  const request = new AbortController()
  controller = request
  loading.value = true
  error.value = ''
  try {
    if (sync) {
      try {
        const catalog = await syncUpstreamModels(props.accountId, { signal: request.signal })
        if (current !== generation || request.signal.aborted) return
        emit('synced', catalog.models)
      } catch (err) {
        if (current !== generation || request.signal.aborted || isApiRequestCancelled(err)) return
        error.value = extractSafeApiErrorMessage(err, t('admin.accounts.syncUpstreamModelsFailed'))
      }
    }
    const result = await getGrokModelDiagnostics(props.accountId, request.signal)
    if (current === generation && !request.signal.aborted) data.value = result
  } catch (err) {
    if (current === generation && !request.signal.aborted && !isApiRequestCancelled(err)) error.value = extractSafeApiErrorMessage(err, t('admin.accounts.syncUpstreamModelsFailed'))
  } finally {
    if (current === generation) { loading.value = false; controller = undefined }
  }
}
</script>
