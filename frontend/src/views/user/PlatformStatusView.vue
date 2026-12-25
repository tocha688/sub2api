<template>
  <AppLayout>
    <div class="mx-auto w-full max-w-6xl px-4 py-6 sm:px-6">
      <div class="mb-6 flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 class="text-xl font-semibold text-gray-900 dark:text-white">
            {{ t('platformStatus.title') }}
          </h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">
            {{ t('platformStatus.description') }}
          </p>
        </div>
        <button class="btn btn-secondary" :disabled="loading" :title="t('platformStatus.title')" @click="load">
          <Icon name="refresh" size="md" :class="loading ? 'animate-spin' : ''" />
        </button>
      </div>

      <div
        v-if="loading && items.length === 0"
        class="py-12 text-center text-sm text-gray-500 dark:text-dark-400"
      >
        {{ t('common.loading') }}
      </div>
      <div
        v-else-if="items.length === 0"
        class="py-12 text-center text-sm text-gray-500 dark:text-dark-400"
      >
        {{ t('platformStatus.empty') }}
      </div>
      <div v-else class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
        <div
          v-for="item in items"
          :key="item.platform"
          class="card p-4"
          :data-platform="item.platform"
          :data-status="item.status"
        >
          <div class="flex items-center justify-between gap-2">
            <div class="flex items-center gap-2">
              <PlatformIcon :platform="item.platform" size="sm" />
              <span class="font-medium text-gray-900 dark:text-white">
                {{ platformDisplayName(item.platform) }}
              </span>
            </div>
            <span
              class="whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-medium"
              :class="STATUS_BADGE[item.status]"
            >
              {{ t(`platformStatus.state.${item.status}`) }}
            </span>
          </div>

          <dl class="mt-3 grid grid-cols-2 gap-x-3 gap-y-2 text-xs">
            <div>
              <dt class="text-gray-500 dark:text-dark-400">{{ t('platformStatus.successRate') }}</dt>
              <dd class="mt-0.5 font-medium text-gray-900 dark:text-white">{{ rateText(item) }}</dd>
            </div>
            <div>
              <dt class="text-gray-500 dark:text-dark-400">{{ t('platformStatus.avgLatency') }}</dt>
              <dd class="mt-0.5 font-medium text-gray-900 dark:text-white">{{ latencyText(item) }}</dd>
            </div>
            <div>
              <dt class="text-gray-500 dark:text-dark-400">{{ t('platformStatus.requests') }}</dt>
              <dd class="mt-0.5 font-medium text-gray-900 dark:text-white">{{ item.success }}/{{ item.total }}</dd>
            </div>
            <div>
              <dt class="text-gray-500 dark:text-dark-400">{{ t('platformStatus.lastRequest') }}</dt>
              <dd class="mt-0.5 font-medium text-gray-900 dark:text-white">{{ timeText(item.last_request_at) }}</dd>
            </div>
          </dl>

          <p
            v-if="item.last_error"
            class="mt-2 break-all text-xs text-red-500 dark:text-red-400"
            :title="item.last_error"
          >
            {{ item.last_error }}
          </p>
        </div>
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'
import { formatDateTime } from '@/utils/format'
import { platformDisplayName } from '@/constants/platformCatalog'
import {
  list as listPlatformStatus,
  type PlatformStatusSnapshot,
  type PlatformStatusValue
} from '@/api/platformStatus'

const { t } = useI18n()
const appStore = useAppStore()

const STATUS_BADGE: Record<PlatformStatusValue, string> = {
  operational: 'bg-green-100 text-green-700 dark:bg-green-900/30 dark:text-green-300',
  degraded: 'bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300',
  down: 'bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-300',
  unknown: 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-dark-400'
}

const items = ref<PlatformStatusSnapshot[]>([])
const loading = ref(false)

function rateText(item: PlatformStatusSnapshot): string {
  if (!item.total) return '—'
  return `${Math.round(item.success_rate * 1000) / 10}%`
}

function latencyText(item: PlatformStatusSnapshot): string {
  if (!item.avg_latency_ms) return '—'
  return `${item.avg_latency_ms}ms`
}

function timeText(value?: string): string {
  if (!value) return '—'
  return formatDateTime(value)
}

async function load() {
  loading.value = true
  try {
    items.value = await listPlatformStatus()
  } catch (err) {
    appStore.showError(extractApiErrorMessage(err, t('platformStatus.loadError')))
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>
