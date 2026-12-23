import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, ref } from 'vue'

import UsageView from '../UsageView.vue'

const {
  list,
  getStats,
  getSnapshotV2,
  getById,
  getModelStats,
  listErrorLogs,
  adminUsageList,
  saveAsMock,
  aoaToSheetMock,
  sheetAddAoaMock,
  bookNewMock,
  bookAppendSheetMock,
  writeMock,
  routeQuery,
} = vi.hoisted(() => {
  vi.stubGlobal('localStorage', {
    getItem: vi.fn(() => null),
    setItem: vi.fn(),
    removeItem: vi.fn(),
  })

  return {
    list: vi.fn(),
    getStats: vi.fn(),
    getSnapshotV2: vi.fn(),
    getById: vi.fn(),
    getModelStats: vi.fn(),
    listErrorLogs: vi.fn(),
    adminUsageList: vi.fn(),
    saveAsMock: vi.fn(),
    aoaToSheetMock: vi.fn(() => ({ sheet: true })),
    sheetAddAoaMock: vi.fn(),
    bookNewMock: vi.fn(() => ({ book: true })),
    bookAppendSheetMock: vi.fn(),
    writeMock: vi.fn(() => new ArrayBuffer(8)),
    routeQuery: {} as Record<string, string>,
  }
})

const messages: Record<string, string> = {
  'admin.dashboard.timeRange': 'Time Range',
  'admin.dashboard.day': 'Day',
  'admin.dashboard.hour': 'Hour',
  'admin.usage.failedToLoadUser': 'Failed to load user',
  'admin.usage.user': 'User',
  'admin.usage.username': 'Username',
  'admin.usage.billingSource.entitlement_balance_fallback': 'Entitlement Overage Balance Fallback',
  'admin.usage.billingSource.label': 'Billing Source',
  'admin.usage.entitlementId': 'Entitlement ID',
  'admin.usage.requestId': 'Request ID',
  'usage.requestedModel': 'Requested model',
  'usage.sentUpstreamModel': 'Sent upstream model',
  'usage.upstreamResponseModel': 'Upstream response model',
  'usage.upstreamModelMismatch': 'Upstream model mismatch',
  'common.yes': 'Yes',
  'common.no': 'No',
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
      getModelStats,
    },
    users: {
      getById,
    },
  },
}))

vi.mock('@/api/admin/usage', () => ({
  adminUsageAPI: {
    list: adminUsageList,
  },
}))

vi.mock('file-saver', () => ({
  saveAs: saveAsMock,
}))

vi.mock('xlsx', () => ({
  utils: {
    aoa_to_sheet: aoaToSheetMock,
    sheet_add_aoa: sheetAddAoaMock,
    book_new: bookNewMock,
    book_append_sheet: bookAppendSheetMock,
  },
  write: writeMock,
}))

vi.mock('@/api/admin/ops', () => ({
  listErrorLogs,
}))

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
    query: routeQuery
  })
}))

const AppLayoutStub = { template: '<div><slot /></div>' }
const UsageFiltersStub = defineComponent({
  props: ['modelValue'],
  emits: ['change', 'export'],
  setup(_, { expose }) {
    const userKeyword = ref('')
    let userSearchRevision = 0
    const setUserKeyword = (email: string) => {
      userSearchRevision += 1
      userKeyword.value = email
    }
    expose({
      getUserSearchRevision: () => userSearchRevision,
      setUserKeyword,
      simulateUserInput: setUserKeyword,
    })
    return { userKeyword }
  },
  template: `
    <div>
      <span data-test="user-filter-label">{{ userKeyword }}</span>
      <slot name="after-reset" />
      <button data-test="apply-entitlement-filter" @click="modelValue.entitlement_id = 321; $emit('change')">filter</button>
      <button data-test="export-usage" @click="$emit('export')">export</button>
    </div>
  `,
})
const UsageTableStub = {
  props: ['columns'],
  emits: ['userClick'],
  template: '<div data-test="usage-table"><button class="user-click" @click="$emit(\'userClick\', 2)">user</button></div>',
}
const UserTokenRankingStub = {
  emits: ['select-user'],
  template: '<div data-test="ranking"><button class="pick-user" @click="$emit(\'select-user\', 5, \'rank@test.com\')">pick</button></div>',
}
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

