# 麦浪 AI Workspace · 优化清单（唯一版）

> 本文件由两份各 100 条的清单**合并去重**而来：保留 `A-01 / B-01 / C-01` 的分区编号（可读性更好），
> 把另一份按 01–100 顺序编号的条目并入对应分区，重号条目只保留一条并注明来源。
> **去重后共 132 条**（原始 200 条中重叠 68 条），其中 **已修 25 条**。
>
> **最后核对：2026-12-24**。此后交付了 6 轮（成员校验、Skill 回收站、
> 保留期清理、局部更新、孤儿清理 + UI、备份加密），
> 逐条核实后新增勾选 A-14、C-05 两条。
>
> 编号规则：分区字母 + 两位序号。新增条目不重排旧号，避免历史引用失效。
> severity：**P0** 正确性·安全·丢数据 / **P1** 性能·体验 / **P2** 工程化·规范。
> 勾选只代表**代码里已落地**，不代表「计划做」。

**代码快照**：`mailang-server/internal` + `mailang-web/src` 约 9.6k 行。

---

## A. 正确性与数据一致性（19）

- [x] **A-01 · P0** 会话列表 N+1 —— 原 `conversation/service.go` 每行额外 `bots.Get` + `COUNT`。✅ 已改为 `GetMany` 批量取 Bot + `messageCounts` 一次 `GROUP BY`（`conversation/service.go:183`）。
- [x] **A-02 · P0** Bot 列表 N+1 —— 原 `bot/service.go` `toDTO` 每 Bot 查 `GetConfig` + `CountByBot`。✅ 已改为 `DisplayNames` 批量 + `CountsByBot` 聚合（`bot/service.go:187`）。
- [x] **A-03 · P1** 工作空间统计 N+1 —— 原 `ToDTO` 每个空间 3 次 COUNT（Bot / 会话 / 成员），`/workspaces` 列表页 N 个空间即 3N 次。✅ 新增 `ToDTOs` 批量富化：三项计数各用一条 `GROUP BY`（`workspace/service.go`、`bot.CountsByWorkspace`、`conversation.CountsByWorkspace`）。回归：`workspace/counts_test.go` 断言批量结果与逐个查询完全一致。
- [x] **A-04 · P0** Bot 是硬删除 —— 原 `bot/service.go:215` 直接 `Delete`，历史会话 `bot_name/avatar` 立刻变空，与契约「软删除」不符。✅ 已加 `gorm.DeletedAt`，并在会话创建时写入 `BotName/BotAvatar` 快照。
- [x] **A-05 · P0** 历史把 `streaming` 也喂给模型 —— 崩溃残留的半截回答会被当上下文。✅ `History` 只取 `completed`。
- [x] **A-06 · P0** 崩溃后消息永久 `streaming` —— ✅ 启动对账 `database.ReconcileInterrupted`（超时置 `failed`）。
- [ ] **A-07 · P1** 重新生成直接删旧消息 —— `chat/service.go` regenerate 分支 `DeleteMessage`；丢审计、无法对比多版本，建议 `superseded` 状态 + `parent_id` 分支。
- [ ] **A-08 · P1** 默认模型只能「转移」不能「取消」 —— `IsDefault` 只在 true 时清空其它；删掉默认配置后前端出现「无默认」，`Resolve` 靠兜底顺序，行为与 UI 不一致。
- [x] **A-09 · P1** 更新配置静默忽略 `provider_id` —— 前端对话框里供应商可改但后端不处理。✅ 已支持切换：重新解析模型、跟随后端 BaseURL（`models/service.go:424`）。
- [ ] **A-10 · P1** `part.metadata` 永远返回 `null` —— `partsOf` 没解析 `Metadata` 列；tool_call/附件的元数据会被丢掉。
- [ ] **A-11 · P1** 消息分页只用 `created_at` —— 同毫秒（批量导入）会漏或重；用 `(created_at, id)` 复合游标 + 复合索引（原 08 并入本条）。
- [ ] **A-12 · P2** 删除会话用子查询删 part —— `Where("message_id IN (?)", 子查询)` 在 SQLite 上等价全表扫，先取 id 列表再批量删更稳。
- [ ] **A-13 · P2** 自动标题噪声大 —— 取首条前 24 字可能截在反引号/围栏中间；复用 `PlainPreview` 并避开代码围栏。
- [x] **A-14 · P2** 无回收站 —— 会话/消息删除即永久（Bot 已软删除，其余未跟进）；建议 `deleted_at` + 30 天清理任务（原 02 并入本条）。 ✅ 已交付：会话软删除 + 回收站 + 恢复 + 彻底删除 + 清空（`conversation/service.go`，迁移 4）；Skill 回收站也已交付（迁移 12）。
- [ ] **A-15 · P1** 缺唯一约束 —— Bot 可同名；同一 `(provider_id, model_code)` 可建多份配置，只能靠 UI 引导。（原 06）
- [ ] **A-16 · P2** 种子数据判定过窄 —— 用固定 UUID 且只看 `sys_user` 数量；删光 Bot 后重启不会重建演示数据。 ✅ 部分修复：迁移 11 给全新库的种子 Bot 补拍 v1 快照（`seed_revision.go`），且演示数据按 `sys_user` 计数只写一次。**但「删光 Bot 后重启不重建」这一点仍未改**（这是刻意的：不该把用户删掉的演示数据变回来）。（原 10）
- [ ] **A-17 · P1** 每条消息两次会话写 —— `TouchConversation` 内部先 `Get` 再 `Updates`；合并为单条 `UPDATE ... RETURNING`。（原 18）
- [x] **A-18 · P1** 重新生成未校验归属 —— 原实现按 id 在最近 200 条里找，找到就删，不校验角色。✅ 三重校验：`GetMessage(convID, id)` 限定会话、角色必须是 `assistant`、且必须是末尾消息；`DeleteMessage` 的 WHERE 也带上 `conversation_id`。回归：`chat/regenerate_test.go` 四个用例（拒 user 消息 / 拒跨会话 / 拒非末尾 / 正常替换）。
- [ ] **A-19 · P2** thinking part 顺序失真 —— 固定 `sort_order = -1` 且只在首个 `thinking_delta` 建 part；模型先出正文再出思考时，数据顺序与到达顺序不符。（原 34）

