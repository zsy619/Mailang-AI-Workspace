package database

import (
	"testing"
	"time"

	"github.com/mailang/mailang-server/internal/config"
)

// SQLite 必须被限制成**单写连接**。
//
// 理由见 pool.go 的注释：SQLite 同一时刻只能有一个写事务，
// 放宽连接数只会让多个写者在 SQLite 层互相等锁 ——
// 实测尾部延迟差 26 倍（max 26.9ms vs 1.03ms）。
//
// 这条测试锁住「不会被无意改回多连接」。
func TestSQLitePoolIsSingleWriter(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/pool.db")
	// openTestDB 只做 gorm.Open，不走 configurePool —— 这里显式调一次。
	if err := configurePool(db, "sqlite"); err != nil {
		t.Fatalf("configurePool: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB: %v", err)
	}
	if got := sqlDB.Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("MaxOpenConnections = %d, want 1（SQLite 单写者）", got)
	}
}

// PostgreSQL 不该被限制成单连接（它是多写者数据库）。
//
// 这里只验证参数计算，不连真实 PG：configurePool 对 PG 只调 setter，
// 用一个 SQLite 连接也能验证「上限不是 1」这一点。
func TestPostgresPoolAllowsConcurrency(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/pool2.db")
	if err := configurePool(db, "postgres"); err != nil {
		t.Fatalf("configurePool: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB: %v", err)
	}
	if got := sqlDB.Stats().MaxOpenConnections; got <= 1 {
		t.Fatalf("MaxOpenConnections = %d, want > 1（PG 允许多写者）", got)
	}
	// 也不该无限制。
	if got := sqlDB.Stats().MaxOpenConnections; got > 64 {
		t.Fatalf("MaxOpenConnections = %d, 上限过高（会把 PG 连接数打满）", got)
	}
}

// 连接池参数必须真的生效在 Open() 的产物上（端到端）。
func TestOpenAppliesPoolSettings(t *testing.T) {
	cfg := &config.Config{
		Env:       "dev",
		DBDriver:  "sqlite",
		DBDSN:     t.TempDir() + "/pool3.db",
		SecretKey: config.DefaultSecretKey,
	}
	db, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	}()

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB: %v", err)
	}
	if got := sqlDB.Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("MaxOpenConnections = %d, want 1", got)
	}
	_ = time.Second
}