const mountRouteFilteredUsageView = () => mount(UsageView, {
  global: { stubs: {
    AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
    UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
    UserBalanceHistoryModal: true, Pagination: true, Select: true,
    DateRangePicker: true, Icon: true, TokenUsageTrend: true,
    ModelDistributionChart: true, GroupDistributionChart: true,
    EndpointDistributionChart: true, UserTokenRanking: true,
  } },
})

describe('admin UsageView route filters', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    Object.keys(routeQuery).forEach((key) => delete routeQuery[key])
    list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockReset().mockResolvedValue({
      total_requests: 0,
      total_input_tokens: 0,
      total_output_tokens: 0,
      total_cache_tokens: 0,
      total_tokens: 0,
      total_cost: 0,
      total_actual_cost: 0,
      average_duration_ms: 0,
    })
    getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockReset().mockResolvedValue({ models: [] })
    getById.mockReset()
  })

  afterEach(() => {
    Object.keys(routeQuery).forEach((key) => delete routeQuery[key])
    vi.useRealTimers()
  })

  it('marks the fast list total as a lower bound and clears it on the last page', async () => {
    list.mockResolvedValueOnce({ items: [], total: 21, pages: 2, total_is_lower_bound: true })
      .mockResolvedValueOnce({ items: [], total: 37, pages: 2 })
    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()
    const pagination = wrapper.getComponent({ name: 'Pagination' })
    expect(pagination.props('totalIsLowerBound')).toBe(true)
    expect(list).toHaveBeenCalledWith(expect.objectContaining({ exact_total: false }), expect.anything())

    pagination.vm.$emit('update:page', 2)
    await flushPromises()
    expect(pagination.props('total')).toBe(37)
    expect(pagination.props('totalIsLowerBound')).toBe(false)
  })

  it('shows the routed user while applying user_id to usage requests', async () => {
    routeQuery.user_id = '42'
    getById.mockResolvedValue({ id: 42, email: 'route-user@test.com' })

    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()

    expect(getById).toHaveBeenCalledWith(42, true)
    expect(list).toHaveBeenCalledWith(expect.objectContaining({ user_id: 42 }), expect.anything())
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('route-user@test.com')
  })

  it('does not apply a stale routed user label after user_id changes', async () => {
    routeQuery.user_id = '42'
    let resolveLookup!: (user: { id: number; email: string }) => void
    getById.mockReturnValue(new Promise((resolve) => { resolveLookup = resolve }))

    const wrapper = mountRouteFilteredUsageView()
    await wrapper.vm.$nextTick()
    ;(wrapper.vm as any).filters.user_id = 84
    ;(wrapper.findComponent(UsageFiltersStub).vm as any).setUserKeyword('current-user@test.com')

    resolveLookup({ id: 42, email: 'stale-user@test.com' })
    await flushPromises()

    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('current-user@test.com')
  })

  it('does not overwrite newer user input when the routed user lookup succeeds', async () => {
    routeQuery.user_id = '42'
    let resolveLookup!: (user: { id: number; email: string }) => void
    getById.mockReturnValue(new Promise((resolve) => { resolveLookup = resolve }))

    const wrapper = mountRouteFilteredUsageView()
    await wrapper.vm.$nextTick()
    ;(wrapper.findComponent(UsageFiltersStub).vm as any).simulateUserInput('new-search@test.com')

    resolveLookup({ id: 42, email: 'route-user@test.com' })
    await flushPromises()

    expect((wrapper.vm as any).filters.user_id).toBe(42)
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('new-search@test.com')
  })

  it('does not overwrite newer user input when the routed user lookup fails', async () => {
    routeQuery.user_id = '42'
    let rejectLookup!: (error: Error) => void
    getById.mockReturnValue(new Promise((_, reject) => { rejectLookup = reject }))

    const wrapper = mountRouteFilteredUsageView()
    await wrapper.vm.$nextTick()
    ;(wrapper.findComponent(UsageFiltersStub).vm as any).simulateUserInput('new-search@test.com')

    rejectLookup(new Error('lookup failed'))
    await flushPromises()

    expect((wrapper.vm as any).filters.user_id).toBe(42)
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('new-search@test.com')
  })

  it('shows the routed user ID when its label lookup fails', async () => {
    routeQuery.user_id = '42'
    getById.mockRejectedValue(new Error('lookup failed'))

    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()

    expect(list).toHaveBeenCalledWith(expect.objectContaining({ user_id: 42 }), expect.anything())
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('42')
  })
})

