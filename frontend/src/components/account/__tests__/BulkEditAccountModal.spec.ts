import { describe, expect, it, vi, beforeEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import BulkEditAccountModal from '../BulkEditAccountModal.vue'
import ModelWhitelistSelector from '../ModelWhitelistSelector.vue'
import { adminAPI } from '@/api/admin'

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
    showInfo: vi.fn()
  })
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      bulkUpdate: vi.fn(),
      checkMixedChannelRisk: vi.fn()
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

function mountModal(extraProps: Record<string, unknown> = {}) {
  return mount(BulkEditAccountModal, {
    props: {
      show: true,
      accountIds: [1, 2],
      selectedPlatforms: ['antigravity'],
      selectedTypes: ['apikey'],
      proxies: [],
      groups: [],
      ...extraProps
    } as any,
    global: {
      stubs: {
        BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
        ConfirmDialog: true,
        Select: {
          props: ['modelValue', 'options'],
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
        },
        ProxySelector: true,
        GroupSelector: true,
        Icon: true
      }
    }
  })
}

describe('BulkEditAccountModal', () => {
  beforeEach(() => {
    vi.mocked(adminAPI.accounts.bulkUpdate).mockReset()
    vi.mocked(adminAPI.accounts.checkMixedChannelRisk).mockReset()

    vi.mocked(adminAPI.accounts.bulkUpdate).mockResolvedValue({
      success: 2,
      failed: 0,
      results: []
    } as any)
    vi.mocked(adminAPI.accounts.checkMixedChannelRisk).mockResolvedValue({
      has_risk: false
    } as any)
  })

  it('antigravity 白名单包含 Gemini 图片模型且过滤掉普通 GPT 模型', async () => {
    const wrapper = mountModal()
    const selector = wrapper.findComponent(ModelWhitelistSelector)
    expect(selector.exists()).toBe(true)

    await selector.find('div.cursor-pointer').trigger('click')

    expect(wrapper.text()).toContain('gemini-3.1-flash-image')
    expect(wrapper.text()).toContain('gemini-2.5-flash-image')
    expect(wrapper.text()).not.toContain('gpt-5.3-codex')
  })

  it('antigravity 映射预设包含图片映射并过滤 OpenAI 预设', async () => {
    const wrapper = mountModal()

    const mappingTab = wrapper.findAll('button').find((btn) => btn.text().includes('admin.accounts.modelMapping'))
    expect(mappingTab).toBeTruthy()
    await mappingTab!.trigger('click')

    expect(wrapper.text()).toContain('3.1-Flash-Image透传')
    expect(wrapper.text()).toContain('3-Pro-Image→3.1')
    expect(wrapper.text()).not.toContain('GPT-5.3 Codex Spark')
  })

  it('仅勾选模型限制且白名单留空时，应提交空 model_mapping 以支持所有模型', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['anthropic'],
      selectedTypes: ['apikey']
    })

    await wrapper.get('#bulk-edit-model-restriction-enabled').setValue(true)
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      credentials: {
        model_mapping: {}
      }
    })
  })

  it('OpenAI 账号批量编辑可开启自动透传', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['openai'],
      selectedTypes: ['oauth']
    })

    await wrapper.get('#bulk-edit-openai-passthrough-enabled').setValue(true)
    await wrapper.get('#bulk-edit-openai-passthrough-toggle').trigger('click')
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: {
        openai_passthrough: true
      }
    })
  })

  it.each(['enabled', 'disabled'] as const)('explicitly updates the OpenAI passthrough filter to %s', async (value) => {
    const wrapper = mountModal({ selectedPlatforms: ['openai'], selectedTypes: ['oauth', 'apikey'] })
    await wrapper.get('#bulk-edit-openai-model-filter').setValue(value)
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: { openai_passthrough_model_filter: value === 'enabled' }
    })
  })

  it.each(['inherit', 'enabled', 'disabled'])('只批量修改视频桥接设置 %s', async mode => {
    const wrapper = mountModal({ selectedPlatforms: ['openai'], selectedTypes: ['oauth'] })
    const selector = wrapper.get('[data-testid="bulk-codex-video-read-bridge-select"]')
    expect(selector.attributes('disabled')).toBeDefined()
    await wrapper.get('#bulk-edit-codex-video-read-bridge-enabled').setValue(true)
    expect(selector.attributes('disabled')).toBeUndefined()
    await selector.setValue(mode)
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: {
        codex_video_read_bridge_enabled: null,
        codex_video_read_bridge: mode === 'inherit' ? null : mode === 'enabled'
      }
    })
  })

  it.each(['off', 'session'])('指纹设置只有明确勾选后才提交：%s', async mode => {
    const wrapper = mountModal({ selectedPlatforms: ['openai'], selectedTypes: ['oauth'] })
    await wrapper.get('[data-testid="bulk-fingerprint-enabled"]').setValue(true)
    await wrapper.get('[data-testid="bulk-fingerprint-mode"]').setValue(mode)
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], mode === 'off'
      ? { extra_remove_keys: ['codex_fingerprint_mode'] }
      : { extra: { codex_fingerprint_mode: 'session' } })
  })

  it('OpenAI OAuth 批量编辑应提交 OAuth 专属 WS mode 字段', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['openai'],
      selectedTypes: ['oauth']
    })

    await wrapper.get('#bulk-edit-openai-ws-mode-enabled').setValue(true)
    await wrapper.get('[data-testid="bulk-edit-openai-ws-mode-select"]').setValue('passthrough')
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: {
        openai_oauth_responses_websockets_v2_mode: 'passthrough',
        openai_oauth_responses_websockets_v2_enabled: true
      }
    })
  })

  it('OpenAI API Key 批量编辑不显示 WS mode 入口', () => {
    const wrapper = mountModal({
      selectedPlatforms: ['openai'],
      selectedTypes: ['apikey']
    })

    expect(wrapper.find('#bulk-edit-openai-ws-mode-enabled').exists()).toBe(false)
  })

  it('智谱团队批量编辑提交 organization 和 project', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['zhipu'],
      selectedTypes: ['apikey']
    })

    await wrapper.get('#bulk-edit-zhipu-team-enabled').setValue(true)
    await wrapper.get('input[placeholder="admin.accounts.cnProviders.zhipuTeam.organizationPlaceholder"]').setValue(' org-team ')
    await wrapper.get('input[placeholder="admin.accounts.cnProviders.zhipuTeam.projectPlaceholder"]').setValue(' project-a ')
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      credentials: {
        zhipu_organization: 'org-team',
        zhipu_project: 'project-a'
      }
    })
  })

  it('智谱团队批量编辑保留 organization 且清空 project', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['zhipu'],
      selectedTypes: ['apikey']
    })

    await wrapper.get('#bulk-edit-zhipu-team-enabled').setValue(true)
    await wrapper.get('input[placeholder="admin.accounts.cnProviders.zhipuTeam.organizationPlaceholder"]').setValue('org-team')
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      credentials: { zhipu_organization: 'org-team' },
      credentials_remove_keys: ['zhipu_project']
    })
  })

  it('智谱团队批量编辑清空 organization 时同时清理 project', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['zhipu'],
      selectedTypes: ['apikey']
    })

    await wrapper.get('#bulk-edit-zhipu-team-enabled').setValue(true)
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      credentials: {},
      credentials_remove_keys: ['zhipu_organization', 'zhipu_project']
    })
  })

  it('OpenAI shadow 账号不显示仅适用于独立文本账号的首 Token 配置', () => {
    const wrapper = mountModal({
      selectedPlatforms: ['openai'],
      selectedTypes: ['apikey'],
      selectedImagePoolModes: [false],
      selectedShadowModes: [true]
    })

    expect(wrapper.find('#bulk-edit-openai-apikey-first-token-timeout-placeholder-enabled').exists()).toBe(false)
  })

  it('OpenAI API Key 批量编辑提交完整阶段配置并同步首阶段兼容字段', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['openai'],
      selectedTypes: ['apikey']
    })

    await wrapper.get('#bulk-edit-openai-apikey-first-token-timeout-placeholder-enabled').setValue(true)
    await wrapper.get('#bulk-edit-openai-apikey-first-token-timeout-placeholder-toggle').trigger('click')
    await wrapper.get('[data-testid="stage-1-placeholder"]').setValue(1000)
    await wrapper.get('[data-testid="stage-1-guard"]').setValue(6000)
    await wrapper.get('[data-testid="stage-2-placeholder"]').setValue(4000)
    await wrapper.get('[data-testid="stage-2-guard"]').setValue(12000)
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: {
        openai_apikey_first_token_timeout_placeholder_enabled: true,
        openai_apikey_first_token_timeout_placeholder_ms: 1000,
        openai_apikey_first_token_timeout_placeholder_guard_enabled: true,
        openai_apikey_first_token_timeout_placeholder_guard_max_ms: 6000,
        openai_apikey_first_token_timeout_placeholder_stages: [
          { stage: 1, placeholder_ms: 1000, guard_max_ms: 6000 },
          { stage: 2, placeholder_ms: 4000, guard_max_ms: 12000 },
          { stage: 3, placeholder_ms: 5000, guard_max_ms: 15000 },
          { stage: 4, placeholder_ms: 10000, guard_max_ms: 30000 }
        ]
      }
    })
  })

  it('OpenAI OAuth 批量编辑提交完整阶段配置并同步首阶段兼容字段', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['openai'],
      selectedTypes: ['oauth']
    })

    await wrapper.get('#bulk-edit-openai-oauth-first-token-timeout-placeholder-enabled').setValue(true)
    await wrapper.get('#bulk-edit-openai-oauth-first-token-timeout-placeholder-toggle').trigger('click')
    await wrapper.get('[data-testid="stage-1-placeholder"]').setValue(1200)
    await wrapper.get('[data-testid="stage-1-guard"]').setValue(6000)
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: {
        openai_oauth_chatgpt_first_token_timeout_placeholder_enabled: true,
        openai_oauth_chatgpt_first_token_timeout_placeholder_ms: 1200,
        openai_oauth_chatgpt_first_token_timeout_placeholder_guard_enabled: true,
        openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms: 6000,
        openai_oauth_chatgpt_first_token_timeout_placeholder_stages: [
          { stage: 1, placeholder_ms: 1200, guard_max_ms: 6000 },
          { stage: 2, placeholder_ms: 3000, guard_max_ms: 10000 },
          { stage: 3, placeholder_ms: 5000, guard_max_ms: 15000 },
          { stage: 4, placeholder_ms: 10000, guard_max_ms: 30000 }
        ]
      }
    })
  })

  it('OAuth 批量编辑保留超过 30000ms 的首阶段保护值', async () => {
    const wrapper = mountModal({ selectedPlatforms: ['openai'], selectedTypes: ['oauth'] })
    await wrapper.get('#bulk-edit-openai-oauth-first-token-timeout-placeholder-enabled').setValue(true)
    await wrapper.get('#bulk-edit-openai-oauth-first-token-timeout-placeholder-toggle').trigger('click')
    for (const [index, guard] of [56000, 60000, 65000, 80000].entries()) {
      await wrapper.get(`[data-testid="stage-${index + 1}-guard"]`).setValue(guard)
    }
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    const payload = vi.mocked(adminAPI.accounts.bulkUpdate).mock.calls[0]?.[1]
    expect(payload?.extra).toMatchObject({
      openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms: 56000,
      openai_oauth_chatgpt_first_token_timeout_placeholder_stages: [
        { stage: 1, placeholder_ms: 800, guard_max_ms: 56000 },
        { stage: 2, placeholder_ms: 3000, guard_max_ms: 60000 },
        { stage: 3, placeholder_ms: 5000, guard_max_ms: 65000 },
        { stage: 4, placeholder_ms: 10000, guard_max_ms: 80000 }
      ]
    })
  })

  it('OpenAI API Key 批量编辑拒绝保护时间低于补帧阈值', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['openai'],
      selectedTypes: ['apikey']
    })

    await wrapper.get('#bulk-edit-openai-apikey-first-token-timeout-placeholder-enabled').setValue(true)
    await wrapper.get('#bulk-edit-openai-apikey-first-token-timeout-placeholder-toggle').trigger('click')
    await wrapper.get('[data-testid="stage-1-placeholder"]').setValue(5000)
    await wrapper.get('[data-testid="stage-1-guard"]').setValue(3000)
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).not.toHaveBeenCalled()
  })

  it('OpenAI OAuth 批量编辑应提交 codex_cli_only 字段', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['openai'],
      selectedTypes: ['oauth']
    })

    await wrapper.get('#bulk-edit-openai-codex-cli-only-enabled').setValue(true)
    await wrapper.get('#bulk-edit-openai-codex-cli-only-toggle').trigger('click')
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: {
        codex_cli_only: true
      }
    })
  })

  it('OpenAI OAuth 批量编辑应提交 codex_cli_only_allowed_clients 字段', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['openai'],
      selectedTypes: ['oauth']
    })

    await wrapper.get('#bulk-edit-openai-codex-allow-claude-code-enabled').setValue(true)
    await wrapper.get('#bulk-edit-openai-codex-allow-claude-code-toggle').trigger('click')
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: {
        codex_cli_only_allowed_clients: ['claude_code']
      }
    })
  })

  it('OpenAI API Key 批量编辑应提交 API Key 专属 WS mode 字段', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['openai'],
      selectedTypes: ['apikey']
    })

    await wrapper.get('#bulk-edit-openai-apikey-ws-mode-enabled').setValue(true)
    await wrapper.get('[data-testid="bulk-edit-openai-apikey-ws-mode-select"]').setValue('ctx_pool')
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: {
        openai_apikey_responses_websockets_v2_mode: 'ctx_pool',
        openai_apikey_responses_websockets_v2_enabled: true
      }
    })
  })

  it('Anthropic API Key 批量编辑应提交上游 Bearer 认证方式', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['anthropic'],
      selectedTypes: ['apikey']
    })

    await wrapper.get('#bulk-edit-anthropic-apikey-auth-scheme-enabled').setValue(true)
    await wrapper.get('[data-testid="bulk-edit-anthropic-apikey-auth-scheme-select"]').setValue('authorization_bearer')
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: {
        anthropic_apikey_auth_scheme: 'authorization_bearer'
      }
    })
  })

  it('Anthropic API Key 批量编辑应可恢复默认 x-api-key 认证方式', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['anthropic'],
      selectedTypes: ['apikey']
    })

    await wrapper.get('#bulk-edit-anthropic-apikey-auth-scheme-enabled').setValue(true)
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: {},
      extra_remove_keys: ['anthropic_apikey_auth_scheme']
    })
  })

  it('非 Anthropic API Key 批量编辑不显示上游认证方式', () => {
    const wrapper = mountModal({
      selectedPlatforms: ['anthropic'],
      selectedTypes: ['oauth']
    })

    expect(wrapper.find('#bulk-edit-anthropic-apikey-auth-scheme-enabled').exists()).toBe(false)
  })

  it('筛选 OpenAI 账号批量编辑应提交 Compact 模式和专属模型映射', async () => {
    const wrapper = mountModal({
      accountIds: [],
      selectedPlatforms: [],
      selectedTypes: [],
      target: {
        mode: 'filtered',
        filters: { platform: 'openai' },
        previewCount: 12,
        selectedPlatforms: ['openai'],
        selectedTypes: ['oauth', 'apikey']
      }
    })

    await wrapper.get('#bulk-edit-openai-compact-mode-enabled').setValue(true)
    await wrapper.get('[data-testid="bulk-edit-openai-compact-mode-select"]').setValue('force_on')
    await wrapper.get('#bulk-edit-openai-compact-model-mapping-enabled').setValue(true)
    await wrapper.get('[data-testid="bulk-edit-openai-compact-model-mapping-add"]').trigger('click')
    const inputs = wrapper.findAll('[data-testid="bulk-edit-openai-compact-model-mapping-input"]')
    await inputs[0].setValue('gpt-5.4')
    await inputs[1].setValue('gpt-5.4-openai-compact')
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith({
      filters: { platform: 'openai' },
      extra: {
        openai_compact_mode: 'force_on'
      },
      credentials: {
        compact_model_mapping: {
          'gpt-5.4': 'gpt-5.4-openai-compact'
        }
      }
    })
  })

  it('OpenAI 账号批量编辑可关闭自动透传', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['openai'],
      selectedTypes: ['apikey']
    })

    await wrapper.get('#bulk-edit-openai-passthrough-enabled').setValue(true)
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: {
        openai_passthrough: false,
        openai_oauth_passthrough: false
      }
    })
  })

  it('OpenAI 账号批量编辑可强制关闭 Codex 图片生成桥接', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['openai'],
      selectedTypes: ['apikey']
    })

    await wrapper.get('#bulk-edit-codex-image-generation-bridge-enabled').setValue(true)
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: {
        codex_image_generation_bridge: false
      },
      extra_remove_keys: ['codex_image_generation_bridge_enabled', 'codex_image_generation_explicit_tool_policy']
    })
  })

  it('OpenAI 账号批量编辑可完全阻断 Codex 图片工具', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['openai'],
      selectedTypes: ['apikey']
    })

    await wrapper.get('#bulk-edit-codex-image-generation-bridge-enabled').setValue(true)
    await wrapper.get('[data-testid="bulk-edit-codex-image-tool-block"]').trigger('click')
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: {
        codex_image_generation_explicit_tool_policy: 'strip'
      },
      extra_remove_keys: ['codex_image_generation_bridge', 'codex_image_generation_bridge_enabled']
    })
  })

  it('OpenAI 账号批量编辑可恢复 Codex 图片生成桥接跟随渠道', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['openai'],
      selectedTypes: ['apikey']
    })

    await wrapper.get('#bulk-edit-codex-image-generation-bridge-enabled').setValue(true)
    const buttons = wrapper.findAll('button')
    const inheritButton = buttons.find((btn) => btn.text().includes('admin.accounts.openai.codexImageGenerationBridgeInherit'))
    expect(inheritButton).toBeTruthy()
    await inheritButton!.trigger('click')
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: {},
      extra_remove_keys: [
        'codex_image_generation_bridge',
        'codex_image_generation_bridge_enabled',
        'codex_image_generation_explicit_tool_policy'
      ]
    })
  })

  it('开启 OpenAI 自动透传时不再同时提交模型限制', async () => {
    const wrapper = mountModal({
      selectedPlatforms: ['openai'],
      selectedTypes: ['oauth']
    })

    await wrapper.get('#bulk-edit-openai-passthrough-enabled').setValue(true)
    await wrapper.get('#bulk-edit-openai-passthrough-toggle').trigger('click')
    await wrapper.get('#bulk-edit-model-restriction-enabled').setValue(true)
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith([1, 2], {
      extra: {
        openai_passthrough: true
      }
    })
    expect(wrapper.text()).toContain('admin.accounts.openai.modelRestrictionDisabledByPassthrough')
  })

  it('filtered-results 模式下应提交 filters 而不是 account_ids', async () => {
    const wrapper = mountModal({
      accountIds: [],
      target: {
        mode: 'filtered',
        filters: {
          platform: 'openai',
          type: 'oauth',
          status: 'active',
          group: '12',
          search: 'bulk-target',
          privacy_mode: 'training_set_cf_blocked'
        },
        previewCount: 5,
        selectedPlatforms: ['openai'],
        selectedTypes: ['oauth']
      }
    })

    await wrapper.get('#bulk-edit-status-enabled').setValue(true)
    await wrapper.get('#bulk-edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledTimes(1)
    expect(adminAPI.accounts.bulkUpdate).toHaveBeenCalledWith({
      filters: {
        platform: 'openai',
        type: 'oauth',
        status: 'active',
        group: '12',
        search: 'bulk-target',
        privacy_mode: 'training_set_cf_blocked'
      },
      status: 'active'
    })
  })
})
