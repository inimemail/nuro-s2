import { describe, expect, it, vi, beforeEach } from 'vitest'
import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'

const { createAccountMock, checkMixedChannelRiskMock } = vi.hoisted(() => ({
  createAccountMock: vi.fn(),
  checkMixedChannelRiskMock: vi.fn()
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
    showInfo: vi.fn(),
    showWarning: vi.fn()
  })
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({
    isSimpleMode: true
  })
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      create: createAccountMock,
      checkMixedChannelRisk: checkMixedChannelRiskMock,
      generateAuthUrl: vi.fn(),
      exchangeCode: vi.fn(),
      importCodexSession: vi.fn(),
      refreshOpenAIToken: vi.fn(),
      startOpenAIDeviceAuth: vi.fn(),
      exchangeOpenAIDeviceAuth: vi.fn()
    },
    settings: {
      getWebSearchEmulationConfig: vi.fn().mockResolvedValue({ enabled: false, providers: [] }),
      getSettings: vi.fn().mockResolvedValue({})
    },
    tlsFingerprintProfiles: {
      list: vi.fn().mockResolvedValue([])
    },
    gemini: {
      generateAuthUrl: vi.fn(),
      exchangeCode: vi.fn(),
      getCapabilities: vi.fn().mockResolvedValue({ ai_studio_oauth_enabled: false })
    },
    antigravity: {
      generateAuthUrl: vi.fn(),
      exchangeCode: vi.fn(),
      refreshAntigravityToken: vi.fn()
    },
    grok: {
      generateAuthUrl: vi.fn(),
      exchangeCode: vi.fn(),
      refreshGrokToken: vi.fn()
    }
  }
}))