describe('admin UsageView native compaction filter', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockReset().mockResolvedValue({
      total_requests: 0,
      total_input_tokens: 0,
      total_output_tokens: 0,
      total_cache_tokens: 0,
      total_tokens: 0,
      total_cost: 0,
      total_actual_cost: 0,
      average_duration_ms: 0,
    })
    getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockReset().mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('propagates the filter to list/stats/model/snapshot requests and clears it on reset', async () => {
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()

    list.mockClear()
    getStats.mockClear()
    getModelStats.mockClear()
    getSnapshotV2.mockClear()

    ;(wrapper.vm as any).filters.native_compaction_v2 = true
    ;(wrapper.vm as any).applyFilters()
    await flushPromises()

    expect((wrapper.vm as any).breakdownFilters.native_compaction_v2).toBe(true)
    expect(list).toHaveBeenCalledWith(
      expect.objectContaining({ native_compaction_v2: true }),
      expect.anything()
    )
    expect(getStats).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: true }))
    expect(getModelStats).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: true }))
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: true }))

    list.mockClear()
    getStats.mockClear()
    getModelStats.mockClear()
    getSnapshotV2.mockClear()

    ;(wrapper.vm as any).resetFilters()
    await flushPromises()

    expect((wrapper.vm as any).filters.native_compaction_v2).toBeNull()
    expect((wrapper.vm as any).breakdownFilters).not.toHaveProperty('native_compaction_v2')
    expect(list).toHaveBeenCalledWith(
      expect.objectContaining({ native_compaction_v2: null }),
      expect.anything()
    )
    expect(getStats).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: null }))
    expect(getModelStats).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: null }))
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: null }))
  })
})

describe('admin UsageView distribution metric toggles', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getById.mockReset()
    getModelStats.mockReset()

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
    getModelStats.mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('keeps previous model stats visible during refresh until new data arrives', async () => {
    // 首次加载返回 A
    getModelStats.mockResolvedValueOnce({ models: [{ model: 'A', total_tokens: 10 }] })

    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        UserBalanceHistoryModal: true, AuditLogModal: true, Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: ModelDistributionChartStub, GroupDistributionChart: GroupDistributionChartStub,
        EndpointDistributionChart: true, UserTokenRanking: true,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()
    expect((wrapper.vm as any).requestedModelStats).toEqual([{ model: 'A', total_tokens: 10 }])

    // 刷新:让第二次 getModelStats 处于 pending,断言旧数据 A 仍在(不被清空成 [])
    let resolveSecond: (v: any) => void = () => {}
    getModelStats.mockReturnValueOnce(new Promise((res) => { resolveSecond = res }))
    ;(wrapper.vm as any).refreshData()
    await flushPromises()
    expect((wrapper.vm as any).requestedModelStats).toEqual([{ model: 'A', total_tokens: 10 }])

    // 新数据到达后替换为 B
    resolveSecond({ models: [{ model: 'B', total_tokens: 20 }] })
    await flushPromises()
    expect((wrapper.vm as any).requestedModelStats).toEqual([{ model: 'B', total_tokens: 20 }])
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
          UserTokenRanking: true,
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

describe('admin UsageView request ID column visibility', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.mocked(localStorage.getItem).mockReset().mockReturnValue(null)
    vi.mocked(localStorage.setItem).mockReset()
    list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockReset().mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockReset().mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('keeps request ID hidden by default and allows enabling it from column settings', async () => {
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: UsageTableStub,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          UserBalanceHistoryModal: true,
          AuditLogModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: true,
          GroupDistributionChart: true,
          EndpointDistributionChart: true,
          UserTokenRanking: true,
        },
      },
    })
    await wrapper.vm.$nextTick()

    const usageTable = wrapper.findComponent(UsageTableStub)
    expect(usageTable.props('columns')).not.toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'request_id' })]),
    )

    await wrapper.get('button[title="admin.users.columnSettings"]').trigger('click')
    const requestIdToggle = wrapper.findAll('button').find((button) => button.text() === 'Request ID')
    expect(requestIdToggle).toBeDefined()
    await requestIdToggle!.trigger('click')

    expect(usageTable.props('columns')).toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'request_id', label: 'Request ID' })]),
    )
    expect(localStorage.setItem).toHaveBeenCalledWith(
      'usage-hidden-columns-version',
      '5',
    )
  })
})

