# 麦浪 AI Workspace · 100 条优化点

> 代码快照：Go + Vue 共 **9,581 行**（`mailang-server/internal` + `mailang-web/src`）。
> 每条都尽量指到具体文件/函数；severity：**P0** 正确性·安全·丢数据，**P1** 性能·体验，**P2** 工程化·规范。
> 已修的两处历史问题（空主键、`model_config_id` 未绑定）不在本清单内，避免重复劳动。

---

## A. 正确性与数据一致性（14）

- [ ] **A-01 · P0** 会话列表 N+1 —— `conversation/service.go:90,95`：每行额外 `bots.Get` + `COUNT`。20 条会话 = 41 次查询；改一次 JOIN 或批量 IN + 聚合。
- [ ] **A-02 · P0** Bot 列表 N+1 —— `bot/service.go` `toDTO`：每 Bot 查 `GetConfig` + `CountByBot`。批量取 config map + `GROUP BY bot_id` 一次算完。
- [ ] **A-03 · P1** 工作空间统计 N+1 —— `workspace/service.go` `ToDTO` 每次两发 COUNT；`/session` 与 `/spaces` 每次导航都触发。
- [ ] **A-04 · P0** Bot 是硬删除 —— `bot/service.go:215` 直接 `Delete`，历史会话的 `bot_name/avatar` 立刻变空；契约写的是软删除，应加 `deleted_at` 并在 DTO 里保留快照字段。
- [ ] **A-05 · P0** 历史把 `streaming` 也喂给模型 —— `conversation/service.go:308`：进程崩溃残留的半截回答会被当成上下文，应只取 `completed`，或启动时对账把僵尸消息置 `failed`。
- [ ] **A-06 · P0** 崩溃后消息永久 `streaming` —— 无启动对账任务；建议 `UPDATE ... WHERE status='streaming' AND updated_at < now-5m` → `failed`。
- [ ] **A-07 · P1** 重新生成直接删旧消息 —— `chat/service.go` regenerate 分支 `DeleteMessage`；丢审计、无法对比多版本，建议 `superseded` 状态 + 用 `parent_id` 分支。
- [ ] **A-08 · P1** 默认模型只能“转移”不能“取消” —— `models/service.go` `IsDefault` 只在 true 时清空其它；删除默认配置后前端出现“无默认”状态，`Resolve` 靠兜底顺序，行为和 UI 不一致。
- [ ] **A-09 · P1** 更新配置静默忽略 `provider_id` —— `UpdateConfig` 不处理该字段，而前端对话框里供应商是可改的；要么禁止改并置灰，要么支持换供应商（同时重置 model_id）。
- [ ] **A-10 · P1** `part.metadata` 永远返回 `null` —— `conversation/service.go` `partsOf` 没解析 `Metadata` 列；tool_call/attachment 的元数据会被丢掉。
- [ ] **A-11 · P1** 消息分页只用 `created_at` —— 同毫秒（批量导入/快速写入）会漏或重；用 `(created_at, id)` 复合游标，并落一条复合索引。
- [ ] **A-12 · P2** 删除会话用子查询删 part —— `Delete` 里 `Where("message_id IN (?)", 子查询)`；SQLite 上等价全表扫，先取 id 列表再批量删更稳。
- [ ] **A-13 · P2** 自动标题噪声大 —— 取首条前 24 字，可能截在反引号/代码块中间；复用 `PlainPreview` 且避开围栏。
- [ ] **A-14 · P2** 无回收站 —— 会话/消息删除即永久；建议 `deleted_at` + 30 天清理任务。

## B. 并发 · 流式 · SSE（14）

