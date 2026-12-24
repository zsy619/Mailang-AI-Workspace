# 清空回收站交付记录

回收站补上批量销毁入口，仍然保持「不可逆操作必须二次确认」的约束。

---

## 改动

| 位置 | 变化 |
| --- | --- |
| `conversation/service.go` | 新增 `PurgeAll(ctx, workspaceID)`：只处理已软删除的会话，返回销毁数量 |
| `conversation/handler.go` | `DELETE /conversations/deleted`（与 `GET` 同路径，语义一致） |
| `RecycleBinDialog.vue` | 底部「清空回收站」+ 二次确认（显示将销毁的条数） |
| `chat/api.ts` | `purgeAllTrashed()` |

### 作用域

`PurgeAll` 按 **workspace** 隔离：只清当前空间的回收站，别的工作空间不受影响。这一点有测试锁定。

### 路由

`DELETE /conversations/deleted` 与 `DELETE /conversations/:id` 在同一路径层级。Hertz 的静态段优先，实测确认：

```
GET    /api/v1/conversations/deleted  → listDeleted
DELETE /api/v1/conversations/deleted  → purgeAll
DELETE /api/v1/conversations/:id      → delete（软删除）
DELETE /api/v1/conversations/:id/purge→ purge（单条彻底删除）
```

清空之后单条 purge 路由仍可用（未知 id 返回 404，不是被静态段吃掉）。

---

## 二次确认

- 标题：「清空回收站？」
- 正文明确条数：「回收站里的 **N 个会话**将被永久清除，包含全部消息与运行记录，**无法恢复**」
- 加一句区分：「当前列表中的会话不受影响。」——这是最容易误解的点
- 按钮是「清空」，不是「确定」

`hasItems` 为 false 时按钮不渲染，避免对空回收站展示危险操作。

---

## 验证

### 单测（新增 2 条）

| 用例 | 断言 |
| --- | --- |
| `TestPurgeAllOnlyTouchesTrash` | 只销毁本空间回收站；**在用会话消息完整**；**别的工作空间回收站不受影响**；run 不留孤儿；本空间回收站清空 |
| `TestPurgeAllEmptyTrashIsNoop` | 空回收站返回 0，不报错 |

### 端到端

```text
1) 回收站有 2 条：['清空验证2', '清空验证1']
2) 清空：{"purged": 2}
3) 回收站 0 条，在用仍 3 条（种子会话）
4) DELETE /conversations/<unknown>/purge → 404（路由未被静态段吃掉）
```

### 全量

```bash
cd mailang-server && go vet ./... && go test ./...   # 10 个包全绿
cd mailang-web && pnpm typecheck && pnpm build       # 通过
```

产物含「清空回收站」「清空」文案。当前 3 条种子会话、回收站为空。

---

## 回收站能力现状

| 能力 | 状态 |
| --- | --- |
| 删除进回收站（可恢复） | ✅ |
| 单条恢复 | ✅ |
| 单条彻底删除 | ✅ |
| 清空回收站 | ✅ |
| 保留期自动清理 | ❌ 未做（软删除数据永久保留） |
| 浏览器可视确认 | ❌ 子代理配额未恢复，仅 API + 构建核验 |
