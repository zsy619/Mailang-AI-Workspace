package conversation

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/mailang/mailang-server/pkg/apperr"
)

// 审核状态。刻意与 message.status 分开：
//   - status 记录「这次生成技术上是成功还是失败」
//   - review_status 记录「人是否采纳了这份内容」
//
// 两者混用会让报表失真（例如把「已采纳」当成「生成成功」）。
const (
	ReviewNone     = "none"
	ReviewPending  = "pending"
	ReviewAccepted = "accepted"
	ReviewRejected = "rejected"
)

func normalizeReview(status string) (string, error) {
	switch status {
	case ReviewAccepted, ReviewRejected:
		return status, nil
	default:
		// 只允许两种终态；不能被改成 pending 或任意值。
		return "", apperr.BadRequest("review status 只能是 accepted 或 rejected")
	}
}

// maxReviewNoteRunes 限制驳回原因长度，避免把整篇文章塞进一个备注字段。
const maxReviewNoteRunes = 500

// SetReview 记录人工验收结果。note 只在驳回时有意义，采纳时会被忽略。
func (s *Service) SetReview(ctx context.Context, messageID, status, reviewerID, note string) (MessageDTO, error) {
	normalized, err := normalizeReview(status)
	if err != nil {
		return MessageDTO{}, err
	}

	note = strings.TrimSpace(note)
	if len([]rune(note)) > maxReviewNoteRunes {
		return MessageDTO{}, apperr.BadRequest("驳回原因过长（最多 500 字）")
	}
	// 采纳不需要理由；把残留的 note 清掉，避免语义含混。
	if normalized == ReviewAccepted {
		note = ""
	}

	var msg Message
	if err := s.db.WithContext(ctx).First(&msg, "id = ?", messageID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return MessageDTO{}, apperr.NotFound("message not found")
		}
		return MessageDTO{}, apperr.Wrap(err, "load message")
	}
	if msg.Role != "assistant" {
		return MessageDTO{}, apperr.BadRequest("只有助手回答可以审核")
	}
	// 生成中/失败的记录不该被验收：还没产出的东西谈不上采纳。
	if msg.Status != "completed" && msg.Status != "cancelled" {
		return MessageDTO{}, apperr.Conflict("该回答尚未结束，无法审核")
	}

	now := time.Now().UTC()
	updates := map[string]any{
		"review_status": normalized,
		"reviewed_at":   now,
		"reviewed_by":   reviewerID,
		"review_note":   note,
	}
	if err := s.db.WithContext(ctx).Model(&Message{}).Where("id = ?", messageID).Updates(updates).Error; err != nil {
		return MessageDTO{}, apperr.Wrap(err, "update review")
	}

	parts, err := s.partsOf(ctx, []string{messageID})
	if err != nil {
		return MessageDTO{}, err
	}
	if err := s.db.WithContext(ctx).First(&msg, "id = ?", messageID).Error; err != nil {
		return MessageDTO{}, apperr.Wrap(err, "reload message")
	}
	return toMessageDTO(&msg, parts[messageID]), nil
}

// ReviewItem 是待审核收件箱的一条记录。
type ReviewItem struct {
	MessageID         string `json:"message_id"`
	ConversationID    string `json:"conversation_id"`
	ConversationTitle string `json:"conversation_title"`
	BotID             string `json:"bot_id"`
	BotName           string `json:"bot_name"`
	BotAvatar         string `json:"bot_avatar"`
	ModelName         string `json:"model_name"`
	Excerpt           string `json:"excerpt"`
	TotalTokens       int    `json:"total_tokens"`
	CreatedAt         string `json:"created_at"`
}

// ListPendingReviews 返回待审核回答，最新在前。
func (s *Service) ListPendingReviews(ctx context.Context, workspaceID string, limit int) ([]ReviewItem, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}

	type row struct {
		ID             string
		ConversationID string
		Title          string
		BotID          string
		BotName        string
		BotAvatar      string
		ModelName      string
		TotalTokens    int
		CreatedAt      time.Time
	}
	var rows []row
	err := s.db.WithContext(ctx).Table("ai_message AS m").
		Select(`m.id, m.conversation_id, c.title, c.bot_id, c.bot_name, c.bot_avatar,
		        m.model_name, m.total_tokens, m.created_at`).
		Joins("JOIN ai_conversation AS c ON c.id = m.conversation_id").
		Where("c.workspace_id = ? AND c.deleted_at IS NULL", workspaceID).
		Where("m.review_status = ? AND m.role = ?", ReviewPending, "assistant").
		Order("m.created_at desc").Limit(limit).Scan(&rows).Error
	if err != nil {
		return nil, apperr.Wrap(err, "list pending reviews")
	}

	out := make([]ReviewItem, 0, len(rows))
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	parts, err := s.partsOf(ctx, ids)
	if err != nil {
		return nil, err
	}

	for _, r := range rows {
		excerpt := ""
		for _, p := range parts[r.ID] {
			if p.PartType == "text" {
				excerpt = PlainPreview(p.Content, 90)
				break
			}
		}
		out = append(out, ReviewItem{
			MessageID:         r.ID,
			ConversationID:    r.ConversationID,
			ConversationTitle: r.Title,
			BotID:             r.BotID,
			BotName:           r.BotName,
			BotAvatar:         r.BotAvatar,
			ModelName:         r.ModelName,
			Excerpt:           excerpt,
			TotalTokens:       r.TotalTokens,
			CreatedAt:         r.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	return out, nil
}

// CountPendingReviews 只返回数量，用于侧栏/页头角标。
func (s *Service) CountPendingReviews(ctx context.Context, workspaceID string) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Table("ai_message AS m").
		Joins("JOIN ai_conversation AS c ON c.id = m.conversation_id").
		Where("c.workspace_id = ? AND c.deleted_at IS NULL", workspaceID).
		Where("m.review_status = ? AND m.role = ?", ReviewPending, "assistant").
		Count(&n).Error
	if err != nil {
		return 0, apperr.Wrap(err, "count pending reviews")
	}
	return n, nil
}
