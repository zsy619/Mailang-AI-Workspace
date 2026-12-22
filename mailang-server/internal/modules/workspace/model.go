package workspace

import "time"

type Workspace struct {
	ID          string    `gorm:"type:varchar(36);primaryKey"`
	Name        string    `gorm:"type:varchar(64);not null"`
	Description string    `gorm:"type:varchar(255)"`
	OwnerID     string    `gorm:"type:varchar(36);index"`
	CreatedAt   time.Time `gorm:"autoCreateTime"`
	UpdatedAt   time.Time `gorm:"autoUpdateTime"`
}

func (Workspace) TableName() string { return "sys_workspace" }

type Member struct {
	ID          string    `gorm:"type:varchar(36);primaryKey"`
	WorkspaceID string    `gorm:"type:varchar(36);index"`
	UserID      string    `gorm:"type:varchar(36);index"`
	Role        string    `gorm:"type:varchar(32)"`
	CreatedAt   time.Time `gorm:"autoCreateTime"`
	UpdatedAt   time.Time `gorm:"autoUpdateTime"`
}

func (Member) TableName() string { return "sys_workspace_member" }