describe('admin UsageView handleUserClick', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getById.mockReset()

    list.mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({ trend: [], models: [], groups: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('opens user via include_deleted when clicking a usage row user', async () => {
    getById.mockResolvedValue({ id: 2, email: 'd@test.com', deleted_at: '2026-05-28T00:00:00Z' })

    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: UsageTableStub,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          UserBalanceHistoryModal: true,
          AuditLogModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: true,
          GroupDistributionChart: true,
          EndpointDistributionChart: true,
          UserTokenRanking: true,
        },
      },
    })

    vi.advanceTimersByTime(120)
    await flushPromises()

    await wrapper.find('[data-test="usage-table"] .user-click').trigger('click')
    await flushPromises()

    expect(getById).toHaveBeenCalledWith(2, true)
  })
})

describe('admin UsageView entitlement usage observability', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getModelStats.mockReset()
    adminUsageList.mockReset()
    saveAsMock.mockClear()
    aoaToSheetMock.mockClear()
    sheetAddAoaMock.mockClear()
    bookNewMock.mockClear()
    bookAppendSheetMock.mockClear()
    writeMock.mockClear()

    list.mockResolvedValue({ items: [], total: 0, pages: 0 })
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
    getSnapshotV2.mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockResolvedValue({ models: [] })
    adminUsageList.mockResolvedValue({ items: [], total: 0, pages: 0 })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  const mountUsageView = () => mount(UsageView, {
    global: {
      stubs: {
        AppLayout: AppLayoutStub,
        UsageStatsCards: true,
        UsageFilters: UsageFiltersStub,
        UsageTable: true,
        UsageExportProgress: true,
        UsageCleanupDialog: true,
        UserBalanceHistoryModal: true,
        AuditLogModal: true,
        Pagination: true,
        Select: true,
        DateRangePicker: true,
        Icon: true,
        TokenUsageTrend: true,
        ModelDistributionChart: true,
        GroupDistributionChart: true,
        EndpointDistributionChart: true,
      },
    },
  })

  it('forwards entitlement_id from filters to admin usage list and stats APIs', async () => {
    const wrapper = mountUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()

    list.mockClear()
    getStats.mockClear()

    await wrapper.find('[data-test="apply-entitlement-filter"]').trigger('click')
    await flushPromises()

    expect(list).toHaveBeenCalledWith(
      expect.objectContaining({ entitlement_id: 321 }),
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )
    expect(getStats).toHaveBeenCalledWith(expect.objectContaining({ entitlement_id: 321 }))
  })

  it('exports entitlement_id and billing_source labels', async () => {
    const wrapper = mountUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()

    adminUsageList.mockResolvedValueOnce({
      total: 1,
      pages: 1,
      items: [
        {
          created_at: '2026-06-12T00:00:00Z',
          user: { email: 'admin@example.com' },
          api_key: { name: 'key-a' },
          account: { name: 'account-a' },
          model: 'gpt-5',
          upstream_model: null,
          reasoning_effort: null,
          group: { name: 'sub-group' },
          entitlement_id: 99,
          billing_source: 'entitlement_balance_fallback',
          inbound_endpoint: '/v1/chat/completions',
          upstream_endpoint: '/chat/completions',
          request_type: 'sync',
          input_tokens: 10,
          output_tokens: 20,
          cache_read_tokens: 0,
          cache_creation_tokens: 0,
          input_cost: 0.001,
          output_cost: 0.002,
          cache_read_cost: 0,
          cache_creation_cost: 0,
          rate_multiplier: 1,
          account_rate_multiplier: 1,
          total_cost: 0.003,
          actual_cost: 0.003,
          first_client_flush_ms: null,
          first_sse_event_ms: null,
          first_token_ms: null,
          duration_ms: 120,
          request_id: 'req-export-entitlement',
          user_agent: 'vitest',
          ip_address: '127.0.0.1',
        },
      ],
    })

    await wrapper.find('[data-test="export-usage"]').trigger('click')
    await flushPromises()

    const headers = aoaToSheetMock.mock.calls[0][0][0]
    expect(headers).toContain('Entitlement ID')
    expect(headers).toContain('Billing Source')

    const exportedRows = sheetAddAoaMock.mock.calls[0][1]
    expect(exportedRows[0]).toContain(99)
    expect(exportedRows[0]).toContain('Entitlement Overage Balance Fallback')
    expect(saveAsMock).toHaveBeenCalled()
  })

  it('clears lower-bound pagination when applying entitlement_id filter and exports all pages with exact_total', async () => {
    list.mockResolvedValueOnce({ items: [], total: 21, pages: 2, total_is_lower_bound: true })
      .mockResolvedValueOnce({ items: [], total: 5, pages: 1 })

    const wrapper = mountUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()

    const pagination = wrapper.getComponent({ name: 'Pagination' })
    expect(pagination.props('total')).toBe(21)
    expect(pagination.props('totalIsLowerBound')).toBe(true)

    await wrapper.find('[data-test="apply-entitlement-filter"]').trigger('click')
    await flushPromises()

    expect(list).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: 1, exact_total: false, entitlement_id: 321 }),
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )
    expect(pagination.props('total')).toBe(5)
    expect(pagination.props('totalIsLowerBound')).toBe(false)

    const makeRow = (idx: number) => ({
      created_at: '2026-06-12T00:00:00Z',
      user: { email: 'admin@example.com' },
      api_key: { name: 'key-a' },
      account: { name: 'account-a' },
      model: 'gpt-5',
      upstream_model: null,
      reasoning_effort: null,
      group: { name: 'sub-group' },
      entitlement_id: 321,
      billing_source: 'entitlement_quota',
      inbound_endpoint: '/v1/responses',
      upstream_endpoint: '/responses',
      request_type: 'stream',
      input_tokens: 10,
      output_tokens: 20,
      cache_read_tokens: 0,
      cache_creation_tokens: 0,
      input_cost: 0.001,
      output_cost: 0.002,
      cache_read_cost: 0,
      cache_creation_cost: 0,
      rate_multiplier: 1,
      account_rate_multiplier: 1,
      total_cost: 0.003,
      actual_cost: 0.003,
      first_client_flush_ms: null,
      first_sse_event_ms: null,
      first_token_ms: null,
      duration_ms: 120,
      request_id: `req-${idx}`,
      user_agent: 'vitest',
      ip_address: '127.0.0.1',
    })

    adminUsageList.mockReset()
      .mockResolvedValueOnce({ total: 105, pages: 2, items: Array.from({ length: 100 }, (_, i) => makeRow(i)) })
      .mockResolvedValueOnce({ total: 105, pages: 2, items: Array.from({ length: 5 }, (_, i) => makeRow(100 + i)) })

    await wrapper.find('[data-test="export-usage"]').trigger('click')
    await flushPromises()

    expect(adminUsageList).toHaveBeenNthCalledWith(
      1,
      expect.objectContaining({ page: 1, page_size: 100, exact_total: true, entitlement_id: 321 }),
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )
    expect(adminUsageList).toHaveBeenNthCalledWith(
      2,
      expect.objectContaining({ page: 2, page_size: 100, exact_total: true, entitlement_id: 321 }),
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )
    const exportedRows = sheetAddAoaMock.mock.calls.flatMap((call: any[]) => call[1])
    expect(exportedRows).toHaveLength(105)
    expect(saveAsMock).toHaveBeenCalled()
  })
})

