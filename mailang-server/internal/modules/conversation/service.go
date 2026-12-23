package conversation

import (
	"context"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/google/uuid"

	"github.com/mailang/mailang-server/internal/modules/bot"
	"github.com/mailang/mailang-server/pkg/apperr"
)

type DTO struct {
	ID                 string `json:"id"`
	WorkspaceID        string `json:"workspace_id"`
	BotID              string `json:"bot_id"`
	BotName            string `json:"bot_name"`
	BotAvatar          string `json:"bot_avatar"`
	UserID             string `json:"user_id"`
	Title              string `json:"title"`
	ModelConfigID      string `json:"model_config_id"`
	ImageModelConfigID string `json:"image_model_config_id"`
	VideoModelConfigID string `json:"video_model_config_id"`
	Pinned             bool   `json:"pinned"`
	MessageCount       int64  `json:"message_count"`
	LastMessagePreview string `json:"last_message_preview"`
	LastMessageAt      string `json:"last_message_at"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
}

type PartDTO struct {
	ID        string `json:"id"`
	MessageID string `json:"message_id"`
	PartType  string `json:"part_type"`
	Content   string `json:"content"`
	Metadata  any    `json:"metadata"`
	SortOrder int    `json:"sort_order"`
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type MessageDTO struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversation_id"`
	ParentID       *string   `json:"parent_id"`
	Role           string    `json:"role"`
	Status         string    `json:"status"`
	ModelName      string    `json:"model_name"`
	TokenUsage     *Usage    `json:"token_usage"`
	Error          *string   `json:"error"`
	Parts          []PartDTO `json:"parts"`
	CreatedAt      string    `json:"created_at"`
}

const defaultTitle = "新对话"

type Service struct {
	db   *gorm.DB
	bots *bot.Service
}

func NewService(db *gorm.DB, bots *bot.Service) *Service {
	return &Service{db: db, bots: bots}
}

// ---------- reading ----------

func (s *Service) toDTO(ctx context.Context, c *Conversation) DTO {
	dto := baseConvDTO(c)
	if c.BotID != "" && s.bots != nil {
		if b, err := s.bots.Get(ctx, c.BotID); err == nil {
			dto.BotName = b.Name
			dto.BotAvatar = b.Avatar
		} else if c.BotName != "" {
			// Bot 已被软删除或改名：用会话创建时的快照保住历史可读性。
			dto.BotName = c.BotName
			dto.BotAvatar = c.BotAvatar
		} else {
			dto.BotName = deletedBotName
			dto.BotAvatar = deletedBotAvatar
		}
	}
	s.db.WithContext(ctx).Model(&Message{}).Where("conversation_id = ?", c.ID).Count(&dto.MessageCount)
	return dto
}

const (
	deletedBotName   = "已删除的 Bot"
	deletedBotAvatar = "🗑"
)

