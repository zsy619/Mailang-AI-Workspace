package conversation_test

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/platform/database"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"github.com/mailang/mailang-server/internal/platform/search"
	"github.com/mailang/mailang-server/internal/platform/security"
)

// newSearchFixture 建一个**跑过全部迁移**的库（含会话 FTS 索引）并填语料。
//
// 必须跑迁移而不是 AutoMigrate：搜索的两阶段依赖迁移 20 建出的
// ai_conversation_fts。用 AutoMigrate 建库测到的只是纯 LIKE 路径。
func newSearchFixture(t *testing.T) (*convmod.Service, *gorm.DB, string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/convsearch.db"), &gorm.Config{
		Logger:  logger.Default.LogMode(logger.Silent),
		NowFunc: dbtime.Now,
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := database.Migrate(db); err != nil {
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

	// 造一个真实 Bot：conversation.Create 会校验 bot 存在且属于同空间，
	// 而语料里的会话是直接插库的（不走 Create），所以先补上这一行。
	realBot := &botmod.Bot{
		ID: "bot-1", WorkspaceID: wsID, Name: "测试 Bot",
		Avatar: "🤖", Temperature: 0.7, MaxTokens: 4096,
	}
	if err := db.Create(realBot).Error; err != nil {
		t.Fatalf("seed bot: %v", err)
	}

	// 语料：混入 2 字 / 3 字 / 4 字中文、含通配符、含 FTS 语法字符。
	titles := []string{
		"评估 Go Hertz 模块拆分方案",
		"Q1 内容策略复盘",
		"润色这段产品文案",
		"机器人集群巡检记录",
		"深度解析日志与指标",
		"100% 折扣活动的复盘",
		"foo-bar 命名讨论",
		"1000 次调用的性能分析",
		"axb 字段含义确认",
	}
	base := time.Now().UTC()
	for i, title := range titles {
		conv := &convmod.Conversation{
			ID: fmt.Sprintf("cs-%03d", i), WorkspaceID: wsID,
			BotID: "bot-1", UserID: "user-1", Title: title,
			LastMessageAt: base.Add(time.Duration(i) * time.Minute),
			CreatedAt:     base.Add(time.Duration(i) * time.Minute),
			UpdatedAt:     base.Add(time.Duration(i) * time.Minute),
		}
		if err := db.Create(conv).Error; err != nil {
			t.Fatalf("seed conv %q: %v", title, err)
		}
	}
	return convs, db, wsID
}

// titlesFor 拉出某个查询下的全部标题（排序后便于比较集合）。
func titlesFor(t *testing.T, convs *convmod.Service, wsID, q string) []string {
	t.Helper()
	page, err := convs.ListPage(context.Background(), wsID, "", q, 100, "")
	if err != nil {
		t.Fatalf("list q=%q: %v", q, err)
	}
	out := make([]string, 0, len(page.Items))
	for _, it := range page.Items {
		out = append(out, it.Title)
	}
	sort.Strings(out)
	return out
}

// likeOnly 是**参照实现**：直接用纯 LIKE 查一遍（改动前的语义）。
func likeOnly(t *testing.T, db *gorm.DB, wsID, q string) []string {
	t.Helper()
	var rows []struct{ Title string }
	if err := db.Raw(
		`SELECT title FROM ai_conversation
		 WHERE workspace_id = ? AND deleted_at IS NULL AND title LIKE ? ESCAPE '\'`,
		wsID, search.LikePattern(q),
	).Scan(&rows).Error; err != nil {
		t.Fatalf("like reference q=%q: %v", q, err)
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Title)
	}
	sort.Strings(out)
	return out
}

