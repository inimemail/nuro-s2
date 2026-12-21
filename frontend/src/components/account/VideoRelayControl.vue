<template>
  <label class="mt-4 flex items-start justify-between gap-4 rounded-xl border border-gray-200 bg-white p-4 dark:border-dark-500 dark:bg-dark-800">
    <span class="min-w-0">
      <span class="flex items-center gap-2 text-sm font-medium text-gray-900 dark:text-white">
        {{ t('admin.accounts.openai.videoRelay') }}
        <span class="rounded-md bg-primary-50 px-1.5 py-0.5 text-xs text-primary-700 dark:bg-primary-900/30 dark:text-primary-300">API Key</span>
      </span>
      <span class="mt-1 block text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.videoRelayHint') }}</span>
      <span v-if="disabled" class="mt-1 block text-xs text-amber-700 dark:text-amber-300">{{ t('admin.accounts.openai.videoRelayDisabled') }}</span>
    </span>
    <input v-model="enabled" type="checkbox" :disabled="disabled && !enabled" class="mt-1 h-5 w-5 shrink-0 rounded border-gray-300 text-primary-600 focus:ring-primary-500 disabled:opacity-40" />
  </label>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
defineProps<{ disabled: boolean }>()
const enabled = defineModel<boolean>({ required: true })
const { t } = useI18n()
</script>