// baseConvDTO 不触发任何查询，供批量路径复用。
func baseConvDTO(c *Conversation) DTO {
	dto := DTO{
		ID:                 c.ID,
		WorkspaceID:        c.WorkspaceID,
		BotID:              c.BotID,
		BotName:            c.BotName,
		BotAvatar:          c.BotAvatar,
		UserID:             c.UserID,
		Title:              c.Title,
		ModelConfigID:      c.ModelConfigID,
		ImageModelConfigID: c.ImageModelConfigID,
		VideoModelConfigID: c.VideoModelConfigID,
		Pinned:             c.Pinned,
		LastMessagePreview: c.LastMessagePreview,
		CreatedAt:          c.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:          c.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if !c.LastMessageAt.IsZero() {
		dto.LastMessageAt = c.LastMessageAt.UTC().Format(time.RFC3339)
	}
	return dto
}

func (s *Service) List(ctx context.Context, workspaceID, botID, q string, limit int) ([]DTO, error) {
	query := s.db.WithContext(ctx).Where("workspace_id = ?", workspaceID).
		Order("pinned desc, COALESCE(last_message_at, created_at) desc")
	if botID != "" {
		query = query.Where("bot_id = ?", botID)
	}
	if strings.TrimSpace(q) != "" {
		query = query.Where("title LIKE ?", "%"+strings.TrimSpace(q)+"%")
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var items []Conversation
	if err := query.Limit(limit).Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "list conversations")
	}

	// 批量补齐：Bot 信息 1 次、消息数 1 次 GROUP BY。
	// 之前每行各查 2 次，30 条会话就是 61 次（N+1）。
	convIDs := make([]string, 0, len(items))
	botIDs := make([]string, 0, len(items))
	seenBot := make(map[string]struct{}, len(items))
	for i := range items {
		convIDs = append(convIDs, items[i].ID)
		if items[i].BotID != "" {
			if _, ok := seenBot[items[i].BotID]; !ok {
				seenBot[items[i].BotID] = struct{}{}
				botIDs = append(botIDs, items[i].BotID)
			}
		}
	}

	bots := map[string]*bot.Bot{}
	if s.bots != nil {
		if m, err := s.bots.GetMany(ctx, botIDs); err == nil {
			bots = m
		}
	}
	counts := s.messageCounts(ctx, convIDs)

	out := make([]DTO, 0, len(items))
	for i := range items {
		dto := baseConvDTO(&items[i])
		if b, ok := bots[items[i].BotID]; ok {
			dto.BotName = b.Name
			dto.BotAvatar = b.Avatar
		} else if dto.BotName == "" && items[i].BotID != "" {
			// 无快照的旧数据才需要占位；有快照时一律用快照。
			dto.BotName = deletedBotName
			dto.BotAvatar = deletedBotAvatar
		}
		dto.MessageCount = counts[items[i].ID]
		out = append(out, dto)
	}
	return out, nil
}

// messageCounts 用一条 GROUP BY 代替逐会话 COUNT。
func (s *Service) messageCounts(ctx context.Context, convIDs []string) map[string]int64 {
	out := make(map[string]int64, len(convIDs))
	if len(convIDs) == 0 {
		return out
	}
	var rows []struct {
		ConversationID string
		Total          int64
	}
	if err := s.db.WithContext(ctx).Model(&Message{}).
		Select("conversation_id, COUNT(*) AS total").
		Where("conversation_id IN ?", convIDs).
		Group("conversation_id").
		Scan(&rows).Error; err != nil {
		return out
	}
	for _, r := range rows {
		out[r.ConversationID] = r.Total
	}
	return out
}

// CountsByBot 实现 bot.CountBatch：Bot 列表一次查询拿到所有会话数。
func (s *Service) CountsByBot(ctx context.Context, botIDs []string) (map[string]int64, error) {
	out := make(map[string]int64, len(botIDs))
	if len(botIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		BotID string
		Total int64
	}
	if err := s.db.WithContext(ctx).Model(&Conversation{}).
		Select("bot_id, COUNT(*) AS total").
		Where("bot_id IN ?", botIDs).
		Group("bot_id").
		Scan(&rows).Error; err != nil {
		return nil, apperr.Wrap(err, "count conversations by bot")
	}
	for _, r := range rows {
		out[r.BotID] = r.Total
	}
	return out, nil
}

func (s *Service) Get(ctx context.Context, id string) (*Conversation, error) {
	var c Conversation
	if err := s.db.WithContext(ctx).First(&c, "id = ?", id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, apperr.NotFound("conversation not found")
		}
		return nil, apperr.Wrap(err, "load conversation")
	}
	return &c, nil
}

func (s *Service) GetDTO(ctx context.Context, id string) (DTO, error) {
	c, err := s.Get(ctx, id)
	if err != nil {
		return DTO{}, err
	}
	return s.toDTO(ctx, c), nil
}

// ---------- writing ----------

type CreateInput struct {
	BotID string `json:"bot_id"`
	Title string `json:"title"`
}

