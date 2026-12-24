package bot_test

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
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"github.com/mailang/mailang-server/internal/platform/security"
)

// newPageFixture 造一个带 N 个 Bot 的空间。
func newPageFixture(t *testing.T, n int) (*botmod.Service, *gorm.DB, string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/page.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&modelmod.Provider{}, &modelmod.Model{}, &modelmod.ModelConfig{},
		&botmod.Bot{}, &botmod.Revision{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cipher, _ := security.NewCipher("test-secret")
	configs := modelmod.NewService(db, cipher)
	bots := botmod.NewService(db, configs, nil)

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

	// 直接插行（不走 Create）：要控制 updated_at 的顺序与并列情况。
	base := time.Now().UTC()
	for i := 0; i < n; i++ {
		bot := &botmod.Bot{
			ID: fmt.Sprintf("bot-%04d", i), WorkspaceID: wsID,
			Name: fmt.Sprintf("Bot %04d", i), Avatar: "🤖",
			Description: "描述", Temperature: 0.7, MaxTokens: 4096,
			CreatedAt: base.Add(time.Duration(i) * time.Second),
			UpdatedAt: base.Add(time.Duration(i) * time.Second),
		}
		if err := db.Create(bot).Error; err != nil {
			t.Fatalf("seed bot %d: %v", i, err)
		}
	}
	return bots, db, wsID
}

// 列表接口**不能**返回全量。
//
// 真实事故的形态：limit 不传时等于「返回全部」。
// 实测 51,703 个 Bot 的完整列表是 28.3 MB —— 单次 JSON.parse 47 ms，
// 而且完全不可分页。
//
// 这条测试锁住「没有任何参数组合能拿到全量」。
//
// 注意：夹到的上限（200）本身也是「不全量」——
// 500 个 Bot 时 200 ≠ 500。全量是「等于库里总数」。
func TestBotListNeverReturnsEverything(t *testing.T) {
	const total = 500
	bots, _, wsID := newPageFixture(t, total)
	ctx := context.Background()

	cases := []struct {
		name  string
		limit int
	}{
		{"no limit", 0},
		{"negative limit", -1},
		{"huge limit", 100000},
	}
	for _, c := range cases {
		page, err := bots.ListPage(ctx, wsID, "", c.limit, "")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(page.Items) >= total {
			t.Errorf("%s: got %d items — that is the whole table (%d)",
				c.name, len(page.Items), total)
		}
		if len(page.Items) == 0 {
			t.Errorf("%s: got no items", c.name)
		}
	}
	// 不传 limit 时用默认页大小。
	page, err := bots.ListPage(ctx, wsID, "", 0, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Items) != botmod.DefaultPageSize {
		t.Errorf("no limit: got %d items, want default %d",
			len(page.Items), botmod.DefaultPageSize)
	}
}

// limit 超过上限时被夹住。
func TestBotListClampsLimit(t *testing.T) {
	bots, _, wsID := newPageFixture(t, 500)
	ctx := context.Background()

	page, err := bots.ListPage(ctx, wsID, "", 100000, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Items) != botmod.MaxPageSize {
		t.Fatalf("got %d items, want %d (limit must be clamped)",
			len(page.Items), botmod.MaxPageSize)
	}
}

// 游标翻页：不重不漏。
//
// 这是游标分页的核心不变量。
// 漏一条或重复一条，比「慢一点」严重得多。
func TestBotListCursorPaginationCoversEverything(t *testing.T) {
	const total = 137
	bots, _, wsID := newPageFixture(t, total)
	ctx := context.Background()

	seen := map[string]bool{}
	order := []string{}
	cursor := ""
	pages := 0
	for {
		page, err := bots.ListPage(ctx, wsID, "", 20, cursor)
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		pages++
		if pages > 50 {
			t.Fatal("too many pages: cursor is not advancing")
		}
		for _, item := range page.Items {
			if seen[item.ID] {
				t.Fatalf("duplicate item %s (page %d)", item.ID, pages)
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
		t.Fatalf("got %d items across %d pages, want %d", len(seen), pages, total)
	}
}

// 排序键并列时，游标边界仍然确定（不重不漏）。
//
// 这是 tiebreaker 存在的理由：`updated_at` 不唯一。
// 实测 50,000 行里全部 updated_at 相同 ——
// 没有 tiebreaker 的话，同键的行会被分到两页或都漏掉。
func TestBotListCursorHandlesDuplicateSortKeys(t *testing.T) {
	bots, db, wsID := newPageFixture(t, 60)
	ctx := context.Background()

	// 把所有 updated_at 改成同一个值。
	same := time.Now().UTC()
	if err := db.Model(&botmod.Bot{}).Where("workspace_id = ?", wsID).
		Update("updated_at", same).Error; err != nil {
		t.Fatalf("flatten updated_at: %v", err)
	}

	seen := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		page, err := bots.ListPage(ctx, wsID, "", 7, cursor)
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		pages++
		if pages > 50 {
			t.Fatal("too many pages")
		}
		for _, item := range page.Items {
			if seen[item.ID] {
				t.Fatalf("duplicate item %s", item.ID)
			}
			seen[item.ID] = true
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != 60 {
		t.Fatalf("got %d items, want 60 (duplicate sort keys must not lose rows)", len(seen))
	}
}

// 最后一页不给游标（否则前端会一直显示「加载更多」）。
func TestBotListNoCursorOnLastPage(t *testing.T) {
	bots, _, wsID := newPageFixture(t, 10)
	ctx := context.Background()

	page, err := bots.ListPage(ctx, wsID, "", 50, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Items) != 10 {
		t.Fatalf("got %d items, want 10", len(page.Items))
	}
	if page.NextCursor != "" {
		t.Fatalf("next_cursor = %q, want empty on the last page", page.NextCursor)
	}
}

// 非法游标 → 从头开始（不报错）。
//
// 游标是客户端传来的：可能被篡改，也可能来自旧版本。
// 报错会让一个过期的链接变成死链。
func TestBotListIgnoresInvalidCursor(t *testing.T) {
	bots, _, wsID := newPageFixture(t, 30)
	ctx := context.Background()

	for _, bad := range []string{"not-base64!!", "eyJ2IjpbImJyb2tlbiJdfQ", "###"} {
		page, err := bots.ListPage(ctx, wsID, "", 10, bad)
		if err != nil {
			t.Fatalf("cursor %q should be ignored, got error: %v", bad, err)
		}
		if len(page.Items) != 10 {
			t.Fatalf("cursor %q: got %d items, want 10", bad, len(page.Items))
		}
	}
}

// 游标 + 搜索关键词要一起工作。
//
// 这条测试最初抓到了一个**真 bug**：游标里的时间戳用定长布局编码，
// 但数据库里存的时间戳精度是**不确定的**（实测 5 位小数 "…48.89939Z"），
// 定长布局解析不了 → 游标失效 → 第二页静默从头开始 → 看起来「翻页没反应」。
//
// 所以现在 DecodeTime 接受多种精度。
func TestBotListCursorWithSearch(t *testing.T) {
	bots, db, wsID := newPageFixture(t, 40)
	ctx := context.Background()

	// 让**全部** Bot 匹配关键词（简化断言：翻页要覆盖全部 40 条）。
	if err := db.Model(&botmod.Bot{}).Where("workspace_id = ?", wsID).
		Update("name", gorm.Expr("name || ' Odd'")).Error; err != nil {
		t.Fatalf("tag names: %v", err)
	}

	seen := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		page, err := bots.ListPage(ctx, wsID, "Odd", 5, cursor)
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		pages++
		if pages > 50 {
			t.Fatal("too many pages: cursor is not advancing")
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
	if len(seen) != 40 {
		t.Fatalf("got %d matches across %d pages, want 40", len(seen), pages)
	}
}
