<template>
  <section class="space-y-4 rounded-xl border border-sky-200 bg-sky-50/50 p-4 dark:border-sky-800/50 dark:bg-sky-950/20">
    <div v-if="!commandCode">
      <h3 class="text-sm font-semibold text-gray-900 dark:text-white">OpenCode</h3>
      <div class="mt-3 grid grid-cols-2 gap-3">
        <button v-for="option in modes" :key="option.value" type="button"
          :aria-pressed="mode === option.value" @click="$emit('update:mode', option.value)"
          class="rounded-lg border p-3 text-left transition focus-visible:outline focus-visible:outline-2 focus-visible:outline-sky-500"
          :class="mode === option.value ? 'border-sky-500 bg-white shadow-sm dark:bg-dark-800' : 'border-gray-200 hover:border-sky-300 dark:border-dark-600'">
          <span class="block text-sm font-medium text-gray-900 dark:text-gray-100">{{ option.label }}</span>
          <span class="mt-1 block text-xs leading-5 text-gray-500 dark:text-gray-400">{{ option.description }}</span>
        </button>
      </div>
    </div>
    <div v-if="adaptive" class="space-y-3" :class="{ 'border-t border-sky-100 pt-4 dark:border-sky-900': !commandCode }">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <span class="text-sm font-medium text-gray-800 dark:text-gray-200">{{ t('admin.accounts.openCode.rules') }}</span>
        <button type="button" class="text-xs font-medium text-sky-600 hover:underline dark:text-sky-400" :class="{ 'ml-auto': commandCode }" @click="$emit('update:rules', rules === null ? defaultRules : null)">
          {{ rules === null ? t('admin.accounts.openCode.customize') : t('admin.accounts.openCode.restore') }}
        </button>
      </div>
      <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t(commandCode ? 'admin.accounts.additionalProviders.rulesHint' : 'admin.accounts.openCode.rulesHint') }}</p>
      <div v-for="(rule, index) in displayedRules" :key="index" class="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2 rounded-lg border border-sky-100 bg-white/80 p-2 dark:border-dark-600 dark:bg-dark-800/70 sm:grid-cols-[minmax(0,1fr)_minmax(8.5rem,auto)_auto]">
        <input :value="rule.pattern" :disabled="rules === null" :aria-label="t('admin.accounts.openCode.pattern')" maxlength="128"
          class="input col-span-2 min-w-0 font-mono text-xs sm:col-span-1" placeholder="gpt-*" @input="updateRule(index, 'pattern', ($event.target as HTMLInputElement).value)" />
        <select :value="rule.protocol" :disabled="rules === null" :aria-label="t('admin.accounts.cnProviders.apiProtocol')"
          class="input min-w-0 text-xs" :class="{ 'col-span-2 sm:col-span-1': rules === null }" @change="updateRule(index, 'protocol', ($event.target as HTMLSelectElement).value)">
          <option value="responses">Responses</option><option value="anthropic">Anthropic</option><option value="chat_completions">Chat Completions</option>
        </select>
        <button v-if="rules !== null" type="button" class="min-h-9 min-w-9 rounded px-2 py-1 text-xs text-red-500 hover:bg-red-50 focus-visible:outline focus-visible:outline-2 focus-visible:outline-red-500 dark:hover:bg-red-950" :aria-label="t('common.delete')" @click="$emit('update:rules', rules.filter((_, i) => i !== index))">×</button>
        <div class="col-span-full flex w-full flex-wrap items-center gap-1.5 text-xs text-gray-500 dark:text-gray-400">
          <span>{{ t('admin.accounts.additionalProviders.alsoSupports') }}</span>
          <button v-for="option in providerProtocolOptions.filter(item => item.value !== rule.protocol)" :key="option.value"
            type="button" :disabled="rules === null" :aria-pressed="rule.protocols?.includes(option.value) ?? false"
            class="rounded-full border px-2 py-1 disabled:cursor-default"
            :class="rule.protocols?.includes(option.value) ? 'border-primary-400 bg-primary-50 text-primary-700 dark:bg-primary-950 dark:text-primary-300' : 'border-gray-200 dark:border-dark-600'"
            @click="toggleRuleProtocol(index, option.value)">
            {{ t(`admin.accounts.cnProviders.${option.label}`) }}
          </button>
        </div>
      </div>
      <button v-if="rules !== null && rules.length < 64" type="button" class="text-xs font-medium text-sky-600 hover:underline dark:text-sky-400" @click="$emit('update:rules', [...rules, { pattern: '', protocol: 'chat_completions' }])">+ {{ t('admin.accounts.openCode.addRule') }}</button>
      <p v-if="!validOpenCodeRules(rules)" role="alert" class="text-xs text-red-600 dark:text-red-400">{{ t('admin.accounts.openCode.invalidRules') }}</p>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { defaultOpenCodeRules, validOpenCodeRules, type OpenCodeMode, type OpenCodeRule, type ProviderProtocol } from '@/utils/opencode'
import { providerProtocolOptions } from '@/utils/additionalProviders'
const props = defineProps<{ mode: OpenCodeMode; rules: OpenCodeRule[] | null; adaptive: boolean; commandCode?: boolean }>()
const emit = defineEmits<{ 'update:mode': [OpenCodeMode]; 'update:rules': [OpenCodeRule[] | null] }>()
const { t } = useI18n()
const modes = computed(() => [
  { value: 'go' as const, label: 'Go', description: t('admin.accounts.openCode.goDesc') },
  { value: 'zen' as const, label: 'Zen', description: t('admin.accounts.openCode.zenDesc') }
])
const defaultRules = computed<OpenCodeRule[]>(() => props.commandCode
  ? [{ pattern: 'claude-*', protocol: 'anthropic' }, { pattern: 'gpt-*', protocol: 'responses', protocols: ['chat_completions'] }]
  : defaultOpenCodeRules(props.mode))
const displayedRules = computed(() => props.rules ?? defaultRules.value)
function updateRule(index: number, key: 'pattern' | 'protocol', value: string) {
  if (props.rules === null) return
  emit('update:rules', props.rules.map((rule, i) => i === index ? { ...rule, [key]: value } as OpenCodeRule : rule))
}
function toggleRuleProtocol(index: number, protocol: ProviderProtocol) {
  if (props.rules === null) return
  emit('update:rules', props.rules.map((rule, i) => {
    if (i !== index) return rule
    const protocols = (rule.protocols ?? []).filter(value => value !== rule.protocol)
    return { ...rule, protocols: protocols.includes(protocol) ? protocols.filter(value => value !== protocol) : [...protocols, protocol] }
  }))
}
</script>
