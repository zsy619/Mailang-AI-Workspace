package bot

import "time"

type Bot struct {
	ID                 string  `gorm:"type:varchar(36);primaryKey"`
	WorkspaceID        string  `gorm:"type:varchar(36);index"`
	Name               string  `gorm:"type:varchar(64);not null"`
	Avatar             string  `gorm:"type:varchar(255)"`
	Description        string  `gorm:"type:varchar(255)"`
	SystemPrompt       string  `gorm:"type:text"`
	ModelConfigID      string  `gorm:"type:varchar(36);index"`
	ImageModelConfigID string  `gorm:"type:varchar(36);index"`
	VideoModelConfigID string  `gorm:"type:varchar(36);index"`
	Temperature        float64 `gorm:"default:0.7"`
	MaxTokens          int     `gorm:"default:4096"`
	WelcomeMessage     string  `gorm:"type:varchar(512)"`
	AllowTools         bool    `gorm:"default:false"`
	// RequireReview 开启后，该 Bot 的每条回答标记为「待审核」，
	// 便于团队在采纳/驳回后才视为可用产出。
	RequireReview bool      `gorm:"default:false"`
	Tags          string    `gorm:"type:varchar(255)"` // csv
	CreatedAt     time.Time `gorm:"autoCreateTime"`
	UpdatedAt     time.Time `gorm:"autoUpdateTime"`

	// Soft delete: 契约要求「删除后会话保留」。硬删除会让历史会话失去 Bot 身份，
	// 因此改为软删除，Gorm 会自动把已删除记录从普通查询中过滤掉。
}

func (Bot) TableName() string { return "ai_bot" }
