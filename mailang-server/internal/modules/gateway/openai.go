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

// OpenAIProvider speaks the OpenAI Chat Completions wire format, which is also
// implemented by DeepSeek, Moonshot, Qwen, vLLM, Ollama and most gateways.
type OpenAIProvider struct {
	client *http.Client
	idle   time.Duration
}

func NewOpenAIProvider() *OpenAIProvider {
	return &OpenAIProvider{client: newStreamClient(), idle: defaultStreamIdle}
}

func (p *OpenAIProvider) Protocol() string { return "openai" }
func (p *OpenAIProvider) Name() string     { return "OpenAI 兼容" }

type openAIRequest struct {
	Model       string          `json:"model"`
	Messages    []Message       `json:"messages"`
	Stream      bool            `json:"stream"`
	Temperature float64         `json:"temperature,omitempty"`
	MaxTokens   int             `json:"max_tokens,omitempty"`
	StreamOpts  *openAIStreamOp `json:"stream_options,omitempty"`
}

type openAIStreamOp struct {
	IncludeUsage bool `json:"include_usage"`
}

type openAIDelta struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

func buildOpenAIMessages(req *ChatRequest) []Message {
	out := make([]Message, 0, len(req.Messages)+1)
	if strings.TrimSpace(req.SystemPrompt) != "" {
		out = append(out, Message{Role: "system", Content: req.SystemPrompt})
	}
	out = append(out, req.Messages...)
	return out
}

func (p *OpenAIProvider) newRequest(ctx context.Context, cfg ProviderConfig, req *ChatRequest, stream bool) (*http.Request, error) {
	body := openAIRequest{
		Model:       cfg.ModelCode,
		Messages:    buildOpenAIMessages(req),
		Stream:      stream,
		Temperature: cfg.Temperature,
		MaxTokens:   cfg.MaxTokens,
	}
	if stream {
		body.StreamOpts = &openAIStreamOp{IncludeUsage: true}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	url := NormalizeBaseURL(cfg.BaseURL, "https://api.openai.com/v1") + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if cfg.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}
	if stream {
		httpReq.Header.Set("Accept", "text/event-stream")
	}
	return httpReq, nil
}

func (p *OpenAIProvider) ChatStream(ctx context.Context, cfg ProviderConfig, req *ChatRequest) (<-chan StreamEvent, error) {
	httpReq, err := p.newRequest(ctx, cfg, req, true)
	if err != nil {
		return nil, err
	}
	if cfg.APIKey == "" {
		return nil, fmt.Errorf("该模型配置缺少 API Key")
	}
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("连接模型服务失败: %w", err)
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

		var usage *Usage
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			guard.touch()
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, ":") {
				continue
			}
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "[DONE]" {
				break
			}
			var chunk openAIDelta
			if err := json.Unmarshal([]byte(data), &chunk); err != nil {
				continue
			}
			if chunk.Error != nil {
				if !emit(ctx, out, StreamEvent{Type: EventError, Err: chunk.Error.Message}) {
					return
				}
				return
			}
			if chunk.Usage != nil {
				usage = &Usage{
					PromptTokens:     chunk.Usage.PromptTokens,
					CompletionTokens: chunk.Usage.CompletionTokens,
					TotalTokens:      chunk.Usage.TotalTokens,
				}
			}
			if len(chunk.Choices) > 0 {
				delta := chunk.Choices[0].Delta
				if delta.ReasoningContent != "" {
					if !emit(ctx, out, StreamEvent{Type: EventThinkingDelta, Text: delta.ReasoningContent}) {
						return
					}
				}
				if delta.Content != "" {
					if !emit(ctx, out, StreamEvent{Type: EventContentDelta, Text: delta.Content}) {
						return
					}
				}
			}
		}
		if err := scanner.Err(); err != nil && ctx.Err() == nil {
			msg := "读取模型流失败: " + err.Error()
			if guard.timedOut() {
				msg = guard.timeoutMessage()
			}
			if !emit(ctx, out, StreamEvent{Type: EventError, Err: msg}) {
				return
			}
			return
		}
		if usage != nil {
			if !emit(ctx, out, StreamEvent{Type: EventUsage, Usage: usage}) {
				return
			}
		}
		if !emit(ctx, out, StreamEvent{Type: EventDone}) {
			return
		}
	}()
	return out, nil
}

func (p *OpenAIProvider) Chat(ctx context.Context, cfg ProviderConfig, req *ChatRequest) (string, Usage, error) {
	httpReq, err := p.newRequest(ctx, cfg, req, false)
	if err != nil {
		return "", Usage{}, err
	}
	if cfg.APIKey == "" {
		return "", Usage{}, fmt.Errorf("该模型配置缺少 API Key")
	}
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return "", Usage{}, fmt.Errorf("连接模型服务失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", Usage{}, fmt.Errorf("%s", FormatHTTPError(resp.StatusCode, raw))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", Usage{}, fmt.Errorf("解析模型响应失败: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", Usage{}, fmt.Errorf("模型返回空结果")
	}
	return parsed.Choices[0].Message.Content, Usage{
		PromptTokens:     parsed.Usage.PromptTokens,
		CompletionTokens: parsed.Usage.CompletionTokens,
		TotalTokens:      parsed.Usage.TotalTokens,
	}, nil
}
