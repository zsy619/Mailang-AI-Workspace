package models

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"github.com/mailang/mailang-server/internal/platform/security"
)

func newModelService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&Provider{}, &Model{}, &ModelConfig{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cipher, _ := security.NewCipher("test-secret")
	return NewService(db, cipher), db
}

// provider_id 曾经被静默忽略：请求"换成另一个供应商"看起来成功，实际没变。
func TestUpdateConfigSwitchesProvider(t *testing.T) {
	svc, db := newModelService(t)
	wsID := uuid.NewString()

	pa := &Provider{ID: uuid.NewString(), Name: "A", Protocol: "mock"}
	ma := &Model{ID: uuid.NewString(), ProviderID: pa.ID, ModelCode: "a-1", DisplayName: "A1"}
	pb := &Provider{ID: uuid.NewString(), Name: "B", Protocol: "openai", BaseURL: "https://b.example/v1"}
	mb := &Model{ID: uuid.NewString(), ProviderID: pb.ID, ModelCode: "b-1", DisplayName: "B1"}
	for _, row := range []any{pa, ma, pb, mb} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	created, err := svc.CreateConfig(context.Background(), wsID, ConfigInput{
		ProviderID: pa.ID, ModelCode: "a-1",
	})
	if err != nil {
		t.Fatalf("create config: %v", err)
	}

	updated, err := svc.UpdateConfig(context.Background(), wsID, created.ID, ConfigInput{
		ProviderID: pb.ID, ModelCode: "b-1",
	})
	if err != nil {
		t.Fatalf("update config: %v", err)
	}

	if updated.ProviderID != pb.ID {
		t.Fatalf("provider not switched: %s", updated.ProviderID)
	}
	if updated.ModelCode != "b-1" || updated.ModelID != mb.ID {
		t.Fatalf("model not re-resolved: code=%q modelID=%q", updated.ModelCode, updated.ModelID)
	}
	if updated.DisplayName != "B1" {
		t.Fatalf("display name should follow the new model, got %q", updated.DisplayName)
	}
	if updated.BaseURL != pb.BaseURL {
		t.Fatalf("base url should follow the new provider, got %q", updated.BaseURL)
	}
}

// 未登记的模型改为自动登记，而不是静默留下空 ModelID。
func TestUpdateConfigRegistersUnknownModel(t *testing.T) {
	svc, db := newModelService(t)
	wsID := uuid.NewString()

	p := &Provider{ID: uuid.NewString(), Name: "A", Protocol: "openai"}
	m := &Model{ID: uuid.NewString(), ProviderID: p.ID, ModelCode: "a-1", DisplayName: "A1"}
	for _, row := range []any{p, m} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	created, err := svc.CreateConfig(context.Background(), wsID, ConfigInput{ProviderID: p.ID, ModelCode: "a-1"})
	if err != nil {
		t.Fatalf("create config: %v", err)
	}

	updated, err := svc.UpdateConfig(context.Background(), wsID, created.ID, ConfigInput{ModelCode: "ollama-qwen"})
	if err != nil {
		t.Fatalf("unknown model should be auto-registered, got error: %v", err)
	}
	if updated.ModelID == "" {
		t.Fatal("model id must not stay empty")
	}
	if updated.ModelCode != "ollama-qwen" {
		t.Fatalf("model code = %q", updated.ModelCode)
	}

	var count int64
	if err := db.Model(&Model{}).Where("provider_id = ? AND model_code = ?", p.ID, "ollama-qwen").Count(&count).Error; err != nil {
		t.Fatalf("query model: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected the model to be registered once, got %d", count)
	}
}

func TestDisplayNamesBatch(t *testing.T) {
	svc, db := newModelService(t)
	wsID := uuid.NewString()

	p := &Provider{ID: uuid.NewString(), Name: "A", Protocol: "mock"}
	m := &Model{ID: uuid.NewString(), ProviderID: p.ID, ModelCode: "a-1", DisplayName: "A1"}
	if err := db.Create(p).Error; err != nil {
		t.Fatalf("seed provider: %v", err)
	}
	if err := db.Create(m).Error; err != nil {
		t.Fatalf("seed model: %v", err)
	}
	cfg, err := svc.CreateConfig(context.Background(), wsID, ConfigInput{ProviderID: p.ID, ModelCode: "a-1"})
	if err != nil {
		t.Fatalf("create config: %v", err)
	}

	names, err := svc.DisplayNames(context.Background(), []string{cfg.ID, "missing"})
	if err != nil {
		t.Fatalf("display names: %v", err)
	}
	if names[cfg.ID] == "" {
		t.Fatalf("expected a display name for %s, got %v", cfg.ID, names)
	}
	if _, ok := names["missing"]; ok {
		t.Fatal("unknown id should be absent")
	}
}

func TestDefaultConfigIsScopedByCategory(t *testing.T) {
	svc, db := newModelService(t)
	wsID := uuid.NewString()
	p := &Provider{ID: uuid.NewString(), Name: "A", Protocol: "mock"}
	chatModel := &Model{ID: uuid.NewString(), ProviderID: p.ID, ModelCode: "chat-1", DisplayName: "Chat", Category: CategoryChat}
	imageModel := &Model{ID: uuid.NewString(), ProviderID: p.ID, ModelCode: "img-1", DisplayName: "Image", Category: CategoryImage}
	for _, row := range []any{p, chatModel, imageModel} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	chatCfg, err := svc.CreateConfig(context.Background(), wsID, ConfigInput{ProviderID: p.ID, ModelCode: "chat-1", Category: CategoryChat})
	if err != nil {
		t.Fatalf("create chat config: %v", err)
	}
	imageCfg, err := svc.CreateConfig(context.Background(), wsID, ConfigInput{ProviderID: p.ID, ModelCode: "img-1", Category: CategoryImage})
	if err != nil {
		t.Fatalf("create image config: %v", err)
	}
	if !chatCfg.IsDefault || !imageCfg.IsDefault {
		t.Fatalf("first config of each category should become default: chat=%v image=%v", chatCfg.IsDefault, imageCfg.IsDefault)
	}

	defChat, err := svc.DefaultConfig(context.Background(), wsID)
	if err != nil {
		t.Fatalf("default chat: %v", err)
	}
	if defChat.ID != chatCfg.ID {
		t.Fatalf("chat default resolved to %s, want %s", defChat.ID, chatCfg.ID)
	}
	if _, err := svc.RequireConfig(context.Background(), wsID, imageCfg.ID, CategoryChat); err == nil {
		t.Fatal("image config must not pass chat category check")
	}
}
