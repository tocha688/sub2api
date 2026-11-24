import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import PlatformAddKeysModal from '../PlatformAddKeysModal.vue'

const batchCreate = vi.fn()
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => (params?.count != null ? `${key}:${params.count}` : key) }),
}))
vi.mock('@/api/admin', () => ({
  adminAPI: { accounts: { batchCreate: (...args: unknown[]) => batchCreate(...args) } },
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() }) }))
enableAutoUnmount(afterEach)

const groups = [
  { id: 6, name: 'nvtest-default', rate_multiplier: 1 },
  { id: 5, name: '归集池', rate_multiplier: 1 },
  { id: 7, name: 'nvidia-default', rate_multiplier: 1 },
]

function mountModal(props: Record<string, unknown> = {}) {
  return mount(PlatformAddKeysModal, {
    props: { show: true, platformId: 'nvidia', platformName: '英伟达', groups, ...props },
    global: { stubs: { Teleport: true } },
  })
}

const checkbox = (id: number) => `[data-testid="platform-add-keys-group-${id}"]`

describe('platform add-keys modal', () => {
  beforeEach(() => {
    batchCreate.mockReset()
    batchCreate.mockResolvedValue({ success: 1, failed: 0, results: [] })
  })

  it('checks only the platform\'s own default group', () => {
    const wrapper = mountModal()
    expect((wrapper.get(checkbox(7)).element as HTMLInputElement).checked).toBe(true)
    expect((wrapper.get(checkbox(6)).element as HTMLInputElement).checked).toBe(false)
    expect((wrapper.get(checkbox(5)).element as HTMLInputElement).checked).toBe(false)
  })

  it('does not carry the previous platform\'s group when reopened for another platform', async () => {
    const wrapper = mountModal({ platformId: 'nvtest' })
    expect((wrapper.get(checkbox(6)).element as HTMLInputElement).checked).toBe(true)

    await wrapper.setProps({ show: false })
    await wrapper.setProps({ platformId: 'nvidia' })
    await wrapper.setProps({ show: true })

    expect((wrapper.get(checkbox(7)).element as HTMLInputElement).checked).toBe(true)
    expect((wrapper.get(checkbox(6)).element as HTMLInputElement).checked).toBe(false)
  })

  it('selects the default group once the group list arrives', async () => {
    const wrapper = mountModal({ groups: [] })
    expect(wrapper.find(checkbox(7)).exists()).toBe(false)

    await wrapper.setProps({ groups })
    expect((wrapper.get(checkbox(7)).element as HTMLInputElement).checked).toBe(true)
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

  it('submits every checked group with the shown concurrency and priority', async () => {
    const wrapper = mountModal()
    await wrapper.get('[data-testid="platform-add-keys-input"]').setValue('nvapi-abc\nnvapi-def')
    await wrapper.get(checkbox(5)).setValue(true)
    await nextTick()

    await wrapper.get('.btn-primary').trigger('click')
    await flushPromises()

    expect(batchCreate).toHaveBeenCalledTimes(1)
    const [accounts] = batchCreate.mock.calls[0] as unknown as [{ group_ids: number[]; concurrency: number; priority: number }[]]
    expect(accounts).toHaveLength(2)
    expect(accounts[0]).toMatchObject({ group_ids: [7, 5], concurrency: 5, priority: 1, platform: 'nvidia', type: 'apikey' })
    expect(accounts[1].name).toBe('英伟达-2')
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

  it('unchecking every group disables the add button', async () => {
    const wrapper = mountModal()
    await wrapper.get('[data-testid="platform-add-keys-input"]').setValue('nvapi-abc')
    await wrapper.get(checkbox(7)).setValue(false)
    await nextTick()
    expect(wrapper.get('.btn-primary').attributes('disabled')).toBeDefined()
  })

  it('stays open after success and points to key creation with the platform default group', async () => {
    const wrapper = mountModal()
    await wrapper.get('[data-testid="platform-add-keys-input"]').setValue('nvapi-abc')
    await wrapper.get(checkbox(5)).setValue(true)
    await wrapper.get('.btn-primary').trigger('click')
    await flushPromises()

    expect(wrapper.emitted('close')).toBeUndefined()
    expect(wrapper.get('[data-testid="platform-add-keys-result"]').text()).toContain('nextStepHint')
    await wrapper.get('[data-testid="platform-add-keys-go-create"]').trigger('click')
    // 即使同时勾了归集池，建 Key 也从本平台默认分组开始。
    expect(wrapper.emitted('create-key')).toEqual([[7]])
  })

  it('numbers new accounts after the ones that already exist', async () => {
    const wrapper = mountModal({ startIndex: 105 })
    await wrapper.get('[data-testid="platform-add-keys-input"]').setValue('nvapi-abc\nnvapi-def')
    await wrapper.get('.btn-primary').trigger('click')
    await flushPromises()

    const [accounts] = batchCreate.mock.calls[0] as unknown as [{ name: string }[]]
    expect(accounts.map((a) => a.name)).toEqual(['英伟达-105', '英伟达-106'])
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
