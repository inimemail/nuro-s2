import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it, vi } from 'vitest'
import VideoReadSettings from '../VideoReadSettings.vue'

const { get, put } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { get, put } }))

const data = {
  configured: true, ready: true, enabled: false,
  stored: 67108864, active: 2, files: 8, expired: 1, last_sweep: 0,
  quota_rejections: 2, storage_errors: 0, latency_ms: 50
}

function render(locale: string) {
  return mount(VideoReadSettings, {
    global: { plugins: [createI18n({ legacy: false, locale })] }
  })
}

describe('video settings', () => {
  it('displays capacity and waits for server confirmation of a failed change', async () => {
    get.mockResolvedValueOnce({ data })
    put.mockRejectedValueOnce(new Error('offline'))
    const view = render('zh')
    await flushPromises()
    expect(view.text()).toContain('64.00 / 128 MiB')
    expect(view.text()).toContain('共享存储可用')
    await view.get('[role=switch]').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenCalledWith('/admin/settings/video-read', { enabled: true })
    expect(view.get('[role=switch]').attributes('aria-checked')).toBe('false')
    expect(view.get('[role=alert]').text()).toContain('操作失败')
    expect(view.get('[role=switch]').attributes('disabled')).toBeDefined()
    view.unmount()
  })

  it('allows disabling during a storage outage and prevents reactivation', async () => {
    get.mockResolvedValueOnce({ data: { ...data, enabled: true, ready: false } })
    put.mockResolvedValueOnce({ data: { ...data, ready: false } })
    const view = render('en')
    await flushPromises()
    expect(view.get('[role=status]').text()).toBe('Unavailable')
    await view.get('[role=switch]').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenCalledWith('/admin/settings/video-read', { enabled: false })
    expect(view.get('[role=switch]').attributes('disabled')).toBeDefined()
    view.unmount()
  })
})