- [ ] **B-01 · P0** 满缓冲静默丢事件 —— `gateway/openai.go:217` 与 `mock.go` 的 `send()` 走 `default:` 丢弃；慢客户端会**丢字**。改成阻塞发送 + `ctx.Done()` 退出，或扩大缓冲并计数告警。
- [ ] **B-02 · P1** SSE 无心跳 —— 长思考（无 delta）时反代/浏览器可能超时断流；每 15s `: ping\n\n`。
- [ ] **B-03 · P1** 无断线续传 —— 未发 `id:`，不支持 `Last-Event-ID`；刷新/切网即丢整段回答（现靠落库兜底，但体验断档）。
- [ ] **B-04 · P0** 取消注册表在进程内存 —— `chat/service.go` `runs map`；多副本部署时 cancel 打到别的实例就 404，需要 Redis 或在网关层做粘性会话。
- [ ] **B-05 · P1** 取消后仍继续收尾 —— cancel 后循环里还会 `emit("usage")`/`emit("message_complete")`；应检测 `ctx.Err()` 提前 return，避免无谓写。
- [ ] **B-06 · P1** 客户端无看门狗 —— `lib/sse.ts` 没有超时；上游卡住时 UI 永久“生成中”。加 90s 无数据即判失败。
- [ ] **B-07 · P1** 离开页面不取消 run —— `ChatView` 卸载未调用 `cancelRun`，后台继续烧 token。`onBeforeUnmount` 里 cancel。
- [ ] **B-08 · P1** 重新生成先本地删消息 —— `useChat.regenerate` 先 `splice` 再请求；服务端失败时本地答案凭空消失，应等 `run_started` 再替换。
- [ ] **B-09 · P1** 每轮结束全量 refetch —— 多一次 `GET /messages` 并重建列表（有闪烁与滚动风险）；改为按 `message_complete` 局部对齐。
- [ ] **B-10 · P2** SSE 解析无上限 —— `lib/sse.ts` 缓冲缺 `\n\n` 时无限增长；加 1MB 上限并重置。
- [ ] **B-11 · P2** 无输出上限 —— 单次生成不限字节/时长，异常模型会写爆；加 `max_tokens` 之外的硬上限。
- [ ] **B-12 · P1** 无并发闸门 —— 同 workspace 可无限开 run，直接顶到供应商限额；加信号量（如 3/workspace）+ 排队。
- [ ] **B-13 · P2** 落库节流固定 400ms —— 长回答只靠最终写；进程被 kill 时丢尾部。改为按字节阈值（如 8KB）也刷。
- [ ] **B-14 · P2** 无幂等 —— 双击/网络重试会发两条用户消息；加 `Idempotency-Key` 或客户端发送锁。

## C. AI Gateway 与供应商适配（12）

- [ ] **C-01 · P0** 无重试/退避 —— 429、5xx 直接失败；按 `Retry-After` 退避重试 2 次。
- [ ] **C-02 · P1** 无故障切换 —— 主供应商挂了不会落到备用配置；`models` 已有 `enabled`，可直接做 fallback 链。
- [ ] **C-03 · P0** 流式无 idle 超时 —— `openai.go` 用 `http.Client{Timeout: 0}`，半开连接会**泄漏 goroutine**；加 `ResponseHeaderTimeout` + 读超时。
- [ ] **C-04 · P1** 只发 `max_tokens` —— o1/o3 系列要求 `max_completion_tokens`；按模型能力分支。
- [ ] **C-05 · P1** 无 tool calling —— `capabilities.tool_calling` 只是标签，未实现 `tools`/`tool_calls`，Agent（P1）会卡在这。
- [ ] **C-06 · P1** 无视觉/多模态 —— 消息 part 类型留了 `image`，但适配器只发纯文本。
- [ ] **C-07 · P1** Anthropic 未用 prompt caching —— 长 system prompt 每次都计费；加 `cache_control`。
- [ ] **C-08 · P1** Gemini 未注册 —— 文档列了 Gemini，`Registry.Get("gemini")` 直接报“暂不支持”；要么实现，要么从文档移除。
- [ ] **C-09 · P0** 无上下文裁剪 —— 固定取 40 条消息，超窗口直接 400；应按 token 预算裁剪（保留 system + 最近 N + 摘要）。
- [ ] **C-10 · P1** 无用量聚合 —— token 只落在单条消息，无法按 workspace/bot/model 出账单。
- [ ] **C-11 · P2** 连通性测试太弱 —— 只发 `ping`，不校验模型名、不校验能力（vision/tool）；`/models` 拉取也未实现。
- [ ] **C-12 · P2** 无供应商请求日志 —— 延迟、状态码、重试次数都没有，线上排障只能靠猜。

