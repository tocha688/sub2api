/**
 * User-facing Platform Status API.
 * 被动探测：平台状态来自用户真实请求的结果统计，不依赖主动探测任务。
 */

import { apiClient } from './client'

export type PlatformStatusValue = 'operational' | 'degraded' | 'down' | 'unknown'

export interface PlatformRequestSample {
  ok: boolean
  latency_ms?: number
  input_tokens?: number
  output_tokens?: number
  cache_read_tokens?: number
  tokens_per_sec?: number
  status_code?: number
  error?: string
  at: string
}

export interface PlatformStatusSnapshot {
  platform: string
  status: PlatformStatusValue
  total: number
  success: number
  failure: number
  success_rate: number
  avg_latency_ms: number
  /** 最近样本的平均输出速度（tok/s）。 */
  tokens_per_sec?: number
  /** 最近样本的缓存命中率（0-1）。 */
  cache_hit_rate?: number
  /** 最近最多 100 个请求样本（旧 → 新）。 */
  samples?: PlatformRequestSample[]
  last_status_code?: number
  last_error?: string
  last_success_at?: string
  last_failure_at?: string
  last_request_at?: string
  updated_at?: string
}

/** 获取各平台被动探测状态。 */
export async function list(): Promise<PlatformStatusSnapshot[]> {
  const { data } = await apiClient.get<{ items: PlatformStatusSnapshot[] }>('/platform-status')
  return data.items ?? []
}
