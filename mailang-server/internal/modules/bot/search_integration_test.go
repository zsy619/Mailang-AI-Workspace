package bot_test

import (
	"context"
	"fmt"
	"sort"
	"testing"

	"github.com/google/uuid"
	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/platform/database"
	"github.com/mailang/mailang-server/internal/platform/search"
	"github.com/mailang/mailang-server/internal/platform/security"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/mailang/mailang-server/internal/platform/dbtime"
)

// newSearchFixture 建一个**跑过全部迁移**的库（含 FTS 索引），并填入测试语料。
//
// 必须跑迁移：搜索的两阶段依赖迁移 19 建出的 ai_bot_fts。
// 用 AutoMigrate 建的库没有它，测出来的就只是纯 LIKE 路径。
func newSearchFixture(t *testing.T) (*botmod.Service, *gorm.DB, string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/search.db"), &gorm.Config{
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

	// 语料：刻意混入 2 字 / 3 字 / 4 字中文、含通配符的、含 FTS 语法的。
	corpus := []struct{ name, desc, tags string }{
		{"技术分析专家", "代码审查与架构评估", "研发,架构"},
		{"产品策略顾问", "需求拆解与竞品分析", "产品,增长"},
		{"文案润色师", "把草稿改成通顺的文案", "写作"},
		{"麦浪 助手", "麦浪平台的日常问答助手", "日常"},
		{"深度解析器", "深度解析日志与指标", "运维"},
		{"机器人管家", "管理机器人集群", "运维,机器人"},
		{"Bot alpha", "first bot", "alpha"},
		{"Bot beta", "second bot", "beta"},
		{"100% 折扣 Bot", "百分号在名字里", "促销"},
		{"foo-bar Bot", "连字符在名字里", "test"},
		{"a_b Bot", "下划线在名字里", "test"},
		// 下面两个是**诱饵**：只有通配符**没被转义**时才会被搜出来。
		// 没有它们，「转义」这件事测不出来（测试会在两种实现下都通过）。
		{"1000 Bot", "含 100 但不含百分号", "promo"},
		{"axb Bot", "a 与 b 中间任意一个字符", "test"},
	}
	for i, c := range corpus {
		bot := &botmod.Bot{
			ID: fmt.Sprintf("s-%03d", i), WorkspaceID: wsID,
			Name: c.name, Description: c.desc, Tags: c.tags,
			Avatar: "🤖", Temperature: 0.7, MaxTokens: 4096,
		}
		if err := db.Create(bot).Error; err != nil {
			t.Fatalf("seed bot %q: %v", c.name, err)
		}
	}
	return bots, db, wsID
}

// namesFor 拉出某个查询下的全部名字（按名字排序，便于比较集合）。
func namesFor(t *testing.T, bots *botmod.Service, wsID, q string) []string {
	t.Helper()
	page, err := bots.ListPage(context.Background(), wsID, q, 200, "")
	if err != nil {
		t.Fatalf("list q=%q: %v", q, err)
	}
	out := make([]string, 0, len(page.Items))
	for _, it := range page.Items {
		out = append(out, it.Name)
	}
	sort.Strings(out)
	return out
}

// likeOnly 是**参照实现**：直接用纯 LIKE 查一遍。
//
// 它代表改动前的语义。任何加索引的版本都必须与它结果完全相同。
func likeOnly(t *testing.T, db *gorm.DB, wsID, q string) []string {
	t.Helper()
	var rows []struct{ Name string }
	if err := db.Raw(
		`SELECT name FROM ai_bot WHERE workspace_id = ?
		 AND (name LIKE ? ESCAPE '\' OR description LIKE ? ESCAPE '\' OR tags LIKE ? ESCAPE '\')`,
		wsID, search.LikePattern(q), search.LikePattern(q), search.LikePattern(q),
	).Scan(&rows).Error; err != nil {
		t.Fatalf("like reference q=%q: %v", q, err)
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Name)
	}
	sort.Strings(out)
	return out
}

