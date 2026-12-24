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

错误码段位：`400xx` 参数错误，`401xx` 未认证，`403xx` 无权限，`404xx` 不存在，`409xx` 冲突，`500xx` 服务端错误。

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

**成员归属校验（2026-12-23 起）**：请求头里的 `X-Workspace-Id` 只能切到请求者**有权访问**的空间。
判定依据：`sys_workspace.owner_id` 等于当前用户，或 `sys_workspace_member` 里存在该用户的成员行。
两者都不满足时，所有空间相关的接口返回：

```json
{ "code": 40301, "message": "无权访问该工作空间", "data": null }
```

`GET /workspaces` 只返回请求者可访问的空间。
详见 `workspace-member-check-delivery.md`。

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
| PUT | `/bots/:id` | **部分更新**（见下） |
| DELETE | `/bots/:id` | 删除（硬删除，会话保留 bot_name/avatar 快照） |

### PUT /bots/:id · 部分更新语义

字符串字段一律采用「**未传 = 不动，显式传空串 = 清空**」：

| 请求体 | 效果 |
| --- | --- |
| `{"name": "新名字"}` | 只改名字，其余字段原封不动 |
| `{"description": ""}` | 显式清空简介 |
| `{"description": null}` | 视为未传，不动 |
| `{}` | 无变化（不报错，也不产生新版本） |

- `name` 在 `PUT` 里**不是必填**（它只在 `POST` 时必填）。
- `model_config_id` 传空串表示「使用空间默认模型」，会解析成该空间的默认 chat 配置。
- `tags` 传空数组表示清空标签；不传（`null`）表示不动。

> **历史行为**：2026-12-23 之前，这个接口是全量覆盖语义——
> 只传 `name` 会把 `description` / `system_prompt` / `welcome_message` / `tags` 全部清空。
> 该问题曾造成一次真实数据丢失（靠 Bot 版本化回滚救回），现已改为部分更新。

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

## 8.5 附件

图片附件：文件落磁盘（`MAILANG_UPLOAD_DIR`），数据库只存元数据。

### 8.5.1 上传

`POST /attachments` → **multipart**，字段名 `file`（201）

```json
{ "id": "uuid", "filename": "photo.png", "mime": "image/png",
  "size_bytes": 139, "width": 60, "height": 60,
  "url": "/api/v1/attachments/uuid", "sha256": "...", "created_at": "..." }
```

- 只接受 `image/png` / `image/jpeg` / `image/gif` / `image/webp`
- 单张 ≤ 5MB；MIME **靠字节嗅探**判定，不信任客户端声明
- 该端点请求体上限 8MB；其余端点仍是 1MB

**服务端缩放**（长边 > 1568px 或字节 > 1MB 时）：

- 像素超限 → 降分辨率到长边 1568（CatmullRom 下采样）
- 只有字节超 → JPEG/WebP 降质量重编码；PNG/GIF 原样保留
- 照片存成 PNG 且缩后仍 > 1MB、无 alpha → 兜底转 JPEG
- 动画 GIF 完全不处理（缩了会丢帧）

响应里会带这两组字段，便于 UI 说明「已压缩」：

```json
{ "width": 1568, "height": 1045,
  "resized": true, "original_width": 3000, "original_height": 2000 }
```

未缩放时 `resized: false`，`original_*` 与 `width/height` 相同。

### 8.5.2 读取

`GET /attachments/:id` → 文件本体（`Content-Type` 用库里的嗅探结果）。
跨工作空间返回 404。文件缺失也返回 404（不是 500）。

### 8.5.3 带图片对话

`POST /conversations/:id/messages/stream` 的 body 增加可选字段：

```json
{ "content": "这张图是什么颜色？", "attachment_ids": ["uuid1", "uuid2"] }
```

- 最多 4 张
- `content` 可以为空（只发图片是合法消息）
- **模型必须支持视觉**：`attachment_ids` 非空时校验 `ai_model.capabilities` 里的 `vision`，
  不支持则返回 400（在 SSE 开流之前，所以是正常的 JSON 错误）：

  ```json
  { "code": 40001,
    "message": "模型「Qwen Plus（DashScope）」不支持读图。请换一个支持视觉的模型（模型设置里带「视觉」标记的那些），或去掉图片后再发送。" }
  ```

消息写入后，`parts` 里会多出 `part_type=image` 的项，**`content` 就是附件 id**。

### 8.5.4 与模型的对应关系

| 协议 | 图片形态 |
| --- | --- |
| OpenAI 兼容 | `content` 升级为 `[{type:text},{type:image_url,image_url:{url:"data:..."}}]`；**纯文本仍发字符串** |
| Anthropic | `{type:image, source:{type:base64, media_type, data}}`，放在文本 block **之前**；只接受 base64 |
| Mock | 文本里注明 `[收到 N 张图片]` |

