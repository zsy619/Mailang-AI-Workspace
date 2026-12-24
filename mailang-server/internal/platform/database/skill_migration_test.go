package database

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	skillmod "github.com/mailang/mailang-server/internal/modules/skill"
)

// 老库里的 ai_skill 没有 workspace_id（迁移 10 之前）。
//
// 升级后必须：补上列、把已有行回填到默认空间、标记内置 Skill。
// 漏掉任何一步，旧库升级后用户会看到「自己的 Skill 全没了」。
func TestMigrationBackfillsSkillWorkspace(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/skill_ws.db")

	// 造一个「迁移前」的状态：表在，但没有 workspace_id 列。
	if err := db.Exec(`CREATE TABLE ai_skill (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		description TEXT,
		icon TEXT,
		category TEXT,
		kind TEXT DEFAULT 'prompt',
		instruction TEXT,
		tool_name TEXT,
		enabled NUMERIC DEFAULT 1,
		builtin NUMERIC DEFAULT 0,
		created_at DATETIME,
		updated_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create legacy ai_skill: %v", err)
	}
	legacyID := uuid.NewString()
	if err := db.Exec(
		`INSERT INTO ai_skill (id, name, description, kind, instruction, enabled) VALUES (?, ?, ?, ?, ?, 1)`,
		legacyID, "代码分析", "旧库里的 Skill", "prompt", "旧指令",
	).Error; err != nil {
		t.Fatalf("insert legacy skill: %v", err)
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var row skillmod.Skill
	if err := db.First(&row, "id = ?", legacyID).Error; err != nil {
		t.Fatalf("reload skill: %v", err)
	}
	if row.WorkspaceID != DefaultWSID {
		t.Fatalf("workspace_id = %q, want %q", row.WorkspaceID, DefaultWSID)
	}
	if !row.Builtin {
		t.Fatal("builtin flag must be backfilled")
	}
	if row.Instruction != "旧指令" {
		t.Fatalf("instruction was overwritten: %q", row.Instruction)
	}
}

// 新建的库（没有历史行）也必须跑通迁移 10。
func TestMigrationAddsSkillWorkspaceToFreshDB(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/skill_fresh.db")
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !db.Migrator().HasColumn(&skillmod.Skill{}, "workspace_id") {
		t.Fatal("workspace_id column missing on fresh db")
	}
	var names []string
	if err := db.Raw(`SELECT name FROM sqlite_master WHERE type='index' AND name='idx_skill_ws'`).Scan(&names).Error; err != nil {
		t.Fatalf("check index: %v", err)
	}
	if len(names) == 0 {
		t.Fatal("idx_skill_ws index missing")
	}
}

// 迁移后的 Skill 必须能被 skill 服务按工作空间过滤。
func TestMigratedSkillsAreVisibleInDefaultWorkspace(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/skill_visible.db")
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&skillmod.Skill{
		ID: uuid.NewString(), WorkspaceID: DefaultWSID, Name: "可见",
		Kind: skillmod.KindPrompt, Instruction: "x", Enabled: true,
	}).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := db.Create(&skillmod.Skill{
		ID: uuid.NewString(), WorkspaceID: "other-ws", Name: "不可见",
		Kind: skillmod.KindPrompt, Instruction: "x", Enabled: true,
	}).Error; err != nil {
		t.Fatalf("create other: %v", err)
	}

	svc := skillmod.NewService(db)
	items, err := svc.List(context.Background(), DefaultWSID)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 1 || items[0].Name != "可见" {
		t.Fatalf("items = %+v", items)
	}
}

// 回归：结构体加了字段，但迁移没跟上时，线上会报
// 「table ai_bot_skill has no column named builtin」。
// 而迁移 10 只 AutoMigrate 了 ai_skill。线上库当时已经是版本 9，
// 所以 ai_bot_skill 的 schema 被冻结在「没有 builtin」的状态，
// 绑定写入直接 500。
//
// 单测用 AutoMigrate 建的库永远跟得上结构体，抳不出这个问题；
// 必须造一个「schema 已被版本 9 冻结」的库，再跑迁移 10。
func TestMigrateKeepsFrozenSchemaWritable(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/skill_frozen.db")

	// 模拟线上真实状态：版本 1–9 已应用，ai_bot_skill 的表结构
	// 就是那时候的样子（没有 builtin 列）。
	if err := db.AutoMigrate(&SchemaMigration{}); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for _, m := range migrations() {
		if m.Version > 9 {
			continue
		}
		if err := m.Up(db); err != nil {
			t.Fatalf("apply v%d: %v", m.Version, err)
		}
		if err := db.Create(&SchemaMigration{Version: m.Version, Name: m.Name}).Error; err != nil {
			t.Fatalf("seed version %d: %v", m.Version, err)
		}
	}
	if err := db.Exec(`DROP TABLE ai_bot_skill`).Error; err != nil {
		t.Fatalf("drop ai_bot_skill: %v", err)
	}
	if err := db.Exec(`CREATE TABLE ai_bot_skill (
		id varchar(36) PRIMARY KEY,
		bot_id varchar(36),
		skill_id varchar(36),
		enabled numeric DEFAULT true,
		created_at datetime
	)`).Error; err != nil {
		t.Fatalf("create frozen ai_bot_skill: %v", err)
	}

	// 升级到最新版本。
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// 写入路径必须不报错。
	skillID := uuid.NewString()
	if err := db.Create(&skillmod.Skill{
		ID: skillID, WorkspaceID: DefaultWSID, Name: "写入验证",
		Kind: skillmod.KindPrompt, Instruction: "x", Enabled: true,
	}).Error; err != nil {
		t.Fatalf("insert skill: %v", err)
	}
	if err := db.Create(&skillmod.BotSkill{
		ID: uuid.NewString(), BotID: uuid.NewString(), SkillID: skillID, Enabled: true,
	}).Error; err != nil {
		t.Fatalf("insert bot_skill: %v", err)
	}
}

var _ = gorm.ErrRecordNotFound

// 迁移 11 必须给已有 Bot 回填一个初始版本，
// 否则老 Bot 升级后版本历史是空的，用户第一次点「回滚」会发现没有可回滚的版本。
func TestMigrationBackfillsBotRevisions(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/bot_rev.db")

	// 造一个「版本 10 之后」的状态：有 Bot，但还没有版本表。
	if err := db.AutoMigrate(&SchemaMigration{}); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for _, m := range migrations() {
		if m.Version > 10 {
			continue
		}
		if err := m.Up(db); err != nil {
			t.Fatalf("apply v%d: %v", m.Version, err)
		}
		if err := db.Create(&SchemaMigration{Version: m.Version, Name: m.Name}).Error; err != nil {
			t.Fatalf("seed version %d: %v", m.Version, err)
		}
	}
	botID := uuid.NewString()
	if err := db.Create(&botmod.Bot{
		ID: botID, WorkspaceID: DefaultWSID, Name: "老 Bot",
		SystemPrompt: "老提示词", Temperature: 0.7, MaxTokens: 4096, Tags: "a,b",
	}).Error; err != nil {
		t.Fatalf("insert bot: %v", err)
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var rows []botmod.Revision
	if err := db.Where("bot_id = ?", botID).Find(&rows).Error; err != nil {
		t.Fatalf("load revisions: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("revisions = %d, want 1", len(rows))
	}
	if rows[0].Version != 1 {
		t.Fatalf("version = %d, want 1", rows[0].Version)
	}
	if rows[0].WorkspaceID != DefaultWSID {
		t.Fatalf("workspace = %q", rows[0].WorkspaceID)
	}
	detail, err := botmod.NewService(db, nil, nil).GetRevision(context.Background(), DefaultWSID, botID, 1)
	if err != nil {
		t.Fatalf("GetRevision: %v", err)
	}
	if detail.Payload.Name != "老 Bot" {
		t.Fatalf("name = %q", detail.Payload.Name)
	}
	if detail.Payload.SystemPrompt != "老提示词" {
		t.Fatalf("prompt = %q", detail.Payload.SystemPrompt)
	}
	if len(detail.Payload.Tags) != 2 {
		t.Fatalf("tags = %v", detail.Payload.Tags)
	}
}

// 迁移 11 必须幂等：重复执行不会给同一个 Bot 拍多张初始版本。
func TestMigrationBackfillIsIdempotent(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/bot_rev_idem.db")
	if err := db.AutoMigrate(&SchemaMigration{}); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for _, m := range migrations() {
		if m.Version > 10 {
			continue
		}
		if err := m.Up(db); err != nil {
			t.Fatalf("apply v%d: %v", m.Version, err)
		}
		if err := db.Create(&SchemaMigration{Version: m.Version, Name: m.Name}).Error; err != nil {
			t.Fatalf("seed version %d: %v", m.Version, err)
		}
	}
	botID := uuid.NewString()
	if err := db.Create(&botmod.Bot{
		ID: botID, WorkspaceID: DefaultWSID, Name: "老 Bot", Temperature: 0.7, MaxTokens: 4096,
	}).Error; err != nil {
		t.Fatalf("insert bot: %v", err)
	}

	// 直接跑两次迁移 11 的 Up。
	for _, m := range migrations() {
		if m.Version != 11 {
			continue
		}
		for i := 0; i < 2; i++ {
			if err := m.Up(db); err != nil {
				t.Fatalf("apply v11 (round %d): %v", i, err)
			}
		}
	}
	var n int64
	if err := db.Model(&botmod.Revision{}).Where("bot_id = ?", botID).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Fatalf("revisions = %d, want 1 (backfill must be idempotent)", n)
	}
}
