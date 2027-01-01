import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import UsageExportDialog from '../UsageExportDialog.vue'

const {
  createUserExportTask,
  listUserExportTasks,
  cancelUserExportTask,
  createUserExportDownloadURL,
  createAdminExportTask,
  listAdminExportTasks,
  cancelAdminExportTask,
  createAdminExportDownloadURL,
  triggerNativeExportDownload,
  adminGroupsList,
  adminUsersGetById,
  adminSearchUsers,
  adminSearchApiKeys,
  adminAccountsList,
  adminAccountsGetById,
  showSuccess,
  showError,
  showInfo
} = vi.hoisted(() => ({
  createUserExportTask: vi.fn(),
  listUserExportTasks: vi.fn(),
  cancelUserExportTask: vi.fn(),
  createUserExportDownloadURL: vi.fn(),
  createAdminExportTask: vi.fn(),
  listAdminExportTasks: vi.fn(),
  cancelAdminExportTask: vi.fn(),
  createAdminExportDownloadURL: vi.fn(),
  triggerNativeExportDownload: vi.fn(),
  adminGroupsList: vi.fn(),
  adminUsersGetById: vi.fn(),
  adminSearchUsers: vi.fn(),
  adminSearchApiKeys: vi.fn(),
  adminAccountsList: vi.fn(),
  adminAccountsGetById: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn(),
  showInfo: vi.fn()
}))

vi.mock('@/api/usageExport', () => ({
  usageExportAPI: {
    createUserExportTask,
    listUserExportTasks,
    cancelUserExportTask,
    createUserExportDownloadURL,
    createAdminExportTask,
    listAdminExportTasks,
    cancelAdminExportTask,
    createAdminExportDownloadURL,
    triggerNativeExportDownload
  }
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    groups: { list: adminGroupsList },
    users: { getById: adminUsersGetById },
    usage: { searchUsers: adminSearchUsers, searchApiKeys: adminSearchApiKeys },
    accounts: { list: adminAccountsList, getById: adminAccountsGetById }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showSuccess,
    showError,
    showInfo
  })
}))

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => {
      if (!params) return key
      return `${key}:${JSON.stringify(params)}`
    }
  })
}))

const BaseDialogStub = defineComponent({
  props: ['show', 'title', 'width'],
  emits: ['close'],
  template: '<div v-if="show"><slot /><slot name="footer" /></div>'
})

const SelectStub = defineComponent({
  props: ['modelValue', 'options', 'searchable', 'creatable', 'clearable'],
  emits: ['update:modelValue'],
  template: '<select :value="modelValue ?? \'\'" @change="$emit(\'update:modelValue\', $event.target.value || null)" />'
})

