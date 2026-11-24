<template>
  <BaseDialog
    :show="show"
    :title="t('admin.platforms.addKeys.title', { name: platformName })"
    width="extra-wide"
    @close="handleClose"
  >
    <div class="space-y-4">
      <p class="text-xs text-gray-500 dark:text-dark-400">
        {{ t('admin.platforms.addKeys.hint') }}
      </p>

      <div>
        <label class="input-label">{{ t('admin.platforms.addKeys.keysLabel') }}</label>
        <textarea
          v-model="keysInput"
          rows="10"
          class="input font-mono text-sm"
          :placeholder="t('admin.platforms.addKeys.keysPlaceholder')"
          data-testid="platform-add-keys-input"
        ></textarea>
        <p class="mt-1 text-xs" :class="duplicateCount > 0 ? 'text-amber-600 dark:text-amber-400' : 'text-gray-500 dark:text-dark-400'">
          {{ duplicateCount > 0
            ? t('admin.platforms.addKeys.duplicateNotice', { unique: uniqueKeys.length, dup: duplicateCount })
            : t('admin.platforms.addKeys.parsedCount', { count: uniqueKeys.length }) }}
        </p>
      </div>

      <div class="md:col-span-3">
        <label class="input-label">{{ t('admin.platforms.addKeys.groupLabel') }}</label>
        <div
          class="max-h-44 space-y-1 overflow-y-auto rounded-lg border border-gray-200 p-2 dark:border-dark-600"
          data-testid="platform-add-keys-groups"
        >
          <label
            v-for="g in groups"
            :key="g.id"
            class="flex cursor-pointer items-center gap-2 text-sm"
          >
            <input
              v-model="groupIds"
              type="checkbox"
              :value="g.id"
              class="accent-primary-600"
              :data-testid="`platform-add-keys-group-${g.id}`"
            />
            <span>{{ g.name }}</span>
            <span class="text-xs text-gray-400 dark:text-dark-400">
              {{ t('admin.platforms.addKeys.multiplier') }} {{ g.rate_multiplier }}
            </span>
            <span
              v-if="g.name === `${platformId}-default`"
              class="rounded bg-primary-100 px-1.5 py-0.5 text-xs text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
            >
              {{ t('admin.platforms.addKeys.defaultGroupTag') }}
            </span>
          </label>
          <p v-if="groups.length === 0" class="text-xs text-gray-400 dark:text-dark-400">
            {{ t('admin.platforms.addKeys.noGroups') }}
          </p>
        </div>
        <p class="input-hint">{{ t('admin.platforms.addKeys.groupHint') }}</p>
      </div>

      <div class="grid grid-cols-1 gap-x-4 gap-y-3 md:grid-cols-3">
        <div>
          <label class="input-label">{{ t('admin.platforms.accountDefaults.concurrency') }}</label>
          <input v-model.number="concurrency" type="number" min="1" class="input" data-testid="platform-add-keys-concurrency" />
          <p class="input-hint">{{ t('admin.platforms.addKeys.concurrencyHint') }}</p>
        </div>
        <div>
          <label class="input-label">{{ t('admin.platforms.addKeys.priorityLabel') }}</label>
          <input v-model.number="priority" type="number" min="0" class="input" data-testid="platform-add-keys-priority" />
        </div>
      </div>

      <!-- 逐行覆盖：一行一个 key 时可写 "key=并发"，用于同一平台下不同 key 不同并发 -->
      <div>
        <label class="input-label">{{ t('admin.platforms.addKeys.perKeyLabel') }}</label>
        <p class="input-hint">{{ t('admin.platforms.addKeys.perKeyHint') }}</p>
      </div>

      <div v-if="errorMessage" class="max-h-40 overflow-auto rounded-lg bg-red-50 p-3 text-xs text-red-600 dark:bg-red-900/30 dark:text-red-400">
        {{ errorMessage }}
      </div>

      <div
        v-if="result"
        class="rounded-lg border p-3 text-sm"
        :class="result.failed === 0 ? 'border-green-200 bg-green-50 text-green-700 dark:border-green-800 dark:bg-green-900/20 dark:text-green-300' : 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-800 dark:bg-amber-900/20 dark:text-amber-300'"
        data-testid="platform-add-keys-result"
      >
        {{ t('admin.platforms.addKeys.result', { success: result.success, failed: result.failed }) }}
        <p v-if="result.failed === 0" class="mt-1">
          {{ t('admin.platforms.addKeys.nextStepHint') }}
        </p>
      </div>
    </div>

    <template #footer>
      <button class="btn btn-secondary" @click="handleClose">{{ t('common.close') }}</button>
      <button
        v-if="result && result.failed === 0"
        class="btn btn-primary"
        data-testid="platform-add-keys-go-create"
        @click="emit('create-key', preferredGroupId)"
      >
        {{ t('admin.platforms.addKeys.goCreateKey') }}
      </button>
      <button v-else class="btn btn-primary" :disabled="!canSubmit" @click="handleSubmit">
        {{ submitting ? t('common.saving') : t('admin.platforms.addKeys.submit', { count: uniqueKeys.length }) }}
      </button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { adminAPI } from '@/api/admin'
