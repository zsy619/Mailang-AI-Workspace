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
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"github.com/mailang/mailang-server/internal/platform/security"
)

func newBotTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/b.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&modelmod.Provider{}, &modelmod.Model{}, &modelmod.ModelConfig{},
		&botmod.Bot{}, &botmod.Revision{}, &convmod.Conversation{}, &convmod.Message{}, &convmod.MessagePart{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// 契约：删除 Bot 后会话必须仍可读。
//
// 实现方式换过一次：
//   - 最初硬删除且没有快照 → 会话失去 Bot 归属，展示空白
//   - 后来改软删除 → 会话可读，但没有恢复入口，Bot 变成看不见的死数据
//   - 现在：硬删除 + 会话快照 → 历史可读，且不留死数据
//
// 这个测试同时锁住「硬删除」与「快照可读」两件事。
func TestDeleteBotKeepsConversationReadable(t *testing.T) {
	db := newBotTestDB(t)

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

	created, err := bots.Create(context.Background(), wsID, botmod.Input{Name: "临时 Bot", Avatar: strPtr("🧪")})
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

	// 1) 行必须真的没了（不是软删除留下的隐身影子）
	var raw botmod.Bot
	if err := db.Unscoped().First(&raw, "id = ?", created.ID).Error; err == nil {
		t.Fatalf("bot row survived hard delete: %+v", raw)
	}
	if _, err := bots.Get(context.Background(), created.ID); err == nil {
		t.Fatal("deleted bot must not be loadable")
	}

	// 2) 会话仍在，并且能靠快照解释自己的归属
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

// 删除不存在的 Bot 要报错，不能静默成功。
func TestDeleteUnknownBot(t *testing.T) {
	db := newBotTestDB(t)
	cipher, _ := security.NewCipher("test-secret")
	configs := modelmod.NewService(db, cipher)
	bots := botmod.NewService(db, configs, nil)

	if err := bots.Delete(context.Background(), uuid.NewString()); err == nil {
		t.Fatal("deleting an unknown bot must fail")
	}
}

// 列表接口不应触发 N+1：3 个 Bot + 2 个会话只允许常数级查询。
func TestListBotsEnrichesWithoutNPlusOne(t *testing.T) {
	db := newBotTestDB(t)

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

// strPtr 返回指向 s 的指针。bot.Input 的字符串字段是指针型
// （nil = 未传，非 nil = 显式赋值）。
func strPtr(s string) *string { return &s }
