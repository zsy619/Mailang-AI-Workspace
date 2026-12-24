// Package tools 提供模型可调用的工具。
//
// 范围刻意限制在**只读查询**：
//   - 查本工作空间的 Bot、会话、消息、时间
//   - 不写文件、不执行命令、不访问网络
//
// 为什么：写操作需要沙箱与白名单，那是独立的安全工程。在没有沙箱的情况下
// 给模型「执行命令」的能力，等于把宿主机交给它。宁可先只做只读，
// 也不做一个看起来很强、实则危险的假能力。
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/mailang/mailang-server/internal/modules/bot"
	"github.com/mailang/mailang-server/internal/modules/conversation"
)

// Call 是一次工具调用的入参（来自模型）。
type Call struct {
	ID        string
	Name      string
	Arguments string
}

// Result 是执行结果，会作为 role=tool 的消息回传给模型。
type Result struct {
	OK      bool   `json:"ok"`
	Content string `json:"content"`
	// Err 只在失败时填充，也回传给模型，让它自己纠正参数。
	Err string `json:"error,omitempty"`
}

type Registry struct {
	bots  *bot.Service
	convs *conversation.Service
	clock func() time.Time
	// maxResultRunes 限制单个结果长度：工具输出直接进 prompt，无节制会撑爆上下文。
	maxResultRunes int
}

func NewRegistry(bots *bot.Service, convs *conversation.Service) *Registry {
	return &Registry{bots: bots, convs: convs, clock: time.Now, maxResultRunes: 4000}
}

// ToolInfo 是给 UI 与模型看的工具描述。
type ToolInfo struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

func schema(props map[string]any, required ...string) json.RawMessage {
	obj := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		obj["required"] = required
	} else {
		obj["properties"] = props
	}
	raw, _ := json.Marshal(obj)
	return raw
}

