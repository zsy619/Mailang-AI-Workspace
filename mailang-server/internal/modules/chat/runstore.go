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
	ID              string    `gorm:"type:varchar(36);primaryKey"`
	ConversationID  string    `gorm:"type:varchar(36);index"`
	MessageID       string    `gorm:"type:varchar(36);index"`
	Status          string    `gorm:"type:varchar(16);index"`
	CancelRequested bool      `gorm:"default:false"`
	CreatedAt       time.Time `gorm:"autoCreateTime"`
	UpdatedAt       time.Time `gorm:"autoUpdateTime"`
}

func (Run) TableName() string { return "ai_run" }

// RunStore 抽象「run 的可取消性」，使 chat 模块不依赖具体存储。
type RunStore interface {
	Start(ctx context.Context, run *Run) error
	// RequestCancel 标记取消意图。run 不存在时返回 false（用于区分 404 与成功）。
	RequestCancel(ctx context.Context, runID string) (bool, error)
	CancelRequested(ctx context.Context, runID string) (bool, error)
	Finish(ctx context.Context, runID, status string) error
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

func (s *gormRunStore) Finish(ctx context.Context, runID, status string) error {
	return s.db.WithContext(ctx).Model(&Run{}).
		Where("id = ?", runID).
		Update("status", status).Error
}
