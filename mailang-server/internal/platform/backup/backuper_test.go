package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func makeDB(t *testing.T, path string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.Exec("CREATE TABLE demo (id INTEGER PRIMARY KEY, name TEXT)").Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	if err := db.Exec("INSERT INTO demo (name) VALUES ('a'), ('b')").Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	return db
}

func readSum(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatalf("hash: %v", err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// 备份必须产出可用的库，并写下正确的校验和。
func TestBackupProducesVerifiedCopy(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "src.db")
	db := makeDB(t, dbPath)

	b := New(db, "sqlite", dbPath, filepath.Join(dir, "backups"), 7, 0)
	res, err := b.Backup(context.Background(), false)
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}

	if _, err := os.Stat(res.Path); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}
	if res.SizeBytes <= 0 {
		t.Fatalf("size = %d", res.SizeBytes)
	}

	// 备份里能查到原始数据
	copyDB, err := gorm.Open(sqlite.Open(res.Path), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}
	var count int64
	if err := copyDB.Table("demo").Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Fatalf("rows = %d, want 2", count)
	}

	// 校验和文件与真实内容一致
	raw, err := os.ReadFile(res.Path + ".sha256")
	if err != nil {
		t.Fatalf("read sha256: %v", err)
	}
	actual := readSum(t, res.Path)
	if !strings.Contains(string(raw), actual) {
		t.Fatalf("sha256 file mismatch: file=%q actual=%q", strings.TrimSpace(string(raw)), actual)
	}
	if res.SHA256 != actual {
		t.Fatalf("returned sha256 mismatch")
	}

	// 不应留下 WAL/SHM 垃圾
	if _, err := os.Stat(res.Path + "-wal"); err == nil {
		t.Fatal("backup left a -wal file")
	}
}

// dryRun 只报告路径，不落盘。
func TestBackupDryRunWritesNothing(t *testing.T) {
	dir := t.TempDir()
	db := makeDB(t, filepath.Join(dir, "src.db"))
	backupDir := filepath.Join(dir, "backups")

	b := New(db, "sqlite", "", backupDir, 7, 0)
	res, err := b.Backup(context.Background(), true)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if res.Path == "" {
		t.Fatal("dry run should report the target path")
	}
	entries, _ := os.ReadDir(backupDir)
	if len(entries) != 0 {
		t.Fatalf("dry run created files: %d", len(entries))
	}
}

// 只保留最近 keep 份，连 .sha256 一起清。
func TestBackupPrunesOldFiles(t *testing.T) {
	dir := t.TempDir()
	db := makeDB(t, filepath.Join(dir, "src.db"))
	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// 造 3 个「旧」备份，修改时间递减
	for i := 0; i < 3; i++ {
		p := filepath.Join(backupDir, "mailang-old-"+string(rune('a'+i))+".db")
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
		if err := os.WriteFile(p+".sha256", []byte("y"), 0o644); err != nil {
			t.Fatalf("write sha: %v", err)
		}
		mod := time.Now().Add(-time.Duration(3-i) * time.Hour)
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatalf("chtimes: %v", err)
		}
	}

	b := New(db, "sqlite", "", backupDir, 2, 0)
	res, err := b.Backup(context.Background(), false)
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}

	entries, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	var dbFiles []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".db") {
			dbFiles = append(dbFiles, e.Name())
		}
	}
	if len(dbFiles) != 2 {
		t.Fatalf("expected 2 db files (keep=2), got %d: %v", len(dbFiles), dbFiles)
	}
	if len(res.Removed) != 2 {
		t.Fatalf("removed = %d, want 2: %v", len(res.Removed), res.Removed)
	}
	// 新备份必须还在
	found := false
	for _, name := range dbFiles {
		if filepath.Base(res.Path) == name {
			found = true
		}
	}
	if !found {
		t.Fatal("the fresh backup was pruned")
	}
}

// 非 sqlite 驱动必须明确拒绝，而不是生成一个假备份。
func TestBackupRejectsNonSQLite(t *testing.T) {
	b := New(nil, "postgres", "", t.TempDir(), 7, 0)
	if b.Supported() {
		t.Fatal("postgres should not be supported in-process")
	}
	if _, err := b.Backup(context.Background(), false); err == nil {
		t.Fatal("postgres backup must return an explicit error")
	} else if !strings.Contains(err.Error(), "scripts/backup.sh") {
		t.Fatalf("error should point users to the script, got: %v", err)
	}
}

// 定时器关闭时 Start 不应启动协程。
func TestStartNoopWhenIntervalZero(t *testing.T) {
	b := New(nil, "sqlite", "", t.TempDir(), 7, 0)
	stop := b.Start(context.Background())
	stop() // 不应 panic
}

// stale 判断：没有备份算过期；刚备份过不算。
func TestStaleDetection(t *testing.T) {
	dir := t.TempDir()
	db := makeDB(t, filepath.Join(dir, "src.db"))
	backupDir := filepath.Join(dir, "backups")
	b := New(db, "sqlite", "", backupDir, 7, time.Hour)

	if !b.stale() {
		t.Fatal("no backups yet should be stale")
	}
	if _, err := b.Backup(context.Background(), false); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	if b.stale() {
		t.Fatal("fresh backup should not be stale")
	}
}
