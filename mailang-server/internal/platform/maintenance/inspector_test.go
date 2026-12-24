package maintenance

import (
	"context"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// orphanDB 建一张最小可用的库：巡检只看表结构与关联列。
func orphanDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/orphan.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	stmts := []string{
		`CREATE TABLE sys_workspace (id TEXT PRIMARY KEY, name TEXT)`,
		`CREATE TABLE sys_workspace_member (id TEXT PRIMARY KEY, workspace_id TEXT, user_id TEXT, role TEXT)`,
		`CREATE TABLE ai_bot (id TEXT PRIMARY KEY, workspace_id TEXT, name TEXT)`,
		`CREATE TABLE ai_conversation (id TEXT PRIMARY KEY, workspace_id TEXT, bot_id TEXT, title TEXT)`,
		`CREATE TABLE ai_message (id TEXT PRIMARY KEY, conversation_id TEXT, role TEXT, status TEXT)`,
		`CREATE TABLE ai_message_part (id TEXT PRIMARY KEY, message_id TEXT, content TEXT)`,
		`CREATE TABLE ai_run (id TEXT PRIMARY KEY, conversation_id TEXT, status TEXT)`,
		`CREATE TABLE ai_skill (id TEXT PRIMARY KEY, workspace_id TEXT, name TEXT)`,
		`CREATE TABLE ai_bot_skill (id TEXT PRIMARY KEY, bot_id TEXT, skill_id TEXT, enabled INTEGER)`,
		`CREATE TABLE ai_bot_revision (id TEXT PRIMARY KEY, bot_id TEXT, workspace_id TEXT, version INTEGER)`,
		`CREATE TABLE ai_model_config (id TEXT PRIMARY KEY, workspace_id TEXT, model_code TEXT)`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec %s: %v", stmt, err)
		}
	}
	return db
}

func exec(t *testing.T, db *gorm.DB, stmt string, args ...any) {
	t.Helper()
	if err := db.Exec(stmt, args...).Error; err != nil {
		t.Fatalf("exec %s: %v", stmt, err)
	}
}

// 干净的库：巡检必须报 clean。
func TestInspectorReportsCleanDatabase(t *testing.T) {
	db := orphanDB(t)
	ctx := context.Background()

	ws := uuid.NewString()
	bot := uuid.NewString()
	conv := uuid.NewString()
	msg := uuid.NewString()
	skill := uuid.NewString()

	exec(t, db, `INSERT INTO sys_workspace (id, name) VALUES (?, '空间')`, ws)
	exec(t, db, `INSERT INTO ai_bot (id, workspace_id, name) VALUES (?, ?, 'Bot')`, bot, ws)
	exec(t, db, `INSERT INTO ai_conversation (id, workspace_id, bot_id, title) VALUES (?, ?, ?, '会话')`, conv, ws, bot)
	exec(t, db, `INSERT INTO ai_message (id, conversation_id, role, status) VALUES (?, ?, 'user', 'completed')`, msg, conv)
	exec(t, db, `INSERT INTO ai_message_part (id, message_id, content) VALUES (?, ?, '内容')`, uuid.NewString(), msg)
	exec(t, db, `INSERT INTO ai_run (id, conversation_id, status) VALUES (?, ?, 'completed')`, uuid.NewString(), conv)
	exec(t, db, `INSERT INTO ai_skill (id, workspace_id, name) VALUES (?, ?, 'Skill')`, skill, ws)
	exec(t, db, `INSERT INTO ai_bot_skill (id, bot_id, skill_id, enabled) VALUES (?, ?, ?, 1)`, uuid.NewString(), bot, skill)
	exec(t, db, `INSERT INTO ai_bot_revision (id, bot_id, workspace_id, version) VALUES (?, ?, ?, 1)`, uuid.NewString(), bot, ws)
	exec(t, db, `INSERT INTO ai_model_config (id, workspace_id, model_code) VALUES (?, ?, 'gpt-4o')`, uuid.NewString(), ws)

	report, err := NewInspector(db).Inspect(ctx)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if !report.Clean {
		t.Fatalf("expected clean, got %+v", report.Items)
	}
	if report.Total != 0 {
		t.Fatalf("total = %d, want 0", report.Total)
	}
}

