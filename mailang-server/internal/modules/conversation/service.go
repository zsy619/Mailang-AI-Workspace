package conversation

import (
	"context"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/google/uuid"

	"github.com/mailang/mailang-server/internal/modules/bot"
	"github.com/mailang/mailang-server/internal/platform/cursor"
	"github.com/mailang/mailang-server/pkg/apperr"
)

type DTO struct {
	ID                 string  `json:"id"`
	WorkspaceID        string  `json:"workspace_id"`
	BotID              string  `json:"bot_id"`
	BotName            string  `json:"bot_name"`
	BotAvatar          string  `json:"bot_avatar"`
	UserID             string  `json:"user_id"`
	Title              string  `json:"title"`
	ModelConfigID      string  `json:"model_config_id"`
	ImageModelConfigID string  `json:"image_model_config_id"`
	VideoModelConfigID string  `json:"video_model_config_id"`
	Pinned             bool    `json:"pinned"`
	MessageCount       int64   `json:"message_count"`
	TotalCostMicros    int64   `json:"total_cost_micros"`
	DeletedAt          *string `json:"deleted_at"`
	LastMessagePreview string  `json:"last_message_preview"`
	LastMessageAt      string  `json:"last_message_at"`
	CreatedAt          string  `json:"created_at"`
	UpdatedAt          string  `json:"updated_at"`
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
	ID             string  `json:"id"`
	ConversationID string  `json:"conversation_id"`
	ParentID       *string `json:"parent_id"`
	Role           string  `json:"role"`
	Status         string  `json:"status"`
	ModelName      string  `json:"model_name"`
	TokenUsage     *Usage  `json:"token_usage"`
	// CostMicros 为本次生成成本（1e-6 元），写入时为快照。
	CostMicros int64 `json:"cost_micros"`
	// 审核维度：none / pending / accepted / rejected，与 status 语义分离
	ReviewStatus string    `json:"review_status"`
	ReviewedAt   *string   `json:"reviewed_at"`
	ReviewNote   string    `json:"review_note"`
	Error        *string   `json:"error"`
	Parts        []PartDTO `json:"parts"`
	CreatedAt    string    `json:"created_at"`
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
	page, err := s.ListPage(ctx, workspaceID, botID, q, limit, "")
	if err != nil {
		return nil, err
	}
	return page.Items, nil
}

// ListPage 分页列出会话，并返回下一页的游标。
//
// 排序键是 (pinned DESC, COALESCE(last_message_at, created_at) DESC, id DESC)。
//
// 加 `id` 这个 tiebreaker 的原因与 Bot 列表一样：排序键不唯一时，
// 游标边界是模糊的（同键的两行可能被分到两页或都漏掉）。
//
// 游标要编码**三段**：置顶标志、排序时间、id。
// 置顶排在最前，所以「下一页」的定义也必须带着它：
// 置顶会话先出，出完了才轮到未置顶的。
func (s *Service) ListPage(ctx context.Context, workspaceID, botID, q string, limit int, cur string) (ListPage, error) {
	limit = ClampLimit(limit)
	query := s.db.WithContext(ctx).Where("workspace_id = ?", workspaceID).
		Order("pinned desc, COALESCE(last_message_at, created_at) desc, id desc")
	if botID != "" {
		query = query.Where("bot_id = ?", botID)
	}
	if strings.TrimSpace(q) != "" {
		query = query.Where("title LIKE ?", "%"+strings.TrimSpace(q)+"%")
	}
	// 游标：行值比较 (pinned, 排序时间, id) < (?, ?, ?)。
	//
	// pinned 是布尔（SQLite 存 0/1，PG 存 true/false），
	// 直接参与行值比较两边都成立。
	//
	// **时间戳必须原样绑定文本**（不是 time.Time）—— 见 cursor.SortKeyOf
	// 的注释：SQLite 比的是字符串，两种格式不等价。
	//
	// 非法游标 → 当作没有游标（从头开始）。
	if fields, err := cursor.Decode(cur); err == nil && len(fields) == 3 {
		if ts, terr := cursor.DecodeTime(fields[1]); terr == nil {
			query = query.Where(
				"(pinned, COALESCE(last_message_at, created_at), id) < (?, ?, ?)",
				fields[0] == "1", cursor.SortKeyOf(ts), fields[2],
			)
		}
	}
	// 多取一条用于判断「还有下一页」。
	var items []Conversation
	if err := query.Limit(limit + 1).Find(&items).Error; err != nil {
		return ListPage{}, apperr.Wrap(err, "list conversations")
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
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

	// 成本同样一次聚合，避免逐行求和。
	if costs, cerr := conversationCosts(s.db.WithContext(ctx), convIDs); cerr == nil {
		for i := range out {
			out[i].TotalCostMicros = costs[out[i].ID]
		}
	}

	// 下一页游标：取**最后一条**的排序键。
	//
	// 只有真的还有下一页时才给游标 —— 否则前端会一直显示「加载更多」
	// 却永远加载不出东西。
	next := ""
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		sortTime := last.LastMessageAt
		if sortTime.IsZero() {
			sortTime = last.CreatedAt
		}
		pinned := "0"
		if last.Pinned {
			pinned = "1"
		}
		next = cursor.Encode(pinned, cursor.EncodeTime(sortTime), last.ID)
	}
	return ListPage{Items: out, NextCursor: next}, nil
}

