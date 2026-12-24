package conversation_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/glebarez/sqlite"

	"github.com/mailang/mailang-server/internal/modules/bot"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"github.com/mailang/mailang-server/internal/platform/security"
)

func newCountsFixture(t *testing.T) (*convmod.Service, *gorm.DB, string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/counts.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&modelmod.Provider{}, &modelmod.Model{}, &modelmod.ModelConfig{},
		&bot.Bot{}, &bot.Revision{},
		&convmod.Conversation{}, &convmod.Message{}, &convmod.MessagePart{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cipher, _ := security.NewCipher("test-secret")
	configs := modelmod.NewService(db, cipher)
	bots := bot.NewService(db, configs, nil)
	convs := convmod.NewService(db, bots)
	bots = bot.NewService(db, configs, convs)

	wsID := uuid.NewString()
	provider := &modelmod.Provider{ID: uuid.NewString(), Name: "演示", Protocol: "mock"}
	model := &modelmod.Model{
		ID: uuid.NewString(), ProviderID: provider.ID,
		ModelCode: "mailang-demo", DisplayName: "演示模型", Capabilities: "streaming",
	}
	cfg := &modelmod.ModelConfig{
		ID: uuid.NewString(), WorkspaceID: wsID, ProviderID: provider.ID, ModelID: model.ID,
		ModelCode: model.ModelCode, DisplayName: model.DisplayName, Enabled: true,
		Temperature: 0.7, MaxTokens: 4096, IsDefault: true,
	}
	for _, row := range []any{provider, model, cfg} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	return convs, db, wsID
}

// CountsByBot 必须为**每个**传入的 id 返回一条目。
//
// 这是 bot.CountBatch 的硬契约。真实事故：
// 实现用 `GROUP BY bot_id`，只返回「有会话」的 Bot。
// 零会话的 Bot 不在结果里 → 调用方当成「没查到」→ 逐行补 COUNT。
// 实测 1703 个 Bot 里 1500 个零会话 Bot 各触发一次查询，
// 51703 个 Bot 时是 51500 次——列表接口的 SQL 数直接等于 Bot 数。
//
// 契约必须由实现方保证：调用方不该为「查不到」兜底。
func TestCountsByBotCoversEveryRequestedID(t *testing.T) {
	convs, db, wsID := newCountsFixture(t)
	ctx := context.Background()

	// 3 个 Bot：两个零会话，一个有 2 个会话。
	botIDs := make([]string, 0, 3)
	for _, name := range []string{"A", "B", "C"} {
		bot := &bot.Bot{
			ID: uuid.NewString(), WorkspaceID: wsID, Name: name,
			CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		}
		if err := db.Create(bot).Error; err != nil {
			t.Fatalf("create bot: %v", err)
		}
		botIDs = append(botIDs, bot.ID)
	}
	for i := 0; i < 2; i++ {
		conv := &convmod.Conversation{
			ID: uuid.NewString(), WorkspaceID: wsID, BotID: botIDs[2],
			UserID: uuid.NewString(), Title: "会话",
			CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		}
		if err := db.Create(conv).Error; err != nil {
			t.Fatalf("create conv: %v", err)
		}
	}

	counts, err := convs.CountsByBot(ctx, botIDs)
	if err != nil {
		t.Fatalf("CountsByBot: %v", err)
	}
	if len(counts) != len(botIDs) {
		t.Fatalf("got %d entries for %d ids: %v", len(counts), len(botIDs), counts)
	}
	for _, id := range botIDs {
		want := int64(0)
		if id == botIDs[2] {
			want = 2
		}
		got, ok := counts[id]
		if !ok {
			t.Errorf("id %s missing from result (must be present with value 0)", id)
			continue
		}
		if got != want {
			t.Errorf("id %s count = %d, want %d", id, got, want)
		}
	}
}

// 软删除的会话不计入 Bot 的会话数。
//
// 会话删除是软删除（DeletedAt），Gorm 会自动把它从普通查询里过滤掉。
// 批量计数必须与单条计数（CountByBot）口径一致，
// 否则列表上会显示一个已经被删掉的会话。
func TestCountsByBotExcludesSoftDeletedConversations(t *testing.T) {
	convs, db, wsID := newCountsFixture(t)
	ctx := context.Background()

	botID := uuid.NewString()
	bot := &bot.Bot{
		ID: botID, WorkspaceID: wsID, Name: "唯一 Bot",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	if err := db.Create(bot).Error; err != nil {
		t.Fatalf("create bot: %v", err)
	}

	live := &convmod.Conversation{
		ID: uuid.NewString(), WorkspaceID: wsID, BotID: botID,
		UserID: uuid.NewString(), Title: "活的",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	dead := &convmod.Conversation{
		ID: uuid.NewString(), WorkspaceID: wsID, BotID: botID,
		UserID: uuid.NewString(), Title: "删了的",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	for _, c := range []*convmod.Conversation{live, dead} {
		if err := db.Create(c).Error; err != nil {
			t.Fatalf("create conv: %v", err)
		}
	}
	if err := db.Delete(dead).Error; err != nil {
		t.Fatalf("soft delete: %v", err)
	}

	counts, err := convs.CountsByBot(ctx, []string{botID})
	if err != nil {
		t.Fatalf("CountsByBot: %v", err)
	}
	if got := counts[botID]; got != 1 {
		t.Fatalf("batch count = %d, want 1 (soft-deleted must not count)", got)
	}

	single, err := convs.CountByBot(ctx, botID)
	if err != nil {
		t.Fatalf("CountByBot: %v", err)
	}
	if single != counts[botID] {
		t.Fatalf("batch (%d) and single (%d) counts disagree", counts[botID], single)
	}
}
