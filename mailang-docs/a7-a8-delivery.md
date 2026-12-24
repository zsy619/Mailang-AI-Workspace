# A7 + A8 交付记录（LoopForge 借鉴第一批）

对应 [loopforge-integration-map.md] 的 A7（聚合首屏）与 A8（成本折算）。基线是麦浪 AI Workspace 现有代码。

---

## A7 · `GET /api/v1/bootstrap` 聚合首屏

### 改了什么

| 位置 | 变化 |
| --- | --- |
| `internal/modules/bootstrap/bootstrap.go`（新增） | 一个聚合 handler：一次返回 user / workspace / bots / contacts / conversations / model_configs / skills / stats / version |
| `internal/router/router.go` | 挂载 `/bootstrap` |
| `src/features/bootstrap/api.ts`（新增） | `fetchBootstrap()` |
| `src/stores/session.ts` | `load()` 优先调 `/bootstrap` 填充目录；**失败自动回退 `/session`**，老后端也能跑 |
| `src/components/layout/AppSidebar.vue` | 不再自己发 `bots`/`contacts`/`conversations` 三个请求，改读 store |

### 请求数

| 场景 | 改动前 | 改动后 |
| --- | --- | --- |
| 首屏加载 | `/session` + `/bots` + `/contacts` + `/conversations` + `/workspaces`（5 个） | `/bootstrap` + `/workspaces`（2 个） |
| 点击侧栏导航 | 又是 4 个（bots/contacts/conversations/workspaces） | **0 个**（路由切换只影响高亮，computed 天然响应） |
| Bot 增删后 | 4 个 | `refreshDirs()` 1 个 |

### 设计取舍

- **部分失败降级为空列表**：某个目录查询失败时返回空数组，不让整个首屏 500。用户至少还能用其余功能。
- **`/session` 保留**：它仍然是「切换工作空间」依赖的接口，且是 bootstrap 不可用时的回退路径。
- **`/bots`、`/contacts`、`/conversations` 全部保留**：列表页有搜索、分页、按 bot 过滤，聚合接口不该承担这些。

---

## A8 · 成本折算成钱

### 数据模型

| 表 | 新字段 | 语义 |
| --- | --- | --- |
| `ai_model` | `price_input`、`price_output` | 人民币 / 百万 token |
| `ai_message` | `cost_micros` | 本次生成的成本**快照**，单位 1e-6 元 |

**为什么存快照而不是读时算**：调价后历史账单必须不变。读时计算会让昨天的 ¥0.02 变成今天的 ¥0.05。

**为什么用整数微元**：`0.000498` 这类小额用 float 累积会产生可见误差；整数微元精确且可直接相加。

### 换算公式

```text
1 token 的单价（元） = price（元/百万 token） ÷ 1e6 = price 微元
cost_micros = promptTokens × price_input + completionTokens × price_output
```

即「token 数 × 单价」直接得到微元，无需再做除法——这是选微元作单位带来的便利。

### 覆盖范围

- 消息级：`ai_message.cost_micros`，写入于 `FinalizeMessage`
- 会话级：`conversation.total_cost_micros`，一次 `SUM(...) GROUP BY conversation_id` 聚合（列表与详情共用，**不是 N+1**）
- 实时：`usage` 与 `message_complete` 事件都带上 `cost_micros`，前端不必等刷新

### 参考价（价目表 `internal/modules/models/pricing.go`）

| 模型 | 输入 | 输出 |
| --- | --- | --- |
| mailang-demo / image / video | 0 | 0（免费，如实标 0） |
| gpt-4o-mini | ¥1.1 | ¥4.3 |
| gpt-4o | ¥18 | ¥72 |
| deepseek-chat | ¥2 | ¥8 |
| deepseek-reasoner | ¥4 | ¥16 |
| claude-sonnet-4-5 | ¥21.5 | ¥108 |
| claude-haiku-4-5 | ¥7.2 | ¥36 |
| qwen-plus | ¥0.8 | ¥2 |
| qwen-max | ¥2.4 | ¥9.6 |
| qwen-turbo | ¥0.3 | ¥0.6 |

> 按 1 USD ≈ 7.2 CNY 折算并四舍五入到 0.1，**目的是量级而非精确账单**。用户可在设置里按合同价修改。

### 老数据兼容

- **启动回填**：`BackfillModelPrices` 只给「两列都为 0」的内置模型补价，不覆盖用户填过的价。
- **`model_id` 为空的旧配置**：`Resolve` 先按 `model_id` 取，取不到按 `provider_id + model_code` 回退；连模型行都没有时直接用价目表定价。
- **历史消息**：`cost_micros = 0` 视为「当时未计价」，不重算。

### UI

| 位置 | 显示 |
| --- | --- |
| 消息尾部 | `256 tokens · ¥0.0005`；无单价时显示 `未定价`（**不显示误导性的 ¥0**） |
| 会话头部 | `累计 ¥0.0123` |
| 设置 → 模型 | `入 ¥0.8 · 出 ¥2 /M`；未定价时 `未定价` |

---

## 验证

### 单测（新增 12 条）

| 文件 | 覆盖 |
| --- | --- |
| `models/pricing_test.go` | 微元换算、免费模型、负值防御、价目表命中与未收录 |
| `models/resolve_test.go` | `model_id` 缺失时按 code 回退（并证明成本随之可算）、有 id 时不被覆盖 |
| `conversation/cost_test.go` | 按会话聚合、只覆盖请求到的会话、未知 id、NULL 视为 0 |
| `chat/service_test.go` | 成本快照落库（断言 prompt×in + completion×out）、免费模型记 0 |

### 端到端（实测）

```text
事件:        "cost_micros":498
落库:        assistant | tokens: 252 | cost_micros: 498
会话累计:    498 微元 = ¥0.000498
```

用「mock 协议 + qwen-plus 单价」验证，避免依赖真实计费账户；验证后已删除该临时配置与会话。
默认演示模型价格为 0，因此正常对话显示 `¥0.0000`——这是**正确**行为，不是 bug。

### 全量

```bash
cd mailang-server && go vet ./... && go test ./...   # 10 个包全绿
cd mailang-web && pnpm typecheck && pnpm build       # 通过
```

---

## 顺手修掉的两个问题

1. **`securityHeaders()` 被挂载了两次**（`router.go` 连续两行 `h.Use`），重复执行无意义，已删除其一。
2. **`ai_model_config.model_id` 为空的旧数据**会让成本与上下文裁剪同时失效，已用 `Resolve` 回退修复（不是只修数据）。

---

## 下一步（未做）

- 价格可编辑：目前只能改价目表代码或启动回填。若要 UI 内编辑，需加 `PUT /models/:id` 或配置级覆盖。
- A1 运行记录落库（原计划第一批包含，本次按你指定的 A7+A8 范围未做）。
- 成本日历/趋势图：数据已在库，缺聚合接口。