## D. 数据库与查询性能（14）

- [ ] **D-01 · P0** 生产环境跑 AutoMigrate —— `database.go` 每次启动自动改表；应改版本化迁移（`migrations/` 已规划），prod 关闭自动迁移。
- [ ] **D-02 · P0** SQLite 未开 WAL —— 并发“写+读”会 `database is locked`；DSN 加 `_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)`。
- [ ] **D-03 · P1** 无连接池参数 —— 未设 `MaxOpenConns/MaxIdleConns/ConnMaxLifetime`；PG 默认值在高并发下易打满。
- [ ] **D-04 · P1** 搜索用 `LIKE '%q%'` —— 索引全废；会话/Bot 搜索改 FTS5（SQLite）或 `pg_trgm`（PG）。
- [ ] **D-05 · P1** 排序表达式破索引 —— `ORDER BY pinned DESC, COALESCE(last_message_at, created_at) DESC`；改为写入时保证非空，或建表达式索引。
- [ ] **D-06 · P1** 缺复合索引 —— 无 `(workspace_id, last_message_at)`；会话列表在数据量上来后会排序全表。
- [ ] **D-07 · P2** 缺 `(status)` 索引 —— 启动对账、僵尸清理都要扫全表。
- [ ] **D-08 · P1** 关闭外键约束 —— `DisableForeignKeyConstraintWhenMigrating: true` 后无 DB 兜底，孤儿 part 可能长期存在；加定期校验或打开 FK。
- [ ] **D-09 · P2** PK 用 varchar(36) —— 索引膨胀约 2 倍；PG 可换 `uuid`/`bytea(16)`。
- [ ] **D-10 · P1** tags 存 CSV —— 无法按标签过滤/统计；改 `text[]`（PG）或 `ai_bot_tag` 关联表。
- [ ] **D-11 · P2** part 无排序复合索引 —— `(message_id, sort_order)` 缺失，长消息读取多一次排序。
- [ ] **D-12 · P1** 无备份/回滚 —— compose 里 PG 无定时备份；迁移无 down 脚本。
- [ ] **D-13 · P2** 无归档策略 —— 消息只增不减；按 workspace 冷热分离或 90 天归档。
- [ ] **D-14 · P2** 无慢查询观测 —— 未开 Gorm `LogMode(Info)` 阈值日志，也没 pprof。

## E. API · 架构 · 错误处理（12）

- [ ] **E-01 · P0** 500 泄露内部错误 —— `apperr.Wrap` 把 `err.Error()` 直接回给客户端；对外统一“服务异常”，细节进日志。
- [ ] **E-02 · P1** 无 request-id / 访问日志 —— 只有 `log.Printf` 启动行；加 middleware（id、耗时、状态、路由）并回写 `X-Request-Id`。
- [ ] **E-03 · P0** 无优雅退出 —— `app/app.go:39` 直接 `h.Spin()`；滚动发布时 SSE 与落库被硬切，需 `signal.Notify` + `Shutdown` 等待在途 run。
- [ ] **E-04 · P1** 无请求体上限 —— Hertz 默认值偏大；`MaxRequestBodySize` 收窄到 1–2MB。
- [ ] **E-05 · P1** 无 OpenAPI —— 契约靠手写 `api-contract.md`，已出现漂移（compatible/Gemini）；生成 spec 并做响应校验测试。
- [ ] **E-06 · P1** `next_cursor` 恒为 null —— 列表实际不支持翻页，Bot/会话超过 limit 就看不到；实现游标或明确只返回总数。
- [ ] **E-07 · P1** 无幂等键 —— 同 B-14，API 层也应有 `Idempotency-Key` 落表去重。
- [ ] **E-08 · P2** 校验薄弱 —— `response.Bind` 依赖 `vd` 标签，但多数 DTO 没写；名称/长度/枚举都没约束（`Content` 只判空）。
- [ ] **E-09 · P2** 枚举裸字符串 —— `role/status/part_type/protocol` 全是 string；改类型常量 + 入口校验。
- [ ] **E-10 · P1** `.env.example` 是死配置 —— 列了 `OPENAI_API_KEY` 等，代码从不读取；要么实现“启动时按 env 预置供应商”，要么删掉。
- [ ] **E-11 · P2** `make install` 不幂等 —— 前端已装仍会跑 `pnpm install`；加 `[ -d node_modules ]` 判断与工具检查。
- [ ] **E-12 · P2** 文档漂移 —— `AGENTS.md` 写的 Redis/MinIO/worker/TanStack Query/vue-i18n 均未落地；改为“已实现/规划中”分栏。

