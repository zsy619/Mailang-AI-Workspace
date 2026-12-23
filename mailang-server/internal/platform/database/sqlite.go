package database

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// SQLite  Pragmas
//
// WAL 是 D-02 的核心：默认的 rollback journal 模式下，只要有一个写事务在跑，
// 读请求就会拿到 "database is locked"。WAL 允许读写并发，是有多个 SSE 流的
// 工作台的必需品。
//
// busy_timeout 给瞬时锁竞争一个等待窗口，避免直接报错。
var sqlitePragmas = []string{
	"journal_mode = WAL",
	"busy_timeout = 5000",
	"synchronous = NORMAL",
	"foreign_keys = ON",
}

// WithSQLitePragmas 把 pragma 追加到 DSN。
//
// modernc 驱动的写法是 ?_pragma=NAME(VALUE)，多个用 & 连接。
// 用户显式在 DSN 里给了 pragma 时不重复注入，避免覆盖他们的选择。
func WithSQLitePragmas(dsn string) string {
	if strings.Contains(dsn, "_pragma=") {
		return dsn
	}
	params := make([]string, 0, len(sqlitePragmas))
	for _, p := range sqlitePragmas {
		// "journal_mode = WAL" → "_pragma=journal_mode(WAL)"
		name, value, ok := strings.Cut(p, "=")
		if !ok {
			continue
		}
		params = append(params, "_pragma="+strings.TrimSpace(name)+"("+strings.TrimSpace(value)+")")
	}
	separator := "?"
	if strings.Contains(dsn, "?") {
		separator = "&"
	}
	return dsn + separator + strings.Join(params, "&")
}

// ApplyPragmas 在连接建立后确认关键 pragma 真的生效。
//
// journal_mode 是写进数据库文件的持久设置，执行一次即可；
// 但如果数据库处于 rollback 模式（例如被其他工具创建），仅靠 DSN 静默失败
// 会让人以为已经开启。这里显式校验并返回可诊断的错误。
func ApplyPragmas(db *gorm.DB) error {
	var mode string
	if err := db.Raw("PRAGMA journal_mode").Scan(&mode).Error; err != nil {
		return fmt.Errorf("read journal_mode: %w", err)
	}
	if !strings.EqualFold(mode, "wal") {
		// 显式切换一次；某些情况下（如同时有其他连接）需要重试
		if err := db.Exec("PRAGMA journal_mode = WAL").Error; err != nil {
			return fmt.Errorf("enable WAL: %w", err)
		}
		if err := db.Raw("PRAGMA journal_mode").Scan(&mode).Error; err != nil {
			return fmt.Errorf("re-read journal_mode: %w", err)
		}
		if !strings.EqualFold(mode, "wal") {
			return fmt.Errorf("sqlite journal_mode is %q, want wal", mode)
		}
	}

	if err := db.Exec("PRAGMA busy_timeout = 5000").Error; err != nil {
		return fmt.Errorf("set busy_timeout: %w", err)
	}
	return nil
}

// SQLiteJournalMode 供启动日志与测试读取当前模式。
func SQLiteJournalMode(db *gorm.DB) (string, error) {
	var mode string
	err := db.Raw("PRAGMA journal_mode").Scan(&mode).Error
	return mode, err
}
