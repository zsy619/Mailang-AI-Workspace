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
	Messages    []openAIMessage `json:"messages"`
	Tools       []openAITool    `json:"tools,omitempty"`
	Stream      bool            `json:"stream"`
	Temperature float64         `json:"temperature,omitempty"`
	MaxTokens   int             `json:"max_tokens,omitempty"`
	StreamOpts  *openAIStreamOp `json:"stream_options,omitempty"`
}

// openAIMessage 是出站消息的线上格式。
//
// 关键点：assistant 的 tool_calls 必须是 {"function":{"name","arguments"}} 嵌套结构，
// 而内部 Message.ToolCalls 是扁平字段。缺这一层转换，第二轮请求会被供应商拒绝。
type openAIMessage struct {
	Role string `json:"role"`
	// Content 是 any 而不是 string：纯文本消息发字符串，
	// 带图片的消息发 [{type:"text"},{type:"image_url"}] 数组。
	//
	// 为什么不统一发数组：部分 OpenAI 兼容实现（本地 vLLM、老版 Ollama）
	// 只吃字符串，发数组会直接 400。所以按需升级。
	Content    any              `json:"content"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
}

// openAIContentPart 是多模态 content 数组里的一项。
type openAIContentPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

type openAIImageURL struct {
	URL string `json:"url"`
}

type openAIToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function openAIToolCallFunc `json:"function"`
}

type openAIToolCallFunc struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// toOpenAIMessages 把内部消息转成线上格式。
func toOpenAIMessages(in []Message) []openAIMessage {
	out := make([]openAIMessage, 0, len(in))
	for _, m := range in {
		msg := openAIMessage{Role: m.Role, ToolCallID: m.ToolCallID}
		// 有可用图片时才升级成多模态数组；否则保持字符串。
		parts := make([]openAIContentPart, 0, len(m.Images)+1)
		if m.Content != "" {
			parts = append(parts, openAIContentPart{Type: "text", Text: m.Content})
		}
		for _, img := range m.Images {
			if !img.HasContent() {
				continue
			}
			parts = append(parts, openAIContentPart{
				Type:     "image_url",
				ImageURL: &openAIImageURL{URL: img.DataURL()},
			})
		}
		if len(parts) == 0 {
			// 既没文字也没图片：仍发空字符串，保持消息条数不变
			// （模型对「缺一条历史」比「空内容」更敏感）。
			msg.Content = ""
		} else if len(parts) == 1 && parts[0].Type == "text" {
			msg.Content = parts[0].Text
		} else {
			msg.Content = parts
		}
		if len(m.ToolCalls) > 0 {
			msg.ToolCalls = make([]openAIToolCall, 0, len(m.ToolCalls))
			for _, call := range m.ToolCalls {
				msg.ToolCalls = append(msg.ToolCalls, openAIToolCall{
					ID:   call.ID,
					Type: "function",
					Function: openAIToolCallFunc{
						Name:      call.Name,
						Arguments: call.Arguments,
					},
				})
			}
		}
		out = append(out, msg)
	}
	return out
}

// OpenAI 的工具声明是 {"type":"function","function":{...}} 的嵌套结构。
type openAITool struct {
	Type     string           `json:"type"`
	Function openAIToolDefine `json:"function"`
}

type openAIToolDefine struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type openAIStreamOp struct {
	IncludeUsage bool `json:"include_usage"`
}

type openAIDelta struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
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

func buildOpenAIMessages(req *ChatRequest) []openAIMessage {
	in := make([]Message, 0, len(req.Messages)+1)
	if strings.TrimSpace(req.SystemPrompt) != "" {
		in = append(in, Message{Role: "system", Content: req.SystemPrompt})
	}
	in = append(in, req.Messages...)
	return toOpenAIMessages(in)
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
	if len(req.Tools) > 0 {
		body.Tools = make([]openAITool, 0, len(req.Tools))
		for _, tool := range req.Tools {
			body.Tools = append(body.Tools, openAITool{
				Type: "function",
				Function: openAIToolDefine{
					Name:        tool.Name,
					Description: tool.Description,
					Parameters:  tool.Parameters,
				},
			})
		}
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
		// 按 index 聚合分片：OpenAI 把同一调用的 name/arguments 拆成多个 chunk，
		// 只有拼完整才能执行。
		type pendingCall struct {
			id        string
			name      string
			arguments strings.Builder
		}
		partials := map[int]*pendingCall{}
		order := make([]int, 0, 2)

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
				for _, tc := range delta.ToolCalls {
					slot, ok := partials[tc.Index]
					if !ok {
						slot = &pendingCall{}
						partials[tc.Index] = slot
						order = append(order, tc.Index)
					}
					if tc.ID != "" {
						slot.id = tc.ID
					}
					if tc.Function.Name != "" {
						slot.name = tc.Function.Name
					}
					slot.arguments.WriteString(tc.Function.Arguments)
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
		// 工具有分片就整体发一次，执行方拿到的一定是完整调用。
		if len(order) > 0 {
			calls := make([]ToolCall, 0, len(order))
			for _, idx := range order {
				slot := partials[idx]
				if slot.name == "" {
					continue
				}
				calls = append(calls, ToolCall{ID: slot.id, Name: slot.name, Arguments: slot.arguments.String()})
			}
			if len(calls) > 0 {
				if !emit(ctx, out, StreamEvent{Type: EventToolCalls, ToolCalls: calls}) {
					return
				}
			}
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