import type { CustomPlatform } from '@/api/admin/platforms'
import { useAppStore } from '@/stores/app'

interface GroupOption {
  id: number
  name: string
  rate_multiplier: number
}

const props = defineProps<{
  show: boolean
  platformId: string
  platformName: string
  groups: GroupOption[]
  /** 平台配置：并发、优先级输入框用它的「账号默认值」做初始值。 */
  platform?: CustomPlatform | null
  /** 自动编号的起始序号（= 该平台已有账号数 + 1）；不传则从 1 开始。 */
  startIndex?: number
}>()

const emit = defineEmits<{
  close: []
  added: []
  /** 用户点了「去创建 API 密钥」；参数是要预选的分组（本平台默认分组）。 */
  'create-key': [groupId: number | null]
}>()

const { t } = useI18n()
const appStore = useAppStore()

/** 「去创建 API 密钥」时预选的分组：本平台的默认分组，没有就取当前勾选的第一个。 */
const preferredGroupId = computed<number | null>(() => {
  const own = props.groups.find((g) => g.name === `${props.platformId}-default`)
  return own?.id ?? groupIds.value[0] ?? null
})

/** 输入框初始值：平台「账号默认值」里填了就用它，否则沿用这里的历史默认。 */
const initialConcurrency = computed(() => {
  const value = props.platform?.default_concurrency
  return typeof value === 'number' && value > 0 ? value : 5
})
const initialPriority = computed(() => {
  const value = props.platform?.default_priority
  return typeof value === 'number' && value > 0 ? value : 1
})

const keysInput = ref('')
/** 这批 Key 归入哪些分组：默认只勾本平台的自动分组，可再勾同网关的归集池。 */
const groupIds = ref<number[]>([])
const concurrency = ref(initialConcurrency.value)
const priority = ref(initialPriority.value)
const submitting = ref(false)
const errorMessage = ref('')
const result = ref<{ success: number; failed: number } | null>(null)

/** 数字输入框转正整数；清空或非法时返回 fallback（传 0 = 交给后端按平台/系统默认处理）。 */
function positiveIntOr(value: unknown, fallback: number): number {
  const n = typeof value === 'number' ? value : Number(value)
  return Number.isFinite(n) && n > 0 ? Math.floor(n) : fallback
}

interface ParsedKey { key: string; concurrency: number | null }

/**
 * 每行一个 key。支持可选的 `key=并发` 写法给单把 key 指定并发，
 * 用于「同一平台下不同 key 不同并发」的场景。
 */
