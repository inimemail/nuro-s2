<template>
  <section class="space-y-4" :aria-label="t('admin.accounts.cnProviders.apiProtocol')">
    <div>
      <p class="input-label">{{ t('admin.accounts.cnProviders.apiProtocol') }}</p>
      <div class="mt-2 grid gap-2 sm:grid-cols-2" data-testid="provider-protocol-options">
        <button
          v-for="option in options"
          :key="option.value"
          type="button"
          :aria-pressed="connection.mode === option.value"
          :data-testid="`provider-protocol-${option.value}`"
          class="flex items-center gap-3 rounded-lg border p-3 text-left transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500"
          :class="connection.mode === option.value
            ? 'border-primary-500 bg-primary-50 dark:bg-primary-950/40'
            : 'border-gray-200 hover:border-gray-400 dark:border-dark-600 dark:hover:border-dark-400'"
          @click="connection.mode = option.value"
        >
          <span class="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg" :class="connection.mode === option.value ? 'bg-primary-600 text-white' : 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-gray-300'">
            <Icon :name="option.icon" size="sm" />
          </span>
          <span>
            <span class="block text-sm font-medium text-gray-900 dark:text-white">{{ protocolLabel(option.label) }}</span>
            <span class="mt-0.5 block text-xs leading-5 text-gray-500 dark:text-gray-400">{{ protocolDescription(option.label) }}</span>
          </span>
        </button>
      </div>
    </div>
    <fieldset class="min-w-0 space-y-2.5 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
      <legend class="px-1 text-sm font-medium text-gray-700 dark:text-gray-200">{{ t('admin.accounts.additionalProviders.endpoints') }}</legend>
      <label v-for="option in visibleEndpoints" :key="option.value" class="block min-w-0">
        <span class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-300">{{ protocolLabel(option.label) }}</span>
        <input v-model="connection.endpoints[option.value]" type="url" class="input text-sm"
          :data-testid="`provider-endpoint-${option.value}`" :placeholder="defaults[option.value]" />
      </label>
    </fieldset>
    <fieldset v-if="platform === 'ollama_cloud'" class="min-w-0 space-y-3 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
      <legend class="px-1 text-sm font-medium text-gray-700 dark:text-gray-200">{{ t('admin.accounts.ollamaQuotaMode') }}</legend>
      <select v-model="connection.ollamaMode" class="input" :aria-label="t('admin.accounts.ollamaQuotaMode')">
        <option value="ollama_legacy">{{ t('admin.accounts.ollamaLegacyMode') }}</option>
        <option value="ollama_credits">{{ t('admin.accounts.ollamaCreditsMode') }}</option>
      </select>
      <label v-if="connection.ollamaMode === 'ollama_credits'" class="block">
        <span class="input-label">{{ t('admin.accounts.ollamaMonthlyCredit') }}</span>
        <input v-model.number="connection.monthlyCredit" type="number" min="0.01" step="0.01"
          class="input" placeholder="USD" />
      </label>
    </fieldset>
    <OpenCodeSettings v-if="platform === 'command_code' && connection.mode === 'adaptive'"
      mode="go" v-model:rules="connection.rules" adaptive command-code />
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import OpenCodeSettings from './OpenCodeSettings.vue'
import { providerConnection, providerProtocolOptions, type ProviderConnection } from '@/utils/additionalProviders'

const props = defineProps<{ platform: string }>()
const connection = defineModel<ProviderConnection>({ required: true })
const { t } = useI18n()
const defaults = computed(() => providerConnection(props.platform).endpoints)
const nativeProtocols = computed(() => props.platform === 'cline' ? providerProtocolOptions.slice(0, 1) : providerProtocolOptions)
const options = computed(() => [{ value: 'adaptive', label: 'adaptive', icon: 'swap' } as const, ...nativeProtocols.value])
const visibleEndpoints = computed(() => connection.value.mode === 'adaptive'
  ? nativeProtocols.value
  : nativeProtocols.value.filter(option => option.value === connection.value.mode))
const protocolLabel = (label: string) => t(`admin.accounts.cnProviders.${label}`)
const protocolDescription = (label: string) => t(props.platform === 'cline' && label === 'adaptive'
  ? 'admin.accounts.additionalProviders.clineAdaptive'
  : `admin.accounts.cnProviders.${label}Desc`)
</script>
