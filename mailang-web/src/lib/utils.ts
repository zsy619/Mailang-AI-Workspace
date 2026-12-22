export function cn(...values: Array<string | false | null | undefined>): string {
  return values.filter(Boolean).join(' ')
}

export function isImageAvatar(avatar?: string | null): boolean {
  if (!avatar) return false
  return /^(https?:|data:image)/i.test(avatar)
}

export function initials(text?: string | null): string {
  const value = (text ?? '').trim()
  if (!value) return '·'
  const runes = [...value]
  return runes.slice(0, 2).join('')
}

/** Deterministic soft background for text avatars. */
export function avatarTint(seed?: string | null): string {
  const colors = ['#EDE8F4', '#E8F0F4', '#F4EEE8', '#EAF3EA', '#F4E8EE', '#EDEEF4']
  const key = seed ?? 'x'
  let hash = 0
  for (let i = 0; i < key.length; i += 1) hash = (hash * 31 + key.charCodeAt(i)) % 997
  return colors[hash % colors.length]
}

export function relativeTime(iso?: string | null): string {
  if (!iso) return ''
  const time = new Date(iso).getTime()
  if (Number.isNaN(time)) return ''
  const diff = Date.now() - time
  const minute = 60_000
  const hour = 60 * minute
  const day = 24 * hour
  if (diff < minute) return '刚刚'
  if (diff < hour) return `${Math.floor(diff / minute)} 分钟前`
  if (diff < day) return `${Math.floor(diff / hour)} 小时前`
  if (diff < 7 * day) return `${Math.floor(diff / day)} 天前`
  const date = new Date(time)
  return `${date.getMonth() + 1} 月 ${date.getDate()} 日`
}

export function groupByDay(iso?: string | null): string {
  if (!iso) return '更早'
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return '更早'
  const today = new Date()
  const start = new Date(today.getFullYear(), today.getMonth(), today.getDate()).getTime()
  const ts = date.getTime()
  if (ts >= start) return '今天'
  if (ts >= start - 86_400_000) return '昨天'
  if (ts >= start - 7 * 86_400_000) return '本周'
  return '更早'
}

export function formatNumber(value: number | undefined | null): string {
  if (value === undefined || value === null) return '0'
  if (value >= 1_000_000) return `${(value / 1_000_000).toFixed(1)}m`
  if (value >= 1_000) return `${(value / 1_000).toFixed(1)}k`
  return String(value)
}

export function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    return false
  }
}
