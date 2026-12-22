package gateway

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// MockProvider makes the whole product runnable with zero configuration: it
// streams a locally generated answer through exactly the same event contract as
// a real provider, so SSE, persistence, cancel and regenerate can all be tested
// before any API key exists.
type MockProvider struct{}

func NewMockProvider() *MockProvider { return &MockProvider{} }

func (p *MockProvider) Protocol() string { return "mock" }
func (p *MockProvider) Name() string     { return "麦浪演示模型" }

func lastUserMessage(req *ChatRequest) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "user" {
			return strings.TrimSpace(req.Messages[i].Content)
		}
	}
	return ""
}

func (p *MockProvider) compose(req *ChatRequest) string {
	fence := "```"
	question := lastUserMessage(req)
	if question == "" {
		question = "（空消息）"
	}
	runes := []rune(question)
	if len(runes) > 60 {
		question = string(runes[:60]) + "…"
	}
	role := "麦浪 AI Workspace"
	if strings.TrimSpace(req.SystemPrompt) != "" {
		role = "当前 Bot"
	}

	var b strings.Builder
	b.WriteString("### 收到你的问题\n\n")
	b.WriteString("> " + question + "\n\n")
	b.WriteString("我是 **麦浪 AI Workspace** 的演示模型（Mock）。这条回复完全在本地生成，" +
		"没有调用任何外部服务，用来验证「输入 → 流式输出 → 落库 → 刷新恢复」这条完整链路。\n\n")
	b.WriteString("**链路状态**\n\n")
	b.WriteString("- SSE 逐字输出：正常\n")
	b.WriteString("- 消息与 Part 持久化：正常\n")
	b.WriteString("- 会话自动命名与预览：正常\n\n")
	b.WriteString("**下一步**\n\n")
	b.WriteString("1. 进入「设置 → 模型」，添加一个真实供应商（OpenAI / DeepSeek / Anthropic 均支持）。\n")
	b.WriteString("2. 填入 API Key 并点击「测试连接」。\n")
	b.WriteString("3. 回到 " + role + " 的详情页，切换到刚配置的模型。\n\n")
	b.WriteString(fence + "go\n")
	b.WriteString("// 统一网关调用：业务代码永远不直接依赖具体供应商\n")
	b.WriteString("events, err := gateway.ChatStream(ctx, cfg, &gateway.ChatRequest{\n")
	b.WriteString("    Messages: []gateway.Message{{Role: \"user\", Content: \"你好\"}},\n")
	b.WriteString("})\n")
	b.WriteString(fence + "\n\n")
	b.WriteString("配置好真实模型后，这里就会由你选择的模型来回答。")
	return b.String()
}

func (p *MockProvider) ChatStream(ctx context.Context, cfg ProviderConfig, req *ChatRequest) (<-chan StreamEvent, error) {
	out := make(chan StreamEvent, 64)
	go func() {
		defer close(out)
		text := p.compose(req)

		// Emit a short "thinking" burst first so the UI can show that channel.
		for _, piece := range []string{"解析问题…", "组织回答结构…"} {
			select {
			case <-ctx.Done():
				if !emit(ctx, out, StreamEvent{Type: EventError, Err: "已取消"}) {
					return
				}
				return
			case <-time.After(120 * time.Millisecond):
			}
			if !emit(ctx, out, StreamEvent{Type: EventThinkingDelta, Text: piece + "\n"}) {
				return
			}
		}

		runes := []rune(text)
		step := 3
		for i := 0; i < len(runes); i += step {
			end := i + step
			if end > len(runes) {
				end = len(runes)
			}
			select {
			case <-ctx.Done():
				if !emit(ctx, out, StreamEvent{Type: EventError, Err: "已取消"}) {
					return
				}
				return
			case <-time.After(14 * time.Millisecond):
			}
			if !emit(ctx, out, StreamEvent{Type: EventContentDelta, Text: string(runes[i:end])}) {
				return
			}
		}

		prompt := 0
		for _, m := range req.Messages {
			prompt += len([]rune(m.Content))/3 + 4
		}
		usage := &Usage{PromptTokens: prompt, CompletionTokens: len(runes)/2 + 1}
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
		if !emit(ctx, out, StreamEvent{Type: EventUsage, Usage: usage}) {
			return
		}
		if !emit(ctx, out, StreamEvent{Type: EventDone}) {
			return
		}
	}()
	return out, nil
}

func (p *MockProvider) Chat(ctx context.Context, cfg ProviderConfig, req *ChatRequest) (string, Usage, error) {
	text := p.compose(req)
	completion := len([]rune(text)) / 2
	return text, Usage{PromptTokens: 32, CompletionTokens: completion, TotalTokens: 32 + completion}, nil
}

var _ = fmt.Sprintf
