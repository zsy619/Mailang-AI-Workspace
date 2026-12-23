# 麦浪 AI Workspace · API 契约 (v1)

> 前后端唯一事实来源。任何一方改动接口，必须先改本文件。
> Base URL: `http://localhost:8787/api/v1`（前端开发态通过 Vite proxy 转发 `/api`）

## 0. 通用约定

### 0.1 响应包络

成功：

```json
{ "code": 0, "message": "ok", "data": <payload> }
```

失败（HTTP 状态码同时置为 4xx/5xx）：

```json
{ "code": 40401, "message": "bot not found", "data": null }
```

错误码段位：`400xx` 参数错误，`401xx` 未认证，`404xx` 不存在，`409xx` 冲突，`500xx` 服务端错误。

### 0.2 认证

P0 为单用户工作台模式。若服务端设置了环境变量 `MAILANG_AUTH_TOKEN`，则所有 `/api/v1/*`（除 `/healthz`）必须携带：

```
Authorization: Bearer <MAILANG_AUTH_TOKEN>
```

未设置时接口开放（本地开发/演示）。前端统一在 `lib/http.ts` 注入 token（来自 `localStorage.mailang_token`）。

当前工作空间通过请求头选择：

```
X-Workspace-Id: <workspace uuid>
```

未携带时回落到最早创建的空间。`GET /bots`、`GET /conversations` 也可用查询参数 `workspace_id` 查看指定空间的资源；读写单个 Bot / 会话时必须属于当前空间，否则返回 404。

### 0.3 其它

- 时间：RFC3339 UTC 字符串，如 `2026-12-22T09:30:00Z`
- 主键：UUID v4 字符串
- 分页：游标式，`limit` + `cursor`（cursor 为不透明字符串）
- `avatar` 字段：URL（`http://`、`https://`、`data:`）或 1–2 个字符/emoji。前端判断前缀决定渲染 `<img>` 还是文本。

---

## 1. 系统

### GET /healthz

```json
{ "status": "ok", "version": "0.1.0", "driver": "sqlite", "time": "2026-12-22T09:30:00Z" }
```

### GET /session

启动时调用一次，返回当前用户与当前工作空间（由 `X-Workspace-Id` 决定）。

```json
{
  "user": {
    "id": "uuid", "username": "mailang", "nickname": "麦浪用户",
    "email": "hello@mailang.ai", "avatar": "麦", "locale": "zh-CN",
    "created_at": "2026-12-22T09:30:00Z"
  },
  "workspace": {
    "id": "uuid", "name": "我的空间", "description": "个人工作空间",
    "owner_id": "uuid", "bot_count": 3, "conversation_count": 12,
    "created_at": "2026-12-22T09:30:00Z"
  }
}
```

---

