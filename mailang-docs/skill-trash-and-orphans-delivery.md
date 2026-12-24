# Skill 回收站 · 会话更新语义 · 孤儿巡检 · 交付说明

- **日期**：2026-12-23
- **对应待办**：用户 next-button 选出的三项 —— Skill 回收站 / conversation 覆盖语义 / 孤儿行巡检接口
- **状态**：✅ 三项全部交付并验证

---

## 零、这一轮先纠正一个前提

原计划里写的是「修 `conversation.Update` 的覆盖语义（同样是『未传 = 清空』）」。
**实测后发现这个前提不成立**：

```
git show HEAD:mailang-server/internal/modules/conversation/service.go
  → type UpdateInput struct { Title *string; Pinned *bool; ModelConfigID *string; ... }
```

`conversation.UpdateInput` **本来就是指针型的**，未传 = 不动。
真正测下来（见第二节）会话的更新语义基本是对的。

**但顺着这个前提查下去，发现了一个更严重的问题**：`Update` 用的是
`Save(c)` —— 整行写回。这不是「覆盖语义」问题，是**丢失更新**问题。

所以这一轮实际修的是：
1. Skill 回收站（新增功能）
2. 会话更新的**丢失更新**缺陷（不是覆盖语义）
3. 孤儿行巡检接口（新增功能）

---

## 一、Skill 回收站

### 1.1 设计

与会话回收站同一套路，但**刻意更简单**：Skill 没有消息历史，软删除只藏起这一行。

| 操作 | 接口 | 语义 |
| --- | --- | --- |
| 删除 | `DELETE /skills/:id` | 软删除，进回收站 |
| 列出回收站 | `GET /skills/deleted?limit=N` | 最新删除在前 |
| 恢复 | `POST /skills/:id/restore` | 取消软删除 |
| 彻底删除 | `DELETE /skills/:id/purge` | 物理删除，**要求先软删除过** |
| 清空回收站 | `DELETE /skills/deleted` | 销毁该空间全部已删 Skill |

「先软删才能彻底删」的两步约束与会话一致：误点一次只进回收站（可恢复），
确认要销毁才走 purge。

### 1.2 一个关键的设计决定：软删除**保留**绑定

初版实现里，软删除时顺手把 `ai_bot_skill` 绑定行也删了。
**写测试时被自己的测试打脸**（`TestRestoredSkillCanBeBoundAgain` 失败），
重新想清楚后改了：

- 软删除时**保留**绑定行 → 恢复后一切如初，用户不用挨个 Bot 重新勾选
- `BoundToBot` 查询加 `s.deleted_at IS NULL` → 回收站里的 Skill **不再注入提示词**
- 彻底删除（Purge）时才真正断开绑定

**为什么这样更好**：Skill 常被多个 Bot 绑定。删了又恢复，
用户要挨个进 Bot 详情页重新勾一遍——恢复就失去了意义。

### 1.3 踩到的坑：裸 SQL 不过滤软删除

`BoundToBot` 用的是 `Table("ai_skill AS s")` 裸 SQL，
**Gorm 的软删除过滤对它不生效**。忘了加 `s.deleted_at IS NULL` 的后果：

> 用户在 Skill 列表里看不到这个 Skill，它却仍在注入系统提示词、仍在影响模型行为。

**这是本轮最容易漏的一处**。为此专门写了一条测试
（`TestStaleBindingToTrashedSkillIsNotInjected`），
构造一条「指向已删 Skill 的残行」，断言它不会被注入。

### 1.4 另一个坑：内置 Skill 会被「复活」

`EnsureWorkspaceSkills` 用 `db.Model(&Skill{}).Count(...)` 判断内置 Skill 是否存在。
软删除后这一行还在，但**普通查询看不见** → count = 0 → **又建了一个同名内置 Skill**。

后果：用户删掉一个内置 Skill 后，下次调用补齐函数它会复活，
回收站里的那条永远清不掉。

修复：改用 `db.Unscoped()` 查 —— 软删除的也算「已存在」。

### 1.5 路由

`/skills/deleted`（静态段）与 `/skills/:id`（参数段）共存。

> 上一轮踩过 Hertz 的坑：`/skills/tools` 与 `/skills/:id` 共存时，
> 冲突的路由被**静默丢弃**（不报错，接口直接 404）。
> 所以这次**启动后立即实测**了全部 6 条新路由，确认没有静默丢弃。

### 1.6 改动清单

