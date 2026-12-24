# A2 交付记录 · 运行详情页 + 会话软删除

本次两件事：**A2**（把 A1 的运行记录接进对话页）与**会话软删除**（针对上一轮误删的直接补救）。

---

## A2 · 运行详情抽屉

### 前端

| 文件 | 内容 |
| --- | --- |
| `src/features/chat/components/RunDetailDrawer.vue`（新增） | 右侧抽屉：汇总卡（合计成本 / 平均耗时 / 合计 tokens）+ 每次运行条目 |
| `src/features/chat/api.ts` | `listRuns(conversationId, limit)`、`getRun(runId)` |
| `src/lib/types.ts` | `RunRecord` 类型 |
| `src/features/chat/ChatView.vue` | 头部新增「运行」按钮；流式结束后 `runRefreshKey++` 自动刷新面板 |

### 界面上能看到什么

每次运行一条，包含：

- 状态徽标：运行中 / 已完成 / 已停止 / 失败（失败为红色）
- 模型名、耗时
- tokens（含「入 / 出」拆分）
- 成本
- 开始时间（时分秒）
- `attempt > 1` 时显示「第 N 次」
- 失败时显示错误原文（红色块，自动换行）

### 为什么汇总放在抽屉顶部

用户点开「运行」时最想知道的是**这个会话总共花了多少、有多慢、失败几次**，而不是逐条细节。
所以顶部三个数字（成本 / 平均耗时 / tokens）承担判断，下面列表承担排查。

### 刷新策略

- 打开抽屉时拉一次
- 流式结束后（`runRefreshKey` 变化）如果抽屉开着，自动再拉一次
- 手动刷新按钮

不做轮询：run 的生命周期由流式事件驱动，已有明确终点，轮询只会增加无谓请求。

---

## 会话软删除（可恢复）

### 为什么做

上一轮我按「非种子即测试数据」推断，硬删了 3 个会话，其中一个可能属于用户且**无法恢复**。
修复这个风险本身比继续加功能更优先。

### 改动

| 位置 | 变化 |
| --- | --- |
| `conversation/model.go` | `Conversation` 增加 `gorm.DeletedAt`（Gorm 自动把带值行从普通查询过滤） |
| `conversation/service.go` | `Delete` 改为只标记 `deleted_at`，**不再级联删除消息与 part**；新增 `Restore`、`ListDeleted` |
| `conversation/handler.go` | 新增 `POST /conversations/:id/restore`、`GET /conversations/deleted` |
| `migrations.go` | 版本 4 `conversation_soft_delete`，加 `idx_conv_deleted (workspace_id, deleted_at)` |

关键决定：**删除时不动消息**。这样恢复后历史完整；真正的清理应由保留期任务负责，而不是删除请求本身顺手级联。

### 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| DELETE | `/conversations/:id` | 软删除（可重复调用；第二次因已隐藏而返回 404） |
| POST | `/conversations/:id/restore` | 恢复；未删除或不存在时明确报错 |
| GET | `/conversations/deleted` | 回收站，按 `deleted_at` 倒序，含 `deleted_at` |

---

## 验证

### 单测（新增 7 条）

| 用例 | 断言 |
| --- | --- |
| `TestDeleteIsRecoverable` | 删除后 `Get`/`List` 不可见；**消息与 part 仍在**；回收站可见且带 `deleted_at`；恢复后历史完整、Bot 快照未丢 |
| `TestRestoreRejectsNonDeleted` | 恢复未删除的会话 / 未知 id 都报错，不静默成功 |
| `TestDeleteTwiceIsIdempotentButHidden` | 第二次删除返回 not found，不破坏数据 |
| `TestRunStorePersistsObservability` 等 4 条（上轮） | run 观测字段与 DTO |

### 端到端（真实 HTTP）

```text
删除后：  GET 会话 → 404
回收站：  [('软删除验证', '2026-12-23T03:40:52')]
恢复：    软删除验证 | 消息数: 2
恢复后：  [('user', 11), ('assistant', 14)]     ← 历史完整
迁移：    1 initial / 2 indexes / 3 run_observability / 4 conversation_soft_delete
```

验证用的会话已用 SQL 彻底清除（仅此一条、由我本轮创建），回收站当前为空，正常会话仍是 3 条种子。

### 全量

```bash
cd mailang-server && go vet ./... && go test ./...   # 10 个包全绿
cd mailang-web && pnpm typecheck && pnpm build       # 通过
```

---

## 未做

- **回收站 UI**：接口已就绪（`GET /conversations/deleted` + `restore`），前端还没加入口
- 保留期清理任务（软删除数据目前永久保留，需要时再加定时任务）
- 失败重试入口（`attempt` 字段已留）

> 注意：软删除现在意味着「删除」不再释放磁盘。若长期使用，需要配合保留期清理任务，否则数据只增不减。