## 2. 用户 / 空间

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/me` | 当前用户 |
| PATCH | `/me` | 修改 `nickname` / `avatar` / `locale` |
| GET | `/workspaces` | 空间列表 |
| POST | `/workspaces` | `{name, description}`，创建者成为 owner，并写入演示模型配置 |
| GET | `/workspaces/:id` 或 `/spaces/:id` | 空间详情（含统计与成员） |
| PATCH | `/workspaces/:id` 或 `/spaces/:id` | `{name?, description?}` |
| DELETE | `/workspaces/:id` 或 `/spaces/:id` | 删除空间及其 Bot、会话、消息、模型配置；至少保留一个空间 |

---

## 3. 模型与供应商

### Provider

```json
{ "id": "uuid", "name": "DeepSeek", "protocol": "openai", "base_url": "https://api.deepseek.com/v1", "description": "深度求索", "builtin": true }
```

`protocol` 取值：`openai` | `anthropic` | `gemini` | `mock`

### Model

```json
{
  "id": "uuid", "provider_id": "uuid", "provider_name": "DeepSeek",
  "model_code": "deepseek-chat", "display_name": "DeepSeek V3.2",
  "context_window": 128000, "category": "chat",
  "capabilities": { "streaming": true, "vision": false, "tool_calling": true, "reasoning": false, "embedding": false }
}
```

`category` 取值：`chat`（界面称「模型」）| `image` | `video`

### ModelConfig（workspace 级，API Key 密文存储）

```json
{
  "id": "uuid", "workspace_id": "uuid",
  "provider_id": "uuid", "provider_name": "OpenAI 兼容", "protocol": "openai",
  "model_id": "uuid", "model_code": "gpt-4o-mini", "display_name": "GPT-4o mini",
  "category": "chat",
  "base_url": "https://api.openai.com/v1",
  "api_key_set": true, "api_key_hint": "sk-…9f2a",
  "temperature": 0.7, "max_tokens": 4096,
  "is_default": true, "enabled": true,
  "capabilities": { "streaming": true, "vision": true, "tool_calling": true, "reasoning": false, "embedding": false },
  "created_at": "2026-12-22T09:30:00Z"
}
```

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/providers` | 供应商列表 |
| POST | `/providers` | `{name, protocol, base_url, description}`，不可创建 mock |
| PUT | `/providers/:id` | 更新供应商；内置供应商不可改 protocol |
| DELETE | `/providers/:id` | 删除自定义供应商；仍有配置时拒绝 |
| GET | `/models?provider_id=&category=` | 模型列表，可按分类过滤 |
| GET | `/model-configs` | 当前空间模型配置 |
| POST | `/model-configs` | `{provider_id, model_code, display_name, category, base_url, api_key, temperature, max_tokens, is_default, enabled}` |
| PUT | `/model-configs/:id` | 同上；`api_key` 缺省或空字符串表示保留原密钥 |
| DELETE | `/model-configs/:id` | 删除配置 |
| POST | `/model-configs/:id/test` | 测试连通性 → `{ok, latency_ms, message}` |

---

## 4. Bot

```json
{
  "id": "uuid", "workspace_id": "uuid",
  "name": "技术分析专家", "avatar": "🧠", "description": "擅长代码审查与架构评估",
  "system_prompt": "你是一位资深软件架构师…",
  "model_config_id": "uuid", "model_display_name": "DeepSeek V3.2",
  "image_model_config_id": "uuid", "image_model_display_name": "麦浪演示图像",
  "video_model_config_id": "uuid", "video_model_display_name": "麦浪演示视频",
  "temperature": 0.7, "max_tokens": 4096,
  "welcome_message": "你好，我是技术分析专家，请把代码或方案发给我。",
  "allow_tools": false, "tags": ["研发", "架构"],
  "conversation_count": 5,
  "created_at": "2026-12-22T09:30:00Z", "updated_at": "2026-12-22T09:30:00Z"
}
```

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/bots?q=&limit=&cursor=&workspace_id=` | 列表，按 updated_at 倒序；默认当前空间 |
| POST | `/bots` | 创建（name 必填；`model_config_id` 缺省用默认对话模型，可同时绑定图像/视频模型） |
| GET | `/bots/:id` | 详情 |
| PUT | `/bots/:id` | 全量更新 |
| DELETE | `/bots/:id` | 删除（软删除，会话保留） |

---

## 5. 联系人

### GET /contacts

```json
[
  { "id": "uuid", "kind": "bot", "name": "技术分析专家", "avatar": "🧠", "status": "online", "subtitle": "DeepSeek V3.2", "bot_id": "uuid" },
  { "id": "uuid", "kind": "user", "name": "麦浪用户", "avatar": "麦", "status": "online", "subtitle": "空间所有者", "bot_id": null }
]
```

---

## 6. 会话

```json
{
  "id": "uuid", "workspace_id": "uuid",
  "bot_id": "uuid", "bot_name": "技术分析专家", "bot_avatar": "🧠",
  "user_id": "uuid", "title": "帮我评估这个架构",
  "model_config_id": "uuid", "image_model_config_id": "uuid", "video_model_config_id": "uuid",
  "pinned": false, "message_count": 6,
  "last_message_preview": "整体上模块边界是清晰的…",
  "last_message_at": "2026-12-22T09:35:00Z",
  "created_at": "2026-12-22T09:30:00Z", "updated_at": "2026-12-22T09:35:00Z"
}
```

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/conversations?bot_id=&q=&limit=&cursor=` | `{items, next_cursor}` |
| POST | `/conversations` | `{bot_id, title?}`，title 缺省为「新对话」；模型绑定从 Bot 继承 |
| GET | `/conversations/:id` | 详情 |
| PATCH | `/conversations/:id` | `{title?, pinned?, model_config_id?, image_model_config_id?, video_model_config_id?}` |
| DELETE | `/conversations/:id` | 删除（级联消息） |