// ListPage 是一页会话列表结果。
type ListPage struct {
	Items      []DTO  `json:"items"`
	NextCursor string `json:"next_cursor"`
}

// 分页参数的上限与默认值。
//
// 会话列表的默认页大小比 Bot 小：侧栏与列表页看的是「最近的会话」，
// 而 Bot 列表是「全部资产」。两者不能用同一个默认值。
const (
	// DefaultPageSize 是不传 limit 时的页大小。
	DefaultPageSize = 30
	// MaxPageSize 是 limit 的硬上限。
	MaxPageSize = 100
)

// ClampLimit 把客户端传来的 limit 夹到合法区间。
//
// limit <= 0 → 默认页大小（**不是**「全部」）。
func ClampLimit(limit int) int {
	if limit <= 0 {
		return DefaultPageSize
	}
	if limit > MaxPageSize {
		return MaxPageSize
	}
	return limit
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
//
// 契约（bot.CountBatch）：**每个传入的 id 都要有条目**，零会话的给 0。
//
// 原来的实现只返回 `GROUP BY bot_id` 的结果——也就是**只有有会话的 Bot**。
// 调用方（bot.Service.List）把「查不到」理解成「需要单独查」，
// 于是零会话的 Bot 全部触发了一次逐行 COUNT。
// 实测：1703 个 Bot → 1500 次逐行查询；51703 个 Bot → 51500 次。
//
// 现在改成先给每个 id 填 0，再用 GROUP BY 覆盖有会话的那些：
// 结果正确（零会话 = 0），且**不产生任何回退查询**。
func (s *Service) CountsByBot(ctx context.Context, botIDs []string) (map[string]int64, error) {
	out := make(map[string]int64, len(botIDs))
	if len(botIDs) == 0 {
		return out, nil
	}
	// 先全部填 0：没有会话的 Bot 计数就是 0，不需要额外查询。
	for _, id := range botIDs {
		out[id] = 0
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
	dto := s.toDTO(ctx, c)
	if costs, cerr := conversationCosts(s.db.WithContext(ctx), []string{id}); cerr == nil {
		dto.TotalCostMicros = costs[id]
	}
	return dto, nil
}

// MarkPendingReview 把一条刚生成的回答标记为待审核。
// 由 Bot 的 RequireReview 开关决定是否调用。
func (s *Service) MarkPendingReview(ctx context.Context, messageID string) error {
	return s.db.WithContext(ctx).Model(&Message{}).
		Where("id = ?", messageID).
		Update("review_status", ReviewPending).Error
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

// Update 局部更新会话配置。
//
// 只写传入的字段（未传 = 不动，显式传空串 = 清空）。
//
// 为什么不用 Save(c)：Save 会把整行写回去。
// TouchConversation（发消息时更新侧栏预览与自动标题）也在改这张表，
// 两边如果交错，后写的那一方会把对方刚写的值覆盖回去——
// 典型表现是「发完消息侧栏摘要又变回旧内容」。
//
// 用 map + Updates 只写真正要改的列，天然避免这类丢失更新。
func (s *Service) Update(ctx context.Context, id string, in UpdateInput) (DTO, error) {
	c, err := s.Get(ctx, id)
	if err != nil {
		return DTO{}, err
	}
	updates := map[string]any{}
	if in.Title != nil {
		title := strings.TrimSpace(*in.Title)
		if title == "" {
			// 标题不能是空串：会话列表靠标题区分，
			// 空标题会让侧栏出现一排无名项。
			return DTO{}, apperr.BadRequest("会话标题不能为空")
		}
		if len([]rune(title)) > 255 {
			return DTO{}, apperr.BadRequest("会话标题不能超过 255 个字")
		}
		updates["title"] = title
	}
	if in.Pinned != nil {
		updates["pinned"] = *in.Pinned
	}
	if in.ModelConfigID != nil {
		updates["model_config_id"] = strings.TrimSpace(*in.ModelConfigID)
	}
	if in.ImageModelConfigID != nil {
		updates["image_model_config_id"] = strings.TrimSpace(*in.ImageModelConfigID)
	}
	if in.VideoModelConfigID != nil {
		updates["video_model_config_id"] = strings.TrimSpace(*in.VideoModelConfigID)
	}
	if len(updates) == 0 {
		// 什么都没传：不写库，直接返回当前值。
		return s.toDTO(ctx, c), nil
	}
	if err := s.db.WithContext(ctx).Model(&Conversation{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		return DTO{}, apperr.Wrap(err, "update conversation")
	}
	// 重新读一次，让返回的 DTO 带上服务端计算过的字段。
	c, err = s.Get(ctx, id)
	if err != nil {
		return DTO{}, err
	}
	return s.toDTO(ctx, c), nil
}

// Delete 是软删除：只把会话标记为已删除，消息与 part 原样保留。
//
// 这样「删错了」可以恢复（Restore），历史也不会因为一次误操作永久消失。
// 真正的清理应由后续的保留期任务负责，而不是删除请求本身。
func (s *Service) Delete(ctx context.Context, id string) error {
	if _, err := s.Get(ctx, id); err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Delete(&Conversation{}, "id = ?", id).Error; err != nil {
		return apperr.Wrap(err, "delete conversation")
	}
	return nil
}

// Restore 取消软删除，并返回恢复后的会话。
func (s *Service) Restore(ctx context.Context, id string) (DTO, error) {
	res := s.db.WithContext(ctx).Unscoped().Model(&Conversation{}).
		Where("id = ? AND deleted_at IS NOT NULL", id).
		Update("deleted_at", nil)
	if res.Error != nil {
		return DTO{}, apperr.Wrap(res.Error, "restore conversation")
	}
	if res.RowsAffected == 0 {
		// 要么不存在，要么本来就没删。
		return DTO{}, apperr.NotFound("conversation not found or not deleted")
	}
	return s.GetDTO(ctx, id)
}

// Purge 彻底删除一个已在回收站里的会话：消息、part、运行记录一并清除。
//
// 刻意要求「先软删除」才能调用：删除操作因此变成两步——
// 误点一次只进回收站（可恢复），确认要销毁才走 purge。一步直删无法防止手滑。
func (s *Service) Purge(ctx context.Context, id string) error {
	// 用 Unscoped 检查是否为已删除状态；未删除时拒绝，避免绕过回收站。
	var conv Conversation
	if err := s.db.WithContext(ctx).Unscoped().First(&conv, "id = ?", id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return apperr.NotFound("conversation not found")
		}
		return apperr.Wrap(err, "load conversation")
	}
	if !conv.DeletedAt.Valid {
		return apperr.Conflict("请先删除会话（移入回收站）再彻底删除")
	}

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 子表用原始表名删，避免 Gorm 对软删除字段做隐式过滤。
		if err := tx.Exec(
			"DELETE FROM ai_message_part WHERE message_id IN (SELECT id FROM ai_message WHERE conversation_id = ?)", id,
		).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM ai_message WHERE conversation_id = ?", id).Error; err != nil {
			return err
		}
		// 运行记录留着会变成孤儿：它对不存在的会话毫无意义。
		// 但 ai_run 是可选能力（未启用运行记录的历史部署可能没有该表），
		// 不能因为一张可选表缺失就让整个彻底删除失败。
		if tx.Migrator().HasTable("ai_run") {
			if err := tx.Exec("DELETE FROM ai_run WHERE conversation_id = ?", id).Error; err != nil {
				return err
			}
		}
		return tx.Unscoped().Delete(&Conversation{}, "id = ?", id).Error
	})
}

