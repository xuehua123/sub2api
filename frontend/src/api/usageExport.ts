/**
 * Usage Async Export API client (User & Admin)
 * Supports summary reports (per-day sliced aggregation) and detail exports (keyset streaming + auto-split ZIP).
 */

import { apiClient, buildApiUrl } from './client'
import type { PaginatedResponse, UsageRequestType } from '@/types'

export type UsageExportScope = 'user' | 'admin'
export type UsageExportType = 'summary' | 'detail'
export type UsageExportLane = 'fast' | 'slow'
export type UsageExportFormat = 'csv' | 'zip'
export type UsageExportStatus = 'pending' | 'running' | 'succeeded' | 'failed' | 'canceled' | 'expired'

export type UsageExportSummaryDimension =
  | 'day'
  | 'user'
  | 'api_key'
  | 'group'
  | 'account'
  | 'entitlement'
  | 'model'
  | 'billing_mode'

export interface UsageExportFiltersPayload {
  start_time: string
  end_time: string
  user_id?: number
  api_key_id?: number
  account_id?: number
  group_id?: number
  entitlement_id?: number
  model?: string
  model_filter_source?: string
  request_id?: string
  request_type?: number
  stream?: boolean
  native_compaction_v2?: boolean
  billing_type?: number
  billing_mode?: string
  upstream_model_mismatch?: boolean
}

export interface UsageExportTask {
  id: number
  scope: UsageExportScope
  export_type: UsageExportType
  lane: UsageExportLane
  format: UsageExportFormat
  status: UsageExportStatus
  created_by: number
  filters: UsageExportFiltersPayload
  summary_group_by: UsageExportSummaryDimension[]
  timezone: string
  snapshot_end_at: string
  estimated_rows: number
  exported_rows: number
  progress_pct: number
  storage_driver: string
  file_name?: string | null
  file_size_bytes: number
  part_count: number
  read_source: string
  error_message?: string | null
  canceled_by?: number | null
  canceled_at?: string | null
  started_at?: string | null
  finished_at?: string | null
  expires_at?: string | null
  created_at: string
  updated_at: string
}

export interface CreateUserUsageExportRequest {
  export_type: UsageExportType
  start_date: string
  end_date: string
  timezone?: string
  api_key_id?: number | null
  group_id?: number | null
  model?: string | null
  request_type?: UsageRequestType | null
  stream?: boolean | null
  native_compaction_v2?: boolean | null
  billing_type?: number | null
  billing_mode?: string | null
  summary_group_by?: UsageExportSummaryDimension[]
}

export interface CreateAdminUsageExportRequest extends CreateUserUsageExportRequest {
  user_id?: number | null
  account_id?: number | null
  entitlement_id?: number | null
  model_source?: 'requested' | 'upstream'
  request_id?: string | null
  upstream_model_mismatch?: boolean | null
}

export interface UsageExportDownloadURLResponse {
  url: string
  file_name: string
}

export async function createUserExportTask(payload: CreateUserUsageExportRequest): Promise<UsageExportTask> {
  const { data } = await apiClient.post<UsageExportTask>('/usage/export-tasks', payload)
  return data
}

export async function listUserExportTasks(page = 1, pageSize = 10): Promise<PaginatedResponse<UsageExportTask>> {
  const { data } = await apiClient.get<PaginatedResponse<UsageExportTask>>('/usage/export-tasks', {
    params: { page, page_size: pageSize }
  })
  return data
}

export async function cancelUserExportTask(taskId: number): Promise<{ id: number; status: string }> {
  const { data } = await apiClient.post<{ id: number; status: string }>(`/usage/export-tasks/${taskId}/cancel`)
  return data
}

export async function createUserExportDownloadURL(taskId: number): Promise<UsageExportDownloadURLResponse> {
  const { data } = await apiClient.post<UsageExportDownloadURLResponse>(`/usage/export-tasks/${taskId}/download-url`)
  return data
}

export async function createAdminExportTask(payload: CreateAdminUsageExportRequest): Promise<UsageExportTask> {
  const { data } = await apiClient.post<UsageExportTask>('/admin/usage/export-tasks', payload)
  return data
}

export async function listAdminExportTasks(page = 1, pageSize = 10): Promise<PaginatedResponse<UsageExportTask>> {
  const { data } = await apiClient.get<PaginatedResponse<UsageExportTask>>('/admin/usage/export-tasks', {
    params: { page, page_size: pageSize }
  })
  return data
}

export async function cancelAdminExportTask(taskId: number): Promise<{ id: number; status: string }> {
  const { data } = await apiClient.post<{ id: number; status: string }>(`/admin/usage/export-tasks/${taskId}/cancel`)
  return data
}

export async function createAdminExportDownloadURL(taskId: number): Promise<UsageExportDownloadURLResponse> {
  const { data } = await apiClient.post<UsageExportDownloadURLResponse>(
    `/admin/usage/export-tasks/${taskId}/download-url`
  )
  return data
}

/**
 * 触发浏览器原生流式下载（零前端内存占用，支持大体积分卷 ZIP 与 R2 预签名直链）。
 */
export function triggerNativeExportDownload(url: string, fileName?: string): void {
  const resolvedUrl = url.startsWith('/') ? buildApiUrl(url) : url
  const link = document.createElement('a')
  link.href = resolvedUrl
  if (fileName) {
    link.download = fileName
  }
  link.rel = 'noopener noreferrer'
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
}

export const usageExportAPI = {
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

export default usageExportAPI