---

## 7. 消息

```json
{
  "id": "uuid", "conversation_id": "uuid", "parent_id": null,
  "role": "assistant", "status": "completed",
  "model_name": "DeepSeek V3.2",
  "token_usage": { "prompt_tokens": 120, "completion_tokens": 340, "total_tokens": 460 },
  "error": null,
  "parts": [
    { "id": "uuid", "message_id": "uuid", "part_type": "text", "content": "整体上…", "metadata": {}, "sort_order": 0 }
  ],
  "created_at": "2026-12-22T09:35:00Z"
}
```

- `role`: `user` | `assistant` | `system`
- `status`: `pending` | `streaming` | `completed` | `failed` | `cancelled`
- `part_type`: `text` | `thinking` | `tool_call` | `tool_result` | `file` | `image` | `code`

### GET /conversations/:id/messages?limit=50&before=<message_id>

```json
{ "items": [<Message>, ...], "has_more": false }
```

按 `created_at` 升序返回（UI 直接顺序渲染）。`before` 用于向上翻页。

---

## 8. 对话（核心）

### POST /conversations/:id/messages/stream

SSE，`Accept: text/event-stream`。请求体：

```json
{ "content": "帮我看看这段代码", "model_config_id": "uuid|null", "regenerate_message_id": "uuid|null" }
```

- `content`：`regenerate_message_id` 非空时可省略（服务端复用该 assistant 消息的上一条 user 消息）
- `model_config_id`：临时切换对话模型；空则用会话绑定、再 Bot 绑定、再空间默认「模型」分类配置。图像/视频配置不能用于对话流
- 服务端立即返回 `200` + `text/event-stream`，随后推送事件

**事件序列（固定顺序）**

```
event: run_started
data: {"run_id":"uuid","conversation_id":"uuid","user_message":<Message>,"assistant_message":<Message>}

event: message_start
data: {"message_id":"uuid","run_id":"uuid"}

event: content_delta
data: {"message_id":"uuid","text":"整体"}

event: thinking_delta
data: {"message_id":"uuid","text":"先看依赖方向"}

event: usage
data: {"message_id":"uuid","prompt_tokens":120,"completion_tokens":340,"total_tokens":460}

event: message_complete
data: {"message_id":"uuid","status":"completed","token_usage":{"prompt_tokens":120,"completion_tokens":340,"total_tokens":460}}

event: done
data: {}
```

失败时：先 `event: error` + `{"code":"provider_error","message":"…"}`，再 `message_complete`（`status: "failed"`），最后 `done`。
被取消时：`message_complete` 的 `status` 为 `cancelled`。

前端必须在收到 `error` 时保留已流式接收的文本，并把消息状态标为失败/取消。

### 非流式（调试用）

`POST /conversations/:id/messages`，请求体同上，返回：

```json
{ "user_message": <Message>, "assistant_message": <Message> }
```

### POST /runs/:id/cancel

```json
{ "cancelled": true }
```

取消由独立接口处理；前端关闭连接不视为取消。

---

## 9. Skills

`GET /skills` →

```json
[{ "id": "uuid", "name": "代码分析", "description": "静态审查代码质量", "icon": "code", "category": "研发", "enabled": true }]
```

P1 预留：`GET /bots/:id/skills`、`PUT /bots/:id/skills`。

---

## 10. 种子数据（服务端首次启动自动写入）

- 1 个用户 `麦浪用户` + 1 个空间 `我的空间`
- 4 个 Provider：`Mock 演示`(mock) / `OpenAI 兼容`(openai) / `DeepSeek`(openai) / `Anthropic`(anthropic)
- 每个 Provider 若干 Model
- 1 个默认 ModelConfig（指向 Mock，`api_key_set: false`），保证零配置即可聊天
- 3 个示例 Bot（技术分析专家 / 产品策略顾问 / 文案润色师）
- 6 个 Skill 元数据