## B. 并发 · 流式 · SSE（15）

- [x] **B-01 · P0** 满缓冲静默丢事件 —— 原 `send()` 走 `default:` 丢弃，慢客户端会**丢字**。✅ 改为 `gateway.emit()`：阻塞发送 + `ctx.Done()` 退出（`gateway/types.go:61`）。
- [ ] **B-02 · P1** SSE 无心跳 —— 长思考（无 delta）时反代/浏览器可能超时断流；每 15s `: ping`。（原 14）
- [ ] **B-03 · P1** 无断线续传 —— 未发 `id:`，不支持 `Last-Event-ID`；刷新/切网即丢整段回答（现靠落库兜底，但体验断档）。
- [x] **B-04 · P0** 取消注册表在进程内存 —— 原 `chat/service.go` `runs map`；多副本时 cancel 打到别的实例就 404。✅ 已加 `ai_run` 表作为跨实例取消通道：`POST /runs/:id/cancel` 只写 `cancel_requested`，持有该 run 的实例每 300ms 轮询并取消（`chat/runstore.go`、`chat/runcancel.go`）。延迟上限 300ms；如后续需要更低延迟或高并发轮询压力大，再把 `RunStore` 换成 Redis 实现即可，调用方不变。
- [ ] **B-05 · P1** 取消后仍继续收尾 —— cancel 后循环里还会 `emit("usage")` / `emit("message_complete")`；应检测 `ctx.Err()` 提前 return，避免无谓写。
- [ ] **B-06 · P1** 客户端无看门狗 —— `lib/sse.ts` 没有超时；上游卡住时 UI 永久「生成中」。加 90s 无数据即判失败。
- [ ] **B-07 · P1** 离开页面不取消 run —— `ChatView` 卸载未调用 `cancelRun`，后台继续烧 token。
- [ ] **B-08 · P1** 重新生成先本地删消息 —— `useChat.regenerate` 先 `splice` 再请求；服务端失败时本地答案凭空消失，应等 `run_started` 再替换。
- [ ] **B-09 · P1** 每轮结束全量 refetch —— 多一次 `GET /messages` 并重建列表（有闪烁与滚动风险）；改为按 `message_complete` 局部对齐（原 61 并入本条）。
- [ ] **B-10 · P2** SSE 解析无上限 —— `lib/sse.ts` 缓冲缺 `\n\n` 时无限增长；加 1MB 上限并重置。
- [ ] **B-11 · P2** 无输出上限 —— 单次生成不限字节/时长，异常模型会写爆；加 `max_tokens` 之外的硬上限（原 38 并入本条）。
- [ ] **B-12 · P1** 无并发闸门 —— 同 workspace 可无限开 run，直接顶到供应商限额；加信号量（如 3/workspace）+ 排队。
- [ ] **B-13 · P2** 落库节流固定 400ms —— 长回答只靠最终写；进程被 kill 时丢尾部。改为按字节阈值（如 8KB）也刷（原 33 并入本条）。
- [ ] **B-14 · P2** 无幂等 —— 双击/网络重试会发两条用户消息；加 `Idempotency-Key` 或客户端发送锁。
- [ ] **B-15 · P2** mock provider 速度不可配 —— 固定「3 字符 / 14ms」，一次测试 3–4 秒拖慢 CI。（原 36）

