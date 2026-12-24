# A6 · Bot 版本化与一键回滚

日期：2026-12-23
范围：麦浪 AI Workspace · Bot 模块

---

## 1. 为什么要做这件事

Bot 的 `system_prompt` 是整个平台里最需要版本化的东西。它是手写的长文本，
改坏了、或者不小心把一段提示词删了，之前的版本就再也找不回来了——`PUT /bots/:id`
是覆盖式的，写完就没痕迹。

Skill 绑定也是同一类问题：绑错了工具、或者把精心挑的技能组合弄丢了，
同样没有退路。

LoopForge 侧的对应实现是 `AgentDefinition.version` + `GET /revisions` + `POST /restore`。
本轮把这套东西落到麦浪的 Bot 上。

---

## 2. 数据模型

新增表 `ai_bot_revision`：

| 列 | 类型 | 含义 |
| --- | --- | --- |
| `id` | varchar(36) | 主键 |
| `bot_id` | varchar(36) | 所属 Bot，索引 |
| `workspace_id` | varchar(36) | 冗余存一份，用于空间隔离 |
| `version` | int | 版本号，`(bot_id, version)` 唯一 |
| `payload` | text | JSON 快照 |
| `summary` | varchar(255) | 一句话摘要（改了哪些字段） |
| `created_by` | varchar(36) | 操作者 |
| `created_at` | datetime | 创建时间 |

`payload` 的结构（`bot.Snapshot`）= Bot 自身字段的子集 + **Skill 绑定**：

```json
{
  "name": "技术分析专家",
  "avatar": "🧠", "description": "…", "system_prompt": "…",
  "model_config_id": "…", "image_model_config_id": "…", "video_model_config_id": "…",
  "temperature": 0.4, "max_tokens": 4096, "welcome_message": "…",
  "allow_tools": false, "require_review": false,
  "tags": ["研发", "架构"],
  "skill_ids": ["…"]
}
```

**为什么快照要含 Skill 绑定**：绑定关系存在另一张表里，但用户心智里
「这个 Bot 配置成什么样」是一件事。回滚时漏掉绑定，会留下一个
「提示词退回去了、技能没退回去」的半吊子状态。

---

## 3. 语义

### 3.1 版本记的是「变更后」的状态

- v1 = 创建时的配置
- v2 = 第一次修改后的配置
- …
- 最新的一条 = 当前生效的配置

### 3.2 什么会产生新版本

| 动作 | 是否产生版本 |
| --- | --- |
| 创建 Bot | ✅ v1 |
| 修改 Bot（真的有变化） | ✅ |
| 修改 Bot（没有任何变化） | ❌ 不产生 |
| 调整 Skill 绑定 | ✅ |
| 回滚 | ✅（摘要为「回滚到 vN」） |

**空改动不产生版本**：否则每次点「保存」都会多一条「保存（无变化）」的垃圾记录，
版本列表很快就没法看了。这条是浏览器验证时发现并补上的。

### 3.3 回滚是可逆的

回滚到 vN 时：先把 vN 的内容写回 Bot，再拍一张新快照（版本 N+1，摘要「回滚到 vN」）。
因此「回滚错了」还能再退回去——回滚到回滚之前的那一版即可。

### 3.4 回滚时的边界处理

| 情况 | 处理 |
| --- | --- |
| 快照里的 Skill 已被删除 | 跳过，不绑回（绑了也查不到，只留脏数据） |
| 快照里的模型配置已删除/禁用 | 保留当前值，不阻断回滚（用户想退的是提示词，不是模型） |
| 版本号不存在 | 404，不是静默成功 |

---

## 4. 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `GET` | `/api/v1/bots/:id/revisions` | 版本列表（新版本在前） |
| `GET` | `/api/v1/bots/:id/revisions/:version` | 某个版本的完整快照 |
| `POST` | `/api/v1/bots/:id/revisions/:version/restore` | 回滚 |

列表项：

```json
{ "id": "uuid", "bot_id": "uuid", "version": 2,
  "summary": "修改了 系统提示词", "changed": ["系统提示词"],
  "created_by": "", "created_at": "2026-12-23T09:30:40Z",
  "skill_count": 1, "current": true }
```

`changed` 是该版本与**上一版**的差异字段（中文名）。
列表不带 `payload`：快照可能上千字，列表只需要元信息。

---

## 5. 后端实现

### 5.1 模块边界

`internal/modules/bot/revision.go`：

```go
// SkillBinder 是 Bot 模块需要的 Skill 能力。
type SkillBinder interface {
	BotSkillIDs(ctx context.Context, botID string) ([]string, error)
	SetBotSkillsTx(ctx context.Context, tx *gorm.DB, workspaceID, botID string, skillIDs []string) error
	ExistingSkillIDs(ctx context.Context, workspaceID string, skillIDs []string) ([]string, error)
}
```

