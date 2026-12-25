<template>
  <BaseDialog :show="show" :title="t('usage.exportCenter.title')" width="wide" @close="handleClose">
    <div class="space-y-5">
      <!-- 当前筛选范围摘要 -->
      <div class="rounded-xl border border-gray-200 bg-gray-50/70 px-4 py-3 dark:border-dark-700 dark:bg-dark-800/60">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="text-xs font-medium uppercase tracking-wide text-gray-500 dark:text-gray-400">
            {{ t('usage.exportCenter.currentScope') }}
          </span>
          <span class="text-xs font-semibold text-gray-800 dark:text-gray-100">
            {{ startDate }} ~ {{ endDate }}
          </span>
        </div>
        <div v-if="filterChips.length > 0" class="mt-2 flex flex-wrap gap-1.5">
          <span
            v-for="chip in filterChips"
            :key="chip"
            class="inline-flex items-center rounded-md bg-white px-2 py-0.5 text-xs text-gray-600 shadow-sm ring-1 ring-gray-200 dark:bg-dark-700 dark:text-gray-200 dark:ring-dark-600"
          >
            {{ chip }}
          </span>
        </div>
      </div>

      <!-- 导出模式选择：默认推荐汇总报表 + 异步原始明细 -->
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <button
          type="button"
          class="flex flex-col rounded-xl border p-4 text-left transition-all"
          :class="
            exportType === 'summary'
              ? 'border-primary-500 bg-primary-50/60 ring-2 ring-primary-500/20 dark:border-primary-400 dark:bg-primary-900/20'
              : 'border-gray-200 bg-white hover:border-gray-300 dark:border-dark-700 dark:bg-dark-800 dark:hover:border-dark-600'
          "
          @click="exportType = 'summary'"
        >
          <div class="flex items-center justify-between gap-2">
            <span class="text-sm font-semibold text-gray-900 dark:text-white">
              {{ t('usage.exportCenter.summaryTitle') }}
            </span>
            <span class="rounded-full bg-emerald-100 px-2 py-0.5 text-[11px] font-semibold text-emerald-700 dark:bg-emerald-500/20 dark:text-emerald-300">
              {{ t('usage.exportCenter.recommended') }}
            </span>
          </div>
          <p class="mt-1.5 text-xs leading-relaxed text-gray-600 dark:text-gray-300">
            {{ summaryDesc }}
          </p>
        </button>

        <button
          type="button"
          class="flex flex-col rounded-xl border p-4 text-left transition-all"
          :class="
            exportType === 'detail'
              ? 'border-primary-500 bg-primary-50/60 ring-2 ring-primary-500/20 dark:border-primary-400 dark:bg-primary-900/20'
              : 'border-gray-200 bg-white hover:border-gray-300 dark:border-dark-700 dark:bg-dark-800 dark:hover:border-dark-600'
          "
          @click="exportType = 'detail'"
        >
          <div class="flex items-center justify-between gap-2">
            <span class="text-sm font-semibold text-gray-900 dark:text-white">
              {{ t('usage.exportCenter.detailTitle') }}
            </span>
            <span class="rounded-full bg-blue-100 px-2 py-0.5 text-[11px] font-semibold text-blue-700 dark:bg-blue-500/20 dark:text-blue-300">
              {{ t('usage.exportCenter.asyncTag') }}
            </span>
          </div>
          <p class="mt-1.5 text-xs leading-relaxed text-gray-600 dark:text-gray-300">
            {{ t('usage.exportCenter.detailDesc') }}
          </p>
        </button>
      </div>

      <!-- 汇总维度勾选（仅汇总模式展示） -->
      <div
        v-if="exportType === 'summary'"
        class="rounded-xl border border-gray-200 p-4 dark:border-dark-700"
      >
        <div class="text-xs font-semibold text-gray-700 dark:text-gray-200">
          {{ t('usage.exportCenter.summaryDimensions') }}
        </div>
        <div class="mt-2.5 flex flex-wrap gap-2">
          <button
            v-for="dim in availableDimensions"
            :key="dim.value"
            type="button"
            class="rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors"
            :class="
              selectedDimensions.includes(dim.value)
                ? 'border-primary-500 bg-primary-600 text-white dark:border-primary-400 dark:bg-primary-500'
                : 'border-gray-200 bg-white text-gray-700 hover:bg-gray-50 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-200 dark:hover:bg-dark-700'
            "
            @click="toggleDimension(dim.value)"
          >
            {{ dim.label }}
          </button>
        </div>
      </div>

      <!-- 创建按钮行 -->
      <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-gray-200 bg-white px-4 py-3 dark:border-dark-700 dark:bg-dark-800/80">
        <p class="text-xs text-gray-500 dark:text-gray-400">
          {{
            exportType === 'summary'
              ? t('usage.exportCenter.summaryFooterHint')
              : t('usage.exportCenter.detailFooterHint')
          }}
        </p>
        <button
          type="button"
          class="btn btn-primary shrink-0"
          :disabled="submitting || !canSubmit"
          @click="submitExport"
        >
          {{
            submitting
              ? t('usage.exportCenter.submitting')
              : exportType === 'summary'
                ? t('usage.exportCenter.submitSummary')
                : t('usage.exportCenter.submitDetail')
          }}
        </button>
      </div>

      <!-- 异步导出任务中心列表 -->
      <div class="rounded-xl border border-gray-200 p-4 dark:border-dark-700">
        <div class="flex items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <h4 class="text-sm font-semibold text-gray-800 dark:text-gray-100">
              {{ t('usage.exportCenter.taskListTitle') }}
            </h4>
            <span
              v-if="hasActiveTasks"
              class="inline-flex items-center gap-1 rounded-full bg-blue-100 px-2 py-0.5 text-[11px] font-medium text-blue-700 dark:bg-blue-500/20 dark:text-blue-300"
            >
              <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-blue-500"></span>
              {{ t('usage.exportCenter.autoRefreshing') }}
            </span>
          </div>
          <button type="button" class="btn btn-ghost btn-sm" :disabled="tasksLoading" @click="loadTasks()">
            {{ t('common.refresh') }}
          </button>
        </div>

        <div class="mt-3 space-y-2.5">
          <div v-if="tasksLoading && tasks.length === 0" class="py-4 text-center text-sm text-gray-500 dark:text-gray-400">
            {{ t('usage.exportCenter.loadingTasks') }}
          </div>
          <div v-else-if="loadError && tasks.length === 0" class="py-4 text-center text-sm text-rose-600 dark:text-rose-400">
            {{ loadError }}
          </div>
          <div v-else-if="tasks.length === 0" class="py-6 text-center text-sm text-gray-500 dark:text-gray-400">
            {{ t('usage.exportCenter.noTasks') }}
          </div>
          <div
            v-else
            v-for="task in tasks"
            :key="task.id"
            class="rounded-lg border border-gray-100 bg-gray-50/50 p-3 dark:border-dark-700 dark:bg-dark-800/40"
          >
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex flex-wrap items-center gap-2">
                <span :class="statusClass(task.status)" class="rounded-full px-2 py-0.5 text-xs font-semibold">
                  {{ statusLabel(task.status) }}
                </span>
                <span class="rounded bg-gray-200/80 px-1.5 py-0.5 text-[11px] font-medium text-gray-700 dark:bg-dark-700 dark:text-gray-200">
                  {{ task.export_type === 'summary' ? t('usage.exportCenter.typeSummary') : t('usage.exportCenter.typeDetail') }}
                </span>
                <span
                  v-if="task.lane === 'slow'"
                  class="rounded bg-amber-100 px-1.5 py-0.5 text-[11px] font-medium text-amber-700 dark:bg-amber-500/20 dark:text-amber-300"
                >
                  {{ t('usage.exportCenter.slowLane') }}
                </span>
                <span class="text-xs text-gray-400">#{{ task.id }}</span>
              </div>

              <div class="flex items-center gap-2">
                <span class="text-xs text-gray-400">{{ formatDateTime(task.created_at) }}</span>
                <button
                  v-if="task.status === 'succeeded'"
                  type="button"
                  class="btn btn-primary btn-xs"
                  :disabled="downloadingTaskId === task.id"
                  @click="downloadTask(task)"
                >
                  {{
                    downloadingTaskId === task.id
                      ? t('usage.exportCenter.downloading')
                      : t('usage.exportCenter.download')
                  }}
                </button>
                <button
                  v-if="task.status === 'pending' || task.status === 'running'"
                  type="button"
                  class="btn btn-ghost btn-xs text-rose-600 hover:text-rose-700 dark:text-rose-300"
                  :disabled="cancelingTaskId === task.id"
                  @click="cancelTask(task)"
                >
                  {{ t('usage.exportCenter.cancel') }}
                </button>
              </div>
            </div>

            <!-- 进度条（运行中 / 排队中展示） -->
            <div v-if="task.status === 'running' || task.status === 'pending'" class="mt-2.5">
              <div class="h-1.5 w-full overflow-hidden rounded-full bg-gray-200 dark:bg-dark-700">
                <div
                  class="h-full rounded-full bg-primary-500 transition-all duration-300"
                  :style="{ width: `${task.status === 'pending' ? 5 : Math.max(task.progress_pct, 5)}%` }"
                ></div>
              </div>
            </div>

            <!-- 任务指标信息 -->
            <div class="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-gray-500 dark:text-gray-400">
              <span>{{ t('usage.exportCenter.range') }}: {{ formatTaskRange(task) }}</span>
              <span>{{ t('usage.exportCenter.rows') }}: {{ task.exported_rows.toLocaleString() }}</span>
              <span v-if="task.status === 'running'">{{ task.progress_pct }}%</span>
              <span v-if="task.status === 'succeeded'">
                {{ task.format.toUpperCase() }}
                <template v-if="task.format === 'zip' && task.part_count > 1">
                  · {{ t('usage.exportCenter.partsCount', { count: task.part_count }) }}
                </template>
                · {{ formatBytes(task.file_size_bytes) }}
              </span>
              <span v-if="task.status === 'succeeded' && task.expires_at">
                {{ t('usage.exportCenter.expiresAt') }}: {{ formatDateTime(task.expires_at) }}
              </span>
            </div>

            <div v-if="task.error_message" class="mt-1.5 text-xs text-rose-600 dark:text-rose-400">
              {{ task.error_message }}
            </div>
          </div>
        </div>

        <Pagination
          v-if="tasksTotal > tasksPageSize"
          class="mt-4"
          :total="tasksTotal"
          :page="tasksPage"
          :page-size="tasksPageSize"
          :page-size-options="[6]"
          :show-page-size-selector="false"
          @update:page="handlePageChange"
        />
      </div>
    </div>

    <template #footer>
      <div class="flex justify-end">
        <button type="button" class="btn btn-secondary" @click="handleClose">
          {{ t('common.close') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Pagination from '@/components/common/Pagination.vue'
import {
  usageExportAPI,
  type CreateAdminUsageExportRequest,
  type CreateUserUsageExportRequest,
  type UsageExportScope,
  type UsageExportSummaryDimension,
  type UsageExportTask,
  type UsageExportType
} from '@/api/usageExport'

interface Props {
  show: boolean
  scope: UsageExportScope
  startDate: string
  endDate: string
  timezone?: string
  /** 当前页面筛选条件（会自动带入新建的导出任务） */
  filters: Record<string, unknown>
  /** 可选用于展示筛选摘要标签 */
  filterLabels?: string[]
}

const props = defineProps<Props>()
const emit = defineEmits<{
  close: []
  activeCountChange: [count: number]
}>()

const { t } = useI18n()
const appStore = useAppStore()

const exportType = ref<UsageExportType>('summary')
const selectedDimensions = ref<UsageExportSummaryDimension[]>(
  props.scope === 'admin' ? ['day', 'user', 'model'] : ['day', 'api_key', 'model']
)

const tasks = ref<UsageExportTask[]>([])
const tasksLoading = ref(false)
const loadError = ref('')
const tasksPage = ref(1)
const tasksPageSize = ref(6)
const tasksTotal = ref(0)
const submitting = ref(false)
const downloadingTaskId = ref<number | null>(null)
const cancelingTaskId = ref<number | null>(null)
const pendingAutoDownloadTaskId = ref<number | null>(null)

let pollTimer: ReturnType<typeof setInterval> | null = null
let requestSeq = 0

const availableDimensions = computed<Array<{ value: UsageExportSummaryDimension; label: string }>>(() => {
  const base: Array<{ value: UsageExportSummaryDimension; label: string }> = [
    { value: 'day', label: t('usage.exportCenter.dimDay') },
    { value: 'api_key', label: t('usage.exportCenter.dimApiKey') },
    { value: 'model', label: t('usage.exportCenter.dimModel') },
    { value: 'group', label: t('usage.exportCenter.dimGroup') },
    { value: 'billing_mode', label: t('usage.exportCenter.dimBillingMode') }
  ]
  if (props.scope === 'admin') {
    return [
      base[0],
      { value: 'user', label: t('usage.exportCenter.dimUser') },
      base[1],
      { value: 'account', label: t('usage.exportCenter.dimAccount') },
      base[2],
      base[3],
      { value: 'entitlement', label: t('usage.exportCenter.dimEntitlement') },
      base[4]
    ]
  }
  return base
})

const summaryDesc = computed(() =>
  props.scope === 'admin' ? t('usage.exportCenter.summaryDescAdmin') : t('usage.exportCenter.summaryDescUser')
)

const filterChips = computed(() => (props.filterLabels || []).filter((item) => Boolean(item)))

const canSubmit = computed(() => {
  if (!props.startDate || !props.endDate || props.startDate > props.endDate) return false
  if (exportType.value === 'summary' && selectedDimensions.value.length === 0) return false
  return true
})

const hasActiveTasks = computed(() =>
  tasks.value.some((task) => task.status === 'pending' || task.status === 'running')
)

const toggleDimension = (dim: UsageExportSummaryDimension) => {
  const idx = selectedDimensions.value.indexOf(dim)
  if (idx >= 0) {
    if (selectedDimensions.value.length <= 1) return
    selectedDimensions.value.splice(idx, 1)
  } else {
    selectedDimensions.value.push(dim)
  }
}

const stopPolling = () => {
  if (pollTimer !== null) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

const syncPolling = () => {
  if (props.show && hasActiveTasks.value) {
    if (pollTimer === null) {
      pollTimer = setInterval(() => {
        void loadTasks(true)
      }, 2500)
    }
  } else {
    stopPolling()
  }
}

const loadTasks = async (silent = false) => {
  const seq = ++requestSeq
  if (!silent) tasksLoading.value = true
  try {
    const res =
      props.scope === 'admin'
        ? await usageExportAPI.listAdminExportTasks(tasksPage.value, tasksPageSize.value)
        : await usageExportAPI.listUserExportTasks(tasksPage.value, tasksPageSize.value)
    if (seq !== requestSeq) return
    loadError.value = ''
    tasks.value = res.items || []
    tasksTotal.value = res.total || 0
    const activeCount = tasks.value.filter((item) => item.status === 'pending' || item.status === 'running').length
    emit('activeCountChange', activeCount)

    // 刚提交的快速汇总任务若在打开窗口期间秒级完成，自动拉起浏览器下载
    if (pendingAutoDownloadTaskId.value !== null) {
      const target = tasks.value.find((item) => item.id === pendingAutoDownloadTaskId.value)
      if (target && target.status === 'succeeded') {
        pendingAutoDownloadTaskId.value = null
        void downloadTask(target)
      } else if (target && (target.status === 'failed' || target.status === 'canceled')) {
        pendingAutoDownloadTaskId.value = null
      }
    }
  } catch (error: any) {
    if (!silent) {
      loadError.value = error?.message || t('usage.failedToLoad')
      console.error('Failed to load export tasks:', error)
    }
  } finally {
    if (seq === requestSeq) {
      tasksLoading.value = false
      syncPolling()
    }
  }
}

const toPositiveInt = (val: unknown): number | undefined => {
  if (typeof val === 'number' && Number.isFinite(val) && val > 0) return Math.trunc(val)
  if (typeof val === 'string' && val.trim() !== '') {
    const n = Number(val.trim())
    if (Number.isFinite(n) && n > 0) return Math.trunc(n)
  }
  return undefined
}

const toFiniteInt = (val: unknown): number | undefined => {
  if (typeof val === 'number' && Number.isFinite(val)) return Math.trunc(val)
  if (typeof val === 'string' && val.trim() !== '') {
    const n = Number(val.trim())
    if (Number.isFinite(n)) return Math.trunc(n)
  }
  return undefined
}

const buildCreatePayload = (): CreateUserUsageExportRequest | CreateAdminUsageExportRequest => {
  const tz = props.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone || 'Asia/Shanghai'
  const f = props.filters || {}
  const base: CreateUserUsageExportRequest = {
    export_type: exportType.value,
    start_date: props.startDate,
    end_date: props.endDate,
    timezone: tz
  }
  if (exportType.value === 'summary') {
    base.summary_group_by = [...selectedDimensions.value]
  }
  const apiKeyId = toPositiveInt(f.api_key_id)
  if (apiKeyId !== undefined) base.api_key_id = apiKeyId
  const groupId = toPositiveInt(f.group_id)
  if (groupId !== undefined) base.group_id = groupId
  if (typeof f.model === 'string' && f.model.trim()) base.model = f.model.trim()
  if (typeof f.request_type === 'string' && f.request_type.trim()) {
    base.request_type = f.request_type.trim() as CreateUserUsageExportRequest['request_type']
  } else if (typeof f.stream === 'boolean') {
    base.stream = f.stream
  }
  if (typeof f.native_compaction_v2 === 'boolean') base.native_compaction_v2 = f.native_compaction_v2
  const billingType = toFiniteInt(f.billing_type)
  if (billingType !== undefined) base.billing_type = billingType
  if (typeof f.billing_mode === 'string' && f.billing_mode.trim()) base.billing_mode = f.billing_mode.trim()

  if (props.scope !== 'admin') {
    return base
  }
  const adminPayload: CreateAdminUsageExportRequest = { ...base }
  const userId = toPositiveInt(f.user_id)
  if (userId !== undefined) adminPayload.user_id = userId
  const accountId = toPositiveInt(f.account_id)
  if (accountId !== undefined) adminPayload.account_id = accountId
  const entitlementId = toPositiveInt(f.entitlement_id)
  if (entitlementId !== undefined) adminPayload.entitlement_id = entitlementId
  if (f.model_source === 'requested' || f.model_source === 'upstream') adminPayload.model_source = f.model_source
  if (typeof f.request_id === 'string' && f.request_id.trim()) adminPayload.request_id = f.request_id.trim()
  if (typeof f.upstream_model_mismatch === 'boolean') {
    adminPayload.upstream_model_mismatch = f.upstream_model_mismatch
  }
  return adminPayload
}

const submitExport = async () => {
  if (!canSubmit.value || submitting.value) return
  submitting.value = true
  try {
    const payload = buildCreatePayload()
    const created =
      props.scope === 'admin'
        ? await usageExportAPI.createAdminExportTask(payload as CreateAdminUsageExportRequest)
        : await usageExportAPI.createUserExportTask(payload)

    if (created.export_type === 'summary') {
      pendingAutoDownloadTaskId.value = created.id
    }
    tasksPage.value = 1
    appStore.showSuccess(t('usage.exportCenter.createdSuccess'))
    await loadTasks()
  } catch (error: any) {
    const msg = error?.message || t('usage.exportFailed')
    appStore.showError(msg)
  } finally {
    submitting.value = false
  }
}

const downloadTask = async (task: UsageExportTask) => {
  if (downloadingTaskId.value !== null) return
  downloadingTaskId.value = task.id
  try {
    const res =
      props.scope === 'admin'
        ? await usageExportAPI.createAdminExportDownloadURL(task.id)
        : await usageExportAPI.createUserExportDownloadURL(task.id)
    usageExportAPI.triggerNativeExportDownload(res.url, res.file_name || task.file_name || undefined)
    appStore.showSuccess(t('usage.exportSuccess'))
  } catch (error: any) {
    appStore.showError(error?.message || t('usage.exportFailed'))
  } finally {
    downloadingTaskId.value = null
  }
}

const cancelTask = async (task: UsageExportTask) => {
  if (cancelingTaskId.value !== null) return
  cancelingTaskId.value = task.id
  try {
    if (props.scope === 'admin') {
      await usageExportAPI.cancelAdminExportTask(task.id)
    } else {
      await usageExportAPI.cancelUserExportTask(task.id)
    }
    appStore.showInfo(t('usage.exportCancelled'))
    await loadTasks(true)
  } catch (error: any) {
    appStore.showError(error?.message || t('common.error'))
  } finally {
    cancelingTaskId.value = null
  }
}

const handlePageChange = (page: number) => {
  tasksPage.value = page
  void loadTasks()
}

const handleClose = () => {
  stopPolling()
  pendingAutoDownloadTaskId.value = null
  emit('close')
}

const statusLabel = (status: string): string => {
  const keyMap: Record<string, string> = {
    pending: 'usage.exportCenter.statusPending',
    running: 'usage.exportCenter.statusRunning',
    succeeded: 'usage.exportCenter.statusSucceeded',
    failed: 'usage.exportCenter.statusFailed',
    canceled: 'usage.exportCenter.statusCanceled',
    expired: 'usage.exportCenter.statusExpired'
  }
  return keyMap[status] ? t(keyMap[status]) : status
}

const statusClass = (status: string): string => {
  switch (status) {
    case 'succeeded':
      return 'bg-emerald-100 text-emerald-700 dark:bg-emerald-500/20 dark:text-emerald-300'
    case 'running':
      return 'bg-blue-100 text-blue-700 dark:bg-blue-500/20 dark:text-blue-300'
    case 'pending':
      return 'bg-amber-100 text-amber-700 dark:bg-amber-500/20 dark:text-amber-300'
    case 'failed':
      return 'bg-rose-100 text-rose-700 dark:bg-rose-500/20 dark:text-rose-300'
    default:
      return 'bg-gray-200 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
  }
}

const formatDateTime = (raw: string): string => {
  const d = new Date(raw)
  if (Number.isNaN(d.getTime())) return raw
  return d.toLocaleString()
}

const formatDateInTimezone = (date: Date, tz?: string): string => {
  if (Number.isNaN(date.getTime())) return ''
  try {
    const parts = new Intl.DateTimeFormat('en-CA', {
      timeZone: tz || Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC',
      year: 'numeric',
      month: '2-digit',
      day: '2-digit'
    }).formatToParts(date)
    const y = parts.find((p) => p.type === 'year')?.value
    const m = parts.find((p) => p.type === 'month')?.value
    const d = parts.find((p) => p.type === 'day')?.value
    if (y && m && d) return `${y}-${m}-${d}`
  } catch {
    // 非法时区回退到 UTC 日期
  }
  return date.toISOString().slice(0, 10)
}

const formatTaskRange = (task: UsageExportTask): string => {
  const tz = task.timezone || props.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
  const startRaw = task.filters?.start_time ? new Date(task.filters.start_time) : null
  const endRaw = task.filters?.end_time ? new Date(new Date(task.filters.end_time).getTime() - 1000) : null
  const start = startRaw ? formatDateInTimezone(startRaw, tz) : ''
  const end = endRaw ? formatDateInTimezone(endRaw, tz) : ''
  return start && end ? `${start} ~ ${end}` : '-'
}

const formatBytes = (bytes: number): string => {
  if (!bytes || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

watch(
  () => props.show,
  (visible) => {
    if (visible) {
      tasksPage.value = 1
      void loadTasks()
    } else {
      stopPolling()
      pendingAutoDownloadTaskId.value = null
    }
  },
  { immediate: true }
)

onUnmounted(() => {
  stopPolling()
})
</script>
