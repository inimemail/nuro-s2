import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import AccountTestModal from '../AccountTestModal.vue'

const { getAvailableModels, copyToClipboard } = vi.hoisted(() => ({
  getAvailableModels: vi.fn(),
  copyToClipboard: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      getAvailableModels
    }
  }
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({
    copyToClipboard
  })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  const messages: Record<string, string> = {
    'admin.accounts.imagePromptDefault': 'Generate a cute orange cat astronaut sticker on a clean pastel background.'
  }
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, string | number>) => {
        if (key === 'admin.accounts.imageReceived' && params?.count) {
          return `received-${params.count}`
        }
        return messages[key] || key
      }
    })
  }
})

function createStreamResponse(lines: string[]) {
  const encoder = new TextEncoder()
  const chunks = lines.map((line) => encoder.encode(line))
  let index = 0

  return {
    ok: true,
    body: {
      getReader: () => ({
        cancel: vi.fn().mockResolvedValue(undefined),
        releaseLock: vi.fn(),
        read: vi.fn().mockImplementation(async () => {
          if (index < chunks.length) {
            return { done: false, value: chunks[index++] }
          }
          return { done: true, value: undefined }
        })
      })
    }
  } as Response
}

function mountModal() {
  return mount(AccountTestModal, {
    props: {
      show: false,
      account: {
        id: 42,
        name: 'Gemini Image Test',
        platform: 'gemini',
        type: 'apikey',
        status: 'active'
      }
    } as any,
    global: {
      stubs: {
        BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
        Select: { template: '<div class="select-stub"></div>' },
        TextArea: {
          props: ['modelValue'],
          emits: ['update:modelValue'],
          template: '<textarea class="textarea-stub" :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />'
        },
        Icon: true
      }
    }
  })
}

