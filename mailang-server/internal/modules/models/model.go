// Package models owns AI vendors, their models, and workspace-level model
// configurations (including encrypted API keys).
package models

import "time"

type Provider struct {
	ID          string    `gorm:"type:varchar(36);primaryKey"`
	Name        string    `gorm:"type:varchar(64);not null"`
	Protocol    string    `gorm:"type:varchar(32);not null"` // openai | anthropic | gemini | mock
	BaseURL     string    `gorm:"type:varchar(255)"`
	Description string    `gorm:"type:varchar(255)"`
	Builtin     bool      `gorm:"default:false"`
	CreatedAt   time.Time `gorm:"autoCreateTime"`
	UpdatedAt   time.Time `gorm:"autoUpdateTime"`
}

func (Provider) TableName() string { return "ai_provider" }

type Model struct {
	ID            string `gorm:"type:varchar(36);primaryKey"`
	ProviderID    string `gorm:"type:varchar(36);index"`
	ModelCode     string `gorm:"type:varchar(128);not null"`
	DisplayName   string `gorm:"type:varchar(128)"`
	ContextWindow int    `gorm:"default:32768"`
	Category      string `gorm:"type:varchar(16);index;default:chat"` // chat | image | video
	Capabilities  string `gorm:"type:varchar(128)"`                   // csv: streaming,vision,tool_calling,reasoning,embedding
	// PriceInput/PriceOutput 为每百万 token 的人民币参考价，可在界面修改。
	// 只用于成本估算，不参与计费。
	PriceInput  float64   `gorm:"default:0"`
	PriceOutput float64   `gorm:"default:0"`
	CreatedAt   time.Time `gorm:"autoCreateTime"`
	UpdatedAt   time.Time `gorm:"autoUpdateTime"`
}

func (Model) TableName() string { return "ai_model" }

// ModelConfig binds a workspace to a concrete provider+model pair plus its
// credentials. APIKeyCiphertext is AES-GCM sealed; it never leaves the server.
type ModelConfig struct {
	ID               string    `gorm:"type:varchar(36);primaryKey"`
	WorkspaceID      string    `gorm:"type:varchar(36);index"`
	ProviderID       string    `gorm:"type:varchar(36);index"`
	ModelID          string    `gorm:"type:varchar(36);index"`
	ModelCode        string    `gorm:"type:varchar(128)"`
	DisplayName      string    `gorm:"type:varchar(128)"`
	Category         string    `gorm:"type:varchar(16);index;default:chat"` // chat | image | video
	BaseURL          string    `gorm:"type:varchar(255)"`
	APIKeyCiphertext string    `gorm:"type:text"`
	APIKeyHint       string    `gorm:"type:varchar(32)"`
	Temperature      float64   `gorm:"default:0.7"`
	MaxTokens        int       `gorm:"default:4096"`
	IsDefault        bool      `gorm:"default:false"`
	Enabled          bool      `gorm:"default:true"`
	CreatedAt        time.Time `gorm:"autoCreateTime"`
	UpdatedAt        time.Time `gorm:"autoUpdateTime"`
}

func (ModelConfig) TableName() string { return "ai_model_config" }
