package database

import (
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	wsmod "github.com/mailang/mailang-server/internal/modules/workspace"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/t.db"), &gorm.Config{
		NowFunc: UTCNow,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	assignUUIDs(db)
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// Regression: services that build entities without an explicit ID must still get
// a UUID. An empty primary key silently collides on the second insert.
func TestCreateAssignsUUIDPrimaryKeys(t *testing.T) {
	db := testDB(t)

	ws := &wsmod.Workspace{Name: "空间 A"}
	bot := &botmod.Bot{Name: "Bot A"}
	cfg := &modelmod.ModelConfig{ModelCode: "qwen-plus", DisplayName: "Qwen"}
	conv := &convmod.Conversation{Title: "会话 A"}

	for _, row := range []any{ws, bot, cfg, conv} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}

	for name, id := range map[string]string{
		"workspace":    ws.ID,
		"bot":          bot.ID,
		"modelconfig":  cfg.ID,
		"conversation": conv.ID,
	} {
		if id == "" {
			t.Fatalf("%s got an empty primary key", name)
		}
		if _, err := uuid.Parse(id); err != nil {
			t.Fatalf("%s id is not a UUID: %q", name, id)
		}
	}

	// Two entities of the same type must not collide.
	second := &wsmod.Workspace{Name: "空间 B"}
	if err := db.Create(second).Error; err != nil {
		t.Fatalf("second workspace should not collide: %v", err)
	}
	if second.ID == ws.ID {
		t.Fatal("second workspace reused the first id")
	}
}

func TestExplicitIDIsPreserved(t *testing.T) {
	db := testDB(t)
	seedID := "00000000-0000-4000-8000-00000000beef"
	ws := &wsmod.Workspace{ID: seedID, Name: "固定 ID"}
	if err := db.Create(ws).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	if ws.ID != seedID {
		t.Fatalf("explicit id overwritten: %q", ws.ID)
	}
}