const parsedLines = computed<ParsedKey[]>(() => {
  return keysInput.value
    .split('\n')
    .map((line) => line.trim())
    .filter((line) => line && !line.startsWith('#'))
    .map((line) => {
      const eq = line.indexOf('=')
      if (eq > 0 && eq < line.length - 1) {
        const key = line.slice(0, eq).trim()
        const n = Number(line.slice(eq + 1).trim())
        if (key && Number.isFinite(n) && n > 0) return { key, concurrency: Math.floor(n) }
      }
      return { key: line, concurrency: null }
    })
})

const uniqueKeys = computed(() => {
  const seen = new Set<string>()
  const out: ParsedKey[] = []
  for (const item of parsedLines.value) {
    if (seen.has(item.key)) continue
    seen.add(item.key)
    out.push(item)
  }
  return out
})

const duplicateCount = computed(() => parsedLines.value.length - uniqueKeys.value.length)

const canSubmit = computed(
  () => !submitting.value && uniqueKeys.value.length > 0 && groupIds.value.length > 0
)

watch(
  () => props.show,
  (visible) => {
    if (!visible) return
    keysInput.value = ''
    errorMessage.value = ''
    result.value = null
    // 上一次打开时的分组、并发不能带到这次：换了平台就是另一个默认分组，
    // 沿用旧值会把 Key 挂到别的平台的分组里（后端会拒绝，但用户看不懂）。
    groupIds.value = []
    concurrency.value = initialConcurrency.value
    priority.value = initialPriority.value
    applyDefaultGroup()
  },
  // 挂载时就已可见（父组件直接以 show=true 渲染）也要初始化一遍，否则输入框是空白初值。
  { immediate: true }
)

/**
 * 默认勾上该平台的自动分组（{platform}-default），没有则勾第一个。
 *
 * 分组列表是父组件在弹窗打开后才异步拉取的，所以除了打开时尝试一次，
 * 还必须在 groups 到达后再补选一次，否则一个都没勾、提交按钮一直禁用。
 * 已经有有效勾选（用户自己改过）时不动。
 */
function applyDefaultGroup() {
  const available = new Set(props.groups.map((g) => g.id))
  if (groupIds.value.length > 0 && groupIds.value.every((id) => available.has(id))) return
  const preferred = props.groups.find((g) => g.name === `${props.platformId}-default`) ?? props.groups[0]
  groupIds.value = preferred ? [preferred.id] : []
}

watch(
  () => [props.show, props.groups, props.platformId] as const,
  ([visible]) => {
    if (visible) applyDefaultGroup()
  }
)

function handleClose() {
  emit('close')
}

async function handleSubmit() {
  if (!canSubmit.value) return
  errorMessage.value = ''
  submitting.value = true
  try {
    const accounts = uniqueKeys.value.map((item, index) => ({
      // 接着已有账号往下编号：每批都从 1 开始的话，第二次添加会再出现一批「英伟达-1」。
      name: `${props.platformName}-${(props.startIndex ?? 1) + index}`,
      platform: props.platformId,
      type: 'apikey' as const,
      credentials: { api_key: item.key },
      concurrency: item.concurrency ?? positiveIntOr(concurrency.value, 0),
      priority: positiveIntOr(priority.value, 0),
      group_ids: [...groupIds.value]
    }))
    const res = await adminAPI.accounts.batchCreate(accounts)
    result.value = { success: res.success, failed: res.failed }
    if (res.failed > 0) {
      errorMessage.value = res.results
        .filter((r) => !r.success)
        .map((r) => `${r.name}: ${r.error || 'unknown error'}`)
        .join('\n')
    }
    appStore.showSuccess(t('admin.platforms.addKeys.success', { count: res.success }))
    emit('added')
    // 全部成功时不直接关：停在结果页并给出下一步入口（「去创建 API 密钥」），
    // 否则新手加完 Key 不知道接下来该去哪、选哪个分组。
  } catch (error: any) {
    errorMessage.value = error?.response?.data?.message || error?.message || t('admin.platforms.saveFailed')
  } finally {
    submitting.value = false
  }
}
</script>
