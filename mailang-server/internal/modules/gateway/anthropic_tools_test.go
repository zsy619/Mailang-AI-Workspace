package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Anthropic 的工具声明用 input_schema，而不是 OpenAI 的 parameters。
func TestAnthropicToolDeclarationUsesInputSchema(t *testing.T) {
	var captured struct {
		Tools    []map[string]any `json:"tools"`
		Messages []map[string]any `json:"messages"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &captured)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: message_stop\ndata: {}\n\n"))
	}))
	defer srv.Close()

	p := NewAnthropicProvider()
	events, err := p.ChatStream(context.Background(), ProviderConfig{
		BaseURL: srv.URL, APIKey: "k", ModelCode: "claude",
	}, &ChatRequest{
		Messages: []Message{{Role: "user", Content: "有哪些 Bot"}},
		Tools: []ToolSpec{{
			Name: "list_bots", Description: "列出 Bot",
			Parameters: json.RawMessage(`{"type":"object","properties":{}}`),
		}},
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	for range events {
	}

	if len(captured.Tools) != 1 {
		t.Fatalf("tools = %d", len(captured.Tools))
	}
	if _, ok := captured.Tools[0]["input_schema"]; !ok {
		t.Fatalf("must use input_schema: %#v", captured.Tools[0])
	}
	if _, ok := captured.Tools[0]["parameters"]; ok {
		t.Fatalf("must not send OpenAI-style parameters: %#v", captured.Tools[0])
	}
}

// assistant 的工具调用是 tool_use block，参数必须还原成 JSON 对象；
// 工具回执是 user 消息里的 tool_result block，连续多个要合并。
func TestAnthropicMessageConversionForTools(t *testing.T) {
	var captured struct {
		Messages []struct {
			Role    string           `json:"role"`
			Content []map[string]any `json:"content"`
		} `json:"messages"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &captured)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: message_stop\ndata: {}\n\n"))
	}))
	defer srv.Close()

	p := NewAnthropicProvider()
	events, err := p.ChatStream(context.Background(), ProviderConfig{
		BaseURL: srv.URL, APIKey: "k", ModelCode: "claude",
	}, &ChatRequest{
		Messages: []Message{
			{Role: "user", Content: "查两个东西"},
			{Role: "assistant", Content: "好的", ToolCalls: []ToolCall{
				{ID: "t1", Name: "list_bots", Arguments: `{"a":1}`},
				{ID: "t2", Name: "current_time", Arguments: ``},
			}},
			{Role: "tool", Content: "结果一", ToolCallID: "t1"},
			{Role: "tool", Content: "结果二", ToolCallID: "t2"},
		},
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	for range events {
	}

	if len(captured.Messages) != 3 {
		t.Fatalf("messages = %d, want 3 (user, assistant, merged tool results)", len(captured.Messages))
	}

	// assistant：text block + 两个 tool_use block
	assistant := captured.Messages[1]
	if assistant.Role != "assistant" {
		t.Fatalf("second message role = %q", assistant.Role)
	}
	if len(assistant.Content) != 3 {
		t.Fatalf("assistant blocks = %d, want 3: %#v", len(assistant.Content), assistant.Content)
	}
	if assistant.Content[0]["type"] != "text" {
		t.Fatalf("first block should be text: %#v", assistant.Content[0])
	}
	toolUse := assistant.Content[1]
	if toolUse["type"] != "tool_use" || toolUse["id"] != "t1" || toolUse["name"] != "list_bots" {
		t.Fatalf("tool_use block wrong: %#v", toolUse)
	}
	// 参数必须是对象，不是字符串
	if _, ok := toolUse["input"].(map[string]any); !ok {
		t.Fatalf("input must be a JSON object, got %#v", toolUse["input"])
	}

	// 空参数要补成 {}
	if input, ok := assistant.Content[2]["input"].(map[string]any); !ok || len(input) != 0 {
		t.Fatalf("empty arguments should become {}, got %#v", assistant.Content[2]["input"])
	}

	// 两个工具结果合并进同一条 user 消息
	merged := captured.Messages[2]
	if merged.Role != "user" {
		t.Fatalf("tool results must be a user message, got %q", merged.Role)
	}
	if len(merged.Content) != 2 {
		t.Fatalf("tool_result blocks = %d, want 2 (merged): %#v", len(merged.Content), merged.Content)
	}
	for i, wantID := range []string{"t1", "t2"} {
		block := merged.Content[i]
		if block["type"] != "tool_result" || block["tool_use_id"] != wantID {
			t.Fatalf("block %d wrong: %#v", i, block)
		}
	}
}

// 流里把 tool_use 的分片参数拼完整后一次性给出。
func TestAnthropicStreamsToolCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		write := func(event, data string) {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
		}
		write("message_start", `{"message":{"usage":{"input_tokens":12}}}`)
		write("content_block_start", `{"index":0,"content_block":{"type":"tool_use","id":"tu-1","name":"search_conversations"}}`)
		// 参数被拆成三段
		write("content_block_delta", `{"index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":"}}`)
		write("content_block_delta", `{"index":0,"delta":{"type":"input_json_delta","partial_json":"\"Kube"}}`)
		write("content_block_delta", `{"index":0,"delta":{"type":"input_json_delta","partial_json":"rnetes\"}"}}`)
		write("content_block_stop", `{"index":0}`)
		write("message_delta", `{"usage":{"output_tokens":9}}`)
		write("message_stop", `{}`)
	}))
	defer srv.Close()

	p := NewAnthropicProvider()
	events, err := p.ChatStream(context.Background(), ProviderConfig{
		BaseURL: srv.URL, APIKey: "k", ModelCode: "claude",
	}, &ChatRequest{Messages: []Message{{Role: "user", Content: "搜一下"}}})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}

	var calls []ToolCall
	var usage *Usage
	for ev := range events {
		switch ev.Type {
		case EventToolCalls:
			calls = ev.ToolCalls
		case EventUsage:
			usage = ev.Usage
		case EventError:
			t.Fatalf("unexpected error: %s", ev.Err)
		}
	}

	if len(calls) != 1 {
		t.Fatalf("tool calls = %d, want 1", len(calls))
	}
	if calls[0].Name != "search_conversations" || calls[0].ID != "tu-1" {
		t.Fatalf("call wrong: %+v", calls[0])
	}
	if calls[0].Arguments != `{"query":"Kubernetes"}` {
		t.Fatalf("arguments not reassembled: %q", calls[0].Arguments)
	}
	if usage == nil || usage.PromptTokens != 12 || usage.CompletionTokens != 9 {
		t.Fatalf("usage = %+v", usage)
	}
}

// 纯文本流不能被工具解析影响。
func TestAnthropicPlainTextStillWorks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"你好\"}}\n\n")
		fmt.Fprint(w, "event: message_stop\ndata: {}\n\n")
	}))
	defer srv.Close()

	p := NewAnthropicProvider()
	events, err := p.ChatStream(context.Background(), ProviderConfig{
		BaseURL: srv.URL, APIKey: "k", ModelCode: "claude",
	}, &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	var text string
	var sawTool bool
	for ev := range events {
		switch ev.Type {
		case EventContentDelta:
			text += ev.Text
		case EventToolCalls:
			sawTool = true
		}
	}
	if text != "你好" {
		t.Fatalf("text = %q", text)
	}
	if sawTool {
		t.Fatal("plain text stream must not emit tool calls")
	}
}