## F. 安全（12）

- [ ] **F-01 · P0** 默认无鉴权 —— `MAILANG_AUTH_TOKEN` 为空时全部接口开放；`prod` 下应强制存在，否则启动失败。
- [ ] **F-02 · P1** token 比较非常量时间 —— `strings.TrimPrefix` 后 `!=`；用 `subtle.ConstantTimeCompare`。
- [ ] **F-03 · P0** CORS 反射任意 Origin + credentials —— `router.go` `cors()`；改白名单（`MAILANG_ALLOWED_ORIGINS`）。
- [ ] **F-04 · P1** 无速率限制 —— 聊天/测试连接/重命名都可被刷；按 IP + workspace 令牌桶。
- [ ] **F-05 · P1** 单一全局 AES 密钥 —— 无法轮换，泄露即全量密钥失守；引入 `key_version` 与多密钥解密。
- [ ] **F-06 · P0** 默认密钥兜底 —— `config.go` 与 compose 都有占位 secret；prod 未设置应报错退出。
- [ ] **F-07 · P1** token 存 localStorage —— 任何 XSS 都能读；改 HttpOnly Cookie + CSRF token，或至少短期内存态 + 刷新令牌。
- [ ] **F-08 · P0** 无安全响应头 —— nginx 缺 CSP / X-Frame-Options / X-Content-Type-Options / Referrer-Policy / HSTS（TLS 场景）。
- [ ] **F-09 · P2** nginx 缺 `gzip_proxied any` —— API 的 JSON 未被压缩（静态资源已压）。
- [ ] **F-10 · P2** Markdown 图片任意 URL —— 可插入追踪像素；考虑图片代理或域名白名单。
- [ ] **F-11 · P1** 无日志脱敏规范 —— 需明确“不记录 prompt/answer/api key”，并给日志打码函数。
- [ ] **F-12 · P2** 无审计日志 —— 模型配置新增/改密钥/删除无记录；`ai_audit_log` 一张表即可。

## G. 前端性能与状态（14）

- [ ] **G-01 · P1** 每帧全量重渲染 Markdown —— `MarkdownView.render` 在 rAF 里 `innerHTML = md.render(全文)`；长回答明显掉帧。流式期只拼纯文本节点，结束后再一次性渲染。
- [ ] **G-02 · P1** Shiki 反复高亮 —— `hlSource` 用长度判断，流式时长度一直变 → 同一代码块每帧重新着色；只在围栏闭合后高亮。
- [ ] **G-03 · P1** 无虚拟列表 —— 规格要求 TanStack Virtual；消息上千条时首屏与滚动都会卡。
- [ ] **G-04 · P1** 未用 TanStack Query —— 列表 loading/缓存/去重全手写；至少把 `bots/conversations/configs` 收进 query 缓存。
- [ ] **G-05 · P1** 侧栏每次导航拉 3 个接口 —— `AppSidebar` 同时 watch `app.revision` 与 `route.fullPath`；改成「数据变更才刷新 + 路由变化只重算高亮」。
- [ ] **G-06 · P2** 整个 ChatView 按 `fullPath` 重挂 —— `WorkspaceLayout` 的 `:key="$route.fullPath"`；改 query 也会重建，应只按 `params.id`。
- [ ] **G-07 · P1** 深层索引式改状态 —— `messages.value[i].parts[j].content +=` 脆弱（已因此出过一次空白回答）；改不可变更新或每消息独立 ref/store。
- [ ] **G-08 · P1** 无 ESLint/Prettier —— AGENTS 明确要求；目前只有 `vue-tsc`，风格与常见错误无人兜底。
- [ ] **G-09 · P0** 前端零测试 —— 无 vitest/playwright；SSE 解析、useChat 状态机、导航锚点都该有单测。
- [ ] **G-10 · P2** 无 i18n —— `locale` 字段存在但无文案表；至少把 `zh-CN` 抽成资源文件。
- [ ] **G-11 · P1** 首屏闪白 —— 主题在 `App.vue onMounted` 才应用；在 `index.html` 内联脚本先设 `class`/`data-theme`。
- [ ] **G-12 · P2** 无 manualChunks —— Shiki wasm 622KB、语言包按需但 chunk 仍多；给 vendor/shiki 分包。
- [ ] **G-13 · P2** 请求无取消 —— 快速切路由时旧请求仍在飞并 set state；`AbortController` + 组件卸载取消。
- [ ] **G-14 · P2** 无错误边界 —— 任一组件抛错整页白屏；`onErrorCaptured` + 兜底页。

