// Package gateway is the single door to every AI provider. Bot/business code
// must never call a vendor SDK directly: it builds a ChatRequest here and gets
// a normalized StreamEvent channel back.
package gateway

import (
	"context"
	"encoding/json"
	"strings"
)

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	// Images 是与这条消息一起送出的图片（多模态）。
	//
	// 空表示纯文本消息 —— 此时适配器发的是简单字符串 content，
	// 而不是多模态数组。这个区别很重要：部分兼容实现只吃字符串。
	Images []Image `json:"images,omitempty"`
	// 工具调用结果专用：role=tool 时必须带 ToolCallID，告诉模型这是哪次调用的回执。
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
}

// Image 是一张要送进模型的图片。
//
// 同时带 Data（base64）与 URL：
//   - OpenAI 兼容协议接受 data URL 或 http URL；
//   - Anthropic 只接受 base64，所以必须把本地文件读成 Data。
//
// 由调用方决定填哪个：本地附件填 Data（模型访问不到我们的内网地址），
// 外部图片可以直接填 URL 省流量。
type Image struct {
	// MIME 形如 image/png。
	MIME string `json:"mime"`
	// Data 是 base64 编码的图片内容（不含 data: 前缀）。
	Data string `json:"data,omitempty"`
	// URL 是可直接访问的地址（可选）。
	URL string `json:"url,omitempty"`
}

// DataURL 返回 data:image/png;base64,... 形式的地址。
func (i Image) DataURL() string {
	if i.Data == "" {
		return i.URL
	}
	return "data:" + i.MIME + ";base64," + i.Data
}

// HasContent 报告这张图片是否有可用数据。
func (i Image) HasContent() bool { return i.Data != "" || i.URL != "" }

// ToolSpec 是提供给模型的工具声明（JSON Schema 描述参数）。
type ToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ToolCall 是模型请求执行的一次工具调用。
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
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
	Tools          []ToolSpec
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
	// 仅在 EventToolCalls 时填充：模型请求执行的工具调用（已按 index 聚合完整）。
	ToolCalls []ToolCall
}

const (
	EventContentDelta  = "content_delta"
	EventThinkingDelta = "thinking_delta"
	EventUsage         = "usage"
	// EventToolCalls 在流结束时一次性给出完整的工具调用列表。
	// 分片增量对上层没有价值（参数 JSON 必须完整才能执行），只会增加复杂度。
	EventToolCalls = "tool_calls"
	EventError     = "error"
	EventDone      = "done"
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
