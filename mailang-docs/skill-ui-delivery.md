# Skill 的 UI 编辑（创建 / 编辑 / 绑定）

日期：2026-12-23
范围：麦浪 AI Workspace · Skill 模块

---

## 1. 为什么要做这件事

在此之前，Skill 只有「目录 + 绑定」两件事：

- `GET /skills` 能列出 6 个内置 Skill
- `PUT /bots/:id/skills` 能把 Skill 绑到 Bot
- `GET /bootstrap` 会把 Skill 列表带回前端

但用户**没法自己写一个 Skill**：没有创建接口、没有编辑接口，也没有删除。更要命的是
`ai_skill` 表根本没有 `workspace_id`——Skill 是全局可见的，一个空间里写的能力会漏到另一个空间。

这两点让「Skill」这个概念停在演示阶段：后端有数据结构、有注入逻辑，但没有入口。

本轮把闭环补上：**能写、能改、能删、能停用、能绑到 Bot**，并且按工作空间隔离。

---

## 2. 后端

### 2.1 数据模型变更

`ai_skill` 增加三列：

| 列 | 类型 | 含义 |
| --- | --- | --- |
| `workspace_id` | varchar(36) | 所属工作空间，索引 `idx_skill_ws` |
| `builtin` | bool | 是否内置；内置可改不可删 |
| （已有）`kind` / `instruction` / `tool_name` | — | 上一轮 B2 已加，本次开始真正可用 |

新增迁移 **版本 10 `skill_workspace_isolation`**（`internal/platform/database/migrations.go`）：

1. `AutoMigrate` 补列
2. 按内置 Skill 名单回填 `builtin = true`
3. 历史行 `workspace_id` 回填到默认空间 `00000000-0000-4000-8000-000000004001`
4. 建索引 `idx_skill_ws`

**为什么回填到默认空间**：旧库的 Skill 是在「全局目录」时代创建的，没有归属信息。
把它们放到默认空间而不是留空，是因为留空会让 `List(workspaceID)` 查不到它们——
用户升级后会看到「自己的 Skill 全没了」，而实际上只是被过滤掉了。

### 2.2 新增接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `GET` | `/api/v1/skills` | 当前空间的 Skill 列表（已存在，改为按空间过滤） |
| `POST` | `/api/v1/skills` | 创建 |
| `GET` | `/api/v1/skills/:id` | 单个详情 |
| `PUT` | `/api/v1/skills/:id` | 更新 |
| `DELETE` | `/api/v1/skills/:id` | 删除（连带清 Bot 绑定） |
| `GET` | `/api/v1/skills/tools` | 可用工具清单（供工具型下拉）——**实际未生效，见下方说明** |
| `GET` | `/api/v1/bots/:id/skills` | Bot 绑定（已存在） |
| `PUT` | `/api/v1/bots/:id/skills` | Bot 绑定（已存在，改为空间校验） |

工具清单实际用的是已有的 `GET /api/v1/tools`（返回带描述的完整工具信息），
前端 `features/skill/api.ts` 的 `listTools()` 调的就是它。

> **为什么没有 `/skills/tools`**：Hertz 不允许 `/skills/tools` 与 `/skills/:id`
> 同时注册（静态段与参数段冲突），启动时该路由会被直接丢掉，
> 请求会落到 `/skills/:id` 上返回 404「skill not found」。
> 这是 2026-12-23 完整回归时做全路由巡检才发现的——
> 之前的验证用的是还在运行的旧进程，新路由根本没注册。
> 结论：两个接口功能重复，不值得为它改路由结构。

### 2.3 校验规则

写进 `skill.Input.Validate`：

- `name` 必填，≤ 64 字
- `kind=prompt` → `instruction` 必填
- `kind=tool` → `tool_name` 必填，且必须在工具注册表内（否则前端可以凭空造一个工具名）
- `enabled` 用 `*bool`：nil 表示不改动，false 表示显式停用。用 bool 的话更新接口分不清「没传」和「传了 false」

