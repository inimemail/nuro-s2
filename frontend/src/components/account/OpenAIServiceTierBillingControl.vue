<template>
  <div class="flex items-start justify-between gap-4 rounded-lg border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-600 dark:bg-dark-800/50">
    <div class="min-w-0 space-y-1">
      <p class="text-sm font-medium text-gray-900 dark:text-gray-100">{{ t('admin.accounts.openai.relayServiceTier') }}</p>
      <p class="text-xs leading-relaxed text-gray-600 dark:text-gray-400">{{ t('admin.accounts.openai.relayServiceTierHint') }}</p>
      <p v-if="disabled" class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.relayServiceTierEndpoint') }}</p>
    </div>
    <Toggle
      v-model="enabled"
      class="mt-0.5 shrink-0"
      data-testid="openai-relay-service-tier-toggle"
      :aria-label="t('admin.accounts.openai.relayServiceTier')"
      :disabled="disabled"
    />
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'

defineProps<{ disabled: boolean }>()
const enabled = defineModel<boolean>({ required: true })
const { t } = useI18n()
</script>
