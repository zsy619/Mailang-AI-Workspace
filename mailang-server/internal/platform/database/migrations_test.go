package database

import (
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openTestDB(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(WithSQLitePragmas(dsn)), &gorm.Config{
		NowFunc: UTCNow,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	assignUUIDs(db)
	if err := ApplyPragmas(db); err != nil {
		t.Fatalf("apply pragmas: %v", err)
	}
	return db
}

// D-02：没开 WAL 时「一个写并发一个读」会直接 database is locked。
func TestSQLiteUsesWAL(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/wal.db")

	mode, err := SQLiteJournalMode(db)
	if err != nil {
		t.Fatalf("journal mode: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Fatalf("journal_mode = %q, want wal", mode)
	}
}

func TestWithSQLitePragmasPreservesUserParams(t *testing.T) {
	plain := WithSQLitePragmas("./data/mailang.db")
	if !strings.Contains(plain, "_pragma=journal_mode(WAL)") {
		t.Fatalf("WAL pragma missing: %s", plain)
	}
	if !strings.Contains(plain, "_pragma=busy_timeout(5000)") {
		t.Fatalf("busy_timeout pragma missing: %s", plain)
	}

	withParams := WithSQLitePragmas("./data/x.db?cache=shared")
	if !strings.Contains(withParams, "?cache=shared&") {
		t.Fatalf("existing params should be preserved with &: %s", withParams)
	}

	// 用户显式给了 pragma：不重复注入，避免覆盖他们的选择。
	explicit := WithSQLitePragmas("./x.db?_pragma=journal_mode(DELETE)")
	if explicit != "./x.db?_pragma=journal_mode(DELETE)" {
		t.Fatalf("explicit pragmas must win, got %s", explicit)
	}
}

// D-01：迁移必须幂等 —— 已有部署的表是 AutoMigrate 建的、schema_migrations 为空，
// 首次升级会在「表已存在」的库上再跑一次版本 1。
func TestMigrateIsIdempotent(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/m1.db")

	if err := Migrate(db); err != nil {
		t.Fatalf("first migrate: %v", err)
	}
	first, err := AppliedVersion(db)
	if err != nil {
		t.Fatalf("applied version: %v", err)
	}
	if first != LatestVersion() {
		t.Fatalf("applied version = %d, want %d", first, LatestVersion())
	}

	// 再跑一次：不应报错，也不应重复记录版本。
	if err := Migrate(db); err != nil {
		t.Fatalf("second migrate must be a no-op, got: %v", err)
	}

	var count int64
	if err := db.Model(&SchemaMigration{}).Count(&count).Error; err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	if int(count) != LatestVersion() {
		t.Fatalf("migration rows = %d, want %d (one per version)", count, LatestVersion())
	}
}

// 记录已应用的版本后，新增版本应被单独执行。
func TestMigrateAppliesOnlyNewVersions(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/m2.db")

	if err := db.AutoMigrate(&SchemaMigration{}); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	// 模拟旧版本部署的真实状态：版本 1 的变更已经做过（表已存在），
	// 但没有 schema_migrations 记录（旧版用裸 AutoMigrate）。
	for _, m := range migrations() {
		if m.Version == 1 {
			if err := m.Up(db); err != nil {
				t.Fatalf("apply v1 manually: %v", err)
			}
		}
	}
	if err := db.Create(&SchemaMigration{Version: 1, Name: "initial_schema"}).Error; err != nil {
		t.Fatalf("seed version 1: %v", err)
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var names []string
	if err := db.Model(&SchemaMigration{}).Order("version asc").Pluck("name", &names).Error; err != nil {
		t.Fatalf("pluck: %v", err)
	}
	if len(names) != LatestVersion() {
		t.Fatalf("expected %d applied versions, got %v", LatestVersion(), names)
	}
	if names[0] != "initial_schema" {
		t.Fatalf("version 1 should not be re-run, names=%v", names)
	}
}

// 索引迁移必须真的建出索引（而不是写了个空函数）。
func TestMigrationCreatesHotPathIndexes(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/m3.db")
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var names []string
	if err := db.Raw(`SELECT name FROM sqlite_master WHERE type='index' AND name LIKE 'idx_%'`).Scan(&names).Error; err != nil {
		t.Fatalf("list indexes: %v", err)
	}
	want := []string{"idx_conv_ws_last", "idx_msg_conv_created", "idx_msg_status", "idx_part_msg_order", "idx_run_status"}
	have := make(map[string]struct{}, len(names))
	for _, n := range names {
		have[n] = struct{}{}
	}
	for _, w := range want {
		if _, ok := have[w]; !ok {
			t.Fatalf("index %s missing; existing=%v", w, names)
		}
	}
}

// 版本 16 的排序索引必须真的消掉「临时 B 树排序」。
//
// 这条测试锁的是**机制**：索引存在不等于查询用上了它。
// 排序表达式一旦写错（比如漏掉 deleted_at、或把 COALESCE 换成裸列），
// 索引还在、查询计划却退回 TEMP B-TREE —— 而索引白建。
func TestMigration16SortIndexesAvoidTempBTree(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/m16.db")
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	cases := []struct {
		label string
		sql   string
	}{
		{
			label: "bot list",
			sql:   `SELECT * FROM ai_bot WHERE workspace_id = 'w' ORDER BY updated_at DESC LIMIT 50`,
		},
		{
			label: "conversation list",
			sql: `SELECT * FROM ai_conversation WHERE workspace_id = 'w' AND deleted_at IS NULL
			       ORDER BY pinned DESC, COALESCE(last_message_at, created_at) DESC LIMIT 30`,
		},
		{
			label: "current user",
			sql:   `SELECT * FROM sys_user ORDER BY created_at ASC, id ASC LIMIT 1`,
		},
	}
	for _, c := range cases {
		plan := explainPlan(t, db, c.sql)
		// 注意：SQLite 的临时 B 树提示不止一种形态。
		// 索引的排序部分对不上时，它说的是
		// "USE TEMP B-TREE FOR RIGHT PART OF ORDER BY" —— 只查
		// "USE TEMP B-TREE FOR ORDER BY" 会漏掉这一种，
		// 于是「索引写错列」这种错误能蒙混过关。
		if strings.Contains(plan, "USE TEMP B-TREE") {
			t.Errorf("%s still sorts via temp b-tree:\n%s", c.label, plan)
		}
		if !strings.Contains(plan, "USING INDEX") {
			t.Errorf("%s does not use any index:\n%s", c.label, plan)
		}
	}
}

// explainPlan 返回查询计划的可读文本。
func explainPlan(t *testing.T, db *gorm.DB, sql string) string {
	t.Helper()
	rows, err := db.Raw("EXPLAIN QUERY PLAN " + sql).Rows()
	if err != nil {
		t.Fatalf("explain %s: %v", sql, err)
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		b.WriteString(detail)
		b.WriteString("\n")
	}
	return b.String()
}

// 版本 16 的索引必须存在于真实库里（不只是迁移跑过）。
func TestMigration16CreatesSortIndexes(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/m16b.db")
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var names []string
	if err := db.Raw(`SELECT name FROM sqlite_master WHERE type='index'`).Scan(&names).Error; err != nil {
		t.Fatalf("list indexes: %v", err)
	}
	have := make(map[string]struct{}, len(names))
	for _, n := range names {
		have[n] = struct{}{}
	}
	for _, w := range []string{
		"idx_bot_ws_updated",
		"idx_conv_ws_sort",
		"idx_user_created",
	} {
		if _, ok := have[w]; !ok {
			t.Fatalf("index %s missing; existing=%v", w, names)
		}
	}
}
