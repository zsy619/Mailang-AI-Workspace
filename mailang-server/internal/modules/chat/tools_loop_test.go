package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	"github.com/mailang/mailang-server/internal/modules/gateway"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/modules/tools"
)

// toolThenAnswerProvider 模拟「先请求工具，再基于结果回答」的模型。
type toolThenAnswerProvider struct {
	calls       int
	seenToolMsg bool
	sawTools    bool
}

func (p *toolThenAnswerProvider) Protocol() string { return "toolfake" }
func (p *toolThenAnswerProvider) Name() string     { return "ToolFake" }

func (p *toolThenAnswerProvider) ChatStream(_ context.Context, _ gateway.ProviderConfig, req *gateway.ChatRequest) (<-chan gateway.StreamEvent, error) {
	p.calls++
	p.sawTools = len(req.Tools) > 0

	out := make(chan gateway.StreamEvent, 8)
	go func() {
		defer close(out)
		for _, m := range req.Messages {
			if m.Role == "tool" {
				p.seenToolMsg = true
			}
		}
		if !p.seenToolMsg {
			out <- gateway.StreamEvent{Type: gateway.EventContentDelta, Text: "我先查一下。"}
			out <- gateway.StreamEvent{Type: gateway.EventToolCalls, ToolCalls: []gateway.ToolCall{
				{ID: "call-1", Name: "list_bots", Arguments: "{}"},
			}}
			out <- gateway.StreamEvent{Type: gateway.EventDone}
			return
		}
		out <- gateway.StreamEvent{Type: gateway.EventContentDelta, Text: "查到 Bot 列表了。"}
		out <- gateway.StreamEvent{Type: gateway.EventUsage, Usage: &gateway.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}}
		out <- gateway.StreamEvent{Type: gateway.EventDone}
	}()
	return out, nil
}

func (p *toolThenAnswerProvider) Chat(context.Context, gateway.ProviderConfig, *gateway.ChatRequest) (string, gateway.Usage, error) {
	return "ok", gateway.Usage{}, nil
}