func (s *Service) Create(ctx context.Context, workspaceID, userID string, in CreateInput) (DTO, error) {
	if in.BotID == "" {
		return DTO{}, apperr.BadRequest("bot_id 必填")
	}
	botCfg, err := s.bots.Get(ctx, in.BotID)
	if err != nil {
		return DTO{}, err
	}
	if botCfg.WorkspaceID != workspaceID {
		return DTO{}, apperr.NotFound("bot not found")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = defaultTitle
	}
	c := &Conversation{
		ID:                 uuid.NewString(),
		WorkspaceID:        workspaceID,
		BotID:              in.BotID,
		BotName:            botCfg.Name,
		BotAvatar:          botCfg.Avatar,
		UserID:             userID,
		Title:              title,
		ModelConfigID:      botCfg.ModelConfigID,
		ImageModelConfigID: botCfg.ImageModelConfigID,
		VideoModelConfigID: botCfg.VideoModelConfigID,
		LastMessagePreview: "",
	}
	if err := s.db.WithContext(ctx).Create(c).Error; err != nil {
		return DTO{}, apperr.Wrap(err, "create conversation")
	}
	return s.toDTO(ctx, c), nil
}

type UpdateInput struct {
	Title              *string `json:"title"`
	Pinned             *bool   `json:"pinned"`
	ModelConfigID      *string `json:"model_config_id"`
	ImageModelConfigID *string `json:"image_model_config_id"`
	VideoModelConfigID *string `json:"video_model_config_id"`
}

func (s *Service) Update(ctx context.Context, id string, in UpdateInput) (DTO, error) {
	c, err := s.Get(ctx, id)
	if err != nil {
		return DTO{}, err
	}
	if in.Title != nil && strings.TrimSpace(*in.Title) != "" {
		c.Title = strings.TrimSpace(*in.Title)
	}
	if in.Pinned != nil {
		c.Pinned = *in.Pinned
	}
	if in.ModelConfigID != nil {
		c.ModelConfigID = strings.TrimSpace(*in.ModelConfigID)
	}
	if in.ImageModelConfigID != nil {
		c.ImageModelConfigID = strings.TrimSpace(*in.ImageModelConfigID)
	}
	if in.VideoModelConfigID != nil {
		c.VideoModelConfigID = strings.TrimSpace(*in.VideoModelConfigID)
	}
	if err := s.db.WithContext(ctx).Save(c).Error; err != nil {
		return DTO{}, apperr.Wrap(err, "update conversation")
	}
	return s.toDTO(ctx, c), nil
}

func (s *Service) Delete(ctx context.Context, id string) error {
	if _, err := s.Get(ctx, id); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("message_id IN (?)", tx.Model(&Message{}).Select("id").Where("conversation_id = ?", id)).Delete(&MessagePart{}).Error; err != nil {
			return err
		}
		if err := tx.Where("conversation_id = ?", id).Delete(&Message{}).Error; err != nil {
			return err
		}
		return tx.Delete(&Conversation{}, "id = ?", id).Error
	})
}

// ---------- messages ----------

func (s *Service) partsOf(ctx context.Context, messageIDs []string) (map[string][]PartDTO, error) {
	out := make(map[string][]PartDTO, len(messageIDs))
	if len(messageIDs) == 0 {
		return out, nil
	}
	var parts []MessagePart
	if err := s.db.WithContext(ctx).Where("message_id IN ?", messageIDs).Order("sort_order asc").Find(&parts).Error; err != nil {
		return nil, apperr.Wrap(err, "load message parts")
	}
	for _, p := range parts {
		out[p.MessageID] = append(out[p.MessageID], PartDTO{
			ID:        p.ID,
			MessageID: p.MessageID,
			PartType:  p.PartType,
			Content:   p.Content,
			Metadata:  nil,
			SortOrder: p.SortOrder,
		})
	}
	return out, nil
}

func toMessageDTO(m *Message, parts []PartDTO) MessageDTO {
	dto := MessageDTO{
		ID:             m.ID,
		ConversationID: m.ConversationID,
		Role:           m.Role,
		Status:         m.Status,
		ModelName:      m.ModelName,
		Parts:          parts,
		CreatedAt:      m.CreatedAt.UTC().Format(time.RFC3339),
	}
	if m.ParentID != "" {
		parent := m.ParentID
		dto.ParentID = &parent
	}
	if m.TotalTokens > 0 {
		dto.TokenUsage = &Usage{PromptTokens: m.PromptTokens, CompletionTokens: m.CompletionTokens, TotalTokens: m.TotalTokens}
	}
	if m.Error != "" {
		e := m.Error
		dto.Error = &e
	}
	if dto.Parts == nil {
		dto.Parts = []PartDTO{}
	}
	return dto
}

