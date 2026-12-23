# 麦浪 AI Workspace · 数据模型

主键统一 UUID（varchar 36），所有表含 `created_at` / `updated_at`，时间以 UTC 存储。SQLite 与 PostgreSQL 使用同一套 Gorm 实体。

## 1. ER 图

```mermaid
erDiagram
    SYS_USER ||--o{ SYS_WORKSPACE_MEMBER : joins
    SYS_WORKSPACE ||--o{ SYS_WORKSPACE_MEMBER : contains
    SYS_WORKSPACE ||--o{ AI_BOT : owns
    SYS_WORKSPACE ||--o{ AI_CONVERSATION : owns
    SYS_WORKSPACE ||--o{ AI_MODEL_CONFIG : configures
    AI_PROVIDER ||--o{ AI_MODEL : provides
    AI_MODEL ||--o{ AI_MODEL_CONFIG : instantiated
    AI_MODEL_CONFIG ||--o{ AI_BOT : selected_by
    AI_BOT ||--o{ AI_CONVERSATION : serves
    AI_CONVERSATION ||--o{ AI_MESSAGE : contains
    AI_MESSAGE ||--o{ AI_MESSAGE_PART : contains
```

## 2. 表清单（P0）

| 表 | 主要字段 | 说明 |
| --- | --- | --- |
| `sys_user` | `id, username, nickname, email, avatar, locale` | P0 单用户模式，字段已按多用户设计 |
| `sys_workspace` | `id, name, description, owner_id` | 业务隔离单位 |
| `sys_workspace_member` | `workspace_id, user_id, role` | 创建空间时写入 owner；团队邀请仍属后续阶段 |
| `ai_provider` | `id, name, protocol, base_url, builtin` | `protocol ∈ {openai, anthropic, gemini, mock}` |
| `ai_model` | `id, provider_id, model_code, display_name, category, context_window, capabilities` | `category ∈ {chat, image, video}`；`capabilities` 为 CSV |
| `ai_model_config` | `id, workspace_id, provider_id, model_id, model_code, display_name, category, base_url, api_key_ciphertext, api_key_hint, temperature, max_tokens, is_default, enabled` | 凭证与参数；默认按分类各自独立 |
| `ai_bot` | `id, workspace_id, name, avatar, description, system_prompt, model_config_id, image_model_config_id, video_model_config_id, temperature, max_tokens, welcome_message, allow_tools, tags` | Bot 可分别绑定对话 / 图像 / 视频模型 |
| `ai_conversation` | `id, workspace_id, bot_id, user_id, title, model_config_id, image_model_config_id, video_model_config_id, pinned, last_message_preview, last_message_at` | 会话可覆盖 Bot 的模型绑定 |
| `ai_message` | `id, conversation_id, parent_id, role, status, model_name, prompt_tokens, completion_tokens, total_tokens, error` | **无 content 字段** |
| `ai_message_part` | `id, message_id, part_type, content, metadata, sort_order` | `part_type ∈ {text, thinking, tool_call, tool_result, file, image, code}` |
| `ai_skill` | `id, name, description, icon, category, enabled` | P1 执行引擎的元数据载体 |
| `ai_run` | `id, conversation_id, message_id, status, cancel_requested` | 跨实例取消通道：`status ∈ {running, completed, cancelled, failed}`；任一实例写 `cancel_requested`，持有 run 的实例轮询后取消（见 `chat/runstore.go`） |

## 3. 为什么消息拆成 Message + Part

单一 `content` 字段无法表达：思考过程、工具调用与结果、附件、多模态内容、多段混合输出。拆开后：

- 追加写入为主、状态更新为辅（流式期间只更新 text part 的 `content`）。
- 新内容类型只需新增 `part_type`，前端按类型渲染，不动表结构。
- `parent_id` 已就位，为将来「消息分支 / 多版本回答」预留；P0 的重新生成采用删除旧回答、保持线性历史，避免分支树带来的复杂度。

## 4. 索引策略

| 索引 | 用途 |
| --- | --- |
| `ai_message(conversation_id, created_at asc)` | 消息按会话分页（游标 `before`），覆盖最常见的读取路径 |
| `ai_message(parent_id)` | 分支查询预留 |
| `ai_conversation(workspace_id)`, `(bot_id)` | 侧栏与 Bot 详情列表 |
| `ai_bot(workspace_id)` | Bot 列表 |
| `ai_model_config(workspace_id)` | 模型配置列表与默认模型解析 |
| `sys_user(username)` unique | 账号唯一 |

## 5. 状态机

```mermaid
stateDiagram-v2
    [*] --> streaming: 创建 assistant 消息
    streaming --> completed: provider done
    streaming --> failed: provider error
    streaming --> cancelled: POST /runs/:id/cancel 或客户端断开
    failed --> [*]
    cancelled --> [*]
    completed --> [*]
```

- `cancelled` 与 `failed` 都会保留已生成的部分内容，并记录 `error`（失败时）。
- 会话的 `last_message_preview` 在每次完成或取消后刷新，用于侧栏展示。

## 6. 迁移策略

当前阶段使用 Gorm `AutoMigrate`（源码即 schema，`internal/platform/database/database.go`），以便 P0 快速迭代。进入多人协作阶段后应切换为版本化 SQL 迁移（`migrations/` 目录已在结构规划中预留），并关闭自动迁移以避免线上隐式变更。
