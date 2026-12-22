// Package gateway is the single door to every AI provider. Bot/business code
// must never call a vendor SDK directly: it builds a ChatRequest here and gets
// a normalized StreamEvent channel back.
package gateway

import (
	"context"
	"strings"
)

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Capabilities struct {
	Streaming   bool
	Vision      bool
	ToolCalling bool
	Reasoning   bool
	Embedding   bool
}

type ChatRequest struct {
	ConversationID string
	BotID          string
	Model          string
	SystemPrompt   string
	Messages       []Message
	Temperature    *float64
	MaxTokens      *int
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// StreamEvent types: content_delta, thinking_delta, usage, error, done.
type StreamEvent struct {
	Type  string
	Text  string
	Usage *Usage
	Err   string
}

const (
	EventContentDelta  = "content_delta"
	EventThinkingDelta = "thinking_delta"
	EventUsage         = "usage"
	EventError         = "error"
	EventDone          = "done"
)

// emit publishes one event without ever dropping it. It returns false only when
// the consumer is gone (ctx cancelled), which tells the producer to stop.
//
// A non-blocking send here would silently swallow tokens whenever the SSE
// writer is slower than the model — content would be lost with no error.
func emit(ctx context.Context, ch chan<- StreamEvent, ev StreamEvent) bool {
	select {
	case ch <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}

// ProviderConfig is resolved credential + endpoint data, never persisted raw.
type ProviderConfig struct {
	BaseURL     string
	APIKey      string
	ModelCode   string
	Temperature float64
	MaxTokens   int
}

type Provider interface {
	// Protocol is the registry key: openai | anthropic | mock.
	Protocol() string
	Name() string
	// ChatStream returns a channel closed by the producer. A provider must send
	// exactly one terminal event (done or error) before closing.
	ChatStream(ctx context.Context, cfg ProviderConfig, req *ChatRequest) (<-chan StreamEvent, error)
	// Chat is the non-streaming path used by connectivity tests.
	Chat(ctx context.Context, cfg ProviderConfig, req *ChatRequest) (string, Usage, error)
}

type Registry struct {
	providers map[string]Provider
}

func NewRegistry() *Registry {
	return &Registry{providers: map[string]Provider{}}
}

func (r *Registry) Register(p Provider) {
	r.providers[p.Protocol()] = p
}

// Get resolves a provider by protocol, falling back to the OpenAI-compatible
// adapter for any vendor that speaks the same wire format.
func (r *Registry) Get(protocol string) (Provider, error) {
	key := strings.ToLower(strings.TrimSpace(protocol))
	if p, ok := r.providers[key]; ok {
		return p, nil
	}
	return nil, ErrUnsupportedProtocol(key)
}

func ErrUnsupportedProtocol(protocol string) error {
	return &UnsupportedProtocolError{Protocol: protocol}
}

type UnsupportedProtocolError struct{ Protocol string }

func (e *UnsupportedProtocolError) Error() string {
	return "暂不支持的模型协议: " + e.Protocol
}

func NormalizeBaseURL(base string, fallback string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = fallback
	}
	return strings.TrimSuffix(base, "/")
}
