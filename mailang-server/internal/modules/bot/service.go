package bot

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/google/uuid"

	"github.com/mailang/mailang-server/internal/modules/models"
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
	Tags                  []string `json:"tags"`
	ConversationCount     int64    `json:"conversation_count"`
	CreatedAt             string   `json:"created_at"`
	UpdatedAt             string   `json:"updated_at"`
}

type Input struct {
	Name               string   `json:"name" vd:"len($)>0"`
	Avatar             string   `json:"avatar"`
	Description        string   `json:"description"`
	SystemPrompt       string   `json:"system_prompt"`
	ModelConfigID      string   `json:"model_config_id"`
	ImageModelConfigID *string  `json:"image_model_config_id"`
	VideoModelConfigID *string  `json:"video_model_config_id"`
	Temperature        *float64 `json:"temperature"`
	MaxTokens          *int     `json:"max_tokens"`
	WelcomeMessage     string   `json:"welcome_message"`
	AllowTools         *bool    `json:"allow_tools"`
	Tags               []string `json:"tags"`
}

type Service struct {
	db      *gorm.DB
	configs *models.Service
	convs   Counter
}

// Counter avoids importing the conversation package (which imports bot).
type Counter interface {
	CountByBot(ctx context.Context, botID string) (int64, error)
}

// CountBatch 是可选的批量能力：实现后列表接口不再逐个 Bot 查会话数。
type CountBatch interface {
	CountsByBot(ctx context.Context, botIDs []string) (map[string]int64, error)
}

func NewService(db *gorm.DB, configs *models.Service, convs Counter) *Service {
	return &Service{db: db, configs: configs, convs: convs}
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
		Tags:               splitTags(b.Tags),
		CreatedAt:          b.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:          b.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func (s *Service) List(ctx context.Context, workspaceID, q string, limit int) ([]DTO, error) {
	query := s.db.WithContext(ctx).Where("workspace_id = ?", workspaceID).Order("updated_at desc")
	if strings.TrimSpace(q) != "" {
		like := "%" + strings.TrimSpace(q) + "%"
		query = query.Where("name LIKE ? OR description LIKE ? OR tags LIKE ?", like, like, like)
	}
	if limit > 0 {
		query = query.Limit(limit)
	}
	var items []Bot
	if err := query.Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "list bots")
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
		if count, ok := counts[items[i].ID]; ok {
			dto.ConversationCount = count
		} else if s.convs != nil {
			dto.ConversationCount, _ = s.convs.CountByBot(ctx, items[i].ID)
		}
		out = append(out, dto)
	}
	return out, nil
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
		Avatar:         defaultAvatar(in.Avatar, in.Name),
		Description:    in.Description,
		SystemPrompt:   in.SystemPrompt,
		ModelConfigID:  in.ModelConfigID,
		Temperature:    0.7,
		MaxTokens:      4096,
		WelcomeMessage: in.WelcomeMessage,
		AllowTools:     false,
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
	return s.toDTO(ctx, b), nil
}

func (s *Service) Update(ctx context.Context, id string, in Input) (DTO, error) {
	b, err := s.Get(ctx, id)
	if err != nil {
		return DTO{}, err
	}
	if strings.TrimSpace(in.Name) != "" {
		b.Name = strings.TrimSpace(in.Name)
	}
	if in.Avatar != "" {
		b.Avatar = in.Avatar
	}
	b.Description = in.Description
	b.SystemPrompt = in.SystemPrompt
	if in.ModelConfigID != "" {
		b.ModelConfigID = in.ModelConfigID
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
	b.WelcomeMessage = in.WelcomeMessage
	if in.AllowTools != nil {
		b.AllowTools = *in.AllowTools
	}
	b.Tags = strings.Join(in.Tags, ",")
	if err := s.db.WithContext(ctx).Save(b).Error; err != nil {
		return DTO{}, apperr.Wrap(err, "update bot")
	}
	return s.toDTO(ctx, b), nil
}

func (s *Service) Delete(ctx context.Context, id string) error {
	if _, err := s.Get(ctx, id); err != nil {
		return err
	}
	// 软删除：ai_bot.deleted_at 置位，会话保留且仍能解释自己的归属。
	if err := s.db.WithContext(ctx).Delete(&Bot{}, "id = ?", id).Error; err != nil {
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
