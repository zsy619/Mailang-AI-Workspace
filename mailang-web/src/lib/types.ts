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
  price_input: number
  price_output: number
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
  price_input: number
  price_output: number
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
  require_review: boolean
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
  require_review?: boolean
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
  total_cost_micros: number
  /** 软删除时间；普通列表里为 null，回收站里有值 */
  deleted_at: string | null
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
  /** 本次生成成本快照，单位 1e-6 元 */
  cost_micros: number
  /** 审核维度：none / pending / accepted / rejected，与 status 语义分离 */
  review_status: 'none' | 'pending' | 'accepted' | 'rejected'
  reviewed_at: string | null
  /** 驳回原因；采纳时为空 */
  review_note: string
  error: string | null
  parts: MessagePart[]
  created_at: string
}

export interface Skill {
  id: string
  workspace_id: string
  name: string
  description: string
  icon: string
  category: string
  /** prompt = 注入指令；tool = 暴露一个只读工具 */
  kind: 'prompt' | 'tool'
  instruction: string
  tool_name: string
  enabled: boolean
  /** 内置 Skill 可改不可删 */
  builtin: boolean
  /** 只在回收站列表里非空 */
  deleted_at?: string
}

export interface SkillInput {
  name: string
  description?: string
  icon?: string
  category?: string
  kind?: 'prompt' | 'tool'
  instruction?: string
  tool_name?: string
  enabled?: boolean
}

export interface BotRevision {
  id: string
  bot_id: string
  version: number
  summary: string
  /** 这次变更涉及的字段（中文名） */
  changed: string[]
  created_by: string
  created_at: string
  skill_count: number
  /** 是否为当前生效的版本 */
  current: boolean
}

export interface BotRevisionDetail extends BotRevision {
  payload: {
    name: string
    avatar: string
    description: string
    system_prompt: string
    model_config_id: string
    image_model_config_id: string
    video_model_config_id: string
    temperature: number
    max_tokens: number
    welcome_message: string
    allow_tools: boolean
    require_review: boolean
    tags: string[]
    skill_ids: string[]
  }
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

/** GET /bootstrap 的聚合首屏数据：一次拿齐侧栏与会话所需的目录。 */
export interface BootstrapData {
  user: User
  workspace: Workspace
  bots: Bot[]
  contacts: Contact[]
  conversations: Conversation[]
  model_configs: ModelConfig[]
  skills: Skill[]
  stats: {
    bots: number
    conversations: number
    model_configs: number
    skills: number
  }
  version: string
}

/** GET /runs/:id 与 /conversations/:id/runs 的条目 */
export interface RunRecord {
  id: string
  conversation_id: string
  message_id: string
  status: 'running' | 'completed' | 'cancelled' | 'failed'
  model_name: string
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
  cost_micros: number
  error: string
  attempt: number
  started_at: string
  finished_at: string | null
  duration_ms: number
}

/** GET /reviews/pending 的条目：待人工验收的回答 */
export interface ReviewItem {
  message_id: string
  conversation_id: string
  conversation_title: string
  bot_id: string
  bot_name: string
  bot_avatar: string
  model_name: string
  excerpt: string
  total_tokens: number
  created_at: string
}
