/**
 * Admin Platforms API endpoints
 *
 * 运行时自定义平台：增删改查 + 平台清单下发。
 * 平台配置存后端 settings 表，保存后立即对账号创建、网关调度与 /v1/models 生效。
 */

import { apiClient } from '../client'
import type { PlatformCatalog } from '@/constants/platformCatalog'
import type { ChannelModelPricing } from './channels'

/** 自定义平台配置。内置平台同形返回，但 `builtin` 为 true 且不可编辑。 */
export interface CustomPlatform {
  id: string
  display_name: string
  base_url: string
  gateway: string
  models?: string[]
  model_mapping?: Record<string, string>
  default_test_model?: string
  enabled: boolean
  /** 账户设置：平台下全部账号统一生效，账号不再单独配置。 */
  default_concurrency?: number
  default_priority?: number
  default_rate_multiplier?: number
  default_load_factor?: number
  default_base_rpm?: number
  default_probe_enabled?: boolean
  /** 池模式同账号重试次数默认值，写入新建账号的 credentials.pool_mode_retry_count。 */
  default_pool_mode_retry_count?: number
  /** 同一账号（Key）两次请求之间的最小间隔（秒），0 = 不限制。 */
  default_min_request_interval_seconds?: number
  /** 额度用尽（402）处理：0 = 不处理，-1 = 直接停止（永久错误），>0 = 冷却该秒数后自动恢复。 */
  default_quota_reset_seconds?: number
  /** 平台默认出口代理：none（默认，不使用）/ specified（指定 default_proxy_id）/ pool（IP 池自动选择）/ rotate（IP 池轮换，每次请求轮换出口）。 */
  default_proxy_mode?: 'none' | 'specified' | 'pool' | 'rotate'
  /** default_proxy_mode=specified 时绑定的代理 ID。 */
  default_proxy_id?: number | null
  /** 平台备注：账号创建时继承为账号备注。 */
  notes?: string
  /** 平台级模型定价：分组/渠道未定价时生效。 */
  model_pricing?: ChannelModelPricing[]
  /** 内置平台为 true，编辑/删除会被后端拒绝。 */
  builtin?: boolean
  /** 该平台下的账号数量（仅自定义平台有值）。 */
  account_count?: number
}

export type CreatePlatformRequest = Omit<CustomPlatform, 'builtin' | 'account_count'>

/** 定价预览的一层。 */
export interface PricingPreviewLayer {
  source: 'platform' | 'group' | 'channel' | 'litellm'
  configured: boolean
  input?: number
  output?: number
  cache_read?: number
  billing_mode?: string
}

export interface PricingPreview {
  platform: string
  model: string
  layers: PricingPreviewLayer[]
  effective: string
}

/** 查询某模型在各层的定价配置与最终生效来源。 */
export async function pricingPreview(
  platformId: string,
  model: string,
  groupId?: number
): Promise<PricingPreview> {
  const params: Record<string, string | number> = { model }
  if (groupId != null) params.group_id = groupId
  const { data } = await apiClient.get<PricingPreview>(
    `/admin/platforms/${encodeURIComponent(platformId)}/pricing-preview`,
    { params }
  )
  return data
}
export type UpdatePlatformRequest = CreatePlatformRequest

/** 列出全部平台（内置 + 自定义）。 */
export async function list(): Promise<CustomPlatform[]> {
  const { data } = await apiClient.get<CustomPlatform[]>('/admin/platforms')
  return data
}

/** 新建自定义平台。 */
export async function create(payload: CreatePlatformRequest): Promise<CustomPlatform> {
  const { data } = await apiClient.post<CustomPlatform>('/admin/platforms', payload)
  return data
}

/** 编辑自定义平台。 */
export async function update(id: string, payload: UpdatePlatformRequest): Promise<CustomPlatform> {
  const { data } = await apiClient.put<CustomPlatform>(`/admin/platforms/${encodeURIComponent(id)}`, payload)
  return data
}

/** 删除自定义平台。存在账号引用时后端返回 409。 */
export async function remove(id: string): Promise<{ id: string }> {
  const { data } = await apiClient.delete<{ id: string }>(`/admin/platforms/${encodeURIComponent(id)}`)
  return data
}

/**
 * 拉取完整平台清单，供前端注入 setPlatformCatalog。
 * 失败时调用方应回退到内置清单，不阻塞启动。
 */
export async function getCatalog(): Promise<PlatformCatalog> {
  const { data } = await apiClient.get<PlatformCatalog>('/admin/platforms/catalog')
  return data
}

/** 单个模型的连通性测试结果。 */
export interface ModelTestResult {
  model: string
  ok: boolean
  status_code?: number
  latency_ms: number
  error?: string
  /** 没等到上游响应（单模型超时或整批到点）。不等于不可用：免费上游排队时很常见。 */
  timed_out?: boolean
}

export interface ModelTestSummary {
  total: number
  passed: number
  /** 所有未通过的个数，含超时；界面用 results 里的 timed_out 把两者分开。 */
  failed: number
  timed_out?: number
  results: ModelTestResult[]
}

/** 后台「测试上游全部模型」任务的状态。 */
export interface ModelTestJob {
  ID: string
  Status: 'running' | 'done' | 'failed'
  Total: number
  Done: number
  Passed: number
  TimedOut: number
  Failed: number
  Results: ModelTestResult[]
  Error?: string
  StartedAt: string
  EndedAt?: string | null
}

/**
 * 提交一次「上游全部模型」的连通性测试（后台任务）。
 * refresh=true 时先实时向上游拉取模型清单，测的是上游真正提供的模型。
 */
export async function startTestAllModels(
  platformId: string,
  payload: { api_key?: string; base_url?: string; refresh?: boolean } = {}
): Promise<{ job_id: string; total: number; models: string[] }> {
  const { data } = await apiClient.post<{ job_id: string; total: number; models: string[] }>(
    `/admin/platforms/${encodeURIComponent(platformId)}/test-all-models`,
    payload,
    { timeout: 120000 }
  )
  return data
}

/** 轮询后台测试进度。 */
export async function getTestJob(jobId: string): Promise<ModelTestJob> {
  const { data } = await apiClient.get<ModelTestJob>(
    `/admin/platforms/test-jobs/${encodeURIComponent(jobId)}`
  )
  return data
}

/** 逐个测试平台下的模型是否可用。不传 models 时使用平台配置的清单。 */
export async function testModels(
  platformId: string,
  payload: { models?: string[]; api_key?: string } = {}
): Promise<ModelTestSummary> {
  const { data } = await apiClient.post<ModelTestSummary>(
    `/admin/platforms/${encodeURIComponent(platformId)}/test-models`,
    payload,
    { timeout: 180000 }
  )
  return data
}

/** 从平台上游拉取模型清单（不落库，由前端确认后保存）。 */
export async function fetchModels(
  platformId: string,
  payload: { api_key?: string; base_url?: string } = {}
): Promise<{ models: string[]; count: number }> {
  const { data } = await apiClient.post<{ models: string[]; count: number }>(
    `/admin/platforms/${encodeURIComponent(platformId)}/fetch-models`,
    payload,
    { timeout: 120000 }
  )
  return data
}

export default {
  list,
  create,
  update,
  remove,
  getCatalog,
  pricingPreview,
  testModels,
  startTestAllModels,
  getTestJob,
  fetchModels
}