## C. AI Gateway 与供应商适配（13）

- [ ] **C-01 · P0** 无重试/退避 —— 429、5xx 直接失败；按 `Retry-After` 退避重试 2 次。（原 29）
- [ ] **C-02 · P1** 无故障切换 —— 主供应商挂了不会落到备用配置；`models` 已有 `enabled`，可直接做 fallback 链。（原 30）
- [x] **C-03 · P0** 流式无 idle 超时 —— 原 `http.Client{Timeout: 0}`，半开连接会**泄漏 goroutine**。✅ 已加 `gateway/idle.go`（响应头超时 + 读 idle 超时）。
- [ ] **C-04 · P1** 只发 `max_tokens` —— o1/o3 系列要求 `max_completion_tokens`；按模型能力分支。
- [x] **C-05 · P1** 无 tool calling —— `capabilities.tool_calling` 只是标签，未实现 `tools` / `tool_calls`；Anthropic 侧也未处理 `content_block_start` 的 `tool_use`（原 39 并入本条）。Agent（P1）会卡在这。 ✅ 已交付：Anthropic 与 OpenAI 兼容协议的 tool calling + 工具循环（`anthropic-tools-delivery.md`、`b1-tool-calling-delivery.md`）。
- [x] **C-06 · P1** 无视觉/多模态 —— 消息 part 留了 `image` 类型，但适配器只发纯文本。✅ 已交付：上传接口 + image part + OpenAI/Anthropic 多模态组装（`attachment-vision-delivery.md`）。**未做**：服务端缩放、vision 能力位路由。
- [ ] **C-07 · P1** Anthropic 未用 prompt caching —— 长 system prompt 每次都计费；加 `cache_control`。
- [ ] **C-08 · P1** Gemini 未注册 —— 文档列了 Gemini，`Registry.Get("gemini")` 直接报「暂不支持」；要么实现，要么从文档移除。
- [x] **C-09 · P0** 无上下文裁剪 —— 原固定取 40 条消息，超窗口直接 400。✅ 已加 `EstimateTokens` / `TokenBudget` / `TrimHistory`（按 token 预算裁剪，且不丢当前提问）。
- [ ] **C-10 · P1** 无用量聚合 —— token 只落在单条消息，无法按 workspace/bot/model 出账单。（原 35）
- [ ] **C-11 · P2** 连通性测试太弱 —— 只发 `ping`，不校验模型名、不校验能力（vision/tool）；`/models` 拉取也未实现。
- [ ] **C-12 · P2** 无供应商请求日志 —— 延迟、状态码、重试次数都没有，线上排障只能靠猜。
- [ ] **C-13 · P2** 能力表与实现不符 —— `capabilities.embedding` 可声明但没有任何 embeddings 实现，UI 能力标签会误导。（原 40）

## D. 数据库与查询性能（15）

