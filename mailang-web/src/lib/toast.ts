import { reactive } from 'vue'

export type ToastTone = 'success' | 'error' | 'info'

export interface Toast {
  id: number
  tone: ToastTone
  message: string
}

const state = reactive<{ items: Toast[] }>({ items: [] })
let seq = 0

function push(tone: ToastTone, message: string, duration = 3200) {
  const id = ++seq
  state.items.push({ id, tone, message })
  window.setTimeout(() => dismiss(id), duration)
  return id
}

export function dismiss(id: number) {
  const index = state.items.findIndex((t) => t.id === id)
  if (index >= 0) state.items.splice(index, 1)
}

export function useToast() {
  return {
    items: state.items,
    dismiss,
    success: (message: string) => push('success', message),
    error: (message: string) => push('error', message, 4200),
    info: (message: string) => push('info', message),
  }
}