// Messages returns the conversation history in ascending order. `before` pages
// upwards through long conversations (cursor = message id).
func (s *Service) Messages(ctx context.Context, convID, before string, limit int) ([]MessageDTO, bool, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	query := s.db.WithContext(ctx).Where("conversation_id = ?", convID)
	if before != "" {
		var anchor Message
		if err := s.db.WithContext(ctx).First(&anchor, "id = ?", before).Error; err == nil {
			query = query.Where("created_at < ?", anchor.CreatedAt)
		}
	}
	var msgs []Message
	if err := query.Order("created_at asc").Limit(limit + 1).Find(&msgs).Error; err != nil {
		return nil, false, apperr.Wrap(err, "load messages")
	}
	hasMore := len(msgs) > limit
	if hasMore {
		msgs = msgs[len(msgs)-limit:]
	}
	ids := make([]string, 0, len(msgs))
	for _, m := range msgs {
		ids = append(ids, m.ID)
	}
	parts, err := s.partsOf(ctx, ids)
	if err != nil {
		return nil, false, err
	}
	out := make([]MessageDTO, 0, len(msgs))
	for i := range msgs {
		out = append(out, toMessageDTO(&msgs[i], parts[msgs[i].ID]))
	}
	return out, hasMore, nil
}

// PromptMessage is the minimal shape a provider needs.
type PromptMessage struct {
	Role    string
	Content string
}

// History returns the usable tail of the conversation. Only `completed`
// messages are included: a `streaming` row is either in-flight or leftover from
// a crash, and feeding a half answer back to the model corrupts the context.
func (s *Service) History(ctx context.Context, convID string, limit int) ([]PromptMessage, error) {
	if limit <= 0 {
		limit = 40
	}
	var msgs []Message
	if err := s.db.WithContext(ctx).
		Where("conversation_id = ? AND status = ?", convID, "completed").
		Order("created_at desc").Limit(limit).Find(&msgs).Error; err != nil {
		return nil, apperr.Wrap(err, "load history")
	}
	// reverse to ascending
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	ids := make([]string, 0, len(msgs))
	for _, m := range msgs {
		ids = append(ids, m.ID)
	}
	parts, err := s.partsOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]PromptMessage, 0, len(msgs))
	for _, m := range msgs {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		var b strings.Builder
		for _, p := range parts[m.ID] {
			if p.PartType == "text" {
				b.WriteString(p.Content)
			}
		}
		if b.Len() == 0 {
			continue
		}
		out = append(out, PromptMessage{Role: m.Role, Content: b.String()})
	}
	return out, nil
}

func (s *Service) CreateMessage(ctx context.Context, convID, parentID, role, status, modelName string) (*Message, *MessagePart, error) {
	msg := &Message{
		ID:             uuid.NewString(),
		ConversationID: convID,
		ParentID:       parentID,
		Role:           role,
		Status:         status,
		ModelName:      modelName,
	}
	part := &MessagePart{
		ID:        uuid.NewString(),
		MessageID: msg.ID,
		PartType:  "text",
		Content:   "",
		SortOrder: 0,
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(msg).Error; err != nil {
			return err
		}
		return tx.Create(part).Error
	})
	if err != nil {
		return nil, nil, apperr.Wrap(err, "create message")
	}
	return msg, part, nil
}

func (s *Service) UpdatePart(ctx context.Context, partID, content string) error {
	return s.db.WithContext(ctx).Model(&MessagePart{}).Where("id = ?", partID).Update("content", content).Error
}

// CreatePart attaches an extra part (thinking, tool_call, …) to an existing
// message. The text part is created together with the message itself.
func (s *Service) CreatePart(ctx context.Context, messageID, partType, content string, sortOrder int) (*MessagePart, error) {
	part := &MessagePart{
		ID:        uuid.NewString(),
		MessageID: messageID,
		PartType:  partType,
		Content:   content,
		SortOrder: sortOrder,
	}
	if err := s.db.WithContext(ctx).Create(part).Error; err != nil {
		return nil, apperr.Wrap(err, "create message part")
	}
	return part, nil
}

