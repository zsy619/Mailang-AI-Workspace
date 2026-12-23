import { defineStore } from 'pinia'
import { ref } from 'vue'

export type ThemeMode = 'light' | 'dark' | 'system'
export type FontMode = 'large' | 'xlarge' | 'xxlarge'
export type LineMode = 'standard' | 'relaxed' | 'loose'

const THEME_KEY = 'mailang_theme'
const SIDEBAR_KEY = 'mailang_sidebar_collapsed'
const FONT_MODE_KEY = 'mailang_font_mode'
const LINE_MODE_KEY = 'mailang_line_mode'
const LEGACY_FONT_SIZES_KEY = 'mailang_font_sizes'
const LEGACY_FONT_KEY = 'mailang_font_scale'

/** 银行 App 式三档字号：大（默认）、超大、特大。scale 作用于全部页面。 */
export const FONT_MODES: Record<
  FontMode,
  { label: string; hint: string; scale: number; sidebar: number; chat: number }
> = {
  large: { label: '大', hint: '默认', scale: 1, sidebar: 13, chat: 15 },
  xlarge: { label: '超大', hint: '更易阅读', scale: 1.2, sidebar: 16, chat: 18 },
  xxlarge: { label: '特大', hint: '最大字号', scale: 1.4, sidebar: 18, chat: 21 },
}

export const FONT_MODE_ORDER: FontMode[] = ['large', 'xlarge', 'xxlarge']

/** 银行 App 式三档行距：标准（默认）、宽松、很宽。scale 作用于全部页面。 */
export const LINE_MODES: Record<LineMode, { label: string; hint: string; scale: number }> = {
  standard: { label: '标准', hint: '默认', scale: 1 },
  relaxed: { label: '宽松', hint: '更易阅读', scale: 1.4 },
  loose: { label: '很宽', hint: '最大行距', scale: 1.85 },
}

export const LINE_MODE_ORDER: LineMode[] = ['standard', 'relaxed', 'loose']

export const useAppStore = defineStore('app', () => {
  const theme = ref<ThemeMode>('system')
  const sidebarCollapsed = ref(false)
  const fontMode = ref<FontMode>('large')
  const lineMode = ref<LineMode>('standard')
  const sidebarFontSize = ref<number>(FONT_MODES.large.sidebar)
  const chatFontSize = ref<number>(FONT_MODES.large.chat)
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
      const storedMode = localStorage.getItem(FONT_MODE_KEY)
      if (isFontMode(storedMode)) {
        fontMode.value = storedMode
      } else {
        fontMode.value = migrateLegacyFontMode()
        localStorage.setItem(FONT_MODE_KEY, fontMode.value)
      }
      applyFontMode(fontMode.value)
      const storedLine = localStorage.getItem(LINE_MODE_KEY)
      if (isLineMode(storedLine)) lineMode.value = storedLine
    } catch {
      /* ignore */
    }
    applyTheme()
    applyFontSizes()
    mediaQuery = window.matchMedia?.('(prefers-color-scheme: dark)') ?? null
    mediaQuery?.addEventListener('change', () => {
      if (theme.value === 'system') applyTheme()
    })
  }

  function isFontMode(value: string | null): value is FontMode {
    return value === 'large' || value === 'xlarge' || value === 'xxlarge'
  }

  function isLineMode(value: string | null): value is LineMode {
    return value === 'standard' || value === 'relaxed' || value === 'loose'
  }

  function migrateLegacyFontMode(): FontMode {
    try {
      const raw = localStorage.getItem(LEGACY_FONT_SIZES_KEY)
      if (raw) {
        const parsed = JSON.parse(raw) as { sidebar?: number; chat?: number }
        const chat = typeof parsed.chat === 'number' ? parsed.chat : FONT_MODES.large.chat
        if (chat >= 20) return 'xxlarge'
        if (chat >= 16.5) return 'xlarge'
        return 'large'
      }
      const legacy = localStorage.getItem(LEGACY_FONT_KEY)
      if (legacy === 'lg') return 'xlarge'
    } catch {
      /* ignore */
    }
    return 'large'
  }

  function applyFontMode(mode: FontMode) {
    const sizes = FONT_MODES[mode]
    sidebarFontSize.value = sizes.sidebar
    chatFontSize.value = sizes.chat
  }

  /**
   * 三档字号通过 --ml-font-scale 作用于全部页面。
   * 侧栏 / 对话令牌在 CSS 里按 scale 计算，因此所有 text-[length:...] 会立即跟随。
   */
  function applyFontSizes() {
    const root = document.documentElement
    const scale = FONT_MODES[fontMode.value].scale
    const lineScale = LINE_MODES[lineMode.value].scale
    root.style.setProperty('--ml-font-scale', String(scale))
    root.style.setProperty('--ml-line-scale', String(lineScale))
    root.dataset.fontMode = fontMode.value
    root.dataset.lineMode = lineMode.value
    // 直接写到 html/body，避免 Tailwind preflight 的 line-height: 1.5 盖住行距档位。
    const bodyLineHeight = String(1.65 * lineScale)
    root.style.lineHeight = bodyLineHeight
    if (document.body) document.body.style.lineHeight = bodyLineHeight
    // 清掉旧版滑块写在行内的像素令牌，避免盖住 CSS 里的 calc 缩放。
    for (const token of ['--ml-fs-nav', '--ml-fs-sidebar-title', '--ml-fs-sidebar-meta', '--ml-fs-chat', '--ml-fs-chat-meta']) {
      root.style.removeProperty(token)
    }
  }

  function persistFontMode() {
    try {
      localStorage.setItem(FONT_MODE_KEY, fontMode.value)
    } catch {
      /* ignore */
    }
    applyFontSizes()
  }

  function setFontMode(mode: FontMode) {
    fontMode.value = mode
    applyFontMode(mode)
    persistFontMode()
  }

  function persistLineMode() {
    try {
      localStorage.setItem(LINE_MODE_KEY, lineMode.value)
    } catch {
      /* ignore */
    }
    applyFontSizes()
  }

  function setLineMode(mode: LineMode) {
    lineMode.value = mode
    persistLineMode()
  }

  function resetFontSizes() {
    setFontMode('large')
    setLineMode('standard')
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
    fontMode,
    lineMode,
    sidebarFontSize,
    chatFontSize,
    revision,
    initTheme,
    setFontMode,
    setLineMode,
    resetFontSizes,
    setTheme,
    cycleTheme,
    toggleSidebar,
    isDark,
    bump,
  }
})
