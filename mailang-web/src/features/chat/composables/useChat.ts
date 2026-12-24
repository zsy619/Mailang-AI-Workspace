import { computed, ref } from 'vue'

import { cancelRun, listMessages } from '../api'
import { postSSE } from '@/lib/sse'
import type { Message, MessagePart, StreamRunStarted, Usage } from '@/lib/types'

function textPart(content = ''): MessagePart {
  return { id: '', message_id: '', part_type: 'text', content, metadata: null, sort_order: 0 }
}

/**
 * Chat state machine for one conversation. Mutations always go through the
 * array index so Vue's reactivity sees them (raw objects pushed into a reactive
 * array are not the proxies the UI renders).
 */
export function useChat() {
  const messages = ref<Message[]>([])
  const loading = ref(false)
  const streaming = ref(false)
  const runId = ref<string | null>(null)
  const error = ref<string | null>(null)
  const hasMore = ref(false)
  /** 本次 run 的成本快照（1e-6 元），由 usage/message_complete 事件带回来。 */
  const lastCostMicros = ref(0)

  let controller: AbortController | null = null

  const lastAssistantId = computed(() => {
    for (let i = messages.value.length - 1; i >= 0; i -= 1) {
      const m = messages.value[i]
      if (m.role === 'assistant') return m.id
    }
    return null
  })

  async function load(conversationId: string) {
    loading.value = true
    error.value = null
    try {
      const res = await listMessages(conversationId, { limit: 80 })
      messages.value = res.items
      hasMore.value = res.has_more
    } catch (err) {
      error.value = (err as Error).message
    } finally {
      loading.value = false
    }
  }

  async function loadOlder(conversationId: string) {
    const first = messages.value[0]
    if (!first || !hasMore.value) return
    const res = await listMessages(conversationId, { limit: 80, before: first.id })
    messages.value = [...res.items, ...messages.value]
    hasMore.value = res.has_more
  }

  function findIndexByPrefix(prefix: string): number {
    return messages.value.findIndex((m) => m.id.startsWith(prefix))
  }

  async function stream(
    conversationId: string,
    body: {
      content?: string
      model_config_id?: string | null
      regenerate_message_id?: string | null
      attachment_ids?: string[]
    },
    optimisticContent?: string,
    optimisticAttachments: string[] = [],
  ) {
    if (streaming.value) return
    streaming.value = true
    error.value = null
    controller = new AbortController()

    if (optimisticContent || optimisticAttachments.length) {
      messages.value.push({
        id: `local-user-${Date.now()}`,
        conversation_id: conversationId,
        parent_id: null,
        role: 'user',
        status: 'completed',
        model_name: '',
        token_usage: null,
        cost_micros: 0,
        review_status: 'none',
        reviewed_at: null,
        review_note: '',
        error: null,
        parts: [
          textPart(optimisticContent ?? ''),
          // 图片 part 的 content 就是附件 id，与服务端一致。
          ...optimisticAttachments.map((id, i) => ({
            id: '',
            message_id: '',
            part_type: 'image' as const,
            content: id,
            metadata: null,
            sort_order: i + 1,
          })),
        ],
        created_at: new Date().toISOString(),
      })
    }

    let assistantIndex = -1
    let thinkingIndex = -1

    const handle = (event: string, data: any) => {
      switch (event) {
        case 'run_started': {
          const payload = data as StreamRunStarted
          runId.value = payload.run_id
          if (payload.user_message) {
            const local = findIndexByPrefix('local-user-')
            if (local >= 0) messages.value.splice(local, 1)
            messages.value.push(payload.user_message)
          }
          const assistant: Message = {
            ...payload.assistant_message,
            parts: [textPart('')],
          }
          messages.value.push(assistant)
          assistantIndex = messages.value.length - 1
          break
        }
        case 'message_start': {
          if (assistantIndex >= 0 && data?.message_id) {
            messages.value[assistantIndex].id = data.message_id
          }
          break
        }
        case 'content_delta': {
          if (assistantIndex < 0) return
          const msg = messages.value[assistantIndex]
          // Always target the text part by type: never assume part order.
          let textIndex = msg.parts.findIndex((p) => p.part_type === 'text')
          if (textIndex < 0) {
            msg.parts.push(textPart(''))
            textIndex = msg.parts.length - 1
          }
          msg.parts[textIndex].content += data?.text ?? ''
          msg.status = 'streaming'
          break
        }
        case 'thinking_delta': {
          if (assistantIndex < 0) return
          const msg = messages.value[assistantIndex]
          if (thinkingIndex < 0) {
            msg.parts.unshift({
              id: `thinking-${msg.id}`,
              message_id: msg.id,
              part_type: 'thinking',
              content: '',
              metadata: null,
              sort_order: -1,
            })
            thinkingIndex = 0
          }
          const thinkingPart = msg.parts.find((p) => p.part_type === 'thinking')
          if (thinkingPart) thinkingPart.content += data?.text ?? ''
          break
        }
        case 'usage': {
          if (assistantIndex < 0) return
          const usage: Usage = {
            prompt_tokens: data?.prompt_tokens ?? 0,
            completion_tokens: data?.completion_tokens ?? 0,
            total_tokens: data?.total_tokens ?? 0,
          }
          messages.value[assistantIndex].token_usage = usage
          if (typeof data?.cost_micros === 'number') {
            messages.value[assistantIndex].cost_micros = data.cost_micros
            lastCostMicros.value = data.cost_micros
          }
          break
        }
        case 'message_complete': {
          if (assistantIndex >= 0) {
            const msg = messages.value[assistantIndex]
            msg.status = data?.status ?? 'completed'
            if (data?.token_usage) msg.token_usage = data.token_usage
            if (typeof data?.cost_micros === 'number') {
              msg.cost_micros = data.cost_micros
              lastCostMicros.value = data.cost_micros
            }
          }
          break
        }
        case 'error': {
          error.value = data?.message ?? '生成失败'
          if (assistantIndex >= 0) {
            messages.value[assistantIndex].status = 'failed'
            messages.value[assistantIndex].error = error.value
          }
          break
        }
        case 'done': {
          streaming.value = false
          runId.value = null
          break
        }
        default:
          break
      }
    }

    try {
      await postSSE(`/conversations/${conversationId}/messages/stream`, body, {
        signal: controller.signal,
        onEvent: handle,
      })
    } catch (err) {
      error.value = (err as Error).message
      const local = findIndexByPrefix('local-user-')
      if (local >= 0) messages.value.splice(local, 1)
    } finally {
      streaming.value = false
      runId.value = null
      controller = null
    }
  }

  async function send(
    conversationId: string,
    content: string,
    modelConfigId?: string | null,
    attachmentIds: string[] = [],
  ) {
    const text = content.trim()
    // 只发图片（没有文字）也是合法的。
    if ((!text && attachmentIds.length === 0) || streaming.value) return
    await stream(
      conversationId,
      {
        content: text,
        model_config_id: modelConfigId ?? null,
        attachment_ids: attachmentIds.length ? attachmentIds : undefined,
      },
      text,
      attachmentIds,
    )
  }

  async function regenerate(conversationId: string, assistantMessageId: string, modelConfigId?: string | null) {
    if (streaming.value) return
    const index = messages.value.findIndex((m) => m.id === assistantMessageId)
    if (index >= 0) messages.value.splice(index, 1)
    await stream(
      conversationId,
      { regenerate_message_id: assistantMessageId, model_config_id: modelConfigId ?? null },
      undefined,
    )
  }

  async function stop() {
    if (!runId.value) {
      streaming.value = false
      return
    }
    try {
      await cancelRun(runId.value)
    } catch {
      /* the stream will surface the error */
    }
  }

  function reset() {
    messages.value = []
    error.value = null
    streaming.value = false
    runId.value = null
    hasMore.value = false
  }

  return {
    messages,
    loading,
    streaming,
    runId,
    error,
    hasMore,
    lastCostMicros,
    lastAssistantId,
    load,
    loadOlder,
    send,
    regenerate,
    stop,
    reset,
  }
}