用接口而不是直接依赖 skill 包：bot 只关心「绑了哪些 Skill」与「把绑定改成这样」，
不该知道 Skill 表长什么样。反向依赖会成环（skill 已经依赖 bot）。

反向调用（skill → bot 记版本）同样用接口：`skill.RevisionRecorder`，
由 `skill.Handler.SetRevisionRecorder(botSvc)` 注入。

### 5.2 同事务写入（SQLite 锁）

`SetBotSkillsTx` 必须在**同一个事务**里写绑定表。原因是：
SQLite 下一个写事务持有锁时，另一个连接再开事务写同一张表会直接
`database is locked`。回滚要同时改 Bot 行与绑定表，两者必须原子。

最初的实现是 `SetBotSkills`（自己开事务），在回滚路径上会撞上这个锁——
已改成事务版本。

### 5.3 迁移 11 `bot_revisions`

1. `AutoMigrate(&botmod.Bot{}, &botmod.Revision{})`
   —— 同时迁 `ai_bot`。只建新表不管 `ai_bot` 的话，将来给 `ai_bot` 加字段时
   线上表会缺列，与上一轮 `ai_bot_skill` 缺列是同一类问题。
2. 建索引 `idx_bot_revision_bot (bot_id, version DESC)`、`idx_bot_revision_ws`
3. **回填**：给每个已有 Bot 拍一张 v1（摘要「历史版本（升级前）」）
   —— 不拍的话，老 Bot 升级后版本历史是空的，用户第一次点「回滚」会发现
   「没有可回滚的版本」。

回填幂等：已有版本记录的 Bot 直接跳过。

---

## 6. 前端

### 6.1 新增

| 文件 | 作用 |
| --- | --- |
| `src/features/bot/components/BotVersionHistory.vue` | 版本历史区块 |

### 6.2 修改

| 文件 | 改动 |
| --- | --- |
| `src/lib/types.ts` | 新增 `BotRevision` / `BotRevisionDetail` |
| `src/features/bot/api.ts` | 新增 `listBotRevisions` / `getBotRevision` / `restoreBotRevision` |
| `src/features/bot/BotDetailView.vue` | 引入版本历史区块；保存后刷新版本列表；回滚后重拉表单 |
| `src/features/bot/components/BotSkillPicker.vue` | 绑定变更后通知父组件刷新 |

### 6.3 交互

Bot 详情页 BotForm 下方、Skill 区块下方：

- 每行一个版本：`v2` 徽标 + 摘要 + 「当前」标签 + 「改了 X、Y」+ 相对时间 + Skill 数量
- 「查看」→ 弹窗显示该版本的完整配置（名称、Temperature、系统提示词全文、标签、开关状态）
- 「回滚」→ 二次确认 → 执行
- 当前版本的「回滚」按钮禁用

**回滚后表单要重拉**：库里已经是回滚后的值，页面还显示旧值会误导用户。
`BotDetailView.onRestored()` 会重新 `getBot` 并回填表单。

**保存后版本列表要自动刷新**：这是浏览器验证发现的第二个问题——
原先要手动点「刷新」才看到新版本，用户会以为「保存没生效」。
现由 `refreshKey` 驱动：Bot 保存、Skill 绑定变更都会触发刷新。

---

## 7. 验证

### 7.1 后端单测（新增 11 条）

`internal/modules/bot/revision_test.go`：

| 用例 | 验证点 |
| --- | --- |
| `TestCreateRecordsInitialRevision` | 创建即有 v1，摘要「创建 Bot」 |
| `TestUpdateRecordsNewRevision` | 修改产生 v2；v2 快照是改后内容，v1 保留原内容；摘要提到「系统提示词」 |
| `TestRestoreWritesBackAndRecordsRevision` | 回滚真的写回配置，并产生 v3 |
| `TestRestoreIsReversible` | 回滚到 v1 后能再回滚到 v2，拿到原来的提示词 |
| `TestRestoreAlsoRollsBackSkillBindings` | 回滚把 Skill 绑定一起退回去 |
| `TestRestoreSkipsDeletedSkills` | 已删除的 Skill 不会被绑回 |
| `TestRevisionsAreWorkspaceScoped` | 跨空间读/回滚都失败 |
| `TestRestoreUnknownVersionFails` | 不存在的版本报错 |
| `TestNoOpUpdateDoesNotCreateRevision` | 空改动不产生版本 |
| `TestRealUpdateStillCreatesRevision` | 真有改动仍产生版本 |

`internal/platform/database/skill_migration_test.go`（新增 2 条）：

