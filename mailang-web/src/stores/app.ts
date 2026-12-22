import { defineStore } from 'pinia'
import { ref } from 'vue'

export type ThemeMode = 'light' | 'dark' | 'system'

const THEME_KEY = 'mailang_theme'
const SIDEBAR_KEY = 'mailang_sidebar_collapsed'
const FONT_KEY = 'mailang_font_scale'

export type FontScale = 'sm' | 'normal' | 'lg'

export const useAppStore = defineStore('app', () => {
  const theme = ref<ThemeMode>('system')
  const sidebarCollapsed = ref(false)
  const fontScale = ref<FontScale>('normal')
  const revision = ref(0)
  /** 当前是否暗色（响应式）：代码高亮等需要随主题重绘的地方订阅它。 */
  const dark = ref(false)

  let mediaQuery: MediaQueryList | null = null

  function systemPrefersDark(): boolean {
    return window.matchMedia?.('(prefers-color-scheme: dark)').matches ?? false
  }

  function applyTheme() {
    const isDark = theme.value === 'dark' || (theme.value === 'system' && systemPrefersDark())
    document.documentElement.classList.toggle('dark', isDark)
    dark.value = isDark
  }

  function initTheme() {
    try {
      const stored = localStorage.getItem(THEME_KEY) as ThemeMode | null
      if (stored === 'light' || stored === 'dark' || stored === 'system') theme.value = stored
      sidebarCollapsed.value = localStorage.getItem(SIDEBAR_KEY) === '1'
      const scale = localStorage.getItem(FONT_KEY) as FontScale | null
      if (scale === 'sm' || scale === 'lg' || scale === 'normal') fontScale.value = scale
    } catch {
      /* ignore */
    }
    applyTheme()
    applyFontScale()
    mediaQuery = window.matchMedia?.('(prefers-color-scheme: dark)') ?? null
    mediaQuery?.addEventListener('change', () => {
      if (theme.value === 'system') applyTheme()
    })
  }

  function applyFontScale() {
    document.documentElement.dataset.fontScale = fontScale.value
  }

  function setFontScale(next: FontScale) {
    fontScale.value = next
    try {
      localStorage.setItem(FONT_KEY, next)
    } catch {
      /* ignore */
    }
    applyFontScale()
  }

  function setTheme(next: ThemeMode) {
    theme.value = next
    try {
      localStorage.setItem(THEME_KEY, next)
    } catch {
      /* ignore */
    }
    applyTheme()
  }

  function cycleTheme() {
    const order: ThemeMode[] = ['light', 'dark', 'system']
    setTheme(order[(order.indexOf(theme.value) + 1) % order.length])
  }

  function toggleSidebar() {
    sidebarCollapsed.value = !sidebarCollapsed.value
    try {
      localStorage.setItem(SIDEBAR_KEY, sidebarCollapsed.value ? '1' : '0')
    } catch {
      /* ignore */
    }
  }

  function isDark(): boolean {
    return document.documentElement.classList.contains('dark')
  }

  /** Bump to tell every list view that server data changed. */
  function bump() {
    revision.value += 1
  }

  return {
    theme,
    dark,
    sidebarCollapsed,
    fontScale,
    revision,
    initTheme,
    setFontScale,
    setTheme,
    cycleTheme,
    toggleSidebar,
    isDark,
    bump,
  }
})