// List 返回全部可用工具（顺序稳定，便于测试与提示词缓存）。
func (r *Registry) List() []ToolInfo {
	items := []ToolInfo{
		{
			Name:        "list_bots",
			Description: "列出当前工作空间的 Bot：名称、简介、绑定的模型。当用户问“有哪些 Bot”“谁能做什么”时使用。",
			Parameters:  schema(map[string]any{}),
		},
		{
			Name:        "search_conversations",
			Description: "按关键词搜索当前工作空间的历史会话标题与摘要。用于回答“之前聊过什么”“哪个会话提到过 X”。",
			Parameters: schema(map[string]any{
				"query": map[string]any{"type": "string", "description": "搜索关键词"},
				"limit": map[string]any{"type": "integer", "description": "返回条数，默认 5，最多 20"},
			}, "query"),
		},
		{
			Name:        "get_conversation_messages",
			Description: "读取指定会话最近的若干条消息正文。需要先通过 search_conversations 取得 session id。",
			Parameters: schema(map[string]any{
				"conversation_id": map[string]any{"type": "string", "description": "会话 id"},
				"limit":           map[string]any{"type": "integer", "description": "条数，默认 6，最多 20"},
			}, "conversation_id"),
		},
		{
			Name:        "current_time",
			Description: "获取服务器当前时间（含时区）。涉及“今天”“本周”等相对时间时使用。",
			Parameters:  schema(map[string]any{}),
		},
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items
}

// Execute 执行一次调用。所有工具都在 workspace 范围内，越界一律返回错误。
func (r *Registry) Execute(ctx context.Context, workspaceID string, call Call) Result {
	switch call.Name {
	case "list_bots":
		return r.listBots(ctx, workspaceID)
	case "search_conversations":
		return r.searchConversations(ctx, workspaceID, call.Arguments)
	case "get_conversation_messages":
		return r.getMessages(ctx, workspaceID, call.Arguments)
	case "current_time":
		now := r.clock()
		return Result{OK: true, Content: now.Format("2006-01-02 15:04:05 Mon MST")}
	default:
		return Result{OK: false, Err: fmt.Sprintf("未知工具 %q；可用工具：list_bots, search_conversations, get_conversation_messages, current_time", call.Name)}
	}
}

func (r *Registry) listBots(ctx context.Context, workspaceID string) Result {
	items, err := r.bots.List(ctx, workspaceID, "", 30)
	if err != nil {
		return Result{OK: false, Err: "读取 Bot 列表失败"}
	}
	if len(items) == 0 {
		return Result{OK: true, Content: "当前工作空间还没有 Bot。"}
	}
	var b strings.Builder
	for _, item := range items {
		fmt.Fprintf(&b, "- %s（%s）", item.Name, firstNonEmpty(item.ModelDisplayName, "未绑定模型"))
		if item.Description != "" {
			fmt.Fprintf(&b, "：%s", item.Description)
		}
		b.WriteString("\n")
	}
	return Result{OK: true, Content: r.clip(b.String())}
}

type searchArgs struct {
	Query string `json:"query"`
	Limit int    `json:"limit"`
}

func (r *Registry) searchConversations(ctx context.Context, workspaceID, rawArgs string) Result {
	var args searchArgs
	if err := json.Unmarshal([]byte(firstNonEmpty(rawArgs, "{}")), &args); err != nil {
		return Result{OK: false, Err: "参数不是合法 JSON"}
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return Result{OK: false, Err: "query 不能为空"}
	}
	limit := args.Limit
	if limit <= 0 || limit > 20 {
		limit = 5
	}

	items, err := r.convs.List(ctx, workspaceID, "", query, limit)
	if err != nil {
		return Result{OK: false, Err: "搜索会话失败"}
	}
	if len(items) == 0 {
		return Result{OK: true, Content: fmt.Sprintf("没有标题或摘要匹配「%s」的会话。", query)}
	}
	var b strings.Builder
	for _, item := range items {
		fmt.Fprintf(&b, "- id=%s 标题=%s", item.ID, item.Title)
		if item.LastMessagePreview != "" {
			fmt.Fprintf(&b, " 摘要=%s", item.LastMessagePreview)
		}
		b.WriteString("\n")
	}
	return Result{OK: true, Content: r.clip(b.String())}
}

type messagesArgs struct {
	ConversationID string `json:"conversation_id"`
	Limit          int    `json:"limit"`
}

func (r *Registry) getMessages(ctx context.Context, workspaceID, rawArgs string) Result {
	var args messagesArgs
	if err := json.Unmarshal([]byte(firstNonEmpty(rawArgs, "{}")), &args); err != nil {
		return Result{OK: false, Err: "参数不是合法 JSON"}
	}
	id := strings.TrimSpace(args.ConversationID)
	if id == "" {
		return Result{OK: false, Err: "conversation_id 不能为空"}
	}

	// 必须先校验归属：工具是最容易被诱导去读别人数据的入口。
	conv, err := r.convs.Get(ctx, id)
	if err != nil {
		return Result{OK: false, Err: "找不到该会话"}
	}
	if conv.WorkspaceID != workspaceID {
		return Result{OK: false, Err: "该会话不属于当前工作空间"}
	}

	limit := args.Limit
	if limit <= 0 || limit > 20 {
		limit = 6
	}
	msgs, _, err := r.convs.Messages(ctx, id, "", limit)
	if err != nil {
		return Result{OK: false, Err: "读取消息失败"}
	}
	if len(msgs) == 0 {
		return Result{OK: true, Content: "该会话还没有消息。"}
	}
	var b strings.Builder
	for _, msg := range msgs {
		var text strings.Builder
		for _, part := range msg.Parts {
			if part.PartType == "text" {
				text.WriteString(part.Content)
			}
		}
		content := strings.TrimSpace(text.String())
		if content == "" {
			continue
		}
		fmt.Fprintf(&b, "[%s] %s\n", msg.Role, content)
	}
	return Result{OK: true, Content: r.clip(b.String())}
}

func (r *Registry) clip(s string) string {
	runes := []rune(s)
	if len(runes) <= r.maxResultRunes {
		return s
	}
	return string(runes[:r.maxResultRunes]) + "\n…（已截断）"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
