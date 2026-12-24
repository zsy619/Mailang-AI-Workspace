package database

import (
	"testing"

	"gorm.io/gorm"
)

// 迁移 19 必须在**已有数据**上建出可用索引。
//
// 这条测试盯的是本轮实测抓到的一个真 bug：
// 首次填充用了
//
//	INSERT INTO ai_bot_fts(rowid, ...) SELECT rowid, ... FROM ai_bot
//	WHERE rowid NOT IN (SELECT rowid FROM ai_bot_fts)
//
// 而外部内容表上 `SELECT rowid FROM ai_bot_fts` 会去**内容表**读，
// 返回的是 ai_bot 的全部 rowid —— 于是 `NOT IN` 恒为假，一行都没插入。
// 索引是空的，搜索**永远返回 0 条**。
//
// 之前的测试没抓到这个，因为它们在「建表之后」才插数据，
// 走的是**触发器**路径，从不经过首次填充。
//
// 所以这条测试的顺序是：先有数据 → 再跑迁移 → 断言能搜到。
func TestMigration19IndexesExistingRows(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/ftslegacy.db")

	// 1) 先跑到版本 18（模拟一个不含搜索索引的历史库）。
	for _, m := range migrations() {
		if m.Version > 18 {
			break
		}
		if err := db.Transaction(func(tx *gorm.DB) error { return m.Up(tx) }); err != nil {
			t.Fatalf("migration %d: %v", m.Version, err)
		}
	}
	// 2) 写入历史数据（此时还没有 FTS 表，触发器不存在）。
	for _, name := range []string{"技术分析专家", "产品策略顾问", "机器人管家"} {
		if err := db.Exec(
			`INSERT INTO ai_bot (id, workspace_id, name, description, tags, avatar, temperature, max_tokens)
			 VALUES (?, 'ws', ?, '历史数据', 'tag', '🤖', 0.7, 4096)`,
			"legacy-"+name, name,
		).Error; err != nil {
			t.Fatalf("seed %q: %v", name, err)
		}
	}

	// 3) 跑版本 19。
	for _, m := range migrations() {
		if m.Version != 19 {
			continue
		}
		if err := db.Transaction(func(tx *gorm.DB) error { return m.Up(tx) }); err != nil {
			t.Fatalf("migration 19: %v", err)
		}
	}

	if !db.Migrator().HasTable("ai_bot_fts") {
		t.Skip("当前 SQLite 不支持 FTS5 trigram（迁移按设计跳过），搜索退回 LIKE")
	}

	// 4) 关键断言：**已有数据**必须能被 FTS 搜到。
	//
	// 索引为空时这里会是 0 —— 那正是原始 bug 的表现。
	//
	// 注意：短语必须 ≥ 3 个**字符**。trigram 按 3 字符窗口切，
	// 2 字查询（如 "技术"）在 trigram 索引上**永远**匹配不到 ——
	// 那是分词器的性质，不是索引没建好。
	// （服务层对此的处理是：2 字查询直接走 LIKE，不碰 FTS。）
	cases := []struct {
		phrase string
		want   int
	}{
		{`"技术分"`, 1},
		{`"技术分析"`, 1},
		{`"机器人"`, 1},
		{`"器人管"`, 1},
		{`"机器人管家"`, 1},
		{`"绝对不存在"`, 0},
	}
	for _, c := range cases {
		var n int
		if err := db.Raw(`SELECT count(*) FROM ai_bot_fts WHERE ai_bot_fts MATCH ?`, c.phrase).Scan(&n).Error; err != nil {
			t.Fatalf("match %s: %v", c.phrase, err)
		}
		if n != c.want {
			t.Errorf("MATCH %s → %d rows, want %d（索引没有覆盖已有数据）", c.phrase, n, c.want)
		}
	}
}
