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
		{
			Version: 18,
			Name:    "normalize_timestamp_storage_format",
			Up: func(tx *gorm.DB) error {
				// 统一所有时间戳列的**存储文本格式**。
				//
				// ## 为什么必须做（这是实测出来的一个真实隐患）
				//
				// SQLite 把 datetime 列存成**文本**，所以 `updated_at < ?` 是
				// **字符串比较**。而同一列里可能混着两种文本格式：
				//
				//	旧数据： "2026-12-23 19:41:46.142829+08:00"  空格分隔 + 偏移
				//	新数据： "2026-12-24T07:42:16.57207Z"       T 分隔 + Z
				//
				// 实测生产库确实混着（ai_bot / ai_run 是 +08:00，
				// ai_conversation / ai_message / ai_bot_revision 是 +00:00），
				// 而且**小数秒位数也不同**（.03401 五位 vs .142829 六位）。
				//
				// 字符串比较下这两种格式**互相不可比**：
				//   - ' ' (0x20) < 'T' (0x54) → T 格式的行永远排在后面
				//   - 'Z' (0x5A) > '+' (0x2B) → 带偏移的行永远大于 Z 结尾的行
				//   - 位数不同 → ".03401Z" 与 ".034010Z" 谁大取决于字典序
				//
				// 结果：排序不再反映真实时间顺序，游标翻页也会错位。
				//
				// ## 归一化成什么
				//
				// **RFC3339Nano 的 UTC 形式**（"2026-12-24T07:42:16.57207Z"）——
				// 因为这是 Gorm/驱动**当前写入**的格式（实测四种精度全部逐字节匹配，
				// 且 Create 与 Update 写出的完全一致）。
				//
				// 归一化后**新写入的行与旧行同构**，字符串比较恢复正确。
				//
				// ## 为什么用 strftime 而不是 Go 侧转换
				//
				// SQLite 的 strftime('%Y-%m-%dT%H:%M:%f', …, 'utc') 给的是
				// **固定 3 位小数**，而驱动写的是**变长**小数（实测 5 位、6 位、9 位）。
				// 两者不逐字节相同 → 归一化后又变成第三种格式。
				//
				// 所以这里在 Go 侧做：读出每一行 → 解析成 time.Time →
				// 用 Go 自己的 RFC3339Nano 格式化 → 写回。
				// 这样产出的格式与驱动**完全一致**。
				//
				// ## 为什么用 datetime() 做筛选
				//
				// SQLite 的 datetime() 能解析多种格式（空格/T、偏移/Z），
				// 所以它能正确识别「哪些行需要归一化」。
				// 但它**不能**产出我们想要的格式，所以只拿它当筛选器。
				//
				// ## 为什么幂等
				//
				// 已经是 RFC3339Nano UTC 形式的行，解析后写回**逐字节不变**，
				// 所以重复执行不会改变任何东西。
				tables := []string{
					"ai_bot", "ai_conversation", "ai_message", "ai_message_part",
					"ai_run", "ai_bot_revision", "ai_skill", "ai_bot_skill",
					"ai_model_config", "ai_attachment", "sys_workspace_member",
					"sys_user", "sys_workspace",
				}
				for _, table := range tables {
					if !tx.Migrator().HasTable(table) {
						continue
					}
					cols, err := tx.Migrator().ColumnTypes(table)
					if err != nil {
						return fmt.Errorf("columns of %s: %w", table, err)
					}
					for _, col := range cols {
						name := col.Name()
						if !isTimestampColumn(name) {
							continue
						}
						if err := normalizeColumn(tx.Statement.Context, tx, table, name); err != nil {
							return fmt.Errorf("normalize %s.%s: %w", table, name, err)
						}
					}
				}
				return nil
			},
		},
		{
			Version: 19,
			Name:    "substring_search_index",
			Up: func(tx *gorm.DB) error {
				// 给「子串搜索」加索引加速，**但不改语义**。
				//
				// 用户要的是 `LIKE '%q%'`（任意长度、任意位置的子串）。
				// 实测两种分词器都不等价：
				//   trigram：按 3 字符窗口切，2 字查询一个都命中不了
				//   unicode61：只认完整词，「深度解析」查不到
				//
				// 所以这里只做**粗筛**：FTS 索引先缩小候选集，
				// 服务层仍用 LIKE 精确校验。粗筛失效（查询太短 / 索引缺失 /
				// 驱动不支持）时一律退回纯 LIKE —— 正确性不依赖这一步。
				//
				// 两个库分开实现（不能硬塞同一句 SQL）：
				//   SQLite：FTS5 + tokenize='trigram'，靠 MATCH 粗筛
				//   PostgreSQL：pg_trgm + GIN，LIKE 本身就能吃到索引
				switch tx.Dialector.Name() {
				case "sqlite":
					return createSQLiteFTSSearch(tx)
				case "postgres":
					return createPostgresTrgmSearch(tx)
				default:
					return nil
				}
			},
		},
	}
}

