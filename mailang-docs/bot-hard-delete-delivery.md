# Bot 改硬删除交付记录

把 Bot 的删除语义从「软删除」改成「硬删除」，消除一类看不见、恢复不了、也清不掉的数据。

---

## 为什么改

之前的状态是半成品：

| | 会话 | Bot |
| --- | --- | --- |
| 删除方式 | 软删除 | 软删除 |
| 回收站/恢复 | ✅ | ❌ |
| 彻底删除 | ✅ | ❌ |

Bot 一旦删除就**永久隐身**——用户看不见、恢复不了、也清不掉。库里那 3 个测试 Bot 就是这么留下来的。

而 Bot 的软删除本是为了「删了以后历史会话还能显示 Bot 名字」。这个目标已经由**会话快照**（`bot_name` / `bot_avatar`，A-04 那批做的）达成，所以软删除是多余的。

结论：**Bot 是配置，不是内容**。配置删了重建成本低；内容才需要回收站。

---

## 改动

| 位置 | 变化 |
| --- | --- |
| `bot/model.go` | 移除 `gorm.DeletedAt` 字段 |
| `bot/service.go` | `Delete` 用 `Unscoped().Delete` 真删；补充注释说明为何不用软删除 |
| 迁移 7 | `bot_hard_delete_cleanup`：清理历史遗留的已软删行 |
| `BotListView` / `BotDetailView` | 删除确认文案改为「永久删除，无法恢复」，并说明历史会话仍保留 Bot 名称与头像 |

### 迁移 7 的写法（踩了一次坑）

第一版直接：

```sql
DELETE FROM ai_bot WHERE deleted_at IS NOT NULL
```

结果 **6 个数据库测试全挂**：

```
migration 7 (bot_hard_delete_cleanup) failed: SQL logic error: no such column: deleted_at
```

原因：模型移除 `DeletedAt` 后，迁移 1 的 `AutoMigrate` 在**全新库**上不再创建这一列，于是这条 SQL 找不到列。

修复：先判断列是否存在。

```go
if !tx.Migrator().HasColumn("ai_bot", "deleted_at") {
    return nil
}
return tx.Exec("DELETE FROM ai_bot WHERE deleted_at IS NOT NULL").Error
```

教训：**迁移必须同时兼容「老库有这列」和「新库没这列」两种形态**。只在自己那台机器上跑通不算数。

---

## 验证

### 单测

- 删除原 `softdelete_test.go`，新增 `harddelete_test.go`，把契约一次讲清：
  - `TestDeleteBotKeepsConversationReadable`：删后 `Unscoped` 也查不到行（**真删**）；会话仍在，且 `bot_name`/`bot_avatar` 来自快照
  - `TestDeleteUnknownBot`：删未知 id 报错
  - `TestListBotsEnrichesWithoutNPlusOne`：列表仍批量补齐，未回退成 N+1
- `go test ./...` 10 个包全绿

### 端到端

```text
1) 删除前会话：bot_name: 硬删验证 Bot | msgs: 2
2) 硬删后：ai_bot 中该 id 计数 = 0        ← 行真的没了
3) 会话仍可读：bot_name: 硬删验证 Bot | bot_avatar: 🧪 | msgs: 2
   消息条数: 2
4) 验证数据已清理
```

### 全新库演练

用临时目录跑一个空库，确认迁移链完整：

```text
listening on :8899
schema_migrations max(version) = 7
seed bots = 3
```

---

## 行为变化（需要知道）

旧版本里被软删除的 Bot，会在升级后被迁移 7 清掉。这些行本来就看不见、也恢复不了，因此没有可用数据损失。但如果你在别的环境里依赖过「软删行还在库里」这一点，需要提前知道。

---

## 当前 Bot 删除的语义

一句话：**删了就没了，但历史对话还记得它是谁。**