| 用例 | 验证点 |
| --- | --- |
| `TestMigrationBackfillsBotRevisions` | 迁移 11 给已有 Bot 回填 v1，内容正确（name/prompt/tags） |
| `TestMigrationBackfillIsIdempotent` | 重复执行迁移 11 不会拍多张 |

### 7.2 回归

```
go build ./...                通过
go vet ./...                  通过
go test ./internal/... -count=1   全部 ok（14 个包）
pnpm typecheck                通过
pnpm build                    通过
```

修完空改动问题后，多个既有测试夹具需要补 `ai_bot_revision` 建表
（`chat` / `workspace` / `tools` / `bot` 四个包的 `AutoMigrate` 列表）。

### 7.3 端到端（真实 HTTP + 真实库）

线上库从版本 10 升到 11：

```
schema_migrations → 11 bot_revisions
ai_bot_revision → 3 行（3 个 Bot 各一张 v1，摘要「历史版本（升级前）」）
```

接口验证：

```
GET  /bots/:id/revisions                → v1（current）
PUT  /bots/:id（改提示词）               → 生成 v2「修改了 系统提示词」
PUT  /bots/:id/skills（绑 Skill）       → 生成 v3「调整 Skill 绑定」，changed=['Skill 绑定']
POST /bots/:id/revisions/1/restore      → 提示词退回 v1，绑定同时被清空
                                        → 生成 v4「回滚到 v1」
POST /bots/:id/revisions/3/restore      → 绑定恢复（回滚可逆）
```

### 7.4 浏览器可视验证

browser 子代理（会话 `4394f031-5506-4295-bcb8-7162896ff8c4`）7 步全过：

1. 版本历史区块存在，v1 带「当前」标签，「回滚」按钮 disabled ✅
2. 「查看」弹窗内容齐全（名称、Temperature、系统提示词全文、标签、开关状态）✅
3. 改提示词保存 → toast「已保存」✅
4. 刷新后 2 条记录，v2 变更字段含「系统提示词」，v2 的回滚按钮可用 ✅
5. 点 v1「回滚」→ 二次确认弹窗文案正确 → toast「已回滚到 v1」，textarea 内容恢复 ✅
6. 回滚后 3 条记录，v3 摘要含「回滚到 v1」✅

**发现并修复的两个问题**：

- 保存/回滚后版本列表不自动刷新 → 加 `refreshKey` 联动
- 空改动也生成版本 → 后端加空改动短路

### 7.5 修复后的复验

第二个 browser 子代理（会话 `5ba57dd0-0e24-44e6-abbd-bfd8d068414a`）复验：

1. 初始 1 条记录（v1）✅
2. 改提示词保存 → toast「已保存」✅
3. **不点刷新**直接看版本历史 → **已自动多出 v2**，摘要「修改了 系统提示词」，标记「当前」✅
   （这是本次复验的重点：自动刷新生效）
4. 内容不变再点一次「保存」→ toast「已保存」，版本历史**仍为 2 条**，
   **未出现「保存（无变化）」记录** ✅
5. 点 v1「回滚」→ 确认 → toast「已回滚到 v1」，textarea 恢复原始内容，
   版本历史变为 3 条，v3 摘要含「回滚到 v1」✅

清理后：3 个 Bot 各一张 v1，Bot 字段完整，`ai_bot_skill` 为空。

### 7.6 一次意外事故（功能价值的现场证明）

验证过程中，我用 `PUT /bots/:id` 只传了 `{"name":"技术分析专家"}`，
结果后端把 `system_prompt` / `description` / `tags` 全清空了
（`Update` 对未传字段是「传了就改」的覆盖语义，不是不改）。

**一次 `POST /revisions/1/restore` 就完整恢复了**——这正是这个功能存在的意义。
已确认线上库最终状态：3 个 Bot 各一张 v1、字段完整、绑定表为空。

（顺带发现：`PUT /bots/:id` 的覆盖语义本身是个坑——部分更新会清空未传字段。
这不是本轮引入的，但值得后续改成 PATCH 语义或字段级指针。）

---

## 8. 遗留

- **`PUT /bots/:id` 是全量覆盖语义**：只传部分字段会清空其余字段。
  本轮没改（改了会动前端表单逻辑），但它比版本化更容易造成损失。
- **版本没有上限**：改 1000 次就有 1000 个版本，旧的没有清理策略。
- **版本没有命名/备注**：用户没法给某个版本起名，只能看自动生成的摘要。
- **跨 Bot 比较**：只能逐个 Bot 看版本，没有全局的「这个 Bot 改过什么」视图。
- **删除 Bot 不删版本**：`ai_bot_revision` 会留孤儿行（Bot 硬删除后）。
  当前没有清理任务。
- **备份未加密、驳回原因未结构化、Anthropic 非流式不支持工具、Gemini 适配器缺失**（沿用之前的技术债清单）