func (s *Service) FinalizeMessage(ctx context.Context, messageID, partID, status, content, errMsg string, usage Usage) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&MessagePart{}).Where("id = ?", partID).Update("content", content).Error; err != nil {
			return err
		}
		updates := map[string]any{
			"status":            status,
			"prompt_tokens":     usage.PromptTokens,
			"completion_tokens": usage.CompletionTokens,
			"total_tokens":      usage.TotalTokens,
			"error":             errMsg,
		}
		return tx.Model(&Message{}).Where("id = ?", messageID).Updates(updates).Error
	})
}

// TouchConversation updates the sidebar preview, ordering timestamp, and
// auto-titles the conversation from its first user message.
func (s *Service) TouchConversation(ctx context.Context, convID, preview string) error {
	c, err := s.Get(ctx, convID)
	if err != nil {
		return err
	}
	plain := PlainPreview(preview, 80)
	updates := map[string]any{
		"last_message_preview": plain,
		"last_message_at":      time.Now().UTC(),
	}
	if c.Title == defaultTitle && preview != "" {
		updates["title"] = truncate(strings.TrimSpace(strings.SplitN(preview, "\n", 2)[0]), 24)
	}
	return s.db.WithContext(ctx).Model(&Conversation{}).Where("id = ?", convID).Updates(updates).Error
}

// GetMessage 按 (id, conversationID) 取单条消息，跨会话查不到。
func (s *Service) GetMessage(ctx context.Context, convID, messageID string) (*Message, error) {
	var m Message
	if err := s.db.WithContext(ctx).
		Where("id = ? AND conversation_id = ?", messageID, convID).
		First(&m).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, apperr.NotFound("message not found")
		}
		return nil, apperr.Wrap(err, "load message")
	}
	return &m, nil
}

// DeleteMessage removes an assistant message (used by regenerate so history
// stays linear instead of branching). 会话范围写在 WHERE 里：即使调用方传入
// 合法 id，也不可能删掉别的会话的消息。
func (s *Service) DeleteMessage(ctx context.Context, convID, messageID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("message_id = ?", messageID).Delete(&MessagePart{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ? AND conversation_id = ?", messageID, convID).Delete(&Message{}).Error
	})
}

// CountsByWorkspace 实现 workspace.BatchCounter。
func (s *Service) CountsByWorkspace(ctx context.Context, workspaceIDs []string) (map[string]int64, error) {
	out := make(map[string]int64, len(workspaceIDs))
	if len(workspaceIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		WorkspaceID string
		Total       int64
	}
	if err := s.db.WithContext(ctx).Model(&Conversation{}).
		Select("workspace_id, COUNT(*) AS total").
		Where("workspace_id IN ?", workspaceIDs).
		Group("workspace_id").
		Scan(&rows).Error; err != nil {
		return nil, apperr.Wrap(err, "count conversations by workspace")
	}
	for _, r := range rows {
		out[r.WorkspaceID] = r.Total
	}
	return out, nil
}

func (s *Service) CountByWorkspace(ctx context.Context, workspaceID string) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&Conversation{}).Where("workspace_id = ?", workspaceID).Count(&n).Error
	return n, err
}

func (s *Service) CountByBot(ctx context.Context, botID string) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&Conversation{}).Where("bot_id = ?", botID).Count(&n).Error
	return n, err
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}

var mdLinkRe = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)

// PlainPreview flattens markdown into a single readable line. Raw "**bold**"
// and code fences look broken in the one-line sidebar preview.
func PlainPreview(source string, limit int) string {
	var b strings.Builder
	for _, line := range strings.Split(source, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "```") {
			continue
		}
		line = strings.TrimLeft(line, "#> ")
		line = strings.TrimPrefix(line, "- ")
		line = strings.TrimPrefix(line, "* ")
		line = strings.TrimLeft(line, "0123456789.) ")
		if line == "" {
			continue
		}
		b.WriteString(line)
		b.WriteString(" ")
	}
	out := mdLinkRe.ReplaceAllString(b.String(), "$1")
	out = strings.NewReplacer("**", "", "__", "", "`", "", "~~", "").Replace(out)
	out = strings.Join(strings.Fields(out), " ")
	return truncate(out, limit)
}
