# 补删空间的清理缺口（含删 Bot 的孤儿行）

日期：2026-12-23
范围：麦浪 AI Workspace · workspace / bot 模块

---

## 1. 问题

删除工作空间时，`workspace.Delete` 只清了 5 张表：

```
ai_bot  ai_conversation  ai_message  ai_message_part  ai_model_config
```

**漏了三张**：

| 漏掉的表 | 后果 |
| --- | --- |
| `ai_skill` | 空间的 Skill 变成看不见的孤儿行——不属于任何空间，却还在库里 |
| `ai_bot_skill` | 绑定指向已删的 Bot 或已删的 Skill（悬空引用） |
| `ai_bot_revision` | 版本历史变成孤儿行 |

**这是实测发现的，不是看代码看出来的。** 2026-12-23 做功能盘点时，
我建了个第二个空间、又把它删掉，然后查库发现：

```
ai_skill 孤儿=6   ← 6 个内置 Skill 全成了孤儿
```

那 6 条是我自己造成的（已清理），但缺口是真实存在的。

**另外发现同类问题**：`bot.Delete` 只删了 `ai_bot` 本身，
`ai_bot_skill` 与 `ai_bot_revision` 同样会留孤儿。

---

## 2. 修复

### 2.1 删空间（`workspace/service.go`）

按依赖顺序清理：

```
1. 会话 → 消息 → part → ai_run → conversation
2. 取 Bot id → 删 ai_bot_skill(按 bot_id) → 删 ai_bot_revision(按 bot_id) → 删 ai_bot
3. 删 ai_bot_revision(按 workspace_id)   ← 兜底：防止指向已删 Bot 的残留
4. 删 ai_model_config
5. 取 Skill id → 删 ai_bot_skill(按 skill_id) → 删 ai_skill
6. 删 member → 删 workspace
```

两个关键顺序：

- **先取 id 再删**：Bot 和 Skill 的关联表没有 `workspace_id`，
  只能靠 `bot_id` / `skill_id` 关联，所以必须先把 id 查出来。
- **绑定先于主体删**：否则会留下指向已删行的悬空引用。

### 2.2 删 Bot（`bot/service.go`）

```go
tx.Table("ai_bot_skill").Where("bot_id = ?", id).Delete(nil)
tx.Table("ai_bot_revision").Where("bot_id = ?", id).Delete(nil)
tx.Unscoped().Delete(&Bot{}, "id = ?", id)
```

### 2.3 可选表保护

`ai_skill` / `ai_bot_skill` / `ai_bot_revision` 都是后加的表，
早期部署的库里没有。清理代码用 `tx.Migrator().HasTable(...)` 判断后再操作——
表不存在就跳过，不让删除操作整个失败。

这个保护是**实测逼出来的**：第一次改完 `bot.Delete` 后，
`bot` 包的既有测试直接报 `no such table: ai_bot_skill`
（那个测试的 fixture 只建了 `ai_bot`）。

---

## 3. 验证

### 3.1 后端单测（新增 4 条）

`internal/modules/workspace/delete_cleanup_test.go`：

| 用例 | 验证点 |
| --- | --- |
| `TestDeleteWorkspaceLeavesNoOrphans` | 删空间后 **11 项断言逐表检查**：ai_bot / ai_bot_revision（两种查法）/ ai_skill / ai_bot_skill（两种查法）/ ai_conversation / ai_message / ai_message_part / ai_model_config / member，全部为 0；同时保留空间的数据必须完好 |
| `TestDeleteWorkspaceKeepsOtherWorkspaceBindings` | 删一个空间不能误伤别的空间的 Bot-Skill 绑定 |
| `TestDeleteRefusesLastWorkspace` | 最后一个空间不能删 |

`internal/modules/bot/revision_test.go`：

| 用例 | 验证点 |
| --- | --- |
| `TestDeleteBotRemovesBindingsAndRevisions` | 删 Bot 后绑定与版本归零，但 Skill 本身要留着（它属于空间，不是 Bot） |

**反向验证过**（两处都验了）：

| 退回的旧行为 | 测试的失败信息 |
| --- | --- |
| 移除 Skill 清理 | `ai_skill still has 1 rows for the deleted workspace` |
| 移除 revision 清理 | `ai_bot_revision still has 1 rows for the deleted workspace` |

改回来后全绿。

### 3.2 端到端（真实 HTTP，:8904）

复现了产生孤儿的那个场景——建空间 → 自动补齐 6 个内置 Skill → 建 Bot → 绑 Skill → 生成 2 个版本 → 删空间：

```
删前：skills=6  bot_skill=1  revisions=2
删后：ai_skill 孤儿=0
      ai_bot 孤儿=0
      ai_bot_revision 孤儿=0
      ai_bot_skill 悬空=0
      ai_conversation 孤儿=0
```

**全部零残留。** 修复前这里会产生 6 条孤儿 Skill。

### 3.3 回归

```
gofmt -l ./internal ./cmd ./pkg     干净
go build ./...                      通过
go vet ./...                        无告警
go test ./... -count=1              14 个包全绿
```

### 3.4 生产库

线上库未被本轮改动（1 空间 / 3 Bot / 6 Skill / 3 版本 / 0 绑定，孤儿数 0）。
新二进制已部署，服务 :8787 健康。

---

## 4. 遗留

- **`ai_run` 的清理依赖 janitor**：删空间时会顺带清掉该空间的 run，
  但全局的孤儿 run 清理仍在 `maintenance/janitor.go` 里按周期跑。
  两者不冲突，但清理逻辑分散在两处。
- **`sys_workspace_member` 的 `user_id` 指向 `sys_user`**：
  删空间会清成员，但删用户（没有这个功能）会留孤儿。
- **删 Bot 不删会话**：这是有意的——会话保存了 `bot_name` / `bot_avatar` 快照，
  历史仍可读。见 `bot-hard-delete-delivery.md`。
- **没有「孤儿行巡检」接口**：本轮靠手写 SQL 检查。
  `GET /maintenance/stats` 只报 janitor 关心的几类，不含 Skill/版本孤儿。
