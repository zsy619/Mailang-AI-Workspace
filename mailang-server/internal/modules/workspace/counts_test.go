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
	idmod "github.com/mailang/mailang-server/internal/modules/identity"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	wsmod "github.com/mailang/mailang-server/internal/modules/workspace"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"github.com/mailang/mailang-server/internal/platform/security"
)

// A-03：列表页每个空间原来触发 3 次 COUNT（Bot / 会话 / 成员）。
// 批量路径必须给出与逐个查询完全一致的结果，且查询次数与空间数无关。
func TestToDTOsMatchesPerWorkspaceCounts(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/ws.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&idmod.User{}, &wsmod.Workspace{}, &wsmod.Member{},
		&modelmod.Provider{}, &modelmod.Model{}, &modelmod.ModelConfig{},
		&bot.Bot{}, &bot.Revision{}, &convmod.Conversation{}, &convmod.Message{}, &convmod.MessagePart{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	cipher, _ := security.NewCipher("test-secret")
	configs := modelmod.NewService(db, cipher)
	bots := bot.NewService(db, configs, nil)
	convs := convmod.NewService(db, bots)
	bots = bot.NewService(db, configs, convs)
	wsSvc := wsmod.NewService(db)
	ctx := context.Background()

	user := &idmod.User{ID: uuid.NewString(), Username: "u", Nickname: "U"}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}

	// 3 个空间，Bot / 会话 / 成员数量各不相同，其中一个空间全为 0。
	counts := []struct{ bots, convs, members int }{
		{2, 3, 1},
		{0, 0, 1},
		{1, 0, 2},
	}

	spaces := make([]wsmod.Workspace, 0, len(counts))
	wantBots := make([]int64, len(counts))
	wantConvs := make([]int64, len(counts))
	for i, want := range counts {
		ws := wsmod.Workspace{ID: uuid.NewString(), Name: "空间" + string(rune('A'+i)), OwnerID: user.ID}
		if err := db.Create(&ws).Error; err != nil {
			t.Fatalf("seed workspace: %v", err)
		}
		spaces = append(spaces, ws)

		for m := 0; m < want.members; m++ {
			if err := db.Create(&wsmod.Member{
				ID: uuid.NewString(), WorkspaceID: ws.ID, UserID: uuid.NewString(), Role: "member",
			}).Error; err != nil {
				t.Fatalf("seed member: %v", err)
			}
		}
		for b := 0; b < want.bots; b++ {
			if _, err := bots.Create(ctx, ws.ID, bot.Input{Name: uuid.NewString()[:8]}); err != nil {
				t.Fatalf("create bot: %v", err)
			}
		}
		// 会话必须挂在真实 Bot 上，因此宿主 Bot 也计入该空间的 Bot 数。
		wantBots[i] = int64(want.bots)
		wantConvs[i] = int64(want.convs)
		var botID string
		if want.convs > 0 {
			bot, err := bots.Create(ctx, ws.ID, bot.Input{Name: "会话宿主" + string(rune('A'+i))})
			if err != nil {
				t.Fatalf("create host bot: %v", err)
			}
			botID = bot.ID
			wantBots[i]++
		}
		for c := 0; c < want.convs; c++ {
			if _, err := convs.Create(ctx, ws.ID, user.ID, convmod.CreateInput{BotID: botID}); err != nil {
				t.Fatalf("create conversation: %v", err)
			}
		}
	}

	batch := wsSvc.ToDTOs(ctx, spaces, bots, convs)
	if len(batch) != len(spaces) {
		t.Fatalf("expected %d DTOs, got %d", len(spaces), len(batch))
	}

	for i, want := range counts {
		got := batch[i]
		if got.ID != spaces[i].ID {
			t.Fatalf("order changed: index %d has id %s, want %s", i, got.ID, spaces[i].ID)
		}
		// 逐个查询的结果作为期望值，批量结果必须与之一致。
		single := wsSvc.ToDTO(ctx, &spaces[i], bots, convs)
		if got.BotCount != single.BotCount || got.ConversationCount != single.ConversationCount || got.MemberCount != single.MemberCount {
			t.Fatalf("workspace %d: batch=%+v single=%+v", i, got, single)
		}
		if got.BotCount != wantBots[i] {
			t.Fatalf("workspace %d bots = %d, want %d", i, got.BotCount, wantBots[i])
		}
		if got.ConversationCount != wantConvs[i] {
			t.Fatalf("workspace %d conversations = %d, want %d", i, got.ConversationCount, wantConvs[i])
		}
		if got.MemberCount != int64(want.members) {
			t.Fatalf("workspace %d members = %d, want %d", i, got.MemberCount, want.members)
		}
	}
}

func TestToDTOsHandlesEmptyList(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/empty.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	wsSvc := wsmod.NewService(db)

	out := wsSvc.ToDTOs(context.Background(), nil, nil, nil)
	if out == nil || len(out) != 0 {
		t.Fatalf("empty input should produce an empty slice, got %#v", out)
	}
}
