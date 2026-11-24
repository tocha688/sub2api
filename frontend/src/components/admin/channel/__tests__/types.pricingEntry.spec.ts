import { describe, expect, it } from 'vitest'
import {
  apiPricingEntryToForm,
  createDefaultTimePricingForm,
  formPricingEntryToAPI,
  type IntervalFormEntry,
  type PricingFormEntry,
} from '../types'

function emptyForm(): PricingFormEntry {
  return {
    models: [],
    billing_mode: 'token',
    input_price: null,
    output_price: null,
    cache_write_price: null,
    cache_write_1h_price: null,
    cache_write_12h_price: null,
    cache_read_price: null,
    fast_multiplier: null,
    flex_multiplier: null,
    ultrafast_multiplier: null,
    reasoning_effort_multipliers: null,
    image_input_price: null,
    image_output_price: null,
    per_request_price: null,
    intervals: [],
    time_pricing: createDefaultTimePricingForm(),
  }
}

function tier(perRequest: number): IntervalFormEntry {
  return {
    min_tokens: 0, max_tokens: null, tier_label: '',
    input_price: null, output_price: null, cache_write_price: null,
    cache_write_1h_price: null, cache_write_12h_price: null, cache_read_price: null,
    input_multiplier: null, output_multiplier: null, cache_write_multiplier: null, cache_read_multiplier: null,
    per_request_price: perRequest, sort_order: 0,
  }
}

// 平台页曾经自己写了一份精简换算：图片价没做「每百万 → 每 token」换算（差一百万倍），
// 缓存写入 1h/12h、思考等级倍率、按次阶梯保存时直接丢掉。这些用例锁住完整字段集。
describe('pricing entry form <-> API conversion', () => {
  it('scales every per-token price by one million, image prices included', () => {
    const api = formPricingEntryToAPI({
      ...emptyForm(),
      models: ['meta/llama-3.3', '   '],
      input_price: 2,
      output_price: 4,
      cache_write_price: 0.5,
      cache_write_1h_price: 0.6,
      cache_write_12h_price: 0.7,
      cache_read_price: 0.1,
      image_input_price: 0.2,
      image_output_price: 0.3,
      reasoning_effort_multipliers: { high: 2 },
    }, 'nvidia')

    expect(api.platform).toBe('nvidia')
    expect(api.models).toEqual(['meta/llama-3.3'])
    expect(api.input_price).toBeCloseTo(2e-6, 12)
    expect(api.output_price).toBeCloseTo(4e-6, 12)
    expect(api.cache_write_1h_price).toBeCloseTo(6e-7, 12)
    expect(api.cache_write_12h_price).toBeCloseTo(7e-7, 12)
    expect(api.cache_read_price).toBeCloseTo(1e-7, 12)
    expect(api.image_input_price).toBeCloseTo(2e-7, 12)
    expect(api.image_output_price).toBeCloseTo(3e-7, 12)
    expect(api.reasoning_effort_multipliers).toEqual({ high: 2 })
    expect(api.time_pricing).toBeNull()
  })

  it('keeps per-request prices unscaled and carries tiers', () => {
    const api = formPricingEntryToAPI({
      ...emptyForm(),
      models: ['m'],
      billing_mode: 'per_request',
      per_request_price: 0.04,
      intervals: [tier(0.04)],
    })
    expect(api.per_request_price).toBe(0.04)
    expect(api.intervals).toHaveLength(1)
    expect(api.intervals[0].per_request_price).toBe(0.04)
  })

  it('round-trips everything the editor can edit', () => {
    const form: PricingFormEntry = {
      ...emptyForm(),
      models: ['*'],
      input_price: 0.2,
      output_price: 0.4,
      cache_write_price: 0.01,
      cache_write_1h_price: 0.02,
      cache_write_12h_price: 0.03,
      cache_read_price: 0.004,
      image_input_price: 0.5,
      image_output_price: 0.6,
      reasoning_effort_multipliers: { low: 0.5, high: 1.5 },
    }
    const back = apiPricingEntryToForm(formPricingEntryToAPI(form))
    expect(back.models).toEqual(['*'])
    expect(back.input_price).toBeCloseTo(0.2, 10)
    expect(back.output_price).toBeCloseTo(0.4, 10)
    expect(back.cache_write_price).toBeCloseTo(0.01, 10)
    expect(back.cache_write_1h_price).toBeCloseTo(0.02, 10)
    expect(back.cache_write_12h_price).toBeCloseTo(0.03, 10)
    expect(back.cache_read_price).toBeCloseTo(0.004, 10)
    expect(back.image_input_price).toBeCloseTo(0.5, 10)
    expect(back.image_output_price).toBeCloseTo(0.6, 10)
    expect(back.reasoning_effort_multipliers).toEqual({ low: 0.5, high: 1.5 })
  })

  it('reads back saved prices in per-million units without inventing blanks', () => {
    const form = apiPricingEntryToForm({
      platform: 'nvidia',
      models: ['meta/llama-3.3'],
      billing_mode: 'token',
      input_price: 1e-6,
      output_price: null,
      cache_write_price: null,
      cache_read_price: null,
      image_input_price: null,
      image_output_price: null,
      per_request_price: null,
      intervals: [],
      time_pricing: null,
    })
    expect(form.input_price).toBe(1)
    expect(form.output_price).toBeNull()
    expect(form.image_input_price).toBeNull()
    expect(form.billing_mode).toBe('token')
    expect(form.intervals).toEqual([])
  })
})
