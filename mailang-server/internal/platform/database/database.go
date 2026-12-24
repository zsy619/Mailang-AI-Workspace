package database

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/mailang/mailang-server/internal/config"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
)

// Open connects to the configured database and runs versioned-in-code
// migrations. SQLite is the zero-dependency default; PostgreSQL is the
// production target (same schema, same Gorm models).
func Open(cfg *config.Config) (*gorm.DB, error) {
	var dialector gorm.Dialector
	switch cfg.DBDriver {
	case "postgres":
		dialector = postgres.Open(cfg.DBDSN)
	default:
		if dir := filepath.Dir(cfg.DBDSN); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create data dir: %w", err)
			}
		}
		// D-02：SQLite 必须开 WAL，否则「一个写 + 一个读」就会拿到 database is locked。
		dialector = sqlite.Open(WithSQLitePragmas(cfg.DBDSN))
	}

	logMode := logger.Warn
	if cfg.Env == "dev" {
		logMode = logger.Error
	}
	db, err := gorm.Open(dialector, &gorm.Config{
		Logger:                                   logger.Default.LogMode(logMode),
		DisableForeignKeyConstraintWhenMigrating: true,
		// NowFunc 必须返回 **UTC**（理由见 dbtime.Now 的注释）。
		NowFunc: dbtime.Now,
	})
	if err != nil {
		return nil, fmt.Errorf("connect database: %w", err)
	}
	assignUUIDs(db)

	if err := configurePool(db, cfg.DBDriver); err != nil {
		return nil, err
	}

	if cfg.DBDriver != "postgres" {
		// DSN 里的 pragma 是尽力而为：如果库被其他工具以 rollback 模式创建过，
		// 这里会显式校正并在失败时给出可诊断的错误，而不是静默降级。
		if err := ApplyPragmas(db); err != nil {
			return nil, fmt.Errorf("apply sqlite pragmas: %w", err)
		}
	}

	// D-01：版本化迁移（之前是每次启动 AutoMigrate，会隐式改表）。
	if err := Migrate(db); err != nil {
		return nil, err
	}
	return db, nil
}

// EnsureDir is exported for the worker binary's convenience.
func EnsureDir(path string) error { return os.MkdirAll(path, 0o755) }

var _ = time.Now

// UTCNow 是 Gorm 的 NowFunc：所有自动时间戳都用 UTC。
//
// 见 dbtime.Now 的注释（约定本体在那里）。
//
// @deprecated 新调用方请直接用 dbtime.Now。
func UTCNow() time.Time { return dbtime.Now() }

// assignUUIDs is a safety net: any entity with a string primary key named "ID"
// gets a UUID on create, even if a new service forgets to set one. Without this,
// a missed constructor field silently persists an empty primary key.
func assignUUIDs(db *gorm.DB) {
	db.Callback().Create().Before("gorm:create").Register("mailang:assign_uuid", func(tx *gorm.DB) {
		if tx.Statement.Schema == nil {
			return
		}
		rv := tx.Statement.ReflectValue
		if rv.Kind() != reflect.Struct {
			return
		}
		field := tx.Statement.Schema.LookUpField("ID")
		if field == nil || field.FieldType.Kind() != reflect.String {
			return
		}
		if _, isZero := field.ValueOf(tx.Statement.Context, rv); isZero {
			_ = field.Set(tx.Statement.Context, rv, uuid.NewString())
		}
	})
}

// ReconcileInterrupted marks messages left in a non-terminal state by a crash or
// a hard kill as failed. Without this they stay `streaming` forever and, worse,
// get fed back into the prompt as if they were real answers.
//
// Only rows older than staleAfter are touched, so restarting one instance does
// not clobber a run that another instance is still streaming.
func ReconcileInterrupted(db *gorm.DB, staleAfter time.Duration) (int64, error) {
	if staleAfter <= 0 {
		staleAfter = 2 * time.Minute
	}
	cutoff := time.Now().UTC().Add(-staleAfter)
	res := db.Model(&convmod.Message{}).
		Where("status IN ?", []string{"streaming", "pending"}).
		Where("updated_at < ?", cutoff).
		Updates(map[string]any{
			"status":     "failed",
			"error":      "服务重启，生成已中断",
			"updated_at": time.Now().UTC(),
		})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}
