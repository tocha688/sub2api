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
        <p class="mt-1 text-xs text-gray-500 dark:text-dark-400" data-testid="platform-add-keys-proxy-hint">
          {{ t('admin.platforms.addKeys.proxyHint') }}
          {{ defaultProxyHint }}
        </p>
      </div>

      <!-- 并发/优先级等由平台「账号默认值」统一决定，这里不再单独填写 -->
      <p class="input-hint">
        {{ t('admin.platforms.addKeys.autoGroupHint', { name: platformName }) }}
      </p>

      <div v-if="errorMessage" class="max-h-40 overflow-auto rounded-lg bg-red-50 p-3 text-xs text-red-600 dark:bg-red-900/30 dark:text-red-400">
        {{ errorMessage }}
      </div>

      <div v-if="skippedMessage" class="max-h-40 overflow-auto rounded-lg bg-amber-50 p-3 text-xs text-amber-700 dark:bg-amber-900/30 dark:text-amber-300" data-testid="platform-add-keys-skipped">
        {{ skippedMessage }}
      </div>

      <div
        v-if="result"
        class="rounded-lg border p-3 text-sm"
        :class="result.failed === 0 ? 'border-green-200 bg-green-50 text-green-700 dark:border-green-800 dark:bg-green-900/20 dark:text-green-300' : 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-800 dark:bg-amber-900/20 dark:text-amber-300'"
        data-testid="platform-add-keys-result"
      >
        {{ t('admin.platforms.addKeys.result', { success: result.success, skipped: result.skipped, failed: result.failed }) }}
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
        @click="emit('create-key', defaultGroupId ?? null)"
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

const props = defineProps<{
  show: boolean
  platformId: string
  platformName: string
  /** 平台配置（账号默认值由后端按平台配置填充，这里不再提供并发/优先级输入）。 */
  platform?: CustomPlatform | null
  /** 自动编号的起始序号（= 该平台已有账号数 + 1）；不传则从 1 开始。 */
  startIndex?: number
  /** 该平台默认分组的 ID，用于「去创建 API 密钥」跳转预选；没有就传 null。 */
  defaultGroupId?: number | null
}>()

const emit = defineEmits<{
  close: []
  added: []
  /** 用户点了「去创建 API 密钥」；参数是要预选的分组（本平台默认分组）。 */
  'create-key': [groupId: number | null]
}>()

const { t } = useI18n()
const appStore = useAppStore()

const keysInput = ref('')
const submitting = ref(false)
const errorMessage = ref('')
const skippedMessage = ref('')
const result = ref<{ success: number; skipped: number; failed: number } | null>(null)

interface ParsedKey { key: string; proxy: string }

/** 每行一个 key，可写成 `key|proxy`（第一个 | 前是 key，后面是代理）；空行与 # 开头的行忽略。 */
const parsedLines = computed<ParsedKey[]>(() => {
  return keysInput.value
    .split('\n')
    .map((line) => line.trim())
    .filter((line) => line && !line.startsWith('#'))
    .map((line) => {
      const sep = line.indexOf('|')
      if (sep < 0) return { key: line, proxy: '' }
      return { key: line.slice(0, sep).trim(), proxy: line.slice(sep + 1).trim() }
    })
    .filter((item) => item.key !== '')
})

/** 平台级默认代理说明：未在行内指定代理的 Key 按它走。 */
const defaultProxyHint = computed(() => {
  const mode = props.platform?.default_proxy_mode || 'rotate'
  if (mode === 'specified') {
    return t('admin.platforms.addKeys.defaultProxySpecified', { id: props.platform?.default_proxy_id ?? '-' })
  }
  if (mode === 'pool') {
    return t('admin.platforms.addKeys.defaultProxyPool')
  }
  if (mode === 'rotate') {
    return t('admin.platforms.addKeys.defaultProxyRotate')
  }
  return t('admin.platforms.addKeys.defaultProxyNone')
})

const uniqueKeys = computed<ParsedKey[]>(() => {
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
  () => !submitting.value && uniqueKeys.value.length > 0
)

// 挂载时就已可见（父组件直接以 show=true 渲染）也要初始化一遍，否则输入框是空白初值。
watch(
  () => props.show,
  (visible) => {
    if (!visible) return
    keysInput.value = ''
    errorMessage.value = ''
    skippedMessage.value = ''
    result.value = null
  },
  { immediate: true }
)

function handleClose() {
  emit('close')
}

async function handleSubmit() {
  if (!canSubmit.value) return
  errorMessage.value = ''
  skippedMessage.value = ''
  submitting.value = true
  try {
    // 分组成员由平台派生：后端按平台自动归入该平台的分组，无需（也不接受）分组参数。
    const accounts = uniqueKeys.value.map((item, index) => ({
      name: `${props.platformName}-${(props.startIndex ?? 1) + index}`,
      platform: props.platformId,
      type: 'apikey' as const,
      credentials: { api_key: item.key },
      // 行内 `key|proxy` 指定了代理就带上；没带则后端按平台默认代理补齐。
      ...(item.proxy ? { proxy: item.proxy } : {}),
      // 每把导入的 Key 连接不复用：每个请求新建连接，配合按连接轮换的住宅代理换出口 IP。
      extra: { connection_reuse: false },
      // 并发/优先级统一用平台「账号默认值」：传 0 让后端按平台配置填充。
      concurrency: 0,
      priority: 0
    }))
    const res = await adminAPI.accounts.batchCreate(accounts)
    const skipped = res.skipped ?? res.results.filter((r) => r.skipped).length
    result.value = { success: res.success, skipped, failed: res.failed }
    if (res.failed > 0) {
      errorMessage.value = res.results
        .filter((r) => !r.success && !r.skipped)
        .map((r) => `${r.name}: ${r.error || 'unknown error'}`)
        .join('\n')
    }
    if (skipped > 0) {
      // 同平台已存在同一把 Key：跳过而非报错，单独提示哪几把被跳过。
      skippedMessage.value = res.results
        .filter((r) => r.skipped)
        .map((r) => `${r.name}: ${r.error || t('admin.platforms.addKeys.skippedReason')}`)
        .join('\n')
    }
    if (res.success === 0 && skipped > 0) {
      appStore.showSuccess(t('admin.platforms.addKeys.allSkipped', { count: skipped }))
    } else {
      appStore.showSuccess(t('admin.platforms.addKeys.success', { count: res.success }))
    }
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