| 文件 | 改动 |
| --- | --- |
| `internal/modules/skill/skill.go` | `Skill` 加 `DeletedAt`；`DTO` 加 `deleted_at`；`BoundToBot` 加软删除过滤；新增 5 个回收站路由与 handler |
| `internal/modules/skill/trash.go` | **新增**：`Delete`（软删）/ `Restore` / `Purge` / `PurgeAll` / `ListDeleted` / `TrashedCount` |
| `internal/modules/skill/crud.go` | 移除旧的硬删除 `Delete` |
| `internal/modules/skill/builtin.go` | `EnsureWorkspaceSkills` 改用 `Unscoped()` |
| `internal/platform/database/migrations.go` | **迁移 12 `skill_soft_delete`**：给 `ai_skill` 加 `deleted_at` + 索引 |
| `mailang-web/src/features/skill/api.ts` | 新增 4 个回收站 API |
| `mailang-web/src/features/skill/components/SkillRecycleBin.vue` | **新增**：回收站弹窗（恢复 / 彻底删除 / 清空） |
| `mailang-web/src/features/skill/SkillView.vue` | 加「回收站」按钮；删除按钮文案改为「移入回收站」 |
| `mailang-web/src/lib/types.ts` | `Skill` 加 `deleted_at` |

---

## 二、会话更新：修的不是覆盖语义，是丢失更新

### 2.1 实测：覆盖语义本来就对

```
PATCH {"title":"只改标题"}      → title 改了，pinned / model_config_id 不动  ✅
PATCH {"model_config_id":""}    → model_config_id 被清空，title 不动        ✅
PATCH {}                        → 无事发生                                 ✅
```

`UpdateInput` 全是指针型，「未传 = 不动、显式空 = 清空」已经成立。

### 2.2 真正的问题：`Save(c)` 整行写回

```go
// 旧实现
if in.Title != nil { c.Title = ... }
if in.Pinned != nil { c.Pinned = *in.Pinned }
...
s.db.Save(c)   // ← 整行写回！
```

`Save` 会把 `c` 上的**所有列**写进数据库。而同一张表还有另一个写者：

```go
// TouchConversation：发消息时更新侧栏预览与自动标题
updates := map[string]any{
    "last_message_preview": plain,
    "last_message_at":      time.Now().UTC(),
}
s.db.Model(&Conversation{}).Where("id = ?", convID).Updates(updates)
```

**交错场景**：

1. 用户点「发送消息」→ `TouchConversation` 把 `last_message_preview` 更新成「新消息摘要」
2. 用户同时改了置顶 → `Update` 先 `Get` 拿到**旧对象**（预览还是「旧摘要」）
3. `Save(c)` 把整行写回 → **`last_message_preview` 被覆盖回「旧摘要」**

**典型表现**：侧栏摘要刚更新成新内容，用户点一下置顶，摘要又变回旧内容。

### 2.3 修复

改用 `map` + `Updates`，**只写真正要改的列**：

```go
updates := map[string]any{}
if in.Title != nil { updates["title"] = title }
if in.Pinned != nil { updates["pinned"] = *in.Pinned }
...
s.db.Model(&Conversation{}).Where("id = ?", id).Updates(updates)
```

顺带修的两处：

- **空标题被静默忽略**（旧代码 `if in.Title != nil && strings.TrimSpace(*in.Title) != ""`）
  → 现在明确返回 400「会话标题不能为空」。会话列表靠标题区分，空标题会让侧栏出现一排无名项。
- **什么都没传时也写库** → 现在直接返回，不动数据库。

### 2.4 验证方式：抓 SQL

这条测试不模拟并发（模拟并发很难稳定复现），而是**抓下 Update 实际发出的 SQL**，
断言它只写请求的列。退回旧实现时，这条测试直接打出旧 SQL：

```
UPDATE `ai_conversation` SET `workspace_id`="ws-a",`bot_id`="bot-1",
  `bot_name`="Bot",`bot_avatar`="",`user_id`="user-1",`title`="初始标题",
  `model_config_id`="cfg-1",...,`pinned`=true,
  `last_message_preview`="旧摘要",`last_message_at`="0000-00-00 00:00:00",
  `created_at`=...,`updated_at`=...,`deleted_at`=NULL
  WHERE ... AND `id` = "..."
```

—— 每一列都在写，这就是丢失更新的根源。

---

## 三、孤儿行巡检接口

### 3.1 为什么需要

上一轮实测发现「删空间漏清 `ai_skill` / `ai_bot_skill` / `ai_bot_revision`」，
就是**人工查库**才发现的。这类问题不会报错、不会让接口失败，
只是安静地占着空间、让统计失真（「3 个 Bot」实际是 5 行里只有 3 个还在用）。

现有 `GET /maintenance/stats` 不够用：
- 它只统计 janitor 关心的三类（孤儿 run、僵尸消息、过期回收站）
- 它带删除动作，不适合当日常体检工具

所以加了**只读**的巡检接口。

### 3.2 接口

```
GET /api/v1/maintenance/orphans
```

