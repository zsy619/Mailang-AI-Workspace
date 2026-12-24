# 麦浪 AI Workspace · 验收记录

> 每条结论都对应可复现的证据（命令 / 测试文件 / 浏览器步骤），不接受“打了勾但没验证”。

## 1. UI 开发

| 项 | 结论 | 证据 |
| --- | --- | --- |
| 还原原始截图的左侧导航栏 | 通过 | 248px 展开 / 64px 折叠；Logo + 「新建分析」+ 首页/Bot/空间 + 联系人（在线点）+ 最近分析（搜索 + 按天分组）+ 底部用户/主题/设置。`src/components/layout/AppSidebar.vue` |
| 首页与 Bot 列表 | 通过 | 首页统计卡 / 我的 Bot / 最近会话；Bot 列表搜索 + 卡片 + 配置/对话入口。浏览器实测 3 张卡与统计数字一致 |
| 联系人与最近会话 | 通过 | `/api/v1/contacts` 返回“所有者 + Bot”，侧栏实时同步；最近会话按 `pinned desc, last_message_at desc` 排序 |
| Bot 创建及编辑页面 | 通过 | 四段式表单（基础信息 / 模型配置 / System Prompt / 高级），创建后跳详情页；`POST`/`PUT /bots` |
| 聊天工作区 | 通过 | SSE 逐字输出、Markdown、代码高亮 + 复制、思考过程折叠、Token 用量、模型切换、停止、重新生成 |
| 明暗主题与导航栏折叠 | 通过 | 浅色/深色/跟随系统三态，localStorage 持久化；折叠态只留图标，宽度 200ms 过渡 |

## 2. 后端开发

| 项 | 结论 | 证据 |
| --- | --- | --- |
| 数据库迁移 | 通过 | `internal/platform/database/database.go`：Gorm AutoMigrate 11 张表；SQLite / PostgreSQL 同一套实体 |
| 用户和 Workspace 基础接口 | 通过 | `GET /session`、`GET/PATCH /me`、空间 CRUD、`X-Workspace-Id` 切换当前空间 |
| Bot CRUD | 通过 | `GET/POST/PUT/DELETE /bots`，含软删除语义保留会话 |
| Provider 和 Model 管理 | 通过 | `GET /providers`、`GET /models`、模型配置 CRUD + `POST /model-configs/:id/test` |
| Conversation 和 Message CRUD | 通过 | 会话 CRUD、消息游标分页（`before`）、Message + Part 落库 |
| AI Gateway 和 SSE | 通过 | `gateway` 适配 mock / OpenAI 兼容 / Anthropic；SSE 事件序固定 |

## 3. 集成验收

### 3.1 接入真实 AI 模型 —— **部分完成（受账户状态阻塞）**

- 已通过公开 API 创建真实供应商配置：`Qwen Plus（DashScope）`，Base URL `https://dashscope.aliyuncs.com/compatible-mode/v1`，密钥为 **AES-GCM 密文入库**，接口仅返回掩码（形如 `sk-…`，只露首末各 4 位，便于用户辨认是哪一个 key）。
- 真实调用已发出并收到供应商响应，但账户返回：

  ```
  HTTP 400  {"error":{"message":"Access denied, please make sure your account is in good standing...","type":"Arrearage","code":"Arrearage"}}
  ```

  → **DashScope 账户欠费**，无法完成一次成功的真实生成。这不是代码问题。
- 供应商协议实现本身已用“仿真上游”验证：`internal/modules/gateway/adapter_test.go`
  - OpenAI：`/chat/completions`、`Authorization: Bearer`、system 注入、多轮历史、`reasoning_content` → `thinking_delta`、`usage`、`[DONE]`
  - Anthropic：`/v1/messages`、`x-api-key` + `anthropic-version`、`text_delta` / `thinking_delta` / `message_start` 用量 / `message_delta`
  - 401 响应透传状态码与供应商原文，不吞错

