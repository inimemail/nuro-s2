<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { OPENAI_IMAGE_SIZE_TIERS, normalizeOpenAIImageSizeTiers, type OpenAIImageSizeTier } from './openaiImageSizeTiers'

const props = defineProps<{
  disabled?: boolean
  hideLabel?: boolean
  testIdPrefix?: string
}>()
const model = defineModel<OpenAIImageSizeTier[]>({ default: () => [...OPENAI_IMAGE_SIZE_TIERS] })
const { t } = useI18n()

const isLastSelected = (tier: OpenAIImageSizeTier) => model.value.length === 1 && model.value[0] === tier

const toggleTier = (tier: OpenAIImageSizeTier, event: Event) => {
  const input = event.target as HTMLInputElement
  if (!input.checked && isLastSelected(tier)) {
    input.checked = true
    return
  }
  const next = input.checked ? [...model.value, tier] : model.value.filter(item => item !== tier)
  model.value = normalizeOpenAIImageSizeTiers(next)
}

const testId = (tier: OpenAIImageSizeTier) => `${props.testIdPrefix ?? 'openai-image-size-tier'}-${tier}`
</script>

<template>
  <fieldset class="min-w-0" :aria-label="hideLabel ? t('admin.accounts.openai.imageSizeTiers') : undefined">
    <legend v-if="!hideLabel" class="input-label mb-2">{{ t('admin.accounts.openai.imageSizeTiers') }}</legend>
    <div class="grid grid-cols-2 gap-2 sm:grid-cols-4">
      <label
        v-for="tier in OPENAI_IMAGE_SIZE_TIERS"
        :key="tier"
        class="flex min-h-10 items-center justify-center gap-1.5 rounded-lg border px-1.5 py-2 text-sm transition-colors sm:justify-start sm:gap-2 sm:px-3"
        :class="[
          model.includes(tier) ? 'border-primary-400 bg-primary-50/70 dark:border-primary-800 dark:bg-primary-950/30' : 'border-gray-200 dark:border-dark-600',
          disabled ? 'cursor-not-allowed' : 'cursor-pointer'
        ]"
        :title="isLastSelected(tier) ? t('admin.accounts.openai.imageSizeTiersAtLeastOne') : undefined"
      >
        <input
          type="checkbox"
          class="rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500"
          :data-testid="testId(tier)"
          :checked="model.includes(tier)"
          :disabled="disabled"
          @change="toggleTier(tier, $event)"
        />
        <span class="text-gray-700 dark:text-gray-200">{{ tier }}</span>
      </label>
    </div>
    <p class="input-hint">{{ t('admin.accounts.openai.imageSizeTiersDesc') }}</p>
  </fieldset>
</template>