// PurgeAll 清空一个工作空间的回收站，返回实际销毁的会话数。
//
// 与 Purge 相同的两步约束：只处理已软删除的会话，绝不碰在用数据。
func (s *Service) PurgeAll(ctx context.Context, workspaceID string) (int, error) {
	var ids []string
	if err := s.db.WithContext(ctx).Unscoped().Model(&Conversation{}).
		Where("workspace_id = ? AND deleted_at IS NOT NULL", workspaceID).
		Pluck("id", &ids).Error; err != nil {
		return 0, apperr.Wrap(err, "list trashed conversations")
	}
	if len(ids) == 0 {
		return 0, nil
	}

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(
			"DELETE FROM ai_message_part WHERE message_id IN (SELECT id FROM ai_message WHERE conversation_id IN ?)", ids,
		).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM ai_message WHERE conversation_id IN ?", ids).Error; err != nil {
			return err
		}
		if tx.Migrator().HasTable("ai_run") {
			if err := tx.Exec("DELETE FROM ai_run WHERE conversation_id IN ?", ids).Error; err != nil {
				return err
			}
		}
		return tx.Unscoped().Where("id IN ?", ids).Delete(&Conversation{}).Error
	})
	if err != nil {
		return 0, apperr.Wrap(err, "purge trash")
	}
	return len(ids), nil
}

