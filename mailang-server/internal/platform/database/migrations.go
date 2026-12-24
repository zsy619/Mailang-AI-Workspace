package database

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	attachmentmod "github.com/mailang/mailang-server/internal/modules/attachment"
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
		{
			Version: 3,
			Name:    "run_observability_columns",
			Up: func(tx *gorm.DB) error {
				// 让 ai_run 记录「模型、用量、成本、错误、起止时间」，
				// 而不只是跨实例取消信号。AutoMigrate 会逐列补齐，幂等。
				if err := tx.AutoMigrate(&chatmod.Run{}); err != nil {
					return err
				}
				stmts := []string{
					`CREATE INDEX IF NOT EXISTS idx_run_conv_created ON ai_run (conversation_id, created_at)`,
					`CREATE INDEX IF NOT EXISTS idx_run_message ON ai_run (message_id)`,
				}
				for _, stmt := range stmts {
					if err := tx.Exec(stmt).Error; err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			Version: 4,
			Name:    "conversation_soft_delete",
			Up: func(tx *gorm.DB) error {
				// 删除会话改为软删除，避免误删不可恢复。AutoMigrate 只会加列。
				if err := tx.AutoMigrate(&convmod.Conversation{}); err != nil {
					return err
				}
				return tx.Exec(
					`CREATE INDEX IF NOT EXISTS idx_conv_deleted ON ai_conversation (workspace_id, deleted_at)`,
				).Error
			},
		},
		{
			Version: 5,
			Name:    "backfill_model_config_model_id",
			Up: func(tx *gorm.DB) error {
				// 早期创建的配置可能没写 model_id：那样它拿不到上下文窗口与单价，
				// 改价也对这个配置无效（只能走价目表兜底）。按 provider + code 补上。
				return tx.Exec(`
					UPDATE ai_model_config
					SET model_id = (
						SELECT m.id FROM ai_model m
						WHERE m.provider_id = ai_model_config.provider_id
						  AND m.model_code = ai_model_config.model_code
						LIMIT 1
					)
					WHERE (model_id IS NULL OR model_id = '')
					  AND EXISTS (
						SELECT 1 FROM ai_model m
						WHERE m.provider_id = ai_model_config.provider_id
						  AND m.model_code = ai_model_config.model_code
					  )
				`).Error
			},
		},
		{
			Version: 6,
			Name:    "message_review_and_bot_require_review",
			Up: func(tx *gorm.DB) error {
				// 审核维度与生成状态分开：执行完成不等于内容被采纳。
				if err := tx.AutoMigrate(&convmod.Message{}, &botmod.Bot{}); err != nil {
					return err
				}
				stmts := []string{
					`CREATE INDEX IF NOT EXISTS idx_msg_review ON ai_message (review_status, role)`,
				}
				for _, stmt := range stmts {
					if err := tx.Exec(stmt).Error; err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			Version: 7,
			Name:    "bot_hard_delete_cleanup",
			Up: func(tx *gorm.DB) error {
				// Bot 改为硬删除后，模型上不再有 DeletedAt 字段，
				// 历史遗留的「已软删」行会重新出现在查询里。
				// 这些行本来就已经看不见、也恢复不了，直接清掉更诚实。
				//
				// 但新建的库根本没有这一列（AutoMigrate 不再创建它），
				// 所以必须先判断列是否存在，否则迁移会在全新库上失败。
				if !tx.Migrator().HasColumn("ai_bot", "deleted_at") {
					return nil
				}
				return tx.Exec("DELETE FROM ai_bot WHERE deleted_at IS NOT NULL").Error
			},
		},
		{
			Version: 8,
			Name:    "message_review_note",
			Up: func(tx *gorm.DB) error {
				// 驳回原因：只加列，幂等。
				return tx.AutoMigrate(&convmod.Message{})
			},
		},
		{
			Version: 9,
			Name:    "skill_kinds_and_bot_binding",
			Up: func(tx *gorm.DB) error {
				// Skill 从「目录」变成「可注入指令 / 可暴露工具」的单元，
				// 并允许绑定到具体 Bot。
				if err := tx.AutoMigrate(&skillmod.Skill{}, &skillmod.BotSkill{}); err != nil {
					return err
				}
				return tx.Exec(
					`CREATE INDEX IF NOT EXISTS idx_bot_skill_bot ON ai_bot_skill (bot_id)`,
				).Error
			},
		},
		{
			Version: 10,
			Name:    "skill_workspace_isolation",
			Up: func(tx *gorm.DB) error {
				// Skill 从「全局目录」变成「用户自己写的能力单元」，必须按工作空间隔离。
				// 历史库里的 Skill 没有 workspace_id：先补列，再回填到默认空间。
				//
				// 注意：ai_bot_skill 也要一起 AutoMigrate。
				// 它的 schema 在版本 9 时就被冻结了，只迁 ai_skill 会让绑定写入
				// 直接 500（table ai_bot_skill has no column named ...）。
				if err := tx.AutoMigrate(&skillmod.Skill{}, &skillmod.BotSkill{}); err != nil {
					return err
				}
				// 内置 Skill 标记：可改不可删。
				names := make([]string, 0, len(skillmod.Builtins()))
				for _, tpl := range skillmod.Builtins() {
					names = append(names, tpl.Name)
				}
				if err := tx.Model(&skillmod.Skill{}).
					Where("name IN ?", names).
					Update("builtin", true).Error; err != nil {
					return err
				}
				if err := tx.Exec(
					`UPDATE ai_skill SET workspace_id = ? WHERE workspace_id IS NULL OR workspace_id = ''`,
					DefaultWSID,
				).Error; err != nil {
					return err
				}
				return tx.Exec(
					`CREATE INDEX IF NOT EXISTS idx_skill_ws ON ai_skill (workspace_id)`,
				).Error
			},
		},
		{
			Version: 11,
			Name:    "bot_revisions",
			Up: func(tx *gorm.DB) error {
				// Bot 版本历史：改坏了要能退回去。
				//
				// 注意：必须同时 AutoMigrate ai_bot_revision 与 ai_bot。
				// 只建新表而不管 ai_bot 的话，将来给 ai_bot 加字段时
				// 线上表会缺列——与上一轮 ai_bot_skill 缺列是同一类问题。
				if err := tx.AutoMigrate(&botmod.Bot{}, &botmod.Revision{}); err != nil {
					return err
				}
				stmts := []string{
					`CREATE INDEX IF NOT EXISTS idx_bot_revision_bot ON ai_bot_revision (bot_id, version DESC)`,
					`CREATE INDEX IF NOT EXISTS idx_bot_revision_ws ON ai_bot_revision (workspace_id)`,
				}
				for _, stmt := range stmts {
					if err := tx.Exec(stmt).Error; err != nil {
						return err
					}
				}
				// 回填：给每个已有 Bot 拍一张「当前状态」的版本。
				//
				// 不拍的话，旧 Bot 的版本历史是空的，
				// 用户第一次点「回滚」会发现「没有可回滚的版本」。
				var bots []botmod.Bot
				if err := tx.Find(&bots).Error; err != nil {
					return err
				}
				for i := range bots {
					if err := seedRevision(tx, &bots[i]); err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			Version: 12,
			Name:    "skill_soft_delete",
			Up: func(tx *gorm.DB) error {
				// Skill 回收站：删错了能找回。
				//
				// 与会话的软删除同一套路：Gorm 自动把带 deleted_at 的行
				// 从普通查询里过滤掉，所以加列即可，不需要改查询代码。
				//
				// 注意：必须同时 AutoMigrate ai_skill。
				// 只建索引而不管 ai_skill 的话，将来给 ai_skill 加字段时
				// 线上表会缺列——与上一轮 ai_bot_skill 缺列是同一类问题。
				if err := tx.AutoMigrate(&skillmod.Skill{}); err != nil {
					return err
				}
				return tx.Exec(
					`CREATE INDEX IF NOT EXISTS idx_skill_deleted ON ai_skill (workspace_id, deleted_at)`,
				).Error
			},
		},
		{
			Version: 13,
			Name:    "attachments",
			Up: func(tx *gorm.DB) error {
				// 附件元数据。文件本体在磁盘上，这里只存索引信息。
				//
				// 为什么不把图片塞进 ai_message_part.content：
				// 消息表是列表查询的热路径，几百 KB 的二进制会让它明显变慢。
				//
				// 同时 AutoMigrate ai_message_part：附件要通过
				// part_type=image + metadata 关联到消息上。
				if err := tx.AutoMigrate(&attachmentmod.Attachment{}, &convmod.MessagePart{}); err != nil {
					return err
				}
				stmts := []string{
					`CREATE INDEX IF NOT EXISTS idx_attachment_ws ON ai_attachment (workspace_id, created_at)`,
					// 按 sha256 查：将来做「同一张图只存一份」时用得上。
					`CREATE INDEX IF NOT EXISTS idx_attachment_sha ON ai_attachment (sha256)`,
				}
				for _, stmt := range stmts {
					if err := tx.Exec(stmt).Error; err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			Version: 14,
			Name:    "attachment_resize_columns",
			Up: func(tx *gorm.DB) error {
				// 服务端缩放需要记录「有没有缩过」与「原始尺寸」。
				//
				// AutoMigrate 只加列，幂等；老数据的 resized 默认 false、
				// 原始尺寸默认 0（前端在 0 时退回显示 width/height）。
				return tx.AutoMigrate(&attachmentmod.Attachment{})
			},
		},
		{
			Version: 15,
			Name:    "demo_model_vision",
			Up: func(tx *gorm.DB) error {
				// 演示模型要标上 vision。
				//
				// 原因：上一轮加了「带图消息必须用支持视觉的模型」的校验。
				// 演示模型的 capabilities 只有 "streaming" → 开箱即用的演示
				// 一旦发图就会被拦下，等于把唯一的图片验证路径堵死了。
				// 而 mock provider 确实会回应「[收到 N 张图片]」，标 vision 是诚实的。
				//
				// 只改那一行，不碰用户自己配的模型。
				return tx.Exec(
					`UPDATE ai_model SET capabilities = 'streaming,vision'
					  WHERE model_code = 'mailang-demo' AND capabilities = 'streaming'`,
				).Error
			},
		},
		{
			Version: 16,
			Name:    "sort_indexes_for_hot_paths",
			Up: func(tx *gorm.DB) error {
				// 三个热路径的排序表达式把索引废掉了：
				//
				//   ai_bot        ORDER BY updated_at DESC
				//   ai_conversation ORDER BY pinned DESC, COALESCE(last_message_at, created_at) DESC
				//   sys_user      ORDER BY created_at ASC, id ASC
				//
				// 实测它们的 EXPLAIN QUERY PLAN 全部带
				// "USE TEMP B-TREE FOR ORDER BY"——即**排序全靠临时 B 树**，
				// 复杂度 O(N log N)，数据量越大越慢。
				//
				// 索引实测（同一台机器、同一份数据）：
				//   bot 列表     0.252 ms → 0.054 ms（4.7×）
				//   会话列表     0.141 ms → 0.034 ms（4.1×）
				//   sys_user     SCAN    → SEARCH
				//
				// 为什么 ai_conversation 用表达式索引而不是「写入时保证非空」：
				// COALESCE(last_message_at, created_at) 是**读侧语义**，
				// 改写侧语义（新会话还没消息时 last_message_at 为空）会牵连
				// 创建、触达、回填三处逻辑。表达式索引保持读写语义完全一致，
				// 且对 SQLite 与 PostgreSQL 都成立（PG 同样支持表达式索引）。
				//
				// 注意：ai_conversation 的索引带 deleted_at —— 会话是软删除，
				// Gorm 的查询一定带 `deleted_at IS NULL`，把它放进索引前缀
				// 才能让查询同时命中过滤与排序两段。
				stmts := []string{
					`CREATE INDEX IF NOT EXISTS idx_bot_ws_updated ON ai_bot (workspace_id, updated_at DESC)`,
					`CREATE INDEX IF NOT EXISTS idx_conv_ws_sort ON ai_conversation (workspace_id, deleted_at, pinned DESC, COALESCE(last_message_at, created_at) DESC)`,
					`CREATE INDEX IF NOT EXISTS idx_user_created ON sys_user (created_at, id)`,
				}
				for _, stmt := range stmts {
					if err := tx.Exec(stmt).Error; err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			Version: 17,
			Name:    "cursor_indexes_for_pagination",
			Up: func(tx *gorm.DB) error {
				// 游标分页需要的索引：**排序键 + 唯一的 tiebreaker**。
				//
				// 为什么必须有 tiebreaker：排序键不唯一时，游标边界是模糊的。
				// 两条同键的行可能被分到两页里，或都漏掉。
				// `id` 是唯一且单调的，所以 (排序键, id) 构成确定的顺序。
				//
				// 为什么必须重建索引（而不是新建）：版本 16 的索引**没有 id**，
				// 实测那样的索引会让排序的右半段退化成临时 B 树：
				//
				//   索引 (ws, updated_at DESC)         → USE TEMP B-TREE FOR RIGHT PART OF ORDER BY
				//   索引 (ws, updated_at DESC, id DESC) → 覆盖索引，全程无临时 B 树
				//
				// 所以这里 DROP 旧的、建新的。DROP 与 CREATE 在同一事务里，
				// 中途失败会整体回滚，不会留下「有索引但不对」的中间状态。
				stmts := []string{
					`DROP INDEX IF EXISTS idx_bot_ws_updated`,
					`CREATE INDEX IF NOT EXISTS idx_bot_ws_updated ON ai_bot (workspace_id, updated_at DESC, id DESC)`,

					`DROP INDEX IF EXISTS idx_conv_ws_sort`,
					`CREATE INDEX IF NOT EXISTS idx_conv_ws_sort ON ai_conversation (workspace_id, deleted_at, pinned DESC, COALESCE(last_message_at, created_at) DESC, id DESC)`,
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

// seedRevision 给一个 Bot 补一张初始版本快照（版本 1）。
func seedRevision(tx *gorm.DB, b *botmod.Bot) error {
	var n int64
	if err := tx.Model(&botmod.Revision{}).Where("bot_id = ?", b.ID).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	// 绑定也要进快照，否则回滚后提示词退回去了、技能却留着。
	var skillIDs []string
	if err := tx.Model(&skillmod.BotSkill{}).
		Where("bot_id = ? AND enabled = ?", b.ID, true).
		Pluck("skill_id", &skillIDs).Error; err != nil {
		return err
	}
	snap := botmod.Snapshot{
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
		SkillIDs:           skillIDs,
	}
	if snap.SkillIDs == nil {
		snap.SkillIDs = []string{}
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	row := &botmod.Revision{
		ID:          uuid.NewString(),
		BotID:       b.ID,
		WorkspaceID: b.WorkspaceID,
		Version:     1,
		Payload:     string(raw),
		Summary:     "历史版本（升级前）",
		CreatedAt:   time.Now().UTC(),
	}
	return tx.Create(row).Error
}

// splitTags 把 CSV 标签拆成切片（供回填快照用）。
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
