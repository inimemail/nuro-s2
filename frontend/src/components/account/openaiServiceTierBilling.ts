export const OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_EXTRA_KEY =
  'openai_ignore_default_service_tier_downgrade' as const

const OFFICIAL_OPENAI_API_HOST = 'api.openai.com'

export function isCustomOpenAIBaseUrl(raw: string | null | undefined): boolean {
  const value = (raw ?? '').trim()
  if (!value) return false
  try {
    const url = new URL(value)
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return false
    const hostname = url.hostname.toLowerCase().replace(/\.$/, '')
    return Boolean(hostname && !url.username && !url.password && hostname !== OFFICIAL_OPENAI_API_HOST)
  } catch {
    return false
  }
}
