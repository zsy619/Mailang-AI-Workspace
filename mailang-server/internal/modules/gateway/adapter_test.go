package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The vendor endpoints are not always reachable (or funded) during development,
// but the wire protocol is fixed. These tests replay byte-faithful SSE from a
// fake upstream so the adapters are verified independently of any account.
func TestOpenAIAdapterStreamsProtocol(t *testing.T) {
	var seen struct {
		path    string
		auth    string
		model   string
		stream  bool
		system  string
		lastMsg string
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.path = r.URL.Path
		seen.auth = r.Header.Get("Authorization")

		body, _ := io.ReadAll(r.Body)
		var payload struct {
			Model    string    `json:"model"`
			Stream   bool      `json:"stream"`
			Messages []Message `json:"messages"`
		}
		_ = json.Unmarshal(body, &payload)
		seen.model = payload.Model
		seen.stream = payload.Stream
		if len(payload.Messages) > 0 {
			seen.system = payload.Messages[0].Content
			seen.lastMsg = payload.Messages[len(payload.Messages)-1].Content
		}

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`{"choices":[{"delta":{"reasoning_content":"先想一下："}}]}`,
			`{"choices":[{"delta":{"content":"你好"}}]}`,
			`{"choices":[{"delta":{"content":"，世界"}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`,
		}
		for _, chunk := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", chunk)
			if flusher != nil {
				flusher.Flush()
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer srv.Close()

	p := NewOpenAIProvider()
	events, err := p.ChatStream(context.Background(), ProviderConfig{
		BaseURL: srv.URL, APIKey: "test-key", ModelCode: "gpt-test", Temperature: 0.3, MaxTokens: 64,
	}, &ChatRequest{
		SystemPrompt: "你是测试助手",
		Messages: []Message{
			{Role: "user", Content: "第一句"},
			{Role: "assistant", Content: "好的"},
			{Role: "user", Content: "最后一句"},
		},
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}

	var text, thinking strings.Builder
	var usage *Usage
	var done bool

	for ev := range events {
		switch ev.Type {
		case EventContentDelta:
			text.WriteString(ev.Text)
		case EventThinkingDelta:
			thinking.WriteString(ev.Text)
		case EventUsage:
			usage = ev.Usage
		case EventDone:
			done = true
		case EventError:
			t.Fatalf("unexpected error event: %s", ev.Err)
		}
	}

	if got, want := text.String(), "你好，世界"; got != want {
		t.Fatalf("streamed text = %q, want %q", got, want)
	}
	if thinking.String() == "" {
		t.Fatal("reasoning_content should surface as thinking_delta")
	}
	if usage == nil || usage.TotalTokens != 18 || usage.PromptTokens != 11 || usage.CompletionTokens != 7 {
		t.Fatalf("usage = %+v", usage)
	}
	if !done {
		t.Fatal("stream must end with a done event")
	}

	if seen.path != "/chat/completions" {
		t.Fatalf("path = %q", seen.path)
	}
	if seen.auth != "Bearer test-key" {
		t.Fatalf("authorization header = %q", seen.auth)
	}
	if seen.model != "gpt-test" || !seen.stream {
		t.Fatalf("model=%q stream=%v", seen.model, seen.stream)
	}
	if seen.system != "你是测试助手" {
		t.Fatalf("system prompt not forwarded, got %q", seen.system)
	}
	if seen.lastMsg != "最后一句" {
		t.Fatalf("history not forwarded, last message = %q", seen.lastMsg)
	}
}

func TestOpenAIAdapterSurfacesHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Invalid API key"}}`))
	}))
	defer srv.Close()

	p := NewOpenAIProvider()
	_, err := p.ChatStream(context.Background(), ProviderConfig{
		BaseURL: srv.URL, APIKey: "bad", ModelCode: "gpt-test",
	}, &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err == nil {
		t.Fatal("401 must return an error, not an empty stream")
	}
	if !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "Invalid API key") {
		t.Fatalf("error should include status and vendor message, got %q", err.Error())
	}
}

func TestOpenAIAdapterRequiresAPIKey(t *testing.T) {
	p := NewOpenAIProvider()
	if _, err := p.ChatStream(context.Background(), ProviderConfig{BaseURL: "http://127.0.0.1:1", ModelCode: "x"}, &ChatRequest{}); err == nil {
		t.Fatal("missing API key must fail fast instead of hitting the network")
	}
}

func TestAnthropicAdapterStreamsProtocol(t *testing.T) {
	var seen struct {
		path      string
		apiKey    string
		version   string
		system    string
		maxTokens float64
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.path = r.URL.Path
		seen.apiKey = r.Header.Get("x-api-key")
		seen.version = r.Header.Get("anthropic-version")

		body, _ := io.ReadAll(r.Body)
		var payload struct {
			System    string  `json:"system"`
			MaxTokens float64 `json:"max_tokens"`
		}
		_ = json.Unmarshal(body, &payload)
		seen.system = payload.System
		seen.maxTokens = payload.MaxTokens

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		write := func(event, data string) {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
			if flusher != nil {
				flusher.Flush()
			}
		}
		write("message_start", `{"message":{"usage":{"input_tokens":11}}}`)
		write("content_block_delta", `{"delta":{"type":"thinking_delta","thinking":"考虑中"}}`)
		write("content_block_delta", `{"delta":{"type":"text_delta","text":"你好"}}`)
		write("content_block_delta", `{"delta":{"type":"text_delta","text":"，世界"}}`)
		write("message_delta", `{"usage":{"output_tokens":7}}`)
		write("message_stop", `{}`)
	}))
	defer srv.Close()

	p := NewAnthropicProvider()
	events, err := p.ChatStream(context.Background(), ProviderConfig{
		BaseURL: srv.URL, APIKey: "sk-ant-test", ModelCode: "claude-test", MaxTokens: 256,
	}, &ChatRequest{
		SystemPrompt: "你是测试助手",
		Messages:     []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}

	var text, thinking strings.Builder
	var usage *Usage
	for ev := range events {
		switch ev.Type {
		case EventContentDelta:
			text.WriteString(ev.Text)
		case EventThinkingDelta:
			thinking.WriteString(ev.Text)
		case EventUsage:
			usage = ev.Usage
		case EventError:
			t.Fatalf("unexpected error: %s", ev.Err)
		}
	}

	if text.String() != "你好，世界" {
		t.Fatalf("text = %q", text.String())
	}
	if thinking.String() != "考虑中" {
		t.Fatalf("thinking = %q", thinking.String())
	}
	if usage == nil || usage.PromptTokens != 11 || usage.CompletionTokens != 7 || usage.TotalTokens != 18 {
		t.Fatalf("usage = %+v", usage)
	}

	if seen.path != "/v1/messages" {
		t.Fatalf("path = %q", seen.path)
	}
	if seen.apiKey != "sk-ant-test" || seen.version == "" {
		t.Fatalf("headers: key=%q version=%q", seen.apiKey, seen.version)
	}
	if seen.system != "你是测试助手" || seen.maxTokens != 256 {
		t.Fatalf("payload: system=%q maxTokens=%v", seen.system, seen.maxTokens)
	}
}
