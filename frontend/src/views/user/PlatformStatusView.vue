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

          <dl class="mt-3 grid grid-cols-3 gap-x-3 gap-y-2 text-xs">
            <div>
              <dt class="text-gray-500 dark:text-dark-400">{{ t('platformStatus.speed') }}</dt>
              <dd class="mt-0.5 font-medium text-gray-900 dark:text-white">{{ speedText(item) }}</dd>
            </div>
            <div>
              <dt class="text-gray-500 dark:text-dark-400">{{ t('platformStatus.cacheHitRate') }}</dt>
              <dd class="mt-0.5 font-medium text-gray-900 dark:text-white">{{ cacheText(item) }}</dd>
            </div>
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

          <!-- 最近 100 个请求：一行色块，绿色成功 / 红色失败；悬停看详情 -->
          <div class="mt-3 flex h-7 items-stretch gap-[2px]" @mouseleave="clearHovered(item.platform)">
            <button
              v-for="i in RECENT_SLOTS"
              :key="i"
              type="button"
              class="min-w-0 flex-1 rounded-[1px] transition-opacity"
              :class="slotClass(item, i - 1)"
              :title="slotTitle(item, i - 1)"
              @mouseenter="hoverSlot(item, i - 1)"
              @focus="hoverSlot(item, i - 1)"
              @click="hoverSlot(item, i - 1)"
            ></button>
          </div>
          <p
            class="mt-1.5 min-h-[1rem] break-all text-xs"
            :class="hoveredOn(item.platform) && hovered?.sample && !hovered.sample.ok
              ? 'text-red-500 dark:text-red-400'
              : 'text-gray-500 dark:text-dark-400'"
          >
            <template v-if="hoveredOn(item.platform) && hovered?.sample">
              {{ sampleDetail(hovered.sample) }}
            </template>
            <template v-else>{{ t('platformStatus.hoverHint') }}</template>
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
  type PlatformRequestSample,
  type PlatformStatusSnapshot,
  type PlatformStatusValue
} from '@/api/platformStatus'

const { t } = useI18n()
const appStore = useAppStore()

const RECENT_SLOTS = 100

const STATUS_BADGE: Record<PlatformStatusValue, string> = {
  operational: 'bg-green-100 text-green-700 dark:bg-green-900/30 dark:text-green-300',
  degraded: 'bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300',
  down: 'bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-300',
  unknown: 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-dark-400'
}

const items = ref<PlatformStatusSnapshot[]>([])
const loading = ref(false)
const hovered = ref<{ platform: string; sample: PlatformRequestSample } | null>(null)

function hoveredOn(platform: string): boolean {
  return hovered.value?.platform === platform
}

function hoverSlot(item: PlatformStatusSnapshot, index: number) {
  const sample = slotSample(item, index)
  if (!sample) return
  hovered.value = { platform: item.platform, sample }
}

function clearHovered(platform: string) {
  if (hovered.value?.platform === platform) hovered.value = null
}

/** 最近 100 个请求：不足 100 时左侧补空槽，使最新请求靠右。 */
function slotSample(item: PlatformStatusSnapshot, index: number): PlatformRequestSample | null {
  const samples = item.samples ?? []
  const pad = RECENT_SLOTS - samples.length
  if (index < pad) return null
  return samples[index - pad] ?? null
}

function slotClass(item: PlatformStatusSnapshot, index: number): string {
  const sample = slotSample(item, index)
  if (!sample) return 'bg-gray-200 dark:bg-dark-700 opacity-60'
  if (sample.ok) return 'bg-green-500 hover:opacity-80'
  if (sample.status_code === 429) return 'bg-amber-500 hover:opacity-80'
  return 'bg-red-500 hover:opacity-80'
}

function slotTitle(item: PlatformStatusSnapshot, index: number): string {
  const sample = slotSample(item, index)
  if (!sample) return ''
  return sampleDetail(sample)
}

function formatTps(value?: number): string {
  if (!value || value <= 0) return '—'
  return `${Math.round(value * 10) / 10}`
}

function sampleDetail(sample: PlatformRequestSample): string {
  if (!sample.ok) {
    const status = sample.status_code ? ` (HTTP ${sample.status_code})` : ''
    return t('platformStatus.sampleFailed', { status, error: sample.error || '' })
  }
  const tps = formatTps(sample.tokens_per_sec)
  const latency = sample.latency_ms ? Math.round(sample.latency_ms) : 0
  const input = sample.input_tokens ?? 0
  const output = sample.output_tokens ?? 0
  const cacheRead = sample.cache_read_tokens ?? 0
  const params = {
    tps,
    latency,
    input,
    output,
    cache: Math.round((cacheRead / Math.max(input, 1)) * 1000) / 10
  }
  if (cacheRead > 0 && input > 0) {
    return t('platformStatus.sampleSuccessWithCache', params)
  }
  return t('platformStatus.sampleSuccess', params)
}

function rateText(item: PlatformStatusSnapshot): string {
  if (!item.total) return '—'
  return `${Math.round(item.success_rate * 1000) / 10}%`
}

function latencyText(item: PlatformStatusSnapshot): string {
  if (!item.avg_latency_ms) return '—'
  return `${item.avg_latency_ms}ms`
}

function speedText(item: PlatformStatusSnapshot): string {
  const tps = item.tokens_per_sec ?? 0
  if (tps <= 0) return '—'
  return `${formatTps(tps)} tok/s`
}

function cacheText(item: PlatformStatusSnapshot): string {
  const rate = item.cache_hit_rate ?? 0
  if (rate <= 0) return '—'
  return `${Math.round(rate * 1000) / 10}%`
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
