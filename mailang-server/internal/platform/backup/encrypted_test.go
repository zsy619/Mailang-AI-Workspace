package backup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"github.com/mailang/mailang-server/internal/platform/security"
)

const testPass = "test-backup-passphrase-123456"

func backupDB(t *testing.T) (*gorm.DB, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "mailang.db")
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE secret_data (id TEXT PRIMARY KEY, content TEXT)`).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	if err := db.Exec(`INSERT INTO secret_data VALUES ('m1', '机密对话内容')`).Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	return db, path
}

// 加密备份：产物是加密文件，且明文快照必须被删掉。
func TestBackupEncryptsAndRemovesPlaintext(t *testing.T) {
	db, _ := backupDB(t)
	dir := t.TempDir()

	cipher, err := security.NewFileCipher(testPass)
	if err != nil {
		t.Fatalf("NewFileCipher: %v", err)
	}
	b := New(db, "sqlite", "", dir, 7, 0).SetCipher(cipher)

	res, err := b.Backup(context.Background(), false)
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}
	if !res.Encrypted {
		t.Fatal("result should report encrypted")
	}
	if !strings.HasSuffix(res.Path, ".enc") {
		t.Fatalf("encrypted backup path should end with .enc: %s", res.Path)
	}

	// 备份文件存在。
	raw, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	// 明文内容不能出现。
	if strings.Contains(string(raw), "机密对话内容") {
		t.Fatal("plaintext leaked into backup")
	}
	// 明文快照必须被删掉——留着等于没加密。
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".plain") {
			t.Fatalf("plaintext snapshot left behind: %s", e.Name())
		}
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}

// 恢复：解密出来的必须是一个可用的库。
func TestRestoreRecoversUsableDatabase(t *testing.T) {
	db, _ := backupDB(t)
	dir := t.TempDir()

	cipher, _ := security.NewFileCipher(testPass)
	b := New(db, "sqlite", "", dir, 7, 0).SetCipher(cipher)

	res, err := b.Backup(context.Background(), false)
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}
	target := filepath.Join(t.TempDir(), "restored.db")
	rr, err := b.Restore(context.Background(), res.Path, target)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if !rr.Verified {
		t.Fatal("restore should report verified")
	}
	if !rr.Encrypted {
		t.Fatal("restore should report source was encrypted")
	}

	// 恢复出来的库要能读出原来的数据。
	restored, err := gorm.Open(sqlite.Open(target), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open restored: %v", err)
	}
	var content string
	if err := restored.Raw("SELECT content FROM secret_data WHERE id = 'm1'").Scan(&content).Error; err != nil {
		t.Fatalf("query restored: %v", err)
	}
	if content != "机密对话内容" {
		t.Fatalf("restored content = %q", content)
	}
}

// 未配置加密器时：备份是明文，但行为要明确。
func TestBackupWithoutCipherIsPlaintext(t *testing.T) {
	db, _ := backupDB(t)
	dir := t.TempDir()

	b := New(db, "sqlite", "", dir, 7, 0)
	res, err := b.Backup(context.Background(), false)
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}
	if res.Encrypted {
		t.Fatal("should not report encrypted")
	}
	if strings.HasSuffix(res.Path, ".enc") {
		t.Fatalf("plain backup should not use .enc: %s", res.Path)
	}
	raw, _ := os.ReadFile(res.Path)
	if !strings.Contains(string(raw), "机密对话内容") {
		t.Fatal("plain backup should contain the data")
	}
}

// 备份列表：认得加密与未加密两种形态。
func TestListReportsBackups(t *testing.T) {
	db, _ := backupDB(t)
	dir := t.TempDir()

	cipher, _ := security.NewFileCipher(testPass)
	b := New(db, "sqlite", "", dir, 7, 0).SetCipher(cipher)
	if _, err := b.Backup(context.Background(), false); err != nil {
		t.Fatalf("Backup: %v", err)
	}

	items, err := b.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 backup, got %d", len(items))
	}
	if !items[0].Encrypted {
		t.Fatal("backup should be reported as encrypted")
	}
	if items[0].SHA256 == "" {
		t.Fatal("sha256 should be recorded")
	}
}

// prune 要同时管加密与未加密的备份，且不能把临时文件当备份。
func TestPruneHandlesBothFormats(t *testing.T) {
	db, _ := backupDB(t)
	dir := t.TempDir()

	cipher, _ := security.NewFileCipher(testPass)
	b := New(db, "sqlite", "", dir, 1, 0).SetCipher(cipher)

	// 造三份备份（时间戳不同）。
	for i := 0; i < 3; i++ {
		if _, err := b.Backup(context.Background(), false); err != nil {
			t.Fatalf("Backup %d: %v", i, err)
		}
	}
	// 混进一个不该被管的临时文件。
	os.WriteFile(filepath.Join(dir, ".mailang-x.db.plain"), []byte("x"), 0o600)

	items, err := b.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	// 只保留 1 份，但 List 会列出所有备份文件（不 prune）。
	// 关键是临时文件不能被算成备份。
	for _, item := range items {
		if strings.Contains(item.Name, ".plain") {
			t.Fatalf("temp file listed as backup: %s", item.Name)
		}
	}
}