### 2.4 隔离规则

所有读改删都带 `workspaceID`：

- 跨空间读 → 404（当作不存在，不泄露「存在但你没权限」）
- 跨空间写/删 → 404
- 绑定别空间的 Skill → 400 `skill not found: <id>`
- `List(workspaceID)` 只返回该空间的

工具注册表通过 `skill.Service.SetAllowedTools` 注入，由 `router.New` 从 `tools.Registry.List()` 回灌。

### 2.5 内置 Skill 的特殊处理

- **可改不可删**：删除内置 Skill 返回 400「内置 Skill 不可删除，可以停用」。删了新空间就失去引导能力，用户也无从恢复。
- **新空间自动补齐**：`POST /workspaces` 会调 `skill.EnsureWorkspaceSkills`，把 6 个内置 Skill 复制到新空间（幂等，不覆盖用户改过的内容）。

---

## 3. 前端

### 3.1 新增文件

| 文件 | 作用 |
| --- | --- |
| `src/features/skill/api.ts` | CRUD + 工具清单 + Bot 绑定 |
| `src/features/skill/SkillView.vue` | Skill 管理页（`/settings/skills`） |
| `src/features/skill/components/SkillDialog.vue` | 创建/编辑弹窗 |
| `src/features/bot/components/BotSkillPicker.vue` | Bot 详情页的 Skill 多选器 |

### 3.2 修改文件

| 文件 | 改动 |
| --- | --- |
| `src/lib/types.ts` | `Skill` 类型补 `workspace_id / kind / instruction / tool_name / builtin`；新增 `SkillInput` |
| `src/app/router.ts` | 新增路由 `settings/skills` |
| `src/features/bot/BotDetailView.vue` | 引入 `BotSkillPicker` |
| `src/features/settings/ProfileView.vue` | 加「能力配置」卡片，入口到模型设置与 Skill |

### 3.3 页面交互

**Skill 管理页**（`/settings/skills`）

- 按分类分组展示，卡片显示名称、「内置」「指令型/工具型」「已停用」标签、简介
- 工具型 Skill 显示 `工具：xxx` 而不是简介
- 每行三个操作：启用/停用（勾选图标）、编辑、删除（内置项的删除按钮禁用）
- 「新建 Skill」打开弹窗；删除有二次确认弹窗

**编辑弹窗**

- 名称、图标、简介、类型、分类
- 类型选指令型 → 显示指令内容 textarea；选工具型 → 显示工具下拉
- 名称、类型相关的错误信息内联在字段下方，不弹 toast

**Bot 详情页**

- BotForm 下方新增「Skill」区块，按分类排成两列卡片
- 每张卡片左侧是复选框，选中态用 accent 边框 + 浅底
- 「保存绑定」一次性提交（`PUT /bots/:id/skills` 整体覆盖），成功弹 toast

### 3.4 设计规范对齐

全部使用 `mailang-docs/design-system.md` 的令牌：`ml-btn` / `ml-input` / `ml-select` /
`ml-textarea` / `ml-label` / `ml-hint` / `ml-card` / `ml-chip` / `ml-group-label`，
颜色只走 CSS Variables，字号统一带 `var(--ml-font-scale)`。

---

## 4. 验证

### 4.1 后端单测（新增 12 条）

`internal/modules/skill/crud_test.go`：

| 用例 | 验证点 |
| --- | --- |
| `TestCreateScopesToWorkspace` | 创建落在指定空间；别的空间列表看不到；跨空间读 404 |
| `TestCreateValidatesKind` | 指令型无内容、工具型无工具、空名字都被拒 |
| `TestCreateRejectsUnknownTool` | 工具名必须在注册表内 |
| `TestUpdateAppliesFields` | 字段「传了就改」；`enabled` nil 保持不变，显式 false 生效 |
| `TestUpdateAndDeleteAreWorkspaceScoped` | 跨空间改/删失败且不破坏原数据 |
| `TestDeleteRemovesBotBindings` | 删除连带清绑定（否则绑定查询会静默少一条） |
| `TestSetBotSkillsRejectsCrossWorkspaceSkill` | 不能绑定别空间的 Skill |
| `TestEnsureWorkspaceSkillsIsIdempotent` | 二次运行不重复创建，不覆盖用户改过的指令 |

