// Package backup 提供进程内的定时备份。
//
// 为什么不用宿主 cron：
//   - 不能跨平台（macOS 用 launchd，Linux 用 crontab）
//   - 在 Docker 里容器内通常没有 cron
//   - 和服务的生命周期脱节，服务停了备份还在跑，反之亦然
//
// SQLite 用 VACUUM INTO 做在线一致拷贝：它由 SQLite 自己处理 WAL 与并发写，
// 比 cp 主文件安全（cp 会丢掉未 checkpoint 的提交）。
//
// PostgreSQL 无法在进程内可靠转储（需要 pg_dump），因此这里明确拒绝并提示
// 改用 scripts/backup.sh + 宿主定时任务——宁可说清楚，也不做一个半成品。
package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/mailang/mailang-server/internal/platform/security"
)

type Result struct {
	Path      string   `json:"path"`
	SizeBytes int64    `json:"size_bytes"`
	SHA256    string   `json:"sha256"`
	Removed   []string `json:"removed"`
	// Encrypted 报告这份备份是否已加密。
	Encrypted bool `json:"encrypted"`
}

type Backuper struct {
	db *gorm.DB
	// DSN 是 SQLite 文件路径；只有 sqlite 驱动才支持进程内备份。
	driver string
	dsn    string
	dir    string
	keep   int
	// Interval 为定时备份间隔；<=0 表示关闭定时（手动仍可用）。
	Interval time.Duration
	// cipher 用于加密备份文件。
	//
	// 为 nil 时**不加密**——但那只在测试与显式配置下才会发生。
	// 生产装配必须传（见 app.go）。
	cipher *security.FileCipher
	// uploadsDir 是附件目录。非空时备份会打成 tar.gz（库 + 附件）。
	//
	// 为空时只备份数据库——那样恢复后历史图片会 404。
	// 所以生产装配必须设（见 app.go）。
	uploadsDir string
}

func New(db *gorm.DB, driver, dsn, dir string, keep int, interval time.Duration) *Backuper {
	return &Backuper{db: db, driver: driver, dsn: dsn, dir: dir, keep: keep, Interval: interval}
}

// SetCipher 注入文件加密器。
//
// 不设置的话备份是明文——这是**不安全**的默认值，
// 但保留它是为了让「不加密的备份」仍然是一个明确可达的选择
// （比如本地开发想快点，或者用户自己要导出一份明文核对）。
func (b *Backuper) SetCipher(c *security.FileCipher) *Backuper {
	b.cipher = c
	return b
}

// SetUploadsDir 让备份把附件目录一起打进去。
//
// 不设的话只备份 `.db`：恢复后消息里的图片会 404。
func (b *Backuper) SetUploadsDir(dir string) *Backuper {
	b.uploadsDir = dir
	return b
}

// Encrypted 报告备份是否加密。
func (b *Backuper) Encrypted() bool {
	return b.cipher != nil
}

func (b *Backuper) Supported() bool {
	return b.driver == "sqlite"
}

// Backup 立即执行一次备份。dryRun 只报告将要做什么。
func (b *Backuper) Backup(ctx context.Context, dryRun bool) (Result, error) {
	if !b.Supported() {
		return Result{}, fmt.Errorf("进程内备份仅支持 sqlite（当前驱动 %s）；PostgreSQL 请用 scripts/backup.sh 配合宿主定时任务", b.driver)
	}
	if err := os.MkdirAll(b.dir, 0o755); err != nil {
		return Result{}, fmt.Errorf("create backup dir: %w", err)
	}

	stamp := time.Now().Format("20060102-150405")
	// 明文快照先写到临时文件：它是加密的输入。
	//
	// 注意这个临时文件**短暂存在于磁盘上**——加密必须在快照生成之后做，
	// 否则就没法用 SQLite 的在线备份机制拿到一致快照了。
	// 加密完成后立刻删除，窗口是一瞬间。
	plainPath := filepath.Join(b.dir, fmt.Sprintf(".mailang-%s.db.plain", stamp))
	target := filepath.Join(b.dir, fmt.Sprintf("mailang-%s.db", stamp))
	if b.uploadsDir != "" {
		// 有附件就打成归档：库 + uploads/ 在同一个文件里，
		// 不然恢复时「库回来了、图没了」。
		target = filepath.Join(b.dir, fmt.Sprintf("mailang-%s.tar.gz", stamp))
	}
	if b.cipher != nil {
		target = security.EncryptedPath(target)
	}
	if dryRun {
		return Result{Path: target, Encrypted: b.cipher != nil}, nil
	}

	// VACUUM INTO 不接受参数占位符，需要把路径转成字面量；单引号要转义。
	literal := strings.ReplaceAll(plainPath, "'", "''")
	if err := b.db.WithContext(ctx).Exec("VACUUM INTO '" + literal + "'").Error; err != nil {
		os.Remove(plainPath)
		return Result{}, fmt.Errorf("vacuum into backup: %w", err)
	}
	// VACUUM INTO 之后目录里不会有 -wal/-shm，但清理一次更稳妥
	os.Remove(plainPath + "-wal")
	os.Remove(plainPath + "-shm")

	// 校验：坏备份比没备份更危险
	if err := verifySQLite(plainPath); err != nil {
		os.Remove(plainPath)
		return Result{}, fmt.Errorf("verify backup: %w", err)
	}

	// 配了附件目录就先打成 tar.gz。归档里包含 uploads/，
	// 这样恢复是「库 + 图」一起回来。
	payload := plainPath
	if b.uploadsDir != "" {
		archivePath := filepath.Join(b.dir, fmt.Sprintf(".mailang-%s.tar.gz.plain", stamp))
		if err := writeArchive(archivePath, plainPath, b.uploadsDir); err != nil {
			os.Remove(plainPath)
			os.Remove(archivePath)
			return Result{}, fmt.Errorf("build archive: %w", err)
		}
		// 数据库快照已经进归档，单独那份删掉。
		os.Remove(plainPath)
		payload = archivePath
	}

	if b.cipher != nil {
		// 加密。
		if err := b.cipher.EncryptFile(payload, target); err != nil {
			os.Remove(payload)
			return Result{}, fmt.Errorf("encrypt backup: %w", err)
		}
		// 明文快照必须删掉——留着它等于没加密。
		if err := os.Remove(payload); err != nil {
			// 删不掉是严重问题：明文还在盘上。
			return Result{}, fmt.Errorf("encrypt backup succeeded but plaintext snapshot could not be removed: %w", err)
		}
	} else {
		// 未配置加密器：把明文载荷移到最终位置。
		if err := os.Rename(payload, target); err != nil {
			os.Remove(payload)
			return Result{}, fmt.Errorf("finalize backup: %w", err)
		}
	}

	// 校验和算的是**最终文件**（加密后的）：这样 sha256 能验证的就是用户手上那份。
	sum, size, err := hashFile(target)
	if err != nil {
		return Result{}, fmt.Errorf("hash backup: %w", err)
	}
	if err := os.WriteFile(target+".sha256", []byte(sum+"  "+filepath.Base(target)+"\n"), 0o644); err != nil {
		return Result{}, fmt.Errorf("write checksum: %w", err)
	}

	removed, err := b.prune()
	if err != nil {
		// 清理失败不该让备份本身算失败：文件已经生成且校验通过
		log.Printf("[mailang] 旧备份清理失败: %v", err)
	}
	return Result{Path: target, SizeBytes: size, SHA256: sum, Removed: removed, Encrypted: b.cipher != nil}, nil
}

