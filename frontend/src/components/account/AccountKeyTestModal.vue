<template>
  <BaseDialog
    :show="show"
    :title="t('admin.accounts.keyTest.title')"
    width="wide"
    @close="handleClose"
  >
    <div v-if="job" class="space-y-3">
      <div class="flex flex-wrap items-center gap-3 text-sm text-gray-700 dark:text-dark-200">
        <span>{{ t('admin.accounts.keyTest.progress', { done: job.Done, total: job.Total }) }}</span>
        <span class="text-xs text-gray-400 dark:text-dark-500">
          {{
            t('admin.accounts.keyTest.summary', {
              total: job.Total,
              passed: job.Passed,
              failed: job.Failed,
              timedOut: job.TimedOut
            })
          }}
        </span>
      </div>
      <div class="h-2 w-full overflow-hidden rounded-full bg-gray-200 dark:bg-dark-700">
        <div
          class="h-full rounded-full bg-primary-500 transition-all"
          :style="{ width: progressPercent + '%' }"
        ></div>
      </div>
      <p v-if="job.Status === 'running'" class="text-xs text-gray-500 dark:text-dark-400">
        {{ t('admin.accounts.keyTest.runningHint') }}
      </p>
      <p v-if="job.Status === 'failed'" class="text-xs text-red-600 dark:text-red-400">
        {{ job.Error || t('admin.accounts.keyTest.jobFailed') }}
      </p>
      <div class="max-h-96 overflow-auto rounded-lg border border-gray-200 dark:border-dark-600">
        <table class="min-w-full divide-y divide-gray-200 text-sm dark:divide-dark-700">
          <thead class="bg-gray-50 dark:bg-dark-800">
            <tr>
              <th class="px-3 py-2 text-left text-xs font-medium text-gray-500 dark:text-dark-400">
                {{ t('admin.accounts.keyTest.account') }}
              </th>
              <th class="px-3 py-2 text-left text-xs font-medium text-gray-500 dark:text-dark-400">
                {{ t('admin.accounts.keyTest.platform') }}
              </th>
              <th class="px-3 py-2 text-left text-xs font-medium text-gray-500 dark:text-dark-400">
                {{ t('admin.accounts.keyTest.status') }}
              </th>
              <th class="px-3 py-2 text-left text-xs font-medium text-gray-500 dark:text-dark-400">
                {{ t('admin.accounts.keyTest.latency') }}
              </th>
              <th class="px-3 py-2 text-left text-xs font-medium text-gray-500 dark:text-dark-400">
                {{ t('admin.accounts.keyTest.detail') }}
              </th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-for="item in sortedResults" :key="item.account_id" :data-test-state="stateOf(item)">
              <td class="px-3 py-2 text-xs text-gray-900 dark:text-white">{{ item.name }}</td>
              <td class="px-3 py-2 text-xs text-gray-600 dark:text-dark-300">{{ item.platform }}</td>
              <td class="px-3 py-2">
                <span
                  class="whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-medium"
                  :class="STATE_BADGE[stateOf(item)]"
                >
                  {{ t(STATE_LABEL[stateOf(item)]) }}
                </span>
              </td>
              <td class="whitespace-nowrap px-3 py-2 text-xs text-gray-600 dark:text-dark-300">
                {{ item.latency_ms }}ms
              </td>
              <td class="px-3 py-2 text-xs text-gray-500 dark:text-dark-400">
                <span class="break-all" :title="item.error || undefined">{{ item.error || '—' }}</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
    <div v-else class="py-6 text-center text-sm text-gray-500 dark:text-dark-400">
      {{ t('admin.accounts.keyTest.starting') }}
    </div>
    <template #footer>
      <button class="btn btn-secondary" @click="handleClose">{{ t('common.close') }}</button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { adminAPI } from '@/api/admin'
import type { AccountKeyTestJob, AccountKeyTestResult } from '@/api/admin/accounts'
import { useAppStore } from '@/stores/app'

const props = defineProps<{
  show: boolean
  /** 可选平台过滤；空 = 测试全部平台的 API Key 账号。 */
  platform?: string
}>()

const emit = defineEmits<{ close: [] }>()

const { t } = useI18n()
const appStore = useAppStore()

type TestState = 'ok' | 'timeout' | 'failed'

const STATE_BADGE: Record<TestState, string> = {
  ok: 'bg-green-100 text-green-700 dark:bg-green-900/30 dark:text-green-300',
  timeout: 'bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300',
  failed: 'bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-300'
}
const STATE_LABEL: Record<TestState, string> = {
  ok: 'admin.accounts.keyTest.stateOk',
  timeout: 'admin.accounts.keyTest.stateTimeout',
  failed: 'admin.accounts.keyTest.stateFailed'
}

const job = ref<AccountKeyTestJob | null>(null)
const jobId = ref('')
let timer: ReturnType<typeof setTimeout> | null = null

const progressPercent = computed(() => {
  if (!job.value || !job.value.Total) return 0
  return Math.round((job.value.Done / job.value.Total) * 100)
})

const sortedResults = computed(() => {
  const list = job.value?.Results ?? []
  // 失败的排前面，方便直接看到问题账号。
  return [...list].sort((a, b) => {
    const sa = stateOf(a) === 'ok' ? 1 : 0
    const sb = stateOf(b) === 'ok' ? 1 : 0
    if (sa !== sb) return sa - sb
    return a.account_id - b.account_id
  })
})

function stateOf(item: AccountKeyTestResult): TestState {
  if (item.ok) return 'ok'
  if (item.timed_out) return 'timeout'
  return 'failed'
}

function stopPolling() {
  if (timer) {
    clearTimeout(timer)
    timer = null
  }
}

function poll() {
  stopPolling()
  timer = setTimeout(async () => {
    if (!jobId.value) return
    try {
      const next = await adminAPI.accounts.getTestAllAccountKeysJob(jobId.value)
      job.value = next
      if (next.Status === 'running') {
        poll()
        return
      }
      if (next.Status === 'failed') {
        appStore.showError(next.Error || t('admin.accounts.keyTest.jobFailed'))
      } else if (next.Failed === 0 && next.TimedOut === 0) {
        appStore.showSuccess(t('admin.accounts.keyTest.allPassed', { count: next.Passed }))
      } else {
        appStore.showWarning(
          t('admin.accounts.keyTest.someFailed', {
            passed: next.Passed,
            failed: next.Failed,
            timedOut: next.TimedOut
          })
        )
      }
    } catch {
      // 单次轮询失败不终止：任务在后端继续，下一次轮询会拿到。
      poll()
    }
  }, 1000)
}

async function start() {
  stopPolling()
  job.value = null
  jobId.value = ''
  try {
    const started = await adminAPI.accounts.testAllAccountKeys(props.platform)
    jobId.value = started.job_id
    poll()
  } catch (error: any) {
    appStore.showError(
      error?.response?.data?.message || error?.message || t('admin.accounts.keyTest.startFailed')
    )
    emit('close')
  }
}

watch(
  () => props.show,
  (visible) => {
    if (visible) {
      void start()
    } else {
      stopPolling()
    }
  },
  { immediate: true }
)

function handleClose() {
  stopPolling()
  emit('close')
}

onUnmounted(stopPolling)
</script>