describe('admin UsageView errors tab filter forwarding', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getModelStats.mockReset()
    listErrorLogs.mockReset()

    list.mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockResolvedValue({ models: [] })
    listErrorLogs.mockResolvedValue({ items: [], total: 0, pages: 0 })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('forwards model/account_id/group_id to listErrorLogs on the errors tab', async () => {
    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        UserBalanceHistoryModal: true, AuditLogModal: true, Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        UserTokenRanking: true, OpsErrorLogTable: true, OpsErrorDetailModal: true,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()

    // 模拟用户在过滤器里选择了模型/账户/分组
    const vm = wrapper.vm as any
    vm.filters.model = 'gpt-5.3-codex'
    vm.filters.account_id = 7
    vm.filters.group_id = 3
    await flushPromises()

    // 切换到「错误请求」标签（第二个 tab 按钮）触发 loadAdminErrors
    const tabs = wrapper.findAll('[data-testid="usage-detail-tab"]')
    await tabs[1].trigger('click')
    await flushPromises()

    expect(listErrorLogs).toHaveBeenCalledWith(expect.objectContaining({
      view: 'all',
      model: 'gpt-5.3-codex',
      account_id: 7,
      group_id: 3,
    }))
  })
})

describe('admin UsageView ranking tab', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getModelStats.mockReset()

    list.mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('mounts ranking lazily and drill-down sets user filter then jumps back to usage tab', async () => {
    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        UserBalanceHistoryModal: true, Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        UserTokenRanking: UserTokenRankingStub, OpsErrorLogTable: true, OpsErrorDetailModal: true,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()

    // 懒挂载:切到排行 tab 前不渲染
    expect(wrapper.find('[data-test="ranking"]').exists()).toBe(false)

    const tabs = wrapper.findAll('[data-testid="usage-detail-tab"]')
    expect(tabs).toHaveLength(3)
    await tabs[2].trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-test="ranking"]').exists()).toBe(true)

    // 下钻:设置 user_id、切回用量明细 tab 并按新筛选重新拉取列表
    list.mockClear()
    await wrapper.find('[data-test="ranking"] .pick-user').trigger('click')
    await flushPromises()

    expect((wrapper.vm as any).activeTab).toBe('usage')
    expect((wrapper.vm as any).filters.user_id).toBe(5)
    expect(list).toHaveBeenCalledWith(expect.objectContaining({ user_id: 5 }), expect.anything())
  })
})

