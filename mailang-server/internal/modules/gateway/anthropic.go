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
	Model       string             `json:"model"`
	System      string             `json:"system,omitempty"`
	Messages    []anthropicMessage `json:"messages"`
	Tools       []anthropicTool    `json:"tools,omitempty"`
	MaxTokens   int                `json:"max_tokens"`
	Temperature float64            `json:"temperature,omitempty"`
	Stream      bool               `json:"stream"`
}

// Anthropic 的 tools 用 input_schema，而不是 OpenAI 的 parameters。
type anthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// 消息内容是「内容块数组」，文本、工具调用、工具结果都是 block。
type anthropicMessage struct {
	Role    string           `json:"role"`
	Content []anthropicBlock `json:"content"`
}

type anthropicBlock struct {
	Type string `json:"type"`
	// text
	Text string `json:"text,omitempty"`
	// image：Anthropic 只接受 base64，不接受 URL。
	Source *anthropicImageSource `json:"source,omitempty"`
	// tool_use
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
	// tool_result
	ToolUseID string `json:"tool_use_id,omitempty"`
	Content   string `json:"content,omitempty"`
}

// anthropicImageSource 是 image block 的来源描述。
type anthropicImageSource struct {
	Type      string `json:"type"`       // 固定 "base64"
	MediaType string `json:"media_type"` // 例如 image/png
	Data      string `json:"data"`       // base64，不带 data: 前缀
}

// toAnthropicMessages 把内部的扁平消息转成内容块结构。
//
// 两个协议差异必须处理掉：
//  1. assistant 的工具调用是 tool_use block，参数要还原成 JSON 对象（不是字符串）
//  2. 工具回执必须包成 user 消息里的 tool_result block；
//     连续多个结果要合并进同一条 user 消息，否则角色不交替会被拒
func toAnthropicMessages(in []Message) []anthropicMessage {
	out := make([]anthropicMessage, 0, len(in))
	for _, m := range in {
		if m.Role == "tool" {
			block := anthropicBlock{
				Type:      "tool_result",
				ToolUseID: m.ToolCallID,
				Content:   m.Content,
			}
			// 合并到上一条 user 消息（如果有且含 tool_result）
			if n := len(out); n > 0 && out[n-1].Role == "user" &&
				len(out[n-1].Content) > 0 && out[n-1].Content[0].Type == "tool_result" {
				out[n-1].Content = append(out[n-1].Content, block)
				continue
			}
			out = append(out, anthropicMessage{Role: "user", Content: []anthropicBlock{block}})
			continue
		}

		role := m.Role
		if role != "assistant" {
			role = "user"
		}
		blocks := make([]anthropicBlock, 0, 1+len(m.ToolCalls)+len(m.Images))
		// 图片 block 放在文本之前：Anthropic 文档的建议顺序是先图后文，
		// 并且 user 消息里图片要在文字前面，模型对「看着图读要求」理解更准。
		for _, img := range m.Images {
			if img.Data == "" {
				// Anthropic 不接受 URL 图片来源。
				// 调用方应该已经把本地文件读成 base64；
				// 只剩 URL 的图片直接跳过——发一个空 source 会被整请求拒掉。
				continue
			}
			blocks = append(blocks, anthropicBlock{
				Type: "image",
				Source: &anthropicImageSource{
					Type:      "base64",
					MediaType: img.MIME,
					Data:      img.Data,
				},
			})
		}
		if strings.TrimSpace(m.Content) != "" {
			blocks = append(blocks, anthropicBlock{Type: "text", Text: m.Content})
		}
		for _, call := range m.ToolCalls {
			input := json.RawMessage(call.Arguments)
			if len(input) == 0 || !json.Valid(input) {
				input = json.RawMessage(`{}`)
			}
			blocks = append(blocks, anthropicBlock{
				Type: "tool_use", ID: call.ID, Name: call.Name, Input: input,
			})
		}
		if len(blocks) == 0 {
			blocks = append(blocks, anthropicBlock{Type: "text", Text: m.Content})
		}
		out = append(out, anthropicMessage{Role: role, Content: blocks})
	}
	return out
}

func (p *AnthropicProvider) newRequest(ctx context.Context, cfg ProviderConfig, req *ChatRequest, stream bool) (*http.Request, error) {
	maxTokens := cfg.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	body := anthropicRequest{
		Model:       cfg.ModelCode,
		System:      req.SystemPrompt,
		Messages:    toAnthropicMessages(req.Messages),
		MaxTokens:   maxTokens,
		Temperature: cfg.Temperature,
		Stream:      stream,
	}
	if len(req.Tools) > 0 {
		body.Tools = make([]anthropicTool, 0, len(req.Tools))
		for _, tool := range req.Tools {
			body.Tools = append(body.Tools, anthropicTool{
				Name: tool.Name, Description: tool.Description, InputSchema: tool.Parameters,
			})
		}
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
		// Anthropic 把工具调用拆成 content_block_start(type=tool_use) +
		// 多个 input_json_delta(partial_json) + content_block_stop。
		// 只有拼完整才能执行，因此按 block index 累积。
		type toolAcc struct {
			id   string
			name string
			args strings.Builder
			open bool
		}
		accs := map[int]*toolAcc{}
		order := make([]int, 0, 2)
		var blockIndex int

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
			case "content_block_start":
				var ev struct {
					Index        int `json:"index"`
					ContentBlock struct {
						Type  string `json:"type"`
						ID    string `json:"id"`
						Name  string `json:"name"`
						Input struct {
							Partial string `json:"partial_json"`
						} `json:"input"`
					} `json:"content_block"`
				}
				if json.Unmarshal([]byte(data), &ev) == nil {
					blockIndex = ev.Index
					if ev.ContentBlock.Type == "tool_use" {
						accs[ev.Index] = &toolAcc{id: ev.ContentBlock.ID, name: ev.ContentBlock.Name, open: true}
						order = append(order, ev.Index)
					}
				}
			case "content_block_stop":
				var ev struct {
					Index int `json:"index"`
				}
				if json.Unmarshal([]byte(data), &ev) == nil {
					if acc, ok := accs[ev.Index]; ok && acc.open {
						acc.open = false
					}
				}
			case "content_block_delta":
				var ev struct {
					Index int `json:"index"`
					Delta struct {
						Type        string `json:"type"`
						Text        string `json:"text"`
						Thinking    string `json:"thinking"`
						PartialJSON string `json:"partial_json"`
					} `json:"delta"`
				}
				if json.Unmarshal([]byte(data), &ev) == nil {
					if ev.Delta.Type == "input_json_delta" {
						idx := ev.Index
						if _, ok := accs[idx]; !ok && blockIndex >= 0 {
							idx = blockIndex
						}
						if acc, ok := accs[idx]; ok && ev.Delta.PartialJSON != "" {
							acc.args.WriteString(ev.Delta.PartialJSON)
						}
						continue
					}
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
		if len(order) > 0 {
			calls := make([]ToolCall, 0, len(order))
			for _, idx := range order {
				acc := accs[idx]
				if acc.name == "" {
					continue
				}
				args := acc.args.String()
				if strings.TrimSpace(args) == "" {
					args = "{}"
				}
				calls = append(calls, ToolCall{ID: acc.id, Name: acc.name, Arguments: args})
			}
			if len(calls) > 0 {
				if !emit(ctx, out, StreamEvent{Type: EventToolCalls, ToolCalls: calls}) {
					return
				}
			}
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
