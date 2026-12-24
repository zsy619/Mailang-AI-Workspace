# Anthropic 工具调用交付记录

B1 只覆盖了 OpenAI 兼容协议。这次补上 Anthropic 的 tool use。

---

## 两个协议到底差在哪

| | OpenAI 兼容 | Anthropic |
| --- | --- | --- |
| 工具声明字段 | `parameters` | **`input_schema`** |
| 消息结构 | 扁平字符串 + 并列 `tool_calls` / `tool_call_id` | **内容块数组**（text / tool_use / tool_result） |
| 工具调用参数 | `arguments` 是 **JSON 字符串** | `input` 是 **JSON 对象** |
| 工具结果 | 独立 `role:"tool"` 消息 | `user` 消息里的 `tool_result` block |
| 连续多个结果 | 多条 tool 消息 | **必须合并进同一条 user 消息**（否则角色不交替会被拒） |
| 流式参数 | `tool_calls[].function.arguments` 分片 | `content_block_start` + `input_json_delta.partial_json` 分片 |

所以我**没有**把 Anthropic 硬塞进 OpenAI 的形状，而是各自实现转换。

---

## 改动（`gateway/anthropic.go`）

1. **请求体**：`Messages []Message` → `[]anthropicMessage`（内容块）；新增 `Tools []anthropicTool`（`input_schema`）
2. **`toAnthropicMessages()`**：
   - assistant 的 `ToolCalls` → `tool_use` block，`arguments` 解析成 `input` 对象（非法 JSON 回落 `{}`）
   - `role:"tool"` → `tool_result` block，**并合并到上一条 user 消息**
   - 纯文本消息补一个 `text` block（Anthropic 不接受空 content）
3. **流式解析**：
   - `content_block_start(type=tool_use)` 记录 index → {id, name}
   - `input_json_delta` 按 index 累积 `partial_json`
   - 流结束时一次性发出 `EventToolCalls`（参数必须完整才能执行）
   - 空参数补成 `{}`

---

## 验证

### 新增 4 条单测

| 用例 | 断言 |
| --- | --- |
| `TestAnthropicToolDeclarationUsesInputSchema` | 用的是 `input_schema`，且**不带** OpenAI 的 `parameters` |
| `TestAnthropicMessageConversionForTools` | assistant 是 `text + tool_use×2` block；`input` 是**对象**不是字符串；空参数变 `{}`；两个 `tool_result` **合并进 1 条 user 消息** |
| `TestAnthropicStreamsToolCalls` | 分三片发来的参数被拼成 `{"query":"Kubernetes"}`；id/name 正确；usage 正确 |
| `TestAnthropicPlainTextStillWorks` | 纯文本流不受影响，不误发工具调用 |

### 全量与回归

```bash
cd mailang-server && go vet ./... && go test ./... -count=1   # 13 个包全绿（gateway 7.9s）
```

关闭工具开关后的冒烟（行为应与升级前一致）：

```text
事件：run_started → message_start → thinking_delta → content_delta → usage → message_complete → done
parts：[('thinking', 14), ('text', 492)]
```

没有 `tool_result`、没有 `tool_calls` —— 说明书路径未受影响。

---

## 仍未做

- **没有对真实 Anthropic 做过联调**：本轮全部用仿真上游（`httptest` 逐字节复现 SSE 协议）验证。这与之前 OpenAI 的情况一致——没有可用 Key，所以只能证明「协议实现正确」，不能证明「真实账户跑通」。真要确认，需要配一个 Anthropic Key 跑一次。
- Anthropic 的**非流式** `Chat()` 仍不支持工具（只用于连通性测试，无影响）。
- 工具结果里的 `is_error` 标记未使用：Anthropic 支持在 `tool_result` 上标错误，当前我们只把错误写进文本内容。

---

## 现在的协议覆盖

| 协议 | 工具调用 |
| --- | --- |
| `mock`（演示） | ✅ 可模拟 `list_bots` 触发完整链路 |
| `openai`（含 DeepSeek / Qwen / vLLM 等） | ✅ |
| `anthropic` | ✅ |
| `gemini` | ❌ 未实现（适配器本身也没有） |
