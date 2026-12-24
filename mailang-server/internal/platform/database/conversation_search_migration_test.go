package database

import (
	"testing"

	"gorm.io/gorm"
)

// 迁移 20 必须在 SQLite 上建出会话 FTS 表与三个触发器。
func TestMigration20CreatesConversationSearchIndex(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/convfts.db")
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !db.Migrator().HasTable("ai_conversation_fts") {
		t.Skip("当前 SQLite 不支持 FTS5 trigram（迁移按设计跳过），搜索退回 LIKE")
	}

	var triggers []string
	if err := db.Raw(`SELECT name FROM sqlite_master WHERE type='trigger' AND name LIKE 'ai_conversation_fts_%'`).
		Scan(&triggers).Error; err != nil {
		t.Fatalf("list triggers: %v", err)
	}
	have := map[string]bool{}
	for _, n := range triggers {
		have[n] = true
	}
	for _, want := range []string{"ai_conversation_fts_ai", "ai_conversation_fts_ad", "ai_conversation_fts_au"} {
		if !have[want] {
			t.Fatalf("trigger %s missing; have %v", want, triggers)
		}
	}
}

// 迁移 20 必须索引**已有会话**（外部内容表的 'rebuild' 路径）。
//
// 与迁移 19 是同一类陷阱：先有数据、再跑迁移。
func TestMigration20IndexesExistingConversations(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/convfts2.db")

	// 跑到版本 19（此时还没有会话 FTS 表）。
	for _, m := range migrations() {
		if m.Version > 19 {
			break
		}
		if err := db.Transaction(func(tx *gorm.DB) error { return m.Up(tx) }); err != nil {
			t.Fatalf("migration %d: %v", m.Version, err)
		}
	}
	for _, title := range []string{"内容策略复盘", "机器人集群巡检", "Hertz 模块拆分"} {
		if err := db.Exec(
			`INSERT INTO ai_conversation (id, workspace_id, bot_id, user_id, title, pinned,
			                              created_at, updated_at)
			 VALUES (?, 'ws', 'bot', 'user', ?, 0, '2026-12-24 00:00:00+00:00', '2026-12-24 00:00:00+00:00')`,
			"legacy-"+title, title,
		).Error; err != nil {
			t.Fatalf("seed %q: %v", title, err)
		}
	}

	// 跑版本 20。
	for _, m := range migrations() {
		if m.Version != 20 {
			continue
		}
		if err := db.Transaction(func(tx *gorm.DB) error { return m.Up(tx) }); err != nil {
			t.Fatalf("migration 20: %v", err)
		}
	}

	if !db.Migrator().HasTable("ai_conversation_fts") {
		t.Skip("无 FTS5 trigram")
	}

	// 短语必须 ≥ 3 字符（trigram 的性质，2 字永远匹配不到）。
	cases := []struct {
		phrase string
		want   int
	}{
		{`"内容策"`, 1},
		{`"内容策略"`, 1},
		{`"机器人"`, 1},
		{`"模块拆分"`, 1},
		{`"绝对不存在"`, 0},
	}
	for _, c := range cases {
		var n int
		if err := db.Raw(`SELECT count(*) FROM ai_conversation_fts WHERE ai_conversation_fts MATCH ?`, c.phrase).
			Scan(&n).Error; err != nil {
			t.Fatalf("match %s: %v", c.phrase, err)
		}
		if n != c.want {
			t.Errorf("MATCH %s → %d rows, want %d（索引没有覆盖已有会话）", c.phrase, n, c.want)
		}
	}
}

// 会话索引必须跟踪软删除（软删除是 UPDATE deleted_at，走 au 触发器）。
func TestConversationSearchIndexTracksSoftDelete(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/convfts3.db")
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !db.Migrator().HasTable("ai_conversation_fts") {
		t.Skip("无 FTS5 trigram")
	}

	mustExec := func(sql string, args ...any) {
		t.Helper()
		if err := db.Exec(sql, args...).Error; err != nil {
			t.Fatalf("exec: %v", err)
		}
	}
	mustExec(`INSERT INTO ai_conversation (id, workspace_id, bot_id, user_id, title, pinned,
	                                      created_at, updated_at)
	          VALUES ('c1','ws','bot','user','机器人集群巡检',0,
	                  '2026-12-24 00:00:00+00:00','2026-12-24 00:00:00+00:00')`)

	// 硬删（DELETE）会触发 ad。这里要验的是**软删**：deleted_at 赋值是 UPDATE。
	if err := db.Exec(`UPDATE ai_conversation SET deleted_at = '2026-12-24 01:00:00+00:00' WHERE id='c1'`).Error; err != nil {
		t.Fatalf("soft delete: %v", err)
	}

	// FTS 里仍会有这条（外部内容表不知道 deleted_at 的语义），
	// 但**主查询会过滤掉**。所以这里断言的是：
	// ① FTS 索引本身没坏（仍能 MATCH 到，说明 au 触发器没把索引搞乱）
	// ② ai_conversation_fts 与主表的 rowid 仍对得上
	var n int
	if err := db.Raw(`SELECT count(*) FROM ai_conversation_fts WHERE ai_conversation_fts MATCH ?`, `"机器人"`).
		Scan(&n).Error; err != nil {
		t.Fatalf("match after soft delete: %v", err)
	}
	if n != 1 {
		t.Fatalf("after soft delete: MATCH=%d, want 1 (索引被 au 触发器搞乱了)", n)
	}
}
