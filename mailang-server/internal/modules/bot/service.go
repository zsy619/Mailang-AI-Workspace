package bot

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/google/uuid"

	"github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/platform/cursor"
	"github.com/mailang/mailang-server/internal/platform/dbhelper"
	"github.com/mailang/mailang-server/pkg/apperr"
)

type DTO struct {
	ID                    string   `json:"id"`
	WorkspaceID           string   `json:"workspace_id"`
	Name                  string   `json:"name"`
	Avatar                string   `json:"avatar"`
	Description           string   `json:"description"`
	SystemPrompt          string   `json:"system_prompt"`
	ModelConfigID         string   `json:"model_config_id"`
	ModelDisplayName      string   `json:"model_display_name"`
	ImageModelConfigID    string   `json:"image_model_config_id"`
	ImageModelDisplayName string   `json:"image_model_display_name"`
	VideoModelConfigID    string   `json:"video_model_config_id"`
	VideoModelDisplayName string   `json:"video_model_display_name"`
	Temperature           float64  `json:"temperature"`
	MaxTokens             int      `json:"max_tokens"`
	WelcomeMessage        string   `json:"welcome_message"`
	AllowTools            bool     `json:"allow_tools"`
	RequireReview         bool     `json:"require_review"`
	Tags                  []string `json:"tags"`
	ConversationCount     int64    `json:"conversation_count"`
	CreatedAt             string   `json:"created_at"`
	UpdatedAt             string   `json:"updated_at"`
}

// Input 是 Bot 的写入载荷。
//
// 字段一律用指针：nil = 未传（不改），非 nil = 显式赋值。
//
// 为什么不用值类型：值类型分不清「没传这个字段」与「传了空字符串」。
// 前端表单只提交它填了的字段时，值类型会把未传的字段清空——
// 这曾经造成过一次真实的数据丢失（提示词被清空，靠版本化回滚救回来的）。
//
// 例：
//
//	{"name": "新名字"}                    → 只改名字，其余不动
//	{"system_prompt": ""}                 → 显式清空提示词
//
// Name 没有 vd 必填标记：Create 与 Update 共用这个结构体，
// 而 Update 必须是「部分更新」——只传 description 时不该被要求带 name。
// Create 的必填校验在 Service.Create 里做。
type Input struct {
	// Name 为空时 Update 不改；Create 时必填。
	Name string `json:"name"`
	// Avatar 为空时 Update 不改；显式传 "" 则清空头像。
	Avatar *string `json:"avatar"`
	// Description 为空时 Update 不改；显式传 "" 则清空简介。
	Description *string `json:"description"`
	// SystemPrompt 为空时 Update 不改；显式传 "" 则清空提示词。
	SystemPrompt *string `json:"system_prompt"`
	// ModelConfigID 显式传空串表示「使用空间默认模型」。
	ModelConfigID      *string  `json:"model_config_id"`
	ImageModelConfigID *string  `json:"image_model_config_id"`
	VideoModelConfigID *string  `json:"video_model_config_id"`
	Temperature        *float64 `json:"temperature"`
	MaxTokens          *int     `json:"max_tokens"`
	// WelcomeMessage 为空时 Update 不改；显式传 "" 则清空欢迎语。
	WelcomeMessage *string `json:"welcome_message"`
	AllowTools     *bool   `json:"allow_tools"`
	RequireReview  *bool   `json:"require_review"`
	// Tags 为 nil 时 Update 不改；传空数组则清空标签。
	Tags []string `json:"tags"`
}

type Service struct {
	db      *gorm.DB
	configs *models.Service
	convs   Counter
	// skills 用于快照里的 Skill 绑定；可为 nil。
	skills SkillBinder
	// actor 记录「谁改的」；可为 nil。
	actor ActorProvider
}

// Counter avoids importing the conversation package (which imports bot).
type Counter interface {
	CountByBot(ctx context.Context, botID string) (int64, error)
}

