import { describe, expect, it } from 'vitest'
import type { Account } from '@/types'
import { previewAccountTestTarget, sortAccountTestModels } from '../accountTestModels'

const model = (id: string, upstream_model?: string) => ({ id, display_name: id, type: 'model', created_at: '', upstream_model })
describe('account test model ordering', () => {
  it.each([0, 1, 100, 1000, 4096])('ranks %i aliases stably without mutating the input', size => {
    const rows = Array.from({ length: size }, (_, i) => model('alias-' + i, i % 3 ? 'unknown' : 'models/gpt-6.2-sol'))
    const original = rows.slice()
    const sorted = sortAccountTestModels(rows, 'openai')
    expect(sorted).toEqual([...original.filter((_, i) => i % 3 === 0), ...original.filter((_, i) => i % 3 !== 0)])
    expect(rows).toEqual(original)
  })
  it('keeps distinct requested aliases and removes only duplicate requested IDs', () => {
    const models = [model('old'), model('opus', 'claude-opus-5-5'), model('sol', 'gpt-6-sol'), model('gpt-6-sol'), model('old'), model('luna', 'gpt-6-luna'), model('grok-4.7')]
    expect(sortAccountTestModels(models, 'openai').map(m => m.id)).toEqual(['sol', 'gpt-6-sol', 'luna', 'opus', 'grok-4.7', 'old'])
    expect(models).toHaveLength(7)
  })
  it('does not insert unsupported models or reorder unrelated models', () => {
    expect(sortAccountTestModels([model('kimi-k2'), model('custom')], 'kimi').map(m => m.id)).toEqual(['kimi-k2', 'custom'])
    expect(sortAccountTestModels([model('gemini-2.5-pro'), model('gemini-2.5-flash-image')], 'gemini')[0].id).toBe('gemini-2.5-flash-image')
  })
  it('keeps the two published GPT-6.2 IDs above aliases mapped to them', () => {
    const models = [model('sol-alias', 'gpt-6.2-sol'), model('astra-alias', 'gpt-6.2-astra'), model('gpt-6.2-astra'), model('openai/gpt-6.2-sol')]
    expect(sortAccountTestModels(models, 'openai').map(m => m.id)).toEqual(['openai/gpt-6.2-sol', 'gpt-6.2-astra', 'sol-alias', 'astra-alias'])
    expect(sortAccountTestModels(models, 'anthropic').map(m => m.id)).toEqual(['sol-alias', 'openai/gpt-6.2-sol', 'astra-alias', 'gpt-6.2-astra'])
  })
  it('places GPT-6.3 Astra first only when the upstream lists it', () => {
    const models = [model('gpt-6.2-sol'), model('gpt-6.3-astra'), model('custom')]
    expect(sortAccountTestModels(models, 'openai').map(m => m.id)).toEqual(['gpt-6.3-astra', 'gpt-6.2-sol', 'custom'])
    expect(sortAccountTestModels([model('gpt-6.2-sol'), model('custom')], 'openai').map(m => m.id)).toEqual(['gpt-6.2-sol', 'custom'])
  })
})

describe('manual model preview', () => {
  it('uses the server result first and ignores old mappings when passthrough is enabled', () => {
    const account = {
      platform: 'openai', type: 'apikey', extra: { openai_passthrough: true, openai_passthrough_model_filter: true },
      credentials: { model_mapping: { '*': 'gpt-image-2', 'image-*': 'gemini-3-pro-image', 'image-one': 'gpt-5.4' } }
    } as unknown as Account
    expect(previewAccountTestTarget(account, 'image-one')).toBeUndefined()
    account.extra = { openai_passthrough: false, openai_oauth_passthrough: true }
    expect(previewAccountTestTarget(account, 'image-one')).toBe('gpt-5.4')
    expect(previewAccountTestTarget(account, 'image-two')).toBe('gemini-3-pro-image')
    expect(previewAccountTestTarget(account, 'text')).toBe('gpt-image-2')
    expect(previewAccountTestTarget(account, 'text', model('text'))).toBeUndefined()
    expect(previewAccountTestTarget(account, 'text', model('text', 'listed'))).toBe('listed')
  })
})
