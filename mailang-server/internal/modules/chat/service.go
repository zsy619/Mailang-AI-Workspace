// Package chat orchestrates one AI run: load Bot + model config, persist the
// user message, stream provider events to SSE, and finalize the assistant
// message. It sits above gateway (transport) and conversation (storage).
package chat

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/mailang/mailang-server/internal/modules/bot"
	"github.com/mailang/mailang-server/internal/modules/conversation"
	"github.com/mailang/mailang-server/internal/modules/gateway"
	"github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/modules/skill"
	"github.com/mailang/mailang-server/internal/modules/tools"
	"github.com/mailang/mailang-server/internal/modules/workspace"
	"github.com/mailang/mailang-server/pkg/apperr"
)

// maxToolIterations 是单次生成内允许的工具调用轮数上限。
// 超过就停下并交给人——这比无限自动继续更可预期。
const maxToolIterations = 4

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
	store  RunStore
	tools  *tools.Registry
	skills *skill.Service
	// attachments 读取附件内容用于多模态请求；为 nil 时不支持图片。
	attachments AttachmentReader
}

// AttachmentReader 是 chat 模块需要的附件能力。
//
// 用接口而不是直接依赖 attachment 包：chat 只需要「按 id 取字节 + MIME」，
// 不需要知道附件存哪、怎么存。
//
// 返回 (内容, MIME, error) 而不是一个结构体：
// 这样 attachment 包不需要为了实现这个接口而引入 chat 的类型。
type AttachmentReader interface {
	ReadAttachment(ctx context.Context, workspaceID, id string) ([]byte, string, error)
}

// SetAttachments 注入附件读取器；为 nil 时不支持图片消息。
func (s *Service) SetAttachments(r AttachmentReader) { s.attachments = r }

// SetRunStore 注入持久化 run 存储。构造函数保持不变，避免触碰所有调用方。
func (s *Service) SetRunStore(store RunStore) { s.store = store }

// SetTools 注入工具注册表；为 nil 时完全不启用工具调用。
func (s *Service) SetTools(registry *tools.Registry) { s.tools = registry }

// SetSkills 注入 Skill 服务；为 nil 时不启用 Skill。
func (s *Service) SetSkills(svc *skill.Service) { s.skills = svc }

// RunStore 暴露当前 store，供只读接口使用；未启用时返回 false。
func (s *Service) RunStore() (RunStore, bool) { return s.store, s.store != nil }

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
	// AttachmentIDs 是本次随消息一起发出的图片附件。
	//
	// 上限 4 张：再多会明显拉高请求体与模型侧开销，
	// 而且一次发很多图通常说明用户该分批问。
	AttachmentIDs []string `json:"attachment_ids,omitempty"`
}

// maxAttachments 是单条消息的图片数量上限。
const maxAttachments = 4

// maxContentRunes 是单条用户消息的硬上限，避免超大请求拖死内存与数据库。
const maxContentRunes = 32000

// containsString 判断字符串切片是否包含某值。
func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