// CountBatch 是可选的批量能力：实现后列表接口不再逐个 Bot 查会话数。
//
// 契约（实现方必须遵守）：**返回的 map 必须为传入的每个 id 都给出一条目**，
// 没有会话的 Bot 要给出 0，而不是「查不到这条」。
//
// 为什么这条契约是硬要求：原来的实现用 `GROUP BY bot_id`，
// 它只返回「有会话」的 Bot。零会话的 Bot 不在结果里，
// 调用方就会把它当成「没查到」而回退去逐个 COUNT ——
// 实测 1703 个 Bot 里 1500 个零会话 Bot 触发了 1500 次逐行查询，
// 51703 个 Bot 时是 51500 次。这不是「批量没生效」，是契约缺了一半。
type CountBatch interface {
	CountsByBot(ctx context.Context, botIDs []string) (map[string]int64, error)
}

func NewService(db *gorm.DB, configs *models.Service, convs Counter) *Service {
	return &Service{db: db, configs: configs, convs: convs}
}

// derefString 取指针指向的值；nil 返回空串。
func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func splitTags(csv string) []string {
	if strings.TrimSpace(csv) == "" {
		return []string{}
	}
	parts := strings.Split(csv, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func (s *Service) toDTO(ctx context.Context, b *Bot) DTO {
	dto := baseDTO(b)
	if b.ModelConfigID != "" {
		if cfg, err := s.configs.GetConfig(ctx, b.ModelConfigID); err == nil {
			dto.ModelDisplayName = cfg.DisplayName
		}
	}
	if b.ImageModelConfigID != "" {
		if cfg, err := s.configs.GetConfig(ctx, b.ImageModelConfigID); err == nil {
			dto.ImageModelDisplayName = cfg.DisplayName
		}
	}
	if b.VideoModelConfigID != "" {
		if cfg, err := s.configs.GetConfig(ctx, b.VideoModelConfigID); err == nil {
			dto.VideoModelDisplayName = cfg.DisplayName
		}
	}
	if s.convs != nil {
		dto.ConversationCount, _ = s.convs.CountByBot(ctx, b.ID)
	}
	return dto
}

// baseDTO 只做纯字段映射，不触发任何查询，供批量路径复用。
func baseDTO(b *Bot) DTO {
	return DTO{
		ID:                 b.ID,
		WorkspaceID:        b.WorkspaceID,
		Name:               b.Name,
		Avatar:             b.Avatar,
		Description:        b.Description,
		SystemPrompt:       b.SystemPrompt,
		ModelConfigID:      b.ModelConfigID,
		ImageModelConfigID: b.ImageModelConfigID,
		VideoModelConfigID: b.VideoModelConfigID,
		Temperature:        b.Temperature,
		MaxTokens:          b.MaxTokens,
		WelcomeMessage:     b.WelcomeMessage,
		AllowTools:         b.AllowTools,
		RequireReview:      b.RequireReview,
		Tags:               splitTags(b.Tags),
		CreatedAt:          b.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:          b.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

// List 分页列出 Bot。
//
// 排序是 (updated_at DESC, id DESC) —— 加 `id` 这个 tiebreaker 是为了让
// 游标边界确定（排序键不唯一时，同键的两行可能被分到两页）。
// 对应的复合索引是 idx_bot_ws_updated。
//
// limit 的语义（这是**行为变更**，见 ListPage）：
//   - limit <= 0：取默认页大小
//   - limit > MaxPageSize：夹到 MaxPageSize
//
// 以前「limit <= 0」表示「返回全部」，那会让一个空间里的 5 万个 Bot
// 一次性变成 28 MB 的响应（实测）。现在**没有任何路径能拿到全量**。
func (s *Service) List(ctx context.Context, workspaceID, q string, limit int) ([]DTO, error) {
	page, err := s.ListPage(ctx, workspaceID, q, limit, "")
	if err != nil {
		return nil, err
	}
	return page.Items, nil
}

// ListPage 分页列出 Bot，并返回下一页的游标。
//
// 游标为空串 = 从头开始。游标非法时**从头开始**（不报错）：
// 游标是客户端传来的，可能被篡改或来自旧版本，
// 报错会让一个过期的链接变成死链，而从头开始只是多返回一页。
func (s *Service) ListPage(ctx context.Context, workspaceID, q string, limit int, cur string) (ListPage, error) {
	limit = ClampLimit(limit)
	query := s.db.WithContext(ctx).
		Where("workspace_id = ?", workspaceID).
		Order("updated_at desc, id desc")
	if strings.TrimSpace(q) != "" {
		like := "%" + strings.TrimSpace(q) + "%"
		query = query.Where("name LIKE ? OR description LIKE ? OR tags LIKE ?", like, like, like)
	}
	// 游标：行值比较 (updated_at, id) < (?, ?)。
	//
	// 行值比较 SQLite 3.15+ 与 PostgreSQL 都支持；
	// 实测两边都能把「(ws, updated_at DESC, id DESC)」这个索引
	// 用成覆盖索引（SQLite: COVERING INDEX，PG: Index Only Scan）。
	//
	// ## 比较方向与排序方向的关系（一个容易搞反的点）
	//
	// 排序是 **DESC**（新的在前），而比较用的是 **<**。
	// 两者不是矛盾：`ORDER BY updated_at DESC` 把**大**的排前面，
	// 而 `<` 选出的是**小**的 —— 也就是「比游标更旧」的，
	// 正好是「排在游标之后」的下一批。实测确认：
	//
	//	ORDER BY updated_at DESC, id DESC → bot-0009 … bot-0000
	//	(updated_at, id) < (ts, 'bot-0005') → bot-0004 … bot-0000
	//
	// 边界行**不含**在内（严格小于），所以不会重复。
	//
	// **时间戳必须原样绑定文本**（不是 time.Time）—— 见 cursor.SortKeyOf
	// 的注释：SQLite 比的是字符串，两种格式不等价。
	//
	// 非法游标 → 当作没有游标（从头开始）。
	if fields, err := cursor.Decode(cur); err == nil && len(fields) == 2 {
		if ts, terr := cursor.DecodeTime(fields[0]); terr == nil {
			query = query.Where("(updated_at, id) < (?, ?)", cursor.SortKeyOf(ts), fields[1])
		}
	}
	// 多取一条用于判断「还有下一页」。
	var items []Bot
	if err := query.Limit(limit + 1).Find(&items).Error; err != nil {
		return ListPage{}, apperr.Wrap(err, "list bots")
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}

	// 批量补齐展示字段：模型名 1 次查询，会话数 1 次 GROUP BY。
	// 之前每行各查 2 次，10 个 Bot 就是 21 次（N+1）。
	configIDs := make([]string, 0, len(items))
	botIDs := make([]string, 0, len(items))
	for i := range items {
		if items[i].ModelConfigID != "" {
			configIDs = append(configIDs, items[i].ModelConfigID)
		}
		botIDs = append(botIDs, items[i].ID)
	}

	names := map[string]string{}
	if s.configs != nil {
		if m, err := s.configs.DisplayNames(ctx, configIDs); err == nil {
			names = m
		}
	}

	counts := map[string]int64{}
	if batch, ok := s.convs.(CountBatch); ok {
		if m, err := batch.CountsByBot(ctx, botIDs); err == nil {
			counts = m
		}
	}

	out := make([]DTO, 0, len(items))
	for i := range items {
		dto := baseDTO(&items[i])
		dto.ModelDisplayName = names[items[i].ModelConfigID]
		// 批量计数已按契约覆盖每个 id，缺失只可能是实现方违约。
		//
		// 这里不再回退到逐行 COUNT：那个回退曾经是 N+1 的源头
		// （1703 个 Bot → 1500 次逐行查询）。真要兜底，
		// 应该整体退回批量查询失败 → 返回 0，而不是逐行补查。
		dto.ConversationCount = counts[items[i].ID]
		out = append(out, dto)
	}

	// 下一页游标：取**最后一条**的排序键。
	//
	// 只有真的还有下一页时才给游标 —— 否则前端会一直显示「加载更多」
	// 却永远加载不出东西。
	next := ""
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		next = cursor.Encode(cursor.EncodeTime(last.UpdatedAt), last.ID)
	}
	return ListPage{Items: out, NextCursor: next}, nil
}

// ListPage 是一页列表结果。
type ListPage struct {
	Items      []DTO  `json:"items"`
	NextCursor string `json:"next_cursor"`
}

// 分页参数的上限与默认值。
//
// 为什么要有上限：`limit` 来自客户端，不夹住就等于开放了「一次拉走整个库」的能力。
// 实测 51,703 个 Bot 的完整列表是 28.3 MB —— 单次 JSON.parse 就要 47 ms。
const (
	// DefaultPageSize 是不传 limit 时的页大小。
	DefaultPageSize = 50
	// MaxPageSize 是 limit 的硬上限。
	MaxPageSize = 200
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

// GetMany 批量取 Bot，供会话列表避免 N+1；不存在的 id 直接缺省。
func (s *Service) GetMany(ctx context.Context, ids []string) (map[string]*Bot, error) {
	out := make(map[string]*Bot, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var items []Bot
	if err := s.db.WithContext(ctx).Where("id IN ?", ids).Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "load bots")
	}
	for i := range items {
		out[items[i].ID] = &items[i]
	}
	return out, nil
}

func (s *Service) Get(ctx context.Context, id string) (*Bot, error) {
	var b Bot
	if err := s.db.WithContext(ctx).First(&b, "id = ?", id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, apperr.NotFound("bot not found")
		}
		return nil, apperr.Wrap(err, "load bot")
	}
	return &b, nil
}

// WorkspaceIDOf 返回 Bot 所属的工作空间 id。
//
// 供 skill 模块校验绑定归属：Skill 与 Bot 必须在同一个空间。
func (s *Service) WorkspaceIDOf(ctx context.Context, id string) (string, error) {
	b, err := s.Get(ctx, id)
	if err != nil {
		return "", err
	}
	return b.WorkspaceID, nil
}

func (s *Service) GetDTO(ctx context.Context, id string) (DTO, error) {
	b, err := s.Get(ctx, id)
	if err != nil {
		return DTO{}, err
	}
	return s.toDTO(ctx, b), nil
}

func (s *Service) Create(ctx context.Context, workspaceID string, in Input) (DTO, error) {
	if strings.TrimSpace(in.Name) == "" {
		return DTO{}, apperr.BadRequest("bot 名称必填")
	}
	b := &Bot{
		ID:             uuid.NewString(),
		WorkspaceID:    workspaceID,
		Name:           strings.TrimSpace(in.Name),
		Avatar:         defaultAvatar(derefString(in.Avatar), in.Name),
		Description:    derefString(in.Description),
		SystemPrompt:   derefString(in.SystemPrompt),
		ModelConfigID:  derefString(in.ModelConfigID),
		Temperature:    0.7,
		MaxTokens:      4096,
		WelcomeMessage: derefString(in.WelcomeMessage),
		AllowTools:     false,
		RequireReview:  false,
		Tags:           strings.Join(in.Tags, ","),
	}
	if in.Temperature != nil {
		b.Temperature = *in.Temperature
	}
	if in.MaxTokens != nil {
		b.MaxTokens = *in.MaxTokens
	}
	if in.AllowTools != nil {
		b.AllowTools = *in.AllowTools
	}
	if in.RequireReview != nil {
		b.RequireReview = *in.RequireReview
	}
	if b.ModelConfigID == "" {
		if cfg, err := s.configs.DefaultConfig(ctx, workspaceID); err == nil {
			b.ModelConfigID = cfg.ID
		}
	}
	if err := s.bindModels(ctx, workspaceID, b, in); err != nil {
		return DTO{}, err
	}
	if err := s.db.WithContext(ctx).Create(b).Error; err != nil {
		return DTO{}, apperr.Wrap(err, "create bot")
	}
	// 创建也算一个版本：以后回滚到 v1 能回到刚建好时的样子。
	snap, err := s.snapshotOf(ctx, b)
	if err != nil {
		return DTO{}, err
	}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return s.writeRevision(ctx, tx, b, snap, "创建 Bot")
	}); err != nil {
		return DTO{}, err
	}
	return s.toDTO(ctx, b), nil
}

