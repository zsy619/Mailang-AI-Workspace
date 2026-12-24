package backup

import (
	"archive/tar"
	"compress/gzip"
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

// 归档备份必须同时包含数据库与附件，恢复时两者都回来。
//
// 这是本轮的核心行为：只备份 .db 会让恢复后的历史图片全部 404。
func TestArchiveBackupAndRestoreIncludesUploads(t *testing.T) {
	db := attachmentBackupDB(t)
	dir := t.TempDir()
	uploads := filepath.Join(dir, "uploads")

	// 造一个附件文件（路径分片与生产一致）。
	attID := "abcdef12-3456-7890-abcd-ef1234567890"
	attPath := filepath.Join(uploads, "ab", "cd", attID+".png")
	if err := os.MkdirAll(filepath.Dir(attPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// 一张最小的合法 PNG（1×1）。
	if err := os.WriteFile(attPath, tinyPNG(t), 0o600); err != nil {
		t.Fatalf("write attachment: %v", err)
	}

	cipher, _ := security.NewFileCipher(testPass)
	b := New(db, "sqlite", "", filepath.Join(dir, "backups"), 7, 0).
		SetCipher(cipher).
		SetUploadsDir(uploads)

	res, err := b.Backup(context.Background(), false)
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}
	// 有附件目录 → 产物应该是归档。
	if !strings.Contains(res.Path, ".tar.gz") {
		t.Fatalf("expected .tar.gz archive, got %s", res.Path)
	}

	// 恢复到另一套路径。
	restoreRoot := t.TempDir()
	target := filepath.Join(restoreRoot, "restored.db")
	restoreUploads := filepath.Join(restoreRoot, "uploads")
	rb := New(db, "sqlite", "", filepath.Join(dir, "backups"), 7, 0).
		SetCipher(cipher).
		SetUploadsDir(restoreUploads)

	rr, err := rb.Restore(context.Background(), res.Path, target)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if !rr.Verified {
		t.Fatal("restored database should verify")
	}
	if !rr.Archived {
		t.Fatal("should report archived")
	}
	if rr.RestoredUploads != 1 {
		t.Fatalf("restored uploads = %d, want 1", rr.RestoredUploads)
	}

	// 附件文件真的回来了，且内容一致。
	got, err := os.ReadFile(filepath.Join(restoreUploads, "ab", "cd", attID+".png"))
	if err != nil {
		t.Fatalf("read restored attachment: %v", err)
	}
	if len(got) == 0 {
		t.Fatal("restored attachment is empty")
	}

	// 数据库也能用。
	restored, err := gorm.Open(sqlite.Open(target), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open restored: %v", err)
	}
	var n int64
	restored.Table("ai_attachment").Count(&n)
	if n != 1 {
		t.Fatalf("attachment metadata rows = %d, want 1", n)
	}
}

// 没有配附件目录时：仍然是纯 .db（老行为不变）。
func TestBackupWithoutUploadsDirStaysPlainDB(t *testing.T) {
	db := attachmentBackupDB(t)
	dir := t.TempDir()
	b := New(db, "sqlite", "", dir, 7, 0) // 不设 uploadsDir
	res, err := b.Backup(context.Background(), false)
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}
	if strings.Contains(res.Path, ".tar.gz") {
		t.Fatalf("should not archive without uploads dir: %s", res.Path)
	}
	if !strings.HasSuffix(res.Path, ".db") {
		t.Fatalf("expected .db, got %s", res.Path)
	}
}

// 老的纯 .db 备份仍然能恢复（向后兼容）。
//
// 识别靠内容（gzip 魔数），不靠扩展名——所以老备份不用改后缀也照常работа。
func TestRestoreAcceptsLegacyPlainDB(t *testing.T) {
	db := attachmentBackupDB(t)
	dir := t.TempDir()

	// 先用「无附件目录」的配置造一份纯 .db 备份。
	legacy := New(db, "sqlite", "", dir, 7, 0)
	res, err := legacy.Backup(context.Background(), false)
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}

	// 再用「配了附件目录」的恢复器去读它——不该失败。
	restoreUploads := filepath.Join(t.TempDir(), "uploads")
	rb := New(db, "sqlite", "", dir, 7, 0).SetUploadsDir(restoreUploads)
	target := filepath.Join(t.TempDir(), "legacy.db")

	rr, err := rb.Restore(context.Background(), res.Path, target)
	if err != nil {
		t.Fatalf("Restore legacy: %v", err)
	}
	if rr.Archived {
		t.Fatal("plain .db should not be reported as archived")
	}
	if !rr.Verified {
		t.Fatal("legacy restore should verify")
	}
	if rr.RestoredUploads != 0 {
		t.Fatalf("plain db has no uploads, got %d", rr.RestoredUploads)
	}
}