vi.mock('@/api/admin/accounts', () => ({
  getAntigravityDefaultModelMapping: vi.fn().mockResolvedValue([])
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

import CreateAccountModal from '../CreateAccountModal.vue'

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
    syncCredentials: Object,
    modelValue: {
      type: Array,
      default: () => []
    }
  },
  emits: ['update:modelValue'],
  template: '<div data-testid="model-whitelist-stub" />'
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

function mountModal() {
  return mount(CreateAccountModal, {
    props: {
      show: true,
      proxies: [],
      groups: []
    },
    global: {
      stubs: {
        BaseDialog: BaseDialogStub,
        ConfirmDialog: true,
        Select: SelectStub,
        Icon: true,
        ProxySelector: true,
        ProxyAdBanner: true,
        GroupSelector: true,
        OAuthAuthorizationFlow: true,
        ModelWhitelistSelector: ModelWhitelistSelectorStub,
        QuotaLimitCard: true
      }
    }
  })
}

describe('CreateAccountModal', () => {
  beforeEach(() => {
    createAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    createAccountMock.mockResolvedValue({})
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
  })

  it.each([
    ['Command Code', 'command_code', 'https://api.commandcode.ai/provider/v1'],
    ['Cline', 'cline', 'https://api.cline.bot/api/v1'],
    ['Ollama Cloud', 'ollama_cloud', 'https://ollama.com/v1']
  ])('creates a %s API Key account with its own upstream', async (label, platform, baseURL) => {
    const wrapper = mountModal()
    const options = wrapper.get('[data-tour="account-form-platform"]').findAll('button')
    expect(options).toHaveLength(14)
    await options.find(button => button.text() === label)!.trigger('click')
    await flushPromises()
    await wrapper.get('input[data-tour="account-form-name"]').setValue(label)
    await wrapper.get('input[type="password"][placeholder="admin.accounts.apiKeyRequired"]').setValue('fixture-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({
      platform,
      type: 'apikey',
      credentials: expect.objectContaining({ base_url: baseURL, api_key: 'fixture-key' })
    }))
    const credentials = createAccountMock.mock.lastCall?.[0].credentials
    if (platform === 'ollama_cloud') {
      expect(credentials).toEqual(expect.objectContaining({
        account_mode: 'ollama_legacy',
        model_mapping: expect.objectContaining({ 'gpt-oss:120b': 'gpt-oss:120b' })
      }))
    } else {
      expect(credentials?.model_mapping).toBeUndefined()
    }
    wrapper.unmount()
  })

  it('preserves an explicitly cleared Ollama Cloud model list when creating the account', async () => {
    const wrapper = mountModal()
    await wrapper.get('[data-testid="platform-button-ollama_cloud"]').trigger('click')
    await flushPromises()
    await wrapper.get('input[data-tour="account-form-name"]').setValue('Disabled model list')
    await wrapper.get('input[type="password"][placeholder="admin.accounts.apiKeyRequired"]').setValue('fixture-key')
    const choose = (key: string) => wrapper.findAll('button').find(button => button.text().trim() === 'admin.accounts.' + key)!.trigger('click')
    await choose('modelMapping')
    await choose('addMapping')
    await choose('modelWhitelist')
    wrapper.getComponent(ModelWhitelistSelectorStub).vm.$emit('update:modelValue', [])
    await flushPromises()
    expect(wrapper.text()).toContain('admin.accounts.emptyModelList')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock.mock.lastCall?.[0].credentials.model_mapping).toBeUndefined()
    expect(createAccountMock.mock.lastCall?.[0].extra.allowed_models).toEqual([])
    wrapper.unmount()
  })

  it('saves the upstream request ID with an API key account', async () => {
    const wrapper = mountModal()
    await wrapper.get('[data-testid="platform-button-cline"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-tour="account-form-name"]').setValue('Cline relay')
    await wrapper.get('input[type="password"][placeholder="admin.accounts.apiKeyRequired"]').setValue('fixture-key')
    await wrapper.get('[data-testid="upstream-request-id-header"]').setValue('X-Relay-Request-ID')
    await wrapper.get('#create-account-form').trigger('submit')
    await flushPromises()
    expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({
      extra: expect.objectContaining({ upstream_request_id_header: 'X-Relay-Request-ID' })
    }))
    wrapper.unmount()
  })

  it('clears the previous provider key on switching and keeps all platform choices', async () => {
    const wrapper = mountModal()
    const picker = wrapper.get('[data-tour="account-form-platform"]')
    expect(picker.findAll('button').map(button => button.text())).toEqual([
      'Anthropic', 'OpenAI', 'Gemini', 'Antigravity', 'Grok', 'TypeSafe / Jev', 'Kimi', 'Zhipu GLM',
      'DeepSeek', 'MiniMax', 'OpenCode', 'Command Code', 'Cline', 'Ollama Cloud'
    ])
    await picker.findAll('button').find(button => button.text() === 'Command Code')!.trigger('click')
    const password = () => wrapper.get<HTMLInputElement>('input[type="password"][placeholder="admin.accounts.apiKeyRequired"]')
    await password().setValue('old-fixture-key')
    await picker.findAll('button').find(button => button.text() === 'Cline')!.trigger('click')
    expect(password().element.value).toBe('')
    expect(picker.get('[aria-pressed="true"]').text()).toBe('Cline')
    expect(wrapper.findAll('details summary').some(summary => summary.text() === 'admin.accounts.openCode.rules')).toBe(false)
    wrapper.unmount()
  })

  it('saves a pinned Command Code protocol with independent endpoints', async () => {
    const wrapper = mountModal()
    await wrapper.get('[data-testid="platform-button-command_code"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="provider-endpoint-chat_completions"]').setValue('https://chat.example/v1')
    await wrapper.get('[data-testid="provider-endpoint-responses"]').setValue('https://responses.example/v1')
    await wrapper.get('[data-testid="provider-protocol-responses"]').trigger('click')
    expect(wrapper.find('[data-testid="provider-endpoint-anthropic"]').exists()).toBe(false)
    await wrapper.get('input[data-tour="account-form-name"]').setValue('Command Code')
    await wrapper.get('input[type="password"][placeholder="admin.accounts.apiKeyRequired"]').setValue('fixture-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock.mock.lastCall?.[0]?.credentials).toMatchObject({
      api_protocol: 'responses',
      base_url: 'https://responses.example/v1',
      api_base_urls: {
        chat_completions: 'https://chat.example/v1',
        anthropic: 'https://api.commandcode.ai/provider',
        responses: 'https://responses.example/v1'
      }
    })
    wrapper.unmount()
  })

  it('shows and submits Anthropic API Key upstream auth scheme from the base API Key section', async () => {
    const wrapper = mountModal()

    await wrapper.findAll('button').find((button) => button.text().includes('admin.accounts.claudeConsole'))!.trigger('click')
    await flushPromises()

    const field = wrapper.get('[data-testid="anthropic-apikey-auth-scheme-field"]')
    expect(field.text()).toContain('admin.accounts.anthropic.apiKeyAuthScheme')

    await wrapper.get('input[data-tour="account-form-name"]').setValue('Anthropic Bearer Key')
    await wrapper.get('input[placeholder="sk-ant-..."]').setValue('sk-ant-test')
    await wrapper.get('[data-testid="anthropic-apikey-auth-scheme-select"]').setValue('authorization_bearer')
    expect(wrapper.getComponent(ModelWhitelistSelectorStub).props('syncCredentials')).toMatchObject({
      platform: 'anthropic',
      type: 'apikey',
      api_key: 'sk-ant-test',
      anthropic_apikey_auth_scheme: 'authorization_bearer'
    })
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]).toMatchObject({
      name: 'Anthropic Bearer Key',
      platform: 'anthropic',
      type: 'apikey',
      credentials: {
        base_url: 'https://api.anthropic.com',
        api_key: 'sk-ant-test'
      },
      extra: {
        anthropic_kiro: false,
        anthropic_apikey_auth_scheme: 'authorization_bearer'
      }
    })
  })

  it('does not submit Anthropic API Key upstream auth scheme when x-api-key is selected', async () => {
    const wrapper = mountModal()

    await wrapper.findAll('button').find((button) => button.text().includes('admin.accounts.claudeConsole'))!.trigger('click')
    await flushPromises()

    await wrapper.get('input[data-tour="account-form-name"]').setValue('Anthropic Default Key')
    await wrapper.get('input[placeholder="sk-ant-..."]').setValue('sk-ant-test')
    await wrapper.get('[data-testid="anthropic-apikey-auth-scheme-select"]').setValue('x_api_key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('anthropic_apikey_auth_scheme')
  })

  it('keeps the video bridge override out of API key credentials after switching from OAuth', async () => {
    const wrapper = mountModal()
    await wrapper.findAll('button').find(button => button.text().trim() === 'OpenAI')!.trigger('click')
    await flushPromises()
    const selector = '[data-testid="create-codex-video-read-bridge-select"]'
    expect((wrapper.get(selector).element as HTMLSelectElement).value).toBe('inherit')
    await wrapper.get(selector).setValue('enabled')
    await wrapper.findAll('button').find(button => button.text().includes('API Key'))!.trigger('click')
    await flushPromises()
    expect(wrapper.find(selector).exists()).toBe(false)
    await wrapper.get('input[data-tour="account-form-name"]').setValue('OpenAI Key')
    await wrapper.get('input[placeholder="sk-proj-..."]').setValue('sk-test')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock).toHaveBeenCalledTimes(1)
    const payload = createAccountMock.mock.calls[0]?.[0]
    expect(payload?.extra ?? {}).not.toHaveProperty('codex_video_read_bridge')
    expect(payload?.credentials).not.toHaveProperty('codex_video_read_bridge')
  })

  it('submits cache creation optimization for a non-pool OpenAI API Key account', async () => {
    const wrapper = mountModal()

    await wrapper.findAll('button').find((button) => button.text().trim() === 'OpenAI')!.trigger('click')
    await wrapper.findAll('button').find((button) => button.text().includes('API Key'))!.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('admin.accounts.promptCacheCreationOptimization')
    await wrapper.get('input[data-tour="account-form-name"]').setValue('OpenAI Key')
    await wrapper.get('input[placeholder="sk-proj-..."]').setValue('sk-test')
    await wrapper.get('[data-testid="prompt-cache-creation-optimization-toggle"]').trigger('click')
    await wrapper.get('[data-testid="prompt-cache-creation-mode-suppress"]').trigger('click')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]).toMatchObject({
      platform: 'openai',
      type: 'apikey',
      credentials: {
        openai_prompt_cache_creation_optimization_enabled: true,
        openai_prompt_cache_creation_optimization_mode: 'suppress'
      }
    })
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).not.toHaveProperty('pool_mode')
  })

  it('requires explicit relay tier opt-in for the current custom endpoint', async () => {
    const wrapper = mountModal()
    await wrapper.findAll('button').find((button) => button.text().trim() === 'OpenAI')!.trigger('click')
    await wrapper.findAll('button').find((button) => button.text().includes('API Key'))!.trigger('click')
    const baseURL = wrapper.get('input[placeholder="https://api.openai.com"]')
    const toggle = wrapper.get('[data-testid="openai-relay-service-tier-toggle"]')
    expect(toggle.attributes('disabled')).toBeDefined()
    await baseURL.setValue('https://relay.example/v1')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-checked')).toBe('true')
    await baseURL.setValue('https://other-relay.example/v1')
    expect(toggle.attributes('aria-checked')).toBe('false')
    await toggle.trigger('click')
    await wrapper.get('input[data-tour="account-form-name"]').setValue('Custom relay')
    await wrapper.get('input[placeholder="sk-proj-..."]').setValue('fixture-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock.mock.calls[0]?.[0]).toMatchObject({
      credentials: { base_url: 'https://other-relay.example/v1' },
      extra: { openai_ignore_default_service_tier_downgrade: true }
    })
  })

  it('uses the TypeSafe base URL and API key defaults', async () => {
    const wrapper = mountModal()

    await wrapper.get('[data-testid="platform-button-typesafe"]').trigger('click')
    await flushPromises()

    expect(wrapper.get('input[placeholder="https://api.typesafe.ai"]')).toBeTruthy()
    await wrapper.get('input[data-tour="account-form-name"]').setValue('TypeSafe account')
    await wrapper.get('input[placeholder="ts-..."]').setValue('ts-test')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({
      name: 'TypeSafe account',
      platform: 'typesafe',
      type: 'apikey',
      credentials: expect.objectContaining({
        base_url: 'https://api.typesafe.ai',
        api_key: 'ts-test'
      }),
      upstream_billing_probe_enabled: false
    }))
  })

  it('does not write cache creation optimization credentials while the switch stays off', async () => {
    const wrapper = mountModal()

    await wrapper.findAll('button').find((button) => button.text().trim() === 'OpenAI')!.trigger('click')
    await wrapper.findAll('button').find((button) => button.text().includes('API Key'))!.trigger('click')
    await flushPromises()

    expect(wrapper.get('[data-testid="prompt-cache-creation-optimization-toggle"]').attributes('aria-pressed')).toBe('false')
    await wrapper.get('input[data-tour="account-form-name"]').setValue('OpenAI Default Key')
    await wrapper.get('input[placeholder="sk-proj-..."]').setValue('sk-test')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    const credentials = createAccountMock.mock.calls[0]?.[0]?.credentials
    expect(credentials).not.toHaveProperty('openai_prompt_cache_creation_optimization_enabled')
    expect(credentials).not.toHaveProperty('openai_prompt_cache_creation_optimization_mode')
  })

  it('resets API key timeout placeholder stages after disabling and enabling again', async () => {
    const wrapper = mountModal()

    await wrapper.findAll('button').find((button) => button.text().trim() === 'OpenAI')!.trigger('click')
    await wrapper.findAll('button').find((button) => button.text().includes('API Key'))!.trigger('click')
    await flushPromises()

    const toggle = wrapper.get('[data-testid="apikey-first-token-timeout-placeholder-toggle"]')
    await toggle.trigger('click')
    await wrapper.get('[data-testid="stage-1-placeholder"]').setValue(1200)
    await wrapper.get('[data-testid="stage-1-guard"]').setValue(3600)
    await wrapper.get('[data-testid="add-first-token-stage"]').trigger('click')
    expect(wrapper.find('[data-testid="stage-2-placeholder"]').exists()).toBe(true)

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

  it('submits the API key placeholder maximum with an uncapped guard', async () => {
    const wrapper = mountModal()

    await wrapper.findAll('button').find((button) => button.text().trim() === 'OpenAI')!.trigger('click')
    await wrapper.findAll('button').find((button) => button.text().includes('API Key'))!.trigger('click')
    await flushPromises()

    await wrapper.get('input[data-tour="account-form-name"]').setValue('OpenAI High Timeout Key')
    await wrapper.get('input[placeholder="sk-proj-..."]').setValue('sk-test')
    await wrapper.get('[data-testid="apikey-first-token-timeout-placeholder-toggle"]').trigger('click')
    await wrapper.get('[data-testid="stage-4-placeholder"]').setValue(100000)
    await wrapper.get('[data-testid="stage-4-guard"]').setValue(900000)
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).toMatchObject({
      openai_apikey_first_token_timeout_placeholder_ms: 800,
      openai_apikey_first_token_timeout_placeholder_guard_max_ms: 5000,
      openai_apikey_first_token_timeout_placeholder_stages: [
        { stage: 1, placeholder_ms: 800, guard_max_ms: 5000 },
        { stage: 2, placeholder_ms: 3000, guard_max_ms: 10000 },
        { stage: 3, placeholder_ms: 5000, guard_max_ms: 15000 },
        { stage: 4, placeholder_ms: 100000, guard_max_ms: 900000 }
      ]
    })
  })

  it('submits explicit OpenAI pool retry conditions without changing retry timing fields', async () => {
    const wrapper = mountModal()

    await wrapper.findAll('button').find((button) => button.text().trim() === 'OpenAI')!.trigger('click')
    await wrapper.findAll('button').find((button) => button.text().includes('API Key'))!.trigger('click')
    await flushPromises()

    await wrapper.get('input[data-tour="account-form-name"]').setValue('OpenAI Pool Key')
    await wrapper.get('input[placeholder="sk-proj-..."]').setValue('sk-test')
    await wrapper.get('[data-testid="pool-mode-toggle"]').trigger('click')
    await wrapper.get('[data-testid="pool-retry-remove-status-code-401"]').trigger('click')
    await wrapper.get('[data-testid="pool-mode-builtin-retry-toggle"]').trigger('click')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
      pool_mode: true,
      pool_mode_retry_status_codes: [403, 429],
      pool_mode_builtin_retry_enabled: false
    })
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).not.toHaveProperty(
      'upstream_concurrency_race_retry_delay_ms'
    )
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).not.toHaveProperty(
      'upstream_concurrency_race_max_elapsed_ms'
    )
  })

  it.each([false, true])('Kimi coding preset refreshes linked endpoints and preserves explicit overrides=%s', async (customAnthropic) => {
    const wrapper = mountModal()
    await wrapper.findAll('button').find((button) => button.text().trim() === 'Kimi')!.trigger('click')
    await flushPromises()

    expect(wrapper.get('[data-testid="cn-billing-coding-plan"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="cn-protocol-chat_completions"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="cn-protocol-anthropic"]').exists()).toBe(true)
    const baseUrl = wrapper.get('input[placeholder="https://api.moonshot.cn/v1"]')
    await baseUrl.setValue('https://gateway.example.test/kimi')
    if (customAnthropic) {
      await wrapper.get('[data-testid="cn-adaptive-base-url-anthropic"]').setValue('https://custom.example.test/anthropic')
    }
    await wrapper.get('[data-testid="cn-billing-coding-plan"]').trigger('click')
    expect((baseUrl.element as HTMLInputElement).value).toBe('https://gateway.example.test/kimi')
    await wrapper.get('[data-testid="cn-base-url-coding"]').trigger('click')
    await wrapper.get('input[data-tour="account-form-name"]').setValue('Kimi Coding')
    await wrapper.get('input[placeholder="sk-..."]').setValue('sk-kimi-test')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock.mock.calls[0]?.[0]).toMatchObject({
      platform: 'kimi',
      type: 'apikey',
      credentials: {
        base_url: 'https://api.kimi.com/coding/v1',
        api_key: 'sk-kimi-test',
        api_base_urls: {
          chat_completions: 'https://api.kimi.com/coding/v1',
          anthropic: customAnthropic ? 'https://custom.example.test/anthropic' : 'https://api.kimi.com/coding'
        }
      },
      extra: { cn_billing_mode: 'coding_plan', cn_api_mode: 'adaptive' }
    })
  })

  it('exposes and persists the Kimi Responses protocol', async () => {
    const wrapper = mountModal()
    await wrapper.findAll('button').find((button) => button.text().trim() === 'Kimi')!.trigger('click')
    await flushPromises()

    await wrapper.get('[data-testid="cn-protocol-responses"]').trigger('click')
    expect(wrapper.get('[data-testid="cn-base-url-kimiResponses"]').exists()).toBe(true)
    await wrapper.get('input[data-tour="account-form-name"]').setValue('Kimi Responses')
    await wrapper.get('input[placeholder="sk-..."]').setValue('sk-kimi-responses')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock.mock.calls[0]?.[0]).toMatchObject({
      platform: 'kimi',
      credentials: {
        base_url: 'https://api.moonshot.cn/v1',
        api_key: 'sk-kimi-responses'
      },
      extra: {
        cn_api_mode: 'responses'
      }
    })
  })

  it('keeps DeepSeek pay-as-you-go only and exposes Responses protocol', async () => {
    const wrapper = mountModal()
    await wrapper.findAll('button').find((button) => button.text().trim() === 'DeepSeek')!.trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="cn-billing-coding-plan"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="cn-protocol-responses"]').exists()).toBe(true)
    await wrapper.get('[data-testid="cn-protocol-responses"]').trigger('click')
    expect(wrapper.find('[data-testid="cn-base-url-deepseek"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="cn-base-url-deepseekResponses"]').exists()).toBe(true)
    await wrapper.get('input[data-tour="account-form-name"]').setValue('DeepSeek Responses')
    await wrapper.get('input[placeholder="sk-..."]').setValue('sk-deepseek-test')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock.mock.calls[0]?.[0]).toMatchObject({
      credentials: { base_url: 'https://api.deepseek.com', api_key: 'sk-deepseek-test' },
      extra: {
        cn_billing_mode: 'payg',
        cn_api_mode: 'responses'
      }
    })
  })
})
