package dbhelper

import (
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type sample struct {
	ID           string    `gorm:"type:varchar(36);primaryKey"`
	Name         string    `gorm:"type:varchar(64)"`
	Count        int       `gorm:"default:0"`
	Ratio        float64   `gorm:"default:0"`
	Active       bool      `gorm:"default:true"`
	Note         *string   `gorm:"type:varchar(255)"`
	APIKeyCipher string    `gorm:"type:text"`
	ModelID      string    `gorm:"type:varchar(36);index"`
	CreatedAt    time.Time `gorm:"autoCreateTime"`
	UpdatedAt    time.Time `gorm:"autoUpdateTime"`
}

func (sample) TableName() string { return "sample" }

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/h.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&sample{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// 只返回真正变化的列。
func TestChangedColumnsOnlyReturnsModified(t *testing.T) {
	db := testDB(t)
	before := &sample{ID: "a", Name: "旧名", Count: 3, Ratio: 1.5, Active: true, Note: nil, ModelID: "m1"}
	after := &sample{ID: "a", Name: "新名", Count: 3, Ratio: 1.5, Active: true, Note: nil, ModelID: "m1"}

	changed, err := ChangedColumns(db, &sample{}, before, after)
	if err != nil {
		t.Fatalf("ChangedColumns: %v", err)
	}
	if len(changed) != 1 {
		t.Fatalf("changed = %+v, want only name", changed)
	}
	if changed["name"] != "新名" {
		t.Fatalf("name = %v", changed["name"])
	}
}

// 列名要用 Gorm 的命名规则，不能自己拼。
func TestChangedColumnsUsesGormNamingStrategy(t *testing.T) {
	db := testDB(t)
	before := &sample{ID: "a", APIKeyCipher: "old"}
	after := &sample{ID: "a", APIKeyCipher: "new"}

	changed, err := ChangedColumns(db, &sample{}, before, after)
	if err != nil {
		t.Fatalf("ChangedColumns: %v", err)
	}
	if _, ok := changed["api_key_cipher"]; !ok {
		t.Fatalf("expected column api_key_cipher, got %+v", changed)
	}
}

// 主键与创建时间永远不该被算成变化列。
func TestChangedColumnsSkipsPrimaryKeyAndTimestamps(t *testing.T) {
	db := testDB(t)
	t1 := time.Now().UTC()
	before := &sample{ID: "a", CreatedAt: t1}
	after := &sample{ID: "b", CreatedAt: t1.Add(time.Hour)}

	changed, err := ChangedColumns(db, &sample{}, before, after)
	if err != nil {
		t.Fatalf("ChangedColumns: %v", err)
	}
	if _, ok := changed["id"]; ok {
		t.Fatalf("id must not be a changed column: %+v", changed)
	}
	if _, ok := changed["created_at"]; ok {
		t.Fatalf("created_at must not be a changed column: %+v", changed)
	}
}

// 指针字段：nil 与 nil 相同；nil 与非 nil 不同。
func TestChangedColumnsHandlesPointerFields(t *testing.T) {
	db := testDB(t)
	before := &sample{ID: "a", Note: nil}
	after := &sample{ID: "a", Note: nil}
	changed, err := ChangedColumns(db, &sample{}, before, after)
	if err != nil {
		t.Fatalf("ChangedColumns: %v", err)
	}
	if len(changed) != 0 {
		t.Fatalf("nil == nil should be no change: %+v", changed)
	}

	value := "note"
	after.Note = &value
	changed, err = ChangedColumns(db, &sample{}, before, after)
	if err != nil {
		t.Fatalf("ChangedColumns: %v", err)
	}
	if _, ok := changed["note"]; !ok {
		t.Fatalf("nil → value should be a change: %+v", changed)
	}
}

// 类型不一致必须报错，而不是静默返回空。
func TestChangedColumnsRejectsTypeMismatch(t *testing.T) {
	db := testDB(t)
	if _, err := ChangedColumns(db, &sample{}, &sample{}, &other{}); err == nil {
		t.Fatal("expected error on type mismatch")
	}
}

type other struct {
	ID string `gorm:"type:varchar(36);primaryKey"`
}

// 空改动返回空 map，不是 nil 也不是错误。
func TestChangedColumnsEmptyResult(t *testing.T) {
	db := testDB(t)
	row := &sample{ID: "a", Name: "x"}
	changed, err := ChangedColumns(db, &sample{}, row, row)
	if err != nil {
		t.Fatalf("ChangedColumns: %v", err)
	}
	if len(changed) != 0 {
		t.Fatalf("expected empty, got %+v", changed)
	}
}
