<template>
  <div>
    <!-- Multi-select Dropdown -->
    <div class="relative mb-3">
      <div
        @click="toggleDropdown"
        class="cursor-pointer rounded-lg border border-gray-300 bg-white px-3 py-2 dark:border-dark-500 dark:bg-dark-700"
      >
        <div class="grid grid-cols-2 gap-1.5">
          <span
            v-for="model in modelValue"
            :key="model"
            class="inline-flex items-center justify-between gap-1 rounded bg-gray-100 px-2 py-1 text-xs text-gray-700 dark:bg-dark-600 dark:text-gray-300"
          >
            <span class="flex items-center gap-1 truncate">
              <ModelIcon :model="model" size="14px" />
              <span class="truncate">{{ model }}</span>
            </span>
            <button
              type="button"
              @click.stop="removeModel(model)"
              class="shrink-0 rounded-full hover:bg-gray-200 dark:hover:bg-dark-500"
            >
              <Icon name="x" size="xs" class="h-3.5 w-3.5" :stroke-width="2" />
            </button>
          </span>
        </div>
        <div class="mt-2 flex items-center justify-between border-t border-gray-200 pt-2 dark:border-dark-600">
          <span class="text-xs text-gray-400">{{ t('admin.accounts.modelCount', { count: modelValue.length }) }}</span>
          <svg class="h-5 w-5 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
          </svg>
        </div>
      </div>
      <!-- Dropdown List -->
      <div
        v-if="showDropdown"
        class="absolute left-0 right-0 top-full z-50 mt-1 rounded-lg border border-gray-200 bg-white shadow-lg dark:border-dark-600 dark:bg-dark-700"
      >
        <div class="sticky top-0 border-b border-gray-200 bg-white p-2 dark:border-dark-600 dark:bg-dark-700">
          <input
            v-model="searchQuery"
            type="text"
            class="input w-full text-sm"
            :placeholder="t('admin.accounts.searchModels')"
            @click.stop
          />
        </div>
        <div class="max-h-52 overflow-auto">
          <div
            v-for="model in filteredModels"
            :key="model.value"
            class="group flex items-center hover:bg-gray-100 dark:hover:bg-dark-600"
          >
            <button
              type="button"
              class="flex min-w-0 flex-1 items-center gap-2 px-3 py-2 text-left text-sm"
              @click="toggleModel(model.value)"
            >
              <span
                :class="[
                  'flex h-4 w-4 shrink-0 items-center justify-center rounded border',
                  modelValue.includes(model.value)
                    ? 'border-primary-500 bg-primary-500 text-white'
                    : 'border-gray-300 dark:border-dark-500'
                ]"
              >
                <svg v-if="modelValue.includes(model.value)" class="h-3 w-3" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M5 13l4 4L19 7" />
                </svg>
              </span>
              <ModelIcon :model="model.value" size="18px" />
              <span class="truncate text-gray-900 dark:text-white">{{ model.value }}</span>
            </button>
            <button
              type="button"
              class="mr-2 rounded p-1.5 text-gray-400 opacity-70 hover:bg-gray-200 hover:text-primary-600 focus-visible:opacity-100 group-hover:opacity-100 dark:hover:bg-dark-500 dark:hover:text-primary-400"
              :title="`${t('common.copy')} ${model.value}`"
              :aria-label="`${t('common.copy')} ${model.value}`"
              @click="copyModelId(model.value)"
            >
              <Icon name="copy" size="sm" />
            </button>
          </div>
          <div v-if="filteredModels.length === 0" class="px-3 py-4 text-center text-sm text-gray-500">
            {{ t('admin.accounts.noMatchingModels') }}
          </div>
        </div>
      </div>
    </div>

    <!-- Quick Actions -->
    <p v-if="syncDisabledReason" class="mb-2 text-xs text-gray-500 dark:text-gray-400" role="status">
      {{ syncDisabledReason }}
    </p>
    <div class="mb-4 flex flex-wrap gap-2">
      <button
        type="button"
        @click="fillRelated"
        class="rounded-lg border border-blue-200 px-3 py-1.5 text-sm text-blue-600 hover:bg-blue-50 dark:border-blue-800 dark:text-blue-400 dark:hover:bg-blue-900/30"
      >
        {{ t(normalizedPlatforms.length === 1 && getAdditionalProvider(normalizedPlatforms[0]) ? 'admin.accounts.additionalProviders.addSuggestedModels' : 'admin.accounts.fillRelatedModels') }}
      </button>
      <button
        v-if="canSyncUpstream"
        type="button"
        @click="syncUpstreamModels"
        :disabled="isSyncingUpstream || !!syncDisabledReason"
        class="rounded-lg border border-emerald-200 px-3 py-1.5 text-sm text-emerald-600 hover:bg-emerald-50 disabled:cursor-not-allowed disabled:opacity-60 dark:border-emerald-800 dark:text-emerald-400 dark:hover:bg-emerald-900/30"
      >
        {{ isSyncingUpstream ? t('admin.accounts.syncUpstreamModelsLoading') : t('admin.accounts.syncUpstreamModels') }}
      </button>
      <button v-if="isSyncingUpstream" type="button" class="btn btn-secondary text-sm" @click="invalidateUpstreamSync">{{ t('common.cancel') }}</button>
      <button
        type="button"
        @click="clearAll"
        class="rounded-lg border border-red-200 px-3 py-1.5 text-sm text-red-600 hover:bg-red-50 dark:border-red-800 dark:text-red-400 dark:hover:bg-red-900/30"
      >
        {{ t('admin.accounts.clearAllModels') }}
      </button>
    </div>

    <div v-if="pendingUpstreamModels.length" role="status" class="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-emerald-200 bg-emerald-50 p-3 dark:border-emerald-800 dark:bg-emerald-900/20">
      <p class="min-w-0 flex-1 text-sm text-emerald-800 dark:text-emerald-200">{{ t('admin.accounts.syncUpstreamModelsPending', { count: pendingUpstreamModels.length }) }}</p>
      <button type="button" class="btn btn-secondary shrink-0 text-sm" @click="applyUpstreamModels()">{{ t('admin.accounts.applyUpstreamModels') }}</button>
    </div>

    <!-- Custom Model Input -->
    <div class="mb-3">
      <label class="mb-1.5 block text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('admin.accounts.customModelName') }}</label>
      <div class="flex gap-2">
        <input
          v-model="customModel"
          type="text"
          class="input flex-1"
          :placeholder="t('admin.accounts.enterCustomModelName')"
          @keydown.enter.prevent="handleEnter"
          @compositionstart="isComposing = true"
          @compositionend="isComposing = false"
        />
        <button
          type="button"
          @click="addCustom"
          class="rounded-lg bg-primary-50 px-4 py-2 text-sm font-medium text-primary-600 hover:bg-primary-100 dark:bg-primary-900/30 dark:text-primary-400 dark:hover:bg-primary-900/50"
        >
          {{ t('admin.accounts.addModel') }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { extractSafeApiErrorMessage, isApiRequestCancelled } from '@/utils/apiError'
import { getAdditionalProvider } from '@/utils/additionalProviders'
import { ref, computed, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { accountsAPI } from '@/api/admin/accounts'
import type { SyncUpstreamPreviewParams } from '@/api/admin/accounts'
import ModelIcon from '@/components/common/ModelIcon.vue'
import Icon from '@/components/icons/Icon.vue'
import { allModels, getModelsByPlatform } from '@/composables/useModelWhitelist'
import { useClipboard } from '@/composables/useClipboard'

const { t } = useI18n()

const props = defineProps<{
  modelValue: string[]
  platform?: string
  platforms?: string[]
  accountId?: number
  syncActive?: boolean
  syncCredentials?: SyncUpstreamPreviewParams
  syncPreviewError?: string
  syncDisabledReason?: string
}>()

const emit = defineEmits<{
  'update:modelValue': [value: string[]]
}>()

const appStore = useAppStore()
const { copyToClipboard } = useClipboard()

const showDropdown = ref(false)
const searchQuery = ref('')
const customModel = ref('')
const isComposing = ref(false)
const isSyncingUpstream = ref(false)
const normalizedPlatforms = computed(() => {
  const rawPlatforms =
    props.platforms && props.platforms.length > 0
      ? props.platforms
      : props.platform
        ? [props.platform]
        : []

  return Array.from(
    new Set(
      rawPlatforms
        .map(platform => platform?.trim())
        .filter((platform): platform is string => Boolean(platform))
    )
  )
})

const upstreamSyncPlatforms = new Set([
  'anthropic', 'openai', 'gemini', 'antigravity', 'grok', 'kimi', 'zhipu',
  'deepseek', 'minimax', 'opencode_go', 'command_code', 'cline', 'ollama_cloud'
])
const canSyncUpstream = computed(() => {
  if (props.accountId) {
    if (normalizedPlatforms.value.length === 0) return true
    return normalizedPlatforms.value.some(platform => upstreamSyncPlatforms.has(platform.toLowerCase()))
  }
  if (props.syncCredentials) {
    return upstreamSyncPlatforms.has(props.syncCredentials.platform.toLowerCase())
  }
  return false
})

const availableOptions = computed(() => {
  if (normalizedPlatforms.value.length === 0) {
    return allModels
  }

  const allowedModels = new Set<string>()
  for (const platform of normalizedPlatforms.value) {
    for (const model of getModelsByPlatform(platform)) {
      allowedModels.add(model)
    }
  }

  return allModels.filter(model => allowedModels.has(model.value))
})

const filteredModels = computed(() => {
  const query = searchQuery.value.toLowerCase().trim()
  if (!query) return availableOptions.value
  return availableOptions.value.filter(
    m => m.value.toLowerCase().includes(query) || m.label.toLowerCase().includes(query)
  )
})

const toggleDropdown = () => {
  showDropdown.value = !showDropdown.value
  if (!showDropdown.value) searchQuery.value = ''
}

const removeModel = (model: string) => {
  emit('update:modelValue', props.modelValue.filter(m => m !== model))
}

const toggleModel = (model: string) => {
  if (props.modelValue.includes(model)) {
    removeModel(model)
  } else {
    emit('update:modelValue', [...props.modelValue, model])
  }
}

const copyModelId = async (model: string) => {
  await copyToClipboard(model)
}

const addCustom = () => {
  const model = customModel.value.trim()
  if (!model) return
  if (model.includes('*')) {
    appStore.showError(t('quotaDisplay.exactModelOnly'))
    return
  }
  if (props.modelValue.includes(model)) {
    appStore.showInfo(t('admin.accounts.modelExists'))
    return
  }
  emit('update:modelValue', [...props.modelValue, model])
  customModel.value = ''
}

const handleEnter = () => {
  if (!isComposing.value) addCustom()
}

const fillRelated = () => {
  const newModels = [...props.modelValue]
  for (const platform of normalizedPlatforms.value) {
    for (const model of getModelsByPlatform(platform)) {
      if (!newModels.includes(model)) {
        newModels.push(model)
      }
    }
  }
  emit('update:modelValue', newModels)
}

let syncGeneration = 0
let syncController: AbortController | undefined
const pendingUpstreamModels = ref<string[]>([])
const invalidateUpstreamSync = () => {
  syncGeneration += 1
  syncController?.abort()
  syncController = undefined
  isSyncingUpstream.value = false
  pendingUpstreamModels.value = []
}
watch(
  () => [props.accountId, props.platform, props.platforms, props.syncActive, props.syncCredentials, props.syncPreviewError, props.syncDisabledReason],
  invalidateUpstreamSync,
  { deep: true, flush: 'sync' }
)
onBeforeUnmount(invalidateUpstreamSync)

const applyUpstreamModels = (models = pendingUpstreamModels.value) => {
  const newModels = [...props.modelValue]
  const seen = new Set(newModels)
  for (const model of models) {
    if (seen.has(model)) continue
    seen.add(model)
    newModels.push(model)
  }
  const addedCount = newModels.length - props.modelValue.length
  emit('update:modelValue', newModels)
  pendingUpstreamModels.value = []
  if (addedCount > 0) {
    appStore.showSuccess(t('admin.accounts.syncUpstreamModelsSuccess', { count: addedCount, total: models.length }))
  } else {
    appStore.showInfo(t('admin.accounts.syncUpstreamModelsNoChanges', { count: models.length }))
  }
}

const syncUpstreamModels = async () => {
  if (isSyncingUpstream.value || props.syncActive === false) return
  if (props.syncDisabledReason) {
    appStore.showInfo(props.syncDisabledReason)
    return
  }
  if (!props.accountId && !props.syncCredentials) return
  if (!props.accountId && props.syncPreviewError) {
    appStore.showError(props.syncPreviewError)
    return
  }
  const generation = ++syncGeneration
  const controller = new AbortController()
  syncController = controller
  const draft = [...props.modelValue]
  pendingUpstreamModels.value = []
  isSyncingUpstream.value = true
  try {
    const result = props.accountId
      ? await accountsAPI.syncUpstreamModels(props.accountId, { signal: controller.signal })
      : await accountsAPI.syncUpstreamModelsPreview(props.syncCredentials as SyncUpstreamPreviewParams, { signal: controller.signal })
    if (generation !== syncGeneration || controller.signal.aborted) return
    const models = [...new Set(result.models.map(model => model.trim()).filter(model => model && !model.includes('*')))]
    if (!models.length) {
      appStore.showInfo(t('admin.accounts.syncUpstreamModelsEmpty'))
    } else if (draft.length !== props.modelValue.length || draft.some((value, index) => value !== props.modelValue[index])) {
      pendingUpstreamModels.value = models
    } else {
      applyUpstreamModels(models)
    }
  } catch (error) {
    if (generation !== syncGeneration || controller.signal.aborted || isApiRequestCancelled(error)) return
    const message = extractSafeApiErrorMessage(error, t('admin.accounts.syncUpstreamModelsFailed'))
    appStore.showError(t('admin.accounts.syncUpstreamModelsError', { message }))
  } finally {
    if (generation === syncGeneration) {
      isSyncingUpstream.value = false
      syncController = undefined
    }
  }
}

const clearAll = () => {
  emit('update:modelValue', [])
}

</script>
