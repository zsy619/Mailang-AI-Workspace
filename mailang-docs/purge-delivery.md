# 彻底删除交付记录

回收站补上不可逆的销毁入口，但刻意做成**两步**：删除 → 回收站 → 彻底删除。

---

## 设计：为什么必须两步

一步直删无法防止手滑。现在的路径是：

```
列表删除  →  进回收站（可恢复，消息保留）
              ↓
         彻底删除（不可恢复，二确认）
```

后端强制这一点：`Purge` 只接受**已软删除**的会话，否则返回 `409 Conflict`。
即使前端被绕过，API 也不会让「直接销毁一个在用会话」发生。

---

## 改动

| 位置 | 变化 |
| --- | --- |
| `conversation/service.go` | 新增 `Purge`：事务内清 part → message → run → conversation |
| `conversation/handler.go` | `DELETE /conversations/:id/purge` |
| `RecycleBinDialog.vue` | 每项加「彻底删除」按钮 + 二次确认弹窗 |
| `chat/api.ts` | `purgeConversation(id)` |

### Purge 的细节

- 用 `Unscoped().First` 检查存在性，再判断 `DeletedAt.Valid`：未删除 → 409
- 子表用**原始 SQL 按表名删**：Gorm 的软删除过滤不该作用在这里
- **`ai_run` 先判断表是否存在**（见下方 bug）

---

## 二次确认的文案取舍

弹窗里写清三件事：

1. 「消息、历史与运行记录将被永久清除，**无法恢复**」
2. 一句提示：「如果只是想让它不在列表里，用『恢复』旁边的删除就够了」
3. 按钮文字是「彻底删除」而不是「确定」——按钮本身要说明后果

第 2 条是刻意加的：多数人点彻底删除时其实只是想让列表干净，而软删除已经做到了。

---

## 修掉的一个 bug（测试发现的）

首次实现后 `TestPurgeMakesRestoreImpossible` 失败。查下去发现：

```
purge: SQL logic error: no such table: ai_run
```

`Purge` 无条件 `DELETE FROM ai_run`。但在**未启用运行记录的环境**（或任何 `ai_run` 尚未建表的库）里，这会让整个彻底删除事务失败——用户以为删掉了，其实什么都没删。

修复：`tx.Migrator().HasTable("ai_run")` 先判断再删。

这个 bug 只有「不建 ai_run 表」的测试才会暴露（另一个测试里我为了造数据先 AutoMigrate 了它，反而掩盖了问题）。测试写法本身也值得记一笔。

---

## 验证

### 单测（新增 4 条，`purge_test.go`）

| 用例 | 断言 |
| --- | --- |
| `TestPurgeRemovesEverything` | 会话 / 消息 / part / run 全部清零，`Unscoped` 也查不到；回收站不再有 |
| `TestPurgeRejectsLiveConversation` | 未进回收站 → 报错，且数据完好 |
| `TestPurgeUnknownId` | 未知 id 报错 |
| `TestPurgeMakesRestoreImpossible` | 销毁后无法恢复 |

> 测试里没有 import `chat` 包（会与 conversation 形成 import cycle），而是用本地 `testRun` 结构映射 `ai_run`。

### 端到端

```text
1) 直接 purge（未进回收站）→ 409
2) 软删除后 purge → {"purged": true}
3) 数据库残留：ai_conversation 0 / ai_message 0 / ai_run 0
   总量：3 条种子会话、6 条消息（未被破坏）
```

### 全量

```bash
cd mailang-server && go vet ./... && go test ./...   # 10 个包全绿
cd mailang-web && pnpm typecheck && pnpm build       # 通过
```

产物核验：bundle 含「彻底删除」「无法恢复」文案。

---

## 仍未做

- **清空回收站**（批量 purge）：单条足够，批量入口等有真实需求再说
- 保留期自动清理：目前软删除数据永久保留，需要时再加定时任务
- 浏览器可视确认：子代理配额未恢复，本轮只有 API + 构建核验
