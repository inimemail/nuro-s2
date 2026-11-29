import type { Account } from '@/types'

const normalizeUsageRefreshValue = (value: unknown): string => {
  if (value == null) return ''
  return String(value)
}

export const buildOpenAIUsageRefreshKey = (account: Pick<Account, 'id' | 'platform' | 'type' | 'updated_at' | 'last_used_at' | 'rate_limit_reset_at' | 'extra'>): string => {
  if (account.platform !== 'openai' || account.type !== 'oauth') {
    return ''
  }

  const extra = account.extra ?? {}
  return [
    account.id,
    account.updated_at,
    account.last_used_at,
    account.rate_limit_reset_at,
    extra.codex_auto_reset_mode,
    extra.codex_reset_credits,
    extra.codex_reset_credits_supported,
    extra.codex_reset_credits_updated_at,
    extra.codex_usage_updated_at,
    extra.codex_5h_used_percent,
    extra.codex_5h_reset_at,
    extra.codex_5h_reset_after_seconds,
    extra.codex_5h_window_minutes,
    extra.codex_7d_used_percent,
    extra.codex_7d_reset_at,
    extra.codex_7d_reset_after_seconds,
    extra.codex_7d_window_minutes
  ].map(normalizeUsageRefreshValue).join('|')
}

export const buildUpstreamBillingGuardRefreshKey = (
  account: Pick<Account, 'upstream_billing_guard_enabled' | 'upstream_billing_guard_observed_multiplier' | 'account_groups' | 'extra'>
): string => {
  const bindings = (account.account_groups ?? [])
    .map((binding) => {
      const group = binding.group
      const hasGroupBounds = group != null && (
        Object.prototype.hasOwnProperty.call(group, 'upstream_billing_guard_max_multiplier') ||
        Object.prototype.hasOwnProperty.call(group, 'upstream_billing_guard_min_multiplier')
      )
      const groupMin = hasGroupBounds ? group?.upstream_billing_guard_min_multiplier : ''
      const groupMax = hasGroupBounds ? group?.upstream_billing_guard_max_multiplier : ''
      return [binding.group_id, binding.upstream_billing_guard_min_multiplier, binding.upstream_billing_guard_override_min_multiplier, groupMin, binding.upstream_billing_guard_max_multiplier, binding.upstream_billing_guard_override_max_multiplier, groupMax].map(normalizeUsageRefreshValue).join(':')
    })
    .sort()
  return [
    account.upstream_billing_guard_enabled,
    account.upstream_billing_guard_observed_multiplier,
    account.extra?.adaptive_upstream_multiplier_factor,
    account.extra?.upstream_billing_probe_enabled,
    ...bindings
  ].map(normalizeUsageRefreshValue).join('|')
}

export const buildPassiveAccountUsageRefreshKey = (
  account: Pick<Account, 'id' | 'platform' | 'type' | 'updated_at' | 'last_used_at' | 'rate_limit_reset_at' | 'session_window_start' | 'session_window_end' | 'session_window_status' | 'extra' | 'credentials'>
): string => {
  if (account.platform === 'openai') return buildOpenAIUsageRefreshKey(account)
  const claude = account.platform === 'anthropic' && (account.type === 'oauth' || account.type === 'setup-token')
  if (!claude && account.platform !== 'gemini') return ''
  const extra = account.extra ?? {}
  return JSON.stringify([
    account.id, account.platform, account.type, account.last_used_at, account.rate_limit_reset_at,
    account.session_window_start, account.session_window_end, account.session_window_status,
    ...(claude ? [
      extra.session_window_utilization, extra.passive_usage_sampled_at,
      extra.passive_usage_7d_utilization, extra.passive_usage_7d_reset,
      extra.passive_usage_7d_oi_utilization, extra.passive_usage_7d_oi_reset,
    ] : [account.credentials?.tier_id]),
  ])
}