// **最重要的一条**：加索引后的搜索结果必须与纯 LIKE 完全一致。
//
// 这条测试覆盖三类最容易出问题的查询：
//   - 2 字中文（"麦浪" "深度" "解析"）：trigram 一个都命中不了，
//     必须靠「粗筛不可用 → 退回 LIKE」这条路径救回来
//   - 含通配符（"100%" "a_b"）：必须转义，否则会变成模式匹配
//   - 含 FTS 语法字符（"foo-bar"）：必须包成短语，否则被当语法
func TestSearchResultsMatchPureLike(t *testing.T) {
	bots, db, wsID := newSearchFixture(t)

	queries := []string{
		// 2 字中文：trigram 覆盖不到
		"麦浪", "深度", "解析", "机器人", "文案",
		// 3 字及以上中文
		"深度解析", "技术分析", "机器人管家", "麦浪平台",
		// 英文与混合
		"Bot", "bot", "alpha", "Bot beta",
		// 通配符（必须被转义成字面量）
		"100%", "a_b", "_b",
		// FTS 语法字符（必须被包成短语）
		"foo-bar", "foo", "bar",
		// 命中多个字段
		"运维", "研发",
		// 无结果
		"绝对不存在的词",
	}
	for _, q := range queries {
		got := namesFor(t, bots, wsID, q)
		want := likeOnly(t, db, wsID, q)
		if len(got) != len(want) {
			t.Errorf("q=%q: got %d results %v, want %d %v", q, len(got), got, len(want), want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("q=%q: result mismatch\n got %v\nwant %v", q, got, want)
				break
			}
		}
	}
}

// 2 字中文必须能搜到（这是 trigram 会「吃掉」结果的那个场景）。
func TestSearchFindsTwoCharacterChinese(t *testing.T) {
	bots, _, wsID := newSearchFixture(t)

	got := namesFor(t, bots, wsID, "麦浪")
	if len(got) != 1 || got[0] != "麦浪 助手" {
		t.Fatalf(`q="麦浪" got %v, want ["麦浪 助手"]`, got)
	}
	got = namesFor(t, bots, wsID, "深度")
	if len(got) != 1 || got[0] != "深度解析器" {
		t.Fatalf(`q="深度" got %v, want ["深度解析器"]`, got)
	}
}

// 通配符必须被当字面量。
//
// 不转义的话 `100%` 会变成「含 100 就行」，`a_b` 的 `_` 会匹配任意单字符
// —— 两个都会搜出无关结果（语料里放了 `1000 Bot` 与 `axb Bot` 作诱饵）。
//
// 这里**先删掉 FTS 表**再查：FTS 粗筛会顺手把这些诱饵过滤掉
// （trigram 词条 `"100%"` 不含 `1000`），从而掩盖转义 bug。
// 要测的是 LIKE 路径，就得让 FTS 退出。
func TestSearchTreatsWildcardsLiterally(t *testing.T) {
	bots, db, wsID := newSearchFixture(t)

	// 让 Service 首次探测时看到「没有 FTS 表」→ 走纯 LIKE 路径。
	if db.Migrator().HasTable("ai_bot_fts") {
		if err := db.Exec(`DROP TABLE ai_bot_fts`).Error; err != nil {
			t.Fatalf("drop fts: %v", err)
		}
	}

	if got := namesFor(t, bots, wsID, "100%"); len(got) != 1 || got[0] != "100% 折扣 Bot" {
		t.Fatalf(`q="100%%" got %v, want only the bot whose name really contains it`, got)
	}
	if got := namesFor(t, bots, wsID, "a_b"); len(got) != 1 || got[0] != "a_b Bot" {
		t.Fatalf(`q="a_b" got %v, want only the literal match`, got)
	}
	for _, name := range namesFor(t, bots, wsID, "a_b") {
		if name != "a_b Bot" {
			t.Fatalf("q=%q matched %q — wildcard was not escaped", "a_b", name)
		}
	}
}

// 新建 / 改名 / 删除之后，搜索索引必须同步。
//
// 外部内容表**不会**自动同步：漏一个触发器，索引就变成过期快照
// （改了名字搜不到、删了 Bot 还能搜出来）。
func TestSearchIndexFollowsWrites(t *testing.T) {
	bots, db, wsID := newSearchFixture(t)
	ctx := context.Background()

	// 新建 → 可搜到。
	created, err := bots.Create(ctx, wsID, botmod.Input{Name: "全新的独特名字"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := namesFor(t, bots, wsID, "独特名字"); len(got) != 1 {
		t.Fatalf("newly created bot not searchable: %v", got)
	}

	// 改名 → 旧名搜不到，新名搜得到。
	newName := "改名之后的标题"
	if _, err := bots.Update(ctx, created.ID, botmod.Input{Name: newName}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if got := namesFor(t, bots, wsID, "独特名字"); len(got) != 0 {
		t.Fatalf("old name still searchable after rename: %v", got)
	}
	if got := namesFor(t, bots, wsID, "改名之后"); len(got) != 1 {
		t.Fatalf("new name not searchable after rename: %v", got)
	}

	// 删除 → 搜不到。
	if err := bots.Delete(ctx, created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got := namesFor(t, bots, wsID, "改名之后"); len(got) != 0 {
		t.Fatalf("deleted bot still searchable: %v", got)
	}
	_ = db
}
