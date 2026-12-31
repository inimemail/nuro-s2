import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

import UsageView from '../UsageView.vue'

const { list, exportList, saveAs, listErrorLogs, getStats, getSnapshotV2, getById } = vi.hoisted(() => {
  vi.stubGlobal('localStorage', {
    getItem: vi.fn(() => null),
    setItem: vi.fn(),
    removeItem: vi.fn(),
  })

  return {
    list: vi.fn(),
    exportList: vi.fn(),
    saveAs: vi.fn(),
    listErrorLogs: vi.fn(),
    getStats: vi.fn(),
    getSnapshotV2: vi.fn(),
    getById: vi.fn(),
  }
})

const messages: Record<string, string> = {
  'admin.dashboard.timeRange': 'Time Range',
  'admin.dashboard.day': 'Day',
  'admin.dashboard.hour': 'Hour',
  'admin.usage.failedToLoadUser': 'Failed to load user',
}

const formatLocalDate = (date: Date): string => {
  const year = date.getFullYear()
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

vi.mock('@/api/admin', () => ({
  adminAPI: {
    usage: {
      list,
      getStats,
    },
    dashboard: {
      getSnapshotV2,
      getModelStats: vi.fn().mockResolvedValue({ models: [] }),
    },
    users: {
      getById,
    },
  },
}))

vi.mock('@/api/admin/usage', () => ({
  adminUsageAPI: {
    list: exportList,
  },
}))

vi.mock('file-saver', () => ({ saveAs }))

vi.mock('@/api/admin/ops', () => ({ opsAPI: { listErrorLogs } }))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showWarning: vi.fn(),
    showSuccess: vi.fn(),
    showInfo: vi.fn(),
  }),
}))

vi.mock('@/utils/format', () => ({
  formatReasoningEffort: (value: string | null | undefined) => value ?? '-',
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => messages[key] ?? key,
    }),
  }
})

vi.mock('vue-router', () => ({
  useRoute: () => ({
    query: {}
  })
}))

const AppLayoutStub = { template: '<div><slot /></div>' }
const UsageFiltersStub = { template: '<div><slot name="after-reset" /></div>' }
const ModelDistributionChartStub = {
  props: ['metric'],
  emits: ['update:metric'],
  template: `
    <div data-test="model-chart">
      <span class="metric">{{ metric }}</span>
      <button class="switch-metric" @click="$emit('update:metric', 'actual_cost')">switch</button>
    </div>
  `,
}
const GroupDistributionChartStub = {
  props: ['metric'],
  emits: ['update:metric'],
  template: `
    <div data-test="group-chart">
      <span class="metric">{{ metric }}</span>
      <button class="switch-metric" @click="$emit('update:metric', 'actual_cost')">switch</button>
    </div>
  `,
}