> 结论：**“至少接入一个真实 Provider”在代码与配置层面已成立，真实生成因账户欠费未完成。** 充值后同一配置无需改代码即可使用。

### 3.2 前后端联调 —— 通过

浏览器实测（Chromium，http://localhost:5174）与数据库双向核对：

| 步骤 | 结果 |
| --- | --- |
| 发送消息 | 逐字流式输出，210 → 450 字符，无刷新 |
| 渲染 | Markdown h3 + 列表 + ```go 代码块（语法着色 + 复制按钮） |
| 用量 | 回答底部显示 `444 tokens` |
| 侧栏同步 | 「最近分析」立即出现新会话并更新标题/预览，无需刷新 |
| 数据库 | `GET /conversations/:id/messages` 返回内容与界面完全一致（含 thinking part） |

浏览器控制台：无错误。

### 3.3 消息持久化 —— 通过

- `internal/modules/chat/service_test.go::TestStreamRunsFullPipelineAndPersists`
- 断言：user 为 `completed`、assistant 为 `completed`、text part 长度 > 50、token 用量落库、会话自动命名
- 浏览器实测：刷新后会话与全部消息完整恢复（含 thinking part）

### 3.4 取消生成与异常处理 —— 通过

| 场景 | 行为 | 证据 |
| --- | --- | --- |
| 取消生成 | `POST /runs/:id/cancel` → 保留已生成内容 → `status=cancelled` → 前端显示「已停止」 | `TestCancelStopsRunAndKeepsPartialContent`；浏览器实测：约 1s 后点击停止，207 字符部分回答保留 + 「已停止」徽标 |
| 真实供应商 4xx | 先发 `error` 事件，再 `message_complete(failed)`，最后 `done`；消息落库为 `failed` 并带原因；输入框不冻结 | `TestStreamProviderFailureMarksMessageFailed`；浏览器实测 DashScope 欠费返回红色横幅且可继续操作 |
| 重新生成 | 删除旧回答、保持线性历史，生成新回答；不产生重复提问气泡 | 浏览器实测：同一问题重新生成成功，用户气泡数量不变 |
| 无 API Key | 直接失败，不发网络请求 | `TestOpenAIAdapterRequiresAPIKey` |
| 模型覆盖 | `model_config_id` 真正生效，不再静默回落默认模型 | `TestStreamModelOverrideChoosesThatConfig` + `TestStreamInputBindsSnakeCaseJSON` |
| 参数校验 | 会话/Bot/配置不存在时返回标准 JSON 4xx（不是 200 的流里塞错误） | `chat.Handler.stream` 先 `Check()` |
| 错误可读性 | 供应商 JSON 被整理为一行中文 + 原文 + 错误码，不把原始 JSON 铺在气泡里 | `gateway/errors.go` + `errors_test.go` |

浏览器实测的用户可见错误文案（DashScope 欠费，已由原始 JSON 整理为）：

```
模型服务返回 400：Access denied, please make sure your account is in good standing.
For details, see: https://help.aliyun.com/zh/model-studio/error-code#overdue-payment（Arrearage）
```

## 4. 本轮修复的两个真实缺陷

1. **新建实体主键为空**：`Bot / Workspace / ModelConfig` 的构造函数漏了 UUID，只有种子数据显式赋值，第二次创建会主键冲突。
   - 修复：服务层补 `uuid.NewString()`，并在 `database.Open` 注册 Gorm 创建回调兜底。
   - 回归：`internal/platform/database/database_test.go`
2. **`model_config_id` 被静默忽略**：`StreamInput` 缺 JSON 标签，`model_config_id` 匹配不上 `ModelConfigID`，导致“切换模型无效 / 重新生成没用上指定模型”。
   - 修复：补 `json:"..."` 标签。
   - 回归：`internal/modules/chat/binding_test.go`

## 5. 复现命令

```bash
# 一键启动（Ctrl+C 一起停）
make dev

# 全量测试
cd mailang-server && go test ./...
cd mailang-web && pnpm typecheck && pnpm build

