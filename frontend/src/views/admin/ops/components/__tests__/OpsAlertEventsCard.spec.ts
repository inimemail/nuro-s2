import { mount, flushPromises } from '@vue/test-utils'
import { afterEach, describe, it, expect, vi } from 'vitest'
import OpsAlertEventsCard from '../OpsAlertEventsCard.vue'

const harness = vi.hoisted(() => ({
  showSuccess: vi.fn(), showError: vi.fn(),
  listAlertEvents: vi.fn().mockResolvedValue([]),
  getAlertEvent: vi.fn(), createAlertSilence: vi.fn(), updateAlertEventStatus: vi.fn()
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => harness }))
vi.mock('@/api/admin/ops', () => ({ opsAPI: harness }))
vi.mock('vue-i18n', async importOriginal => ({ ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({
  t: (key: string, args: unknown) => key + (args ? JSON.stringify(args) : '')
}) }))

describe('alert silence', () => {
  afterEach(() => {
    vi.clearAllMocks()
  })

  it('keeps the previous status when an event no longer exists', async () => {
    const view = mount(OpsAlertEventsCard, { global: { stubs: { BaseDialog: true, Icon: true, Select: true } } })
    try {
      const vm = view.vm as any
      const row = { id: 4, rule_id: 3, status: 'firing' }
      harness.getAlertEvent.mockResolvedValueOnce(row)
      harness.updateAlertEventStatus.mockRejectedValueOnce(new Error('not found'))
      await vm.openDetail(row)
      await vm.manualResolve()
      expect(harness.showSuccess).not.toHaveBeenCalled()
      expect(harness.showError).toHaveBeenCalledWith('admin.ops.alertEvents.detail.manualResolvedFailed')
      expect(vm.selected.status).toBe('firing')
      expect(vm.detailActionLoading).toBe(false)
    } finally { view.unmount() }
  })

  it('keeps a confirmed status when the follow-up detail refresh fails', async () => {
    const view = mount(OpsAlertEventsCard, { global: { stubs: { BaseDialog: true, Icon: true, Select: true } } })
    try {
      const vm = view.vm as any
      const row = { id: 4, rule_id: 3, status: 'firing' }
      harness.getAlertEvent.mockResolvedValueOnce(row).mockRejectedValueOnce(new Error('unavailable'))
      harness.updateAlertEventStatus.mockResolvedValueOnce(undefined)
      await vm.openDetail(row)
      await vm.manualResolve()
      expect(harness.showSuccess).toHaveBeenCalledWith('admin.ops.alertEvents.detail.manualResolvedSuccess')
      expect(harness.showError).toHaveBeenCalledTimes(1)
      expect(harness.showError).toHaveBeenCalledWith('admin.ops.alertEvents.detail.loadFailed')
      expect(harness.showError).not.toHaveBeenCalledWith('admin.ops.alertEvents.detail.manualResolvedFailed')
      expect(vm.selected.status).toBe('manual_resolved')
      expect(vm.detailActionLoading).toBe(false)
    } finally {
      view.unmount()
    }
  })

  it('uses the current rule receipt, hides stale results and rejects failures', async () => {
    const view = mount(OpsAlertEventsCard, { global: { stubs: { BaseDialog: true, Icon: true, Select: true } } })
    const clock = vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-12-01T00:00:00Z'))
    try {
      const vm = view.vm as any
      const first = { id: 4, rule_id: 3, dimensions: { platform: 'old' } }
      const second = { id: 5, rule_id: 6 }
      let stale!: (row: unknown) => void
      harness.getAlertEvent.mockImplementationOnce(() => new Promise(resolve => { stale = resolve })).mockResolvedValue(second)
      const opening = vm.openDetail(first)
      await vm.openDetail(second)
      stale(first)
      await opening
      expect(vm.selected.id).toBe(5)
      harness.createAlertSilence.mockImplementationOnce(async ({ until }) => ({ rule_id: 6, platform: '', until }))
      await vm.silenceAlert()
      expect(harness.showSuccess).toHaveBeenCalledWith(expect.stringContaining('silenceGlobal'))
      const until = harness.createAlertSilence.mock.calls[0][0].until
      for (const receipt of [
        { rule_id: 6, platform: '', until: '2020-01-01T00:00:00Z' },
        { rule_id: 6, platform: '', until: new Date(Date.parse(until) + 86_400_000).toISOString() },
        undefined,
        { rule_id: 3, platform: 'old', until },
        { rule_id: 6, platform: '', until: 'invalid' },
        { rule_id: 6, platform: '', group_id: 0, until }
      ]) {
        harness.createAlertSilence.mockResolvedValueOnce(receipt)
        await vm.silenceAlert()
        expect(harness.showError).toHaveBeenLastCalledWith('admin.ops.alertEvents.detail.silenceUnconfirmed')
        expect(harness.showSuccess).toHaveBeenCalledTimes(1)
      }
      harness.createAlertSilence.mockRejectedValueOnce(new Error('private details'))
      await vm.silenceAlert()
      expect(harness.showError).toHaveBeenCalledWith('admin.ops.alertEvents.detail.silenceFailed')
      const pending = vm.silenceAlert()
      vm.closeDetail()
      await pending
      await flushPromises()
      expect(harness.showSuccess).toHaveBeenCalledTimes(1)
    } finally {
      clock.mockRestore()
      view.unmount()
    }
  })
})
