import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import PlatformAddKeysModal from '../PlatformAddKeysModal.vue'

const batchCreate = vi.fn()
vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) =>
      params?.count != null ? `${key}:${params.count}` : params?.name != null ? `${key}:${params.name}` : key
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

  it('takes concurrency and priority from the platform account defaults', () => {
    const wrapper = mountModal({ platform: { id: 'nvidia', default_concurrency: 10, default_priority: 3 } })
    expect((wrapper.get('[data-testid="platform-add-keys-concurrency"]').element as HTMLInputElement).value).toBe('10')
    expect((wrapper.get('[data-testid="platform-add-keys-priority"]').element as HTMLInputElement).value).toBe('3')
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

  it('sends concurrency 0 when the field is cleared so the backend applies the platform default', async () => {
    const wrapper = mountModal({ platform: { id: 'nvidia', default_concurrency: 8 } })
    await wrapper.get('[data-testid="platform-add-keys-concurrency"]').setValue('')
    await wrapper.get('[data-testid="platform-add-keys-priority"]').setValue('')
    await wrapper.get('[data-testid="platform-add-keys-input"]').setValue('nvapi-abc')
    await wrapper.get('.btn-primary').trigger('click')
    await flushPromises()

    const [accounts] = batchCreate.mock.calls[0] as unknown as [{ concurrency: number; priority: number }[]]
    expect(accounts[0]).toMatchObject({ concurrency: 0, priority: 0 })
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
})