- [x] **D-01 · P0** 生产环境跑 AutoMigrate —— ✅ 改为版本化迁移（`database/migrations.go`）：`schema_migrations` 记录已应用版本，按序执行、事务包裹、幂等。新增索引迁移（`idx_conv_ws_last` / `idx_msg_conv_created` / `idx_msg_status` / `idx_part_msg_order` / `idx_run_status`）。正真新增字段必须加一个版本，不会再因代码变化就隐式改表。
- [x] **D-02 · P0** SQLite 未开 WAL —— ✅ DSN 注入 `journal_mode=WAL` / `busy_timeout=5000` / `synchronous=NORMAL` / `foreign_keys=ON`（`database/sqlite.go`），并在连接后**校验**实际模式，不是静默降级。回归：`TestSQLiteUsesWAL`。
- [ ] **D-03 · P1** 无连接池参数 —— 未设 `MaxOpenConns/MaxIdleConns/ConnMaxLifetime`；PG 默认值在高并发下易打满。
- [ ] **D-04 · P1** 搜索用 `LIKE '%q%'` —— 索引全废；会话/Bot 搜索改 FTS5（SQLite）或 `pg_trgm`（PG）。
- [ ] **D-05 · P1** 排序表达式破索引 —— `ORDER BY pinned DESC, COALESCE(last_message_at, created_at) DESC`；改为写入时保证非空（并回填历史数据，原 09），或建表达式索引。
- [ ] **D-06 · P1** 缺复合索引 —— 无 `(workspace_id, last_message_at)`；会话列表数据量上来后会排序全表。
- [ ] **D-07 · P2** 缺 `(status)` 索引 —— 启动对账、僵尸清理都要扫全表。
- [ ] **D-08 · P1** 关闭外键约束 —— `DisableForeignKeyConstraintWhenMigrating: true` 后无 DB 兜底，孤儿 part 可能长期存在；加定期校验或打开 FK。
- [ ] **D-09 · P2** PK 用 varchar(36) —— 索引膨胀约 2 倍；PG 可换 `uuid` / `bytea(16)`。
- [ ] **D-10 · P1** tags 存 CSV —— 无法按标签过滤/统计；改 `text[]`（PG）或 `ai_bot_tag` 关联表（原 07 并入本条）。
- [ ] **D-11 · P2** part 无排序复合索引 —— 缺 `(message_id, sort_order)`，长消息读取多一次排序。
- [ ] **D-12 · P1** 无备份/回滚 —— compose 里 PG 无定时备份；迁移无 down 脚本。
- [ ] **D-13 · P2** 无归档策略 —— 消息只增不减；按 workspace 冷热分离或 90 天归档。
- [ ] **D-14 · P2** 无慢查询观测 —— 未开 Gorm 阈值日志，也没 pprof。
- [ ] **D-15 · P2** dev 日志会打印密文列 —— `LogMode` 下 `api_key_ciphertext` 出现在 SQL 里；虽为密文，仍属敏感面。（原 50）

## E. API · 架构 · 错误处理（15）