describe('admin UsageView column settings migration', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getModelStats.mockReset()

    list.mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.mocked(localStorage.getItem).mockImplementation(() => null)
    vi.mocked(localStorage.setItem).mockImplementation(() => undefined)
    vi.useRealTimers()
  })

  it('removes the retired first_token key without resetting v3 visibility choices', async () => {
    const storage = new Map<string, string>([
      ['usage-hidden-columns', JSON.stringify(['first_token', 'first_sse_event', 'user_agent'])],
      ['usage-hidden-columns-version', '3'],
    ])
    vi.mocked(localStorage.getItem).mockImplementation((key) => storage.get(key) ?? null)
    vi.mocked(localStorage.setItem).mockImplementation((key, value) => { storage.set(key, value) })

    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        UserBalanceHistoryModal: true, AuditLogModal: true, Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        UserTokenRanking: true, OpsErrorLogTable: true, OpsErrorDetailModal: true,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()

    expect(JSON.parse(storage.get('usage-hidden-columns') ?? '[]')).toEqual(['first_sse_event', 'user_agent', 'request_id'])
    expect(storage.get('usage-hidden-columns-version')).toBe('5')
    wrapper.unmount()
  })

  it('preserves v4 timing visibility choices while hiding the new request ID column', async () => {
    const storage = new Map<string, string>([
      ['usage-hidden-columns', JSON.stringify(['first_client_flush', 'user_agent'])],
      ['usage-hidden-columns-version', '4'],
    ])
    vi.mocked(localStorage.getItem).mockImplementation((key) => storage.get(key) ?? null)
    vi.mocked(localStorage.setItem).mockImplementation((key, value) => { storage.set(key, value) })

    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()

    expect(JSON.parse(storage.get('usage-hidden-columns') ?? '[]')).toEqual([
      'first_client_flush',
      'user_agent',
      'request_id',
    ])
    expect(storage.get('usage-hidden-columns-version')).toBe('5')
    wrapper.unmount()
  })

  it('preserves an explicitly visible request ID from the previous upstream marker', async () => {
    const storage = new Map<string, string>([
      ['usage-hidden-columns', JSON.stringify(['first_client_flush', 'user_agent'])],
      ['usage-hidden-columns-version', 'request-id-hidden-by-default'],
    ])
    vi.mocked(localStorage.getItem).mockImplementation((key) => storage.get(key) ?? null)
    vi.mocked(localStorage.setItem).mockImplementation((key, value) => { storage.set(key, value) })

    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()

    expect(JSON.parse(storage.get('usage-hidden-columns') ?? '[]')).toEqual([
      'first_client_flush',
      'user_agent',
    ])
    expect(storage.get('usage-hidden-columns-version')).toBe('5')
    wrapper.unmount()
  })
})