## H. UX · 可访问性 · 细节（8）

- [ ] **H-01 · P1** 对话框无焦点管理 —— `ModalDialog` 无 trap、无 `aria-labelledby`、关闭后焦点不回填；屏幕阅读器体验差。
- [ ] **H-02 · P2** Toast 无 `aria-live` —— 报错读屏不可感知；加 `role="status"`。
- [ ] **H-03 · P1** 步骤导航刻度点击区过小 —— 16px 高、2px 视觉；命中区应 ≥ 24px（`py-1` + 透明扩展）。
- [ ] **H-04 · P1** 三级文字对比度不足 —— `#A9A9B2` 白底约 2.4:1，11px 文字不达 WCAG AA；调到 ≈ `#6F6F7A`。
- [ ] **H-05 · P2** 无 `prefers-reduced-motion` —— 折叠/渐变/光标动画应可关。
- [ ] **H-06 · P1** 侧栏计数当总数 —— 「最近分析 · 30」其实是加载条数上限；显示“30+”或改成真实总数。
- [ ] **H-07 · P1** 后端不可用时静默 —— 侧栏 catch 后空白，用户不知道发生了什么；加一条可重试的错误态。
- [ ] **H-08 · P2** P0 规格里的体验缺口 —— 消息编辑重发、附件上传、快捷指令（`/`）、「回到最新」悬浮按钮均未实现。

---

## 建议修复顺序（先做这 12 条）

| 顺序 | 条目 | 理由 |
| --- | --- | --- |
| 1 | B-01 满缓冲丢字 | 会**静默丢内容**，且已经写进代码，最难被发现 |
| 2 | C-03 流式无 idle 超时 | goroutine 泄漏，长时间运行必然出问题 |
| 3 | C-09 上下文裁剪 | 长对话必定 400，属核心可用性 |
| 4 | A-04 / A-05 / A-06 删除与僵尸消息 | 数据一致性，越晚修越难补 |
| 5 | E-03 优雅退出 | 每次发布都会切正在生成的回答 |
| 6 | B-04 取消注册表 | 上多副本前的硬阻塞 |
| 7 | F-01 / F-03 / F-06 安全三件套 | 上线前必须关掉的三个默认口子 |
| 8 | D-01 / D-02 迁移与 WAL | 生产稳定性底座 |
| 9 | A-01 / A-02 N+1 | 数据一多就慢，改动小收益大 |
| 10 | G-01 / G-02 流式渲染 | 直接决定“打字机”顺不顺 |
| 11 | G-09 / G-08 前端测试与 lint | 后续所有前端改动的安全网 |
| 12 | H-04 / H-03 可读性与命中区 | 低成本、立刻可感知的品质提升 |

## 验收入口

```bash
make dev                                  # 一键起前后端
cd mailang-server && go test ./...        # 现有 8 个测试
cd mailang-web && pnpm typecheck && pnpm build
```

> 说明：本清单基于当前代码快照，未包含 P1/P2 功能（Agent、Skills 执行、RAG）本身的实现工作，只列现有实现的改进项。