// validateContent 校验消息文本。
//
// allowEmpty 用于「只发图片、不带文字」的场景：
// 那种消息的内容是空的，但它不是非法消息。
func validateContent(content string, allowEmpty bool) error {
	if allowEmpty {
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
	if err := validateAttachments(in.AttachmentIDs); err != nil {
		return err
	}
	// 重新生成没有新内容；只发图片时文本也是空的——两种情况都允许。
	allowEmpty := in.RegenerateMessageID != "" || len(in.AttachmentIDs) > 0
	if err := validateContent(in.Content, allowEmpty); err != nil {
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
	// 与 Check 同一道校验：Stream 也会被 NonStream 之外的路径调用，
	// 不能只靠上层拦。
	if err := requireVision(resolved, in.AttachmentIDs); err != nil {
		return err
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
	//
	// 只有图片没有文字也是合法的一条消息：用户可能就想让模型看图。
	hasContent := strings.TrimSpace(in.Content) != "" || len(in.AttachmentIDs) > 0
	var userMsgDTO *conversation.MessageDTO
	if hasContent && in.RegenerateMessageID == "" {
		userMsg, userPart, err := s.convs.CreateMessage(parent, convID, parentMessageID, "user", "completed", "")
		if err != nil {
			return err
		}
		if err := s.convs.UpdatePart(parent, userPart.ID, in.Content); err != nil {
			return apperr.Wrap(err, "save user message")
		}
		parentMessageID = userMsg.ID

		parts := []conversation.PartDTO{{
			ID: userPart.ID, MessageID: userMsg.ID, PartType: "text", Content: in.Content,
		}}
		// 每条图片写一个 image part，content 就是附件 id。
		for i, attID := range in.AttachmentIDs {
			attID = strings.TrimSpace(attID)
			if attID == "" {
				continue
			}
			part, perr := s.convs.CreatePart(parent, userMsg.ID, "image", attID, i+1)
			if perr != nil {
				// 图片关系写失败不该丢掉整条消息：
				// 文字已经存了，用户在历史里看得到自己问过什么。
				// 但要留下日志，不能静默吞掉。
				log.Printf("[mailang] 保存图片附件关联失败（%s）: %v", attID, perr)
				continue
			}
			parts = append(parts, conversation.PartDTO{
				ID: part.ID, MessageID: userMsg.ID, PartType: "image", Content: attID,
			})
		}

		dto := conversation.MessageDTO{
			ID:             userMsg.ID,
			ConversationID: convID,
			Role:           "user",
			Status:         "completed",
			CreatedAt:      userMsg.CreatedAt.UTC().Format(time.RFC3339),
			Parts:          parts,
		}
		userMsgDTO = &dto
		preview := in.Content
		if strings.TrimSpace(preview) == "" {
			preview = "[图片]"
		}
		_ = s.convs.TouchConversation(parent, convID, preview)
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
		msg := gateway.Message{Role: h.Role, Content: h.Content}
		// 组装多模态图片：只在这一步读文件，
		// 被 TrimHistory 砍掉的历史不会产生任何 IO。
		if len(h.AttachmentIDs) > 0 {
			imgs := s.loadImages(parent, conv.WorkspaceID, h.AttachmentIDs)
			if len(imgs) > 0 {
				msg.Images = imgs
			}
		}
		msgs = append(msgs, msg)
	}

	// 3. create the assistant message in streaming state
	assistantMsg, assistantPart, err := s.convs.CreateMessage(parent, convID, parentMessageID, "assistant", "streaming", resolved.DisplayName)
	if err != nil {
		return err
	}
	if botCfg.RequireReview {
		// 只是记录「待人验收」，不阻断生成：麦浪没有外部副作用，
		// 假装能拦住什么是过度承诺。
		if err := s.convs.MarkPendingReview(parent, assistantMsg.ID); err != nil {
			return apperr.Wrap(err, "mark pending review")
		}
		assistantMsg.ReviewStatus = conversation.ReviewPending
	}

	assistantDTO := &conversation.MessageDTO{
		ID:             assistantMsg.ID,
		ConversationID: convID,
		Role:           "assistant",
		Status:         "streaming",
		ModelName:      resolved.DisplayName,
		ReviewStatus:   assistantMsg.ReviewStatus,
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
		_ = s.convs.FinalizeMessage(context.WithoutCancel(parent), assistantMsg.ID, assistantPart.ID, "cancelled", "", "", conversation.Usage{}, 0)
		return nil
	}
	if err := emit("message_start", map[string]any{"message_id": assistantMsg.ID, "run_id": runID}); err != nil {
		_ = s.convs.FinalizeMessage(context.WithoutCancel(parent), assistantMsg.ID, assistantPart.ID, "cancelled", "", "", conversation.Usage{}, 0)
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
	// Skill：kind=prompt 的指令拼进系统提示词；kind=tool 的用来收窄工具集。
	var boundSkills []skill.Skill
	if s.skills != nil {
		if loaded, err := s.skills.BoundToBot(parent, conv.BotID); err == nil {
			boundSkills = loaded
		}
	}
	if extra := skill.PromptInstructions(boundSkills); extra != "" {
		req.SystemPrompt = strings.TrimSpace(req.SystemPrompt + "\n\n【已启用 Skill】\n" + extra)
	}

	// Bot 的「允许工具调用」开关：关着就不声明任何工具，行为与升级前完全一致。
	if botCfg.AllowTools && s.tools != nil {
		allowed := skill.ToolNames(boundSkills)
		infos := s.tools.List()
		req.Tools = make([]gateway.ToolSpec, 0, len(infos))
		for _, info := range infos {
			// 绑定了 tool 型 Skill 时，只暴露这些工具（更可控）；
			// 没绑定时提供全部只读工具（保持原有行为）。
			if len(allowed) > 0 && !containsString(allowed, info.Name) {
				continue
			}
			req.Tools = append(req.Tools, gateway.ToolSpec{
				Name: info.Name, Description: info.Description, Parameters: info.Parameters,
			})
		}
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
		costMicros      int64
		runErr          string
		status          = "completed"
		lastFlush       = time.Now()
	)

	if s.store != nil && stopWatch != nil {
		defer func() {
			// 用闭包读取最终值：status/usage/costMicros 在下方才确定。
			_ = s.store.Finish(context.WithoutCancel(parent), runID, runStatusFor(status), RunSummary{
				ModelName:        resolved.DisplayName,
				PromptTokens:     usage.PromptTokens,
				CompletionTokens: usage.CompletionTokens,
				TotalTokens:      usage.TotalTokens,
				CostMicros:       costMicros,
				Error:            runErr,
			})
		}()
	}

	// 工具调用是「多轮」的：模型请求工具 → 我们执行 → 结果回灌 → 再请求。
	// 设上限避免模型陷入无限调用；用尽后停下并交给人（LoopForge 的 onExhausted=human）。
	var pendingCalls []gateway.ToolCall
	maxIterations := 1
	if len(req.Tools) > 0 {
		maxIterations = maxToolIterations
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
			case gateway.EventToolCalls:
				pendingCalls = ev.ToolCalls
			case gateway.EventDone:
				break loop
			}
		}
		if runCtx.Err() == context.Canceled && status == "completed" {
			status = "cancelled"
		}

		// 模型请求了工具：执行并回灌，然后重新请求下一轮。
		iteration := 1
		for len(pendingCalls) > 0 && status == "completed" {
			if iteration >= maxIterations {
				// 用尽迭代：不再自动继续，明确写进正文与 run 错误，交给人决定。
				note := "\n\n_（已达到工具调用上限，暂停自动执行。如仍需继续，请再发一条指令。）_"
				builder = append(builder, []rune(note)...)
				_ = emit("content_delta", map[string]any{"message_id": assistantMsg.ID, "text": note})
				runErr = "达到工具调用上限"
				break
			}
			iteration++

			// 先记录模型这一步的文本与工具调用，便于事后追溯
			calls := pendingCalls
			pendingCalls = nil

			msgs = append(msgs, gateway.Message{
				Role:      "assistant",
				Content:   string(builder),
				ToolCalls: calls,
			})

			for _, call := range calls {
				result := s.tools.Execute(runCtx, conv.WorkspaceID, tools.Call{
					ID: call.ID, Name: call.Name, Arguments: call.Arguments,
				})

				// 落库：调用与结果各一个 part，UI 与审计都能看到
				_, _ = s.convs.CreatePart(context.WithoutCancel(parent), assistantMsg.ID, "tool_call", call.Name+": "+call.Arguments, 0)
				payload := result.Content
				if !result.OK {
					payload = "错误：" + result.Err
				}
				_, _ = s.convs.CreatePart(context.WithoutCancel(parent), assistantMsg.ID, "tool_result", payload, 0)
				_ = emit("tool_result", map[string]any{
					"message_id": assistantMsg.ID,
					"tool":       call.Name,
					"ok":         result.OK,
					"content":    payload,
				})

				// 回传给模型：role=tool 必须带 tool_call_id
				msgs = append(msgs, gateway.Message{
					Role:       "tool",
					Content:    payload,
					ToolCallID: call.ID,
				})
			}

			// 下一轮请求：继承工具声明，继续生成
			req.Messages = msgs
			nextEvents, chatErr := provider.ChatStream(runCtx, cfg, req)
			if chatErr != nil {
				status = "failed"
				runErr = chatErr.Error()
				_ = emit("error", map[string]any{"code": "provider_error", "message": runErr})
				break
			}
			for ev := range nextEvents {
				switch ev.Type {
				case gateway.EventContentDelta:
					builder = append(builder, []rune(ev.Text)...)
					if err := emit("content_delta", map[string]any{"message_id": assistantMsg.ID, "text": ev.Text}); err != nil {
						cancel()
						status = "cancelled"
						break
					}
				case gateway.EventThinkingDelta:
					thinkingBuilder.WriteString(ev.Text)
					_ = emit("thinking_delta", map[string]any{"message_id": assistantMsg.ID, "text": ev.Text})
				case gateway.EventUsage:
					if ev.Usage != nil {
						usage.PromptTokens += ev.Usage.PromptTokens
						usage.CompletionTokens += ev.Usage.CompletionTokens
						usage.TotalTokens += ev.Usage.TotalTokens
					}
				case gateway.EventToolCalls:
					pendingCalls = ev.ToolCalls
				case gateway.EventError:
					if errors.Is(runCtx.Err(), context.Canceled) {
						status = "cancelled"
					} else {
						status = "failed"
						runErr = ev.Err
						_ = emit("error", map[string]any{"code": "provider_error", "message": ev.Err})
					}
				}
				if status != "completed" {
					break
				}
			}
			if runCtx.Err() == context.Canceled && status == "completed" {
				status = "cancelled"
			}
		}
	}

	finalText := string(builder)
	bg := context.WithoutCancel(parent)
	if thinkingPartID != "" {
		_ = s.convs.UpdatePart(bg, thinkingPartID, thinkingBuilder.String())
	}
	costMicros = resolved.CostMicros(usage.PromptTokens, usage.CompletionTokens)
	if err := s.convs.FinalizeMessage(bg, assistantMsg.ID, assistantPart.ID, status, finalText, runErr, usage, costMicros); err != nil {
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
		"cost_micros":       costMicros,
	})
	_ = emit("message_complete", map[string]any{
		"message_id":  assistantMsg.ID,
		"status":      status,
		"token_usage": usage,
		"cost_micros": costMicros,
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
