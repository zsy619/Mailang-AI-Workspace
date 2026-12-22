package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// AnthropicProvider speaks the Messages API. It is intentionally NOT mapped onto
// the OpenAI shape: system prompts and usage accounting differ.
type AnthropicProvider struct {
	client *http.Client
	idle   time.Duration
}

func NewAnthropicProvider() *AnthropicProvider {
	return &AnthropicProvider{client: newStreamClient(), idle: defaultStreamIdle}
}

func (p *AnthropicProvider) Protocol() string { return "anthropic" }
func (p *AnthropicProvider) Name() string     { return "Anthropic" }

type anthropicRequest struct {
	Model       string    `json:"model"`
	System      string    `json:"system,omitempty"`
	Messages    []Message `json:"messages"`
	MaxTokens   int       `json:"max_tokens"`
	Temperature float64   `json:"temperature,omitempty"`
	Stream      bool      `json:"stream"`
}

func (p *AnthropicProvider) newRequest(ctx context.Context, cfg ProviderConfig, req *ChatRequest, stream bool) (*http.Request, error) {
	maxTokens := cfg.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	body := anthropicRequest{
		Model:       cfg.ModelCode,
		System:      req.SystemPrompt,
		Messages:    req.Messages,
		MaxTokens:   maxTokens,
		Temperature: cfg.Temperature,
		Stream:      stream,
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	base := NormalizeBaseURL(cfg.BaseURL, "https://api.anthropic.com")
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/messages", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	if cfg.APIKey != "" {
		httpReq.Header.Set("x-api-key", cfg.APIKey)
	}
	if stream {
		httpReq.Header.Set("Accept", "text/event-stream")
	}
	return httpReq, nil
}

func (p *AnthropicProvider) ChatStream(ctx context.Context, cfg ProviderConfig, req *ChatRequest) (<-chan StreamEvent, error) {
	if cfg.APIKey == "" {
		return nil, fmt.Errorf("该模型配置缺少 API Key")
	}
	httpReq, err := p.newRequest(ctx, cfg, req, true)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("连接 Anthropic 失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("%s", FormatHTTPError(resp.StatusCode, raw))
	}

	out := make(chan StreamEvent, 64)
	go func() {
		defer close(out)
		defer resp.Body.Close()

		guard := newIdleGuard(p.idle, func() { _ = resp.Body.Close() })
		defer guard.stop()

		var usage Usage
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		eventName := ""
		for scanner.Scan() {
			guard.touch()
			line := strings.TrimSpace(scanner.Text())
			if strings.HasPrefix(line, "event:") {
				eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
				continue
			}
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			switch eventName {
			case "content_block_delta":
				var ev struct {
					Delta struct {
						Type     string `json:"type"`
						Text     string `json:"text"`
						Thinking string `json:"thinking"`
					} `json:"delta"`
				}
				if json.Unmarshal([]byte(data), &ev) == nil {
					if ev.Delta.Type == "thinking_delta" && ev.Delta.Thinking != "" {
						if !emit(ctx, out, StreamEvent{Type: EventThinkingDelta, Text: ev.Delta.Thinking}) {
							return
						}
					} else if ev.Delta.Text != "" {
						if !emit(ctx, out, StreamEvent{Type: EventContentDelta, Text: ev.Delta.Text}) {
							return
						}
					}
				}
			case "message_start":
				var ev struct {
					Message struct {
						Usage struct {
							InputTokens int `json:"input_tokens"`
						} `json:"usage"`
					} `json:"message"`
				}
				if json.Unmarshal([]byte(data), &ev) == nil {
					usage.PromptTokens = ev.Message.Usage.InputTokens
				}
			case "message_delta":
				var ev struct {
					Usage struct {
						OutputTokens int `json:"output_tokens"`
					} `json:"usage"`
				}
				if json.Unmarshal([]byte(data), &ev) == nil {
					usage.CompletionTokens = ev.Usage.OutputTokens
				}
			case "error":
				var ev struct {
					Error struct {
						Message string `json:"message"`
					} `json:"error"`
				}
				if json.Unmarshal([]byte(data), &ev) == nil {
					if !emit(ctx, out, StreamEvent{Type: EventError, Err: ev.Error.Message}) {
						return
					}
					return
				}
			}
		}
		if err := scanner.Err(); err != nil && ctx.Err() == nil {
			msg := "读取 Anthropic 流失败: " + err.Error()
			if guard.timedOut() {
				msg = guard.timeoutMessage()
			}
			if !emit(ctx, out, StreamEvent{Type: EventError, Err: msg}) {
				return
			}
			return
		}
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
		if usage.TotalTokens > 0 {
			if !emit(ctx, out, StreamEvent{Type: EventUsage, Usage: &usage}) {
				return
			}
		}
		if !emit(ctx, out, StreamEvent{Type: EventDone}) {
			return
		}
	}()
	return out, nil
}

func (p *AnthropicProvider) Chat(ctx context.Context, cfg ProviderConfig, req *ChatRequest) (string, Usage, error) {
	if cfg.APIKey == "" {
		return "", Usage{}, fmt.Errorf("该模型配置缺少 API Key")
	}
	httpReq, err := p.newRequest(ctx, cfg, req, false)
	if err != nil {
		return "", Usage{}, err
	}
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return "", Usage{}, fmt.Errorf("连接 Anthropic 失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", Usage{}, fmt.Errorf("%s", FormatHTTPError(resp.StatusCode, raw))
	}
	var parsed struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", Usage{}, fmt.Errorf("解析 Anthropic 响应失败: %w", err)
	}
	var b strings.Builder
	for _, c := range parsed.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	usage := Usage{
		PromptTokens:     parsed.Usage.InputTokens,
		CompletionTokens: parsed.Usage.OutputTokens,
		TotalTokens:      parsed.Usage.InputTokens + parsed.Usage.OutputTokens,
	}
	return b.String(), usage, nil
}
