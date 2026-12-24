package dbhelper

import (
	"fmt"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// writerFunc 把 logger 输出收集到切片。
type writerFunc struct{ fn func(string) }

func (w *writerFunc) Write(p []byte) (int, error) {
	w.fn(string(p))
	return len(p), nil
}

func (w *writerFunc) Printf(format string, args ...any) {
	w.fn(fmt.Sprintf(format, args...))
}

// captureUpdates 在 db 上挂一个记录 SQL 的 logger。
func captureUpdates(t *testing.T, db *gorm.DB) *[]string {
	t.Helper()
	var captured []string
	db.Logger = logger.New(&writerFunc{fn: func(s string) { captured = append(captured, s) }}, logger.Config{LogLevel: logger.Info})
	return &captured
}

// findUpdate 返回第一条针对目标表的 UPDATE 语句。
func findUpdate(captured []string, table string) string {
	for _, line := range captured {
		if strings.Contains(line, "UPDATE") && strings.Contains(line, table) {
			return line
		}
	}
	return ""
}

// 端到端验证：局部更新只写变化的列。
//
// 这条测试模拟真实场景：两处独立修改同一行，
// 局部更新不会把对方的改动盖回去。
//
// 这正是把 Save(整行) 换成局部更新的全部理由。
func TestPartialUpdateDoesNotOverwriteOtherWriters(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/partial.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&sample{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	row := &sample{ID: "a", Name: "原名", Count: 1, ModelID: "m1", CreatedAt: time.Now().UTC()}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("create: %v", err)
	}

	// 另一个写者改了 count。
	if err := db.Model(&sample{}).Where("id = ?", "a").Update("count", 99).Error; err != nil {
		t.Fatalf("other writer: %v", err)
	}

	// 本写者读到的是旧对象（count=1）。
	var stale sample
	if err := db.First(&stale, "id = ?", "a").Error; err != nil {
		t.Fatalf("load stale: %v", err)
	}
	// 模拟：用户改名（不碰 count）。
	stale.Name = "新名"

	// 局部更新：只写 name。
	// 本写者只改了 name：它手里的旧快照里 count 仍是 1。
	// 我们只写「自己真正改的列」，所以 count 不进更新集。
	changed, err := ChangedColumns(db, &sample{},
		&sample{ID: "a", Name: "原名", Count: 1, ModelID: "m1"},
		&sample{ID: "a", Name: "新名", Count: 1, ModelID: "m1"})
	if err != nil {
		t.Fatalf("ChangedColumns: %v", err)
	}
	if len(changed) != 1 {
		t.Fatalf("changed = %+v, want only name", changed)
	}
	if err := db.Model(&sample{}).Where("id = ?", "a").Updates(changed).Error; err != nil {
		t.Fatalf("partial update: %v", err)
	}

	var after sample
	if err := db.First(&after, "id = ?", "a").Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if after.Count != 99 {
		t.Fatalf("other writer's change was lost: count = %d, want 99", after.Count)
	}
	if after.Name != "新名" {
		t.Fatalf("name not applied: %q", after.Name)
	}
}

// 对照：整行 Save 确实会盖掉别人的改动。
//
// 这条测试是为了证明「为什么要改成局部更新」——
// 它不是测试我们的实现，而是记录旧行为的危害。
func TestFullRowSaveLosesOtherWritersChanges(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/full.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&sample{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	row := &sample{ID: "a", Name: "原名", Count: 1, ModelID: "m1"}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	// 陈旧对象：先读出来（此时 count 还是 1）。
	var stale sample
	if err := db.First(&stale, "id = ?", "a").Error; err != nil {
		t.Fatalf("load stale: %v", err)
	}
	// 另一个写者改了 count。
	if err := db.Model(&sample{}).Where("id = ?", "a").Update("count", 99).Error; err != nil {
		t.Fatalf("other writer: %v", err)
	}
	// 本写者改 name —— 用的是那份陈旧对象。
	stale.Name = "新名"
	// 整行写回。
	if err := db.Save(&stale).Error; err != nil {
		t.Fatalf("save: %v", err)
	}
	var after sample
	if err := db.First(&after, "id = ?", "a").Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if after.Count != 1 {
		t.Fatalf("expected full-row save to lose count=99, got %d", after.Count)
	}
}

// 局部更新发出的 SQL 只包含变化的列。
func TestPartialUpdateSQLOnlyTouchesChangedColumns(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/sql.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&sample{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&sample{ID: "a", Name: "原名", Count: 1, ModelID: "m1"}).Error; err != nil {
		t.Fatalf("create: %v", err)
	}

	captured := captureUpdates(t, db)
	changed, err := ChangedColumns(db, &sample{},
		&sample{ID: "a", Name: "原名", Count: 1, ModelID: "m1"},
		&sample{ID: "a", Name: "新名", Count: 1, ModelID: "m1"})
	if err != nil {
		t.Fatalf("ChangedColumns: %v", err)
	}
	if err := db.Model(&sample{}).Where("id = ?", "a").Updates(changed).Error; err != nil {
		t.Fatalf("update: %v", err)
	}

	sql := findUpdate(*captured, "sample")
	if sql == "" {
		t.Fatalf("no UPDATE captured: %v", *captured)
	}
	// 只检查 SET 子句：WHERE 里的 id 是定位条件，不是被写的列。
	setClause := sql
	if idx := strings.Index(sql, " WHERE "); idx >= 0 {
		setClause = sql[:idx]
	}
	for _, forbidden := range []string{"count", "model_id", "created_at"} {
		if strings.Contains(setClause, forbidden) {
			t.Fatalf("UPDATE touched %s: %s", forbidden, sql)
		}
	}
	if !strings.Contains(setClause, "name") {
		t.Fatalf("UPDATE did not touch name: %s", sql)
	}
}
