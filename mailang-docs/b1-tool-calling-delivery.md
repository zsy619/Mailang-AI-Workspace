# B1 交付记录 · 真正的工具调用

LoopForge 集成清单里唯一卡住后续多项的硬门槛。这次真的打开了 `bot.allow_tools`。

---

## 范围：只做**只读**工具

| 做了 | 没做 |
| --- | --- |
| 查询本工作空间的 Bot / 会话 / 消息 / 时间 | 写文件、执行命令、访问网络 |
| 严格 workspace 隔离 | 沙箱、白名单 |

**为什么**：写操作需要沙箱与白名单，那是独立的安全工程。在没有沙箱的情况下给模型「执行命令」的能力，等于把宿主机交给它。宁可只做只读，也不做一个看起来很强、实则危险的假能力。

### 四个工具

| 工具 | 用途 |
| --- | --- |
| `list_bots` | 列出 Bot 的名称/简介/模型 |
| `search_conversations` | 按关键词搜会话标题与摘要，返回 id |
| `get_conversation_messages` | 按 id 读会话最近消息 |
| `current_time` | 服务器当前时间（处理「今天」「本周」） |

结果长度上限 4000 字符——工具输出直接进 prompt，无节制会撑爆上下文。

---

## 改动

| 层 | 内容 |
| --- | --- |
| `gateway/types.go` | `ToolSpec` / `ToolCall`；`ChatRequest.Tools`；`Message.ToolCallID` / `ToolCalls`；`EventToolCalls` |
| `gateway/openai.go` | 发 `tools`；按 index 聚合分片 `tool_calls`；**出站消息结构转换** |
| `modules/tools`（新增） | 注册表 + 四个只读工具 + workspace 校验 |
| `chat/service.go` | 多轮循环：请求工具 → 执行 → 回灌 → 再请求；上限 4 轮 |
| `chat` SSE | 新增 `tool_result` 事件 |
| `router.go` | 注入注册表；`GET /api/v1/tools` |
| `ChatMessage.vue` | 「工具调用 · N 次」可展开，展示调用与结果详情 |

### 为什么在流结束时一次性给出工具调用

OpenAI 把同一次调用的 `name` / `arguments` 拆成多个 chunk。**参数 JSON 必须完整才能执行**，所以适配器按 index 聚合成完整调用后一次发出，不做分片透传——分片对上层没有价值，只会增加复杂度。

### 迭代上限 = 交给人

`maxToolIterations = 4`。用尽后停止自动执行，在正文里写入：

> _（已达到工具调用上限，暂停自动执行。如仍需继续，请再发一条指令。）_

并记 `run.error = "达到工具调用上限"`。这正是 LoopForge 的 `onExhausted: "human"`——不停下来只会变成死循环。

---

## 修掉的两个问题（都是本轮自己引入的）

### 1. 中间轮次文本被重复存一份

原本给每轮都写一个 `text_step` part，而 `text` part 已经包含全部轮次，等于数据冗余。已删除。现在 parts 是干净的：

```text
text(147) + tool_call(13) + tool_result(99)
```

### 2. 出站 `tool_calls` 结构不符合 OpenAI 规范

内部 `Message.ToolCalls` 是扁平字段 `{id,name,arguments}`，而 OpenAI 要求：

```json
{"role":"assistant","tool_calls":[{"id":"call-1","type":"function","function":{"name":"list_bots","arguments":"{}"}}]}
```

缺这层嵌套，**真实供应商第二轮请求会被拒**。已加 `toOpenAIMessages()` 转换，并写了断言逐字段检查线上格式。

这个 bug 用 mock 测不出来（mock 不解 JSON），只有对着"线上格式"断言才会暴露。

---

## 验证

### 单测（新增 14 条）

| 文件 | 覆盖 |
| --- | --- |
| `tools/registry_test.go`（9 条） | 工具清单稳定、四个工具各自正确、**跨空间读取被拒**、未知工具返回可用清单、非法参数、结果截断 |
| `chat/tools_loop_test.go`（3 条） | 工具执行后继续生成并落 `tool_call`/`tool_result`；关闭开关时不声明任何工具；**迭代上限生效且写入提示** |
| `gateway/tools_wire_test.go`（2 条） | tool_calls 嵌套结构逐字段校验；无工具时不发空 `tools` 字段 |

### 端到端（mock 演示模型，无需 Key）

```text
开启 allow_tools → 提问「我们有哪些 Bot？」
事件：run_started → message_start → content_delta → tool_result
      → thinking_delta → content_delta ×43 → usage → message_complete → done
parts：text(147) + tool_call(13) + tool_result(99)
正文：我先查一下当前工作空间里的 Bot。
      根据工具返回的结果：
      - 技术分析专家（麦浪演示模型）：代码审查、架构评估与技术方案选型
      - 产品策略顾问（麦浪演示模型）：需求拆解、竞品分析与增长策略
      - 文案润色师（麦浪演示模型）：中文表达优化、语气统一与结构重写
```

关闭开关后同一问题：parts 只有 `thinking + text`，**不触发任何工具**。

### 全量

```bash
cd mailang-server && go test ./... -count=1   # 13 个包全绿
cd mailang-web && pnpm typecheck && pnpm build
```

---

## 现在能做什么、还不能做什么

**能**：模型可以主动查「有哪些 Bot」「之前哪个会话聊过 X」「那个会话具体说了什么」「现在几点」，并在回答里引用真实数据。

**不能**：写文件、跑测试、调外部 API、改数据库。这些都需要沙箱，是下一步 B2 之后的事。

---

## 数据清理

验证用的两个会话已软删并彻底删除，Bot 的 `allow_tools` 已恢复为 `false`（`bots_with_tools=0`），当前 `live=3`。
