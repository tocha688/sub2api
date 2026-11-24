<template>
  <BaseDialog
    :show="show"
    :title="t('admin.accounts.batchReplaceKeys.title')"
    width="normal"
    @close="handleClose"
  >
    <div class="space-y-4">
      <div class="rounded-lg border border-amber-200 bg-amber-50 p-3 text-xs text-amber-700 dark:border-amber-800 dark:bg-amber-900/20 dark:text-amber-300">
        {{ t('admin.accounts.batchReplaceKeys.warning') }}
      </div>

      <div>
        <label class="input-label">
          {{ t('admin.accounts.batchReplaceKeys.target') }}
        </label>
        <p class="mt-1 text-sm text-gray-700 dark:text-dark-200">
          {{ t('admin.accounts.batchReplaceKeys.selectedCount', { count: accountIds.length }) }}
        </p>
      </div>

      <div>
        <label class="input-label">{{ t('admin.accounts.batchReplaceKeys.keysLabel') }}</label>
        <textarea
          v-model="keysInput"
          rows="8"
          class="input font-mono"
          :placeholder="t('admin.accounts.batchReplaceKeys.keysPlaceholder')"
          data-testid="batch-replace-keys-input"
        ></textarea>
        <p class="input-hint">{{ t('admin.accounts.batchReplaceKeys.keysHint') }}</p>
      </div>

      <div
        v-if="parsedKeys.length > 0"
        class="rounded-lg border p-3 text-sm"
        :class="parsedKeys.length === accountIds.length
          ? 'border-green-200 bg-green-50 text-green-700 dark:border-green-800 dark:bg-green-900/20 dark:text-green-300'
          : 'border-red-200 bg-red-50 text-red-700 dark:border-red-800 dark:bg-red-900/20 dark:text-red-300'"
      >
        {{ t('admin.accounts.batchReplaceKeys.countMismatch', { keys: parsedKeys.length, accounts: accountIds.length }) }}
      </div>

      <div v-if="errorMessage" class="rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/30 dark:text-red-400">
        {{ errorMessage }}
      </div>
    </div>

    <template #footer>
      <button class="btn btn-secondary" @click="handleClose">{{ t('common.cancel') }}</button>
      <button class="btn btn-primary" :disabled="!canSubmit" @click="handleSubmit">
        {{ submitting ? t('common.saving') : t('admin.accounts.batchReplaceKeys.submit') }}
      </button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { adminAPI } from '@/api/admin'
import { useAppStore } from '@/stores/app'

const props = defineProps<{
  show: boolean
  accountIds: number[]
}>()

const emit = defineEmits<{
  close: []
  replaced: []
}>()

const { t } = useI18n()
const appStore = useAppStore()

const keysInput = ref('')
const submitting = ref(false)
const errorMessage = ref('')

/** 每行一个 key，忽略空行与首尾空白。 */
const parsedKeys = computed(() =>
  keysInput.value
    .split('\n')
    .map((line) => line.trim())
    .filter((line) => line)
)

// 数量必须与选中账号一致，否则无法确定哪个 key 给哪个账号。
const canSubmit = computed(
  () => !submitting.value && parsedKeys.value.length > 0 && parsedKeys.value.length === props.accountIds.length
)

watch(
  () => props.show,
  (visible) => {
    if (visible) {
      keysInput.value = ''
      errorMessage.value = ''
    }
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
    // 按选中顺序一一对应：第 N 行 key 写入第 N 个账号。
    const items = props.accountIds.map((accountId, index) => ({
      account_id: accountId,
      api_key: parsedKeys.value[index]
    }))
    const result = await adminAPI.accounts.batchReplaceAPIKeys(items)
    if (result.failed > 0) {
      const details = result.results
        .filter((item) => !item.success)
        .map((item) => `#${item.account_id}: ${item.error || 'unknown error'}`)
        .join('\n')
      errorMessage.value = details
      appStore.showWarning(
        t('admin.accounts.batchReplaceKeys.partial', { success: result.success, failed: result.failed })
      )
      emit('replaced')
      return
    }
    appStore.showSuccess(t('admin.accounts.batchReplaceKeys.success', { count: result.success }))
    emit('replaced')
    handleClose()
  } catch (error: any) {
    errorMessage.value = error?.response?.data?.message || error?.message || t('admin.accounts.batchReplaceKeys.failed')
  } finally {
    submitting.value = false
  }
}
</script>
