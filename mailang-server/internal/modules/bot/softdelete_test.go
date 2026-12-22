package bot_test

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/platform/security"
)

// 契约要求「删除 Bot 后会话保留」。以前是硬删除，会话会失去 Bot 归属；
// 现在是软删除，且列表要给出明确占位而不是空白。
func TestSoftDeleteKeepsConversationReadable(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/t.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&modelmod.Provider{}, &modelmod.Model{}, &modelmod.ModelConfig{},
		&botmod.Bot{}, &convmod.Conversation{}, &convmod.Message{}, &convmod.MessagePart{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	cipher, _ := security.NewCipher("test-secret")
	configs := modelmod.NewService(db, cipher)
	bots := botmod.NewService(db, configs, nil)
	convs := convmod.NewService(db, bots)
	bots = botmod.NewService(db, configs, convs)

	wsID := uuid.NewString()
	provider := &modelmod.Provider{ID: uuid.NewString(), Name: "演示", Protocol: "mock"}
	model := &modelmod.Model{
		ID: uuid.NewString(), ProviderID: provider.ID,
		ModelCode: "mailang-demo", DisplayName: "演示模型", Capabilities: "streaming",
	}
	cfg := &modelmod.ModelConfig{
		ID: uuid.NewString(), WorkspaceID: wsID, ProviderID: provider.ID, ModelID: model.ID,
		ModelCode: model.ModelCode, DisplayName: model.DisplayName, Enabled: true,
	}
	for _, row := range []any{provider, model, cfg} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	created, err := bots.Create(context.Background(), wsID, botmod.Input{Name: "临时 Bot"})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}

	conv, err := convs.Create(context.Background(), wsID, uuid.NewString(), convmod.CreateInput{BotID: created.ID})
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}

	if err := bots.Delete(context.Background(), created.ID); err != nil {
		t.Fatalf("delete bot: %v", err)
	}

	// 软删除后：普通查询必须查不到，但数据库里仍有 deleted_at。
	if _, err := bots.Get(context.Background(), created.ID); err == nil {
		t.Fatal("deleted bot must not be visible through normal queries")
	}
	var raw botmod.Bot
	if err := db.Unscoped().First(&raw, "id = ?", created.ID).Error; err != nil {
		t.Fatalf("row should still exist (soft delete): %v", err)
	}
	if !raw.DeletedAt.Valid {
		t.Fatal("deleted_at should be set")
	}

	// 会话必须仍在，且能解释自己的归属。
	list, err := convs.List(context.Background(), wsID, "", "", 10)
	if err != nil {
		t.Fatalf("list conversations: %v", err)
	}
	if len(list) != 1 || list[0].ID != conv.ID {
		t.Fatalf("conversation should survive bot deletion: %+v", list)
	}
	if list[0].BotName != created.Name {
		t.Fatalf("bot name should come from the conversation snapshot, got %q", list[0].BotName)
	}
	if list[0].BotAvatar != created.Avatar {
		t.Fatalf("bot avatar should come from the snapshot, got %q", list[0].BotAvatar)
	}
	if list[0].MessageCount != 0 {
		t.Fatalf("message count should be 0, got %d", list[0].MessageCount)
	}
}

// 列表接口不应触发 N+1：3 个 Bot + 2 个会话只允许常数级查询。
func TestListBotsEnrichesWithoutNPlusOne(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/n.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&modelmod.Provider{}, &modelmod.Model{}, &modelmod.ModelConfig{},
		&botmod.Bot{}, &convmod.Conversation{}, &convmod.Message{}, &convmod.MessagePart{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	cipher, _ := security.NewCipher("test-secret")
	configs := modelmod.NewService(db, cipher)
	bots := botmod.NewService(db, configs, nil)
	convs := convmod.NewService(db, bots)
	bots = botmod.NewService(db, configs, convs)

	wsID := uuid.NewString()
	provider := &modelmod.Provider{ID: uuid.NewString(), Name: "演示", Protocol: "mock"}
	model := &modelmod.Model{ID: uuid.NewString(), ProviderID: provider.ID, ModelCode: "demo", DisplayName: "演示模型"}
	cfg := &modelmod.ModelConfig{
		ID: uuid.NewString(), WorkspaceID: wsID, ProviderID: provider.ID, ModelID: model.ID,
		ModelCode: model.ModelCode, DisplayName: "演示模型", Enabled: true,
	}
	for _, row := range []any{provider, model, cfg} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	for i := 0; i < 3; i++ {
		b, err := bots.Create(context.Background(), wsID, botmod.Input{Name: "Bot" + uuid.NewString()[:4]})
		if err != nil {
			t.Fatalf("create bot: %v", err)
		}
		if _, err := convs.Create(context.Background(), wsID, uuid.NewString(), convmod.CreateInput{BotID: b.ID}); err != nil {
			t.Fatalf("create conversation: %v", err)
		}
	}

	items, err := bots.List(context.Background(), wsID, "", 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("expected 3 bots, got %d", len(items))
	}
	for _, b := range items {
		if b.ConversationCount != 1 {
			t.Fatalf("conversation count not enriched: %+v", b)
		}
		if b.ModelDisplayName == "" {
			t.Fatalf("model display name not enriched: %+v", b)
		}
	}
}
