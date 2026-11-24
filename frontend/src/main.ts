import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import router from './router'
import i18n, { initI18n } from './i18n'
import { useAppStore } from '@/stores/app'
import { updateFavicon } from '@/utils/branding'
import { isIOSDevice } from '@/utils/device'
import { adminAPI } from '@/api/admin'
import { setPlatformCatalog } from '@/constants/platformCatalog'
import './style.css'

function initIOSViewportZoomFix() {
  // iOS Safari 在输入框字号小于 16px 时聚焦会自动放大页面，且失焦后不会恢复。
  // 限制 maximum-scale 可阻止该行为；iOS 10+ 用户仍可双指手动缩放，不影响可访问性。
  // 仅在 iOS 设备上注入，避免影响 Android Chrome 的手动缩放能力。
  if (!isIOSDevice()) return

  const viewport = document.querySelector('meta[name="viewport"]')
  if (!viewport) return

  const content = viewport.getAttribute('content') || ''
  if (/maximum-scale/i.test(content)) return
  viewport.setAttribute('content', `${content}, maximum-scale=1.0`)
}

function initThemeClass() {
  const savedTheme = localStorage.getItem('theme')
  const shouldUseDark =
    savedTheme === 'dark' ||
    (!savedTheme && window.matchMedia('(prefers-color-scheme: dark)').matches)
  document.documentElement.classList.toggle('dark', shouldUseDark)
}

/**
 * 拉取运行时平台清单并注入。
 *
 * 平台清单原本编译进前端（platformCatalog.builtin.json），自定义平台只存在于后端，
 * 因此已登录时需要在启动阶段拉一次。失败时保持内置清单——平台是增强能力，
 * 拉取失败不应阻断应用启动。
 *
 * 只有存在本地 token 时才请求，避免未登录访问管理端接口产生 401 噪音。
 */
async function loadPlatformCatalog() {
  if (!localStorage.getItem('auth_token')) return
  try {
    const catalog = await adminAPI.platforms.getCatalog()
    setPlatformCatalog(catalog)
  } catch {
    // 保持内置清单。
  }
}

async function bootstrap() {
  // Apply theme class globally before app mount to keep all routes consistent.
  initThemeClass()
  initIOSViewportZoomFix()

  const app = createApp(App)
  const pinia = createPinia()
  app.use(pinia)

  // Initialize settings from injected config BEFORE mounting (prevents flash)
  // This must happen after pinia is installed but before router and i18n
  const appStore = useAppStore()
  appStore.initFromInjectedConfig()

  // Set document title immediately after config is loaded
  if (appStore.siteName && appStore.siteName !== 'Sub2API') {
    document.title = `${appStore.siteName} - AI API Gateway`
  }
  updateFavicon(appStore.siteLogo)

  await initI18n()

  // 注入运行时平台清单（自定义平台）。必须在路由挂载前完成，否则首屏渲染
  // 账号/分组页时会用到内置清单，导致新平台短暂缺失。
  await loadPlatformCatalog()

  app.use(router)
  app.use(i18n)

  // 等待路由器完成初始导航后再挂载，避免竞态条件导致的空白渲染
  await router.isReady()
  app.mount('#app')
}

bootstrap()
