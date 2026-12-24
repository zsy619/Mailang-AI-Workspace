package conversation_test

import (
	"context"
	"fmt"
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

// newPageFixture 造一个带 N 个会话的空间。
func newPageFixture(t *testing.T, n int) (*convmod.Service, *gorm.DB, string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/convpage.db"), &gorm.Config{
		Logger:  logger.Default.LogMode(logger.Silent),
		NowFunc: dbtime.Now,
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

	// 直接插行：控制 last_message_at 的顺序与并列。
	base := time.Now().UTC()
	for i := 0; i < n; i++ {
		ts := base.Add(time.Duration(i) * time.Minute)
		conv := &convmod.Conversation{
			ID: fmt.Sprintf("conv-%04d", i), WorkspaceID: wsID,
			BotID: "bot-1", UserID: "user-1", Title: fmt.Sprintf("会话 %04d", i),
			LastMessageAt: ts, CreatedAt: ts, UpdatedAt: ts,
		}
		if err := db.Create(conv).Error; err != nil {
			t.Fatalf("seed conv %d: %v", i, err)
		}
	}
	return convs, db, wsID
}

// 会话列表**不能**返回全量。
func TestConversationListNeverReturnsEverything(t *testing.T) {
	const total = 200
	convs, _, wsID := newPageFixture(t, total)
	ctx := context.Background()

	for _, limit := range []int{0, -1, 100000} {
		page, err := convs.ListPage(ctx, wsID, "", "", limit, "")
		if err != nil {
			t.Fatalf("limit %d: %v", limit, err)
		}
		if len(page.Items) >= total {
			t.Errorf("limit %d: got %d items — that is the whole table", limit, len(page.Items))
		}
	}
	// 不传 limit 用默认页大小。
	page, err := convs.ListPage(ctx, wsID, "", "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != convmod.DefaultPageSize {
		t.Errorf("got %d, want default %d", len(page.Items), convmod.DefaultPageSize)
	}
}

// 游标翻页不重不漏。
func TestConversationListCursorPaginationCoversEverything(t *testing.T) {
	const total = 137
	convs, _, wsID := newPageFixture(t, total)
	ctx := context.Background()

	seen := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		page, err := convs.ListPage(ctx, wsID, "", "", 20, cursor)
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		pages++
		if pages > 50 {
			t.Fatal("too many pages")
		}
		for _, item := range page.Items {
			if seen[item.ID] {
				t.Fatalf("duplicate %s on page %d", item.ID, pages)
			}
			seen[item.ID] = true
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != total {
		t.Fatalf("got %d items across %d pages, want %d", len(seen), pages, total)
	}
}

// 置顶会话排在前面，且游标翻页仍不重不漏。
//
// 这是会话列表最特殊的语义：排序键的第一段是 pinned，
// 所以「下一页」的定义必须带着它 —— 否则置顶会话会被翻页翻丢。
func TestConversationListCursorHandlesPinned(t *testing.T) {
	const total = 60
	convs, db, wsID := newPageFixture(t, total)
	ctx := context.Background()

	// 置顶 5 个「最旧」的会话。
	// 若排序正确，它们应该排在最前面（尽管时间最早）。
	if err := db.Model(&convmod.Conversation{}).
		Where("workspace_id = ? AND id IN ?", wsID,
			[]string{"conv-0000", "conv-0001", "conv-0002", "conv-0003", "conv-0004"}).
		Update("pinned", true).Error; err != nil {
		t.Fatalf("pin: %v", err)
	}

	seen := map[string]bool{}
	order := []string{}
	cursor := ""
	pages := 0
	for {
		page, err := convs.ListPage(ctx, wsID, "", "", 7, cursor)
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		pages++
		if pages > 40 {
			t.Fatal("too many pages")
		}
		for _, item := range page.Items {
			if seen[item.ID] {
				t.Fatalf("duplicate %s", item.ID)
			}
			seen[item.ID] = true
			order = append(order, item.ID)
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != total {
		t.Fatalf("got %d items, want %d", len(seen), total)
	}
	// 前 5 个必须**正好**是被置顶的那一批（顺序由时间决定：
	// 置顶组内部按 last_message_at DESC，所以是 conv-0004 … conv-0000）。
	//
	// 这里断言的是**集合**而不是顺序：置顶规则保证「它们在前面」，
	// 而组内顺序由时间决定 —— 后者不是这条测试要锁的东西。
	pinnedFirst := map[string]bool{}
	for i := 0; i < 5; i++ {
		pinnedFirst[order[i]] = true
	}
	for i := 0; i < 5; i++ {
		want := fmt.Sprintf("conv-%04d", i)
		if !pinnedFirst[want] {
			t.Fatalf("pinned %s is not in the first 5 (got %v)", want, order[:5])
		}
	}
	// 未置顶的第一个必须比所有置顶的都晚（时间上更近）。
	if order[5] != "conv-0059" {
		t.Fatalf("first unpinned = %s, want conv-0059 (newest unpinned)", order[5])
	}
}

// 排序键并列时游标边界仍确定。
func TestConversationListCursorHandlesDuplicateSortKeys(t *testing.T) {
	const total = 50
	convs, db, wsID := newPageFixture(t, total)
	ctx := context.Background()

	same := time.Now().UTC()
	if err := db.Model(&convmod.Conversation{}).Where("workspace_id = ?", wsID).
		Updates(map[string]any{"last_message_at": same, "created_at": same}).Error; err != nil {
		t.Fatalf("flatten: %v", err)
	}

	seen := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		page, err := convs.ListPage(ctx, wsID, "", "", 6, cursor)
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		pages++
		if pages > 40 {
			t.Fatal("too many pages")
		}
		for _, item := range page.Items {
			if seen[item.ID] {
				t.Fatalf("duplicate %s", item.ID)
			}
			seen[item.ID] = true
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != total {
		t.Fatalf("got %d items, want %d (duplicate sort keys must not lose rows)", len(seen), total)
	}
}

// 非法游标 → 从头开始（不报错）。
func TestConversationListIgnoresInvalidCursor(t *testing.T) {
	convs, _, wsID := newPageFixture(t, 30)
	ctx := context.Background()

	for _, bad := range []string{"not-base64!!", "###", "eyJ2IjpbXX0"} {
		page, err := convs.ListPage(ctx, wsID, "", "", 10, bad)
		if err != nil {
			t.Fatalf("cursor %q should be ignored: %v", bad, err)
		}
		if len(page.Items) != 10 {
			t.Fatalf("cursor %q: got %d items, want 10", bad, len(page.Items))
		}
	}
}

// 软删除的会话不出现在列表里，也不影响游标。
func TestConversationListExcludesSoftDeleted(t *testing.T) {
	const total = 20
	convs, db, wsID := newPageFixture(t, total)
	ctx := context.Background()

	if err := db.Delete(&convmod.Conversation{}, "id = ?", "conv-0005").Error; err != nil {
		t.Fatalf("soft delete: %v", err)
	}

	seen := map[string]bool{}
	cursor := ""
	for {
		page, err := convs.ListPage(ctx, wsID, "", "", 6, cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			seen[item.ID] = true
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if seen["conv-0005"] {
		t.Fatal("soft-deleted conversation must not appear")
	}
	if len(seen) != total-1 {
		t.Fatalf("got %d items, want %d", len(seen), total-1)
	}
}
