import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import UsageCleanupDialog from '../UsageCleanupDialog.vue'

const { createCleanupTask } = vi.hoisted(() => ({ createCleanupTask: vi.fn() }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() }) }))
vi.mock('@/api/admin/usage', () => ({
  adminUsageAPI: { createCleanupTask, listCleanupTasks: async () => ({ items: [] }) }
}))
vi.mock('@/api/admin', () => ({ default: {} }))

describe('UsageCleanupDialog', () => {
  it('shows the exact scope, warns about ignored filters and clears obsolete stream restrictions', async () => {
    const wrapper = mount(UsageCleanupDialog, {
      props: {
        show: true, startDate: '2026-01-02', endDate: '2026-01-03',
        filters: {
          model: '  gpt-5  ', billing_type: 0, request_type: 'stream', stream: true,
          user_id: 19, request_id: 'ignored', upstream_model_mismatch: false, billing_mode: 'token'
        }
      },
      global: {
        stubs: {
          BaseDialog: { template: '<section><slot/><slot name="footer"/></section>' },
          ConfirmDialog: {
            props: ['show'], emits: ['confirm'],
            template: '<article v-if="show"><slot/><button @click="$emit(\'confirm\')">yes</button></article>'
          },
          UsageFilters: {
            props: ['modelValue'], emits: ['update:modelValue'],
            template: '<button id="clear" @click="$emit(\'update:modelValue\', {...modelValue, request_type: null})">clear</button>'
          },
          Pagination: true
        }
      }
    })
    await flushPromises()
    await wrapper.get('#clear').trigger('click')
    await wrapper.get('.btn-danger').trigger('click')
    const preview = wrapper.get('article').text()
    expect(preview).toContain('cleanup.excludedFilters')
    expect(preview).toContain('gpt-5')
    expect(preview).toContain('#19')
    expect(preview).toContain('billingTypeBalance')
    expect(preview).not.toContain('usage.stream')
    await wrapper.get('article button').trigger('click')
    expect(createCleanupTask).toHaveBeenCalledWith({
      start_date: '2026-01-02', end_date: '2026-01-03', timezone: expect.any(String),
      model: 'gpt-5', billing_type: 0, user_id: 19
    })
    wrapper.unmount()
  })
})
