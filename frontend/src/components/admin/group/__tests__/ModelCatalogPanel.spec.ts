import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import ModelCatalogPanel from '../ModelCatalogPanel.vue'

const api = vi.hoisted(() => ({ getModelCatalog: vi.fn(), copy: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { groups: api } }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: api.copy }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (k: string) => k.split('.').pop() }) }))

const mountPanel = () => mount(ModelCatalogPanel, {
  props: { groupId: 12 },
  global: { stubs: {
    BaseDialog: { props: ['show'], template: '<div v-if="show"><slot/><slot name="footer"/></div>' },
    Icon: true
  } }
})
const result = {
  models: ['alias', 'other'], accounts: [{ name: 'Source A', id: 9, state: 'ok', count: 2, mappings: { alias: 'mapped' } }],
  ready: 1, sources: { alias: [9], other: [9] }
}

describe('OpenAI model catalog panel', () => {
  it('loads on demand, shows aliases, searches, copies and refreshes only the requested account', async () => {
    api.getModelCatalog.mockResolvedValue(result)
    const wrapper = mountPanel()
    const click = async (text: string) => {
      await wrapper.findAll('button').find(b => b.text().includes(text))!.trigger('click')
      await flushPromises()
    }
    expect(api.getModelCatalog).not.toHaveBeenCalled()
    await click('view')
    await click('sources')
    expect(wrapper.text()).toContain('Source A → mapped')
    await wrapper.get('input').setValue('alias')
    expect(wrapper.text()).not.toContain('other')
    await click('all')
    expect(api.copy).toHaveBeenCalledWith('alias\nother')
    await click('accounts')
    await click('retry')
    expect(api.getModelCatalog).toHaveBeenLastCalledWith(12, true, 9, expect.anything())
    wrapper.unmount()
  })

  it('discards late responses when switching groups', async () => {
    let resolve!: (v: typeof result) => void
    api.getModelCatalog.mockReturnValueOnce(new Promise(done => { resolve = done }))
    const wrapper = mountPanel()
    await wrapper.get('button').trigger('click')
    const signal = api.getModelCatalog.mock.calls.at(-1)![3]
    await wrapper.setProps({ groupId: 22 })
    resolve(result)
    await flushPromises()
    expect(signal.aborted).toBe(true)
    expect(wrapper.text()).not.toContain('alias')
    wrapper.unmount()
  })

  it('distinguishes failed sources from empty filters and account search', async () => {
    api.getModelCatalog.mockResolvedValueOnce({
      models: [], sources: {}, ready: 0,
      accounts: [{ name: 'Same name', id: 123, state: 'error', status: 403, count: 0 }]
    })
    const wrapper = mountPanel()
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('unavailable')
    await wrapper.findAll('button').find(b => b.text().includes('checkAccounts'))!.trigger('click')
    await wrapper.get('input').setValue('#123')
    expect(wrapper.text()).toContain('403')
    await wrapper.get('input').setValue('missing')
    expect(wrapper.text()).toContain('noMatch')
    wrapper.unmount()
  })

  it('clears outdated models on error and reloads without forcing every account', async () => {
    api.getModelCatalog.mockResolvedValueOnce(result).mockRejectedValueOnce(new Error('unavailable')).mockResolvedValueOnce(result)
    const wrapper = mountPanel()
    await wrapper.get('button').trigger('click')
    await flushPromises()
    await wrapper.findAll('button').find(b => b.text() === 'refresh')!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('failed')
    expect(wrapper.text()).not.toContain('alias')
    expect(wrapper.text()).not.toContain('empty')
    await wrapper.findAll('button').find(b => b.text() === 'reload')!.trigger('click')
    await flushPromises()
    expect(api.getModelCatalog).toHaveBeenLastCalledWith(12, false, undefined, expect.anything())
    expect(wrapper.text()).toContain('alias')
    wrapper.unmount()
  })

  it('renders large source lists in pages and stops polling on close', async () => {
    vi.useFakeTimers()
    const ids = Array.from({ length: 1000 }, (_, i) => i + 1)
    api.getModelCatalog.mockClear().mockResolvedValueOnce({
      ...result, refreshing: true, sources: { alias: ids, other: [9] }
    })
    const wrapper = mountPanel()
    try {
      await wrapper.get('button').trigger('click')
      await flushPromises()
      await wrapper.findAll('button').find(b => b.text().includes('sources'))!.trigger('click')
      expect(wrapper.text()).toContain('#50')
      expect(wrapper.text()).not.toContain('#51')
      await wrapper.findAll('button').find(b => b.text() === 'more')!.trigger('click')
      expect(wrapper.text()).toContain('#51')
      await wrapper.setProps({ groupId: 24 })
      await vi.advanceTimersByTimeAsync(3000)
      expect(api.getModelCatalog).toHaveBeenCalledTimes(1)
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })
})
