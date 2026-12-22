package identity

import "time"

// User maps to sys_user. P0 runs in single-user workspace mode; the table
// already carries the fields a full identity module would need.
type User struct {
	ID        string    `gorm:"type:varchar(36);primaryKey"`
	Username  string    `gorm:"type:varchar(64);uniqueIndex;not null"`
	Nickname  string    `gorm:"type:varchar(64)"`
	Email     string    `gorm:"type:varchar(128)"`
	Avatar    string    `gorm:"type:varchar(255)"`
	Locale    string    `gorm:"type:varchar(16)"`
	CreatedAt time.Time `gorm:"autoCreateTime"`
	UpdatedAt time.Time `gorm:"autoUpdateTime"`
}

func (User) TableName() string { return "sys_user" }