- [ ] **E-01 · P0** 500 泄露内部错误 —— `apperr.Wrap` 把 `err.Error()` 直接回给客户端；对外统一「服务异常」，细节进日志。
- [ ] **E-02 · P1** 无 request-id / 访问日志 —— 只有 `log.Printf` 启动行；加 middleware（id、耗时、状态、路由）并回写 `X-Request-Id`（原 24、25 并入本条）。
- [x] **E-03 · P0** 无优雅退出 —— 原 `app/app.go:39` 直接 `h.Spin()`，滚动发布时 SSE 与落库被硬切。✅ 已用 `signal.NotifyContext` + 等待在途请求。
- [x] **E-04 · P1** 无请求体上限 —— ✅ 已设 `WithMaxRequestBodySize(1<<20)`，并在 `validateContent` 限制单条消息 32000 字。（原 13）
- [ ] **E-05 · P1** 无 OpenAPI —— 契约靠手写 `api-contract.md`，已出现漂移（compatible / Gemini / 软删除）；生成 spec 并做响应校验测试。前端 `types.ts` 与 Go DTO 双份手写的根因也在此（原 26、71 并入本条）。
- [ ] **E-06 · P1** `next_cursor` 恒为 null —— 列表实际不支持翻页，Bot/会话超过 limit 就看不到；实现游标或明确只返回总数（原 21 并入本条）。
- [ ] **E-07 · P1** 无幂等键 —— 同 B-14，API 层也应有 `Idempotency-Key` 落表去重。
- [ ] **E-08 · P2** 校验薄弱 —— `response.Bind` 依赖 `vd` 标签，但多数 DTO 没写；名称/长度/枚举都没约束。 ✅ 部分修复：重要字段已加校验（空间名/Skill 名/标题长度、会话标题非空、模型分类枚举、价格范围）。**但枚举类型化（E-09）仍未做**。
- [ ] **E-09 · P2** 枚举裸字符串 —— `role/status/part_type/protocol` 全是 string；改类型常量 + 入口校验，错误码也建议集中枚举（原 22）。
- [ ] **E-10 · P1** `.env.example` 是死配置 —— 列了 `OPENAI_API_KEY` 等，代码从不读取；要么实现「启动时按 env 预置供应商」，要么删掉。
- [ ] **E-11 · P2** `make install` 不幂等 —— 前端已装仍会跑 `pnpm install`；加 `[ -d node_modules ]` 判断与工具检查。
- [ ] **E-12 · P2** 文档漂移 —— `AGENTS.md` 写的 Redis/MinIO/worker/TanStack Query/vue-i18n 均未落地；改为「已实现/规划中」分栏（原 100 并入本条）。
- [ ] **E-13 · P2** `/healthz` 不能表达就绪 —— 只回静态字段，不 ping DB；拆 `/livez` 与 `/readyz`，便于探针与灰度。（原 23）
- [ ] **E-14 · P2** 错误文本直接透传供应商原文 —— 已格式化为一行中文（`gateway/errors.go`），但 prod 仍可能带内部 URL/请求 ID；按环境区分脱敏。（原 37）
- [ ] **E-15 · P1** 装配靠二次赋值绕循环依赖 —— `bot.NewService` 被调用两次（先 nil 后真值），脆弱且易忘；改 setter 或延迟注入。（原 19）

## F. 安全（13）

- [x] **F-01 · P0** 默认无鉴权 —— `MAILANG_AUTH_TOKEN` 为空时全部接口开放。✅ 生产模式（`MAILANG_ENV=prod`）启动时强制校验：空 token 或短于 16 字符直接拒绝启动（`config.Validate`）。dev 保持零配置。
- [x] **F-02 · P1** token 比较非常量时间 —— 原 `strings.TrimPrefix` 后 `!=`。✅ 改用 `subtle.ConstantTimeCompare`。回归：`router/cors_test.go` 覆盖正确/错误/前缀截断/无 scheme/缺失五种情况。
- [x] **F-03 · P0** CORS 反射任意 Origin + credentials —— ✅ 改为白名单驱动（`MAILANG_ALLOWED_ORIGINS`）：白名单内才回显 Origin 并开启凭据；白名单外不发任何 CORS 头且预检返回 403；未配白名单（仅开发）时允许 `*` 但**绝不**发送凭据。回归：`router/cors_test.go`。
- [x] **F-04 · P1** 无速率限制 —— ✅ 令牌桶限流（`platform/ratelimit`）：普通接口 60 次/分钟、突发 20；生成接口 30 次/分钟、突发 5（按 IP，兼容 `X-Forwarded-For`）；返回 429 + `Retry-After` + 业务码 42901。`MAILANG_RATE_LIMIT=off` 可关。回归：`ratelimit_test.go`（令牌桶 6 例）+ `router/ratelimit_test.go`（分档/重试头/客户端识别）。
- [ ] **F-05 · P1** 单一全局 AES 密钥 —— 无法轮换，泄露即全量密钥失守；引入 `key_version` 与多密钥解密。（原 49）
- [x] **F-06 · P0** 默认密钥兜底 —— `config.go` 与 compose 都有占位 secret。✅ 生产校验拒绝仓库自带占位值（`DefaultSecretKey`、`please-change-this-secret-in-production` 等）与短于 16 字符的密钥；compose 改为 `:?` 必填，未提供则连容器都起不来。
- [ ] **F-07 · P1** token 存 localStorage —— 任何 XSS 都能读；改 HttpOnly Cookie + CSRF token，或至少短期内存态 + 刷新令牌。
- [x] **F-08 · P0** 无安全响应头 —— 原 nginx 缺 CSP / X-Frame-Options / X-Content-Type-Options / Referrer-Policy / HSTS。✅ 后端中间件统一输出（含 `Permissions-Policy`），nginx 侧补齐 CSP 并开启 `gzip_proxied`；HSTS 注释保留（compose 走 HTTP，启用会锁死访问）。回归：`router/cors_test.go::TestSecurityHeadersPresent`。
- [ ] **F-09 · P2** nginx 缺 `gzip_proxied any` —— API 的 JSON 未被压缩（静态资源已压）。（原 63）
- [ ] **F-10 · P2** Markdown 图片任意 URL —— 可插入追踪像素；考虑图片代理或域名白名单。
- [ ] **F-11 · P1** 无日志脱敏规范 —— 需明确「不记录 prompt/answer/api key」，并给日志打码函数。
- [ ] **F-12 · P2** 无审计日志 —— 模型配置新增/改密钥/删除无记录；`ai_audit_log` 一张表即可。（原 51）
- [ ] **F-13 · P1** 无 Prompt 注入隔离 —— 用户文本与 system prompt 只是拼接，未做定界或角色提醒。（原 47）

