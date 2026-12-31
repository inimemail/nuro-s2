<template>
  <div class="space-y-3">
    <div class="grid min-w-0 gap-3" :class="{ 'sm:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]': openAI && !video }">
      <div v-if="!video" class="min-w-0 space-y-1.5">
        <label class="input-label">{{ t('admin.accounts.selectTestModel') }}</label>
        <Select
          v-model="model"
          :options="options"
          :disabled="busy || loading"
          :searchable="manual ? true : 'auto'"
          :creatable="manual"
          :unique-create="manual"
          :creatable-prefix="t('admin.accounts.testCustomModel')"
          value-key="id"
          label-key="display_name"
          :placeholder="loading ? t('common.loading') : t('admin.accounts.selectTestModel')"
        >
          <template v-if="openAI" #option="{ option, selected }">
            <span class="min-w-0 flex-1 break-all">
              <span class="block font-mono text-[13px] leading-5" :class="{ 'font-semibold': selected }">{{ option._creatable ? option.display_name : option.id }}</span>
              <span v-if="option.upstream_model && option.upstream_model !== option.id" class="block text-xs leading-5 text-gray-500 dark:text-gray-400">→ {{ option.upstream_model }}</span>
              <span v-else-if="!option._creatable && option.display_name !== option.id" class="block text-xs leading-5 text-gray-500 dark:text-gray-400">{{ option.display_name }}</span>
            </span>
            <Icon v-if="selected" name="check" size="sm" class="shrink-0 text-primary-500" />
          </template>
        </Select>
      </div>
      <div v-if="openAI" class="min-w-0 space-y-1.5">
        <label class="input-label">{{ t('admin.accounts.openai.testMode') }}</label>
        <Select v-model="mode" :options="modes" :disabled="busy" />
      </div>
    </div>
    <div v-if="!video && error" role="alert" class="flex items-center gap-3 rounded-xl border border-red-200 bg-red-50 p-3 text-sm text-red-700 dark:border-red-900/50 dark:bg-red-950/30 dark:text-red-300">
      <Icon name="exclamationTriangle" size="sm" class="shrink-0" />
      <span class="min-w-0 flex-1 break-words">{{ error }}</span>
      <button type="button" :disabled="busy || loading" class="btn btn-secondary btn-sm" @click="emit('retry')">{{ t('common.retry') }}</button>
    </div>
    <p v-else-if="!loading && !video && !models.length" class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.testModelsEmpty') }}</p>
    <div v-if="openAI && (video || model)" class="flex items-start gap-2 rounded-lg border border-primary-100 bg-primary-50/60 px-3 py-2 text-xs leading-5 text-primary-800 dark:border-primary-800/50 dark:bg-primary-950/30 dark:text-primary-200">
      <Icon name="infoCircle" size="sm" class="mt-0.5 shrink-0" />
      <span v-if="video">{{ t('admin.accounts.testVideoHint') }}</span>
      <template v-else>
        <span class="flex max-w-[46%] shrink-0 flex-wrap items-center gap-x-2 gap-y-1 font-medium">
          <span>{{ mode === 'default' ? t(image ? 'admin.accounts.imageTestMode' : 'admin.accounts.testTextMode') : t('admin.accounts.openai.testMode') }}</span>
          <span v-if="passthrough && mode === 'default'" class="rounded-md bg-primary-100 px-1.5 text-[11px] dark:bg-primary-800/60">{{ t('admin.accounts.testPassthrough') }}</span>
        </span>
        <span class="min-w-0 select-text break-all font-mono">{{ model }}<template v-if="target && target !== model"> → {{ target }}</template></span>
      </template>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import { Icon } from '@/components/icons'
import type { AccountTestModel } from '@/composables/useGrokAccountTest'
import { openAITestModes, type OpenAITestMode } from '@/utils/accountTestModels'

const { t } = useI18n()
const model = defineModel<string>({ required: true })
const mode = defineModel<OpenAITestMode>('mode', { required: true })
const props = defineProps<{
  models: AccountTestModel[]
  openAI: boolean
  passthrough?: boolean
  oauth: boolean
  apiKey: boolean
  loading: boolean
  busy: boolean
  error: string
  target?: string
  image: boolean
}>()
const emit = defineEmits<{ (e: 'retry'): void }>()
const modes = computed(() => openAITestModes(props.oauth, t))
const video = computed(() => props.openAI && mode.value === 'video_read')
const manual = computed(() => props.openAI && props.apiKey && !props.error && mode.value === 'default')
const options = computed(() => props.openAI ? props.models.map(item => ({
  ...item,
  display_name: item.display_name || item.id,
  description: [item.id, item.upstream_model].filter(Boolean).join(' ')
})) : props.models.map(item => ({ ...item })))
</script>
