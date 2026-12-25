import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import UsageExportDialog from '../UsageExportDialog.vue'

const {
  createUserExportTask,
  listUserExportTasks,
  cancelUserExportTask,
  createUserExportDownloadURL,
  triggerNativeExportDownload,
  showSuccess,
  showError,
  showInfo
} = vi.hoisted(() => ({
  createUserExportTask: vi.fn(),
  listUserExportTasks: vi.fn(),
  cancelUserExportTask: vi.fn(),
  createUserExportDownloadURL: vi.fn(),
  triggerNativeExportDownload: vi.fn(),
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
    createAdminExportTask: vi.fn(),
    listAdminExportTasks: vi.fn(),
    cancelAdminExportTask: vi.fn(),
    createAdminExportDownloadURL: vi.fn(),
    triggerNativeExportDownload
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
    t: (key: string) => key
  })
}))

const BaseDialogStub = defineComponent({
  props: ['show', 'title', 'width'],
  emits: ['close'],
  template: '<div v-if="show"><slot /><slot name="footer" /></div>'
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
    triggerNativeExportDownload.mockReset()
    showSuccess.mockReset()
    showError.mockReset()
    showInfo.mockReset()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('defaults to summary mode and creates a summary export task with selected dimensions', async () => {
    createUserExportTask.mockResolvedValue({
      id: 101,
      scope: 'user',
      export_type: 'summary',
      lane: 'fast',
      format: 'csv',
      status: 'pending',
      created_by: 1,
      filters: { start_time: '2026-12-01T00:00:00Z', end_time: '2026-12-26T00:00:00Z' },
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
        startDate: '2026-12-01',
        endDate: '2026-12-25',
        timezone: 'Asia/Shanghai',
        filters: { model: 'gpt-6.3-astra' },
        filterLabels: ['Model: gpt-6.3-astra']
      },
      global: {
        stubs: {
          BaseDialog: BaseDialogStub,
          Pagination: true
        }
      }
    })
    await flushPromises()

    const submitBtn = wrapper.findAll('button').find((b) => b.text() === 'usage.exportCenter.submitSummary')!
    await submitBtn.trigger('click')
    await flushPromises()

    expect(createUserExportTask).toHaveBeenCalledWith(
      expect.objectContaining({
        export_type: 'summary',
        start_date: '2026-12-01',
        end_date: '2026-12-25',
        model: 'gpt-6.3-astra',
        summary_group_by: ['day', 'api_key', 'model']
      })
    )
    expect(showSuccess).toHaveBeenCalledWith('usage.exportCenter.createdSuccess')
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
          Pagination: true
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
          Pagination: true
        }
      }
    })
    await flushPromises()

    const submitBtn = wrapper.findAll('button').find((b) => b.text() === 'usage.exportCenter.submitSummary')!
    expect((submitBtn.element as HTMLButtonElement).disabled).toBe(true)
    expect(wrapper.text()).toContain('replica offline')
    wrapper.unmount()
  })
})
