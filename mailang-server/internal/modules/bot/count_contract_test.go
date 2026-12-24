package bot_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/glebarez/sqlite"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"github.com/mailang/mailang-server/internal/platform/security"
)

func nowUTC() time.Time { return time.Now().UTC() }

// newCountFixture 构造「Bot + 会话」两个模块都接好的夹具。
func newCountFixture(t *testing.T) (*botmod.Service, *gorm.DB, string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/count.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&modelmod.Provider{}, &modelmod.Model{}, &modelmod.ModelConfig{},
		&botmod.Bot{}, &botmod.Revision{},
		&convmod.Conversation{}, &convmod.Message{}, &convmod.MessagePart{},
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
		Temperature: 0.7, MaxTokens: 4096, IsDefault: true,
	}
	for _, row := range []any{provider, model, cfg} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	return bots, db, wsID
}

// registerCountWatcher 数「逐个 Bot 查会话数」这类查询的次数。
//
// 它抓的是 `SELECT count(*) FROM ai_conversation WHERE bot_id = ?` ——
// 也就是批量计数漏掉某个 Bot 时触发的回退查询。
func registerCountWatcher(db *gorm.DB, counter *int) {
	db.Callback().Query().After("gorm:query").Register("test:count_watch", func(tx *gorm.DB) {
		if tx.Statement == nil {
			return
		}
		sql := tx.Statement.SQL.String()
		if len(sql) >= 12 && sql[:12] == "SELECT count" && contains(sql, "bot_id") {
			*counter++
		}
	})
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// 零会话的 Bot 也必须有正确的 conversation_count。
//
// 真实事故：批量计数用 `GROUP BY bot_id`，只返回「有会话」的 Bot。
// 零会话的 Bot 不在结果里 → 调用方当成「没查到」→ 逐行补 COUNT。
// 实测 1703 个 Bot 里 1500 个零会话 Bot 各触发一次查询，
// 51703 个 Bot 时是 51500 次——列表接口的 SQL 数直接等于 Bot 数。
func TestBotListCountsIncludeBotsWithoutConversations(t *testing.T) {
	bots, db, wsID := newCountFixture(t)
	ctx := context.Background()

	// 3 个零会话 Bot + 1 个有 2 个会话的 Bot。
	for _, name := range []string{"零会话 A", "零会话 B", "零会话 C"} {
		if _, err := bots.Create(ctx, wsID, botmod.Input{Name: name}); err != nil {
			t.Fatalf("create bot %s: %v", name, err)
		}
	}
	withConv, err := bots.Create(ctx, wsID, botmod.Input{Name: "有两个会话"})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	for i := 0; i < 2; i++ {
		conv := &convmod.Conversation{
			ID: uuid.NewString(), WorkspaceID: wsID, BotID: withConv.ID,
			UserID: uuid.NewString(), Title: "会话", CreatedAt: nowUTC(), UpdatedAt: nowUTC(),
		}
		if err := db.Create(conv).Error; err != nil {
			t.Fatalf("create conv: %v", err)
		}
	}

	items, err := bots.List(ctx, wsID, "", 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 4 {
		t.Fatalf("got %d bots, want 4", len(items))
	}
	for _, item := range items {
		want := int64(0)
		if item.ID == withConv.ID {
			want = 2
		}
		if item.ConversationCount != want {
			t.Errorf("bot %q conversation_count = %d, want %d",
				item.Name, item.ConversationCount, want)
		}
	}
}

// 列表里的逐行 COUNT 回退必须为 0 次。
//
// 这条锁的是**机制**而不只是结果：即使计数结果碰巧正确，
// 只要底层还在逐个 Bot 查询，SQL 数就会等于 Bot 数。
func TestBotListDoesNotFallBackToPerBotCount(t *testing.T) {
	bots, db, wsID := newCountFixture(t)
	ctx := context.Background()

	// 20 个零会话 Bot —— 足以让逐行回退在计数上现形。
	for i := 0; i < 20; i++ {
		if _, err := bots.Create(ctx, wsID, botmod.Input{Name: "Bot " + string(rune('A'+i))}); err != nil {
			t.Fatalf("create bot: %v", err)
		}
	}

	var countQueries int
	registerCountWatcher(db, &countQueries)

	if _, err := bots.List(ctx, wsID, "", 0); err != nil {
		t.Fatalf("list: %v", err)
	}
	if countQueries != 0 {
		t.Fatalf("bot.List issued %d per-bot COUNT queries, want 0", countQueries)
	}
}