func verifySQLite(path string) error {
	check, err := gorm.Open(sqlite.Open(path), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return err
	}
	sqlDB, err := check.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()

	var result string
	if err := check.Raw("PRAGMA integrity_check").Scan(&result).Error; err != nil {
		return err
	}
	if strings.TrimSpace(result) != "ok" {
		return fmt.Errorf("integrity_check = %q", result)
	}
	return nil
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()

	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), size, nil
}

// prune 只保留最近 keep 份（0 或负数表示不限制）。
func (b *Backuper) prune() ([]string, error) {
	if b.keep <= 0 {
		return nil, nil
	}
	entries, err := os.ReadDir(b.dir)
	if err != nil {
		return nil, err
	}

	type item struct {
		path string
		mod  time.Time
	}
	var files []item
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		// 只认备份文件：明文 .db 与加密 .db.enc 都是。
		if !isBackupFileName(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, item{path: filepath.Join(b.dir, e.Name()), mod: info.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })

	var removed []string
	for i, f := range files {
		if i < b.keep {
			continue
		}
		if err := os.Remove(f.path); err == nil {
			removed = append(removed, filepath.Base(f.path))
		}
		os.Remove(f.path + ".sha256")
	}
	return removed, nil
}

// isBackupFileName 判断文件名是不是一份备份。
//
// 四种形态都算：
//   - mailang-…-083000.db            （纯库，未加密）
//   - mailang-…-083000.db.enc        （纯库，加密）
//   - mailang-…-083000.tar.gz        （库 + 附件，未加密）
//   - mailang-…-083000.tar.gz.enc    （库 + 附件，加密）
//
// 临时明文载荷（以 `.` 开头）**不算**——那是加密/打包过程中的中间产物，
// 不该被当成一份备份保留。
func isBackupFileName(name string) bool {
	if strings.HasPrefix(name, ".") {
		return false
	}
	if !strings.HasPrefix(name, "mailang-") {
		return false
	}
	for _, suffix := range []string{".db", ".db.enc", ".tar.gz", ".tar.gz.enc"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// Start 启动定时备份。返回停止函数。
//
// 启动时先检查「最新备份是否已超过间隔」：如果超过就立刻补一次，
// 避免服务重启导致备份被无限推迟。
func (b *Backuper) Start(ctx context.Context) func() {
	if !b.Supported() {
		log.Printf("[mailang] 进程内定时备份不可用（驱动 %s），请用 scripts/backup.sh + 宿主定时任务", b.driver)
		return func() {}
	}
	if b.Interval <= 0 {
		return func() {}
	}

	done := make(chan struct{})
	go func() {
		if b.stale() {
			b.runAndLog(ctx, "启动")
		}
		ticker := time.NewTicker(b.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				b.runAndLog(ctx, "定时")
			}
		}
	}()

	var stopped bool
	return func() {
		if stopped {
			return
		}
		stopped = true
		close(done)
	}
}

// stale 判断是否该补一次备份。
func (b *Backuper) stale() bool {
	entries, err := os.ReadDir(b.dir)
	if err != nil {
		return true
	}
	var latest time.Time
	for _, e := range entries {
		if e.IsDir() || !isBackupFileName(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	if latest.IsZero() {
		return true
	}
	return time.Since(latest) >= b.Interval
}

func (b *Backuper) runAndLog(ctx context.Context, trigger string) {
	res, err := b.Backup(ctx, false)
	if err != nil {
		log.Printf("[mailang] 备份失败（%s）: %v", trigger, err)
		return
	}
	mb := float64(res.SizeBytes) / (1024 * 1024)
	log.Printf("[mailang] 备份完成（%s）: %s（%.2f MB，sha256 %s…）",
		trigger, filepath.Base(res.Path), mb, res.SHA256[:12])
	if len(res.Removed) > 0 {
		log.Printf("[mailang] 清理旧备份 %d 份（保留最近 %d 份）", len(res.Removed), b.keep)
	}
}