describe('UsageExportDialog', () => {
  beforeEach(() => {
    createUserExportTask.mockReset()
    listUserExportTasks.mockReset().mockResolvedValue({ items: [], total: 0, page: 1, page_size: 6, pages: 0 })
    cancelUserExportTask.mockReset().mockResolvedValue({ id: 1, status: 'canceled' })
    createUserExportDownloadURL.mockReset().mockResolvedValue({
      url: '/api/v1/usage-export-files/1?token=abc',
      file_name: 'usage_summary_2026-12-01_to_2026-12-25.csv'
    })
    createAdminExportTask.mockReset()
    listAdminExportTasks.mockReset().mockResolvedValue({ items: [], total: 0, page: 1, page_size: 6, pages: 0 })
    cancelAdminExportTask.mockReset().mockResolvedValue({ id: 1, status: 'canceled' })
    createAdminExportDownloadURL.mockReset()
    triggerNativeExportDownload.mockReset()
    adminGroupsList.mockReset().mockResolvedValue({ items: [{ id: 2, name: 'Pro' }] })
    adminUsersGetById.mockReset().mockResolvedValue({ id: 1, email: 'boss@example.com' })
    adminSearchUsers.mockReset().mockResolvedValue([{ id: 42, email: 'alice@example.com', deleted: false }])
    adminSearchApiKeys.mockReset().mockResolvedValue([])
    adminAccountsList.mockReset().mockResolvedValue({ items: [] })
    adminAccountsGetById.mockReset().mockResolvedValue({ id: 9, name: 'flux-main' })
    showSuccess.mockReset()
    showError.mockReset()
    showInfo.mockReset()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('defaults to summary mode and allows editing date range directly inside the dialog', async () => {
    createUserExportTask.mockResolvedValue({
      id: 101,
      scope: 'user',
      export_type: 'summary',
      lane: 'fast',
      format: 'csv',
      status: 'pending',
      created_by: 1,
      filters: { start_time: '2026-11-01T00:00:00Z', end_time: '2026-12-01T00:00:00Z' },
      summary_group_by: ['day', 'api_key', 'model'],
      timezone: 'Asia/Shanghai',
      snapshot_end_at: '2026-12-25T16:00:00Z',
      estimated_rows: 0,
      exported_rows: 0,
      progress_pct: 0,
      storage_driver: 'local',
      file_size_bytes: 0,
      part_count: 0,
      read_source: 'replica',
      created_at: '2026-12-25T16:00:00Z',
      updated_at: '2026-12-25T16:00:00Z'
    })

    const wrapper = mount(UsageExportDialog, {
      props: {
        show: true,
        scope: 'user',
        startDate: '2026-12-26',
        endDate: '2026-12-27',
        timezone: 'Asia/Shanghai',
        filters: { model: 'gpt-6.3-astra' },
        modelOptions: [{ value: 'gpt-6.3-astra', label: 'gpt-6.3-astra' }]
      },
      global: {
        stubs: {
          BaseDialog: BaseDialogStub,
          Pagination: true,
          Select: SelectStub
        }
      }
    })
    await flushPromises()

    await wrapper.get('[data-testid="export-start-date"]').setValue('2026-11-01')
    await wrapper.get('[data-testid="export-end-date"]').setValue('2026-11-30')

    const submitBtn = wrapper.findAll('button').find((b) => b.text() === 'usage.exportCenter.submitSummary')!
    await submitBtn.trigger('click')
    await flushPromises()

    expect(createUserExportTask).toHaveBeenCalledWith(
      expect.objectContaining({
        export_type: 'summary',
        start_date: '2026-11-01',
        end_date: '2026-11-30',
        model: 'gpt-6.3-astra',
        summary_group_by: ['day', 'api_key', 'model']
      })
    )
    expect(showSuccess).toHaveBeenCalledWith('usage.exportCenter.createdSuccess')
    wrapper.unmount()
  })

  it('resolves prefilled admin user email, supports clearing scope to export all users, and validates detail 31-day cap', async () => {
    createAdminExportTask.mockResolvedValue({
      id: 202,
      scope: 'admin',
      export_type: 'detail',
      lane: 'fast',
      format: 'csv',
      status: 'pending',
      created_by: 1,
      filters: { start_time: '2026-12-01T00:00:00Z', end_time: '2026-12-28T00:00:00Z' },
      summary_group_by: [],
      timezone: 'Asia/Shanghai',
      snapshot_end_at: '2026-12-27T16:00:00Z',
      estimated_rows: 0,
      exported_rows: 0,
      progress_pct: 0,
      storage_driver: 'local',
      file_size_bytes: 0,
      part_count: 0,
      read_source: 'replica',
      created_at: '2026-12-27T16:00:00Z',
      updated_at: '2026-12-27T16:00:00Z'
    })

    const wrapper = mount(UsageExportDialog, {
      props: {
        show: true,
        scope: 'admin',
        startDate: '2026-12-26',
        endDate: '2026-12-27',
        timezone: 'Asia/Shanghai',
        filters: { user_id: 1 },
        modelOptions: ['gpt-6.3-astra']
      },
      global: {
        stubs: {
          BaseDialog: BaseDialogStub,
          Pagination: true,
          Select: SelectStub
        }
      }
    })
    await flushPromises()

    expect(adminUsersGetById).toHaveBeenCalledWith(1, true)
    expect(wrapper.text()).toContain('boss@example.com (#1)')

    // 1. 清空筛选为全量导出
    await wrapper.get('[data-testid="export-clear-filters"]').trigger('click')
    expect(wrapper.text()).toContain('usage.exportCenter.allUsersScope')

    // 2. 选择超过 31 天的区间并切换到明细模式，按钮应禁用并提示超限
    await wrapper.get('[data-testid="export-start-date"]').setValue('2026-10-01')
    await wrapper.get('[data-testid="export-end-date"]').setValue('2026-12-27')
    const detailModeBtn = wrapper.findAll('button').find((b) => b.text().includes('usage.exportCenter.detailTitle'))!
    await detailModeBtn.trigger('click')

    const submitDetailBtn = wrapper.findAll('button').find((b) => b.text() === 'usage.exportCenter.submitDetail')!
    expect((submitDetailBtn.element as HTMLButtonElement).disabled).toBe(true)
    expect(wrapper.text()).toContain('usage.exportCenter.rangeTooLarge')

    // 3. 调整为合法 27 天明细并提交，验证 payload 不再携带 user_id=1
    await wrapper.get('[data-testid="export-start-date"]').setValue('2026-12-01')
    await wrapper.get('[data-testid="export-end-date"]').setValue('2026-12-27')
    expect((submitDetailBtn.element as HTMLButtonElement).disabled).toBe(false)
    await submitDetailBtn.trigger('click')
    await flushPromises()

    expect(createAdminExportTask).toHaveBeenCalledTimes(1)
    const sent = createAdminExportTask.mock.calls[0][0]
    expect(sent.export_type).toBe('detail')
    expect(sent.start_date).toBe('2026-12-01')
    expect(sent.end_date).toBe('2026-12-27')
    expect(sent.user_id).toBeUndefined()
    wrapper.unmount()
  })

  it('triggers native download url for completed zip task without buffering in memory', async () => {
    listUserExportTasks.mockResolvedValue({
      items: [
        {
          id: 88,
          scope: 'user',
          export_type: 'detail',
          lane: 'slow',
          format: 'zip',
          status: 'succeeded',
          created_by: 1416,
          filters: { start_time: '2026-11-30T16:00:00Z', end_time: '2026-12-25T16:00:00Z' },
          summary_group_by: [],
          timezone: 'Asia/Shanghai',
          snapshot_end_at: '2026-12-25T16:00:00Z',
          estimated_rows: 3841525,
          exported_rows: 3841525,
          progress_pct: 100,
          storage_driver: 'local',
          file_name: 'usage_detail_2026-12-01_to_2026-12-25.zip',
          file_size_bytes: 112 * 1024 * 1024,
          part_count: 8,
          read_source: 'replica',
          created_at: '2026-12-25T16:00:00Z',
          updated_at: '2026-12-25T16:07:00Z',
          expires_at: '2026-12-26T16:07:00Z'
        }
      ],
      total: 1,
      page: 1,
      page_size: 6,
      pages: 1
    })

    const wrapper = mount(UsageExportDialog, {
      props: {
        show: true,
        scope: 'user',
        startDate: '2026-12-01',
        endDate: '2026-12-25',
        filters: {}
      },
      global: {
        stubs: {
          BaseDialog: BaseDialogStub,
          Pagination: true,
          Select: SelectStub
        }
      }
    })
    await flushPromises()

    expect(wrapper.text()).toContain('2026-12-01 ~ 2026-12-25')
    expect(wrapper.text()).toContain('ZIP')
    expect(wrapper.text()).toContain('usage.exportCenter.slowLane')

    const downloadBtn = wrapper.findAll('button').find((b) => b.text() === 'usage.exportCenter.download')!
    await downloadBtn.trigger('click')
    await flushPromises()

    expect(createUserExportDownloadURL).toHaveBeenCalledWith(88)
    expect(triggerNativeExportDownload).toHaveBeenCalledWith(
      '/api/v1/usage-export-files/1?token=abc',
      'usage_summary_2026-12-01_to_2026-12-25.csv'
    )
    wrapper.unmount()
  })

  it('disables submit when startDate > endDate and shows visible error if task list fails to load', async () => {
    listUserExportTasks.mockRejectedValueOnce(new Error('replica offline'))

    const wrapper = mount(UsageExportDialog, {
      props: {
        show: true,
        scope: 'user',
        startDate: '2026-12-25',
        endDate: '2026-12-01',
        filters: {}
      },
      global: {
        stubs: {
          BaseDialog: BaseDialogStub,
          Pagination: true,
          Select: SelectStub
        }
      }
    })
    await flushPromises()

    const submitBtn = wrapper.findAll('button').find((b) => b.text() === 'usage.exportCenter.submitSummary')!
    expect((submitBtn.element as HTMLButtonElement).disabled).toBe(true)
    expect(wrapper.text()).toContain('replica offline')
    wrapper.unmount()
  })

  it('clears legacy stream filter completely and renders scope summary on task rows', async () => {
    listUserExportTasks.mockResolvedValue({
      items: [
        {
          id: 99,
          scope: 'user',
          export_type: 'summary',
          lane: 'fast',
          format: 'csv',
          status: 'succeeded',
          created_by: 7,
          filters: {
            start_time: '2026-12-01T00:00:00Z',
            end_time: '2026-12-08T00:00:00Z',
            model: 'gpt-6.3-astra',
            api_key_id: 12
          },
          summary_group_by: ['day', 'model'],
          timezone: 'Asia/Shanghai',
          snapshot_end_at: '2026-12-08T00:00:00Z',
          estimated_rows: 10,
          exported_rows: 10,
          progress_pct: 100,
          storage_driver: 'local',
          file_size_bytes: 512,
          part_count: 1,
          read_source: 'replica',
          created_at: '2026-12-08T00:00:00Z',
          updated_at: '2026-12-08T00:00:01Z'
        }
      ],
      total: 1,
      page: 1,
      page_size: 6,
      pages: 1
    })
    createUserExportTask.mockResolvedValue({
      id: 100,
      scope: 'user',
      export_type: 'summary',
      lane: 'fast',
      format: 'csv',
      status: 'pending',
      created_by: 7,
      filters: { start_time: '2026-12-01T00:00:00Z', end_time: '2026-12-08T00:00:00Z' },
      summary_group_by: ['day', 'api_key', 'model'],
      timezone: 'Asia/Shanghai',
      snapshot_end_at: '2026-12-08T00:00:00Z',
      estimated_rows: 0,
      exported_rows: 0,
      progress_pct: 0,
      storage_driver: 'local',
      file_size_bytes: 0,
      part_count: 0,
      read_source: 'replica',
      created_at: '2026-12-08T00:00:00Z',
      updated_at: '2026-12-08T00:00:00Z'
    })

    const wrapper = mount(UsageExportDialog, {
      props: {
        show: true,
        scope: 'user',
        startDate: '2026-12-01',
        endDate: '2026-12-07',
        filters: { stream: true }
      },
      global: {
        stubs: {
          BaseDialog: BaseDialogStub,
          Pagination: true,
          Select: SelectStub
        }
      }
    })
    await flushPromises()

    expect(wrapper.text()).toContain('gpt-6.3-astra')
    expect(wrapper.text()).toContain('usage.apiKeyFilter #12')

    // 清空 legacy stream 筛选后提交，payload 不应残留 stream 或 request_type
    await wrapper.get('[data-testid="export-clear-filters"]').trigger('click')
    const submitBtn = wrapper.findAll('button').find((b) => b.text() === 'usage.exportCenter.submitSummary')!
    await submitBtn.trigger('click')
    await flushPromises()

    const sent = createUserExportTask.mock.calls[0][0]
    expect(sent.stream).toBeUndefined()
    expect(sent.request_type).toBeUndefined()
    wrapper.unmount()
  })

  it('does not start polling after unmount when an in-flight task list request resolves late', async () => {
    vi.useFakeTimers()
    try {
      let resolveList!: (value: any) => void
      listUserExportTasks.mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            resolveList = resolve
          })
      )

      const wrapper = mount(UsageExportDialog, {
        props: {
          show: true,
          scope: 'user',
          startDate: '2026-12-01',
          endDate: '2026-12-07',
          filters: {}
        },
        global: {
          stubs: {
            BaseDialog: BaseDialogStub,
            Pagination: true,
            Select: SelectStub
          }
        }
      })

      expect(listUserExportTasks).toHaveBeenCalledTimes(1)
      wrapper.unmount()

      resolveList({
        items: [
          {
            id: 201,
            scope: 'user',
            export_type: 'detail',
            lane: 'slow',
            format: 'csv',
            status: 'running',
            created_by: 7,
            filters: { start_time: '2026-12-01T00:00:00Z', end_time: '2026-12-08T00:00:00Z' },
            summary_group_by: [],
            timezone: 'Asia/Shanghai',
            snapshot_end_at: '2026-12-08T00:00:00Z',
            estimated_rows: 100,
            exported_rows: 10,
            progress_pct: 10,
            storage_driver: 'local',
            file_size_bytes: 0,
            part_count: 1,
            read_source: 'replica',
            created_at: '2026-12-08T00:00:00Z',
            updated_at: '2026-12-08T00:00:00Z'
          }
        ],
        total: 1,
        page: 1,
        page_size: 6,
        pages: 1
      })
      await flushPromises()

      vi.advanceTimersByTime(10000)
      await flushPromises()
      expect(listUserExportTasks).toHaveBeenCalledTimes(1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('ignores stale rejected loadTasks error and does not re-arm auto-download across close/reopen', async () => {
    let rejectFirstList!: (reason?: unknown) => void
    let resolveCreate!: (value: any) => void
    listUserExportTasks
      .mockImplementationOnce(
        () =>
          new Promise((_resolve, reject) => {
            rejectFirstList = reject
          })
      )
      .mockResolvedValue({
        items: [
          {
            id: 301,
            scope: 'user',
            export_type: 'summary',
            lane: 'fast',
            format: 'csv',
            status: 'succeeded',
            created_by: 7,
            filters: { start_time: '2026-12-01T00:00:00Z', end_time: '2026-12-08T00:00:00Z' },
            summary_group_by: ['day'],
            timezone: 'Asia/Shanghai',
            snapshot_end_at: '2026-12-08T00:00:00Z',
            estimated_rows: 1,
            exported_rows: 1,
            progress_pct: 100,
            storage_driver: 'local',
            file_size_bytes: 64,
            part_count: 1,
            read_source: 'replica',
            created_at: '2026-12-08T00:00:00Z',
            updated_at: '2026-12-08T00:00:01Z'
          }
        ],
        total: 1,
        page: 1,
        page_size: 6,
        pages: 1
      })
    createUserExportTask.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveCreate = resolve
        })
    )

    const wrapper = mount(UsageExportDialog, {
      props: {
        show: true,
        scope: 'user',
        startDate: '2026-12-01',
        endDate: '2026-12-07',
        filters: {}
      },
      global: {
        stubs: {
          BaseDialog: BaseDialogStub,
          Pagination: true,
          Select: SelectStub
        }
      }
    })

    // Start submit in session 1, then close & reopen into session 2 before either resolves.
    const submitBtn = wrapper.findAll('button').find((b) => b.text() === 'usage.exportCenter.submitSummary')!
    await submitBtn.trigger('click')
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    await flushPromises()

    // Stale rejection from session 1 must not display an error banner over session 2.
    rejectFirstList(new Error('stale network error'))
    // Session 1 creation resolving during session 2 must not re-arm auto-download.
    resolveCreate({ id: 301, export_type: 'summary' })
    await flushPromises()

    expect(wrapper.text()).not.toContain('stale network error')
    expect(createUserExportDownloadURL).not.toHaveBeenCalled()
    expect(triggerNativeExportDownload).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
