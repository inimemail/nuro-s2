<template>
  <section class="card overflow-hidden" :aria-busy="busy">
    <header class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-100 px-5 py-4 sm:px-6 dark:border-dark-700">
      <div class="flex flex-wrap items-center gap-3">
        <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('title') }}</h2>
        <span class="rounded-full px-2.5 py-1 text-xs font-medium" :class="badge" role="status">{{ status }}</span>
      </div>
      <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="load()">{{ t('refresh') }}</button>
    </header>
    <div class="space-y-5 p-5 sm:p-6">
      <div class="flex items-start justify-between gap-4">
        <div class="min-w-0">
          <h3 class="text-sm font-medium text-gray-900 dark:text-white">{{ t('label') }}</h3>
          <p class="mt-1 max-w-2xl text-sm leading-6 text-gray-500 dark:text-gray-400">{{ t('hint') }}</p>
        </div>
        <button type="button" role="switch" :aria-label="t('label')" :aria-checked="!!info?.enabled"
          :disabled="busy || error || !info?.configured || (!info.ready && !info.enabled)"
          class="mt-1 inline-flex h-6 w-11 shrink-0 items-center rounded-full p-0.5 transition-colors focus-visible:ring-2 focus-visible:ring-primary-500 focus-visible:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-60"
          :class="info?.enabled ? 'bg-primary-600' : 'bg-gray-300 dark:bg-dark-600'" @click="load(!info?.enabled)">
          <span class="h-5 w-5 rounded-full bg-white shadow-sm transition-transform" :class="info?.enabled ? 'translate-x-5' : ''" />
        </button>
      </div>
      <p v-if="error || (info && !info.ready)" role="alert" class="rounded-lg bg-amber-50 px-4 py-3 text-sm leading-6 text-amber-900 dark:bg-amber-900/20 dark:text-amber-200">
        {{ error ? t('error') : info?.configured ? t('offline') : t('setup') }}
      </p>
      <template v-if="info?.configured">
        <div>
          <div class="mb-2 flex flex-wrap justify-between gap-2 text-sm text-gray-600 dark:text-gray-300">
            <span>{{ t('space') }} · {{ t('files', { count: info.files }) }}</span>
            <span class="font-medium tabular-nums">{{ (info.stored / 1048576).toFixed(2) }} / 128 MiB</span>
          </div>
          <div class="h-2 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
            <div class="h-full rounded-full transition-all" :class="ratio > 85 ? 'bg-amber-500' : 'bg-teal-500'" :style="{ width: ratio + '%' }" />
          </div>
        </div>
        <dl class="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <div v-for="item in stats" :key="item.label" class="rounded-xl bg-gray-50 px-4 py-3 dark:bg-dark-800">
            <dt class="text-xs text-gray-500 dark:text-gray-400">{{ item.label }}</dt>
            <dd class="mt-1 text-lg font-semibold tabular-nums text-gray-900 dark:text-white">{{ item.value }}</dd>
          </div>
        </dl>
        <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('worker') }} · {{ info.last_sweep ? new Date(info.last_sweep * 1000).toLocaleString() : '—' }} · {{ t('latency') }} {{ info.latency_ms }} ms</p>
      </template>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { apiClient } from '@/api/client'

interface Status {
  configured: boolean
  ready: boolean
  enabled: boolean
  files: number
  stored: number
  active: number
  expired: number
  quota_rejections: number
  storage_errors: number
  last_sweep: number
  latency_ms: number
}

const { t } = useI18n({ useScope: 'local', messages: {
  zh: {
    title: 'Codex 视频理解', label: '全局默认开启 video_read', refresh: '刷新状态',
    hint: '仅限 OpenAI OAuth 直连账号。账号设置优先于渠道设置，两者都未指定时使用这里的默认值。仅支持非流式请求，单个 MP4 最大 32 MiB，15 分钟后过期。',
    ready: '共享存储可用', disabled: '未配置', checking: '检查中', unavailable: '暂不可用',
    setup: '请在所有 Go 副本上配置同一个私有 S3 存储桶和归属校验密钥。普通请求可继续使用。',
    offline: '请检查存储桶权限、数据库迁移和 Redis 连接。', error: '操作失败，请刷新确认当前状态。',
    files: '{count} 个文件', space: '共享容量', active: '活跃读取', expired: '待清理', rejected: '本机配额拒绝', failures: '本机存储错误', worker: '最近清理', latency: '最近对象读写'
  },
  en: {
    title: 'Codex video analysis', label: 'Enable video_read by default', refresh: 'Refresh status',
    hint: 'Direct OpenAI OAuth accounts only. Account settings take precedence over channel settings, then this default. Non-streaming requests only. MP4 files expire after 15 minutes and are limited to 32 MiB each.',
    ready: 'Shared storage ready', disabled: 'Not configured', checking: 'Checking', unavailable: 'Unavailable',
    setup: 'Configure the same private S3 bucket and ownership key on all Go replicas. Other requests remain available.',
    offline: 'Check bucket permissions, migrations and Redis connectivity.', error: 'Operation failed. Refresh to confirm the current state.',
    files: '{count} files', space: 'Shared storage', active: 'Active reads', expired: 'Awaiting cleanup', rejected: 'Local quota denials', failures: 'Local storage errors', worker: 'Last cleanup', latency: 'Last object transfer'
  }
} })
const info = ref<Status>()
const busy = ref(false)
const error = ref(false)
const status = computed(() => error.value ? t('unavailable') : !info.value ? t('checking') : info.value.ready ? t('ready') : info.value.configured ? t('unavailable') : t('disabled'))
const badge = computed(() => info.value?.ready && !error.value ? 'bg-teal-50 text-teal-800 dark:bg-teal-900/30 dark:text-teal-300' : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300')
const ratio = computed(() => Math.min(100, (info.value?.stored || 0) * 100 / (128 * 1048576)))
const stats = computed(() => [
  { label: t('active'), value: (info.value?.active ?? 0) + ' / 8' },
  { label: t('expired'), value: info.value?.expired },
  { label: t('rejected'), value: info.value?.quota_rejections },
  { label: t('failures'), value: info.value?.storage_errors }
])
async function load(enabled?: boolean) {
  if (busy.value) return
  busy.value = true
  error.value = false
  const url = '/admin/settings/video-read'
  try {
    const result = enabled === undefined ? await apiClient.get<Status>(url) : await apiClient.put<Status>(url, { enabled })
    info.value = result.data
  } catch {
    error.value = true
  } finally {
    busy.value = false
  }
}
onMounted(() => load())
</script>