## G. 前端性能与状态（24）

- [ ] **G-01 · P1** 每帧全量重渲染 Markdown —— `MarkdownView.render` 在 rAF 里 `innerHTML = md.render(全文)`；长回答明显掉帧。流式期只拼纯文本，结束后一次性渲染。（原 56）
- [ ] **G-02 · P1** Shiki 反复高亮 —— 流式时长度一直变 → 同一代码块每帧重新着色；只在围栏闭合后高亮。（原 57。主题切换导致的不换色已修，见 G-15，但流式重复高亮仍在。）
- [ ] **G-03 · P1** 无虚拟列表 —— 规格要求 TanStack Virtual；消息上千条时首屏与滚动都会卡。（原 55）
- [ ] **G-04 · P1** 未用 TanStack Query —— 列表 loading/缓存/去重全手写；至少把 `bots/conversations/configs` 收进 query 缓存。（原 60）
- [ ] **G-05 · P1** 侧栏每次导航拉 3 个接口 —— `AppSidebar` 同时 watch `app.revision` 与 `route.fullPath`；改成「数据变更才刷新 + 路由变化只重算高亮」。（原 59）
- [ ] **G-06 · P2** 整个 ChatView 按 `fullPath` 重挂 —— `WorkspaceLayout` 的 `:key="$route.fullPath"`；改 query 也会重建，应只按 `params.id`。
- [ ] **G-07 · P1** 深层索引式改状态 —— `messages.value[i].parts[j].content +=` 脆弱（已因此出过一次空白回答）；改不可变更新或每消息独立 ref。
- [ ] **G-08 · P1** 无 ESLint/Prettier —— AGENTS 明确要求；目前只有 `vue-tsc`，风格与常见错误无人兜底。（原 90）
- [ ] **G-09 · P0** 前端零测试 —— 无 vitest/playwright；SSE 解析、useChat 状态机、导航锚点都该有单测，P0 验收也缺 E2E（原 89、91 并入本条）。
- [ ] **G-10 · P2** 无 i18n —— `locale` 字段存在但无文案表；至少把 `zh-CN` 抽成资源文件。（原 76）
- [ ] **G-11 · P1** 首屏闪白 —— 主题在 `App.vue onMounted` 才应用；在 `index.html` 内联脚本先设 `class`/`data-theme`。（原 73）
- [ ] **G-12 · P2** 无 manualChunks —— Shiki wasm 622KB、语言包按需但 chunk 仍多；给 vendor/shiki 分包。（原 58）
- [ ] **G-13 · P2** 请求无取消 —— 快速切路由时旧请求仍在飞并 set state；`AbortController` + 组件卸载取消。（原 66）
- [ ] **G-14 · P2** 无错误边界 —— 任一组件抛错整页白屏；`onErrorCaptured` + 兜底页。（原 67）
- [x] **G-15 · P1** REST 请求无超时 —— 后端卡住时按钮永远转圈。✅ `lib/http.ts` 加 20s 超时并给明确提示；同时主题切换后强制重高亮代码块（`MarkdownView` 监听 `app.dark`）。（原 65 + 77）
- [ ] **G-16 · P2** `loadOlder` 无滚动锚定 —— 前置插入后视觉会跳。（原 62）
- [ ] **G-17 · P1** 列表刷新粒度太粗 —— 改一个 Bot 会让所有列表重拉（全局 `revision`）；按实体 key 失效。（原 69）
- [ ] **G-18 · P1** SSE payload 是 `any` —— 无运行时校验，协议漂移只能靠人眼。（原 70）
- [ ] **G-19 · P2** Toast 定时器不清理、无去重 —— 错误连发会堆叠。（原 72）
- [ ] **G-20 · P2** `relativeTime` 不自更新 —— 「刚刚」会一直是「刚刚」。（原 74）
- [ ] **G-21 · P2** 多标签页不同步 —— 主题/字号/会话变化不跨标签广播（`storage` 事件）。（原 75）
- [ ] **G-22 · P2** 头像无 lazy loading / 尺寸约束 —— 多 Bot 时首屏浪费。（原 64）
- [ ] **G-23 · P2** 骨架屏覆盖不全 —— 设置页、空间详情仍空白等待。（原 87）
- [ ] **G-24 · P2** Inter 未打包 —— 无 `@font-face` 也未引字体文件，跨平台落到不同字体，与设计稿有偏差。（原 88）