func (s *Service) Update(ctx context.Context, id string, in Input) (DTO, error) {
	b, err := s.Get(ctx, id)
	if err != nil {
		return DTO{}, err
	}
	// 先拍「旧状态」。必须在改字段之前拍，否则拍到的就是新状态了，
	// 历史版本会全是同一个东西。
	before, err := s.snapshotOf(ctx, b)
	if err != nil {
		return DTO{}, err
	}
	// 旧状态快照：算「哪些列真的变了」时要用。
	beforeBot := *b
	if strings.TrimSpace(in.Name) != "" {
		b.Name = strings.TrimSpace(in.Name)
	}
	// 字符串字段一律「传了就改，传了空串就清空，没传就不动」。
	//
	// 旧实现是直接赋值（in.Description = ...），所以只传 name 的请求
	// 会把 description / system_prompt / welcome_message 全部清空。
	// 那个坑已经造成过一次真实数据丢失。
	if in.Avatar != nil {
		b.Avatar = strings.TrimSpace(*in.Avatar)
	}
	if in.Description != nil {
		b.Description = strings.TrimSpace(*in.Description)
	}
	if in.SystemPrompt != nil {
		b.SystemPrompt = *in.SystemPrompt
	}
	if in.ModelConfigID != nil {
		b.ModelConfigID = strings.TrimSpace(*in.ModelConfigID)
	}
	if err := s.bindModels(ctx, b.WorkspaceID, b, in); err != nil {
		return DTO{}, err
	}
	if in.Temperature != nil {
		b.Temperature = *in.Temperature
	}
	if in.MaxTokens != nil {
		b.MaxTokens = *in.MaxTokens
	}
	if in.WelcomeMessage != nil {
		b.WelcomeMessage = *in.WelcomeMessage
	}
	if in.AllowTools != nil {
		b.AllowTools = *in.AllowTools
	}
	if in.RequireReview != nil {
		b.RequireReview = *in.RequireReview
	}
	// Tags 为 nil = 没传（不改）；传空数组 = 清空标签。
	if in.Tags != nil {
		b.Tags = strings.Join(in.Tags, ",")
	}
	// 写新状态，并为新状态拍一份快照。
	//
	// 快照记的是「变更后」的状态，所以版本 N = 第 N 次变更后的配置；
	// 版本 1 由创建时拍的那张提供。回滚也是一次变更，因此也会产生新版本。
	after := s.snapshotFromBot(ctx, b, before.SkillIDs)
	// 什么都没改就不生成新版本：否则每次点「保存」都会多一条
	// 「保存（无变化）」的垃圾记录，版本列表很快就没法看了。
	if len(changedFields(before, after)) == 0 {
		return s.toDTO(ctx, b), nil
	}
	// 只写真正要改的列，不用 Save(整行)。
	//
	// ai_bot 的另一个写者是版本回滚（applySnapshot）。
	// 整行写回会把从别处读来的陈旧 workspace_id / created_at 也写一遍，
	// 而 workspace_id 是数据隔离的依据，绝不能被意外覆盖。
	changed, err := dbhelper.ChangedColumns(s.db, &Bot{}, beforeBot, b)
	if err != nil {
		return DTO{}, apperr.Wrap(err, "compute changed columns")
	}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(changed) > 0 {
			if err := tx.Model(&Bot{}).Where("id = ?", b.ID).Updates(changed).Error; err != nil {
				return err
			}
		}
		return s.writeRevision(ctx, tx, b, after, describeChange(before, after))
	}); err != nil {
		return DTO{}, err
	}
	return s.toDTO(ctx, b), nil
}