// useProtocol 把测试 Bot 绑到一个指定协议的新模型配置上。
// 否则请求仍会走 fixture 里的 mock 模型，假 provider 永远收不到调用。
func useProtocol(t *testing.T, f *fixture, protocol string) {
	t.Helper()
	provider := &modelmod.Provider{ID: uuid.NewString(), Name: protocol, Protocol: protocol}
	model := &modelmod.Model{
		ID: uuid.NewString(), ProviderID: provider.ID,
		ModelCode: protocol + "-model", DisplayName: protocol, Capabilities: "streaming",
	}
	cfg := &modelmod.ModelConfig{
		ID: uuid.NewString(), WorkspaceID: f.wsID, ProviderID: provider.ID, ModelID: model.ID,
		ModelCode: model.ModelCode, DisplayName: protocol, Enabled: true,
		Temperature: 0.5, MaxTokens: 1024,
	}
	for _, row := range []any{provider, model, cfg} {
		if err := f.db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	if err := f.db.Model(&botmod.Bot{}).Where("id = ?", f.conv.BotID).
		Update("model_config_id", cfg.ID).Error; err != nil {
		t.Fatalf("rebind bot: %v", err)
	}
}

func newToolFixture(t *testing.T) (*fixture, *toolThenAnswerProvider) {
	t.Helper()
	f := newFixture(t)
	provider := &toolThenAnswerProvider{}
	f.svc.reg.Register(provider)
	f.svc.SetTools(tools.NewRegistry(f.svc.bots, f.convs))
	useProtocol(t, f, "toolfake")
	return f, provider
}

// Bot 开启工具后：模型请求工具 → 我们执行 → 结果回灌 → 模型给出最终答案。
func TestStreamExecutesToolAndContinues(t *testing.T) {
	f, provider := newToolFixture(t)

	bot, err := f.svc.bots.Get(context.Background(), f.conv.BotID)
	if err != nil {
		t.Fatalf("load bot: %v", err)
	}
	allow := true
	if _, err := f.svc.bots.Update(context.Background(), bot.ID, botInputWithTools(allow)); err != nil {
		t.Fatalf("enable tools: %v", err)
	}

	var events []string
	err = f.svc.Stream(context.Background(), f.conv.ID, StreamInput{Content: "有哪些 Bot"},
		func(event string, payload any) error {
			events = append(events, event)
			return nil
		})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	if !provider.sawTools {
		t.Fatal("tools should be declared when the bot allows them")
	}
	if provider.calls < 2 {
		t.Fatalf("expected a second round after the tool result, got %d calls", provider.calls)
	}
	if !provider.seenToolMsg {
		t.Fatal("tool result was not fed back to the model")
	}
	if !containsEvent(events, "tool_result") {
		t.Fatalf("tool_result event missing: %v", events)
	}

	msgs, _, err := f.convs.Messages(context.Background(), f.conv.ID, "", 10)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	assistant := msgs[len(msgs)-1]
	var kinds []string
	for _, part := range assistant.Parts {
		kinds = append(kinds, part.PartType)
	}
	if !containsString(kinds, "tool_call") || !containsString(kinds, "tool_result") {
		t.Fatalf("tool parts not persisted: %v", kinds)
	}

	var text strings.Builder
	for _, part := range assistant.Parts {
		if part.PartType == "text" {
			text.WriteString(part.Content)
		}
	}
	if !strings.Contains(text.String(), "查到 Bot 列表") {
		t.Fatalf("final answer missing: %q", text.String())
	}
}

// 关闭工具时不得声明任何工具，行为与升级前一致。
func TestStreamDoesNotDeclareToolsWhenDisabled(t *testing.T) {
	f, provider := newToolFixture(t)

	if err := f.svc.Stream(context.Background(), f.conv.ID, StreamInput{Content: "随便问问"},
		func(string, any) error { return nil }); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if provider.sawTools {
		t.Fatal("tools must not be declared when the bot disabled them")
	}
	if provider.calls != 1 {
		t.Fatalf("expected a single call, got %d", provider.calls)
	}
}

// 一直请求工具不收敛时，必须在上限处停下并把原因写进正文与 run。
func TestStreamStopsAtToolIterationLimit(t *testing.T) {
	f := newFixture(t)
	looping := &alwaysToolProvider{}
	f.svc.reg.Register(looping)
	f.svc.SetTools(tools.NewRegistry(f.svc.bots, f.convs))
	useProtocol(t, f, "loopfake")

	bot, _ := f.svc.bots.Get(context.Background(), f.conv.BotID)
	allow := true
	if _, err := f.svc.bots.Update(context.Background(), bot.ID, botInputWithTools(allow)); err != nil {
		t.Fatalf("enable tools: %v", err)
	}

	if err := f.svc.Stream(context.Background(), f.conv.ID, StreamInput{Content: "无限循环"},
		func(string, any) error { return nil }); err != nil {
		t.Fatalf("Stream: %v", err)
	}

	if looping.calls > maxToolIterations+1 {
		t.Fatalf("iteration guard did not stop the loop: %d calls", looping.calls)
	}
	msgs, _, err := f.convs.Messages(context.Background(), f.conv.ID, "", 10)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	assistant := msgs[len(msgs)-1]
	var text strings.Builder
	for _, part := range assistant.Parts {
		if part.PartType == "text" {
			text.WriteString(part.Content)
		}
	}
	if !strings.Contains(text.String(), "工具调用上限") {
		t.Fatalf("limit note missing: %q", text.String())
	}
}

type alwaysToolProvider struct{ calls int }

func (p *alwaysToolProvider) Protocol() string { return "loopfake" }
func (p *alwaysToolProvider) Name() string     { return "LoopFake" }

func (p *alwaysToolProvider) ChatStream(_ context.Context, _ gateway.ProviderConfig, req *gateway.ChatRequest) (<-chan gateway.StreamEvent, error) {
	p.calls++
	out := make(chan gateway.StreamEvent, 4)
	go func() {
		defer close(out)
		out <- gateway.StreamEvent{Type: gateway.EventToolCalls, ToolCalls: []gateway.ToolCall{
			{ID: "loop", Name: "current_time", Arguments: "{}"},
		}}
		out <- gateway.StreamEvent{Type: gateway.EventDone}
	}()
	return out, nil
}

func (p *alwaysToolProvider) Chat(context.Context, gateway.ProviderConfig, *gateway.ChatRequest) (string, gateway.Usage, error) {
	return "", gateway.Usage{}, nil
}

func botInputWithTools(allow bool) botmod.Input {
	var in botmod.Input
	in.AllowTools = &allow
	return in
}

func containsEvent(events []string, want string) bool {
	for _, e := range events {
		if e == want {
			return true
		}
	}
	return false
}
