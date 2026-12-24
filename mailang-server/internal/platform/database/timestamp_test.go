package database

import (
	"testing"
)

// TestMigration18NormalizesTimestampFormats 验证时间戳归一化迁移。
//
// 真实隐患：SQLite 把 datetime 存成文本，同一列里混着两种格式时
// 字符串比较失效。实测生产库确实混着（+08:00 与 +00:00、小数位数也不同）。
func TestMigration18NormalizesTimestampFormats(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/ts.db")
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// 写入三种格式的旧数据（模拟历史库）。
	seeds := []struct {
		id  string
		ts  string
		utc string
	}{
		{"b1", "2026-12-23 19:41:46.142829+08:00", "2026-12-23 11:41:46.142829+00:00"},
		{"b2", "2026-12-24T07:42:16.57207Z", "2026-12-24 07:42:16.57207+00:00"},
		{"b3", "2026-12-24 07:42:16.57207+00:00", "2026-12-24 07:42:16.57207+00:00"},
	}
	for _, s := range seeds {
		if err := db.Exec(
			`INSERT INTO ai_bot (id, workspace_id, name, updated_at, created_at) VALUES (?,?,?,?,?)`,
			s.id, "ws", s.id, s.ts, s.ts,
		).Error; err != nil {
			t.Fatalf("seed %s: %v", s.id, err)
		}
	}

	// 跑归一化（模拟迁移 18 的 Up）。
	cols, err := db.Migrator().ColumnTypes("ai_bot")
	if err != nil {
		t.Fatalf("columns: %v", err)
	}
	for _, col := range cols {
		if !isTimestampColumn(col.Name()) {
			continue
		}
		if err := normalizeColumn(db.Statement.Context, db, "ai_bot", col.Name()); err != nil {
			t.Fatalf("normalize %s: %v", col.Name(), err)
		}
	}

	// 断言：全部变成驱动的原生格式（空格分隔 + 显式偏移）。
	//
	// 注意要读**原始文本**（CAST AS TEXT），不能读成 time.Time ——
	// Gorm 会把它解析成 time.Time 再序列化，那已经是「另一种格式」了，
	// 看不出库里到底存的是什么。
	for _, s := range seeds {
		var got string
		if err := db.Raw(`SELECT CAST(updated_at AS TEXT) FROM ai_bot WHERE id = ?`, s.id).Scan(&got).Error; err != nil {
			t.Fatalf("read %s: %v", s.id, err)
		}
		if got != s.utc {
			t.Errorf("%s: updated_at = %q, want %q", s.id, got, s.utc)
		}
	}
}

// 归一化必须是幂等的：再跑一次不应改变任何东西。
func TestNormalizationIsIdempotent(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/ts2.db")
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Exec(
		`INSERT INTO ai_bot (id, workspace_id, name, updated_at, created_at) VALUES (?,?,?,?,?)`,
		"b1", "ws", "b1", "2026-12-23 19:41:46.142829+08:00", "2026-12-23 19:41:46.142829+08:00",
	).Error; err != nil {
		t.Fatal(err)
	}

	run := func() string {
		cols, _ := db.Migrator().ColumnTypes("ai_bot")
		for _, col := range cols {
			if !isTimestampColumn(col.Name()) {
				continue
			}
			if err := normalizeColumn(db.Statement.Context, db, "ai_bot", col.Name()); err != nil {
				t.Fatalf("normalize: %v", err)
			}
		}
		var got string
		db.Raw(`SELECT updated_at FROM ai_bot WHERE id = 'b1'`).Scan(&got)
		return got
	}
	first := run()
	second := run()
	if first != second {
		t.Fatalf("not idempotent: %q then %q", first, second)
	}
}

// 解析不出来的时间戳**保持原样**（不写坏数据）。
//
// 「坏数据比没数据更危险」：宁可这一行不归一化，也不要把它改错。
func TestNormalizationKeepsUnparseableValues(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/ts3.db")
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	const garbage = "not-a-timestamp"
	if err := db.Exec(
		`INSERT INTO ai_bot (id, workspace_id, name, updated_at, created_at) VALUES (?,?,?,?,?)`,
		"b1", "ws", "b1", garbage, garbage,
	).Error; err != nil {
		t.Fatal(err)
	}
	cols, _ := db.Migrator().ColumnTypes("ai_bot")
	for _, col := range cols {
		if !isTimestampColumn(col.Name()) {
			continue
		}
		if err := normalizeColumn(db.Statement.Context, db, "ai_bot", col.Name()); err != nil {
			t.Fatalf("normalize: %v", err)
		}
	}
	var got string
	db.Raw(`SELECT CAST(updated_at AS TEXT) FROM ai_bot WHERE id = 'b1'`).Scan(&got)
	if got != garbage {
		t.Fatalf("unparseable value was changed: %q -> %q", garbage, got)
	}
}

// 归一化之后，同一列里的字符串顺序 == 时间顺序。
//
// 这是整个改动的**目的**：字符串比较恢复正确。
func TestNormalizedColumnSortsByTime(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/ts4.db")
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 两个时刻：UTC 偏移不同，但真实时间有先后。
	seeds := []struct{ id, ts string }{
		{"b1", "2026-12-23 19:41:46.142829+08:00"}, // = 11:41:46Z
		{"b2", "2026-12-23 20:41:46.142829+08:00"}, // = 12:41:46Z（更晚）
	}
	for _, s := range seeds {
		if err := db.Exec(
			`INSERT INTO ai_bot (id, workspace_id, name, updated_at, created_at) VALUES (?,?,?,?,?)`,
			s.id, "ws", s.id, s.ts, s.ts,
		).Error; err != nil {
			t.Fatal(err)
		}
	}
	cols, _ := db.Migrator().ColumnTypes("ai_bot")
	for _, col := range cols {
		if !isTimestampColumn(col.Name()) {
			continue
		}
		if err := normalizeColumn(db.Statement.Context, db, "ai_bot", col.Name()); err != nil {
			t.Fatalf("normalize: %v", err)
		}
	}

	var byString []string
	db.Raw(`SELECT id FROM ai_bot ORDER BY updated_at DESC`).Scan(&byString)
	var byTime []string
	db.Raw(`SELECT id FROM ai_bot ORDER BY datetime(updated_at) DESC`).Scan(&byTime)

	if len(byString) != 2 {
		t.Fatalf("expected 2 rows, got %v", byString)
	}
	if byString[0] != byTime[0] || byString[1] != byTime[1] {
		t.Fatalf("string order %v != time order %v", byString, byTime)
	}
}