describe('admin UsageView model audit export', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
    adminUsageList.mockReset().mockResolvedValue({
      items: [{
        id: 1,
        created_at: '2026-08-04T00:00:00Z',
        user: { id: 7, email: 'alice@test.com', username: 'Alice' },
        model: 'gpt-5.6-sol',
        upstream_model: 'gpt-5.5',
        upstream_response_model: 'gpt-5.4',
        upstream_model_mismatch: true,
        request_type: 'sync',
        input_tokens: 1,
        output_tokens: 1,
        cache_read_tokens: 0,
        cache_creation_tokens: 0,
        duration_ms: 10,
      }],
      total: 1,
      pages: 1,
    })
    getStats.mockReset().mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockReset().mockResolvedValue({ models: [] })
    aoaToSheetMock.mockClear()
    sheetAddAoaMock.mockClear()
    saveAsMock.mockClear()
    writeMock.mockClear()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('exports requested, sent, response, and mismatch as separate admin columns', async () => {
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    ;(wrapper.vm as any).filters.native_compaction_v2 = true

    await (wrapper.vm as any).exportToExcel()
    await flushPromises()

    expect(adminUsageList).toHaveBeenCalledWith(
      expect.objectContaining({ native_compaction_v2: true }),
      expect.anything()
    )

    const headers = aoaToSheetMock.mock.calls[0][0][0]
    expect(headers.slice(1, 3)).toEqual(['User', 'Username'])
    expect(headers.slice(5, 9)).toEqual([
      'Requested model',
      'Sent upstream model',
      'Upstream response model',
      'Upstream model mismatch',
    ])
    const row = sheetAddAoaMock.mock.calls[0][1][0]
    expect(row.slice(1, 3)).toEqual(['alice@test.com', 'Alice'])
    expect(row.slice(5, 9)).toEqual(['gpt-5.6-sol', 'gpt-5.5', 'gpt-5.4', 'Yes'])
    expect(saveAsMock).toHaveBeenCalledTimes(1)
  })

  it('exports numeric cost components for image and text-only requests', async () => {
    adminUsageList.mockResolvedValueOnce({
      items: [
        { input_cost: 0.001, image_input_cost: 0.020, image_output_cost: 0.120, total_cost: 0.141 },
        { output_cost: 0.003, cache_read_cost: 0.002, cache_creation_cost: 0.004, total_cost: 0.009 },
      ],
      total: 2,
      pages: 1,
    })
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    await (wrapper.vm as any).exportToExcel()
    await flushPromises()

    const headers = aoaToSheetMock.mock.calls[0][0][0]
    const rows = sheetAddAoaMock.mock.calls[0][1]
    const costColumns = [
      'admin.usage.inputCost', 'admin.usage.outputCost', 'usage.imageInputCost',
      'usage.imageOutputCost', 'admin.usage.cacheReadCost', 'admin.usage.cacheCreationCost',
    ].map(header => headers.indexOf(header))
    expect(rows.map(row => costColumns.map(column => row[column]))).toEqual([
      [0.001, 0, 0.020, 0.120, 0, 0],
      [0, 0.003, 0, 0, 0.002, 0.004],
    ])
  })
})