func (s *Service) Delete(ctx context.Context, id string) error {
	if _, err := s.Get(ctx, id); err != nil {
		return err
	}
	// 硬删除。Bot 是配置而非内容：会话保存了 bot_name / bot_avatar 快照，
	// 删除后历史仍完整可读；而软删除没有恢复入口，只会留下看不见的死数据。
	// Unscoped 用于跳过历史遗留的 deleted_at 列（列还在，但不再参与查询）。
	//
	// 关联行要一起清：
	//   - ai_bot_skill   指向已删 Bot 的绑定（悬空引用）
	//   - ai_bot_revision 指向已删 Bot 的版本历史（孤儿行）
	// 留着它们不影响功能，但会让「版本历史」统计失真，且数据无限堆积。
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// ai_bot_skill 与 ai_bot_revision 是可选表（早期部署没有），
		// 表不存在时跳过，不要让删除 Bot 整个失败。
		if tx.Migrator().HasTable("ai_bot_skill") {
			if err := tx.Table("ai_bot_skill").Where("bot_id = ?", id).Delete(nil).Error; err != nil {
				return err
			}
		}
		if tx.Migrator().HasTable("ai_bot_revision") {
			if err := tx.Table("ai_bot_revision").Where("bot_id = ?", id).Delete(nil).Error; err != nil {
				return err
			}
		}
		return tx.Unscoped().Delete(&Bot{}, "id = ?", id).Error
	}); err != nil {
		return apperr.Wrap(err, "delete bot")
	}
	return nil
}