`internal/platform/database/skill_migration_test.go`：

| 用例 | 验证点 |
| --- | --- |
| `TestMigrationBackfillsSkillWorkspace` | 手工造「迁移前」的表（无 `workspace_id` 列），迁移后补列 + 回填 + 标记内置 + 保留用户指令 |
| `TestMigrationAddsSkillWorkspaceToFreshDB` | 全新库跑通迁移 10，索引建出来 |
| `TestMigratedSkillsAreVisibleInDefaultWorkspace` | 迁移后按空间过滤生效 |
| `TestMigrateKeepsFrozenSchemaWritable` | 冻结 schema 的库升级后写入不报错（见 4.6） |

### 4.2 回归

```
go build ./...                通过
go vet ./...                  通过
go test ./internal/... -count=1   全部 ok
pnpm typecheck                通过
pnpm build                    通过
```

### 4.3 端到端（真实 HTTP，独立临时库 + 端口 8899）

```
schema_migrations 最新版本 = 10
GET  /skills            → 6 个内置 Skill，builtin=true
GET  /tools             → current_time / get_conversation_messages / list_bots / search_conversations
POST /skills            → 201，workspace_id 正确，builtin=false
PUT  /skills/:id        → 名称/指令已更新，enabled 保持
POST /skills (空指令)    → 400 「指令型 Skill 必须填写指令内容」
POST /skills (rm_rf)    → 400 「未知工具：rm_rf」
DELETE /skills/:id(内置) → 400 「内置 Skill 不可删除，可以停用」
PUT  /bots/:id/skills   → 绑定成功
新建第二个空间           → 自动补齐 6 个内置 Skill
ws2 读 ws1 的 skill      → 404
ws2 绑定 ws1 的 skill    → 400
DELETE 自定义 skill      → 成功，ai_bot_skill 中关联行归 0
```

### 4.4 线上库升级验证

真实库 `mailang-server/data/mailang.db`（版本 9 → 10）重启后：

```
schema_migrations → 10 skill_workspace_isolation
ai_skill → 6 行，workspace_id 全部为默认空间，builtin 全部为 1
GET /api/v1/skills → 6 条
GET /api/v1/bootstrap → skills: 6, stats.skills: 6
```

### 4.5 浏览器可视验证

browser 子代理（会话 `7ccc1cdf-813f-4414-a2f6-46af0b9ab253`）验证结果：

1. 列表渲染正常：6 个内置 Skill，按产品/写作/研发分组，每项显示名称 + 「内置」「指令型」标签 + 简介；内置 Skill 的删除按钮为 disabled
2. 「新建 Skill」弹窗字段完整：名称、图标、简介、类型、分类、指令内容、启用开关
3. 切到「工具型」后出现工具下拉，选项为 current_time / get_conversation_messages / list_bots / search_conversations
4. 创建「UI 验证用 Skill」成功，toast 提示正确，列表变 7 个，新 Skill 出现在研发分组且无「内置」标签
5. 删除确认弹窗文案正确，删除后列表回到 6 个

**但第 5 步的 Bot 绑定报 500**：`table ai_bot_skill has no column named builtin`。
根因见下一节。修复后由第二个子代理（`6d3c9420-9076-4f96-8795-b812e99e6dbf`）复验。

### 4.6 发现并修复的线上缺陷：`ai_bot_skill` 缺列

**现象**：Bot 详情页点「保存绑定」→ 500，绑定无法持久化。

