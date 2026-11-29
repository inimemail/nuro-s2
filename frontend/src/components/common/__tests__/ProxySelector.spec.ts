import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import ProxySelector from '@/components/common/ProxySelector.vue'
import type { Proxy } from '@/types'

const { testProxy } = vi.hoisted(() => ({ testProxy: vi.fn() }))

vi.mock('@/api/admin', () => ({ adminAPI: { proxies: { testProxy } } }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key })
}))

it('ignores a probe response for an older proxy configuration', async () => {
  const proxy: Proxy = {
    id: 1,
    name: 'Example proxy',
    protocol: 'http',
    host: 'proxy.example.invalid',
    port: 3128,
    username: null,
    status: 'active',
    created_at: '2026-11-29T00:00:00Z',
    updated_at: '2026-11-29T00:00:00Z'
  }
  let completeProbe!: (result: { success: boolean; message: string; checked_at: string; ip_address: string; country: string }) => void
  testProxy.mockReturnValueOnce(new Promise((resolve) => { completeProbe = resolve }))
  const wrapper = mount(ProxySelector, {
    props: { modelValue: null, proxies: [proxy] },
    global: { stubs: { Icon: true } }
  })

  await wrapper.get('.select-trigger').trigger('click')
  await wrapper.get('.test-btn').trigger('click')
  await wrapper.setProps({
    proxies: [{ ...proxy, port: 3129, updated_at: '2026-11-29T00:01:00Z', ip_address: '192.0.2.20' }]
  })
  completeProbe({
    success: true,
    message: '',
    checked_at: '2026-11-29T00:02:00Z',
    ip_address: '192.0.2.10',
    country: 'Old probe'
  })
  await flushPromises()

  expect(wrapper.text()).toContain('192.0.2.20')
  expect(wrapper.text()).not.toContain('192.0.2.10')
  expect(wrapper.text()).not.toContain('Old probe')
  wrapper.unmount()
})