// 每一种孤儿行都必须被抓到。
func TestInspectorDetectsEveryOrphanKind(t *testing.T) {
	db := orphanDB(t)
	ctx := context.Background()

	ws := uuid.NewString()
	bot := uuid.NewString()
	conv := uuid.NewString()
	msg := uuid.NewString()
	skill := uuid.NewString()

	exec(t, db, `INSERT INTO sys_workspace (id, name) VALUES (?, '空间')`, ws)
	exec(t, db, `INSERT INTO ai_bot (id, workspace_id, name) VALUES (?, ?, 'Bot')`, bot, ws)
	exec(t, db, `INSERT INTO ai_conversation (id, workspace_id, bot_id, title) VALUES (?, ?, ?, '会话')`, conv, ws, bot)
	exec(t, db, `INSERT INTO ai_message (id, conversation_id, role, status) VALUES (?, ?, 'user', 'completed')`, msg, conv)
	exec(t, db, `INSERT INTO ai_skill (id, workspace_id, name) VALUES (?, ?, 'Skill')`, skill, ws)

	// 逐类制造孤儿。
	exec(t, db, `INSERT INTO ai_bot (id, workspace_id, name) VALUES (?, 'gone-ws', '孤儿Bot')`, uuid.NewString())
	exec(t, db, `INSERT INTO ai_conversation (id, workspace_id, bot_id, title) VALUES (?, 'gone-ws', ?, '孤儿会话')`, uuid.NewString(), bot)
	exec(t, db, `INSERT INTO ai_conversation (id, workspace_id, bot_id, title) VALUES (?, ?, 'gone-bot', '孤儿会话2')`, uuid.NewString(), ws)
	exec(t, db, `INSERT INTO ai_message (id, conversation_id, role, status) VALUES (?, 'gone-conv', 'user', 'completed')`, uuid.NewString())
	exec(t, db, `INSERT INTO ai_message_part (id, message_id, content) VALUES (?, 'gone-msg', '孤儿片段')`, uuid.NewString())
	exec(t, db, `INSERT INTO ai_run (id, conversation_id, status) VALUES (?, 'gone-conv', 'completed')`, uuid.NewString())
	exec(t, db, `INSERT INTO ai_skill (id, workspace_id, name) VALUES (?, 'gone-ws', '孤儿Skill')`, uuid.NewString())
	exec(t, db, `INSERT INTO ai_bot_skill (id, bot_id, skill_id, enabled) VALUES (?, 'gone-bot', ?, 1)`, uuid.NewString(), skill)
	exec(t, db, `INSERT INTO ai_bot_skill (id, bot_id, skill_id, enabled) VALUES (?, ?, 'gone-skill', 1)`, uuid.NewString(), bot)
	exec(t, db, `INSERT INTO ai_bot_revision (id, bot_id, workspace_id, version) VALUES (?, 'gone-bot', ?, 1)`, uuid.NewString(), ws)
	exec(t, db, `INSERT INTO ai_bot_revision (id, bot_id, workspace_id, version) VALUES (?, ?, 'gone-ws', 1)`, uuid.NewString(), bot)
	exec(t, db, `INSERT INTO ai_model_config (id, workspace_id, model_code) VALUES (?, 'gone-ws', 'gpt-4o')`, uuid.NewString())

	report, err := NewInspector(db).Inspect(ctx)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if report.Clean {
		t.Fatal("expected orphans to be found")
	}
	if report.Total != 12 {
		t.Fatalf("total = %d, want 12; items: %+v", report.Total, report.Items)
	}
	// 每一项都要有可复现的 SQL。
	for _, item := range report.Items {
		if item.Count <= 0 {
			t.Fatalf("item with zero count: %+v", item)
		}
		if item.Query == "" {
			t.Fatalf("item without query: %+v", item)
		}
		if item.Desc == "" {
			t.Fatalf("item without description: %+v", item)
		}
	}
	// 摘要要能读懂。
	if report.Summary() == "" {
		t.Fatal("summary is empty")
	}
}

// 可选表缺失时必须跳过，而不是整个巡检失败。
//
// 老部署可能没有 ai_skill / ai_bot_skill / ai_bot_revision / ai_run。
// 巡检工具的价值恰恰在于「任何库都能跑」——
// 不能因为一张可选表不存在就报错，那等于在需要它的时候用不了。
func TestInspectorSkipsMissingOptionalTables(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/min.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// 只有最基础的表。
	for _, stmt := range []string{
		`CREATE TABLE sys_workspace (id TEXT PRIMARY KEY, name TEXT)`,
		`CREATE TABLE ai_bot (id TEXT PRIMARY KEY, workspace_id TEXT, name TEXT)`,
		`CREATE TABLE ai_conversation (id TEXT PRIMARY KEY, workspace_id TEXT, bot_id TEXT, title TEXT)`,
		`CREATE TABLE ai_message (id TEXT PRIMARY KEY, conversation_id TEXT, role TEXT, status TEXT)`,
		`CREATE TABLE ai_message_part (id TEXT PRIMARY KEY, message_id TEXT, content TEXT)`,
		`CREATE TABLE ai_model_config (id TEXT PRIMARY KEY, workspace_id TEXT, model_code TEXT)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec: %v", err)
		}
	}

	report, err := NewInspector(db).Inspect(context.Background())
	if err != nil {
		t.Fatalf("inspect must not fail on missing optional tables: %v", err)
	}
	if !report.Clean {
		t.Fatalf("expected clean, got %+v", report.Items)
	}
}

// 巡检是只读的：跑完之后数据不能少一行。
func TestInspectorIsReadOnly(t *testing.T) {
	db := orphanDB(t)
	ctx := context.Background()

	exec(t, db, `INSERT INTO ai_bot (id, workspace_id, name) VALUES (?, 'gone-ws', '孤儿Bot')`, uuid.NewString())

	before := countRows(t, db)
	if _, err := NewInspector(db).Inspect(ctx); err != nil {
		t.Fatalf("inspect: %v", err)
	}
	after := countRows(t, db)
	if before != after {
		t.Fatalf("inspect changed data: %d rows before, %d after", before, after)
	}
}

func countRows(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var total int64
	for _, table := range []string{
		"sys_workspace", "ai_bot", "ai_conversation", "ai_message",
		"ai_message_part", "ai_run", "ai_skill", "ai_bot_skill",
		"ai_bot_revision", "ai_model_config",
	} {
		var n int64
		if err := db.Table(table).Count(&n).Error; err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		total += n
	}
	return total
}