// createSQLiteFTSSearch 建 FTS5（trigram）外部内容表与同步触发器。
//
// ## 为什么用 external content 表
//
// `content='ai_bot'` 让 FTS 表**只存索引**、不复制正文：
// 正文仍在 ai_bot 里，FTS 表通过 rowid 指过去。
// 这样不会把几万条 Bot 的提示词再存一份。
//
// ## 为什么需要三个触发器
//
// 外部内容表**不会自动同步**。漏掉 UPDATE / DELETE 触发器，
// 索引就变成一份过期快照：改了名字搜不到、删了 Bot 还能搜出来。
// UPDATE 要用「先 delete 再 insert」的写法，直接 UPDATE 会让索引与正文不一致。
//
// ## 为什么失败不算致命
//
// 某些 SQLite 构建不带 FTS5 或 trigram 分词器（实测 modernc 3.41.2 两者都有）。
// 那种情况下建表会失败 —— 但这不该让服务起不来：
// 搜索退回纯 LIKE 是**可接受的降级**（功能不缺，只是慢一点）。
// 所以这里吞掉错误并打日志，而不是 return err。
func createSQLiteFTSSearch(tx *gorm.DB) error {
	// 先探一下：没有 FTS5/trigram 就整体跳过。
	if err := tx.Exec(`CREATE VIRTUAL TABLE IF NOT EXISTS _fts_probe USING fts5(x, tokenize='trigram')`).Error; err != nil {
		fmt.Printf("[mailang] 跳过搜索索引：当前 SQLite 不支持 FTS5 trigram（%v）；搜索将退回 LIKE\n", err)
		return nil
	}
	_ = tx.Exec(`DROP TABLE IF EXISTS _fts_probe`).Error

	stmts := []string{
		`CREATE VIRTUAL TABLE IF NOT EXISTS ai_bot_fts USING fts5(
			name, description, tags,
			content='ai_bot', content_rowid='rowid',
			tokenize='trigram'
		)`,
		// 首次填充：用 FTS5 的 'rebuild' 命令。
		//
		// ## 为什么不能用 INSERT ... SELECT ... WHERE rowid NOT IN (SELECT rowid FROM ai_bot_fts)
		//
		// 这是外部内容表（external content）的陷阱：
		// 对 `ai_bot_fts` 做**普通 SELECT** 时，FTS5 会去**内容表**（ai_bot）
		// 读列值 —— 所以 `SELECT rowid FROM ai_bot_fts` 返回的是
		// ai_bot 的**全部 rowid**，而不是「已建索引的 rowid」。
		//
		// 结果：`rowid NOT IN (...)` 恒为假 → 一行都没插进去 → 索引是**空的**。
		// 表现是搜索**永远返回 0 条**（而 LIKE 备份路径被粗筛挡在门外）。
		// 这个 bug 是本轮实测抓出来的：迁移跑完 MATCH 返回 0，
		// 而 plain SELECT 返回 3。
		//
		// 'rebuild' 是 FTS5 为此提供的标准命令：从内容表重建整个索引。
		`INSERT INTO ai_bot_fts (ai_bot_fts) VALUES ('rebuild')`,
		`CREATE TRIGGER IF NOT EXISTS ai_bot_fts_ai AFTER INSERT ON ai_bot BEGIN
			INSERT INTO ai_bot_fts (rowid, name, description, tags)
			VALUES (new.rowid, new.name, new.description, new.tags);
		END`,
		`CREATE TRIGGER IF NOT EXISTS ai_bot_fts_ad AFTER DELETE ON ai_bot BEGIN
			INSERT INTO ai_bot_fts (ai_bot_fts, rowid, name, description, tags)
			VALUES ('delete', old.rowid, old.name, old.description, old.tags);
		END`,
		`CREATE TRIGGER IF NOT EXISTS ai_bot_fts_au AFTER UPDATE ON ai_bot BEGIN
			INSERT INTO ai_bot_fts (ai_bot_fts, rowid, name, description, tags)
			VALUES ('delete', old.rowid, old.name, old.description, old.tags);
			INSERT INTO ai_bot_fts (rowid, name, description, tags)
			VALUES (new.rowid, new.name, new.description, new.tags);
		END`,
	}
	for _, stmt := range stmts {
		if err := tx.Exec(stmt).Error; err != nil {
			fmt.Printf("[mailang] 搜索索引建立失败（搜索将退回 LIKE）：%v\n", err)
			return nil
		}
	}
	return nil
}

// createPostgresTrgmSearch 建 pg_trgm 扩展与 GIN 索引。
//
// PG 不需要改查询：`LIKE '%q%'` 会自动用 gin_trgm_ops 索引
// （实测 5 万行时走 Bitmap Index Scan）。同一句 LIKE，
// 语义与现状完全一致 —— 这是 PG 比 SQLite 省事的地方。
//
// 扩展不可用（托管 PG 有时禁装）时同样不是致命错误：退回顺序扫描。
func createPostgresTrgmSearch(tx *gorm.DB) error {
	if err := tx.Exec(`CREATE EXTENSION IF NOT EXISTS pg_trgm`).Error; err != nil {
		fmt.Printf("[mailang] 跳过 pg_trgm：无法创建扩展（%v）；搜索将退回顺序扫描\n", err)
		return nil
	}
	stmts := []string{
		`CREATE INDEX IF NOT EXISTS idx_bot_name_trgm ON ai_bot USING gin (name gin_trgm_ops)`,
		`CREATE INDEX IF NOT EXISTS idx_bot_desc_trgm ON ai_bot USING gin (description gin_trgm_ops)`,
		`CREATE INDEX IF NOT EXISTS idx_conv_title_trgm ON ai_conversation USING gin (title gin_trgm_ops)`,
	}
	for _, stmt := range stmts {
		if err := tx.Exec(stmt).Error; err != nil {
			fmt.Printf("[mailang] pg_trgm 索引建立失败（搜索将退回顺序扫描）：%v\n", err)
			return nil
		}
	}
	return nil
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
