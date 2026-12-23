// API DTOs mirror mailang-docs/api-contract.md. Keep this file as the single
// frontend source of truth for shapes.

export interface ApiEnvelope<T> {
  code: number
  message: string
  data: T
}

export interface User {
  id: string
  username: string
  nickname: string
  email: string
  avatar: string
  locale: string
  created_at: string
}

export interface WorkspaceMember {
  id: string
  user_id: string
  role: string
  name: string
  avatar: string
}

export interface Workspace {
  id: string
  name: string
  description: string
  owner_id: string
  bot_count: number
  conversation_count: number
  member_count: number
  members?: WorkspaceMember[]
  created_at: string
  updated_at?: string
}

export interface SessionData {
  user: User
  workspace: Workspace
}

export type ModelCategory = 'chat' | 'image' | 'video'

export interface Capabilities {
  streaming: boolean
  vision: boolean
  tool_calling: boolean
  reasoning: boolean
  embedding: boolean
}

export interface Provider {
  id: string
  name: string
  protocol: string
  base_url: string
  description: string
  builtin: boolean
}

export interface ProviderInput {
  name: string
  protocol: string
  base_url?: string
  description?: string
}

export interface ModelInfo {
  id: string
  provider_id: string
  provider_name: string
  model_code: string
  display_name: string
  context_window: number
  category: ModelCategory
  capabilities: Capabilities
}

export interface ModelConfig {
  id: string
  workspace_id: string
  provider_id: string
  provider_name: string
  protocol: string
  model_id: string
  model_code: string
  display_name: string
  category: ModelCategory
  base_url: string
  api_key_set: boolean
  api_key_hint: string
  temperature: number
  max_tokens: number
  is_default: boolean
  enabled: boolean
  capabilities: Capabilities
  created_at: string
}

export interface ModelConfigInput {
  provider_id: string
  model_code: string
  display_name?: string
  category?: ModelCategory
  base_url?: string
  api_key?: string
  temperature?: number
  max_tokens?: number
  is_default?: boolean
  enabled?: boolean
}

export interface Bot {
  id: string
  workspace_id: string
  name: string
  avatar: string
  description: string
  system_prompt: string
  model_config_id: string
  model_display_name: string
  image_model_config_id: string
  image_model_display_name: string
  video_model_config_id: string
  video_model_display_name: string
  temperature: number
  max_tokens: number
  welcome_message: string
  allow_tools: boolean
  tags: string[]
  conversation_count: number
  created_at: string
  updated_at: string
}

export interface BotInput {
  name: string
  avatar?: string
  description?: string
  system_prompt?: string
  model_config_id?: string
  image_model_config_id?: string
  video_model_config_id?: string
  temperature?: number
  max_tokens?: number
  welcome_message?: string
  allow_tools?: boolean
  tags?: string[]
}

export interface Contact {
  id: string
  kind: 'bot' | 'user'
  name: string
  avatar: string
  status: string
  subtitle: string
  bot_id: string | null
}

export interface Conversation {
  id: string
  workspace_id: string
  bot_id: string
  bot_name: string
  bot_avatar: string
  user_id: string
  title: string
  model_config_id: string
  image_model_config_id: string
  video_model_config_id: string
  pinned: boolean
  message_count: number
  last_message_preview: string
  last_message_at: string
  created_at: string
  updated_at: string
}

export interface Usage {
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
}

export interface MessagePart {
  id: string
  message_id: string
  part_type: string
  content: string
  metadata: unknown
  sort_order: number
}

export type MessageStatus = 'pending' | 'streaming' | 'completed' | 'failed' | 'cancelled'

export interface Message {
  id: string
  conversation_id: string
  parent_id: string | null
  role: 'user' | 'assistant' | 'system'
  status: MessageStatus
  model_name: string
  token_usage: Usage | null
  error: string | null
  parts: MessagePart[]
  created_at: string
}

export interface Skill {
  id: string
  name: string
  description: string
  icon: string
  category: string
  enabled: boolean
}

export interface ListResult<T> {
  items: T[]
  next_cursor: string | null
}

export interface StreamRunStarted {
  run_id: string
  conversation_id: string
  user_message: Message | null
  assistant_message: Message
}

/** One user turn in the right-hand conversation navigator. */
export interface TurnItem {
  id: string
  index: number
  label: string
}
