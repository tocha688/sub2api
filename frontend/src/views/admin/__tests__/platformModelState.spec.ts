import { describe, expect, it } from 'vitest'
import { modelTestState, removableTestModels, sortModelTestResults } from '../platformModelState'
import type { ModelTestResult } from '@/api/admin/platforms'

const result = (model: string, patch: Partial<ModelTestResult>): ModelTestResult => ({
  model, ok: false, latency_ms: 10, ...patch,
})

// 「移除不可用模型」会改用户的清单：分类错一次就是误删一个能用的模型，所以边界要钉死。
describe('platform model test state', () => {
  it.each([
    ['ok', result('a', { ok: true, status_code: 200 })],
    ['fail', result('a', { status_code: 404 })],
    ['fail', result('a', { status_code: 422 })],
    ['timeout', result('a', { timed_out: true })],
    ['timeout', result('a', { timed_out: true, status_code: 500 })],
    ['error', result('a', { status_code: 429 })],
    ['error', result('a', { status_code: 500 })],
    ['error', result('a', { status_code: 503 })],
    ['error', result('a', { status_code: 401 })],
    ['error', result('a', { status_code: 403 })],
    ['error', result('a', { status_code: 400 })],
    ['error', result('a', { error: 'dial tcp: connection refused' })],
  ] as const)('classifies %s', (expected, item) => {
    expect(modelTestState(item)).toBe(expected)
  })

  it('only ever removes models the upstream explicitly rejected', () => {
    const removable = removableTestModels([
      result('gone', { status_code: 404 }),
      result('not-chat', { status_code: 422 }),
      result('ok', { ok: true }),
      result('slow', { timed_out: true }),
      result('limited', { status_code: 429 }),
      result('broken-now', { status_code: 500 }),
      result('bad-params', { status_code: 400 }),
    ])
    expect(removable).toEqual(['gone', 'not-chat'])
  })

  it('puts the actionable problems first and keeps the original order within a group', () => {
    const sorted = sortModelTestResults([
      result('ok-1', { ok: true }),
      result('slow-2', { timed_out: true }),
      result('gone-1', { status_code: 404 }),
      result('limited-1', { status_code: 429 }),
      result('slow-1', { timed_out: true }),
      result('gone-2', { status_code: 422 }),
    ])
    expect(sorted.map((r) => r.model)).toEqual(['gone-1', 'gone-2', 'limited-1', 'slow-2', 'slow-1', 'ok-1'])
  })
})
