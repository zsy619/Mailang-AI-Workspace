# 完整回归报告 · 2026-12-23

范围：麦浪 AI Workspace（Go + Vue 3）
覆盖：Skill UI 编辑（A6 之后）与 Bot 版本化（A6）两个新特性的全链路回归

---

## 1. 结论

**通过。** 回归过程中发现并修复了 **3 个问题**，其中 2 个是真实的功能缺陷
（全新库 Bot 没有版本快照、`/skills/tools` 路由实际不存在）。

---

## 2. 检查项与结果

### 2.1 静态检查

| 项 | 结果 |
| --- | --- |
| `gofmt -l ./internal ./cmd ./pkg` | 干净（**修了 1 处**：`skill/skill.go` 结构体标签对齐） |
| `go build ./...` | 通过 |
| `go vet ./...` | 无告警 |
| `pnpm typecheck`（vue-tsc） | 通过 |
| `pnpm build` | 通过（1847 modules） |

### 2.2 后端单测

`go test ./... -count=1` —— 14 个有测试的包全部 ok：

```
config / bot / chat / conversation / gateway / models / skill / tools /
workspace / platform{backup,database,maintenance,ratelimit} / router
```

无失败、无跳过。

### 2.3 数据库迁移演练

**演练 1：全新空库启动**

| 项 | 结果 |
| --- | --- |
| 迁移 1→11 全部应用 | ✅ |
| 种子数据 | users=1, ws=1, bots=3, skills=6, configs=3, convs=3 |
| Bot 版本快照 | **❌ 原本是 0 → 已修复，现为 3** |

**演练 2：版本 9 形态的旧库升级**

用线上库快照，手工剥回版本 9 的形态（删 `schema_migrations` 的 10/11 记录、
删 `ai_skill.workspace_id` / `builtin`、删 `ai_bot_revision` 表）：

| 项 | 结果 |
| --- | --- |
| 9 → 11 升级 | ✅ 全部应用成功 |
| `ai_skill` 补回列 + 回填 workspace_id | ✅ 6 行全部回填到默认空间 |
| `builtin` 标记 | ✅ 6 行全部为 1 |
| `ai_bot_revision` 回填 | ✅ 3 个 Bot 各一张 v1 |
| `ai_bot_skill` 结构未被误改 | ✅ 仍是无 `builtin` 的正确形态 |

### 2.4 接口巡检

在一次性演练库上跑全部路由（29 个只读 + 16 个写入）。

**只读 29 项：28 ✅ / 1 ❌**

| ❌ | 原因 |
| --- | --- |
| `GET /skills/tools` | **该路由实际不存在** —— Hertz 不允许 `/skills/tools` 与 `/skills/:id` 共存（静态段与参数段冲突），路由在启动时被直接丢掉，请求落到 `/skills/:id` 上返回 404「skill not found」 |

`GET /runs/` 的 404 是测试脚本自身的问题（该库没有 run 记录，取到空 id），不是缺陷。

**写入 16 项：13 ✅ / 3 ❌（其中 2 项是测试脚本用错了方法）**

| 项 | 说明 |
| --- | --- |
| `PATCH /providers/:id` 404 | **测试脚本用错方法**。该路由是 `PUT`，`PATCH` 只用于 `/models/:id` 改价。已用 `PUT` 复测 ✅ |
| `POST /model-configs` 期望 400 实得 404 | 测试期望写错了。404「provider not found」是正确的业务错误。用真实 provider + model 复测 → 201 ✅ |
| `POST /model-configs`（用目录外 provider） | 同上，非缺陷 |

**SSE 流式链路**

```
event: run_started → message_start → thinking_delta×2 → content_delta×N
      → usage → message_complete → done
```

事件类型与 `AGENTS.md` 规定的固定集合完全一致。消息落库正常
（user/assistant 各一条，`status=completed`，`total_tokens=611`，`cost_micros=1287`），
`ai_run` 有观测数据，**孤儿 run 计数 = 0**。

### 2.5 备份与恢复

| 项 | 结果 |
| --- | --- |
| `scripts/backup.sh` | ✅ 完整性 ok · 表数 15 · schema v11 · 写入 sha256 |
| `scripts/restore.sh` | ✅ sha256 校验一致 · 恢复到临时目标 · 复核会话数一致 |
| 校验和比对 | ✅ `301851e7…` 双向一致 |

### 2.6 数据一致性与环境

| 项 | 结果 |
| --- | --- |
| 生产库 schema 版本 | 11 |
| 生产库数据量 | bots=3, skills=6, revisions=3, bot_skill=0, convs=4, msgs=6 |
| Bot 字段完整性 | ✅ 3 个 Bot 的 name/description/system_prompt/tags 全部完整 |
| 内置 Skill 隔离 | ✅ 6 个全部 `builtin=1`、workspace 唯一 |
| 演练资源清理 | ✅ 临时库/二进制已删，8901/8902 端口无残留监听 |
| 服务重启 | ✅ 后端 :8787 健康，前端 :5174 200 |

