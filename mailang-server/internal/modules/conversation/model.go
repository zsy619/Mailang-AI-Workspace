// Package conversation owns the conversation lifecycle plus message and
// message-part persistence. It never calls an AI provider.
package conversation

import "time"

type Conversation struct {
	ID          string `gorm:"type:varchar(36);primaryKey"`
	WorkspaceID string `gorm:"type:varchar(36);index"`
	BotID       string `gorm:"type:varchar(36);index"`
	// BotName/BotAvatar are snapshots taken at creation time, so history still
	// renders correctly after the Bot is renamed or soft-deleted.
	BotName            string    `gorm:"type:varchar(64)"`
	BotAvatar          string    `gorm:"type:varchar(255)"`
	UserID             string    `gorm:"type:varchar(36);index"`
	Title              string    `gorm:"type:varchar(255)"`
	ModelConfigID      string    `gorm:"type:varchar(36);index"`
	ImageModelConfigID string    `gorm:"type:varchar(36);index"`
	VideoModelConfigID string    `gorm:"type:varchar(36);index"`
	Pinned             bool      `gorm:"default:false"`
	LastMessagePreview string    `gorm:"type:varchar(255)"`
	LastMessageAt      time.Time `gorm:"index"`
	CreatedAt          time.Time `gorm:"autoCreateTime"`
	UpdatedAt          time.Time `gorm:"autoUpdateTime"`
}

func (Conversation) TableName() string { return "ai_conversation" }

// Message deliberately holds no `content` column: text lives in parts so that
// thinking / tool calls / attachments all fit the same shape.
type Message struct {
	ID               string    `gorm:"type:varchar(36);primaryKey"`
	ConversationID   string    `gorm:"type:varchar(36);index:idx_msg_conv_created,priority:1"`
	ParentID         string    `gorm:"type:varchar(36);index"`
	Role             string    `gorm:"type:varchar(16);index"`
	Status           string    `gorm:"type:varchar(16);index"`
	ModelName        string    `gorm:"type:varchar(128)"`
	PromptTokens     int       `gorm:"default:0"`
	CompletionTokens int       `gorm:"default:0"`
	TotalTokens      int       `gorm:"default:0"`
	Error            string    `gorm:"type:varchar(512)"`
	CreatedAt        time.Time `gorm:"autoCreateTime;index:idx_msg_conv_created,priority:2,sort:asc"`
	UpdatedAt        time.Time `gorm:"autoUpdateTime"`
}

func (Message) TableName() string { return "ai_message" }

type MessagePart struct {
	ID        string    `gorm:"type:varchar(36);primaryKey"`
	MessageID string    `gorm:"type:varchar(36);index"`
	PartType  string    `gorm:"type:varchar(24)"`
	Content   string    `gorm:"type:longtext"`
	Metadata  string    `gorm:"type:text"`
	SortOrder int       `gorm:"default:0"`
	CreatedAt time.Time `gorm:"autoCreateTime"`
	UpdatedAt time.Time `gorm:"autoUpdateTime"`
}

func (MessagePart) TableName() string { return "ai_message_part" }
