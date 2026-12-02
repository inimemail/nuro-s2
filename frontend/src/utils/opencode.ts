export type OpenCodeMode = 'go' | 'zen'
// Fallback catalog from the selected upstream v0.2.5 revision. Account mappings
// and live model discovery remain authoritative.
export const openCodeModels = [
  'grok-4.7', 'grok-4.6', 'gpt-5.6-luna', 'glm-5.3-flash', 'glm-5.3', 'glm-5.2', 'glm-5.1',
  'kimi-k3', 'kimi-k2.7-code', 'kimi-k2.6', 'longcat-2.0',
  'deepseek-v4-pro', 'deepseek-v4-flash', 'deepseek-v4-flash-vision-exp',
  'mimo-v2.5', 'mimo-v2.5-pro', 'minimax-m3', 'minimax-m2.7', 'minimax-m2.5',
  'muse-spark-1.3-contributor', 'muse-spark-1.2-contributor',
  'qwen3.8-max', 'qwen3.8-flash', 'qwen3.7-max', 'qwen3.7-plus', 'qwen3.6-plus',
  'hy4-preview', 'hy3', 'omen-alpha'
]
export type ProviderProtocol = 'responses' | 'anthropic' | 'chat_completions'
export interface OpenCodeRule { pattern: string; protocol: ProviderProtocol; protocols?: ProviderProtocol[] }

const protocols: readonly ProviderProtocol[] = ['responses', 'anthropic', 'chat_completions']

function isProviderProtocol(value: unknown): value is ProviderProtocol {
  return protocols.some(protocol => protocol === value)
}

// Older imports can put the primary protocol first in the protocol list.
export function readOpenCodeRules(value: unknown): OpenCodeRule[] | null {
  if (!Array.isArray(value)) return null
  return value.map((item): OpenCodeRule => {
    if (!item || typeof item !== 'object') return { pattern: '', protocol: 'chat_completions' }
    const stored = item as Record<string, unknown>
    const alternatives = Array.isArray(stored.protocols) ? stored.protocols.filter(isProviderProtocol) : []
    const protocol = isProviderProtocol(stored.protocol) ? stored.protocol : alternatives[0]
    const pattern = typeof stored.pattern === 'string' ? stored.pattern : ''
    if (!protocol) return { pattern: '', protocol: 'chat_completions' }
    const others = [...new Set(alternatives.filter(candidate => candidate !== protocol))]
    return others.length ? { pattern, protocol, protocols: others } : { pattern, protocol }
  })
}

export function openCodeBaseURL(mode: OpenCodeMode, protocol = 'chat_completions'): string {
  return `https://opencode.ai/zen${mode === 'go' ? '/go' : ''}/${protocol === 'anthropic' ? 'anthropic' : 'v1'}`
}

export function defaultOpenCodeRules(mode: OpenCodeMode): OpenCodeRule[] {
  return [
    ...(mode === 'zen' ? [{ pattern: 'qwen3.8-max', protocol: 'chat_completions' as const }] : []),
    { pattern: 'grok-*', protocol: 'responses' },
    { pattern: 'gpt-*', protocol: 'responses' },
    { pattern: 'muse-spark-*', protocol: 'responses' },
    { pattern: 'qwen*', protocol: 'anthropic' },
    { pattern: mode === 'zen' ? 'claude-*' : 'minimax-*', protocol: 'anthropic' }
  ]
}

export function validOpenCodeRules(rules: OpenCodeRule[] | null): boolean {
  return rules === null || (rules.length <= 64 && rules.every(rule =>
    rule.pattern.trim().length > 0 && rule.pattern.trim().length <= 128 &&
    /^[^\s*]+\*?$|^\*$/.test(rule.pattern.trim()) &&
    isProviderProtocol(rule.protocol) &&
    (!rule.protocols || (rule.protocols.length <= 3 &&
      rule.protocols.every(isProviderProtocol)))))
}
