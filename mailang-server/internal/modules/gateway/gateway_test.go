package gateway

import (
	"context"
	"strings"
	"testing"
)

// The mock provider stands in for a real vendor, so its event contract is what
// the SSE layer and persistence rely on. Test it explicitly.
func TestMockProviderStreamContract(t *testing.T) {
	p := NewMockProvider()
	req := &ChatRequest{
		SystemPrompt: "你是一位技术顾问",
		Messages:     []Message{{Role: "user", Content: "帮我评估一下这个架构"}},
	}

	events, err := p.ChatStream(context.Background(), ProviderConfig{ModelCode: "mailang-demo"}, req)
	if err != nil {
		t.Fatalf("ChatStream returned error: %v", err)
	}

	var (
		text        strings.Builder
		thinking    strings.Builder
		contentSeen int
		usage       *Usage
		sawDone     bool
	)

	for ev := range events {
		switch ev.Type {
		case EventContentDelta:
			contentSeen++
			text.WriteString(ev.Text)
		case EventThinkingDelta:
			thinking.WriteString(ev.Text)
		case EventUsage:
			usage = ev.Usage
		case EventDone:
			sawDone = true
		case EventError:
			t.Fatalf("unexpected error event: %s", ev.Err)
		}
	}

	if !sawDone {
		t.Fatal("stream must terminate with a done event")
	}
	if contentSeen < 10 {
		t.Fatalf("expected incremental deltas, got %d", contentSeen)
	}
	if !strings.Contains(text.String(), "麦浪") {
		t.Fatalf("reply should reference the product, got %q", text.String())
	}
	if thinking.Len() == 0 {
		t.Fatal("expected thinking deltas for the mock provider")
	}
	if usage == nil || usage.TotalTokens <= 0 {
		t.Fatalf("expected usage to be reported, got %+v", usage)
	}
}

func TestRegistryResolvesKnownProtocols(t *testing.T) {
	reg := NewRegistry()
	reg.Register(NewMockProvider())
	reg.Register(NewOpenAIProvider())
	reg.Register(NewAnthropicProvider())

	for _, protocol := range []string{"mock", "openai", "anthropic", "OpenAI"} {
		if _, err := reg.Get(protocol); err != nil {
			t.Fatalf("protocol %q should be registered: %v", protocol, err)
		}
	}

	if _, err := reg.Get("gemini"); err == nil {
		t.Fatal("unregistered protocol must return an explicit error, not a silent fallback")
	}
}

func TestNormalizeBaseURL(t *testing.T) {
	if got := NormalizeBaseURL("https://api.deepseek.com/v1/", "x"); got != "https://api.deepseek.com/v1" {
		t.Fatalf("trailing slash not trimmed: %q", got)
	}
	if got := NormalizeBaseURL("", "https://api.openai.com/v1"); got != "https://api.openai.com/v1" {
		t.Fatalf("fallback not applied: %q", got)
	}
}
