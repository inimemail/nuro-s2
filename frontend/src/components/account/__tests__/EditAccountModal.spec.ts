import { describe, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'

const { updateAccountMock, previewUpstreamGroupMock, checkMixedChannelRiskMock, authStoreMock, syncUpstreamModelsMock, webSearchConfigMock } = vi.hoisted(() => ({
  updateAccountMock: vi.fn(),
  previewUpstreamGroupMock: vi.fn(),
  syncUpstreamModelsMock: vi.fn(),
  webSearchConfigMock: vi.fn().mockResolvedValue({ enabled: false, providers: [] }),
  checkMixedChannelRiskMock: vi.fn(),
  authStoreMock: { isSimpleMode: true }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
    showInfo: vi.fn()
  })
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => authStoreMock
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      update: updateAccountMock,
      previewUpstreamGroup: previewUpstreamGroupMock,
      syncUpstreamModels: syncUpstreamModelsMock,
      checkMixedChannelRisk: checkMixedChannelRiskMock
    },
    settings: {
      getWebSearchEmulationConfig: webSearchConfigMock,
      getSettings: vi.fn().mockResolvedValue({})
    },
    tlsFingerprintProfiles: {
      list: vi.fn().mockResolvedValue([])
    }
  }
}))

vi.mock('@/api/admin/accounts', () => ({
  getAntigravityDefaultModelMapping: vi.fn()
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key
    })
  }
})

import EditAccountModal from '../EditAccountModal.vue'
import OpenAIPlanTypeSelect from '../OpenAIPlanTypeSelect.vue'
import OpenCodeSettings from '../OpenCodeSettings.vue'

const BaseDialogStub = defineComponent({
  name: 'BaseDialog',
  props: {
    show: {
      type: Boolean,
      default: false
    }
  },
  template: '<div v-if="show"><slot /><slot name="footer" /></div>'
})

const ModelWhitelistSelectorStub = defineComponent({
  name: 'ModelWhitelistSelector',
  props: {
    accountId: Number,
    syncDisabledReason: String,
    modelValue: {
      type: Array,
      default: () => []
    }
  },
  emits: ['update:modelValue'],
  template: `
    <div>
      <button
        type="button"
        data-testid="rewrite-to-snapshot"
        @click="$emit('update:modelValue', ['gpt-5.2-2025-12-11'])"
      >
        rewrite
      </button>
      <span data-testid="model-whitelist-value">
        {{ Array.isArray(modelValue) ? modelValue.join(',') : '' }}
      </span>
    </div>
  `
})

const SelectStub = defineComponent({
  name: 'SelectStub',
  props: {
    modelValue: {
      type: [String, Number, Boolean, null],
      default: ''
    },
    options: {
      type: Array,
      default: () => []
    }
  },
  emits: ['update:modelValue'],
  template: `
    <select
      v-bind="$attrs"
      :value="modelValue"
      @change="$emit('update:modelValue', $event.target.value)"
    >
      <option v-for="option in options" :key="option.value" :value="option.value">
        {{ option.label }}
      </option>
    </select>
  `
})

const GroupSelectorStub = defineComponent({
  name: 'GroupSelector',
  props: {
    modelValue: {
      type: Array,
      default: () => []
    }
  },
  emits: ['update:modelValue'],
  template: `
    <button
      type="button"
      data-testid="remove-last-group"
      @click="$emit('update:modelValue', modelValue.slice(0, -1))"
    >
      remove
    </button>
  `
})

function buildGroup(
  id: number,
  name: string,
  guardLimit: number | null = null,
  guardMin: number | null = null
) {
  return {
    id,
    name,
    platform: 'openai',
    status: 'active',
    upstream_billing_guard_max_multiplier: guardLimit,
    upstream_billing_guard_min_multiplier: guardMin
  } as any
}

function buildAccount() {
  return {
    id: 1,
    name: 'OpenAI Key',
    notes: '',
    platform: 'openai',
    type: 'apikey',
    credentials: {
      api_key: 'sk-test',
      base_url: 'https://api.openai.com',
      model_mapping: {
        'gpt-5.2': 'gpt-5.2'
      }
    },
    extra: {},
    proxy_id: null,
    concurrency: 1,
    priority: 1,
    rate_multiplier: 1,
    status: 'active',
    group_ids: [],
    expires_at: null,
    auto_pause_on_expired: false
  } as any
}

function buildVertexAccount() {
  return {
    id: 2,
    name: 'Vertex SA',
    notes: '',
    platform: 'gemini',
    type: 'service_account',
    credentials: {
      service_account_json: '{"type":"service_account","client_email":"sa@example.iam.gserviceaccount.com","private_key":"-----BEGIN PRIVATE KEY-----\\nMIIE\\n-----END PRIVATE KEY-----\\n"}',
      project_id: 'demo-project',
      client_email: 'sa@example.iam.gserviceaccount.com',
      location: 'us-central1',
      tier_id: 'vertex'
    },
    extra: {},
    proxy_id: null,
    concurrency: 1,
    priority: 1,
    rate_multiplier: 1,
    status: 'active',
    group_ids: [],
    expires_at: null,
    auto_pause_on_expired: false
  } as any
}

function buildOpenAIOAuthAccount() {
  return {
    id: 3,
    name: 'OpenAI OAuth',
    notes: '',
    platform: 'openai',
    type: 'oauth',
    credentials: {
      access_token: 'oauth-token',
      model_mapping: {
        'gpt-5.2': 'gpt-5.2'
      },
      prompt_cache_boost_enabled: true,
      prompt_cache_boost_level: 'aggressive',
      prompt_cache_boost_upstream_hit_priority_enabled: true,
      prompt_cache_smart_routing_enabled: true,
      prompt_cache_account_relay_enabled: true,
      prompt_cache_key_optimization_enabled: true,
      prompt_cache_long_context_enhancement_enabled: true,
      openai_prompt_cache_creation_optimization_enabled: true,
      openai_prompt_cache_creation_optimization_mode: 'suppress',
      upstream_strong_isolation_enabled: true
    },
    extra: {},
    proxy_id: null,
    concurrency: 1,
    priority: 1,
    rate_multiplier: 1,
    status: 'active',
    group_ids: [],
    expires_at: null,
    auto_pause_on_expired: false
  } as any
}

function buildKimiResponsesAccount() {
  return {
    id: 4,
    name: 'Kimi Responses',
    notes: '',
    platform: 'kimi',
    type: 'apikey',
    credentials: {
      api_key: 'sk-kimi-test',
      base_url: 'https://api.moonshot.cn/v1'
    },
    extra: {
      cn_billing_mode: 'payg',
      cn_api_mode: 'responses'
    },
    proxy_id: null,
    concurrency: 1,
    priority: 1,
    rate_multiplier: 1,
    status: 'active',
    group_ids: [],
    expires_at: null,
    auto_pause_on_expired: false
  } as any
}

function buildAnthropicOAuthAccount() {
  return {
    id: 4,
    name: 'Anthropic OAuth',
    notes: '',
    platform: 'anthropic',
    type: 'oauth',
    credentials: {
      access_token: 'claude-token',
      anthropic_cache_boost_enabled: true,
      anthropic_cache_boost_level: 'aggressive',
      anthropic_cache_boost_upstream_hit_priority_enabled: true,
      anthropic_upstream_strong_isolation_enabled: true
    },
    extra: {},
    proxy_id: null,
    concurrency: 1,
    priority: 1,
    rate_multiplier: 1,
    status: 'active',
    group_ids: [],
    expires_at: null,
    auto_pause_on_expired: false
  } as any
}

function buildAnthropicAPIKeyAccount(poolMode = false) {
  return {
    id: 5,
    name: 'Anthropic Key',
    notes: '',
    platform: 'anthropic',
    type: 'apikey',
    credentials: {
      api_key: 'sk-ant-test',
      base_url: 'https://api.anthropic.com',
      ...(poolMode ? { pool_mode: true } : {}),
      anthropic_cache_boost_enabled: true,
      anthropic_cache_boost_level: 'aggressive',
      anthropic_cache_boost_upstream_hit_priority_enabled: true,
      anthropic_upstream_strong_isolation_enabled: true
    },
    extra: {},
    proxy_id: null,
    concurrency: 1,
    priority: 1,
    rate_multiplier: 1,
    status: 'active',
    group_ids: [],
    expires_at: null,
    auto_pause_on_expired: false
  } as any
}

function buildGrokOAuthAccount(mediaEligible?: boolean) {
  return {
    id: 6,
    name: 'Grok OAuth',
    notes: '',
    platform: 'grok',
    type: 'oauth',
    credentials: { access_token: 'grok-token' },
    extra: {
      ...(typeof mediaEligible === 'boolean' ? { grok_media_eligible: mediaEligible } : {}),
      grok_billing_snapshot: { weekly_status_code: 200, monthly_status_code: 200 },
      grok_quota_snapshot: { status_code: 200 },
      custom_grok_setting: 'keep'
    },
    proxy_id: null,
    concurrency: 1,
    priority: 1,
    rate_multiplier: 1,
    status: 'active',
    group_ids: [],
    expires_at: null,
    auto_pause_on_expired: false
  } as any
}

