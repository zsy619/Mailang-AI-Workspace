// Package chat orchestrates one AI run: load Bot + model config, persist the
// user message, stream provider events to SSE, and finalize the assistant
// message. It sits above gateway (transport) and conversation (storage).
package chat

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/mailang/mailang-server/internal/modules/bot"
	"github.com/mailang/mailang-server/internal/modules/conversation"
	"github.com/mailang/mailang-server/internal/modules/gateway"
	"github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/modules/workspace"
	"github.com/mailang/mailang-server/pkg/apperr"
)

// Emitter publishes one SSE event. Returning an error aborts the run (e.g. the
// client went away).
type Emitter func(event string, payload any) error

type Service struct {
	convs   *conversation.Service
	bots    *bot.Service
	configs *models.Service
	ws      *workspace.Service
	reg     *gateway.Registry

	mu   sync.Mutex
	runs map[string]context.CancelFunc

	// store 是跨实例取消通道；为 nil 时退化为单机内存取消（仅测试/兼容）。
	store RunStore
}

// SetRunStore 注入持久化 run 存储。构造函数保持不变，避免触碰所有调用方。
func (s *Service) SetRunStore(store RunStore) { s.store = store }

func NewService(convs *conversation.Service, bots *bot.Service, configs *models.Service, ws *workspace.Service, reg *gateway.Registry) *Service {
	return &Service{convs: convs, bots: bots, configs: configs, ws: ws, reg: reg, runs: map[string]context.CancelFunc{}}
}

func (s *Service) register(runID string) context.CancelFunc {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runs[runID]
}

func (s *Service) track(runID string, cancel context.CancelFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs[runID] = cancel
}

func (s *Service) untrack(runID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.runs, runID)
}

// Cancel 停止一次生成。
//
// 先走本机 map（同一实例发起的 run 立即生效），再写数据库标记，让持有该 run 的
// 其他实例通过轮询发现。任何一个环节命中都算取消成功。
func (s *Service) Cancel(ctx context.Context, runID string) bool {
	s.mu.Lock()
	cancel, local := s.runs[runID]
	s.mu.Unlock()
	if local {
		cancel()
	}

	flagged := false
	if s.store != nil {
		if found, err := s.store.RequestCancel(ctx, runID); err == nil && found {
			flagged = true
		}
	}
	return local || flagged
}

type StreamInput struct {
	Content             string `json:"content"`
	ModelConfigID       string `json:"model_config_id"`
	RegenerateMessageID string `json:"regenerate_message_id"`
}

// maxContentRunes 是单条用户消息的硬上限，避免超大请求拖死内存与数据库。
const maxContentRunes = 32000

func validateContent(content string, regenerating bool) error {
	if regenerating {
		return nil
	}
	if strings.TrimSpace(content) == "" {
		return apperr.BadRequest("消息内容不能为空")
	}
	if len([]rune(content)) > maxContentRunes {
		return apperr.BadRequest("消息过长，请拆分后再发送")
	}
	return nil
}

type runStartedPayload struct {
	RunID            string                   `json:"run_id"`
	ConversationID   string                   `json:"conversation_id"`
	UserMessage      *conversation.MessageDTO `json:"user_message"`
	AssistantMessage *conversation.MessageDTO `json:"assistant_message"`
}

