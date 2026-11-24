import type { ModelTestResult } from '@/api/admin/platforms'

/** 模型连通性测试的结果分类。界面上必须分得清，因为每一类对应不同的处理。 */
export type ModelTestState = 'ok' | 'fail' | 'timeout' | 'error'

/**
 * 把一条测试结果归类：
 *   ok      可用
 *   fail    不可用——上游明确说没有这个模型 / 它不是对话模型（404、422）。只有这一类可以移除。
 *   timeout 超时——上游排队慢，模型未必不可用。
 *   error   上游异常——限流、鉴权、上游内部错误、参数不被接受。是上游此刻的问题，不是这个模型的问题。
 *
 * 默认从严：拿不准的一律不算「不可用」，宁可多留一个模型，也不能误删一个能用的。
 */
export function modelTestState(item: ModelTestResult): ModelTestState {
  if (item.ok) return 'ok'
  if (item.timed_out) return 'timeout'
  const status = item.status_code ?? 0
  return status === 404 || status === 422 ? 'fail' : 'error'
}

/** 结果弹窗的排序：不可用 → 上游异常 → 超时 → 可用（要处理的问题排最前面）。 */
export const MODEL_TEST_STATE_RANK: Record<ModelTestState, number> = {
  fail: 0,
  error: 1,
  timeout: 2,
  ok: 3
}

export function sortModelTestResults(results: ModelTestResult[]): ModelTestResult[] {
  return [...results].sort(
    (a, b) => MODEL_TEST_STATE_RANK[modelTestState(a)] - MODEL_TEST_STATE_RANK[modelTestState(b)]
  )
}

/** 可以从清单里移除的模型：仅「不可用」那一类。 */
export function removableTestModels(results: ModelTestResult[]): string[] {
  return results.filter((r) => modelTestState(r) === 'fail').map((r) => r.model)
}
