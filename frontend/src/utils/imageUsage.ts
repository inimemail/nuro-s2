import type { UsageLog } from '@/types'

type Translate = (key: string) => string

const knownImageSizeSources = new Set(['output', 'input', 'default', 'legacy'])
const knownImageBillingSizes = new Set(['1K', '2K', '4K', '8K', 'mixed'])

type ImageUsageRow = Pick<
  UsageLog,
  | 'image_size'
  | 'image_input_size'
  | 'image_output_size'
  | 'image_size_source'
  | 'image_size_breakdown'
  | 'image_count'
  | 'image_output_tokens'
  | 'image_output_cost'
  | 'image_input_tokens'
  | 'image_input_cost'
  | 'output_tokens'
>

const trimmed = (value: string | null | undefined): string => value?.trim() ?? ''

export const formatImageBillingSize = (row: ImageUsageRow | null | undefined, t: Translate): string => {
  const size = trimmed(row?.image_size)
  if (!size) {
    return t('usage.imageSizeNotRecorded')
  }
  if (knownImageBillingSizes.has(size)) {
    return size
  }
  return `${t('usage.imageSizeLegacyUnstandardized')}: ${size}`
}

export const formatImageInputSize = (row: ImageUsageRow | null | undefined, t: Translate): string => {
  const size = trimmed(row?.image_input_size)
  return size || t('usage.imageSizeUnknown')
}

export const formatImageOutputSize = (row: ImageUsageRow | null | undefined, t: Translate): string => {
  const size = trimmed(row?.image_output_size)
  return size || t('usage.imageSizeUnknown')
}

export const formatImageSizeSource = (row: ImageUsageRow | null | undefined, t: Translate): string => {
  const source = trimmed(row?.image_size_source).toLowerCase()
  if (knownImageSizeSources.has(source)) {
    return t(`usage.imageSizeSource${source.charAt(0).toUpperCase()}${source.slice(1)}`)
  }
  if (trimmed(row?.image_size)) {
    return t('usage.imageSizeSourceLegacy')
  }
  return t('usage.imageSizeSourceMissing')
}

export const formatImageSizeBreakdown = (row: ImageUsageRow | null | undefined): string => {
  const breakdown = row?.image_size_breakdown
  if (!breakdown || Object.keys(breakdown).length === 0) {
    return ''
  }
  return ['1K', '2K', '4K', '8K']
    .filter((tier) => (breakdown[tier] ?? 0) > 0)
    .map((tier) => `${tier} x ${breakdown[tier]}`)
    .join(', ')
}

export const hasImageOutputTokens = (row: ImageUsageRow | null | undefined): boolean =>
  (row?.image_output_tokens ?? 0) > 0

export const hasImageOutputCost = (row: ImageUsageRow | null | undefined): boolean =>
  (row?.image_output_cost ?? 0) > 0

export const hasImageInputTokens = (row: Pick<UsageLog, 'image_input_tokens'> | null | undefined): boolean =>
  (row?.image_input_tokens ?? 0) > 0

export const textInputTokens = (row: Pick<UsageLog, 'input_tokens' | 'image_input_tokens'> | null | undefined): number =>
  Math.max(0, (row?.input_tokens ?? 0) - (row?.image_input_tokens ?? 0))

export const hasImageInputCost = (row: Pick<UsageLog, 'image_input_cost'> | null | undefined): boolean =>
  (row?.image_input_cost ?? 0) > 0

export const textOutputTokens = (row: ImageUsageRow | null | undefined): number => {
  const total = row?.output_tokens ?? 0
  const image = row?.image_output_tokens ?? 0
  return Math.max(0, total - image)
}
