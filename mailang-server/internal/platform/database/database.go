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
	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	chatmod "github.com/mailang/mailang-server/internal/modules/chat"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
	idmod "github.com/mailang/mailang-server/internal/modules/identity"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	skillmod "github.com/mailang/mailang-server/internal/modules/skill"
	wsmod "github.com/mailang/mailang-server/internal/modules/workspace"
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
		dialector = sqlite.Open(cfg.DBDSN)
	}

	logMode := logger.Warn
	if cfg.Env == "dev" {
		logMode = logger.Error
	}
	db, err := gorm.Open(dialector, &gorm.Config{
		Logger:                                   logger.Default.LogMode(logMode),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		return nil, fmt.Errorf("connect database: %w", err)
	}
	assignUUIDs(db)
	if err := Migrate(db); err != nil {
		return nil, err
	}
	return db, nil
}

func Migrate(db *gorm.DB) error {
	return db.AutoMigrate(
		&idmod.User{},
		&wsmod.Workspace{},
		&wsmod.Member{},
		&modelmod.Provider{},
		&modelmod.Model{},
		&modelmod.ModelConfig{},
		&botmod.Bot{},
		&convmod.Conversation{},
		&convmod.Message{},
		&convmod.MessagePart{},
		&skillmod.Skill{},
		// ai_run：跨实例取消通道（详见 chat/runstore.go）
		&chatmod.Run{},
	)
}

// EnsureDir is exported for the worker binary's convenience.
func EnsureDir(path string) error { return os.MkdirAll(path, 0o755) }

var _ = time.Now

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
