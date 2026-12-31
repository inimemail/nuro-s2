<template>
  <div class="mt-4 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between rounded-xl border border-gray-200 bg-gray-50 px-3.5 py-3 dark:border-dark-600 dark:bg-dark-800">
    <div class="min-w-0 flex-1">
      <div class="text-sm font-medium text-gray-800 dark:text-gray-100">{{ label('title') }}</div>
      <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ label('saved') }}</p>
    </div>
    <button type="button" class="btn btn-secondary btn-sm shrink-0" @click="open">{{ label('view') }}</button>
  </div>

  <BaseDialog :show="visible" :title="label('title')" :z-index="80" width="wide" trap-focus @close="close">
    <p class="mb-3 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ label('saved') }}</p>
    <div v-if="legacy" class="py-6 text-center text-sm">{{ label('legacy') }}</div>
    <template v-else>
      <div v-if="data" class="mb-4 grid grid-cols-3 gap-2">
        <div v-for="item in totals" :key="item.key" class="flex min-w-0 flex-col justify-between rounded-xl border border-gray-100 bg-gray-50 px-2.5 py-2.5 sm:px-4 dark:border-dark-600 dark:bg-dark-900/40">
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ label(item.key) }}</p>
          <div class="mt-1 break-all text-sm font-semibold tabular-nums sm:text-xl"
               :class="item.key === 'issues' && item.value ? 'text-amber-600 dark:text-amber-400' : 'text-gray-900 dark:text-white'">
            {{ item.value }}
          </div>
        </div>
      </div>
      <div role="status" aria-live="polite" class="mb-3 space-y-1 text-xs leading-5">
        <p v-if="failed" class="rounded-lg bg-red-50 px-3 py-2 text-red-700 dark:bg-red-900/20 dark:text-red-300">{{ label('failed') }}</p>
        <p v-else-if="busy || data?.refreshing" class="text-primary-600 dark:text-primary-400">{{ label('progress') }}</p>
        <p v-else-if="data?.updated" class="text-gray-500 dark:text-gray-400">{{ label('updated') }} {{ formatTime(data.updated) }}</p>
        <p v-if="data?.fallback" class="text-amber-600 dark:text-amber-400">{{ label('fallback') }}</p>
      </div>
      <div v-if="data" class="mb-3 flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
        <div class="inline-flex rounded-lg bg-gray-100 p-1 dark:bg-dark-900/60">
          <button v-for="tab in tabs" :key="tab" type="button"
                  class="flex-1 whitespace-nowrap rounded-md px-3 py-1.5 text-sm"
                  :class="mode === tab ? 'bg-white font-medium text-primary-600 shadow-sm dark:bg-dark-600 dark:text-primary-300' : 'text-gray-500 dark:text-gray-400'"
                  :aria-pressed="mode === tab" @click="switchTab(tab)">{{ label(tab) }}</button>
        </div>
        <input v-model.trim="search" type="search" class="input w-full min-w-0 text-sm sm:max-w-xs"
               :placeholder="label('search')" :aria-label="label('search')" @keydown.enter.prevent />
      </div>
      <div v-if="data" :key="mode" class="max-h-[40dvh] min-h-24 overflow-y-auto overscroll-contain rounded-xl border border-gray-200 dark:border-dark-600">
        <div v-if="!filtered.length" class="px-4 py-7 text-center text-sm leading-6 text-gray-500 dark:text-gray-400">
          <p>{{ label(emptyMessage) }}</p>
          <button v-if="emptyMessage === 'unavailable'" type="button"
                  class="mt-2 rounded-lg px-2 py-1 font-medium text-primary-600 hover:bg-primary-50 dark:text-primary-400 dark:hover:bg-dark-700"
                  @click="switchTab('accounts')">{{ label('checkAccounts') }} →</button>
        </div>
        <ul v-else class="divide-y divide-gray-100 dark:divide-dark-600">
          <li v-for="row in filtered.slice(0, limit)" :key="row.id" class="px-3 py-2.5">
            <div class="flex items-center justify-between gap-2">
              <div class="min-w-0 flex-1">
                <div class="break-all text-sm font-medium text-gray-800 dark:text-gray-100">{{ row.name }}</div>
                <template v-if="row.account">
                  <div class="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-gray-500 dark:text-gray-400">
                    <span class="font-mono tabular-nums">#{{ row.account.id }}</span>
                    <span class="rounded-md px-1.5 py-0.5 font-medium" :class="stateClass(row.account)">{{ label(row.account.state) }} {{ row.account.status || '' }}</span>
                    <span>{{ label('models') }} {{ row.account.count }}</span>
                    <span v-if="row.account.updated">{{ formatTime(row.account.updated) }}</span>
                  </div>
                </template>
                <button v-else type="button" class="mt-1 block max-w-full truncate text-xs text-primary-600 dark:text-primary-400"
                        :aria-label="label('sources') + ' ' + row.name" :aria-expanded="expanded === row.name" @click="expanded = expanded === row.name ? '' : row.name">
                  {{ label('sources') }} · {{ row.ids.length }} {{ expanded === row.name ? '▴' : '▾' }}
                </button>
              </div>
              <button v-if="row.account" type="button" class="btn btn-secondary btn-sm shrink-0"
                      :aria-label="label('retry') + ' #' + row.account.id"
                      :disabled="busy || data.refreshing"
                      @click="load(true, row.account.id)">{{ label('retry') }}</button>
              <button v-else type="button" class="shrink-0 rounded-lg p-2 text-gray-500 hover:bg-gray-100 dark:text-gray-400 dark:hover:bg-dark-700"
                      :aria-label="label('copy') + ' ' + row.name" @click="copyToClipboard(row.name)"><Icon name="copy" size="sm" /></button>
            </div>
            <div v-if="!row.account && expanded === row.name" class="mt-2 max-h-36 divide-y divide-gray-200 overflow-y-auto rounded-lg bg-gray-50 px-2.5 text-xs leading-5 text-gray-600 dark:divide-dark-600 dark:bg-dark-800 dark:text-gray-300">
              <div v-for="id in row.ids.slice(0, sourceLimit)" :key="id" class="flex gap-2 py-1.5">
                <span class="shrink-0 font-mono text-gray-500 dark:text-gray-400">#{{ id }}</span>
                <span class="min-w-0 break-all">{{ sourceLabel(id, row.name) }}</span>
              </div>
              <button v-if="row.ids.length > sourceLimit" type="button" class="w-full py-2 text-primary-600 dark:text-primary-400"
                      @click="sourceLimit += 50">{{ label('more') }}</button>
            </div>
          </li>
        </ul>
        <button v-if="limit < filtered.length" type="button" class="w-full py-3 text-sm text-primary-600" @click="limit += 50">{{ label('more') }}</button>
      </div>
    </template>
    <template v-if="!legacy" #footer>
      <div class="flex w-full flex-wrap items-center justify-between gap-2">
        <button type="button" class="btn btn-secondary btn-sm" :disabled="!data?.models.length || busy" @click="copyToClipboard(data?.models.join('\n') || '')">{{ label('all') }}</button>
        <button type="button" class="btn btn-primary btn-sm" :disabled="busy || data?.refreshing" @click="load(!failed)">
          <Icon name="refresh" size="sm" :class="{ 'animate-spin': busy }" />{{ label(failed ? 'reload' : 'refresh') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { CatalogAccount, GroupCatalog } from '@/api/admin/groups'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { useClipboard } from '@/composables/useClipboard'

const props = defineProps<{ groupId: number }>()
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const label = (id: string) => t('admin.groups.catalog.' + id)
const visible = ref(false)
const busy = ref(false)
const legacy = ref(false)
const failed = ref(false)
const data = shallowRef<GroupCatalog>()
const tabs = ['models', 'accounts'] as const
const mode = ref<typeof tabs[number]>('models')
const search = ref('')
const expanded = ref('')
const limit = ref(50)
const sourceLimit = ref(50)
watch(expanded, () => { sourceLimit.value = 50 })
let controller: AbortController | undefined
let poll: ReturnType<typeof setTimeout> | undefined

const totals = computed(() => [
  { key: 'models', value: data.value?.models.length ?? 0 },
  { key: 'ready', value: (data.value?.ready ?? 0) + '/' + (data.value?.accounts.length ?? 0) },
  { key: 'issues', value: data.value?.accounts.filter(a => ['stale', 'error'].includes(a.state)).length ?? 0 }
])
const accounts = computed(() => new Map(data.value?.accounts.map(a => [a.id, a])))
function sourceLabel(id: number, model: string) {
  const source = accounts.value.get(id)
  const target = source?.mappings?.[model]
  const name = source?.name || label('accounts')
  return typeof target === 'string' ? name + ' → ' + target : name
}
type Row = { id: string | number; name: string; ids: number[]; account?: CatalogAccount }
const filtered = computed<Row[]>(() => {
  const snapshot = data.value
  if (!snapshot) return []
  const q = search.value.toLowerCase()
  if (mode.value === 'accounts') return snapshot.accounts.filter(a => a.name.toLowerCase().includes(q) || ('#' + a.id).includes(q))
    .map(account => ({ id: account.id, name: account.name, ids: [], account }))
  return snapshot.models.filter(name => name.toLowerCase().includes(q))
    .map(name => ({ id: name, name, ids: snapshot.sources[name] ?? [] }))
})
const emptyMessage = computed(() => {
  if (search.value) return 'noMatch'
  if (busy.value || data.value?.refreshing) return 'progress'
  if (!data.value?.accounts.length) return 'noAccounts'
  if (!data.value.ready) return 'unavailable'
  return 'empty'
})
const stateClass = (a: CatalogAccount) => {
  switch (a.state) {
    case 'error': return 'bg-red-50 text-red-700 dark:bg-red-900/20 dark:text-red-300'
    case 'stale': return 'bg-amber-50 text-amber-700 dark:bg-amber-900/20 dark:text-amber-300'
    case 'ok': return 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/20 dark:text-emerald-300'
    default: return 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
  }
}
const formatTime = (stamp: number) => new Date(stamp * 1000).toLocaleString()
function switchTab(tab: typeof mode.value) {
  mode.value = tab
  search.value = ''
  expanded.value = ''
  limit.value = 50
}
watch(search, () => { limit.value = 50 })
async function load(refresh = false, account?: number) {
  if (busy.value || !visible.value) return
  clearTimeout(poll)
  const request = new AbortController()
  controller = request
  busy.value = true
  failed.value = false
  try {
    const result = await adminAPI.groups.getModelCatalog(props.groupId, refresh, account, request.signal)
    if (request.signal.aborted) return
    if (result.legacy) {
      legacy.value = true
      return
    }
    data.value = result
    if (result.refreshing) poll = setTimeout(() => load(), 2000)
  } catch {
    if (!request.signal.aborted) {
      data.value = undefined
      failed.value = true
    }
  } finally {
    if (controller === request) busy.value = false
  }
}
function open() {
  switchTab('models')
  visible.value = true
  void load()
}
function close() {
  clearTimeout(poll)
  controller?.abort()
  visible.value = busy.value = legacy.value = false
  data.value = undefined
}
watch(() => props.groupId, close)
onUnmounted(close)
</script>