function mountModal(account = buildAccount(), groups: any[] = [], simpleMode = true) {
  authStoreMock.isSimpleMode = simpleMode
  return mount(EditAccountModal, {
    props: {
      show: true,
      account,
      proxies: [],
      groups
    },
    global: {
      stubs: {
        BaseDialog: BaseDialogStub,
        Select: SelectStub,
        Icon: true,
        ProxySelector: true,
        GroupSelector: GroupSelectorStub,
        ModelWhitelistSelector: ModelWhitelistSelectorStub
      }
    }
  })
}

describe('EditAccountModal', () => {
  it('can explicitly disable Codex HTTP compression for an existing OAuth account', async () => {
    const account = buildOpenAIOAuthAccount()
    account.extra.codex_request_compression = true
    updateAccountMock.mockReset().mockResolvedValue(account)
    const wrapper = mountModal(account)
    const toggle = wrapper.get('[role="switch"][aria-label="admin.accounts.openai.codexCompression"]')
    expect(toggle.attributes('aria-checked')).toBe('true')
    await toggle.trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledWith(account.id, expect.objectContaining({
      extra: expect.objectContaining({ codex_request_compression: false })
    }))
    wrapper.unmount()
  })

  it('displays the inherited Ollama Cloud model list without converting it to an explicit mapping on save', async () => {
    const account = {
      ...buildAccount(),
      platform: 'ollama_cloud' as const,
      credentials: { api_key: 'fixture-key', base_url: 'https://ollama.com/v1' },
      extra: { allowed_models: ['qwen3.5:397b', 'gpt-oss:120b'] }
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    const wrapper = mountModal(account)
    expect(wrapper.getComponent(ModelWhitelistSelectorStub).props('modelValue')).toEqual(['gpt-oss:120b', 'qwen3.5:397b'])
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledOnce()
    expect(updateAccountMock.mock.lastCall?.[1].credentials.model_mapping).toBeUndefined()
    wrapper.unmount()
  })

  it('keeps Ollama Cloud models disabled after the last explicit model is removed', async () => {
    const account = {
      ...buildAccount(),
      platform: 'ollama_cloud' as const,
      credentials: { api_key: 'fixture-key', model_mapping: { 'gpt-oss:120b': 'gpt-oss:120b' } },
      extra: { allowed_models: ['qwen3.5:397b'] }
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    const wrapper = mountModal(account)
    wrapper.getComponent(ModelWhitelistSelectorStub).vm.$emit('update:modelValue', [])
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock.mock.lastCall?.[1].credentials.model_mapping).toBeUndefined()
    expect(updateAccountMock.mock.lastCall?.[1].extra.allowed_models).toEqual([])
    wrapper.unmount()
  })

  it.each(['ollama_cloud', 'typesafe'] as const)('keeps %s disabled after clearing the list with a blank mapping row', async (platform) => {
    const account = {
      ...buildAccount(),
      platform,
      credentials: { api_key: 'fixture-key', model_mapping: { 'gpt-oss:120b': 'gpt-oss:120b' } },
      extra: { allowed_models: ['qwen3.5:397b'] }
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    const wrapper = mountModal(account)
    const choose = (key: string) => wrapper.findAll('button').find(button => button.text().trim() === 'admin.accounts.' + key)!.trigger('click')
    await choose('modelMapping')
    await choose('addMapping')
    await choose('modelWhitelist')
    wrapper.getComponent(ModelWhitelistSelectorStub).vm.$emit('update:modelValue', [])
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock.mock.lastCall?.[1].credentials.model_mapping).toBeUndefined()
    expect(updateAccountMock.mock.lastCall?.[1].extra.allowed_models).toEqual([])
    wrapper.unmount()
  })

  it('fills only confirmed upstream group fields and preserves the existing save payload', async () => {
    const account = buildAccount()
    account.notes = 'Keep my existing note'
    account.credentials.base_url = 'https://relay.example/v1'
    updateAccountMock.mockClear().mockResolvedValue(account)
    previewUpstreamGroupMock.mockReset().mockResolvedValue({ group_name: 'Relay group', group_description: 'Remote description' })

    const baseline = mountModal(account)
    await baseline.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    const baselinePayload = updateAccountMock.mock.lastCall?.[1]
    baseline.unmount()
    updateAccountMock.mockClear()

    const wrapper = mountModal(account)
    const button = (key: string) => wrapper.findAll('button').find(candidate => candidate.text() === `admin.accounts.upstreamBilling.groupPreview.${key}`)!
    await button('read').trigger('click')
    await flushPromises()
    expect(previewUpstreamGroupMock).toHaveBeenCalledWith(account.id, expect.any(AbortSignal))
    expect(wrapper.get<HTMLInputElement>('[data-tour="edit-account-form-name"]').element.value).toBe(account.name)
    expect(updateAccountMock).not.toHaveBeenCalled()

    await button('fillName').trigger('click')
    expect(wrapper.get<HTMLInputElement>('[data-tour="edit-account-form-name"]').element.value).toBe('Relay group')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledWith(account.id, { ...baselinePayload, name: 'Relay group' })
    wrapper.unmount()
  })

  it('cancels a pending group preview when switching accounts', async () => {
    let finishPreview!: (info: { group_name: string; group_description: string }) => void
    previewUpstreamGroupMock.mockReset().mockImplementation(() => new Promise(resolve => { finishPreview = resolve }))
    const account = buildAccount()
    const wrapper = mountModal(account)
    const read = wrapper.findAll('button').find(button => button.text() === 'admin.accounts.upstreamBilling.groupPreview.read')!
    await read.trigger('click')
    const signal = previewUpstreamGroupMock.mock.lastCall?.[1] as AbortSignal
    expect(signal.aborted).toBe(false)
    await wrapper.setProps({ account: { ...account, id: 99, name: 'Next account' } })
    expect(signal.aborted).toBe(true)
    finishPreview({ group_name: 'Late response', group_description: '' })
    await flushPromises()
    expect(wrapper.text()).not.toContain('Late response')
    expect(wrapper.get<HTMLInputElement>('[data-tour="edit-account-form-name"]').element.value).toBe('Next account')
    wrapper.unmount()
  })

  it('disables reading and filling during the save risk check and update', async () => {
    const account = buildAnthropicAPIKeyAccount()
    let finishCheck!: (result: { has_risk: boolean }) => void
    let finishUpdate!: (result: typeof account) => void
    checkMixedChannelRiskMock.mockReset().mockImplementation(() => new Promise(resolve => { finishCheck = resolve }))
    updateAccountMock.mockReset().mockImplementation(() => new Promise(resolve => { finishUpdate = resolve }))
    previewUpstreamGroupMock.mockReset().mockResolvedValue({ group_name: 'Relay group', group_description: 'Remote description' })
    const wrapper = mountModal(account)
    const button = (key: string) => wrapper.findAll('button').find(candidate => candidate.text() === `admin.accounts.upstreamBilling.groupPreview.${key}`)!
    await button('read').trigger('click')
    await flushPromises()
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    expect(checkMixedChannelRiskMock).toHaveBeenCalledOnce()
    expect(updateAccountMock).not.toHaveBeenCalled()
    for (const key of ['read', 'fillName', 'fillNotes']) {
      expect(button(key).element.disabled).toBe(true)
      await button(key).trigger('click')
    }
    finishCheck({ has_risk: false })
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledWith(account.id, expect.objectContaining({ name: account.name, notes: account.notes }))
    for (const key of ['read', 'fillName', 'fillNotes']) expect(button(key).element.disabled).toBe(true)
    expect(previewUpstreamGroupMock).toHaveBeenCalledOnce()
    finishUpdate(account)
    await flushPromises()
    wrapper.unmount()
  })

  it.each([undefined, null, '', ' '])('leaves missing manual multiplier %s blank when editing and saving', async (value) => {
    const account = buildAccount()
    account.extra = {
      upstream_billing_probe: { status: 'unsupported' },
      manual_upstream_multiplier: value
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    expect(wrapper.get<HTMLInputElement>('[data-testid="manual-upstream-multiplier"]').element.value).toBe('')
    expect(wrapper.text()).toContain('admin.accounts.upstreamBilling.manualMultiplierUnsupportedHint')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledOnce()
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.manual_upstream_multiplier).not.toBe(0)
  })

  it.each([0, 0.5])('clears the saved manual multiplier %s with null, not zero', async (value) => {
    const account = buildAccount()
    account.group_ids = [10]
    account.upstream_billing_guard_enabled = true
    account.extra = {
      upstream_billing_probe_enabled: true,
      upstream_billing_probe: { status: 'unsupported' },
      manual_upstream_multiplier: value
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account, [buildGroup(10, 'Primary', 1)])
    const input = wrapper.get<HTMLInputElement>('[data-testid="manual-upstream-multiplier"]')
    expect(input.element.value).toBe(String(value))
    await input.setValue('')
    expect(wrapper.text()).toContain('admin.accounts.upstreamBilling.manualMultiplierUnsupportedHint')
    expect(wrapper.get('[data-testid="upstream-billing-guard-group-10"]').text()).toContain('admin.accounts.upstreamBilling.guardWaitingFirstProbe')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledOnce()
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.manual_upstream_multiplier).toBeNull()
  })

  it.each([
    'https://gemini-relay.example/v1beta',
    'https://generativelanguage.googleapis.com'
  ])('preserves the existing Gemini tier when editing an unrelated field at %s', async (baseURL) => {
    const account = {
      ...buildAccount(),
      platform: 'gemini' as const,
      credentials: { api_key: 'test-key', base_url: baseURL, tier_id: 'AISTUDIO_PAID' }
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await wrapper.get('[data-tour="edit-account-form-name"]').setValue('Renamed Gemini')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledWith(account.id, expect.objectContaining({
      name: 'Renamed Gemini',
      credentials: expect.objectContaining({ tier_id: 'AISTUDIO_PAID' })
    }))
    wrapper.unmount()
  })

  it('reads the primary OpenCode protocol from a legacy protocol list', async () => {
    const account = buildKimiResponsesAccount()
    account.platform = 'opencode_go'
    account.credentials = {
      api_key: 'test-key',
      base_url: 'https://opencode.ai/zen/go/v1',
      protocol_rules: [{ pattern: 'gpt-*', protocols: ['responses', 'chat_completions'] }]
    }
    account.extra = { cn_api_mode: 'adaptive' }
    const wrapper = mountModal(account)
    expect(wrapper.getComponent(OpenCodeSettings).props('rules')).toEqual([
      { pattern: 'gpt-*', protocol: 'responses', protocols: ['chat_completions'] }
    ])
    wrapper.unmount()
  })

  it('offers saved model sync for a legacy adaptive connection and blocks it for an unsaved protocol', async () => {
    const account = buildKimiResponsesAccount()
    account.proxy_id = undefined
    account.credentials.base_url = 'https://relay.example/v1'
    account.extra = {
      cn_api_mode: 'adaptive',
      cn_api_base_urls: { anthropic: 'https://relay.example/anthropic' }
    }
    const wrapper = mountModal(account)
    const selector = wrapper.getComponent(ModelWhitelistSelectorStub)
    expect(selector.props('accountId')).toBe(account.id)
    expect(selector.props('syncDisabledReason')).toBeUndefined()
    await wrapper.get('[data-testid="cn-protocol-responses"]').trigger('click')
    expect(selector.props('syncDisabledReason')).toBe('admin.accounts.syncSaveConnectionFirst')
    wrapper.unmount()
  })

  it('round-trips OpenCode mode and rules and can restore default rules', async () => {
    const account = buildKimiResponsesAccount()
    account.platform = 'opencode_go'
    account.credentials = { api_key: 'test-key', base_url: 'https://opencode.ai/zen/go/v1', account_mode: 'go', protocol_rules: [{ pattern: 'custom-*', protocol: 'responses' }] }
    account.extra = { cn_api_mode: 'adaptive' }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises()
    const settings = wrapper.getComponent(OpenCodeSettings)
    expect(settings.props('rules')).toEqual(account.credentials.protocol_rules)
    settings.vm.$emit('update:mode', 'zen')
    await flushPromises()
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    const credentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
    expect(credentials.account_mode).toBe('zen')
    expect(credentials.base_url).toBe('https://opencode.ai/zen/v1')
    expect(credentials.protocol_rules).toEqual(account.credentials.protocol_rules)
    settings.vm.$emit('update:rules', null)
    await flushPromises()
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock.mock.calls[1]?.[1]?.credentials.protocol_rules).toBeNull()
    wrapper.unmount()
  })
  it.each(['', 'business', 'enterprise', 'future_plan'])('preserves the %s tier when saving unrelated edits', async (tier) => {
    const account = buildOpenAIOAuthAccount()
    if (tier) account.credentials.plan_type = tier
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    expect(wrapper.getComponent(OpenAIPlanTypeSelect).props('modelValue')).toBe(tier)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    const credentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
    if (tier) expect(credentials.plan_type).toBe(tier)
    else expect(credentials).not.toHaveProperty('plan_type')
    wrapper.unmount()
  })

  it('allows clearing a saved tier to resume automatic detection', async () => {
    const account = buildOpenAIOAuthAccount()
    account.credentials.plan_type = 'enterprise'
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await wrapper.getComponent(OpenAIPlanTypeSelect).get('select').setValue('')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).not.toHaveProperty('plan_type')
    wrapper.unmount()
  })

  it('preserves and submits a saved Kimi Responses protocol', async () => {
    const account = buildKimiResponsesAccount()
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises()

    expect(wrapper.get('[data-testid="cn-protocol-responses"]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('input[placeholder="https://api.moonshot.cn/v1"]')).toBeTruthy()
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).toMatchObject({ cn_api_mode: 'responses' })
  })

  it.each([0, 50000])('submits OAuth timeout stages with stage-one compatibility scalars (guard offset %i)', async (offset) => {
    const account = buildOpenAIOAuthAccount()
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises()

    await wrapper.get('[data-testid="oauth-first-token-timeout-placeholder-toggle"]').trigger('click')
    await wrapper.get('[data-testid="stage-1-placeholder"]').setValue(1200)
    await wrapper.get('[data-testid="stage-1-guard"]').setValue(6000 + offset)
    await wrapper.get('[data-testid="stage-2-guard"]').setValue(10000 + offset)
    await wrapper.get('[data-testid="stage-3-guard"]').setValue(15000 + offset)
    await wrapper.get('[data-testid="stage-4-guard"]').setValue(30000 + offset)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).toMatchObject({
      openai_oauth_chatgpt_first_token_timeout_placeholder_enabled: true,
      openai_oauth_chatgpt_first_token_timeout_placeholder_ms: 1200,
      openai_oauth_chatgpt_first_token_timeout_placeholder_guard_enabled: true,
      openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms: 6000 + offset,
      openai_oauth_chatgpt_first_token_timeout_placeholder_stages: [
        { stage: 1, placeholder_ms: 1200, guard_max_ms: 6000 + offset },
        { stage: 2, placeholder_ms: 3000, guard_max_ms: 10000 + offset },
        { stage: 3, placeholder_ms: 5000, guard_max_ms: 15000 + offset },
        { stage: 4, placeholder_ms: 10000, guard_max_ms: 30000 + offset }
      ]
    })
  })

  it('resets saved API key timeout placeholder stages after disabling and enabling again', async () => {
    const account = buildAccount()
    account.extra = {
      openai_apikey_first_token_timeout_placeholder_enabled: true,
      openai_apikey_first_token_timeout_placeholder_ms: 1200,
      openai_apikey_first_token_timeout_placeholder_guard_enabled: true,
      openai_apikey_first_token_timeout_placeholder_guard_max_ms: 3600,
      openai_apikey_first_token_timeout_placeholder_stages: [
        { stage: 1, placeholder_ms: 1200, guard_max_ms: 3600 },
        { stage: 2, placeholder_ms: 1800, guard_max_ms: 5200 }
      ]
    }
    const wrapper = mountModal(account)
    await flushPromises()

    expect(wrapper.find('[data-testid="stage-2-placeholder"]').exists()).toBe(true)
    const toggle = wrapper.get('[data-testid="apikey-first-token-timeout-placeholder-toggle"]')
    await toggle.trigger('click')
    await toggle.trigger('click')

    expect((wrapper.get('[data-testid="stage-1-placeholder"]').element as HTMLInputElement).value).toBe('800')
    expect((wrapper.get('[data-testid="stage-1-guard"]').element as HTMLInputElement).value).toBe('5000')
    expect((wrapper.get('[data-testid="stage-2-placeholder"]').element as HTMLInputElement).value).toBe('3000')
    expect((wrapper.get('[data-testid="stage-2-guard"]').element as HTMLInputElement).value).toBe('10000')
    expect((wrapper.get('[data-testid="stage-3-placeholder"]').element as HTMLInputElement).value).toBe('5000')
    expect((wrapper.get('[data-testid="stage-3-guard"]').element as HTMLInputElement).value).toBe('15000')
    expect((wrapper.get('[data-testid="stage-4-placeholder"]').element as HTMLInputElement).value).toBe('10000')
    expect((wrapper.get('[data-testid="stage-4-guard"]').element as HTMLInputElement).value).toBe('30000')
  })

  it('omits an unchanged Grok media eligibility override', async () => {
    const account = buildGrokOAuthAccount(false)
    updateAccountMock.mockReset().mockResolvedValue(account)
    const wrapper = mountModal(account)

    expect(wrapper.get<HTMLSelectElement>('[data-testid="grok-media-eligibility-select"]').element.value).toBe('disabled')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]).not.toHaveProperty('extra')
  })

  it('sends only null when returning a Grok media override to automatic mode', async () => {
    const account = buildGrokOAuthAccount(false)
    updateAccountMock.mockReset().mockResolvedValue(account)
    const wrapper = mountModal(account)

    await wrapper.get('[data-testid="grok-media-eligibility-select"]').setValue('auto')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.grok_media_eligible).toBeNull()
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('grok_billing_snapshot')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('grok_quota_snapshot')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.custom_grok_setting).toBe('keep')
  })

  it('submits an explicit Grok media allow override without unrelated scheduler fields', async () => {
    const account = buildGrokOAuthAccount()
    updateAccountMock.mockReset().mockResolvedValue(account)
    const wrapper = mountModal(account)

    await wrapper.get('[data-testid="grok-media-eligibility-select"]').setValue('enabled')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    const payload = updateAccountMock.mock.calls[0]?.[1]
    expect(payload?.extra?.grok_media_eligible).toBe(true)
    expect(payload).not.toHaveProperty('upstream_billing_guard_group_limits')
  })

  it('renders prompt cache boost and upstream isolation controls for OpenAI OAuth accounts', async () => {
    const wrapper = mountModal(buildOpenAIOAuthAccount())

    expect(wrapper.text()).toContain('admin.accounts.promptCacheBoost')
    expect(wrapper.text()).toContain('admin.accounts.promptCacheBoostAggressive')
    expect(wrapper.text()).toContain('admin.accounts.promptCacheBoostUpstreamHitPriority')
    expect(wrapper.text()).toContain('admin.accounts.promptCacheSmartRouting')
    expect(wrapper.text()).toContain('admin.accounts.promptCacheAccountRelay')
    expect(wrapper.text()).toContain('admin.accounts.promptCacheKeyOptimization')
    expect(wrapper.text()).toContain('admin.accounts.promptCacheLongContextEnhancement')
    expect(wrapper.text()).toContain('admin.accounts.promptCacheCreationOptimization')
    expect(wrapper.text()).toContain('admin.accounts.upstreamStrongIsolation')
  })

  it('submits prompt cache boost and upstream isolation settings for OpenAI OAuth accounts', async () => {
    const account = buildOpenAIOAuthAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.prompt_cache_boost_enabled).toBe(true)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.prompt_cache_boost_level).toBe('aggressive')
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.prompt_cache_boost_upstream_hit_priority_enabled).toBe(true)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.prompt_cache_smart_routing_enabled).toBe(true)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.prompt_cache_account_relay_enabled).toBe(true)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.prompt_cache_key_optimization_enabled).toBe(true)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.prompt_cache_long_context_enhancement_enabled).toBe(true)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.openai_prompt_cache_creation_optimization_enabled).toBe(true)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.openai_prompt_cache_creation_optimization_mode).toBe('suppress')
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.upstream_strong_isolation_enabled).toBe(true)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).not.toHaveProperty('pool_mode')
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).not.toHaveProperty('pool_soft_cooldown_enabled')
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).not.toHaveProperty('image_pool_mode')
  })

  it('shows and submits cache creation optimization for a non-pool OpenAI API Key account', async () => {
    const account = buildAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    expect(wrapper.text()).toContain('admin.accounts.promptCacheCreationOptimization')
    expect(wrapper.text()).not.toContain('admin.accounts.promptCacheBoostHint')

    await wrapper.get('[data-testid="prompt-cache-creation-optimization-toggle"]').trigger('click')
    expect(wrapper.get('[data-testid="prompt-cache-creation-mode-reduce"]').attributes('aria-pressed')).toBe('true')
    await wrapper.get('[data-testid="prompt-cache-creation-mode-input_125"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    const credentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
    expect(credentials?.openai_prompt_cache_creation_optimization_enabled).toBe(true)
    expect(credentials?.openai_prompt_cache_creation_optimization_mode).toBe('input_125')
    expect(credentials).not.toHaveProperty('pool_mode')
  })

  it('loads mode C only for the account that explicitly saved it', async () => {
    const account = buildAccount()
    account.credentials.openai_prompt_cache_creation_optimization_enabled = true
    account.credentials.openai_prompt_cache_creation_optimization_mode = 'free'
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    expect(wrapper.get('[data-testid="prompt-cache-creation-optimization-toggle"]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('[data-testid="prompt-cache-creation-mode-free"]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('[data-testid="prompt-cache-creation-mode-reduce"]').attributes('aria-pressed')).toBe('false')
  })

  it('renders group protection thresholds as read-only account state', async () => {
    const account = buildAccount()
    const groups = [buildGroup(10, 'Primary', 1), buildGroup(20, 'Backup')]
    account.group_ids = [10, 20]
    account.upstream_billing_guard_enabled = true
    account.extra = { upstream_billing_probe_enabled: true }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account, groups)
    expect(wrapper.get('[data-testid="upstream-billing-guard-group-10"]').text()).toContain('admin.accounts.upstreamBilling.guardLimitDetail')
    expect(wrapper.get('[data-testid="upstream-billing-guard-group-20"]').text()).toContain('admin.accounts.upstreamBilling.groupNotConfigured')
    expect(wrapper.get('[data-testid="upstream-billing-guard-group-10"]').find('input').exists()).toBe(false)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock.mock.calls[0]?.[1]?.upstream_billing_probe_enabled).toBe(true)
    expect(updateAccountMock.mock.calls[0]?.[1]).not.toHaveProperty('upstream_billing_guard_enabled')
    expect(updateAccountMock.mock.calls[0]?.[1]).not.toHaveProperty('upstream_billing_guard_group_limits')
  })

  it('submits an account-group override while preserving group defaults', async () => {
    const account = buildAccount()
    const group = buildGroup(10, 'Primary', 2)
    account.group_ids = [10]
    account.groups = [group]
    account.account_groups = [{
      account_id: 1,
      group_id: 10,
      priority: 1,
      upstream_billing_guard_max_multiplier: 1.5,
      upstream_billing_guard_override_max_multiplier: 1.5,
      created_at: '2026-07-17T00:00:00Z',
      group
    }]
    account.upstream_billing_guard_enabled = true
    account.extra = { upstream_billing_probe_enabled: true }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account, [group])
    const override = wrapper.get('input[aria-label="admin.accounts.upstreamBilling.overrideLabel"]')
    expect(override.attributes('step')).toBe('0.001')
    await override.setValue('0.065')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock.mock.calls[0]?.[1]?.upstream_billing_guard_group_limits).toEqual({ '10': 0.065 })
  })

  it('only enables overrides for group bounds that are configured', () => {
    const account = buildAccount()
    const maxOnly = buildGroup(10, 'Maximum only', 2)
    const minOnly = buildGroup(20, 'Minimum only', null, 0.5)
    account.group_ids = [10, 20]

    const wrapper = mountModal(account, [maxOnly, minOnly])

    expect(wrapper.get<HTMLInputElement>('[data-testid="upstream-billing-guard-min-override-10"]').element.disabled).toBe(true)
    expect(wrapper.get<HTMLInputElement>('[data-testid="upstream-billing-guard-max-override-10"]').element.disabled).toBe(false)
    expect(wrapper.get<HTMLInputElement>('[data-testid="upstream-billing-guard-min-override-20"]').element.disabled).toBe(false)
    expect(wrapper.get<HTMLInputElement>('[data-testid="upstream-billing-guard-max-override-20"]').element.disabled).toBe(true)
  })

  it('rejects equal account-group protection overrides before submitting', async () => {
    const account = buildAccount()
    const group = buildGroup(10, 'Primary', 2, 0.5)
    account.group_ids = [10]
    account.groups = [group]
    account.upstream_billing_guard_enabled = true
    account.extra = { upstream_billing_probe_enabled: true }
    updateAccountMock.mockReset()

    const wrapper = mountModal(account, [group])
    await wrapper.get('[data-testid="upstream-billing-guard-min-override-10"]').setValue('1.5')
    await wrapper.get('[data-testid="upstream-billing-guard-max-override-10"]').setValue('1.5')

    expect(wrapper.get('[data-testid="upstream-billing-guard-override-range-error-10"]').text())
      .toBe('admin.accounts.upstreamBilling.overrideRangeInvalid')

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock).not.toHaveBeenCalled()
  })

  it('does not resubmit a stale minimum override after the group minimum is cleared', async () => {
    const account = buildAccount()
    const currentGroup = buildGroup(10, 'Current', 2)
    const removedGroup = buildGroup(20, 'Removed', 2, 0.5)
    account.group_ids = [10, 20]
    account.groups = [currentGroup, removedGroup]
    account.account_groups = [{
      account_id: 1,
      group_id: 10,
      priority: 1,
      upstream_billing_guard_max_multiplier: 2,
      upstream_billing_guard_min_multiplier: null,
      upstream_billing_guard_override_min_multiplier: 0.8,
      created_at: '2026-07-17T00:00:00Z',
      group: currentGroup
    }, {
      account_id: 1,
      group_id: 20,
      priority: 2,
      upstream_billing_guard_max_multiplier: 2,
      upstream_billing_guard_min_multiplier: 0.5,
      created_at: '2026-07-17T00:00:00Z',
      group: removedGroup
    }]
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account, [currentGroup, removedGroup], false)
    await wrapper.get('[data-testid="remove-last-group"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock.mock.calls[0]?.[1]?.upstream_billing_guard_group_min_limits).toEqual({})
  })

  it('does not submit an unchanged account protection switch during an unrelated edit', async () => {
    const account = buildAccount()
    const groups = [buildGroup(10, 'Primary', 1)]
    account.group_ids = [10]
    account.upstream_billing_guard_enabled = true
    account.extra = { upstream_billing_probe_enabled: true }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account, groups)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock.mock.calls[0]?.[1]).not.toHaveProperty('upstream_billing_guard_enabled')
    expect(updateAccountMock.mock.calls[0]?.[1]?.upstream_billing_probe_enabled).toBe(true)
  })

  it('disables the protection switch when selected groups have no threshold', async () => {
    const account = buildAccount()
    const groups = [buildGroup(10, 'Primary')]
    account.group_ids = [10]
    account.upstream_billing_guard_enabled = false
    account.extra = { upstream_billing_probe_enabled: false }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account, groups)
    expect(wrapper.get('[data-testid="upstream-billing-guard-toggle"]').attributes('disabled')).toBeDefined()
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock.mock.calls[0]?.[1]).not.toHaveProperty('upstream_billing_guard_enabled')
  })

  it('removing an account group does not mutate group protection configuration', async () => {
    const account = buildAccount()
    const groups = [buildGroup(10, 'Primary', 1), buildGroup(20, 'Backup', 2)]
    account.group_ids = [10, 20]
    account.upstream_billing_guard_enabled = true
    account.extra = { upstream_billing_probe_enabled: true }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account, groups, false)
    await wrapper.get('[data-testid="remove-last-group"]').trigger('click')
    expect(wrapper.find('[data-testid="upstream-billing-guard-group-20"]').exists()).toBe(false)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock.mock.calls[0]?.[1]?.group_ids).toEqual([10])
    expect(updateAccountMock.mock.calls[0]?.[1]).not.toHaveProperty('upstream_billing_guard_group_limits')
    expect(updateAccountMock.mock.calls[0]?.[1]).not.toHaveProperty('upstream_billing_guard_enabled')
  })

  it('turns off protection when the last configured group is removed', async () => {
    const account = buildAccount()
    const groups = [buildGroup(10, 'Primary', 1)]
    account.group_ids = [10]
    account.upstream_billing_guard_enabled = true
    account.extra = { upstream_billing_probe_enabled: true }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account, groups, false)
    await wrapper.get('[data-testid="remove-last-group"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock.mock.calls[0]?.[1]?.group_ids).toEqual([])
    expect(updateAccountMock.mock.calls[0]?.[1]?.upstream_billing_guard_enabled).toBe(false)
  })

  it('disables only the account protection master switch', async () => {
    const account = buildAccount()
    const groups = [buildGroup(10, 'Primary', 1)]
    account.group_ids = [10]
    account.upstream_billing_guard_enabled = true
    account.extra = { upstream_billing_probe_enabled: true }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account, groups)
    await wrapper.get('[data-testid="upstream-billing-guard-toggle"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock.mock.calls[0]?.[1]?.upstream_billing_probe_enabled).toBe(true)
    expect(updateAccountMock.mock.calls[0]?.[1]?.upstream_billing_guard_enabled).toBe(false)
    expect(updateAccountMock.mock.calls[0]?.[1]).not.toHaveProperty('upstream_billing_guard_group_limits')
  })

  it('enables automatic probing when account protection is enabled', async () => {
    const account = buildAccount()
    const groups = [buildGroup(10, 'Primary', 1.5)]
    account.group_ids = [10]
    account.upstream_billing_guard_enabled = false
    account.extra = { upstream_billing_probe_enabled: false }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account, groups)
    await wrapper.get('[data-testid="upstream-billing-guard-toggle"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock.mock.calls[0]?.[1]?.upstream_billing_probe_enabled).toBe(true)
    expect(updateAccountMock.mock.calls[0]?.[1]?.upstream_billing_guard_enabled).toBe(true)
  })

  it('turns off account protection when its required automatic probe is disabled', async () => {
    const account = buildAccount()
    const groups = [buildGroup(10, 'Primary', 1)]
    account.group_ids = [10]
    account.upstream_billing_guard_enabled = true
    account.extra = { upstream_billing_probe_enabled: true }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account, groups)
    await wrapper.get('[data-testid="upstream-billing-auto-probe-toggle"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock.mock.calls[0]?.[1]?.upstream_billing_probe_enabled).toBe(false)
    expect(updateAccountMock.mock.calls[0]?.[1]?.upstream_billing_guard_enabled).toBe(false)
  })

  it('explicitly disables automatic rate sync instead of omitting the setting', async () => {
    const account = buildAccount()
    account.extra = {
      upstream_billing_probe_enabled: true,
      upstream_billing_rate_sync_enabled: true,
      upstream_billing_probe: { status: 'ok' }
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    expect(wrapper.get<HTMLInputElement>('[data-testid="account-rate-multiplier"]').element.disabled).toBe(true)
    await wrapper.get('[data-testid="upstream-billing-rate-sync"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    const payload = updateAccountMock.mock.calls[0]?.[1]
    expect(payload?.upstream_billing_probe_enabled).toBe(true)
    expect(payload?.upstream_billing_rate_sync_enabled).toBe(false)
    expect(payload?.rate_multiplier).toBe(1)
    expect(payload?.extra).not.toHaveProperty('upstream_billing_probe')
    expect(payload?.extra).not.toHaveProperty('upstream_billing_probe_enabled')
    expect(payload?.extra).not.toHaveProperty('upstream_billing_rate_sync_enabled')
  })

  it('persists the adaptive scheduling factor without changing the account billing rate', async () => {
    const account = buildAccount()
    account.extra = {
      adaptive_upstream_multiplier_factor: 0.1,
      upstream_billing_probe_enabled: true,
      upstream_billing_probe: {
        status: 'ok',
        data: { effective_rate_multiplier: 1.6 }
      }
    } as any
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    const factor = wrapper.get<HTMLInputElement>('[data-testid="adaptive-upstream-multiplier-factor"]')
    expect(factor.element.value).toBe('0.1')
    await factor.setValue('1')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    const payload = updateAccountMock.mock.calls[0]?.[1]
    expect(payload?.rate_multiplier).toBe(1)
    expect((payload?.extra as Record<string, unknown>)?.adaptive_upstream_multiplier_factor).toBeNull()
  })

  it('enables rate sync explicitly and leaves the managed multiplier out of the update', async () => {
    const account = buildAnthropicAPIKeyAccount()
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    await wrapper.get('[data-testid="upstream-billing-rate-sync"]').trigger('click')
    expect(wrapper.get<HTMLInputElement>('[data-testid="account-rate-multiplier"]').element.disabled).toBe(true)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    const payload = updateAccountMock.mock.calls[0]?.[1]
    expect(payload?.upstream_billing_probe_enabled).toBe(true)
    expect(payload?.upstream_billing_rate_sync_enabled).toBe(true)
    expect(payload).not.toHaveProperty('rate_multiplier')
  })

  it('removes both cache creation optimization credentials when the switch is turned off', async () => {
    const account = buildAccount()
    account.credentials.openai_prompt_cache_creation_optimization_enabled = true
    account.credentials.openai_prompt_cache_creation_optimization_mode = 'suppress'
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    expect(wrapper.get('[data-testid="prompt-cache-creation-optimization-toggle"]').attributes('aria-pressed')).toBe('true')
    await wrapper.get('[data-testid="prompt-cache-creation-optimization-toggle"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    const credentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
    expect(credentials).not.toHaveProperty('openai_prompt_cache_creation_optimization_enabled')
    expect(credentials).not.toHaveProperty('openai_prompt_cache_creation_optimization_mode')
  })

  it('resets cache creation optimization when switching from an enabled account to a disabled account', async () => {
    const enabledAccount = buildOpenAIOAuthAccount()
    const disabledAccount = buildAccount()
    disabledAccount.id = 6
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(disabledAccount)

    const wrapper = mountModal(enabledAccount)
    expect(wrapper.get('[data-testid="prompt-cache-creation-optimization-toggle"]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('[data-testid="prompt-cache-creation-mode-suppress"]').attributes('aria-pressed')).toBe('true')

    await wrapper.setProps({ account: disabledAccount })
    await flushPromises()

    expect(wrapper.get('[data-testid="prompt-cache-creation-optimization-toggle"]').attributes('aria-pressed')).toBe('false')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    const credentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
    expect(credentials).not.toHaveProperty('openai_prompt_cache_creation_optimization_enabled')
    expect(credentials).not.toHaveProperty('openai_prompt_cache_creation_optimization_mode')
  })

  it('persists advanced cache enhancements for OpenAI API Key text pools', async () => {
    const account = buildAccount()
    account.credentials = {
      ...account.credentials,
      pool_mode: true,
      prompt_cache_boost_enabled: true,
      prompt_cache_boost_level: 'aggressive',
      prompt_cache_boost_upstream_hit_priority_enabled: true,
      prompt_cache_smart_routing_enabled: true,
      prompt_cache_account_relay_enabled: true,
      prompt_cache_key_optimization_enabled: true,
      prompt_cache_long_context_enhancement_enabled: true
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    expect(wrapper.text()).toContain('admin.accounts.promptCacheAdvancedFeatures')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    const credentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
    expect(credentials?.pool_mode).toBe(true)
    expect(credentials?.prompt_cache_smart_routing_enabled).toBe(true)
    expect(credentials?.prompt_cache_account_relay_enabled).toBe(true)
    expect(credentials?.prompt_cache_key_optimization_enabled).toBe(true)
    expect(credentials?.prompt_cache_long_context_enhancement_enabled).toBe(true)
  })

  it('keeps advanced cache enhancements absent when all four switches are off', async () => {
    const oauth = buildOpenAIOAuthAccount()
    for (const key of [
      'prompt_cache_smart_routing_enabled',
      'prompt_cache_account_relay_enabled',
      'prompt_cache_key_optimization_enabled',
      'prompt_cache_long_context_enhancement_enabled'
    ]) {
      delete oauth.credentials[key]
    }
    const apiKey = buildAccount()
    apiKey.credentials = {
      ...apiKey.credentials,
      pool_mode: true,
      prompt_cache_boost_enabled: true,
      prompt_cache_boost_level: 'aggressive',
      prompt_cache_boost_upstream_hit_priority_enabled: true
    }

    for (const account of [oauth, apiKey]) {
      updateAccountMock.mockReset()
      checkMixedChannelRiskMock.mockReset()
      checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
      updateAccountMock.mockResolvedValue(account)
      const wrapper = mountModal(account)

      await wrapper.get('form#edit-account-form').trigger('submit.prevent')

      const credentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
      expect(credentials).not.toHaveProperty('prompt_cache_smart_routing_enabled')
      expect(credentials).not.toHaveProperty('prompt_cache_account_relay_enabled')
      expect(credentials).not.toHaveProperty('prompt_cache_key_optimization_enabled')
      expect(credentials).not.toHaveProperty('prompt_cache_long_context_enhancement_enabled')
      expect(credentials?.prompt_cache_boost_upstream_hit_priority_enabled).toBe(true)
      wrapper.unmount()
    }
  })

  it('submits independent Anthropic cache boost and isolation settings', async () => {
    const account = buildAnthropicOAuthAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    expect(wrapper.text()).toContain('admin.accounts.anthropicCacheBoost')
    expect(wrapper.text()).toContain('admin.accounts.promptCacheBoostUpstreamHitPriority')
    expect(wrapper.text()).toContain('admin.accounts.anthropicUpstreamStrongIsolation')
    expect(wrapper.find('[data-testid="pool-retry-status-codes"]').exists()).toBe(false)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    const credentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
    expect(credentials?.anthropic_cache_boost_enabled).toBe(true)
    expect(credentials?.anthropic_cache_boost_level).toBe('aggressive')
    expect(credentials?.anthropic_cache_boost_upstream_hit_priority_enabled).toBe(true)
    expect(credentials?.anthropic_upstream_strong_isolation_enabled).toBe(true)
    expect(credentials).not.toHaveProperty('prompt_cache_boost_enabled')
    expect(credentials).not.toHaveProperty('prompt_cache_boost_level')
    expect(credentials).not.toHaveProperty('prompt_cache_boost_upstream_hit_priority_enabled')
    expect(credentials).not.toHaveProperty('upstream_strong_isolation_enabled')
    expect(credentials).not.toHaveProperty('pool_mode_builtin_retry_enabled')
    expect(credentials).not.toHaveProperty('pool_mode_retry_status_codes')
  })

  it('does not expose Anthropic API key cache boost and isolation without pool mode', async () => {
    const account = buildAnthropicAPIKeyAccount(false)
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    expect(wrapper.text()).not.toContain('admin.accounts.anthropicCacheBoost')
    expect(wrapper.text()).not.toContain('admin.accounts.anthropicUpstreamStrongIsolation')

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    const credentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
    expect(credentials?.pool_mode).toBeUndefined()
    expect(credentials).not.toHaveProperty('anthropic_cache_boost_enabled')
    expect(credentials).not.toHaveProperty('anthropic_cache_boost_level')
    expect(credentials).not.toHaveProperty('anthropic_cache_boost_upstream_hit_priority_enabled')
    expect(credentials).not.toHaveProperty('anthropic_upstream_strong_isolation_enabled')
    expect(credentials).not.toHaveProperty('prompt_cache_boost_enabled')
    expect(credentials).not.toHaveProperty('prompt_cache_boost_upstream_hit_priority_enabled')
    expect(credentials).not.toHaveProperty('upstream_strong_isolation_enabled')
  })

  it('shows and submits Anthropic API Key upstream auth scheme from the base API Key section', async () => {
    const account = buildAnthropicAPIKeyAccount(false)
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    const field = wrapper.get('[data-testid="anthropic-apikey-auth-scheme-field"]')
    expect(field.text()).toContain('admin.accounts.anthropic.apiKeyAuthScheme')

    await wrapper.get('[data-testid="anthropic-apikey-auth-scheme-select"]').setValue('authorization_bearer')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.anthropic_apikey_auth_scheme).toBe(
      'authorization_bearer'
    )
  })

  it('clears Anthropic API Key upstream auth scheme when reset to x-api-key', async () => {
    const account = buildAnthropicAPIKeyAccount(false)
    account.extra = {
      anthropic_passthrough: true,
      anthropic_apikey_auth_scheme: 'authorization_bearer'
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    await wrapper.get('[data-testid="anthropic-apikey-auth-scheme-select"]').setValue('x_api_key')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const extra = updateAccountMock.mock.calls[0]?.[1]?.extra
    expect(extra?.anthropic_passthrough).toBe(true)
    expect(extra).not.toHaveProperty('anthropic_apikey_auth_scheme')
  })

  it('keeps Anthropic API key cache boost and isolation with pool mode', async () => {
    const account = buildAnthropicAPIKeyAccount(true)
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    expect(wrapper.text()).toContain('admin.accounts.anthropicCacheBoost')
    expect(wrapper.text()).toContain('admin.accounts.promptCacheBoostUpstreamHitPriority')
    expect(wrapper.text()).toContain('admin.accounts.anthropicUpstreamStrongIsolation')

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    const credentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
    expect(credentials?.pool_mode).toBe(true)
    expect(credentials?.anthropic_cache_boost_enabled).toBe(true)
    expect(credentials?.anthropic_cache_boost_level).toBe('aggressive')
    expect(credentials?.anthropic_cache_boost_upstream_hit_priority_enabled).toBe(true)
    expect(credentials?.anthropic_upstream_strong_isolation_enabled).toBe(true)
    expect(credentials).not.toHaveProperty('prompt_cache_boost_enabled')
    expect(credentials).not.toHaveProperty('prompt_cache_boost_upstream_hit_priority_enabled')
    expect(credentials).not.toHaveProperty('upstream_strong_isolation_enabled')
  })

  it('reopening the same account rehydrates the OpenAI whitelist from props', async () => {
    const account = buildAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toBe('gpt-5.2')

    await wrapper.get('[data-testid="rewrite-to-snapshot"]').trigger('click')
    expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toBe('gpt-5.2-2025-12-11')

    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })

    expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toBe('gpt-5.2')

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.model_mapping).toEqual({
      'gpt-5.2': 'gpt-5.2'
    })
  })

  it('preserves model mappings when editing the whitelist', async () => {
    const account = buildAccount()
    account.credentials.model_mapping = {
      'gpt-5.2': 'gpt-5.2',
      'gpt-latest': 'gpt-5.2'
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toBe('gpt-5.2')

    await wrapper.get('[data-testid="rewrite-to-snapshot"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.model_mapping).toEqual({
      'gpt-5.2-2025-12-11': 'gpt-5.2-2025-12-11',
      'gpt-latest': 'gpt-5.2'
    })
  })

  it('submits OpenAI compact mode and compact-only model mapping', async () => {
    const account = buildAccount()
    account.extra = {
      openai_compact_mode: 'force_on'
    }
    account.credentials = {
      ...account.credentials,
      compact_model_mapping: {
        'gpt-5.4': 'gpt-5.4-openai-compact'
      }
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_compact_mode).toBe('force_on')
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.compact_model_mapping).toEqual({
      'gpt-5.4': 'gpt-5.4-openai-compact'
    })
  })

  it('submits OpenAI APIKey Responses support override mode', async () => {
    const account = buildAccount()
    account.extra = {
      openai_responses_mode: 'force_chat_completions',
      openai_responses_supported: false
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    await wrapper.get('[data-testid="openai-responses-mode-select"]').setValue('force_responses')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_responses_mode).toBe('force_responses')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_responses_supported).toBe(false)
  })

  it('clears OpenAI APIKey Responses override when set back to auto', async () => {
    const account = buildAccount()
    account.extra = {
      openai_responses_mode: 'force_chat_completions',
      openai_responses_supported: true
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    await wrapper.get('[data-testid="openai-responses-mode-select"]').setValue('auto')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('openai_responses_mode')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_responses_supported).toBe(true)
  })

  it.each([
    { openai_capabilities: ['chat_completions', 'seedance'] },
    { openai_capabilities: { chat_completions: true, ' Seedance ': true } },
    { seedance_enabled: null, openai_capabilities: { chat_completions: true, seedance: true } }
  ])('preserves imported Seedance capability when saving other settings: %j', async (credentials) => {
    const account = buildAccount()
    Object.assign(account.credentials, credentials)
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.seedance_enabled).toBe(true)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.openai_capabilities).toEqual(['chat_completions'])
    wrapper.unmount()
  })

  it.each([
    { raw: [' Chat_Completions ', 'embeddings-disabled'], chat: true, embeddings: false },
    { raw: { ' EMBEDDINGS ': true, chat_completions: false }, chat: false, embeddings: true },
    { raw: { ' Chat_Completions ': true, embeddings: true }, chat: true, embeddings: true },
    { raw: ['seedance'], chat: false, embeddings: false },
    { raw: [], chat: false, embeddings: false },
    { raw: { chat_completions: false, embeddings: false }, chat: false, embeddings: false },
    { raw: null, chat: true, embeddings: true }
  ])('preserves imported endpoint and relay eligibility on edit: $raw', async ({ raw, chat, embeddings }) => {
    const account = buildAccount()
    account.credentials.openai_capabilities = raw
    account.extra = { codex_video_read_bridge: chat }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    const relay = wrapper.getComponent({ name: 'VideoRelayControl' }).get<HTMLInputElement>('input')
    expect(relay.element.disabled).toBe(!chat)
    expect(wrapper.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-chat_completions"]').element.checked).toBe(chat)
    expect(wrapper.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-embeddings"]').element.checked).toBe(embeddings)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const saved = updateAccountMock.mock.calls[0][1]
    const selected = [...(chat ? ['chat_completions'] : []), ...(embeddings ? ['embeddings'] : [])]
    expect(saved.credentials.openai_capabilities).toEqual(selected.length === 2 ? undefined : selected)
    expect(saved.extra?.codex_video_read_bridge === true).toBe(chat)
    if (Array.isArray(raw) && raw.includes('seedance')) expect(saved.credentials.seedance_enabled).toBe(true)
    wrapper.unmount()
  })

  it('submits OpenAI APIKey endpoint capabilities from credentials', async () => {
    const account = buildAccount()
    account.credentials.openai_capabilities = ['chat_completions']
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    expect(wrapper.findAll('input[type="checkbox"]').some((input) => (input.element as HTMLInputElement).checked)).toBe(true)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.openai_capabilities).toEqual([
      'chat_completions'
    ])
  })

  it('resets race settings while preserving normal pool settings when toggling race mode', async () => {
    const account = buildAccount()
    account.credentials = {
      ...account.credentials,
      pool_mode: true,
      pool_mode_retry_count: 3,
      upstream_concurrency_race_enabled: true,
      upstream_concurrency_race_retry_count: 20,
      upstream_concurrency_race_retry_delay_ms: 20
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    expect(wrapper.get('[data-testid="pool-mode-retry-count-label"]').text()).toBe('admin.accounts.upstreamConcurrencyRaceRetryCount')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.upstream_concurrency_race_max_elapsed_ms).toBe(1500)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.pool_mode_retry_count).toBe(3)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.upstream_concurrency_race_retry_count).toBe(20)

    updateAccountMock.mockClear()
    await wrapper.get('[data-testid="upstream-concurrency-race-toggle"]').trigger('click')
    expect(wrapper.get('[data-testid="pool-mode-retry-count-label"]').text()).toBe('admin.accounts.poolModeRetryCount')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).toMatchObject({
      pool_mode_retry_count: 3
    })
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).not.toHaveProperty('upstream_concurrency_race_enabled')
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).not.toHaveProperty('upstream_concurrency_race_retry_count')
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).not.toHaveProperty('upstream_concurrency_race_max_elapsed_ms')

    updateAccountMock.mockClear()
    await wrapper.get('[data-testid="upstream-concurrency-race-toggle"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).toMatchObject({
      upstream_concurrency_race_enabled: true,
      upstream_concurrency_race_retry_delay_ms: 5,
      upstream_concurrency_race_max_elapsed_ms: 1500,
      upstream_concurrency_race_retry_count: 20,
      pool_mode_retry_count: 3
    })
  })

  it('does not treat a legacy race total as the normal pool retry count', async () => {
    const account = buildAccount()
    account.credentials = {
      ...account.credentials,
      pool_mode: true,
      pool_mode_retry_count: 20,
      upstream_concurrency_race_enabled: true
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).toMatchObject({
      pool_mode_retry_count: 1,
      upstream_concurrency_race_retry_count: 20
    })
  })

  it('persists explicit retry status chips and the transient-error switch', async () => {
    const account = buildAccount()
    account.credentials = {
      ...account.credentials,
      pool_mode: true
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    expect(wrapper.get('[data-testid="pool-retry-status-code-401"]').exists()).toBe(true)
    await wrapper.get('[data-testid="pool-retry-remove-status-code-401"]').trigger('click')
    await wrapper.get('[data-testid="pool-retry-status-code-input"]').setValue('503')
    await wrapper.get('[data-testid="pool-retry-add-status-code"]').trigger('click')
    await wrapper.get('[data-testid="pool-mode-builtin-retry-toggle"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).toMatchObject({
      pool_mode_retry_status_codes: [403, 429, 503],
      pool_mode_builtin_retry_enabled: false
    })
  })

	it('submits OpenAI quota auto-pause thresholds in extra', async () => {
	  const account = buildAccount()
	  account.extra = {
		auto_pause_5h_threshold: 0.9,
		auto_pause_7d_threshold: 0.8
	  }
	  updateAccountMock.mockReset()
	  checkMixedChannelRiskMock.mockReset()
	  checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
	  updateAccountMock.mockResolvedValue(account)

	  const wrapper = mountModal(account)

	  await wrapper.get('[data-testid="auto-pause-5h-threshold"]').setValue('95')
	  await wrapper.get('[data-testid="auto-pause-7d-threshold"]').setValue('96')
	  await wrapper.get('form#edit-account-form').trigger('submit.prevent')

	  expect(updateAccountMock).toHaveBeenCalledTimes(1)
	  expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.auto_pause_5h_threshold).toBe(0.95)
	  expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.auto_pause_7d_threshold).toBe(0.96)
	})

	it('submits OpenAI quota auto-pause disable flag in extra', async () => {
	  // Toggling the per-account disable flag must persist as auto_pause_5h_disabled
	  // so an admin can exempt one account from auto-pause even when a global default
	  // threshold is configured (otherwise leaving the threshold blank would silently
	  // fall back to the global default).
	  const account = buildAccount()
	  updateAccountMock.mockReset()
	  checkMixedChannelRiskMock.mockReset()
	  checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
	  updateAccountMock.mockResolvedValue(account)

	  const wrapper = mountModal(account)

	  await wrapper.get('[data-testid="auto-pause-5h-disabled"]').trigger('click')
	  await wrapper.get('form#edit-account-form').trigger('submit.prevent')

	  expect(updateAccountMock).toHaveBeenCalledTimes(1)
	  expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.auto_pause_5h_disabled).toBe(true)
	  expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.auto_pause_7d_disabled).toBeUndefined()
	})

  it('keeps at least one OpenAI APIKey endpoint capability selected', async () => {
    const account = buildAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    const chatCheckbox = wrapper.get<HTMLInputElement>(
      '[data-testid="openai-endpoint-capability-chat_completions"]'
    )
    const embeddingsCheckbox = wrapper.get<HTMLInputElement>(
      '[data-testid="openai-endpoint-capability-embeddings"]'
    )

    expect(chatCheckbox.element.checked).toBe(true)
    expect(embeddingsCheckbox.element.checked).toBe(true)

    await embeddingsCheckbox.setValue(false)

    expect(chatCheckbox.element.checked).toBe(true)
    expect(embeddingsCheckbox.element.checked).toBe(false)

    await chatCheckbox.setValue(false)

    expect(chatCheckbox.element.checked).toBe(true)
    expect(embeddingsCheckbox.element.checked).toBe(false)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.openai_capabilities).toEqual([
      'chat_completions'
    ])
  })

  it.each([false, true, undefined])('checks Responses support before enabling API key video relay (%s)', async (supported) => {
    const account = buildAccount()
    account.extra = { openai_responses_supported: supported }
    const wrapper = mountModal(account)
    const relay = wrapper.getComponent({ name: 'VideoRelayControl' })
    expect(relay.get<HTMLInputElement>('input').element.disabled).toBe(supported === false)
    wrapper.unmount()
  })

  it('disables text generation protocol when only embeddings requests are accepted', async () => {
    const account = buildAccount()
    account.credentials.openai_capabilities = ['embeddings']
    account.extra = {
      openai_responses_mode: 'force_responses',
      openai_responses_supported: true
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    const responsesModeSelect = wrapper.get<HTMLSelectElement>(
      '[data-testid="openai-responses-mode-select"]'
    )

    expect(responsesModeSelect.element.disabled).toBe(true)
    expect(wrapper.find('[data-testid="openai-responses-mode-not-applicable"]').exists()).toBe(true)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.openai_capabilities).toEqual([
      'embeddings'
    ])
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('openai_responses_mode')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_responses_supported).toBe(true)
  })

  it.each(['enabled', 'disabled', 'inherit'])('persists video policy %s without reviving cleared legacy keys', async (mode) => {
    const account = buildOpenAIOAuthAccount()
    account.extra = {
      codex_video_read_bridge: null,
      codex_video_read_bridge_enabled: true,
      openai: { codex_video_read_bridge: true, unrelated: 'keep' }
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    expect(wrapper.get('[data-testid="codex-video-read-bridge-inherit"]').attributes('aria-pressed')).toBe('true')
    await wrapper.get(`[data-testid="codex-video-read-bridge-${mode}"]`).trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    const saved = updateAccountMock.mock.calls[0]?.[1]?.extra
    expect(saved.openai).toEqual({ unrelated: 'keep' })
    expect(saved).not.toHaveProperty('codex_video_read_bridge_enabled')
    if (mode === 'inherit') expect(saved).not.toHaveProperty('codex_video_read_bridge')
    else expect(saved.codex_video_read_bridge).toBe(mode === 'enabled')
    await wrapper.setProps({ account: { ...account, extra: saved } })
    expect(wrapper.get(`[data-testid="codex-video-read-bridge-${mode}"]`).attributes('aria-pressed')).toBe('true')
  })

  it('submits account-level Codex image generation bridge override', async () => {
    const account = buildAccount()
    account.extra = {
      codex_image_generation_bridge: false,
      codex_image_generation_bridge_enabled: true
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    await wrapper.get('button[data-testid="codex-image-tool-enabled"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.codex_image_generation_bridge).toBe(true)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('codex_image_generation_bridge_enabled')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('codex_image_generation_explicit_tool_policy')
  })

  it('submits Codex image tool block mode as strip policy', async () => {
    const account = buildAccount()
    account.extra = {
      codex_image_generation_bridge: true
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    await wrapper.get('button[data-testid="codex-image-tool-block"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.codex_image_generation_explicit_tool_policy).toBe('strip')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('codex_image_generation_bridge')
  })

  it('allows saving apikey account when backend redacted api_key but credentials_status reports it exists', async () => {
    // 新前端 + 新后端：响应已脱敏，credentials 里没有 api_key，credentials_status.has_api_key=true
    const account = buildAccount()
    account.credentials = {
      base_url: 'https://api.openai.com',
      model_mapping: { 'gpt-5.2': 'gpt-5.2' }
    }
    account.credentials_status = { has_api_key: true }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    // 用户未输入新 key 时，payload 不应带 api_key，由后端合并保留旧值
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).not.toHaveProperty('api_key')
  })

  it('allows saving apikey account against legacy backend without credentials_status', async () => {
    // 新前端 + 旧后端：credentials_status 缺失，但 credentials.api_key 仍是明文，应允许保存
    const account = buildAccount()
    // 显式确保没有 credentials_status
    expect(account.credentials_status).toBeUndefined()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    // 旧后端响应未脱敏，原 api_key 会随 currentCredentials 一起传回去（旧行为，等价于无操作）
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.api_key).toBe('sk-test')
  })

  it('blocks apikey save when neither credentials_status nor legacy api_key indicates existence', async () => {
    const account = buildAccount()
    account.credentials = {
      base_url: 'https://api.openai.com'
    }
    // 既没有 credentials_status 也没有旧的 api_key
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).not.toHaveBeenCalled()
  })

  it('allows saving Vertex SA account when backend redacted service_account_json but credentials_status reports it exists', async () => {
    // 新前端 + 新后端：响应已脱敏，credentials 里没有 service_account_json，credentials_status.has_service_account_json=true
    const account = buildVertexAccount()
    account.credentials = {
      project_id: 'demo-project',
      client_email: 'sa@example.iam.gserviceaccount.com',
      location: 'us-central1',
      tier_id: 'vertex'
    }
    account.credentials_status = { has_service_account_json: true }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.project_id).toBe('demo-project')
  })

  it('allows saving Vertex SA account against legacy backend without credentials_status', async () => {
    // 新前端 + 旧后端：credentials_status 缺失，但 credentials.service_account_json 仍是明文，应允许保存
    const account = buildVertexAccount()
    expect(account.credentials_status).toBeUndefined()
    expect(account.credentials.service_account_json).toBeTruthy()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
  })

  it('blocks Vertex SA save when neither credentials_status nor legacy json indicates existence', async () => {
    const account = buildVertexAccount()
    account.credentials = {
      project_id: 'demo-project',
      client_email: 'sa@example.iam.gserviceaccount.com',
      location: 'us-central1',
      tier_id: 'vertex'
    }
    // 既没有 credentials_status 也没有旧的 service_account_json
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).not.toHaveBeenCalled()
  })
})


