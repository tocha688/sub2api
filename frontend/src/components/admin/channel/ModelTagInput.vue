<template>
  <div class="relative">
    <!-- Tags display -->
    <div class="flex flex-wrap gap-1.5 rounded-lg border border-gray-200 bg-white p-2 dark:border-dark-600 dark:bg-dark-800 min-h-[2.5rem]">
      <span
        v-for="(model, idx) in models"
        :key="idx"
        class="inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-sm"
        :class="getPlatformTagClass(props.platform || '')"
      >
        {{ labelOf(model) }}
        <button
          type="button"
          @click="removeModel(idx)"
          class="ml-0.5 rounded-full p-0.5 hover:bg-primary-200 dark:hover:bg-primary-800"
        >
          <Icon name="x" size="xs" />
        </button>
      </span>
      <input
        ref="inputRef"
        v-model="inputValue"
        type="text"
        autocomplete="off"
        class="flex-1 min-w-[120px] border-none bg-transparent text-sm outline-none placeholder:text-gray-400 dark:text-white"
        :placeholder="models.length === 0 ? placeholder : ''"
        @focus="handleFocus"
        @blur="handleBlur"
        @keydown.enter="handleEnter"
        @keydown.down.prevent="moveHighlight(1)"
        @keydown.up.prevent="moveHighlight(-1)"
        @keydown.escape="dismissed = true"
        @keydown.tab="handleTab"
        @keydown.backspace="handleBackspace"
        @paste="handlePaste"
      />
    </div>
    <!-- 候选列表：给了 suggestions 才显示。点选或回车填入，免去手打长模型名。 -->
    <ul
      v-if="suggestionsOpen"
      role="listbox"
      data-testid="model-tag-suggestions"
      class="absolute left-0 right-0 top-full z-20 mt-1 max-h-48 overflow-y-auto rounded-lg border border-gray-200 bg-white py-1 shadow-lg dark:border-dark-600 dark:bg-dark-800"
    >
      <li
        v-for="(item, idx) in visibleSuggestions"
        :key="item.value"
        role="option"
        :aria-selected="idx === highlightIndex"
        class="cursor-pointer px-3 py-1.5 text-sm"
        :class="idx === highlightIndex
          ? 'bg-primary-50 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
          : 'text-gray-700 dark:text-dark-200'"
        @mousedown.prevent
        @mouseenter="highlightIndex = idx"
        @click="pick(item.value)"
      >
        {{ item.label }}
      </li>
      <li v-if="visibleSuggestions.length === 0" class="px-3 py-1.5 text-sm text-gray-400">
        {{ t('admin.channels.form.noMatchingModel') }}
      </li>
    </ul>
    <p class="mt-1 text-xs text-gray-400">
      {{ hasSuggestions ? t('admin.channels.form.modelInputHintWithSuggestions') : t('admin.channels.form.modelInputHint', 'Press Enter to add, supports paste for batch import.') }}
    </p>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { getPlatformTagClass } from './types'

const { t } = useI18n()

const props = defineProps<{
  models: string[]
  placeholder?: string
  platform?: string
  /**
   * 候选模型（如本平台的模型清单）。给了就显示下拉候选：点选或回车填入。
   * 不给则与原来完全一样，只是手打 + 回车。
   */
  suggestions?: string[]
  /** 候选的展示名；用于把 `*` 这类通配符显示成「全部模型」。 */
  labelFor?: (model: string) => string
}>()

const emit = defineEmits<{
  'update:models': [models: string[]]
}>()

const inputValue = ref('')
const inputRef = ref<HTMLInputElement>()
const focused = ref(false)
const highlightIndex = ref(-1)
/** 按过 Esc：本次输入不再弹候选，回车按手打的原文添加（想填清单外的名字时用）。 */
const dismissed = ref(false)

const hasSuggestions = computed(() => (props.suggestions?.length ?? 0) > 0)
const suggestionsOpen = computed(() => focused.value && hasSuggestions.value && !dismissed.value)

function labelOf(model: string): string {
  return typeof props.labelFor === 'function' ? props.labelFor(model) : model
}

/** 输入为空时列出全部未选的候选；有输入时先前缀匹配、再包含匹配。 */
const visibleSuggestions = computed<{ value: string; label: string }[]>(() => {
  const selected = new Set(props.models)
  const candidates = (props.suggestions ?? []).filter((m) => !selected.has(m))
  const query = inputValue.value.trim().toLowerCase()
  const seen = new Set<string>()
  const ranked: string[] = []
  const take = (m: string) => {
    const key = m.toLowerCase()
    if (seen.has(key)) return
    seen.add(key)
    ranked.push(m)
  }
  // 原始模型名和展示名都参与匹配：输入「全部」也能选到 `*`。
  const textOf = (m: string) => [m.toLowerCase(), labelOf(m).toLowerCase()]
  if (!query) {
    candidates.forEach(take)
  } else {
    candidates.filter((m) => textOf(m).some((s) => s.startsWith(query))).forEach(take)
    candidates.filter((m) => textOf(m).some((s) => s.includes(query))).forEach(take)
  }
  return ranked.slice(0, 50).map((value) => ({ value, label: labelOf(value) }))
})

function addModel() {
  const val = inputValue.value.trim()
  if (!val) return
  if (!props.models.includes(val)) {
    emit('update:models', [...props.models, val])
  }
  inputValue.value = ''
  highlightIndex.value = -1
  dismissed.value = false
}

function pick(value: string) {
  inputValue.value = value
  addModel()
  inputRef.value?.focus()
}

function handleFocus() {
  focused.value = true
  highlightIndex.value = -1
  dismissed.value = false
}

function moveHighlight(delta: number) {
  if (!suggestionsOpen.value) return
  const total = visibleSuggestions.value.length
  if (total === 0) return
  highlightIndex.value = (highlightIndex.value + delta + total) % total
}

/**
 * 回车：有候选就选高亮项（没高亮则第一项），没有候选才按手打的原文添加。
 * 这样输入「llama」回车得到的是清单里的完整名字，而不是一个叫 llama 的模型。
 */
function commit() {
  if (suggestionsOpen.value && visibleSuggestions.value.length > 0) {
    const idx = highlightIndex.value >= 0 ? highlightIndex.value : 0
    pick(visibleSuggestions.value[idx].value)
    return
  }
  addModel()
}

function handleBlur() {
  focused.value = false
  addModel()
}

function handleEnter(event: KeyboardEvent) {
  if (event.isComposing) return
  event.preventDefault()
  commit()
}

function handleTab(event: KeyboardEvent) {
  if (event.isComposing || !inputValue.value.trim()) return
  event.preventDefault()
  commit()
}

function removeModel(idx: number) {
  const newModels = [...props.models]
  newModels.splice(idx, 1)
  emit('update:models', newModels)
}

function handleBackspace(event: KeyboardEvent) {
  if (event.isComposing) return
  if (inputValue.value === '' && props.models.length > 0) {
    removeModel(props.models.length - 1)
  }
}

function handlePaste(e: ClipboardEvent) {
  e.preventDefault()
  const text = e.clipboardData?.getData('text') || ''
  const items = text.split(/[,\n;]+/).map(s => s.trim()).filter(Boolean)
  if (items.length === 0) return
  const unique = [...new Set([...props.models, ...items])]
  emit('update:models', unique)
  inputValue.value = ''
}
</script>