describe('AccountTestModal', () => {
  beforeEach(() => {
    getAvailableModels.mockResolvedValue([
      { id: 'gemini-2.0-flash', display_name: 'Gemini 2.0 Flash' },
      { id: 'gemini-2.5-flash-image', display_name: 'Gemini 2.5 Flash Image' },
      { id: 'gemini-3.1-flash-image', display_name: 'Gemini 3.1 Flash Image' }
    ])
    copyToClipboard.mockReset()
    Object.defineProperty(globalThis, 'localStorage', {
      value: {
        getItem: vi.fn((key: string) => (key === 'auth_token' ? 'test-token' : null)),
        setItem: vi.fn(),
        removeItem: vi.fn(),
        clear: vi.fn()
      },
      configurable: true
    })
    global.fetch = vi.fn().mockResolvedValue(
      createStreamResponse([
        'data: {"type":"test_start","model":"gemini-2.5-flash-image"}\n',
        'data: {"type":"image","image_url":"data:image/png;base64,QUJD","mime_type":"image/png"}\n',
        'data: {"type":"test_complete","success":true}\n'
      ])
    ) as any
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('gemini 图片模型测试会携带提示词并渲染图片预览', async () => {
    const wrapper = mountModal()
    await wrapper.setProps({ show: true })
    await flushPromises()

    const promptInput = wrapper.find('textarea.textarea-stub')
    expect(promptInput.exists()).toBe(true)
    await promptInput.setValue('draw a tiny orange cat astronaut')

    const buttons = wrapper.findAll('button')
    const startButton = buttons.find((button) => button.text().includes('admin.accounts.startTest'))
    expect(startButton).toBeTruthy()

    await startButton!.trigger('click')
    await flushPromises()
    await flushPromises()

    expect(global.fetch).toHaveBeenCalledTimes(1)
    const [, request] = (global.fetch as any).mock.calls[0]
    expect(JSON.parse(request.body)).toEqual({
      model_id: 'gemini-3.1-flash-image',
      mode: 'default',
      prompt: 'draw a tiny orange cat astronaut'
    })

    const preview = wrapper.find('img[alt="test-image-1"]')
    expect(preview.exists()).toBe(true)
    expect(preview.attributes('src')).toBe('data:image/png;base64,QUJD')
  })

  it('OpenAI 测试模型将 GPT-6.3 Astra 和 GPT-6.2 Sol/Astra 置顶', async () => {
    getAvailableModels.mockResolvedValue([
      { id: 'gpt-5.6', display_name: 'GPT-5.6 (Sol)' },
      { id: 'gpt-6', display_name: 'GPT-6 (Astra)' },
      { id: 'gpt-6.2-astra', display_name: 'GPT-6.2 Astra' },
      { id: 'gpt-6.3-astra', display_name: 'GPT-6.3 Astra' },
      { id: 'gpt-6.1-terra', display_name: 'GPT-6.1 Terra' },
      { id: 'gpt-6-astra', display_name: 'GPT-6 Astra' },
      { id: 'gpt-6.1-sol', display_name: 'GPT-6.1 Sol' },
      { id: 'gpt-6.2-sol', display_name: 'GPT-6.2 Sol' },
      { id: 'gpt-5.4', display_name: 'GPT-5.4' }
    ])

    const wrapper = mount(AccountTestModal, {
      props: {
        show: false,
        account: {
          id: 42,
          name: 'OpenAI Test',
          platform: 'openai',
          type: 'oauth',
          status: 'active'
        }
      } as any,
      global: {
        stubs: {
          BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
          Select: { template: '<div class="select-stub"></div>' },
          TextArea: {
            props: ['modelValue'],
            emits: ['update:modelValue'],
            template: '<textarea class="textarea-stub" :value="modelValue" />'
          },
          Icon: true
        }
      }
    })

    await wrapper.setProps({ show: true })
    await flushPromises()

    const vm = wrapper.vm as any
    expect(vm.availableModels.map((model: { id: string }) => model.id)).toEqual([
      'gpt-6.3-astra',
      'gpt-6.2-sol',
      'gpt-6.2-astra',
      'gpt-6.1-sol',
      'gpt-6.1-terra',
      'gpt-6-astra',
      'gpt-6',
      'gpt-5.6',
      'gpt-5.4'
    ])
    expect(vm.selectedModelId).toBe('gpt-6.3-astra')
  })

  it('reads account refresh events that follow the terminal test result', async () => {
    const updates: unknown[] = []
    getAvailableModels.mockResolvedValue([{ id: 'gpt-6.2-sol', display_name: 'GPT-6.2 Sol' }])
    const wrapper = mount(AccountTestModal, {
      props: { show: false, account: { id: 42, name: 'OpenAI Test', platform: 'openai', type: 'oauth', status: 'active' } as any },
      attrs: { onAccountUpdated: (account: unknown) => updates.push(account) },
      global: { stubs: {
        BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
        Select: { template: '<div class="select-stub"></div>' }, TextArea: true, Icon: true
      } }
    })
    await wrapper.setProps({ show: true })
    await flushPromises()
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response([
      'data: {"type":"test_complete","success":true}',
      'data: {"type":"account_updated","data":{"id":42,"status":"active"}}'
    ].join('\n'))))
    await wrapper.findAll('button').find(button => button.text().includes('admin.accounts.startTest'))!.trigger('click')
    await flushPromises()
    expect(updates).toEqual([{ id: 42, status: 'active' }])
    expect(wrapper.text()).toContain('admin.accounts.testCompleted')
    wrapper.unmount()
  })

  it('allows cancelling an OpenAI text test without reporting an error', async () => {
    getAvailableModels.mockResolvedValue([{ id: 'gpt-6.2-sol', display_name: 'GPT-6.2 Sol' }])
    vi.stubGlobal('fetch', vi.fn((_url: string, init: RequestInit) => new Promise((_resolve, reject) => {
      init.signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')), { once: true })
    })))
    const wrapper = mount(AccountTestModal, {
      props: { show: false, account: { id: 42, name: 'OpenAI Test', platform: 'openai', type: 'oauth', status: 'active' } as any },
      global: { stubs: {
        BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
        Select: { template: '<div class="select-stub"></div>' }, TextArea: true, Icon: true
      } }
    })
    await wrapper.setProps({ show: true })
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text().includes('admin.accounts.startTest'))!.trigger('click')
    expect(wrapper.text()).toContain('admin.accounts.testing')
    await wrapper.findAll('button').find(button => button.text().includes('common.cancel'))!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('admin.accounts.testCancelled')
    expect(wrapper.text()).not.toContain('admin.accounts.testTimedOut')
    wrapper.unmount()
  })

  it('Anthropic 测试模型将 Claude Sonnet 5.5 置顶', async () => {
    getAvailableModels.mockResolvedValue([
      { id: 'claude-opus-5-5', display_name: 'Claude Opus 5.5' },
      { id: 'claude-sonnet-5-5', display_name: 'Claude Sonnet 5.5' },
      { id: 'claude-sonnet-4-5', display_name: 'Claude Sonnet 4.5' }
    ])

    const wrapper = mountModal()
    await wrapper.setProps({
      show: true,
      account: {
        id: 42,
        name: 'Anthropic Test',
        platform: 'anthropic',
        type: 'apikey',
        status: 'active'
      }
    } as any)
    await flushPromises()

    const vm = wrapper.vm as any
    expect(vm.availableModels.map((model: { id: string }) => model.id)).toEqual([
      'claude-sonnet-5-5',
      'claude-opus-5-5',
      'claude-sonnet-4-5'
    ])
  })
})
