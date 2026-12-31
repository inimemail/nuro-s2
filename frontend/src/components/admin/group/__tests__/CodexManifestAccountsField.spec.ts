import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import CodexManifestAccountsField from '../CodexManifestAccountsField.vue'

const list = vi.hoisted(() => vi.fn())
vi.mock('@/api/admin', () => ({ adminAPI: { accounts: { list } } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (k: string) => k.split('.').pop() }) }))
vi.mock('../ModelCatalogPanel.vue', () => ({ default: { template: '<div />' } }))

it('removes previous candidates during debounce, distinguishes errors and resets on group changes', async () => {
  vi.useFakeTimers()
  const wrapper = mount(CodexManifestAccountsField, {
    props: {
      groupId: 1,
      modelValue: { enabled: true, account_ids: [], fallback_to_scheduler: false, keep_hidden_auto_modes: false }
    },
    global: { stubs: { Icon: true } }
  })
  try {
    list.mockResolvedValueOnce({ items: [{ id: 9, name: 'First' }] })
      .mockRejectedValueOnce(new Error('unavailable'))
      .mockResolvedValueOnce({ items: [] })
    const input = wrapper.get('[data-testid="codex-manifest-search"]')
    await input.trigger('focus')
    await vi.advanceTimersByTimeAsync(301)
    expect(wrapper.text()).toContain('First')
    await input.setValue('new')
    expect(wrapper.text()).not.toContain('First')
    expect(wrapper.text()).toContain('searching')
    await vi.advanceTimersByTimeAsync(301)
    expect(wrapper.text()).toContain('searchFailed')
    expect(wrapper.text()).not.toContain('searchEmpty')
    await wrapper.get('[data-testid="codex-manifest-dropdown"] button').trigger('click')
    await vi.advanceTimersByTimeAsync(301)
    expect(wrapper.text()).toContain('searchEmpty')
    let resolve!: (value: unknown) => void
    list.mockReturnValueOnce(new Promise(done => { resolve = done }))
    await input.setValue('late')
    await vi.advanceTimersByTimeAsync(301)
    const signal = list.mock.calls.at(-1)![3].signal
    await wrapper.setProps({ groupId: 2 })
    expect(signal.aborted).toBe(true)
    resolve({ items: [{ id: 12, name: 'Previous group' }] })
    await flushPromises()
    expect(wrapper.text()).not.toContain('Previous group')
    expect(wrapper.find('[data-testid="codex-manifest-dropdown"]').exists()).toBe(false)
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  } finally {
    wrapper.unmount()
    vi.useRealTimers()
  }
})
