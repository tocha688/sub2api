import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import PlatformAddKeysModal from '../PlatformAddKeysModal.vue'

const batchCreate = vi.fn()
vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) =>
      params?.count != null
        ? `${key}:${params.count}`
        : params?.name != null
          ? `${key}:${params.name}`
          : params?.id != null
            ? `${key}:${params.id}`
            : key
  }),
}))
vi.mock('@/api/admin', () => ({
  adminAPI: { accounts: { batchCreate: (...args: unknown[]) => batchCreate(...args) } },
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() }) }))
enableAutoUnmount(afterEach)

function mountModal(props: Record<string, unknown> = {}) {
  return mount(PlatformAddKeysModal, {
    props: { show: true, platformId: 'nvidia', platformName: '英伟达', ...props },
    global: { stubs: { Teleport: true } },
  })
}

describe('platform add-keys modal', () => {
  beforeEach(() => {
    batchCreate.mockReset()
    batchCreate.mockResolvedValue({ success: 1, failed: 0, results: [] })
  })

  it('has no group selection UI at all', () => {
    const wrapper = mountModal()
    expect(wrapper.find('[data-testid="platform-add-keys-groups"]').exists()).toBe(false)
    expect(wrapper.html()).not.toContain('groupLabel')
  })

  it('explains that group membership is automatic', () => {
    const wrapper = mountModal()
    expect(wrapper.text()).toContain('autoGroupHint')
  })

  it('has no per-account concurrency or priority inputs (platform defaults apply)', () => {
    const wrapper = mountModal({ platform: { id: 'nvidia', default_concurrency: 10, default_priority: 3 } })
    expect(wrapper.find('[data-testid="platform-add-keys-concurrency"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="platform-add-keys-priority"]').exists()).toBe(false)
  })

  it('keeps the add button disabled until a key is pasted', () => {
    const wrapper = mountModal()
    expect(wrapper.get('.btn-primary').attributes('disabled')).toBeDefined()
  })

  it('submits without group_ids and numbers after existing accounts', async () => {
    const wrapper = mountModal({ startIndex: 105 })
    await wrapper.get('[data-testid="platform-add-keys-input"]').setValue('nvapi-abc\nnvapi-def')
    await wrapper.get('.btn-primary').trigger('click')
    await flushPromises()

    expect(batchCreate).toHaveBeenCalledTimes(1)
    const [accounts] = batchCreate.mock.calls[0] as unknown as [Record<string, unknown>[]]
    expect(accounts).toHaveLength(2)
    for (const account of accounts) {
      expect(account).not.toHaveProperty('group_ids')
      expect(account).toMatchObject({ platform: 'nvidia', type: 'apikey' })
    }
    expect(accounts.map((a) => a.name)).toEqual(['英伟达-105', '英伟达-106'])
  })

  it('always sends concurrency 0 and priority 0 so the backend applies the platform defaults', async () => {
    const wrapper = mountModal({ platform: { id: 'nvidia', default_concurrency: 8 } })
    await wrapper.get('[data-testid="platform-add-keys-input"]').setValue('nvapi-abc')
    await wrapper.get('.btn-primary').trigger('click')
    await flushPromises()

    const [accounts] = batchCreate.mock.calls[0] as unknown as [{ concurrency: number; priority: number }[]]
    expect(accounts[0]).toMatchObject({ concurrency: 0, priority: 0 })
  })

  it('parses key|proxy per line and disables connection reuse for every imported key', async () => {
    const wrapper = mountModal({ startIndex: 1 })
    await wrapper
      .get('[data-testid="platform-add-keys-input"]')
      .setValue('nvapi-abc|http://user:pass@gate.example:10000\nnvapi-def\n# comment\nnvapi-ghi|socks5://gate2.example:1080')
    await wrapper.get('.btn-primary').trigger('click')
    await flushPromises()

    const [accounts] = batchCreate.mock.calls[0] as unknown as [Record<string, unknown>[]]
    expect(accounts).toHaveLength(3)
    expect(accounts[0]).toMatchObject({ credentials: { api_key: 'nvapi-abc' }, proxy: 'http://user:pass@gate.example:10000' })
    expect(accounts[1]).not.toHaveProperty('proxy')
    expect(accounts[1]).toMatchObject({ credentials: { api_key: 'nvapi-def' } })
    expect(accounts[2]).toMatchObject({ credentials: { api_key: 'nvapi-ghi' }, proxy: 'socks5://gate2.example:1080' })
    for (const account of accounts) {
      expect(account.extra).toEqual({ connection_reuse: false })
    }
  })

  it('deduplicates keys even when the same key carries different proxies', async () => {
    const wrapper = mountModal()
    await wrapper
      .get('[data-testid="platform-add-keys-input"]')
      .setValue('nvapi-abc|http://a.example:1000\nnvapi-abc|http://b.example:1000')
    await wrapper.get('.btn-primary').trigger('click')
    await flushPromises()

    const [accounts] = batchCreate.mock.calls[0] as unknown as [Record<string, unknown>[]]
    expect(accounts).toHaveLength(1)
    expect(accounts[0].proxy).toBe('http://a.example:1000')
  })

  it('shows the platform default proxy hint', () => {
    const fallback = mountModal()
    expect(fallback.get('[data-testid="platform-add-keys-proxy-hint"]').text()).toContain('defaultProxyRotate')

    const none = mountModal({ platform: { id: 'nvidia', default_proxy_mode: 'none' } })
    expect(none.get('[data-testid="platform-add-keys-proxy-hint"]').text()).toContain('defaultProxyNone')

    const specified = mountModal({ platform: { id: 'nvidia', default_proxy_mode: 'specified', default_proxy_id: 12 } })
    expect(specified.get('[data-testid="platform-add-keys-proxy-hint"]').text()).toContain('defaultProxySpecified:12')

    const pool = mountModal({ platform: { id: 'nvidia', default_proxy_mode: 'pool' } })
    expect(pool.get('[data-testid="platform-add-keys-proxy-hint"]').text()).toContain('defaultProxyPool')

    const rotate = mountModal({ platform: { id: 'nvidia', default_proxy_mode: 'rotate' } })
    expect(rotate.get('[data-testid="platform-add-keys-proxy-hint"]').text()).toContain('defaultProxyRotate')
  })

  it('stays open after success and points to key creation with the platform default group', async () => {
    const wrapper = mountModal({ defaultGroupId: 7 })
    await wrapper.get('[data-testid="platform-add-keys-input"]').setValue('nvapi-abc')
    await wrapper.get('.btn-primary').trigger('click')
    await flushPromises()

    expect(wrapper.emitted('close')).toBeUndefined()
    expect(wrapper.get('[data-testid="platform-add-keys-result"]').text()).toContain('nextStepHint')
    await wrapper.get('[data-testid="platform-add-keys-go-create"]').trigger('click')
    expect(wrapper.emitted('create-key')).toEqual([[7]])
  })

  it('create-key falls back to null when the default group is unknown', async () => {
    const wrapper = mountModal()
    await wrapper.get('[data-testid="platform-add-keys-input"]').setValue('nvapi-abc')
    await wrapper.get('.btn-primary').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="platform-add-keys-go-create"]').trigger('click')
    expect(wrapper.emitted('create-key')).toEqual([[null]])
  })

  it('keeps the submit button when some keys failed', async () => {
    batchCreate.mockResolvedValue({ success: 0, failed: 1, results: [{ name: '英伟达-1', success: false, error: 'bad key' }] })
    const wrapper = mountModal()
    await wrapper.get('[data-testid="platform-add-keys-input"]').setValue('nvapi-abc')
    await wrapper.get('.btn-primary').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="platform-add-keys-go-create"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('bad key')
  })

  it('reports keys that already exist as skipped instead of failed', async () => {
    batchCreate.mockResolvedValue({
      success: 1,
      skipped: 1,
      failed: 0,
      results: [
        { name: '英伟达-1', success: true, id: 10 },
        {
          name: '英伟达-2',
          success: false,
          skipped: true,
          error: 'API key already exists in account "OpenRouter-1" (#643) on platform "openrouter"',
          duplicate_of: { id: '643', name: 'OpenRouter-1' }
        }
      ]
    })
    const wrapper = mountModal()
    await wrapper.get('[data-testid="platform-add-keys-input"]').setValue('nvapi-abc\nnvapi-def')
    await wrapper.get('.btn-primary').trigger('click')
    await flushPromises()

    // 被跳过的 Key 单独提示，不算失败（仍显示下一步入口）。
    expect(wrapper.get('[data-testid="platform-add-keys-skipped"]').text()).toContain('API key already exists')
    expect(wrapper.find('[data-testid="platform-add-keys-go-create"]').exists()).toBe(true)
  })
})