## 9. Skills

### 9.1 列表与详情

`GET /skills` → 当前工作空间的 Skill 列表

```json
[{ "id": "uuid", "workspace_id": "uuid", "name": "代码分析", "description": "静态审查代码质量",
   "icon": "code", "category": "研发", "kind": "prompt", "instruction": "审查代码时…",
   "tool_name": "", "enabled": true, "builtin": true }]
```

- `kind`：`prompt`（注入系统提示词）/ `tool`（暴露一个只读工具）
- `builtin`：`true` 表示内置 Skill，可改不可删

`GET /skills/:id` → 单个 Skill，跨工作空间访问返回 404。

### 9.2 创建 / 更新 / 删除

`POST /skills` → 创建（201）

```json
{ "name": "竞品调研", "description": "…", "icon": "search", "category": "产品",
  "kind": "prompt", "instruction": "按功能、定价、用户、差异化对比", "enabled": true }
```

校验规则：

- `name` 必填，≤ 64 字
- `kind=prompt` 时 `instruction` 必填
- `kind=tool` 时 `tool_name` 必填，且必须在工具注册表内（`GET /tools`）
- `enabled` 缺省为 `true`

`PUT /skills/:id` → 更新。字段「传了就改」；`enabled` 用指针区分「没传」与「显式 false」。

`DELETE /skills/:id` → **软删除**，Skill 进入回收站（见 9.3）。内置 Skill 返回 400。

### 9.3 回收站

Skill 的删除是**两步**的：先软删除（可恢复），再彻底删除（不可恢复）。
与会话回收站同一套路。

| 接口 | 作用 |
| --- | --- |
| `GET /skills/deleted?limit=30` | 列出回收站（最新删除在前）。条目带 `deleted_at` |
| `POST /skills/:id/restore` | 从回收站恢复。**Bot 绑定原样回来** |
| `DELETE /skills/:id/purge` | 彻底删除。仅对已在回收站的 Skill 有效，否则 409 |
| `DELETE /skills/deleted` | 清空回收站，返回 `{ "purged": 12 }` |

设计要点：

- **软删除保留 Bot 绑定**。恢复后一切如初，用户不用挨个 Bot 重新勾选；
  但回收站里的 Skill **不会被注入系统提示词**（`BoundToBot` 过滤 `deleted_at IS NOT NULL`）。
- **彻底删除要求先软删除过**。没删过就 purge 返回 409，避免一步直删无法防手滑。
- 内置 Skill 不可删除（400），但可以停用。
- 跨工作空间操作一律 404。

### 9.4 Bot 绑定

`GET /bots/:id/skills` → `{ "skill_ids": ["uuid"] }`

`PUT /bots/:id/skills` → body `{ "skill_ids": ["uuid"] }`，整体覆盖。只能绑定同工作空间的 Skill。

### 9.5 工具清单

`GET /tools` → `{ "items": [{ "name": "list_bots", "description": "…", "parameters": {} }] }`

供「工具型 Skill」下拉使用。工具全部为只读查询。

---

## 10. Bot 版本历史

Bot 的配置（尤其是 system_prompt）改坏了要能退回去。每次保存 Bot 或调整
Skill 绑定都会自动生成一个版本快照。

### 10.1 版本列表

`GET /bots/:id/revisions` →

```json
{ "items": [{ "id": "uuid", "bot_id": "uuid", "version": 2,
  "summary": "修改了 系统提示词", "changed": ["系统提示词"],
  "created_by": "", "created_at": "2026-12-23T09:30:40Z",
  "skill_count": 1, "current": true }] }
```

- 按版本号降序（最新在前）
- `changed` 是这次变更涉及的字段中文名（与上一版对比）
- `current` 为 true 表示这条就是当前生效的配置

### 10.2 版本详情

`GET /bots/:id/revisions/:version` → 列表项 + 完整 `payload`：

```json
{ "id": "uuid", "version": 2, "summary": "…", "changed": [...],
  "payload": { "name": "技术分析专家", "system_prompt": "…",
               "model_config_id": "uuid", "temperature": 0.7, "max_tokens": 4096,
               "allow_tools": false, "require_review": false,
               "tags": ["技术"], "skill_ids": ["uuid"] } }
```

### 10.3 回滚

`POST /bots/:id/revisions/:version/restore` → 回滚后的 Bot DTO。

回滚会把快照里的配置（包括 Skill 绑定）写回 Bot，并**生成一个新版本**
（摘要为「回滚到 vN」），所以回滚本身也可以再退回去。

已被删除的 Skill 不会被绑回；已删除或禁用的模型配置会保留当前值，不阻断回滚。

