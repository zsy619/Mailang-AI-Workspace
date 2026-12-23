# 麦浪 AI Workspace · 架构说明

## 1. 分层

```mermaid
flowchart TD
    A[Vue 3 SPA] -->|REST /api/v1| B[Go Hertz 路由层]
    A -->|POST + SSE| C[chat 编排模块]
    B --> D[模块 Service]
    C --> D
    D --> E[Gateway 注册表]
    E --> F[Mock Adapter]
    E --> G[OpenAI 兼容 Adapter]
    E --> H[Anthropic Adapter]
    D --> I[(PostgreSQL / SQLite)]
    D --> J[AES-GCM 解密 API Key]
```

- **transport**：`internal/router` 只做装配与中间件（CORS、Bearer 鉴权、健康检查）。
- **modules**：每个模块 `model.go`（Gorm 实体）、`service.go`（业务 + 仓储访问）、`handler.go`（HTTP 适配）、`dto.go`（若需要计算字段）。
- **platform**：`database`（连接 + 迁移 + 种子数据）、`security`（AES-GCM、密钥掩码）。

## 2. 模块依赖（单向，无循环）

```mermaid
flowchart LR
    chat --> conversation
    chat --> bot
    chat --> models
    chat --> gateway
    chat --> workspace
    conversation --> bot
    bot --> models
    bot -.Counter 接口.-> conversation
    workspace -.Counter 接口.-> bot
    workspace -.Counter 接口.-> conversation
    handler --> workspace
    handler --> identity
```

`bot.Service` 不 import `conversation`：统计会话数通过 `bot.Counter` 接口注入，由 `router.New` 二次装配完成。`workspace` 同样用 `Counter` 接口拿到 Bot / 会话数量，因此 `workspace` 不依赖任何业务模块。

## 3. AI Gateway

```mermaid
sequenceDiagram
    participant UI as 前端
    participant H as chat.Handler
    participant S as chat.Service
    participant C as conversation
    participant R as Registry
    participant P as Provider
    participant DB as 数据库

    UI->>H: POST /conversations/:id/messages/stream
    H->>S: Check()（校验会话/Bot/模型配置）
    H-->>UI: 200 text/event-stream
    S->>C: 写入 user message + assistant(streaming)
    S-->>UI: run_started / message_start
    S->>R: Get(protocol)
    R-->>S: Provider
    S->>P: ChatStream(ChatRequest)
    loop 每个增量
        P-->>S: content_delta
        S-->>UI: content_delta
    end
    P-->>S: usage + done
    S->>C: 落库内容/状态/token
    S-->>UI: usage / message_complete / done
```

关键约束：

- `ChatRequest` / `StreamEvent` / `ProviderConfig` 是唯一的跨模块契约，供应商差异在 Adapter 内部消化。
- `Provider` 必须发出且仅发出一个终止事件（`done` 或 `error`）。
- 取消通过 `runs` 注册表里的 `context.CancelFunc` 完成；SSE 写失败（客户端断开）同样触发取消，但消息状态记为 `cancelled` 而不是静默丢弃。
- 周期性（约 400ms）把已生成文本刷入 `ai_message_part`，进程异常时不会丢掉全部内容。

## 4. 错误处理

- 服务层只返回 `*apperr.Error`（带 HTTP status 与业务 code），HTTP 层通过 `response.Error` 统一映射。
- 流式接口在切换到 SSE **之前**做校验，因此「会话不存在 / 无可用模型」仍返回标准 JSON 4xx，而不是在一个 200 的流里塞错误。
- 生成过程中的供应商错误通过 `error` 事件下发，前端保留已接收文本并把消息标为 `failed`。

## 5. 前端状态分层

| 状态 | 归属 | 说明 |
| --- | --- | --- |
| 用户 / 当前空间 | `stores/session.ts` | 启动时一次 `/session` |
| 侧栏折叠、主题、数据版本号 | `stores/app.ts` | 主题写 localStorage，`bump()` 触发列表刷新 |
| 会话消息与流式状态 | `features/chat/composables/useChat.ts` | 单一状态机，索引式变更保证响应性 |
| 服务端列表数据 | 各 view 局部 ref + `app.revision` 监听 | 避免过度全局化 |

SSE 用 `fetch` + `ReadableStream` 手写解析（`lib/sse.ts`），因为契约要求 POST 携带 JSON body，原生 `EventSource` 无法发送请求体。

## 6. 安全边界

- API Key：AES-GCM 加密入库；DTO 只返回 `api_key_set` 与掩码；`PUT` 时空 `api_key` 表示保留原值。
- 数据隔离：所有业务表带 `workspace_id`，Service 层强制按 workspace 过滤。
- 可选鉴权：设置 `MAILANG_AUTH_TOKEN` 后，除 `/healthz` 外全部要求 Bearer。
- 不信任模型输出：Markdown 渲染关闭 `html`，链接强制 `target="_blank" rel="noopener noreferrer"`。
- P0 不执行任何模型生成的代码或命令；工具执行属于 P1/P2，必须在受限环境运行。

## 7. 可用性与韧性约束（P0 批次新增）

| 约束 | 实现 | 说明 |
| --- | --- | --- |
| 事件不丢失 | `gateway.emit(ctx, ch, ev)` | 阻塞发送；只有消费方离开（ctx 结束）才返回 false，生产者据此退出。禁止再写 `select { default: }` 式发送 |
| 上游空闲超时 | `gateway/idle.go` `idleGuard` | 默认 90s 无新字节即关闭响应体并报「模型响应超时」；连接 10s、响应头 30s |
| 上下文预算 | `chat.TokenBudget` + `chat.TrimHistory` | 取模型窗口的 60% 减去输出预留；从最新往回装，永远保留当前提问 |
| 消息状态对账 | `database.ReconcileInterrupted` | 启动时把超过 2 分钟的 `streaming/pending` 置为 `failed`，避免僵尸消息污染 prompt |
| Bot 生命周期 | `ai_bot.deleted_at` + 会话快照 | 删除 Bot 不动历史；会话 DTO 优先活体 Bot，其次创建时快照，最后占位「已删除的 Bot」 |
| 进程退出 | `app.Run` 中的 signal → `Shutdown(20s)` | 滚动发布时等待在途 SSE 与落库，而不是硬切 |

参数优先级：`max_tokens` 以模型配置为准（预算），`temperature` 以 Bot 为准（人格），Bot 为 0 时回落到配置值。
