package database

import (
	"fmt"
	"time"

	"gorm.io/gorm"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	chatmod "github.com/mailang/mailang-server/internal/modules/chat"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
	idmod "github.com/mailang/mailang-server/internal/modules/identity"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	skillmod "github.com/mailang/mailang-server/internal/modules/skill"
	wsmod "github.com/mailang/mailang-server/internal/modules/workspace"
)

// SchemaMigration 记录已应用的版本。表名刻意用下划线前缀风格以区别于业务表。
type SchemaMigration struct {
	Version   int       `gorm:"primaryKey;autoIncrement:false"`
	Name      string    `gorm:"type:varchar(128);not null"`
	AppliedAt time.Time `gorm:"autoCreateTime"`
}

func (SchemaMigration) TableName() string { return "schema_migrations" }

// migration 是一个版本化变更。
//
// 约束：Up 必须幂等。因为已有部署（v0.1.x）的表是 AutoMigrate 直接建的、
// schema_migrations 为空，首次升级时版本 1 会在「表已存在」的库上再跑一次。
type migration struct {
	Version int
	Name    string
	Up      func(tx *gorm.DB) error
}

func migrations() []migration {
	return []migration{
		{
			Version: 1,
			Name:    "initial_schema",
			Up: func(tx *gorm.DB) error {
				// 版本 1 用 Gorm 的声明式建表表达：新建库一次成型，
				// 已有库则逐表补缺列（AutoMigrate 本身幂等）。
				return tx.AutoMigrate(
					&idmod.User{},
					&wsmod.Workspace{},
					&wsmod.Member{},
					&modelmod.Provider{},
					&modelmod.Model{},
					&modelmod.ModelConfig{},
					&botmod.Bot{},
					&convmod.Conversation{},
					&convmod.Message{},
					&convmod.MessagePart{},
					&skillmod.Skill{},
					&chatmod.Run{},
				)
			},
		},
		{
			Version: 2,
			Name:    "indexes_for_hot_paths",
			Up: func(tx *gorm.DB) error {
				// 会话列表按 workspace 排序、消息按会话+时间分页、
				// 僵尸消息对账按 status 过滤——这三条是最热的读路径。
				stmts := []string{
					`CREATE INDEX IF NOT EXISTS idx_conv_ws_last ON ai_conversation (workspace_id, last_message_at)`,
					`CREATE INDEX IF NOT EXISTS idx_msg_conv_created ON ai_message (conversation_id, created_at, id)`,
					`CREATE INDEX IF NOT EXISTS idx_msg_status ON ai_message (status)`,
					`CREATE INDEX IF NOT EXISTS idx_part_msg_order ON ai_message_part (message_id, sort_order)`,
					`CREATE INDEX IF NOT EXISTS idx_run_status ON ai_run (status)`,
				}
				for _, stmt := range stmts {
					if err := tx.Exec(stmt).Error; err != nil {
						return err
					}
				}
				return nil
			},
		},
	}
}

// LatestVersion 返回代码里最新的版本号，供启动日志与测试使用。
func LatestVersion() int {
	items := migrations()
	if len(items) == 0 {
		return 0
	}
	return items[len(items)-1].Version
}

// Migrate 按版本顺序应用未执行的迁移。
//
// 与直接 AutoMigrate 的区别：
//   - 每次启动只有「未应用的版本」会执行，日志可读、可审计
//   - 版本记录持久化在 schema_migrations，多实例启动不会互相重复改表
//   - 生产环境不会因为代码里多了一个字段就悄悄改表——必须新增一个版本
func Migrate(db *gorm.DB) error {
	if err := db.AutoMigrate(&SchemaMigration{}); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	var applied []SchemaMigration
	if err := db.Order("version asc").Find(&applied).Error; err != nil {
		return fmt.Errorf("load applied migrations: %w", err)
	}
	appliedSet := make(map[int]struct{}, len(applied))
	for _, m := range applied {
		appliedSet[m.Version] = struct{}{}
	}

	for _, m := range migrations() {
		if _, ok := appliedSet[m.Version]; ok {
			continue
		}
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := m.Up(tx); err != nil {
				return err
			}
			return tx.Create(&SchemaMigration{Version: m.Version, Name: m.Name}).Error
		})
		if err != nil {
			return fmt.Errorf("migration %d (%s) failed: %w", m.Version, m.Name, err)
		}
	}
	return nil
}

// AppliedVersion 返回当前数据库已应用到的最高版本。
func AppliedVersion(db *gorm.DB) (int, error) {
	var m SchemaMigration
	err := db.Order("version desc").First(&m).Error
	if err == gorm.ErrRecordNotFound {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return m.Version, nil
}