describe('v0.2.17 account settings', () => {
  it('saves OpenAI API key Messages search mode and keeps OAuth native', async () => {
    const account = buildAccount()
    account.extra = { web_search_emulation: 'disabled', unrelated_local_feature: true }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    webSearchConfigMock.mockResolvedValueOnce({ enabled: true, providers: [{ type: 'test' }] })
    const wrapper = mountModal(account)
    await flushPromises()
    const search = wrapper.get('select[aria-label="admin.accounts.anthropic.webSearchEmulation"]')
    expect((search.element as HTMLSelectElement).value).toBe('disabled')
    await search.setValue('enabled')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).toMatchObject({ web_search_emulation: 'enabled', unrelated_local_feature: true })
    wrapper.unmount()
    const oauth = mountModal(buildOpenAIOAuthAccount())
    expect(oauth.find('select[aria-label="admin.accounts.anthropic.webSearchEmulation"]').exists()).toBe(false)
  })

  it('shows fetched capabilities while retaining explicit Antigravity mappings', async () => {
    const account = buildAccount()
    account.platform = 'antigravity'
    account.type = 'oauth'
    account.credentials = { access_token: 'test-token', model_mapping: { 'gemini-4-argon-high': 'my-explicit-target' } }
    syncUpstreamModelsMock.mockReset().mockResolvedValue({
      models: ['gemini-4-argon-high', 'new-model'],
      metadata: { 'new-model': { display_name: 'New upstream model', supports_images: true, supports_thinking: true, max_tokens: 1000000 } }
    })
    const wrapper = mountModal(account)
    const sync = wrapper.findAll('button').find(button => button.text() === 'admin.accounts.syncUpstreamModels')!
    await sync.trigger('click')
    await flushPromises()
    expect(wrapper.findAll('input').map(input => (input.element as HTMLInputElement).value)).toContain('my-explicit-target')
    expect(wrapper.get('[data-testid="antigravity-model-capabilities"]').text()).toContain('New upstream model')
    expect(wrapper.text()).toContain('admin.accounts.modelCapabilityImages')
  })

  it('uses the newest Antigravity capabilities after replacing a pending sync', async () => {
    const account = buildAccount()
    account.platform = 'antigravity'
    account.type = 'oauth'
    account.credentials = { access_token: 'test-token', model_mapping: { alias: 'target' } }
    let resolveFirst!: (value: any) => void
    syncUpstreamModelsMock.mockReset()
      .mockReturnValueOnce(new Promise(resolve => { resolveFirst = resolve }))
      .mockResolvedValueOnce({ models: ['target'], metadata: { target: { display_name: 'Current capabilities' } } })
    const wrapper = mountModal(account)
    const sync = () => wrapper.findAll('button').find(button => button.text() === 'admin.accounts.syncUpstreamModels')!
    await sync().trigger('click')
    await wrapper.get('input[placeholder="admin.accounts.requestModel"]').setValue('edited-alias')
    resolveFirst({ models: ['target'], metadata: { target: { display_name: 'Stale capabilities' } } })
    await flushPromises()
    expect(wrapper.text()).toContain('admin.accounts.applyUpstreamModels')
    await sync().trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="antigravity-model-capabilities"]').text()).toContain('Current capabilities')
    expect(wrapper.text()).not.toContain('Stale capabilities')
    expect(wrapper.get<HTMLInputElement>('input[placeholder="admin.accounts.requestModel"]').element.value).toBe('edited-alias')
    wrapper.unmount()
  })

  it('clears previous capabilities when applying an Antigravity sync without metadata', async () => {
    const account = buildAccount()
    account.platform = 'antigravity'
    account.type = 'oauth'
    account.credentials = { access_token: 'test-token', model_mapping: { alias: 'target' } }
    let resolveSecond!: (value: any) => void
    syncUpstreamModelsMock.mockReset()
      .mockResolvedValueOnce({ models: ['target'], metadata: { target: { display_name: 'Previous capabilities' } } })
      .mockReturnValueOnce(new Promise(resolve => { resolveSecond = resolve }))
    const wrapper = mountModal(account)
    const sync = () => wrapper.findAll('button').find(button => button.text() === 'admin.accounts.syncUpstreamModels')!
    await sync().trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Previous capabilities')
    await sync().trigger('click')
    await wrapper.get('input[placeholder="admin.accounts.requestModel"]').setValue('edited-alias')
    resolveSecond({ models: ['target'] })
    await flushPromises()
    const apply = wrapper.findAll('button').find(button => button.text() === 'admin.accounts.applyUpstreamModels')!
    await apply.trigger('click')
    expect(wrapper.find('[data-testid="antigravity-model-capabilities"]').exists()).toBe(false)
    expect(wrapper.get<HTMLInputElement>('input[placeholder="admin.accounts.requestModel"]').element.value).toBe('edited-alias')
    wrapper.unmount()
  })
})