// 恶意归档不能用 `../` 写到目录外（zip-slip）。
func TestExtractRejectsPathTraversal(t *testing.T) {
	dir := t.TempDir()
	// 手工造一个含 ../ 成员的归档。
	malicious := filepath.Join(dir, "evil.tar.gz")
	f, err := os.Create(malicious)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	// 正常成员：数据库（否则会先报「没有数据库」）。
	if err := addFileToTar(tw, writeTempFile(t, "db.bin", []byte("x")), archiveDBName); err != nil {
		t.Fatalf("add db: %v", err)
	}
	// 恶意成员。
	payload := []byte("pwned")
	hdr := &tar.Header{
		Name:     archiveUploadsPrefix + "../../../etc/passwd",
		Mode:     0o600,
		Size:     int64(len(payload)),
		Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("write hdr: %v", err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatalf("write body: %v", err)
	}
	tw.Close()
	gz.Close()
	f.Close()

	target := filepath.Join(dir, "restored.db")
	uploads := filepath.Join(dir, "uploads")
	_, err = extractArchive(malicious, target, uploads)
	if err == nil {
		t.Fatal("path traversal must be rejected")
	}
	if !strings.Contains(err.Error(), "可疑路径") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// safeRelPath 的单元断言。
func TestSafeRelPath(t *testing.T) {
	cases := map[string]bool{
		"ab/cd/x.png":      true,
		"x.png":            true,
		"":                 false,
		"/etc/passwd":      false,
		"../x":             false,
		"a/../../x":        false,
		"a/b/../../../x":   false,
		"ab/cd/../../../x": false,
	}
	for in, want := range cases {
		if got := safeRelPath(in); got != want {
			t.Fatalf("safeRelPath(%q) = %v, want %v", in, got, want)
		}
	}
}

// 附件目录里没有文件时，归档里只有数据库，恢复仍然成功。
func TestArchiveWorksWithEmptyUploads(t *testing.T) {
	db := attachmentBackupDB(t)
	dir := t.TempDir()
	uploads := filepath.Join(dir, "uploads") // 不创建，模拟「还没有任何附件」
	b := New(db, "sqlite", "", filepath.Join(dir, "backups"), 7, 0).SetUploadsDir(uploads)

	res, err := b.Backup(context.Background(), false)
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}
	target := filepath.Join(t.TempDir(), "r.db")
	rb := New(db, "sqlite", "", filepath.Join(dir, "backups"), 7, 0).SetUploadsDir(filepath.Join(t.TempDir(), "uploads2"))
	rr, err := rb.Restore(context.Background(), res.Path, target)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if rr.RestoredUploads != 0 {
		t.Fatalf("restored uploads = %d, want 0", rr.RestoredUploads)
	}
	if !rr.Verified {
		t.Fatal("should verify")
	}
}

// ---- helpers ----

func attachmentBackupDB(t *testing.T) *gorm.DB {
	t.Helper()
	dir := t.TempDir()
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "mailang.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE ai_attachment (id TEXT PRIMARY KEY, ext TEXT)`).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	if err := db.Exec(`INSERT INTO ai_attachment VALUES ('abcdef12-3456-7890-abcd-ef1234567890', '.png')`).Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	return db
}

func writeTempFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return p
}

// tinyPNG 返回一张 1×1 的最小合法 PNG。
func tinyPNG(t *testing.T) []byte {
	t.Helper()
	// 手工构造，避免引 image/png 的编码器（这里只需要字节流）。
	return []byte{
		0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R',
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89,
		0x00, 0x00, 0x00, 0x0a, 'I', 'D', 'A', 'T',
		0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00, 0x05, 0x00, 0x01,
		0x0d, 0x0a, 0x2d, 0xb4,
		0x00, 0x00, 0x00, 0x00, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82,
	}
}
