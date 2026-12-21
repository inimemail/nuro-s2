import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import OpenAIImageSizeTiersField from '../OpenAIImageSizeTiersField.vue'
import { openAIImageSizeTiersPayload, readOpenAIImageSizeTiers } from '../openaiImageSizeTiers'
import { formatImageBillingSize, formatImageSizeBreakdown } from '@/utils/imageUsage'
import type { UsageLog } from '@/types'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

describe('8K image tiers', () => {
  it('preserves explicit legacy selections and keeps the unrestricted default', async () => {
    const old = ['1K', '2K', '4K']
    const selected = readOpenAIImageSizeTiers({ openai_image_size_tiers: old })
    expect(openAIImageSizeTiersPayload(selected)).toEqual(old)
    expect(openAIImageSizeTiersPayload(readOpenAIImageSizeTiers({}))).toBeNull()
    const view = mount(OpenAIImageSizeTiersField, { props: { modelValue: selected } })
    expect(view.findAll('input')).toHaveLength(4)
    const eight = view.get<HTMLInputElement>('[data-testid="openai-image-size-tier-8K"]')
    expect(eight.element.checked).toBe(false)
    await eight.setValue(true)
    expect(view.emitted('update:modelValue')).toEqual([[['1K', '2K', '4K', '8K']]])
    await view.setProps({ modelValue: ['8K'] })
    await eight.setValue(false)
    expect(eight.element.checked).toBe(true)
    expect(view.emitted('update:modelValue')).toHaveLength(1)
    view.unmount()
  })

  it('keeps the 8K tier visible in both the label and mixed-size breakdown', () => {
    const row = { image_size: '8K', image_size_breakdown: { '8K': 2, '1K': 1 } } as UsageLog
    expect(formatImageBillingSize(row, key => key)).toBe('8K')
    expect(formatImageSizeBreakdown(row)).toBe('1K x 1, 8K x 2')
  })
})