// ListDeleted 返回回收站内容（已软删除的会话），最新删除在前。
func (s *Service) ListDeleted(ctx context.Context, workspaceID string, limit int) ([]DTO, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var items []Conversation
	if err := s.db.WithContext(ctx).Unscoped().
		Where("workspace_id = ? AND deleted_at IS NOT NULL", workspaceID).
		Order("deleted_at desc").Limit(limit).Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "list deleted conversations")
	}
	out := make([]DTO, 0, len(items))
	ids := make([]string, 0, len(items))
	for i := range items {
		dto := baseConvDTO(&items[i])
		if items[i].DeletedAt.Valid {
			deleted := items[i].DeletedAt.Time.UTC().Format(time.RFC3339)
			dto.DeletedAt = &deleted
		}
		out = append(out, dto)
		ids = append(ids, items[i].ID)
	}

	// 回收站也要显示真实消息数：恒为 0 会让人误以为历史已被清空。
	var counts []struct {
		ConversationID string
		Total          int64
	}
	if err := s.db.WithContext(ctx).Model(&Message{}).
		Select("conversation_id, COUNT(*) AS total").
		Where("conversation_id IN ?", ids).
		Group("conversation_id").Scan(&counts).Error; err == nil {
		byID := make(map[string]int64, len(counts))
		for _, c := range counts {
			byID[c.ConversationID] = c.Total
		}
		for i := range out {
			out[i].MessageCount = byID[out[i].ID]
		}
	}
	return out, nil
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
		CostMicros:     m.CostMicros,
		ReviewStatus:   m.ReviewStatus,
		ReviewNote:     m.ReviewNote,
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
	if m.ReviewedAt != nil {
		at := m.ReviewedAt.UTC().Format(time.RFC3339)
		dto.ReviewedAt = &at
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
	// AttachmentIDs 是这条消息里引用过的附件（part_type=image）。
	//
	// 只带 id，不在这里读文件内容：历史裁剪会砍掉大部分消息，
	// 先把所有图片读进内存是浪费。真正组装请求时按需读。
	AttachmentIDs []string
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
		var attachments []string
		for _, p := range parts[m.ID] {
			switch p.PartType {
			case "text":
				b.WriteString(p.Content)
			case "image":
				// image part 的 content 就是附件 id。
				// 用 content 列而不是 metadata：少一层 JSON 解析，
				// 而且这个 id 就是这一列唯一有意义的内容。
				if id := strings.TrimSpace(p.Content); id != "" {
					attachments = append(attachments, id)
				}
			}
		}
		// 只有图片没有文字的消息也要保留：用户可能就想让模型看图。
		if b.Len() == 0 && len(attachments) == 0 {
			continue
		}
		out = append(out, PromptMessage{Role: m.Role, Content: b.String(), AttachmentIDs: attachments})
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

func (s *Service) FinalizeMessage(ctx context.Context, messageID, partID, status, content, errMsg string, usage Usage, costMicros int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&MessagePart{}).Where("id = ?", partID).Update("content", content).Error; err != nil {
			return err
		}
		updates := map[string]any{
			"status":            status,
			"prompt_tokens":     usage.PromptTokens,
			"completion_tokens": usage.CompletionTokens,
			"total_tokens":      usage.TotalTokens,
			"cost_micros":       costMicros,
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
