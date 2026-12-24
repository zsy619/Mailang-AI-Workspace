package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// 真实供应商对 tool_calls 的结构有硬要求：assistant 消息里必须是
// {"function":{"name","arguments"}} 嵌套。缺这层转换，第二轮请求会被拒。
func TestOpenAIWireFormatForToolCalls(t *testing.T) {
	var captured struct {
		Messages []map[string]any `json:"messages"`
		Tools    []map[string]any `json:"tools"`
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &captured)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()

	p := NewOpenAIProvider()
	events, err := p.ChatStream(context.Background(), ProviderConfig{
		BaseURL: srv.URL, APIKey: "k", ModelCode: "m",
	}, &ChatRequest{
		Messages: []Message{
			{Role: "user", Content: "有哪些 Bot"},
			{Role: "assistant", Content: "我查一下", ToolCalls: []ToolCall{
				{ID: "call-1", Name: "list_bots", Arguments: `{}`},
			}},
			{Role: "tool", Content: "技术分析专家", ToolCallID: "call-1"},
		},
		Tools: []ToolSpec{{
			Name: "list_bots", Description: "列出 Bot", Parameters: json.RawMessage(`{"type":"object","properties":{}}`),
		}},
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	for range events {
	}

	if len(captured.Messages) != 3 {
		t.Fatalf("messages = %d, want 3", len(captured.Messages))
	}

	// assistant 的 tool_calls 必须是嵌套结构
	assistant := captured.Messages[1]
	calls, ok := assistant["tool_calls"].([]any)
	if !ok || len(calls) != 1 {
		t.Fatalf("tool_calls missing or wrong shape: %#v", assistant["tool_calls"])
	}
	call, _ := calls[0].(map[string]any)
	if call["type"] != "function" || call["id"] != "call-1" {
		t.Fatalf("tool_call envelope wrong: %#v", call)
	}
	fn, ok := call["function"].(map[string]any)
	if !ok {
		t.Fatalf("function must be nested object, got %#v", call["function"])
	}
	if fn["name"] != "list_bots" {
		t.Fatalf("function name = %#v", fn["name"])
	}

	// tool 回执必须带 tool_call_id
	toolMsg := captured.Messages[2]
	if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "call-1" {
		t.Fatalf("tool message wrong: %#v", toolMsg)
	}

	// tools 声明必须是 {"type":"function","function":{...}}
	if len(captured.Tools) != 1 {
		t.Fatalf("tools = %d", len(captured.Tools))
	}
	decl := captured.Tools[0]
	if decl["type"] != "function" {
		t.Fatalf("tool decl type = %#v", decl["type"])
	}
	if _, ok := decl["function"].(map[string]any); !ok {
		t.Fatalf("tool decl function must be nested: %#v", decl)
	}
}

// 没有工具时不能凭空塞一个空 tools 字段（部分供应商对空数组敏感）。
func TestOpenAIOmitsToolsWhenEmpty(t *testing.T) {
	var raw map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &raw)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()

	p := NewOpenAIProvider()
	events, err := p.ChatStream(context.Background(), ProviderConfig{
		BaseURL: srv.URL, APIKey: "k", ModelCode: "m",
	}, &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	for range events {
	}

	if _, exists := raw["tools"]; exists {
		t.Fatalf("tools must be omitted when empty, got %#v", raw["tools"])
	}
}