## H. UX · 可访问性 · 细节（10）

- [ ] **H-01 · P1** 对话框无焦点管理 —— `ModalDialog` 无 trap、无 `aria-labelledby`、关闭后焦点不回填。（原 83）
- [ ] **H-02 · P2** Toast 无 `aria-live` —— 报错读屏不可感知；加 `role="status"`（流式输出同样缺 `aria-live`，原 82）。（原 72 相关）
- [ ] **H-03 · P1** 步骤导航刻度点击区过小 —— 16px 高、2px 视觉；命中区应 ≥ 24px。（原 84）
- [ ] **H-04 · P1** 三级文字对比度不足 —— `#A9A9B2` 白底约 2.4:1，11px 文字不达 WCAG AA；调到 ≈ `#6F6F7A`。（原 86）
- [ ] **H-05 · P2** 无 `prefers-reduced-motion` —— 折叠/渐变/光标动画应可关。（原 85）
- [ ] **H-06 · P1** 侧栏计数当总数 —— 「最近分析 · 30」其实是加载条数上限；显示「30+」或改真实总数。
- [ ] **H-07 · P1** 后端不可用时静默 —— 侧栏 catch 后空白，用户不知道发生了什么；加可重试的错误态。
- [ ] **H-08 · P2** P0 规格里的体验缺口 —— 消息编辑重发、附件上传、快捷指令（`/`）、「回到最新」悬浮按钮均未实现（原 78、79、52 并入本条）。
- [ ] **H-09 · P1** 模型选择器语义错乱 —— 把 `<select>` 塞进 `<label class="ml-btn">`，键盘与读屏行为不可预期。（原 81）
- [ ] **H-10 · P1** 失败消息无「重试」 —— 只能整条重新生成（会丢掉已收到的部分回答）。（原 80）

## I. 工程化与交付（8）

- [ ] **I-01 · P1** CI 缺格式与静态检查 —— 只跑 build/test；补 `gofmt -l` 与 `golangci-lint`。（原 92）
- [ ] **I-02 · P1** 无覆盖率门槛 —— 多数模块有测试但没门槛，回归靠自觉。（原 93）
- [ ] **I-03 · P1** 未跑 `-race` —— 代码里有共享 `runs map` 与并发流，数据竞争未验证。（原 94）
- [ ] **I-04 · P1** Docker 与 go.mod 版本漂移 —— `Dockerfile.server` 用 `golang:1.24`，`go.mod` 写 `go 1.23`。（原 95）
- [ ] **I-05 · P1** compose 生产化不足 —— PG 密码明文、无资源限制、web 无健康检查。（原 96）
- [ ] **I-06 · P2** 镜像未优化 —— 二进制体积与多架构构建未处理。（原 97）
- [ ] **I-07 · P2** 无 pre-commit 钩子 —— gofmt + typecheck 可被绕过直接进主分支。（原 98）
- [ ] **I-08 · P2** 无 `make doctor` —— go/pnpm/端口/依赖版本自检缺失，新人排障靠猜。（原 99）