**根因**：给 `Skill` 结构体加 `Builtin` 字段时，编辑操作的匹配片段在 `Skill` 与 `BotSkill`
两个结构体里都存在，于是 `Builtin` 字段被误加到了 `BotSkill` 上。

**为什么单测没拦住**：所有 skill 单测都用 `db.AutoMigrate(...)` 建库，
AutoMigrate 会自动补列，结构体多一个字段它就多建一列，永远不会报错。
而**线上库的 schema 是在版本 9 时被冻结的**——`ai_bot_skill` 的表结构没有 `builtin` 列。
结构体多字段 ≠ 线上表多列，Gorm 写入时就会报 `no such column`。

**修复**：
1. 从 `BotSkill` 结构体移除误加的 `Builtin` 字段
2. 迁移 10 的 `AutoMigrate` 改为同时迁 `Skill{}` 与 `BotSkill{}`，
   保证「结构体 ↔ 线上表」在版本 10 之后一致

**回归测试**（`internal/platform/database/skill_migration_test.go`）：

`TestMigrateKeepsFrozenSchemaWritable` —— 造一个「版本 1–9 已应用、`ai_bot_skill`
表结构是当时的样子」的库，跑迁移，然后真往两张表插一行。

这个测试**经反向验证**：把 `Builtin` 字段重新加回 `BotSkill` 后，
它会以生产上完全一样的报错失败：

```
--- FAIL: TestMigrateKeepsFrozenSchemaWritable (0.01s)
    skill_migration_test.go:169: insert bot_skill: SQL logic error: table ai_bot_skill has no column named builtin (1)
```

**教训**（已写入本节）：用 AutoMigrate 建库的单测，抳不出「结构体与线上 schema 不一致」
这类缺陷。要覆盖它，测试必须**只跑 Migrate**，并造出与线上同形态的冻结 schema。

### 4.7 修复后的复验

第二个 browser 子代理（会话 `6d3c9420-9076-4f96-8795-b812e99e6dbf`）复验结果：

1. Skill 区块存在，按分类（产品/写作/研发）排列卡片，左侧为复选框样式（`button` + `aria-pressed`），右侧「保存绑定」
2. 勾选「代码分析」→ 保存：`PUT /api/v1/bots/.../skills` 返回 **200**，`{"skill_ids":["2a9ec52e-..."]}`，toast 显示「Skill 绑定已保存」
3. **F5 刷新后仍为勾选状态**（`aria-pressed=true`）—— 确认绑定真的持久化到后端，不是只改了本地 state
4. 取消勾选 → 保存：返回 200 `{"skill_ids":[]}`；再次刷新确认未勾选

### 4.8 环境最终状态

```
ai_skill         → 6 行（均为内置）
ai_bot_skill     → 0 行（验证用的绑定已清理）
GET /api/v1/skills → 6 条
```

### 4.9 尚存的验证缺口

- **真实模型下 Skill 指令是否真的生效**：本轮只验证了「绑定能写入」与「后端
  `PromptInstructions` 会拼进系统提示词」（单测覆盖）。没有真实 API Key，
  没能跑一次带 Skill 的真实对话。
- **多空间切换时的 Skill 隔离**：只在 API 层验证（ws2 读 ws1 → 404、绑定被拒），
  未在 UI 上切换空间看列表变化。

---

## 5. 遗留

- **备份未加密**：备份文件含全部对话与 API Key 密文，仍是明文 SQLite
- **驳回原因未结构化**：`review_note` 还是自由文本，没有标签体系
- **Anthropic 非流式 `Chat()` 不支持工具**：只流式路径接了
- **Gemini 适配器不存在**：`protocol=gemini` 可配置但没有实现
- **Skill 无版本历史**：改了就改了，无法回滚（Bot 侧的 A6 版本化已交付，见 `bot-revision-delivery.md`；Skill 自身仍无版本）
- **删除 Skill 是硬删除**：绑定了的 Bot 会立即失去该能力，没有「回收站」概念