// Stream executes a run. Events are pushed in the documented order:
// run_started → message_start → content/thinking deltas → usage →
// message_complete → done.
func (s *Service) Stream(parent context.Context, convID string, in StreamInput, emit Emitter) error {
	conv, err := s.convs.Get(parent, convID)
	if err != nil {
		return err
	}
	if err := s.ensureConversationWorkspace(parent, conv.WorkspaceID); err != nil {
		return err
	}
	if err := validateContent(in.Content, in.RegenerateMessageID != ""); err != nil {
		return err
	}

	botCfg, err := s.bots.Get(parent, conv.BotID)
	if err != nil {
		return err
	}

	configID := pickChatConfigID(in.ModelConfigID, conv.ModelConfigID, botCfg.ModelConfigID)
	resolved, err := s.configs.Resolve(parent, conv.WorkspaceID, configID)
	if err != nil {
		return err
	}
	if models.NormalizeCategory(resolved.Category) != models.CategoryChat {
		return apperr.BadRequest("对话只能使用「模型」分类的配置")
	}
	if resolved.ConfigID != "" && conv.ModelConfigID != resolved.ConfigID {
		id := resolved.ConfigID
		_, _ = s.convs.Update(parent, conv.ID, conversation.UpdateInput{ModelConfigID: &id})
	}
	provider, err := s.reg.Get(resolved.Protocol)
	if err != nil {
		return apperr.BadRequest(err.Error())
	}

	// Regenerate: drop the previous assistant answer so history stays linear.
	//
	// 必须同时校验三件事，否则会静默破坏数据：
	//   1. 消息属于当前会话（GetMessage 的 WHERE 带 conversation_id）
	//   2. 角色必须是 assistant —— 传 user 消息 ID 会把用户的提问删掉
	//   3. 必须在本次会话的末尾，否则后续回答会失去上下文
	var parentMessageID string
	if in.RegenerateMessageID != "" {
		target, err := s.convs.GetMessage(parent, convID, in.RegenerateMessageID)
		if err != nil {
			return err
		}
		if target.Role != "assistant" {
			return apperr.BadRequest("只能重新生成 AI 的回答，不能重新生成自己的提问")
		}

		items, _, err := s.convs.Messages(parent, convID, "", 1)
		if err != nil {
			return err
		}
		if len(items) == 0 || items[len(items)-1].ID != target.ID {
			return apperr.BadRequest("只能重新生成最后一条回答")
		}

		parentMessageID = target.ParentID
		if err := s.convs.DeleteMessage(parent, convID, target.ID); err != nil {
			return apperr.Wrap(err, "delete regenerated message")
		}
	}

	// 1. persist the user message (unless regenerating)
	var userMsgDTO *conversation.MessageDTO
	if in.Content != "" {
		userMsg, userPart, err := s.convs.CreateMessage(parent, convID, parentMessageID, "user", "completed", "")
		if err != nil {
			return err
		}
		if err := s.convs.UpdatePart(parent, userPart.ID, in.Content); err != nil {
			return apperr.Wrap(err, "save user message")
		}
		parentMessageID = userMsg.ID
		dto := conversation.MessageDTO{
			ID:             userMsg.ID,
			ConversationID: convID,
			Role:           "user",
			Status:         "completed",
			CreatedAt:      userMsg.CreatedAt.UTC().Format(time.RFC3339),
			Parts: []conversation.PartDTO{{
				ID: userPart.ID, MessageID: userMsg.ID, PartType: "text", Content: in.Content,
			}},
		}
		userMsgDTO = &dto
		_ = s.convs.TouchConversation(parent, convID, in.Content)
	}

	// 2. history for the prompt (already includes the new user message), trimmed
	// to the model's context window instead of a fixed message count.
	history, err := s.convs.History(parent, convID, 60)
	if err != nil {
		return err
	}
	reserve := resolved.MaxTokens
	if botCfg.MaxTokens > 0 {
		reserve = botCfg.MaxTokens
	}
	history = TrimHistory(history, TokenBudget(resolved.ContextWindow, reserve))
	msgs := make([]gateway.Message, 0, len(history))
	for _, h := range history {
		msgs = append(msgs, gateway.Message{Role: h.Role, Content: h.Content})
	}

	// 3. create the assistant message in streaming state
	assistantMsg, assistantPart, err := s.convs.CreateMessage(parent, convID, parentMessageID, "assistant", "streaming", resolved.DisplayName)
	if err != nil {
		return err
	}
	assistantDTO := &conversation.MessageDTO{
		ID:             assistantMsg.ID,
		ConversationID: convID,
		Role:           "assistant",
		Status:         "streaming",
		ModelName:      resolved.DisplayName,
		CreatedAt:      assistantMsg.CreatedAt.UTC().Format(time.RFC3339),
		Parts:          []conversation.PartDTO{},
	}
	if parentMessageID != "" {
		pid := parentMessageID
		assistantDTO.ParentID = &pid
	}

	runID := uuid.NewString()
	runCtx, cancel := context.WithCancel(parent)
	defer cancel()
	s.track(runID, cancel)
	defer s.untrack(runID)

	// 落库并开始监听跨实例取消信号；终态在下方 status 确定后回写。
	var stopWatch func()
	if s.store != nil {
		if err := s.store.Start(context.WithoutCancel(parent), &Run{
			ID:             runID,
			ConversationID: convID,
			MessageID:      assistantMsg.ID,
			Status:         RunRunning,
		}); err == nil {
			stopWatch = s.watchCancel(runCtx, runID, cancel)
			defer stopWatch()
		}
	}

	if err := emit("run_started", runStartedPayload{
		RunID:            runID,
		ConversationID:   convID,
		UserMessage:      userMsgDTO,
		AssistantMessage: assistantDTO,
	}); err != nil {
		_ = s.convs.FinalizeMessage(context.WithoutCancel(parent), assistantMsg.ID, assistantPart.ID, "cancelled", "", "", conversation.Usage{})
		return nil
	}
	if err := emit("message_start", map[string]any{"message_id": assistantMsg.ID, "run_id": runID}); err != nil {
		_ = s.convs.FinalizeMessage(context.WithoutCancel(parent), assistantMsg.ID, assistantPart.ID, "cancelled", "", "", conversation.Usage{})
		return nil
	}

	// Bot 级参数仅保留「人格」相关的 temperature；max_tokens 属于模型预算，
	// 必须来自模型配置，否则设置页里改的值永远不生效。
	temp := resolved.Temperature
	if botCfg.Temperature > 0 {
		temp = botCfg.Temperature
	}
	maxTokens := resolved.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	req := &gateway.ChatRequest{
		ConversationID: convID,
		BotID:          conv.BotID,
		Model:          resolved.ModelCode,
		SystemPrompt:   botCfg.SystemPrompt,
		Messages:       msgs,
		Temperature:    &temp,
		MaxTokens:      &maxTokens,
	}
	cfg := gateway.ProviderConfig{
		BaseURL:     resolved.BaseURL,
		APIKey:      resolved.APIKey,
		ModelCode:   resolved.ModelCode,
		Temperature: temp,
		MaxTokens:   maxTokens,
	}

	var (
		builder         []rune
		thinkingBuilder strings.Builder
		thinkingPartID  string
		usage           conversation.Usage
		runErr          string
		status          = "completed"
		lastFlush       = time.Now()
	)

	if s.store != nil && stopWatch != nil {
		defer func() {
			_ = s.store.Finish(context.WithoutCancel(parent), runID, runStatusFor(status))
		}()
	}

	events, err := provider.ChatStream(runCtx, cfg, req)
	if err != nil {
		status = "failed"
		runErr = err.Error()
		_ = emit("error", map[string]any{"code": "provider_error", "message": runErr})
	} else {
	loop:
		for ev := range events {
			switch ev.Type {
			case gateway.EventContentDelta:
				builder = append(builder, []rune(ev.Text)...)
				if err := emit("content_delta", map[string]any{"message_id": assistantMsg.ID, "text": ev.Text}); err != nil {
					cancel()
					status = "cancelled"
					break loop
				}
				// Periodic flush keeps partial text safe if the process dies.
				if time.Since(lastFlush) > 400*time.Millisecond {
					_ = s.convs.UpdatePart(context.WithoutCancel(parent), assistantPart.ID, string(builder))
					lastFlush = time.Now()
				}
			case gateway.EventThinkingDelta:
				thinkingBuilder.WriteString(ev.Text)
				if thinkingPartID == "" {
					if part, perr := s.convs.CreatePart(context.WithoutCancel(parent), assistantMsg.ID, "thinking", ev.Text, -1); perr == nil {
						thinkingPartID = part.ID
					}
				}
				_ = emit("thinking_delta", map[string]any{"message_id": assistantMsg.ID, "text": ev.Text})
			case gateway.EventUsage:
				if ev.Usage != nil {
					usage = conversation.Usage{
						PromptTokens:     ev.Usage.PromptTokens,
						CompletionTokens: ev.Usage.CompletionTokens,
						TotalTokens:      ev.Usage.TotalTokens,
					}
				}
			case gateway.EventError:
				if errors.Is(runCtx.Err(), context.Canceled) {
					status = "cancelled"
				} else {
					status = "failed"
					runErr = ev.Err
					_ = emit("error", map[string]any{"code": "provider_error", "message": ev.Err})
				}
				break loop
			case gateway.EventDone:
				break loop
			}
		}
		if runCtx.Err() == context.Canceled && status == "completed" {
			status = "cancelled"
		}
	}

	finalText := string(builder)
	bg := context.WithoutCancel(parent)
	if thinkingPartID != "" {
		_ = s.convs.UpdatePart(bg, thinkingPartID, thinkingBuilder.String())
	}
	if err := s.convs.FinalizeMessage(bg, assistantMsg.ID, assistantPart.ID, status, finalText, runErr, usage); err != nil {
		return err
	}
	if finalText != "" {
		_ = s.convs.TouchConversation(bg, convID, finalText)
	}

	_ = emit("usage", map[string]any{
		"message_id":        assistantMsg.ID,
		"prompt_tokens":     usage.PromptTokens,
		"completion_tokens": usage.CompletionTokens,
		"total_tokens":      usage.TotalTokens,
	})
	_ = emit("message_complete", map[string]any{
		"message_id":  assistantMsg.ID,
		"status":      status,
		"token_usage": usage,
	})
	_ = emit("done", map[string]any{})
	return nil
}

// NonStream runs the same pipeline synchronously (debug / tests).
func (s *Service) NonStream(ctx context.Context, convID string, in StreamInput) (*conversation.MessageDTO, *conversation.MessageDTO, error) {
	var userMsgDTO, assistantDTO *conversation.MessageDTO
	err := s.Stream(ctx, convID, in, func(event string, payload any) error {
		switch event {
		case "run_started":
			if p, ok := payload.(runStartedPayload); ok {
				userMsgDTO = p.UserMessage
				assistantDTO = p.AssistantMessage
			}
		case "message_complete":
			if m, ok := payload.(map[string]any); ok {
				if assistantDTO != nil {
					if st, ok := m["status"].(string); ok {
						assistantDTO.Status = st
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	// Re-read the finalized assistant message for the full payload.
	if assistantDTO != nil {
		items, _, err := s.convs.Messages(ctx, convID, "", 5)
		if err == nil {
			for i := range items {
				if items[i].ID == assistantDTO.ID {
					assistantDTO = &items[i]
				}
			}
		}
	}
	return userMsgDTO, assistantDTO, nil
}