// CountsByWorkspace 实现 workspace.BatchCounter：一次 GROUP BY 取代逐空间 COUNT。
func (s *Service) CountsByWorkspace(ctx context.Context, workspaceIDs []string) (map[string]int64, error) {
	out := make(map[string]int64, len(workspaceIDs))
	if len(workspaceIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		WorkspaceID string
		Total       int64
	}
	if err := s.db.WithContext(ctx).Model(&Bot{}).
		Select("workspace_id, COUNT(*) AS total").
		Where("workspace_id IN ?", workspaceIDs).
		Group("workspace_id").
		Scan(&rows).Error; err != nil {
		return nil, apperr.Wrap(err, "count bots by workspace")
	}
	for _, r := range rows {
		out[r.WorkspaceID] = r.Total
	}
	return out, nil
}

// CountByWorkspace implements workspace.Counter.
func (s *Service) CountByWorkspace(ctx context.Context, workspaceID string) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&Bot{}).Where("workspace_id = ?", workspaceID).Count(&n).Error
	return n, err
}

func (s *Service) bindModels(ctx context.Context, workspaceID string, b *Bot, in Input) error {
	if s.configs == nil {
		return nil
	}
	// 对话模型：显式传空串 = 「使用空间默认模型」（前端下拉里的第一个选项）。
	// 传具体 id 则校验它属于本空间且是 chat 类。
	//
	// 注意：空串不能落到 b.ModelConfigID 上，否则 chat 会拿不到配置
	// （models.Resolve 遇到空 id 会去找默认配置，但这里应把「显式清空」
	// 与「沿用旧值」区分开）。
	if in.ModelConfigID != nil && strings.TrimSpace(*in.ModelConfigID) == "" {
		b.ModelConfigID = ""
		if cfg, err := s.configs.DefaultConfig(ctx, workspaceID); err == nil {
			b.ModelConfigID = cfg.ID
		}
	}
	if b.ModelConfigID != "" {
		if _, err := s.configs.RequireConfig(ctx, workspaceID, b.ModelConfigID, models.CategoryChat); err != nil {
			return err
		}
	}
	if in.ImageModelConfigID != nil {
		b.ImageModelConfigID = strings.TrimSpace(*in.ImageModelConfigID)
	} else if b.ImageModelConfigID == "" {
		if cfg, err := s.configs.DefaultConfigByCategory(ctx, workspaceID, models.CategoryImage); err == nil {
			b.ImageModelConfigID = cfg.ID
		}
	}
	if b.ImageModelConfigID != "" {
		if _, err := s.configs.RequireConfig(ctx, workspaceID, b.ImageModelConfigID, models.CategoryImage); err != nil {
			return err
		}
	}
	if in.VideoModelConfigID != nil {
		b.VideoModelConfigID = strings.TrimSpace(*in.VideoModelConfigID)
	} else if b.VideoModelConfigID == "" {
		if cfg, err := s.configs.DefaultConfigByCategory(ctx, workspaceID, models.CategoryVideo); err == nil {
			b.VideoModelConfigID = cfg.ID
		}
	}
	if b.VideoModelConfigID != "" {
		if _, err := s.configs.RequireConfig(ctx, workspaceID, b.VideoModelConfigID, models.CategoryVideo); err != nil {
			return err
		}
	}
	return nil
}

func defaultAvatar(avatar, name string) string {
	if strings.TrimSpace(avatar) != "" {
		return avatar
	}
	runes := []rune(strings.TrimSpace(name))
	if len(runes) == 0 {
		return "🤖"
	}
	if len(runes) > 2 {
		runes = runes[:2]
	}
	return string(runes)
}
