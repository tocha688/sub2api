/**
 * User-facing Platform Status API.
 * 被动探测：平台状态来自用户真实请求的结果统计，不依赖主动探测任务。
 */

import { apiClient } from './client'

export type PlatformStatusValue = 'operational' | 'degraded' | 'down' | 'unknown'

export interface PlatformStatusSnapshot {
  platform: string
  status: PlatformStatusValue
  total: number
  success: number
  failure: number
  success_rate: number
  avg_latency_ms: number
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