// **最重要的一条**：加索引后的搜索结果必须与纯 LIKE 完全一致。
func TestConversationSearchMatchesPureLike(t *testing.T) {
	convs, db, wsID := newSearchFixture(t)

	queries := []string{
		// 2 字中文（trigram 覆盖不到，必须走 LIKE 退路）
		"策略", "文案", "解析", "拆分",
		// 3 字及以上
		"内容策略", "深度解析", "机器人集群", "模块拆分",
		// 英文与混合
		"Hertz", "hertz", "Go Her",
		// 通配符（必须被转义成字面量；语料里有 1000 与 axb 作诱饵）
		"100%", "a_b",
		// FTS 语法字符
		"foo-bar", "foo",
		// 无结果
		"绝对不存在的标题",
	}
	for _, q := range queries {
		got := titlesFor(t, convs, wsID, q)
		want := likeOnly(t, db, wsID, q)
		if len(got) != len(want) {
			t.Errorf("q=%q: got %d %v, want %d %v", q, len(got), got, len(want), want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("q=%q mismatch\n got %v\nwant %v", q, got, want)
				break
			}
		}
	}
}

// 2 字中文必须能搜到（trigram 会「吃掉」结果的那个场景）。
func TestConversationSearchFindsTwoCharacterChinese(t *testing.T) {
	convs, _, wsID := newSearchFixture(t)

	got := titlesFor(t, convs, wsID, "策略")
	if len(got) != 1 || got[0] != "Q1 内容策略复盘" {
		t.Fatalf(`q="策略" got %v`, got)
	}
	got = titlesFor(t, convs, wsID, "文案")
	if len(got) != 1 || got[0] != "润色这段产品文案" {
		t.Fatalf(`q="文案" got %v`, got)
	}
}

// 通配符必须被当字面量。
//
// 语料里放了 `1000 次调用的性能分析` / `axb 字段含义确认` 作诱饵：
// 只有不转义时它们才会被 `100%` / `a_b` 搜出来。
//
// 这里先 drop 掉 FTS 表再查：粗筛会顺手过滤掉诱饵，掩盖转义问题。
func TestConversationSearchTreatsWildcardsLiterally(t *testing.T) {
	convs, db, wsID := newSearchFixture(t)

	if db.Migrator().HasTable("ai_conversation_fts") {
		if err := db.Exec(`DROP TABLE ai_conversation_fts`).Error; err != nil {
			t.Fatalf("drop fts: %v", err)
		}
	}

	if got := titlesFor(t, convs, wsID, "100%"); len(got) != 1 || got[0] != "100% 折扣活动的复盘" {
		t.Fatalf(`q="100%%" got %v, want only the literal match`, got)
	}
	if got := titlesFor(t, convs, wsID, "a_b"); len(got) != 0 {
		// 语料里没有真含 "a_b" 的标题，但 "axb 字段含义确认" 会被未转义的 _ 命中。
		t.Fatalf(`q="a_b" got %v, want none (axb must not match)`, got)
	}
}

// 搜索索引必须跟着写入走（含软删除 —— 它是 UPDATE，不是 DELETE）。
func TestConversationSearchIndexFollowsWrites(t *testing.T) {
	convs, db, wsID := newSearchFixture(t)
	ctx := context.Background()

	// 新建 → 可搜到。
	created, err := convs.Create(ctx, wsID, "user-1", convmod.CreateInput{
		BotID: "bot-1", Title: "全新的独特会话名",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := titlesFor(t, convs, wsID, "独特会话"); len(got) != 1 {
		t.Fatalf("newly created conversation not searchable: %v", got)
	}

	// 改名 → 旧名搜不到，新名搜得到。
	if _, err := convs.Update(ctx, created.ID, convmod.UpdateInput{Title: sp("改名之后的标题")}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if got := titlesFor(t, convs, wsID, "独特会话"); len(got) != 0 {
		t.Fatalf("old title still searchable after rename: %v", got)
	}
	if got := titlesFor(t, convs, wsID, "改名之后"); len(got) != 1 {
		t.Fatalf("new title not searchable after rename: %v", got)
	}

	// 软删除 → 搜不到（软删除是 UPDATE deleted_at，走 au 触发器）。
	if err := convs.Delete(ctx, created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got := titlesFor(t, convs, wsID, "改名之后"); len(got) != 0 {
		t.Fatalf("soft-deleted conversation still searchable: %v", got)
	}
	_ = db
}

func sp(s string) *string { return &s }
