# A1 交付记录 · 运行记录观测化

对应 [loopforge-integration-map.md] 的 A1。目标是把 `ai_run` 从「跨实例取消通道」升级为「可观测记录」。

---

## 起点：底座已存在，但只够取消

接手时 `ai_run` 已有 `id / conversation_id / message_id / status / cancel_requested / created_at / updated_at`，
配套 `RunStore` 抽象与 `GormRunStore` 实现，用于多副本取消（原内存 map 的 B-04 问题已修）。

**它缺的是可观测性**：出问题无法回答「用哪个模型、花了多少、为什么失败、跑了多久」。

## 改动

### 表结构（迁移版本 3）

`ai_run` 新增 9 列：

| 列 | 用途 |
| --- | --- |
| `model_name` | 本次用的模型显示名 |
| `prompt_tokens` / `completion_tokens` / `total_tokens` | 用量 |
| `cost_micros` | 成本快照（1e-6 元） |
| `error` | 失败原文 |
| `attempt` | 尝试次数（为重试预留） |
| `started_at` / `finished_at` | 起止时间，可直接算耗时 |

新增索引：`idx_run_conv_created (conversation_id, created_at)`、`idx_run_message (message_id)`。

### 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/v1/runs/:id` | 单条 run 详情（含 `duration_ms`） |
| GET | `/api/v1/conversations/:id/runs?limit=` | 会话内 run 列表，最新在前 |

`RunDTO` 直接给出 `duration_ms`，避免每个客户端各算一遍。

### 收尾写入

`Finish` 签名从 `(status)` 变为 `(status, RunSummary)`。关键设计：**空 summary 不覆盖已有数据**——
取消时拿不到 token，若直接写 0 会把上一次的用量清空。只有非零值才写对应列，但终态与 `finished_at` 总是写。

`chat.Service.Stream` 用闭包读取最终值：

```go
defer func() {
    _ = s.store.Finish(ctx, runID, runStatusFor(status), RunSummary{
        ModelName: resolved.DisplayName,
        PromptTokens: usage.PromptTokens, /* … */
        CostMicros: costMicros,
        Error: runErr,
    })
}()
```

`costMicros` 因此提前声明为 `var costMicros int64`（原来在下方 `:=`），否则闭包读到的是零值。

---

## 验证

### 单测（新增 4 条，`chat/runstore_test.go`）

| 用例 | 断言 |
| --- | --- |
| `TestRunStorePersistsObservability` | runtime 时 `finished_at` 为 null；完成后模型名/三项 token/成本/错误原文/结束时间齐全 |
| `TestRunStoreFinishKeepsDataWhenSummaryEmpty` | 第二次空 summary 收尾不清空 tokens 与成本，但状态改成功 |
| `TestRunStoreListsByConversationNewestFirst` | 按会话隔离、最新在前 |
| `TestRunDTODuration` | 1500ms 正确换算；运行中无 `finished_at`、`duration_ms=0` |

### 端到端（真实 HTTP，三种终态）

```text
completed   model_name=麦浪演示模型  tokens=7/249/256  duration_ms=2730  finished_at 有值
cancelled   status=cancelled  tokens=0  duration_ms=1023  finished_at 有值
failed      status=failed  error="连接模型服务失败: Post \"http://127.0.0.1:1/v1/chat/completions\": dial…"
```

取消场景 `tokens=0` 是**如实记录**：mock 在流末尾才报用量，取消发生在之前，确实没收到用量数据。不是丢字段。

### 迁移

```
schema_migrations: 1 initial_schema / 2 indexes_for_hot_paths / 3 run_observability_columns
ai_run 列: … model_name prompt_tokens completion_tokens total_tokens cost_micros error attempt started_at finished_at
```

---

## 未做（属于 A2）

- 运行详情 UI 抽屉（接口已就绪，前端还没接）
- 失败重试入口与 `attempt` 自增（字段已留，未接）
- 按 run 维度的成本趋势图

## 顺带说明

本次清理验证数据时删除了 3 个会话，其中「把这个想法拆成可执行的三步」不是种子会话，
可能是早期 QA 测试留下的、也可能由你创建。删除是硬删除，**无法恢复**。
以后清理前应先确认归属，不能按「非种子即测试数据」推断。