## 11. 种子数据（服务端首次启动自动写入）

- 1 个用户 `麦浪用户` + 1 个空间 `我的空间`
- 4 个 Provider：`Mock 演示`(mock) / `OpenAI 兼容`(openai) / `DeepSeek`(openai) / `Anthropic`(anthropic)
- 每个 Provider 若干 Model
- 1 个默认 ModelConfig（指向 Mock，`api_key_set: false`），保证零配置即可聊天
- 3 个示例 Bot（技术分析专家 / 产品策略顾问 / 文案润色师）
- 6 个 Skill 元数据（`builtin: true`，属于默认工作空间）

---

## 12. 维护与巡检

### 12.1 孤儿行巡检

`GET /maintenance/orphans` → 扫描全库，找出指向**已不存在对象**的行。

```json
{
  "items": [
    { "table": "ai_bot", "desc": "Bot 指向的工作空间不存在", "count": 1,
      "query": "SELECT COUNT(*) FROM ai_bot b WHERE …" }
  ],
  "total": 1,
  "clean": false
}
```

**只读**：不做任何删除。巡检不只告诉你「有问题」，
还给出可复现的 SQL（`query` 字段）供人工核对。

覆盖的关联：`ai_bot` / `ai_conversation` / `ai_message` / `ai_message_part` /
`ai_run` / `ai_skill` / `ai_bot_skill` / `ai_bot_revision` / `ai_model_config`。

可选表缺失时自动跳过（老部署可能没有 `ai_skill` 等表），
不能因为一张表不存在就让整个巡检失败。

### 12.2 孤儿行清理

`POST /maintenance/orphans/cleanup` → 清理孤儿行。**默认试运行**，
加 `?confirm=1` 才真的删除。

```json
{
  "items": [
    { "table": "ai_bot_skill", "desc": "绑定指向的 Bot 或 Skill 不存在（或它们即将被清理）", "count": 1 }
  ],
  "total": 1,
  "dry_run": true
}
```

判定是**传递闭包**：父行会被删时，指向它的子行也算孤儿。
否则删掉父行会把子行变成新孤儿——清理完还是脏的。

### 12.3 清洁任务统计与执行

- `GET /maintenance/stats` → `{ "stats": {…}, "retention_days": 30 }`（只统计）
- `POST /maintenance/cleanup?confirm=1` → 实际执行；不加 `confirm=1` 时是 dry-run

保留期由 `MAILANG_TRASH_RETENTION_DAYS` 控制（默认 30 天，设为 0 关闭）。
**会话回收站与 Skill 回收站共用同一个保留期**。

### 12.4 备份加密、归档与恢复

备份产物有两种形态，**恢复入口同一个**（识别靠内容，不靠扩展名）：

| 形态 | 内容 | 何时产生 |
| --- | --- | --- |
| `mailang-<stamp>.db`（可加 `.enc`） | 只有数据库 | 未配置附件目录时 |
| `mailang-<stamp>.tar.gz`（可加 `.enc`） | 数据库 + `uploads/` | 配置了附件目录时（**生产默认**） |

**为什么要有归档**：附件（图片）不在数据库里。
只备份 `.db` 会让恢复后的历史消息里图片全部 404——
「备份成功但丢了一半数据」是最难发现的失败。

`POST /maintenance/restore` 的响应会报告：

```json
{ "archived": true, "restored_uploads": 12, "verified": true }
```

- `archived`：源备份是不是归档（按 **gzip 魔数**判定，不看扩展名）
- `restored_uploads`：解出的附件文件数（纯库备份时为 0）

解包时拒绝任何含 `..` 的路径（防 zip-slip），
未知成员忽略（向前兼容）。


备份文件默认**加密**（`MAILANG_BACKUP_PASSPHRASE` 配了口令时）。
格式是分块 AES-GCM，识别靠文件头 magic（`MLBKv1`），不靠扩展名。

- `GET /maintenance/backups` → 备份列表，标明每个文件是否加密
- `POST /maintenance/restore` → body `{ "source": "...", "target": "..." }`，
  解密到 `target` 并做完整性校验。

**刻意不覆盖正在使用的库**——覆盖必须停服务，那是 `scripts/restore.sh` 的事。

加密格式只有一处实现（`internal/platform/security/filecipher.go`），
shell 脚本通过 `mailang-server crypt` 子命令调用，不另写一份。

### 12.5 前端入口

以上接口在前端有对应的 UI：**设置 → 个人设置 → 能力配置 → 数据维护**
（路由 `/settings/maintenance`）。

页面分三个区块：孤儿行巡检、定时清洁任务（只读展示 janitor 会处理多少数据）、手动备份。
清理与备份都是不可逆操作，UI 上走「试运行 → 确认」两步。

---
