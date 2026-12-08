import type { Account } from '@/types'
import { readOpenCodeRules, type OpenCodeRule, type ProviderProtocol } from './opencode'

const providers = {
  command_code: { label: 'Command Code', host: 'api.commandcode.ai', baseURL: 'https://api.commandcode.ai/provider/v1' },
  cline: { label: 'Cline', host: 'api.cline.bot', baseURL: 'https://api.cline.bot/api/v1' },
  ollama_cloud: { label: 'Ollama Cloud', host: 'ollama.com', baseURL: 'https://ollama.com/v1' }
} as const

export const additionalProviderOptions = [
  { value: 'command_code', label: providers.command_code.label },
  { value: 'cline', label: providers.cline.label },
  { value: 'ollama_cloud', label: providers.ollama_cloud.label }
] as const

export function getAdditionalProvider(platform?: string) {
  if (platform === 'command_code' || platform === 'cline' || platform === 'ollama_cloud') return providers[platform]
}

export type ProviderProtocolMode = 'adaptive' | ProviderProtocol
export const providerProtocolOptions = [
  { value: 'chat_completions', label: 'chatCompletions', icon: 'chat' },
  { value: 'anthropic', label: 'anthropic', icon: 'sparkles' },
  { value: 'responses', label: 'responses', icon: 'terminal' }
] as const

export interface ProviderConnection {
  mode: ProviderProtocolMode
  endpoints: Record<ProviderProtocol, string>
  rules: OpenCodeRule[] | null
  ollamaMode?: 'ollama_legacy' | 'ollama_credits'
  monthlyCredit?: number | null
}

export function providerConnection(platform: string, credentials: Record<string, unknown> = {}): ProviderConnection {
  const chat = getAdditionalProvider(platform)?.baseURL ?? ''
  const configuredMode = credentials.api_protocol
  const mode: ProviderProtocolMode = configuredMode === 'chat_completions' ||
    (platform !== 'cline' && (configuredMode === 'anthropic' || configuredMode === 'responses'))
    ? configuredMode
    : 'adaptive'
  const endpoints = {
    chat_completions: chat,
    anthropic: platform === 'ollama_cloud' ? 'https://ollama.com' : platform === 'command_code' ? 'https://api.commandcode.ai/provider' : '',
    responses: platform === 'cline' ? '' : chat
  }
  const rawEndpoints = credentials.api_base_urls as Record<string, unknown> | undefined
  const legacyBase = typeof credentials.base_url === 'string' ? credentials.base_url.trim() : ''
  for (const { value } of providerProtocolOptions) {
    const configured = rawEndpoints?.[value]
    if (typeof configured === 'string' && configured.trim()) endpoints[value] = configured.trim()
    if (legacyBase && (mode === value || (platform === 'cline' && value === 'chat_completions'))) endpoints[value] = legacyBase
    if (legacyBase && mode === 'adaptive' && !configured && endpoints[value]) {
      endpoints[value] = value === 'anthropic' ? legacyBase.replace(/\/v1\/?$/, '') : legacyBase
    }
  }
  const settings: ProviderConnection = { mode, endpoints, rules: readOpenCodeRules(credentials.protocol_rules) }
  if (platform === 'ollama_cloud') {
    settings.ollamaMode = credentials.account_mode === 'ollama_credits' ? 'ollama_credits' : 'ollama_legacy'
    const credit = Number(credentials.monthly_credit_usd)
    settings.monthlyCredit = Number.isFinite(credit) && credit > 0 ? credit : null
  }
  return settings
}

export function applyProviderConnection(credentials: Record<string, unknown>, platform: string, settings: ProviderConnection) {
  const defaults = providerConnection(platform).endpoints
  const protocols = platform === 'cline' ? providerProtocolOptions.slice(0, 1) : providerProtocolOptions
  const endpoints = Object.fromEntries(protocols.map(({ value }) => [value, settings.endpoints[value].trim() || defaults[value]]))
  credentials.api_protocol = settings.mode
  credentials.account_mode = platform === 'ollama_cloud' ? settings.ollamaMode ?? 'ollama_legacy' : 'payg'
  if (platform === 'ollama_cloud') {
    credentials.monthly_credit_usd = settings.ollamaMode === 'ollama_credits' ? settings.monthlyCredit ?? null : null
  }
  credentials.base_url = endpoints[settings.mode === 'adaptive' ? 'chat_completions' : settings.mode]
  credentials.api_base_urls = endpoints
  if (platform === 'command_code') credentials.protocol_rules = settings.rules
}

export function supportsAdditionalProviderUsage(platform: string, baseURL: string): boolean {
  const provider = getAdditionalProvider(platform)
  if (!provider || platform === 'ollama_cloud') return false
  try {
    const endpoint = new URL(baseURL || provider.baseURL)
    return endpoint.protocol === 'https:' && endpoint.hostname === provider.host &&
      !endpoint.username && !endpoint.password && !endpoint.port
  } catch {
    return false
  }
}

export function ollamaUsageBaseURL(account: Account): string {
  if (account.type !== 'apikey' || !['openai', 'anthropic', 'kimi', 'zhipu', 'deepseek', 'minimax', 'ollama_cloud'].includes(account.platform)) return ''
  const credentials = account.credentials
  const endpoints = credentials?.api_base_urls as Record<string, unknown> | undefined
  const normalize = (value: unknown) => typeof value === 'string' ? value.trim().replace(/\/+$/, '').toLowerCase() : ''
  let base = normalize(credentials?.base_url)
  if (account.platform === 'ollama_cloud') base = normalize(endpoints?.chat_completions) || base || providers.ollama_cloud.baseURL
  return base === 'https://ollama.com' || base === 'https://ollama.com/v1' ? base : ''
}