describe('admin UsageView distribution metric toggles', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.mocked(localStorage.getItem).mockReturnValue(null)
    list.mockReset()
    exportList.mockReset()
    saveAs.mockReset()
    listErrorLogs.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getById.mockReset()

    list.mockResolvedValue({
      items: [],
      total: 0,
      pages: 0,
    })
    getStats.mockResolvedValue({
      total_requests: 0,
      total_input_tokens: 0,
      total_output_tokens: 0,
      total_cache_tokens: 0,
      total_tokens: 0,
      total_cost: 0,
      total_actual_cost: 0,
      average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({
      trend: [],
      models: [],
      groups: [],
    })
  })

  it('cancels during spreadsheet loading and during paging, then allows a fresh download', async () => {
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
          UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
          UserBalanceHistoryModal: true, Pagination: true, Select: true,
          DateRangePicker: true, Icon: true, TokenUsageTrend: true,
          ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        }
      }
    })
    try {
      const state = (wrapper.vm as any).$?.setupState
      const first = state.exportToExcel()
      state.cancelExport()
      await first
      expect(exportList).not.toHaveBeenCalled()
      expect(saveAs).not.toHaveBeenCalled()
      exportList.mockImplementationOnce(() => {
        state.cancelExport()
        return Promise.resolve({ items: [], total: 100 })
      })
      await state.exportToExcel()
      expect(exportList).toHaveBeenCalledTimes(1)
      expect(saveAs).not.toHaveBeenCalled()
      exportList.mockResolvedValueOnce({ items: [], total: 0 })
      await state.exportToExcel()
      expect(saveAs).toHaveBeenCalledTimes(1)
    } finally {
      wrapper.unmount()
    }
  })

  it('uses the initial filters and order for every export page and its filename', async () => {
    let resolveFirstPage!: (data: unknown) => void
    const firstPageRequested = new Promise<void>(resolve => {
      exportList.mockImplementationOnce(() => {
        resolve()
        return new Promise(resolvePage => { resolveFirstPage = resolvePage })
      })
    })
    const row = { total_cost: 0, request_type: 1 }
    exportList.mockResolvedValueOnce({ items: Array.from({ length: 100 }, () => row), total: 201 })
    exportList.mockResolvedValueOnce({ items: [row], total: 201 })
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
          UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
          UserBalanceHistoryModal: true, Pagination: true, Select: true,
          DateRangePicker: true, Icon: true, TokenUsageTrend: true,
          ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        }
      }
    })
    try {
      const state = (wrapper.vm as any).$?.setupState
      Object.assign(state.filters, { account_id: 20, start_date: '2026-11-01', end_date: '2026-11-02' })
      const exporting = state.exportToExcel()
      await firstPageRequested
      list.mockResolvedValueOnce({ items: [], total: 41, total_is_lower_bound: true })
      await state.loadLogs()
      expect(state.pagination.lowerBound).toBe(true)
      expect(list.mock.calls.at(-1)?.[0].exact_total).toBe(false)
      list.mockResolvedValueOnce({ items: [], total: 7 })
      await state.loadLogs()
      expect(state.pagination.lowerBound).toBe(false)
      state.pagination.page = 3
      list.mockResolvedValueOnce({ items: [], total: 9 })
        .mockResolvedValueOnce({ items: [{ id: 7 }], total: 1 })
      await state.loadLogs()
      expect(list.mock.calls.slice(-2).map(([params]) => params.page)).toEqual([3, 1])
      expect(state.pagination.page).toBe(1)
      expect(state.pagination.total).toBe(1)
      expect(state.usageLogs).toEqual([{ id: 7 }])
      Object.assign(state.filters, { account_id: 30, start_date: '2026-11-10' })
      state.sortState.sort_order = 'asc'
      resolveFirstPage({ items: Array.from({ length: 100 }, () => row), total: 201 })
      await exporting
      expect(exportList.mock.calls.map(([params]) => params)).toEqual([
        ...[1, 2, 3].map(page => expect.objectContaining({
          page, exact_total: true, account_id: 20, start_date: '2026-11-01', sort_order: 'desc'
        }))
      ])
      expect(saveAs).toHaveBeenCalledWith(expect.any(Blob), 'usage_2026-11-01_to_2026-11-02.xlsx')
    } finally {
      wrapper.unmount()
    }
  })

  it('reloads errors for new filters applied while the errors tab is hidden', async () => {
    let resolveOld!: (data: unknown) => void
    listErrorLogs
      .mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
      .mockResolvedValueOnce({ items: [{ id: 2 }], total: 1 })
      .mockResolvedValueOnce({ items: [{ id: 3 }], total: 1 })
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
          UsageTable: true, UsageErrorsTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
          UserBalanceHistoryModal: true, Pagination: true, Select: true,
          DateRangePicker: true, Icon: true, TokenUsageTrend: true,
          ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        }
      }
    })
    const state = (wrapper.vm as any).$?.setupState
    const selectTab = (name: string) => wrapper.findAll('button').find(button => button.text() === `usage.tabs.${name}`)!.trigger('click')
    await selectTab('errors')
    const oldSignal = listErrorLogs.mock.calls[0][1] as AbortSignal
    await selectTab('usage')
    state.filters.account_id = 20
    state.applyFilters()
    expect(oldSignal.aborted).toBe(true)
    resolveOld({ items: [{ id: 1 }], total: 1 })
    await flushPromises()
    expect(state.errorLogs).toEqual([])

    await selectTab('errors')
    await flushPromises()
    expect(listErrorLogs).toHaveBeenLastCalledWith(expect.objectContaining({ account_id: 20 }), expect.any(AbortSignal))
    expect(state.errorLogs).toEqual([{ id: 2 }])

    await selectTab('usage')
    state.filters.account_id = 30
    state.applyFilters()
    await selectTab('errors')
    await flushPromises()
    expect(listErrorLogs).toHaveBeenLastCalledWith(expect.objectContaining({ account_id: 30 }), expect.any(AbortSignal))
    expect(state.errorLogs).toEqual([{ id: 3 }])
    wrapper.unmount()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it.each([
    JSON.stringify(['latency', 'tps', 'model']),
    null,
    '{invalid-json',
    JSON.stringify({ latency: true }),
  ])('keeps latency visible and unhideable with saved preferences %s', async (saved) => {
    vi.mocked(localStorage.getItem).mockImplementation((key) =>
      key === 'usage-hidden-columns' ? saved : null
    )
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
          UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
          UserBalanceHistoryModal: true, Pagination: true, Select: true,
          DateRangePicker: true, Icon: true, TokenUsageTrend: true,
          ModelDistributionChart: true, GroupDistributionChart: true,
          EndpointDistributionChart: true,
        },
      },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()
    const state = (wrapper.vm as any).$?.setupState
    expect(state.visibleColumns.map((col: { key: string }) => col.key)).toContain('latency')
    if (saved === null) {
      expect(state.visibleColumns.map((col: { key: string }) => col.key)).not.toContain('upstream_model_audit')
    }
    if (saved === JSON.stringify(['latency', 'tps', 'model'])) {
      expect(state.visibleColumns.map((col: { key: string }) => col.key)).not.toContain('model')
    }
    expect(state.toggleableColumns.map((col: { key: string }) => col.key)).not.toContain('latency')
    expect(state.allColumns.map((col: { key: string }) => col.key)).not.toContain('tps')
    state.toggleColumn('latency')
    expect(state.isColumnVisible('latency')).toBe(true)
    state.toggleColumn('tokens')
    expect(state.isColumnVisible('tokens')).toBe(false)
    expect(state.isColumnVisible('latency')).toBe(true)
    const persisted = JSON.parse(vi.mocked(localStorage.setItem).mock.lastCall?.[1] ?? '[]')
    expect(persisted).toContain('tokens')
    expect(persisted).not.toContain('latency')
    expect(persisted).not.toContain('tps')
    if (saved === JSON.stringify(['latency', 'tps', 'model'])) expect(persisted).toContain('model')
    state.toggleColumn('tokens')
    expect(state.isColumnVisible('tokens')).toBe(true)
    wrapper.unmount()
  })

  it('keeps model and group metric toggles independent without refetching chart data', async () => {
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: true,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          UserBalanceHistoryModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: ModelDistributionChartStub,
          GroupDistributionChart: GroupDistributionChartStub,
        },
      },
    })

    vi.advanceTimersByTime(120)
    await flushPromises()

    expect(getSnapshotV2).toHaveBeenCalledTimes(1)
    const now = new Date()
    const yesterday = new Date(now.getTime() - 24 * 60 * 60 * 1000)
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({
      start_date: formatLocalDate(yesterday),
      end_date: formatLocalDate(now),
      granularity: 'hour'
    }))

    const modelChart = wrapper.find('[data-test="model-chart"]')
    const groupChart = wrapper.find('[data-test="group-chart"]')

    expect(modelChart.find('.metric').text()).toBe('tokens')
    expect(groupChart.find('.metric').text()).toBe('tokens')

    await modelChart.find('.switch-metric').trigger('click')
    await flushPromises()

    expect(modelChart.find('.metric').text()).toBe('actual_cost')
    expect(groupChart.find('.metric').text()).toBe('tokens')
    expect(getSnapshotV2).toHaveBeenCalledTimes(1)

    await groupChart.find('.switch-metric').trigger('click')
    await flushPromises()

    expect(modelChart.find('.metric').text()).toBe('actual_cost')
    expect(groupChart.find('.metric').text()).toBe('actual_cost')
    expect(getSnapshotV2).toHaveBeenCalledTimes(1)
  })
})