---

## 合并说明

| 项 | 说明 |
| --- | --- |
| 来源 | 清单甲（`A-01` 编号体系，96 条实体项）+ 清单乙（`01–100` 顺序编号） |
| 去重 | 68 条重叠（N+1、软删除、history 裁剪、心跳、重试、CORS、虚拟列表、测试/lint 等） |
| 结果 | **132 条唯一项**，已修 25 条 |
| 编号策略 | 保留甲的分区编号；乙的条目并入对应分区并标注「（原 xx）」；新增条目续号，不重排旧号 |
| 已修条目 | A-01 A-02 A-03 A-04 A-05 A-06 A-09 A-14 A-18 · B-01 B-04 · C-03 C-05 C-09 · D-01 D-02 · E-03 E-04 · F-01 F-02 F-03 F-04 F-06 F-08 · G-15 |

## 建议修复顺序

| 顺序 | 条目 | 理由 |
| --- | --- | --- |
| — | ~~B-01 / C-03 / C-09 / A-04 / A-05 / A-06 / E-03 / B-04 / A-03 / A-18 / D-01 / D-02 / F-01 / F-02 / F-03 / F-04 / F-06 / F-08~~ | 已完成 |
| 1 | **F-05** 密钥轮换 | 安全底线只剩这一项 |
| 2 | **B-02 / B-05** 心跳与取消收尾 | 反代下才会暴露，越晚越贵 |
| 4 | **B-02 / B-05** 心跳与取消收尾 | 反代下才会暴露，越晚越贵 |
| 5 | **G-01 / G-02** 流式渲染 | 直接决定「打字机」顺不顺 |
| 6 | **G-09 / G-08** 前端测试与 lint | 后续所有前端改动的安全网 |
| 7 | **H-04 / H-03 / H-09** 可读性与可访问性 | 低成本、立刻可感知 |
| 8 | **E-05** OpenAPI | 消除前后端类型手抄与文档漂移的根因 |
| 9 | **G-05 / G-17** 侧栏刷新粒度 | 数据一多就慢，改动小收益大 |

## 清单之外新增的能力（2026-07-23 ~ 2026-12-24）

原清单是「现有实现的改进项」，不含新功能。以下是之后新做出来的，
**不占用上面的 132 条编号**：

| 能力 | 交付文档 |
| --- | --- |
| Bot 配置版本化 + 一键回滚 | `bot-revision-delivery.md` |
| Skill 的创建/编辑/删除 UI + 工作空间隔离 | `skill-ui-delivery.md` |
| 会话回收站 + 恢复 + 彻底删除 | `recycle-bin-delivery.md` |
| Anthropic 协议工具调用 | `anthropic-tools-delivery.md` |
| 定时备份 + 恢复脚本 | `scheduled-backup-delivery.md`、`backup-restore-delivery.md` |
| 保留期清理任务（janitor） | `retention-janitor-delivery.md` |
| `PUT /bots/:id` 改为部分更新 | `partial-update-delivery.md` |
| 删空间连带清理 Skill / 绑定 / 版本 | `workspace-delete-cleanup-delivery.md` |
| workspace 成员归属校验（跨空间访问 403） | `workspace-member-check-delivery.md` |
| Skill 回收站 + 会话局部更新 + 孤儿巡检 | `skill-trash-and-orphans-delivery.md` |
| 保留期清理扩展到 Skill + 全量局部更新 + 孤儿清理 | `retention-partial-update-orphan-cleanup-delivery.md` |
| 数据维护 UI（巡检 / 清理 / 备份） | `maintenance-ui-delivery.md` |
| 备份文件加密（AES-GCM 分块流式） | `backup-encryption-delivery.md` |

## 验收入口

```bash
make dev                                   # 一键起前后端（Ctrl+C 一起停）
cd mailang-server && go test ./...         # 现有测试
cd mailang-web && pnpm typecheck && pnpm build
```

> 本清单只覆盖**现有实现**的改进项，不含 P1/P2 功能本身（Agent 执行、Skills、RAG）的工作量估算。
> 相关证据与限制另见 [acceptance.md](acceptance.md)。