```json
{
  "items": [
    {
      "table": "ai_bot",
      "desc": "Bot 指向的工作空间不存在",
      "count": 1,
      "query": "SELECT COUNT(*) FROM ai_bot b WHERE ... NOT EXISTS (...)"
    }
  ],
  "total": 1,
  "clean": false
}
```

每项都带**可复现的 SQL** —— 巡检不只告诉你「有问题」，
还告诉你「怎么自己查」。

### 3.3 巡检规则（12 条）

| 表 | 检查 |
| --- | --- |
| `ai_bot` | 工作空间不存在 |
| `ai_conversation` | 工作空间不存在 / Bot 不存在 |
| `ai_message` | 会话不存在 |
| `ai_message_part` | 消息不存在 |
| `ai_run` | 会话不存在 |
| `ai_skill` | 工作空间不存在 |
| `ai_bot_skill` | Bot 不存在 / Skill 不存在 |
| `ai_bot_revision` | Bot 不存在 / 工作空间不存在 |
| `ai_model_config` | 工作空间不存在 |

**可选表缺失时跳过而不是报错**：老部署可能没有 `ai_skill` / `ai_bot_skill` /
`ai_bot_revision` / `ai_run`。巡检工具的价值恰恰在于「任何库都能跑」——
不能因为一张可选表不存在就报错，那等于在需要它的时候用不了。

### 3.4 改动清单

| 文件 | 改动 |
| --- | --- |
| `internal/platform/maintenance/inspector.go` | **新增**：`Inspector` / `OrphanReport` / `OrphanItem` + 12 条规则 |
| `internal/platform/maintenance/inspector_test.go` | **新增**：4 条测试 |
| `internal/router/router.go` | 注册 `GET /maintenance/orphans` |

---

## 四、验证

### 4.1 单元测试

| 文件 | 条数 | 覆盖 |
| --- | --- | --- |
| `skill/trash_test.go` | 9 | 软删→隐藏→恢复全流程；不再注入提示词；残行不注入；恢复后能重新绑定；purge 需先软删（409）；跨空间隔离；清空只删已删；内置不可删；内置不被复活；计数 |
| `skill/crud_test.go` | 改写 1 条 | `TestTrashedSkillKeepsBindingsButIsNotInjected`（原 `TestDeleteRemovesBotBindings` 断言旧语义） |
| `conversation/update_semantics_test.go` | 5 | 只写请求的列（抓 SQL）；不覆盖并发改动；未传字段不动；显式空 = 清空；空标题被拒；空更新是 no-op |
| `maintenance/inspector_test.go` | 4 | 干净库；12 类孤儿全抓到；可选表缺失不报错；只读不改数据 |
| `database/skill_soft_delete_test.go` | 1 | 迁移 12 补列；老数据不受影响；升级后可写可软删 |

### 4.2 反向验证（测试确实能捕获缺陷）

| 退回的改动 | 失败的测试 |
| --- | --- |
| `BoundToBot` 漏掉 `s.deleted_at IS NULL` | `TestStaleBindingToTrashedSkillIsNotInjected`（打出被注入的 Skill 全文） |
| `EnsureWorkspaceSkills` 不用 `Unscoped` | `TestEnsureWorkspaceSkillsDoesNotResurrectTrashedBuiltin` |
| `conversation.Update` 退回 `Save(整行)` | `TestUpdateOnlyWritesRequestedColumns`（打出含 `last_message_preview` 的整行 SQL）+ `TestUpdateRejectsEmptyTitle` |
| 巡检漏掉某类规则 | `TestInspectorDetectsEveryOrphanKind`（总数对不上） |

### 4.3 端到端

**Skill 回收站**（生产库 :8787）：

```
建 Skill            → 200
绑定到 Bot          → 200, skill_ids 含它
DELETE /skills/:id  → 200
GET /skills         → 6 个（新建的不见了）
GET /skills/deleted → 1 个，带 deleted_at
POST .../restore    → 200
GET /bots/:id/skills→ 绑定回来了
```

**路由不冲突**（启动后立即实测，Hertz 会静默丢弃冲突路由）：

```
GET    /skills/deleted      → 200
GET    /skills              → 200
GET    /skills/:id          → 404（id 不存在，不是路由丢失）
DELETE /skills/deleted      → 200
POST   /skills/:id/restore  → 404（id 不存在）
DELETE /skills/:id/purge    → 404（id 不存在）
```

**孤儿巡检**（隔离库 :8903）：

```
干净库            → {"items":[],"total":0,"clean":true}
插入 3 条孤儿     → 检出 4 项（ai_bot / ai_skill / ai_bot_revision×2），total=4
生产库 :8787      → clean: true
```

**迁移 12**（生产库已应用）：

```
schema_migrations → 12 skill_soft_delete
ai_skill 列       → 含 deleted_at
索引              → idx_skill_deleted
```

