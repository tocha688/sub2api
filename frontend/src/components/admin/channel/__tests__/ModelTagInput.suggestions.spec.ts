import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import ModelTagInput from '../ModelTagInput.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
enableAutoUnmount(afterEach)

const suggestions = ['*', 'meta/llama-3.3', 'meta/llama-3.1-8b-instruct', 'qwen/qwen3-235b']

function mountInput(props: Record<string, unknown> = {}) {
  return mount(ModelTagInput, {
    props: { models: [] as string[], suggestions, ...props },
    attachTo: document.body,
  })
}

const listSelector = '[data-testid="model-tag-suggestions"]'

describe('model tag input with suggestions', () => {
  it('lists the candidates when focused and adds one on click', async () => {
    const wrapper = mountInput()
    const input = wrapper.get('input')
    expect(wrapper.find(listSelector).exists()).toBe(false)

    await input.trigger('focus')
    const items = wrapper.findAll(`${listSelector} li`)
    expect(items.map((li) => li.text())).toEqual(suggestions)

    await items[2].trigger('click')
    expect(wrapper.emitted('update:models')).toEqual([[['meta/llama-3.1-8b-instruct']]])
  })

  it('Enter picks the matching full name instead of the typed fragment', async () => {
    const wrapper = mountInput()
    const input = wrapper.get('input')
    await input.trigger('focus')
    await input.setValue('llama-3.1')

    await input.trigger('keydown', { key: 'Enter' })
    expect(wrapper.emitted('update:models')).toEqual([[['meta/llama-3.1-8b-instruct']]])
    expect((input.element as HTMLInputElement).value).toBe('')
  })

  it('arrow keys move the highlight and Enter takes the highlighted candidate', async () => {
    const wrapper = mountInput()
    const input = wrapper.get('input')
    await input.trigger('focus')
    await input.setValue('llama')
    expect(wrapper.findAll(`${listSelector} li`).map((li) => li.text())).toEqual([
      'meta/llama-3.3',
      'meta/llama-3.1-8b-instruct',
    ])

    await input.trigger('keydown', { key: 'ArrowDown' })
    await input.trigger('keydown', { key: 'ArrowDown' })
    await input.trigger('keydown', { key: 'Enter' })
    expect(wrapper.emitted('update:models')).toEqual([[['meta/llama-3.1-8b-instruct']]])
  })

  it('Escape dismisses the candidates so Enter adds the name as typed', async () => {
    const wrapper = mountInput()
    const input = wrapper.get('input')
    await input.trigger('focus')
    await input.setValue('my-own-model')
    await input.trigger('keydown', { key: 'Escape' })
    expect(wrapper.find(listSelector).exists()).toBe(false)

    await input.trigger('keydown', { key: 'Enter' })
    expect(wrapper.emitted('update:models')).toEqual([[['my-own-model']]])
  })

  it('hides candidates that were already added', async () => {
    const wrapper = mountInput({ models: ['qwen/qwen3-235b'] })
    await wrapper.get('input').trigger('focus')
    expect(wrapper.findAll(`${listSelector} li`).map((li) => li.text())).toEqual([
      '*',
      'meta/llama-3.3',
      'meta/llama-3.1-8b-instruct',
    ])
  })

  it('matches on the friendly label too and emits the raw pattern', async () => {
    const wrapper = mountInput({ labelFor: (model: string) => (model === '*' ? '全部模型' : model) })
    const input = wrapper.get('input')
    await input.trigger('focus')
    expect(wrapper.find(`${listSelector} li`).text()).toBe('全部模型')

    await input.setValue('全部')
    await input.trigger('keydown', { key: 'Enter' })
    expect(wrapper.emitted('update:models')).toEqual([[['*']]])
  })

  it('adding the catch-all star by click emits the raw pattern', async () => {
    const wrapper = mountInput({ labelFor: (model: string) => (model === '*' ? '全部模型' : model) })
    await wrapper.get('input').trigger('focus')
    await wrapper.findAll(`${listSelector} li`)[0].trigger('click')
    expect(wrapper.emitted('update:models')).toEqual([[['*']]])
  })

  it('says so when nothing matches and still adds the typed name', async () => {
    const wrapper = mountInput()
    const input = wrapper.get('input')
    await input.trigger('focus')
    await input.setValue('no-such-model')
    expect(wrapper.find(listSelector).text()).toBe('admin.channels.form.noMatchingModel')

    await input.trigger('keydown', { key: 'Enter' })
    expect(wrapper.emitted('update:models')).toEqual([[['no-such-model']]])
  })

  it('never shows a list when no suggestions are given', async () => {
    const wrapper = mount(ModelTagInput, { props: { models: [], suggestions: undefined }, attachTo: document.body })
    const input = wrapper.get('input')
    await input.trigger('focus')
    await input.setValue('llama')
    expect(wrapper.find(listSelector).exists()).toBe(false)
    await input.trigger('keydown', { key: 'Enter' })
    expect(wrapper.emitted('update:models')).toEqual([[['llama']]])
  })
})
