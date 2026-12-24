package chat

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// Run statuses. A run is the unit of "one generation in flight".
const (
	RunRunning   = "running"
	RunCompleted = "completed"
	RunCancelled = "cancelled"
	RunFailed    = "failed"
)

// Run 是跨实例的取消通道。
//
// 原实现把取消函数放在进程内的 map 里，多副本部署时 `POST /runs/:id/cancel`
// 打到没有该 run 的实例就完全无效（返回 404）。把 run 落到数据库后：
//   - 取消方只写 cancel_requested=true（任何实例都能写）
//   - 持有该 run 的实例用轮询发现问题并 cancel
//
// 这里刻意没有引入 Redis：单表 + 轮询已经能满足「取消必须生效」这一正确性要求，
// 代价是取消延迟最多一个轮询周期（默认 300ms）。等真的需要更低延迟时，
// 再把 RunStore 换成 Redis 实现即可，调用方不变。
type Run struct {
	ID              string `gorm:"type:varchar(36);primaryKey"`
	ConversationID  string `gorm:"type:varchar(36);index:idx_run_conv_created,priority:1"`
	MessageID       string `gorm:"type:varchar(36);index"`
	Status          string `gorm:"type:varchar(16);index"`
	CancelRequested bool   `gorm:"default:false"`

	// 以下字段让 run 成为「可观测记录」而不只是取消通道：
	// 出问题时能回答「用哪个模型、花了多少、为什么失败、试了几次」。
	ModelName        string    `gorm:"type:varchar(128)"`
	PromptTokens     int       `gorm:"default:0"`
	CompletionTokens int       `gorm:"default:0"`
	TotalTokens      int       `gorm:"default:0"`
	CostMicros       int64     `gorm:"default:0"`
	Error            string    `gorm:"type:varchar(512)"`
	Attempt          int       `gorm:"default:1"`
	StartedAt        time.Time `gorm:"autoCreateTime"`
	FinishedAt       *time.Time

	CreatedAt time.Time `gorm:"autoCreateTime;index:idx_run_conv_created,priority:2,sort:desc"`
	UpdatedAt time.Time `gorm:"autoUpdateTime"`
}

// RunSummary 是 run 收尾时写入的观测数据。
type RunSummary struct {
	ModelName        string
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	CostMicros       int64
	Error            string
}

func (Run) TableName() string { return "ai_run" }

// RunStore 抽象「run 的可取消性」，使 chat 模块不依赖具体存储。
type RunStore interface {
	Start(ctx context.Context, run *Run) error
	// RequestCancel 标记取消意图。run 不存在时返回 false（用于区分 404 与成功）。
	RequestCancel(ctx context.Context, runID string) (bool, error)
	CancelRequested(ctx context.Context, runID string) (bool, error)
	Finish(ctx context.Context, runID, status string, summary RunSummary) error
	Get(ctx context.Context, runID string) (*Run, error)
	ListByConversation(ctx context.Context, conversationID string, limit int) ([]Run, error)
}

type gormRunStore struct {
	db *gorm.DB
}

func NewGormRunStore(db *gorm.DB) RunStore {
	return &gormRunStore{db: db}
}

func (s *gormRunStore) Start(ctx context.Context, run *Run) error {
	if run.Status == "" {
		run.Status = RunRunning
	}
	return s.db.WithContext(ctx).Create(run).Error
}

func (s *gormRunStore) RequestCancel(ctx context.Context, runID string) (bool, error) {
	res := s.db.WithContext(ctx).Model(&Run{}).
		Where("id = ?", runID).
		Update("cancel_requested", true)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func (s *gormRunStore) CancelRequested(ctx context.Context, runID string) (bool, error) {
	var run Run
	if err := s.db.WithContext(ctx).Select("cancel_requested").First(&run, "id = ?", runID).Error; err != nil {
		return false, err
	}
	return run.CancelRequested, nil
}

func (s *gormRunStore) Finish(ctx context.Context, runID, status string, summary RunSummary) error {
	now := time.Now().UTC()
	// 0 值不覆盖已有数据（例如取消时没有 token），但仍写入终态与结束时间。
	updates := map[string]any{
		"status":      status,
		"finished_at": now,
		"error":       summary.Error,
	}
	if summary.ModelName != "" {
		updates["model_name"] = summary.ModelName
	}
	if summary.TotalTokens > 0 || summary.PromptTokens > 0 || summary.CompletionTokens > 0 {
		updates["prompt_tokens"] = summary.PromptTokens
		updates["completion_tokens"] = summary.CompletionTokens
		updates["total_tokens"] = summary.TotalTokens
	}
	if summary.CostMicros > 0 {
		updates["cost_micros"] = summary.CostMicros
	}
	return s.db.WithContext(ctx).Model(&Run{}).Where("id = ?", runID).Updates(updates).Error
}

func (s *gormRunStore) Get(ctx context.Context, runID string) (*Run, error) {
	var run Run
	if err := s.db.WithContext(ctx).First(&run, "id = ?", runID).Error; err != nil {
		return nil, err
	}
	return &run, nil
}

func (s *gormRunStore) ListByConversation(ctx context.Context, conversationID string, limit int) ([]Run, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var runs []Run
	err := s.db.WithContext(ctx).
		Where("conversation_id = ?", conversationID).
		Order("created_at desc").Limit(limit).Find(&runs).Error
	return runs, err
}

// RunDTO 是 run 的只读视图，字段名与前端保持一致。
type RunDTO struct {
	ID               string  `json:"id"`
	ConversationID   string  `json:"conversation_id"`
	MessageID        string  `json:"message_id"`
	Status           string  `json:"status"`
	ModelName        string  `json:"model_name"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	CostMicros       int64   `json:"cost_micros"`
	Error            string  `json:"error"`
	Attempt          int     `json:"attempt"`
	StartedAt        string  `json:"started_at"`
	FinishedAt       *string `json:"finished_at"`
	DurationMS       int64   `json:"duration_ms"`
}

func toRunDTO(run *Run) RunDTO {
	dto := RunDTO{
		ID:               run.ID,
		ConversationID:   run.ConversationID,
		MessageID:        run.MessageID,
		Status:           run.Status,
		ModelName:        run.ModelName,
		PromptTokens:     run.PromptTokens,
		CompletionTokens: run.CompletionTokens,
		TotalTokens:      run.TotalTokens,
		CostMicros:       run.CostMicros,
		Error:            run.Error,
		Attempt:          run.Attempt,
	}
	if !run.StartedAt.IsZero() {
		dto.StartedAt = run.StartedAt.UTC().Format(time.RFC3339)
	}
	if run.FinishedAt != nil {
		finished := run.FinishedAt.UTC().Format(time.RFC3339)
		dto.FinishedAt = &finished
		// 进度页要直接显示耗时，避免每个客户端各算一遍。
		if !run.StartedAt.IsZero() {
			dto.DurationMS = run.FinishedAt.Sub(run.StartedAt).Milliseconds()
		}
	}
	return dto
}
