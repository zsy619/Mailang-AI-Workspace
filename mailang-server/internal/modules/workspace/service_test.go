package workspace_test

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/mailang/mailang-server/internal/modules/bot"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	skillmod "github.com/mailang/mailang-server/internal/modules/skill"
	wsmod "github.com/mailang/mailang-server/internal/modules/workspace"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"github.com/mailang/mailang-server/internal/platform/security"
)

func openDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/ws.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&wsmod.Workspace{}, &wsmod.Member{},
		&modelmod.Provider{}, &modelmod.Model{}, &modelmod.ModelConfig{},
		&bot.Bot{}, &bot.Revision{}, &convmod.Conversation{}, &convmod.Message{}, &convmod.MessagePart{},
		&skillmod.Skill{}, &skillmod.BotSkill{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestCreateUpdateDeleteAndIsolation(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	svc := wsmod.NewService(db)
	cipher, _ := security.NewCipher("test-secret")
	models := modelmod.NewService(db, cipher)
	bots := bot.NewService(db, models, nil)
	convs := convmod.NewService(db, bots)
	bots = bot.NewService(db, models, convs)

	owner := uuid.NewString()
	first, err := svc.Create(ctx, owner, wsmod.CreateInput{Name: "默认空间", Description: "第一个"})
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	second, err := svc.Create(ctx, owner, wsmod.CreateInput{Name: "项目空间", Description: "第二个"})
	if err != nil {
		t.Fatalf("create second: %v", err)
	}

	members, err := svc.ListMembers(ctx, second.ID)
	if err != nil || len(members) != 1 || members[0].Role != "owner" {
		t.Fatalf("owner member missing: %+v %v", members, err)
	}

	provider := &modelmod.Provider{ID: uuid.NewString(), Name: "Mock", Protocol: "mock"}
	if err := db.Create(provider).Error; err != nil {
		t.Fatalf("provider: %v", err)
	}
	if err := models.EnsureWorkspaceDefaults(ctx, second.ID); err != nil {
		t.Fatalf("defaults: %v", err)
	}
	cfgs, err := models.Configs(ctx, second.ID)
	if err != nil || len(cfgs) != 3 {
		t.Fatalf("expected 3 default configs, got %d %v", len(cfgs), err)
	}

	created, err := bots.Create(ctx, second.ID, bot.Input{Name: "空间 Bot"})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	if created.WorkspaceID != second.ID {
		t.Fatalf("bot workspace = %s", created.WorkspaceID)
	}
	listed, err := bots.List(ctx, first.ID, "", 20)
	if err != nil {
		t.Fatalf("list first: %v", err)
	}
	if len(listed) != 0 {
		t.Fatalf("bot leaked into first workspace: %+v", listed)
	}

	name := "项目空间改名"
	updated, err := svc.Update(ctx, second.ID, wsmod.UpdateInput{Name: &name})
	if err != nil || updated.Name != name {
		t.Fatalf("update: %+v %v", updated, err)
	}

	resolved, err := svc.Resolve(ctx, second.ID)
	if err != nil || resolved.ID != second.ID {
		t.Fatalf("resolve: %+v %v", resolved, err)
	}

	if err := svc.Delete(ctx, first.ID); err != nil {
		t.Fatalf("delete first: %v", err)
	}
	if err := svc.Delete(ctx, second.ID); err == nil {
		t.Fatal("expected last workspace delete to fail")
	}
	left, err := svc.List(ctx)
	if err != nil || len(left) != 1 || left[0].ID != second.ID {
		t.Fatalf("remaining: %+v %v", left, err)
	}
	still, err := bots.List(ctx, second.ID, "", 20)
	if err != nil || len(still) != 1 {
		t.Fatalf("second workspace bots after deleting first: %+v %v", still, err)
	}
}