---

## 3. 回归中发现并修复的问题

### 3.1 全新库的 Bot 没有版本快照（真实缺陷）

**现象**：在全新空库上启动，3 个种子 Bot 的版本历史是空的。

**根因**：迁移 11 的回填跑在 `Seed` 之前（`database.Open` → `Migrate` → `app.Run` → `Seed`）。
回填时种子 Bot 还不存在，所以拿不到快照。

**影响**：全新部署的用户看到「3 个 Bot，但一个版本都没有」——点开版本历史是空的，
也没得可回滚。升级场景不受影响（老 Bot 存在，回填能覆盖到）。

**修复**：新增 `internal/platform/database/seed_revision.go` 的 `seedBotRevision`，
在种子创建 Bot 后补拍一张 v1（摘要「创建 Bot」）。

**回归测试**：`seed_revision_test.go` 的 `TestSeedCreatesBotRevisions` +
`TestSeedIsIdempotent`。**已反向验证**——把修复去掉后测试以
`seeded bot "技术分析专家" has no revision snapshot` 失败。

### 3.2 `/skills/tools` 路由实际不存在（文档与实现不符）

**现象**：巡检 `GET /skills/tools` 返回 404「skill not found」。

**根因**：Hertz 不允许 `/skills/tools`（静态段）与 `/skills/:id`（参数段）同时注册，
启动时该路由被**静默丢弃**。请求落到 `/skills/:id` 上，把 "tools" 当成 skill id。

**为什么之前没发现**：当时的验证跑在**还在运行的旧进程**上——新代码根本没重启，
路由自然不存在。这正好暴露了「验证用旧进程」的隐患。

**处理**：不新增路由。已有的 `GET /api/v1/tools` 提供同样的信息（还带描述），
前端 `listTools()` 调的就是它。已修正 `skill-ui-delivery.md` 里
「新增 `/skills/tools` 接口」的错误描述，并写明 Hertz 的这个约束。

### 3.3 `gofmt` 格式偏差（轻微）

`internal/modules/skill/skill.go` 的结构体标签对齐被此前的编辑打乱，
`gofmt -l` 会报。已 `gofmt -w` 修正。

---

## 4. 本轮新增的回归测试

| 文件 | 用例 | 验证点 |
| --- | --- | --- |
| `internal/platform/database/seed_revision_test.go` | `TestSeedCreatesBotRevisions` | 种子 Bot 有 v1 快照，内容与 Bot 一致 |
| 同上 | `TestSeedIsIdempotent` | 重复 Seed 不重复建 Bot、不重复拍版本 |

---

## 5. 未覆盖的验证缺口

如实列出，不夸大：

1. **真实模型链路未跑**：DashScope 欠费（400 Arrearage），本机无 Ollama。
   Anthropic / OpenAI 的工具调用都是用 `httptest` 仿真上游验证的，
   **未与真实账户联调过**。本轮的 SSE 冒烟用的是 mock provider。
2. **真实 API Key 未验证**：`POST /model-configs/:id/test` 对 mock provider 通过，
   但对真实供应商（OpenAI / DeepSeek / Anthropic）没跑过——没有 Key。
3. **浏览器可视回归未做**：本轮聚焦后端与接口层。前端改了
   「保存后自动刷新版本列表」和「空改动不产生版本」两处，上一轮已由 browser
   子代理复验通过；本轮**没有再跑一次浏览器回归**。
4. **PostgreSQL 路径未测**：所有演练都用 SQLite。`pg_dump` / `pg_restore` 分支
   的备份脚本代码存在但没在真 PostgreSQL 上跑过。
5. **多副本部署未测**：janitor / backuper 在多实例下会各跑一遍（幂等但日志重复），
   没有分布式锁。没在多副本环境验证。
6. **并发场景未测**：没有并发写压测。SQLite 的 `database is locked` 风险在
   「同事务写 Bot 行 + 绑定表」这条路径上靠 `SetBotSkillsTx` 规避，
   但没有并发压测证实。

---

## 6. 遗留技术债（沿用）

- 备份未加密（含 API Key 密文与全部对话）
- 驳回原因未结构化（`review_note` 还是自由文本）
- Anthropic 非流式 `Chat()` 不支持工具；Gemini 适配器不存在
- `PUT /bots/:id` 是全量覆盖语义（部分更新会清空未传字段）
- Bot 版本无上限、不能命名；删除 Bot 不删版本（会留孤儿行）
- 备份/清理任务无 UI 入口
- 多副本下 janitor/backuper 无分布式锁
