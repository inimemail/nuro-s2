import type { Account } from '@/types'
import { isImagePoolModeAccount } from '@/utils/accountPoolMode'
import type { AccountTestModel } from '@/composables/useGrokAccountTest'

const gpt62Order = ['gpt-6.3-astra', 'gpt-6.2-sol', 'gpt-6.2-astra']
const additions = ['gpt-6.1-sol', 'gpt-6.1-terra', 'gpt-6-sol', 'gpt-6-luna', 'claude-sonnet-5-5', 'claude-opus-5-5', 'grok-4.7', 'grok-4.7-latest']
const geminiOrder = ['gemini-3.1-flash-image', 'gemini-2.5-flash-image', 'gemini-3.5-flash', 'gemini-2.5-flash', 'gemini-2.5-pro', 'gemini-3-flash-preview', 'gemini-3-pro-preview', 'gemini-2.0-flash']
export function sortAccountTestModels(models: AccountTestModel[], platform: string): AccountTestModel[] {
  const priorities = platform === 'typesafe'
    ? ['jev-latest']
    : [...gpt62Order, ...additions, ...(platform === 'openai' ? ['gpt-6-astra', 'gpt-6'] : ['gemini', 'antigravity'].includes(platform) ? geminiOrder : [])]
  const rank = (model: AccountTestModel) => {
    const ids = [model.id, model.upstream_model]
      .filter((id): id is string => Boolean(id))
      .map(id => id.trim().toLowerCase().replace(/^(openai|anthropic|xai|x-ai|grok|models)\//, ''))
    if (platform === 'openai') {
      const exactRank = gpt62Order.indexOf(ids[0])
      if (exactRank >= 0) return exactRank - gpt62Order.length
    }
    const ranks = ids.map(id => priorities.indexOf(id)).filter(index => index >= 0)
    return ranks.length > 0 ? Math.min(...ranks) : priorities.length
  }
  const seen = new Set<string>()
  const ranked: { model: AccountTestModel; priority: number }[] = []
  for (const model of models) {
    if (seen.has(model.id)) continue
    seen.add(model.id)
    ranked.push({ model, priority: rank(model) })
  }
  return ranked.sort((a, b) => a.priority - b.priority).map(entry => entry.model)
}

export function isAccountTestPassthrough(account: Account | null): boolean {
  if (account?.platform !== 'openai' || account.parent_account_id != null || isImagePoolModeAccount(account)) return false
  const extra = account.extra
  return typeof extra?.openai_passthrough === 'boolean' ? extra.openai_passthrough : extra?.openai_oauth_passthrough === true
}

// Listed entries already carry the server's decision. Only a newly typed
// API key alias needs a local preview of the longest matching prefix.
export function previewAccountTestTarget(account: Account | null, id: string, listed?: AccountTestModel): string | undefined {
  if (listed) return listed.upstream_model
  if (account?.platform !== 'openai' || account.type !== 'apikey' || !id) return
  if (isAccountTestPassthrough(account)) return
  const mapping = account.credentials?.model_mapping
  if (!mapping || typeof mapping !== 'object') return
  let best = -1
  let target: string | undefined
  for (const [pattern, value] of Object.entries(mapping)) {
    if (typeof value !== 'string') continue
    if (pattern === id) return value.trim()
    if (pattern.endsWith('*') && pattern.length > best && id.startsWith(pattern.slice(0, -1))) {
      best = pattern.length
      target = value.trim()
    }
  }
  return target
}

export function isOpenAIAccountTestImageModel(modelId: string, accountType: string): boolean {
  const id = modelId.trim().toLowerCase()
  if (id.startsWith('gpt-image-')) return true
  return accountType === 'apikey' && id.startsWith('gemini-') && (id.endsWith('-image') || id.includes('-image-'))
}

export type OpenAITestMode = 'default' | 'compact' | 'compact_legacy' | 'video_read'
export function openAITestModes(oauth: boolean, t: (key: string) => string) {
  return [
    { value: 'default', label: t('admin.accounts.openai.testModeDefault') },
    ...(oauth ? [{ value: 'video_read', label: t('admin.accounts.openai.videoProbe') }] : []),
    { value: 'compact', label: t('admin.accounts.openai.testModeCompact') },
    { value: 'compact_legacy', label: t('admin.accounts.openai.testModeCompactLegacy') }
  ]
}