# 真实供应商验证（需要 DASHSCOPE_API_KEY 且账户可用）
python3 mailang-server/scripts/verify_real_provider.py

# 直接看落库结果
curl -s localhost:8787/api/v1/conversations/<id>/messages | python3 -m json.tool
```

---

## 6. P0 批次修复（7 条）

对应 `optimization-backlog.md` 的 B-01 / C-03 / C-09 / A-04 / A-05 / A-06 / E-03（另含我方批次修掉的 A-01 / A-02 / A-09 / E-04 / G-15）。

| 条目 | 改动 | 回归测试 | 进程级实测 |
| --- | --- | --- | --- |
| B-01 丢事件 | `gateway/emit()` 改为「阻塞发送 + ctx 退出」，openai / anthropic / mock 全部替换 | `TestEmitBlocksInsteadOfDropping`、`TestSlowConsumerGetsFullText`、`TestPersistedTextMatchesStreamedDeltas` | 168 个 delta，流式 504 字 = 落库 504 字 |
| C-03 流式超时 | 新增 `idleGuard`（90s 无数据即断开并报「模型响应超时」）+ 连接/响应头超时 | `TestOpenAIAdapterIdleTimeout` | — |
| C-09 上下文裁剪 | `TokenBudget()` + `TrimHistory()`，按窗口 60% 裁剪、永远保当前问题 | `TestTrimHistory*`、`TestTokenBudgetReservesOutputRoom` | — |
| A-04 Bot 软删除 | `gorm.DeletedAt`；会话新增 `bot_name/bot_avatar` 快照 | `TestSoftDeletedBotKeepsConversationSnapshot`、`TestSoftDeleteKeepsConversationReadable` | 删除后接口 404，会话仍显示「冒烟临时 Bot 🧪」 |
| A-05 历史过滤 | `History` 只取 `completed` | `TestHistoryExcludesStreamingMessages` | — |
| A-06 启动对账 | `ReconcileInterrupted(db, 2m)`，只回收超过 2 分钟的僵尸消息 | `TestReconcileInterruptedMarksStaleMessagesFailed` | 启动日志：`已对账 1 条中断消息 → failed` |
| E-03 优雅退出 | `signal.NotifyContext` + `h.Shutdown(20s)` | 手动 SIGTERM | 日志：`收到退出信号，开始优雅关闭…` → `已退出`，进程正常退出 |

### 参数优先级（同时明确下来的语义）

| 参数 | 归属 | 理由 |
| --- | --- | --- |
| `max_tokens` | **模型配置** | 属于模型预算；Bot 不再覆盖，否则设置页改值永远不生效 |
| `temperature` | **Bot 优先**，模型配置兜底 | 属于「人格」；Bot 未设置时用配置值 |

对应测试：`params_test.go`（`TestMaxTokensComesFromModelConfigNotBot`）。

### 复现命令

```bash
cd mailang-server && go test ./...        # 5 个包全绿
python3 mailang-server/scripts/smoke_p0.py # 流式完整性 + 软删除
MAILANG_HTTP_ADDR=:8790 ./bin/mailang-server &   # 然后 kill -TERM，观察优雅退出
```

---

## 7. B-04 跨实例取消（本轮新增）

原实现把 `context.CancelFunc` 放在 `chat.Service.runs` 这个进程内 map 里：多副本部署时，
`POST /runs/:id/cancel` 落到没有该 run 的实例就完全无效（表面 404，实际用户看到「点了停止没反应」）。

### 做法

新增 `ai_run` 表作为取消通道（`chat/runstore.go`）：

| 角色 | 行为 |
| --- | --- |
| 发起方（实例 A） | run 开始写 `status=running`，结束后回写 `completed/cancelled/failed` |
| 取消方（任意实例） | 只写 `cancel_requested=true`，不需要知道 run 在哪台机器 |
| 持有方（实例 A） | 每 300ms 点查一次 `cancel_requested`，为真则 `cancel()`，流随即停止 |

本机取消仍走内存 map（零延迟快路径），DB 标记只为跨实例兜底。

### 取舍

- **不引入 Redis**：单表 + 轮询已满足「取消必须生效」的正确性要求；代价是取消延迟上限 300ms。
- 每 run 约 3 次/秒点查，按 `id` 主键，压力可忽略；真需要更低延迟或更高并发时，
  把 `RunStore` 换成 Redis 实现即可，调用方（`chat.Service`）零改动。

### 验证

| 方式 | 结果 |
| --- | --- |
| `TestCancelWorksAcrossInstances` | 两个 `Service` 共享同一 DB，实例 B 取消实例 A 的 run → 消息 `cancelled`、`ai_run.status=cancelled` |
| `TestCancelUnknownRunReturnsFalse` | 未知 run 返回 `false`，前端不会误报成功 |
| 进程级实测 | 取消前 `running / 0`，取消后 `cancelled / 1`，助手消息 `cancelled` 且保留已生成内容；未知 run 返回 `{"cancelled":false}` |

```bash
cd mailang-server && go test ./internal/modules/chat/ -run Cancel -v
```

---

## 8. A-03 + 安全三件套（F-01 / F-02 / F-03 / F-06）

### A-03 工作空间统计 N+1

`ToDTO` 每个空间触发 3 次 COUNT（Bot / 会话 / 成员），列表页 N 个空间即 3N 次。新增 `ToDTOs`：
三项计数各用一条 `GROUP BY`（`workspace/service.go`，配 `bot.CountsByWorkspace` 与
`conversation.CountsByWorkspace` 两个批量方法）。

回归：`workspace/counts_test.go` 断言批量结果与逐个 `ToDTO` **完全一致**（含 0 值空间）。

### 安全：启动即校验，而不是启动后打警告

`config.Validate()` 在**连接数据库之前**执行，`MAILANG_ENV=prod` 下任一项不满足即拒绝启动：

| 规则 | 理由 |
| --- | --- |
| `MAILANG_AUTH_TOKEN` 必须非空且 ≥16 字符 | 为空等于所有接口完全开放 |
| `MAILANG_SECRET_KEY` 不得为仓库占位值，且 ≥16 字符 | 沿用默认值等于 API Key 明文存储 |
| `MAILANG_ALLOWED_ORIGINS` 不得含 `*` | 反射 Origin + 凭据是 CSRF 面 |

进程级实测（4 种不安全配置全部被拒）：

```
MAILANG_ENV=prod                        → 生产环境必须设置 MAILANG_AUTH_TOKEN
MAILANG_ENV=prod + 默认密钥              → 不能使用仓库自带的默认 MAILANG_SECRET_KEY
MAILANG_ENV=prod + token=short          → MAILANG_AUTH_TOKEN 至少需要 16 个字符
MAILANG_ENV=prod + ALLOWED_ORIGINS='*'  → 不能包含 *，请列出具体来源
```

dev 模式（默认 `MAILANG_ENV=dev`）不受影响，仍是零配置启动。

### CORS：从「反射 + 凭据」改为白名单驱动

| 场景 | Allow-Origin | Allow-Credentials |
| --- | --- | --- |
| 白名单内来源 | 回显该来源 | `true` |
| 白名单外来源 | 无（预检 403） | 无 |
| 未配白名单（仅开发） | `*` | **无** |

最后一列是本轮实测抓到的问题：首版实现里 `OriginAllowed` 在白名单为空时返回 `true`，
于是开发模式仍走了「白名单命中」分支并发出凭据——等于漏洞没关。已修正为「凭据仅在配置了白名单时发送」，
并由 `router/cors_test.go` 固化（`TestCORSWithoutAllowlistNeverSendsCredentials`）。

### F-02 常量时间比较

`bearerAuth` 改用 `subtle.ConstantTimeCompare`；测试覆盖正确 / 错误 / 前缀截断 / 无 scheme / 缺失五种输入。

### 部署侧连带改动

`deployments/docker-compose.yml` 里的密钥与 token 改为 `${VAR:?提示}` 必填——
未提供时 `docker compose config` 阶段就报错，不会起一个「能跑但不设防」的容器：

```bash
export MAILANG_SECRET_KEY=$(openssl rand -hex 24)
export MAILANG_AUTH_TOKEN=$(openssl rand -hex 24)
export MAILANG_ALLOWED_ORIGINS=http://localhost:8080
make up
```

### 验证

```bash
cd mailang-server && go test ./internal/config/ ./internal/router/ ./internal/modules/workspace/ -v
```

| 包 | 结果 |
| --- | --- |
| `internal/config` | 7 个测试全绿（校验规则 + Origin 白名单匹配） |
| `internal/router` | 3 个测试全绿（CORS 三场景 + 鉴权五种输入） |
| `internal/modules/workspace` | 批量计数与逐个查询一致 |

---

## 9. A-18 重新生成守卫 + F-08 安全响应头 + dev 强制鉴权

### A-18：先纠正原清单的措辞

原条目写「构造请求可删任意消息」——**不准确**。旧实现用 `Messages(convID, ...)` 取候选，
跨会话的 id 本就查不到，删不掉别人的消息。真实缺陷是另外两个：

1. **不校验角色**：传一个 *user* 消息 id，会先删掉用户的提问，再对着「没有问题」的上下文生成回答（数据丢失）。
2. **只搜最近 200 条**：更早的消息重新生成会静默 404。

现在的三重校验：

| 校验 | 实现 |
| --- | --- |
| 属于当前会话 | `GetMessage(ctx, convID, id)`，WHERE 带 `conversation_id` |
| 角色必须是 assistant | 否则返回「只能重新生成 AI 的回答」 |
| 必须是末尾消息 | 取最后一条比较 id，否则拒绝 |

`DeleteMessage` 的 WHERE 也补上了 `conversation_id`，作为最后一道防线。

回归（`chat/regenerate_test.go`）：拒 user 消息、拒跨会话、拒非末尾、正常替换四个用例。

### F-08：安全响应头

后端中间件统一输出，不依赖 nginx（开发态 Vite 直连也有）：

```
X-Content-Type-Options: nosniff
X-Frame-Options: SAMEORIGIN
Referrer-Policy: strict-origin-when-cross-origin
Permissions-Policy: geolocation=(), microphone=(), camera=()
```

nginx 侧补 CSP、`gzip_proxied any`；HSTS 以注释保留（compose 当前走 HTTP，启用会锁死访问）。

**这里踩到一个真 bug**：首版写成 `h := c.Response.Header` 然后 `h.Set(...)` ——
`ResponseHeader` 是值类型，Set 写到副本上，**响应里一个头都没有**。
是 `TestSecurityHeadersPresent` 断言失败才暴露的；若只做人工 curl 检查会以为已经生效。

### dev 模式强制鉴权

`RequireAuth()`：dev 默认也要求 token，未显式配置时回落到公开的开发令牌 `mailang-dev-token`
（可用 `MAILANG_DEV_AUTH=off` 显式关闭）。生产永不回落（`EffectiveToken` 在 prod 返回空并要求显式配置）。

配套改动：
- `scripts/dev.sh` 导出 `MAILANG_AUTH_TOKEN` 并把 `VITE_DEV_TOKEN` 注入 Vite
- `lib/http.ts` 的 `getToken()` 先读 localStorage，再读 `VITE_DEV_TOKEN`
- 两个验证脚本（`smoke_p0.py`、`verify_real_provider.py`）自动带 Authorization

### 进程级实测

```
无 token 访问 /api/v1/session      → 401
Bearer mailang-dev-token          → 200
Bearer wrong-token-value          → 401
/healthz（不需鉴权）                → 200
安全响应头 4 项                     → 全部出现
Vite 进程环境                       → VITE_DEV_TOKEN=mailang-dev-token
前端代理 + token                    → 200（麦浪用户，3 bots）
```

### 顺带修掉的脚本脆弱性

`smoke_p0.py` 原先取「最近一条会话」做流式测试，而最近一条可能绑着外部供应商
（本轮就撞上账户欠费的 Qwen，`status: failed`）。改为**自建会话 + 选演示模型**，
并在结束时清理。重跑结果：168 个 delta、流式 504 字 = 落库 504 字、软删除快照可读。

---

## 10. D-01 版本化迁移 + D-02 WAL + F-04 限流

### D-02：SQLite 开 WAL（并校验真的开了）

默认 rollback journal 模式下，只要有一个写事务在跑，读请求就会拿到 `database is locked`——
一个同时有多个 SSE 流写入的工作台必然踩到。

DSN 注入 `journal_mode=WAL` / `busy_timeout=5000` / `synchronous=NORMAL` / `foreign_keys=ON`，
连接后再**读回来校验**：如果库被其他工具以别的模式创建过，会显式切换并报错，
而不是「以为开了」。

**踩到的 bug**：第一版用 `strings.ReplaceAll(p, " ", "(")` 处理 `"journal_mode = WAL"`，
生成出 `_pragma=journal_mode(=(WAL)`，SQLite 直接语法错误。`TestWithSQLitePragmasPreservesUserParams`
断言 DSN 内容时立刻暴露。

### D-01：版本化迁移

之前每次启动都跑 `AutoMigrate`：代码里加个字段就隐式改表，无法审计，多实例启动可能互相踩。

现在：

| 版本 | 内容 |
| --- | --- |
| 1 | 初始 schema（Gorm 声明式，幂等） |
| 2 | 热路径索引：`idx_conv_ws_last`、`idx_msg_conv_created`（含 id 支持复合游标）、`idx_msg_status`、`idx_part_msg_order`、`idx_run_status` |

`schema_migrations` 记录已应用版本，按序执行、事务包裹。**已有部署的类型是「表都在、但
schema_migrations 为空」，所以版本 1 必须幂等** —— 测试 `TestMigrateIsIdempotent` 与
`TestMigrateAppliesOnlyNewVersions` 覆盖这两种情况（新建库 / 老库升级）。

真实库实测：`schema_migrations` 里 1、2 两条，原有数据保留。

### F-04：令牌桶限流

| 档位 | 速率 | 突发 | 适用 |
| --- | --- | --- | --- |
| 普通 | 60 次/分 | 20 | Bot/会话/设置等读接口 |
| 生成 | 30 次/分 | 5 | `/messages`、`/messages/stream` |

按客户端 IP 计数（`X-Forwarded-For` 首跳优先，适配 nginx）。超限返回 429 + `Retry-After` +
业务码 `42901`。`MAILANG_RATE_LIMIT=off` 可关。

**阈值是调过的**：最初生成档设 10 次/分、突发 3，实测「连发 4 条消息就会被拦」——
对正常对话（追问密集）太严。改为 30/5：正常对话约 10 条/分钟，仍有 3 倍余量，
同时能拦住脚本刷额度。

### 进程级实测

```
普通接口 25 连击     → 200×20 然后 429×5（突发 20 正确）
生成接口连击         → 200×4~5 然后 429
429 响应            → Retry-After: 1，{"code":42901,"message":"请求过于频繁，请稍后再试"}
PRAGMA journal_mode → wal
schema_migrations   → 1:initial_schema, 2:indexes_for_hot_paths
首页并发 5 个接口     → 全 200（不会被误伤）
```

### 一个值得记下的验证教训

第一次进程级验证显示「25 连击全 200」，看起来像限流没生效。
实际原因是**先启动了旧二进制、后 go build 覆盖文件**，端口被旧进程占着，
新代码根本没跑起来。改成分步：先 kill、再 build、再启动、再测，结果才正确。
单测当时是绿的 —— 说明**单测绿不代表部署态正确**，两者都要跑。
