package database

import (
	"testing"
)

// 迁移 19 必须在 SQLite 上建出 FTS5 表与三个同步触发器。
//
// 缺任何一个触发器，索引就会变成过期快照：
//   - 缺 INSERT → 新建的搜不到
//   - 缺 UPDATE → 改名后搜索还是旧名
//   - 缺 DELETE → 删掉的还能搜出来
func TestMigration19CreatesSearchIndex(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/fts.db")
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !db.Migrator().HasTable("ai_bot_fts") {
		t.Skip("当前 SQLite 不支持 FTS5 trigram（迁移按设计跳过），搜索退回 LIKE")
	}

	// 三个触发器都要在。
	var triggers []string
	if err := db.Raw(`SELECT name FROM sqlite_master WHERE type='trigger' AND name LIKE 'ai_bot_fts_%'`).
		Scan(&triggers).Error; err != nil {
		t.Fatalf("list triggers: %v", err)
	}
	have := map[string]bool{}
	for _, n := range triggers {
		have[n] = true
	}
	for _, want := range []string{"ai_bot_fts_ai", "ai_bot_fts_ad", "ai_bot_fts_au"} {
		if !have[want] {
			t.Fatalf("trigger %s missing; have %v", want, triggers)
		}
	}
}

// 搜索索引必须跟着写入走（端到端，走真实的 migration DDL）。
func TestSearchIndexTracksWrites(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/fts2.db")
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !db.Migrator().HasTable("ai_bot_fts") {
		t.Skip("当前 SQLite 不支持 FTS5 trigram")
	}

	mustExec := func(sql string, args ...any) {
		t.Helper()
		if err := db.Exec(sql, args...).Error; err != nil {
			t.Fatalf("exec %q: %v", sql, err)
		}
	}
	count := func(phrase string) int {
		t.Helper()
		var n int
		if err := db.Raw(`SELECT count(*) FROM ai_bot_fts WHERE ai_bot_fts MATCH ?`, phrase).Scan(&n).Error; err != nil {
			t.Fatalf("match %q: %v", phrase, err)
		}
		return n
	}

	mustExec(`INSERT INTO ai_bot (id, workspace_id, name, description, tags, avatar, temperature, max_tokens)
	          VALUES ('b1','ws','机器人管家','深度解析日志','运维','🤖',0.7,4096)`)
	if got := count(`"机器人"`); got != 1 {
		t.Fatalf("after insert: match=%d, want 1", got)
	}

	mustExec(`UPDATE ai_bot SET name = '改名后的助手' WHERE id = 'b1'`)
	if got := count(`"机器人"`); got != 0 {
		t.Fatalf("after rename: old name still matched (%d) — UPDATE trigger missing/broken", got)
	}
	if got := count(`"改名后"`); got != 1 {
		t.Fatalf("after rename: new name not matched (%d)", got)
	}

	mustExec(`DELETE FROM ai_bot WHERE id = 'b1'`)
	if got := count(`"改名后"`); got != 0 {
		t.Fatalf("after delete: still matched (%d) — DELETE trigger missing/broken", got)
	}
}

// 迁移 19 必须幂等：重复执行不应报错，也不应把索引搞乱。
func TestMigration19IsIdempotent(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/fts3.db")
	if err := Migrate(db); err != nil {
		t.Fatalf("first migrate: %v", err)
	}
	if err := db.Exec(`INSERT INTO ai_bot (id, workspace_id, name, avatar, temperature, max_tokens)
	                   VALUES ('b1','ws','机器人管家','🤖',0.7,4096)`).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	// 直接再跑一次 Up（模拟重跑），不能出错。
	for _, m := range migrations() {
		if m.Version != 19 {
			continue
		}
		if err := m.Up(db); err != nil {
			t.Fatalf("re-running v19: %v", err)
		}
	}

	if !db.Migrator().HasTable("ai_bot_fts") {
		t.Skip("无 FTS5")
	}
	var n int
	if err := db.Raw(`SELECT count(*) FROM ai_bot_fts WHERE ai_bot_fts MATCH ?`, `"机器人"`).Scan(&n).Error; err != nil {
		t.Fatalf("match: %v", err)
	}
	if n != 1 {
		t.Fatalf("after re-run: match=%d, want 1 (index must not be duplicated or cleared)", n)
	}
}