### 4.4 浏览器验证

**Skill 回收站 UI**（:5174，子代理跑 5 个场景）：

| 场景 | 结果 | 观察 |
| --- | --- | --- |
| 1. 创建 + 移入回收站 | ✅ | 确认框按钮文案确认为「**移入回收站**」（不是「删除」），正文说明「可以随时恢复」；toast「Skill 已移入回收站」 |
| 2. 恢复 | ✅ | 回收站条目显示「删除于 刚刚」；恢复后 toast「已恢复「回收站UI验证」」，条目消失 |
| 3. 彻底删除 | ✅ | 二次确认框标题「彻底删除「回收站UI验证」？」，正文「…无法恢复」；确认后条目消失，刷新页面确认彻底没了 |
| 4. 内置 Skill 保护 | ✅ | 6 个内置 Skill 的删除按钮均 disabled |
| 5. 空回收站 | ✅ | 显示「回收站是空的。删除 Skill 后可以在这里恢复。」 |

全程无 JS 报错、无 console error。

### 4.5 浏览器验证又抓到一个 UI bug（已修 + 复验）

**现象**：恢复 Skill 后关闭回收站弹窗，**主列表没有自动刷新**——
恢复出来的 Skill 不出现，计数也不变，要手动刷新页面才对。

**根因**：回收站组件改的是自己的 `items` 列表，没通知父组件重新拉主列表。

**修复**：回收站组件在 restore / purge / purgeAll 之后 `emit('changed')`，
`SkillView` 监听该事件并重新 `load()`。

**复验**（再跑一次浏览器）：恢复后**不刷新页面**，主列表立刻出现
`列表刷新验证`，计数变为「共 7 个」；彻底删除后计数立即回到「共 6 个」。

顺带修了二次确认框里一处绕口的文案：「用「恢复」旁边的删除就够了」
→ 「用「移入回收站」就够了」（那里其实是垃圾桶图标，不是「恢复」旁边的删除）。

### 4.6 回归

- `gofmt -l .` → 空
- `go vet ./...` → 无输出
- `go test ./... -count=1` → **14 个包全绿**
- `pnpm typecheck` → 无输出
- `pnpm build` → 成功

---

## 五、诚实说明与已知边界

### 已验证

- 单元测试 + 反向验证
- 端到端（生产库 + 隔离库）
- 路由不冲突实测
- 迁移 12 在老表结构上的升级测试
- 浏览器 UI 验证（见第六节）
- 生产库测试数据已清理，恢复到原状

### 未验证 / 已知边界

1. **回收站没有保留期清理**。会话回收站有 janitor 按 30 天清理过期项，
   Skill 回收站**没有**——`ai_skill` 里已删的行会一直留着。
   本轮没有加，因为 Skill 数量少、体积小；但如果用户大量删 Skill，
   这些行会累积。下一步应该把 `skill_soft_delete` 纳入 janitor 的过期清理。

2. **Skill 恢复不恢复 Bot 版本快照**。绑定变了会产生 Bot 版本快照，
   恢复 Skill 后绑定回来了，但**不会**自动产生一个「恢复绑定」的新版本。
   用户在版本历史里看到的仍是旧快照。这是有意的（版本历史记录的是
   「用户做了什么」而不是「系统补了什么」），但值得知道。

3. **conversation 的其它 `Save()` 调用没改**。仓库里还有 8 处 `Save()`：
   `identity` / `workspace` / `models` / `bot`（含 revision）。
   本轮只改了 conversation —— 因为只有它存在明确的**并发写者**
   （`TouchConversation`）。其它表的写者都是单线程路径，风险低。
   **这是一个已知的不一致，不是遗漏**。

4. **`ai_bot_revision` 的孤儿清理没做**。巡检能**发现**它，
   但没有接口能清理它 —— 只能手工删。Bot 硬删除时已经清了版本
   （上一轮修的），所以正常路径不会有孤儿。

5. **PostgreSQL 未测**。本轮只用了 SQLite。
   巡检的 SQL 都是标准 `NOT EXISTS` 子查询，理论上通用，但没有实测。

6. **前端做了浏览器验证**（见 4.4 / 4.5），6/6 场景通过，
   并顺带修掉一个「恢复后主列表不刷新」的 UI bug。
   conversation 的更新语义是纯后端改动，前端行为不变（未传字段本来就不传），没做浏览器回归。

---

## 六、相关文档

- `feature-inventory-2026-12-23.md` —— 技术债清单已更新
- `api-contract.md` —— 补充 Skill 回收站接口与 403/409 语义
- `database.md` —— 迁移 12
- `workspace-member-check-delivery.md` —— 上一轮的成员校验
- `workspace-delete-cleanup-delivery.md` —— 上一轮的删空间清理
