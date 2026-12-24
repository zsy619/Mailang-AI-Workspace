package search

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 这个文件测的是 Apply —— 两阶段的**调度逻辑**。
//
// 纯函数（LikePattern / FTSPhrase）已有测试，但那些只是零件：
// 「什么时候用粗筛、粗筛不可信时怎么退」全在 Apply 里。
// 退错了不会报错，只会**静默丢结果**。

// ---- fixture ----

type doc struct {
	ID   int64
	Name string
}

// dsnSeq 保证每次 newSearchDB 拿到不同的内存库。
//
// 不能用 t.Name()：同一个测试里调两次会共用同一个 shared-cache 内存库，
// 第二个建表就报 "table docs already exists"。
var dsnSeq int

// newSearchDB 建一个带 FTS5 trigram 索引的最小库。
//
// 建表语句与 internal/platform/database/fts.go 的 createSQLiteFTS 保持一致
// （外部内容表 + ai/ad/au 三个触发器）。这里手写而不是复用，是因为
// 那个函数在 database 包里未导出，而本测试要独立验证 search 包的行为。
func newSearchDB(t *testing.T) *gorm.DB {
	t.Helper()

	dsnSeq++
	dsn := fmt.Sprintf("file:searchtest%d_%d?mode=memory&cache=shared", dsnSeq, time.Now().UnixNano())
	db, err := gorm.Open(
		sqlite.Open(dsn),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)},
	)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			sqlDB.Close()
		}
	})

	stmts := []string{
		`CREATE TABLE docs (rowid INTEGER PRIMARY KEY, name TEXT)`,
		`CREATE VIRTUAL TABLE docs_fts USING fts5(
			name,
			content='docs', content_rowid='rowid',
			tokenize='trigram'
		)`,
		`CREATE TRIGGER docs_ai AFTER INSERT ON docs BEGIN
			INSERT INTO docs_fts (rowid, name) VALUES (new.rowid, new.name);
		END`,
		`CREATE TRIGGER docs_ad AFTER DELETE ON docs BEGIN
			INSERT INTO docs_fts (docs_fts, rowid, name) VALUES ('delete', old.rowid, old.name);
		END`,
		`CREATE TRIGGER docs_au AFTER UPDATE ON docs BEGIN
			INSERT INTO docs_fts (docs_fts, rowid, name) VALUES ('delete', old.rowid, old.name);
			INSERT INTO docs_fts (rowid, name) VALUES (new.rowid, new.name);
		END`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("schema (%s): %v", s[:40], err)
		}
	}
	return db
}

// seed 插入一批文档。
func seed(t *testing.T, db *gorm.DB, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := db.Exec(`INSERT INTO docs (name) VALUES (?)`, n).Error; err != nil {
			t.Fatalf("seed %q: %v", n, err)
		}
	}
}

func newIndex() *Index {
	return &Index{Table: "docs", FTSTable: "docs_fts", Columns: []string{"name"}}
}

// applyNames 用 Apply 查一遍，返回排序后的名字。
func applyNames(t *testing.T, db *gorm.DB, idx *Index, q string) []string {
	t.Helper()
	var rows []string
	query := idx.Apply(context.Background(), db, db.Table("docs"), q)
	if err := query.Order("name").Pluck("name", &rows).Error; err != nil {
		t.Fatalf("apply q=%q: %v", q, err)
	}
	return rows
}

// likeOnlyNames 是**参照实现**：纯 LIKE，没有任何索引参与。
func likeOnlyNames(t *testing.T, db *gorm.DB, q string) []string {
	t.Helper()
	var rows []string
	if err := db.Raw(
		`SELECT name FROM docs WHERE name LIKE ? ESCAPE '\'`, LikePattern(q),
	).Scan(&rows).Error; err != nil {
		t.Fatalf("like ref q=%q: %v", q, err)
	}
	sort.Strings(rows)
	return rows
}

// ftsHitNames 取粗筛命中的行（不经 LIKE 精筛），用来验证「粗筛 ⊇ 精筛」。
func ftsHitNames(t *testing.T, db *gorm.DB, q string) map[string]bool {
	t.Helper()
	phrase, usable := FTSPhrase(q)
	if !usable {
		return nil
	}
	var names []string
	if err := db.Raw(
		`SELECT d.name FROM docs d JOIN docs_fts f ON f.rowid = d.rowid WHERE docs_fts MATCH ?`,
		phrase,
	).Scan(&names).Error; err != nil {
		t.Fatalf("fts hits q=%q: %v", q, err)
	}
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
	}
	return set
}

// ---- 最要紧的一条：粗筛不能比精筛窄 ----

// 整个两阶段方案的**正确性基础**：FTS 命中集必须 ⊇ LIKE 命中集。
//
// 论证（见包注释）：每个查询词都是查询串的子串 → 一行含整串必含每个词
// → trigram 索引对「包含某词」是完备的。
//
// 一旦某条查询让粗筛比 LIKE **窄**，那些行就会**静默消失** ——
// 不报错、不告警，用户只会觉得「搜不到」。
// 所以这里直接对粗筛集合与 LIKE 集合做包含关系断言，而不是只看最终结果。
func TestCoarseFilterIsSupersetOfLike(t *testing.T) {
	db := newSearchDB(t)
	seed(t, db,
		"Q1 内容策略复盘",
		"深度解析与知识库检索",
		"润色这段产品文案",
		"机器人集群部署笔记",
		"Hertz 路由与中间件",
		"模块拆分方案",
		"100% 折扣活动的复盘",
		"axb 字段含义确认",
		"foo-bar 命名约定",
		"麦浪工作台",
	)

	queries := []string{
		// 短查询（trigram 不可用，粗筛整个不参与）
		"策略", "文案", "麦浪",
		// 3 字及以上中文
		"内容策略", "深度解析", "机器人集群", "模块拆分",
		// 英文 / 混合
		"Hertz", "hertz", "Go Her",
		// 通配符字符（必须当字面量）
		"100%", "a_b",
		// FTS 语法字符
		"foo-bar", "foo",
		// 无结果
		"绝对不存在的东西",
	}

	for _, q := range queries {
		likeSet := likeOnlyNames(t, db, q)
		hits := ftsHitNames(t, db, q)

		if hits == nil {
			// 粗筛不参与（查询太短），无需比较
			continue
		}
		for _, name := range likeSet {
			if !hits[name] {
				t.Errorf(
					"粗筛比 LIKE 窄 —— 结果会被静默丢掉\n  q=%q\n  LIKE 命中但粗筛漏掉: %q\n  粗筛集合: %v",
					q, name, keysOf(hits),
				)
			}
		}
	}
}

func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---- Apply 的结果必须与纯 LIKE 完全一致 ----

// 这是用户能感知的唯一标准：加索引前后搜出来的东西一样。
func TestApplyMatchesPureLike(t *testing.T) {
	db := newSearchDB(t)
	seed(t, db,
		"Q1 内容策略复盘",
		"深度解析与知识库检索",
		"润色这段产品文案",
		"机器人集群部署笔记",
		"Hertz 路由与中间件",
		"100% 折扣活动的复盘",
		"axb 字段含义确认",
		"foo-bar 命名约定",
		"麦浪工作台",
	)

	for _, q := range []string{
		"策略", "文案", "麦浪", // 短
		"内容策略", "深度解析", "机器人", // 长
		"Hertz", "hertz", // 大小写
		"100%", "a_b", // 通配符
		"foo-bar", "foo", // FTS 语法
		"绝对不存在的东西", // 空结果
	} {
		got := applyNames(t, db, newIndex(), q)
		want := likeOnlyNames(t, db, q)
		if len(got) != len(want) {
			t.Errorf("q=%q: got %d %v, want %d %v", q, len(got), got, len(want), want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("q=%q 不一致\n got %v\nwant %v", q, got, want)
				break
			}
		}
	}
}

// ---- 四个分支 ----

// 分支一：没有 FTS 表 → 退回纯 LIKE，结果仍然完整。
//
// 这不是理论情况：FTS5 不可用（旧驱动/编译选项）时建表会失败并打日志，
// 索引根本不存在。此时搜索必须照常工作。
func TestApplyFallsBackWhenIndexMissing(t *testing.T) {
	db := newSearchDB(t)
	seed(t, db, "Q1 内容策略复盘", "深度解析与知识库检索")

	if err := db.Exec(`DROP TABLE docs_fts`).Error; err != nil {
		t.Fatalf("drop fts: %v", err)
	}

	idx := newIndex()
	for _, q := range []string{"内容策略", "策略", "深度"} {
		got := applyNames(t, db, idx, q)
		want := likeOnlyNames(t, db, q)
		if len(got) != len(want) {
			t.Fatalf("q=%q: got %v, want %v", q, got, want)
		}
	}

	// 索引缺失不该让任何结果消失
	if got := applyNames(t, db, idx, "内容策略"); len(got) != 1 {
		t.Fatalf("索引缺失时丢结果了：%v", got)
	}
}

// 分支二：粗筛命中为空 → 直接返回 0 行（省掉一次全表扫描）。
//
// 合法性来自「粗筛 ⊇ LIKE」：粗筛空了，LIKE 必然也空。
func TestApplyShortCircuitsWhenCoarseFilterEmpty(t *testing.T) {
	db := newSearchDB(t)
	seed(t, db, "Q1 内容策略复盘", "深度解析与知识库检索")

	got := applyNames(t, db, newIndex(), "绝对不存在的东西")
	if len(got) != 0 {
		t.Fatalf("期望 0 行，实际 %v", got)
	}
}

// 分支三：命中集过宽 → 退回纯 LIKE（粗筛是负优化）。
//
// 实测依据（见 coarseLimit 注释）：命中接近全表时，
// 物化 rowid 集合 + 哈希探测比全表扫描更慢。
// 这里灌入超过 coarseLimit 的行，确认走了退路**且结果仍正确**。
func TestApplyFallsBackWhenHitSetTooWide(t *testing.T) {
	if testing.Short() {
		t.Skip("需要插入 coarseLimit+ 行")
	}

	db := newSearchDB(t)
	// 全部含 "needle"，任何 needle 查询都会命中全表
	var sb strings.Builder
	sb.WriteString("INSERT INTO docs (name) VALUES ")
	const n = coarseLimit + 50
	for i := 0; i < n; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString(fmt.Sprintf(`('doc %06d needle')`, i))
	}
	if err := db.Exec(sb.String()).Error; err != nil {
		t.Fatalf("bulk seed: %v", err)
	}

	// 命中集 = n > coarseLimit → 必须退回纯 LIKE
	got := applyNames(t, db, newIndex(), "needle")
	if len(got) != n {
		t.Fatalf("退回纯 LIKE 后行数 = %d, want %d", len(got), n)
	}

	// 缩窄到命中集小于阈值时，应当真的用到粗筛（结果不变）
	narrow := applyNames(t, db, newIndex(), "doc 000007 needle")
	if len(narrow) != 1 {
		t.Fatalf("窄查询行数 = %d, want 1 (%v)", len(narrow), narrow)
	}
}

// 分支四：命中集不大 → 用 rowid 列表精筛。
//
// 用 `rowid IN ?` 而不是再跑一次 MATCH 子查询：避免二次求值、
// 让查询计划稳定。这里只断言结果正确。
func TestApplyUsesRowidListWhenHitSetSmall(t *testing.T) {
	db := newSearchDB(t)
	seed(t, db,
		"Q1 内容策略复盘",
		"内容策略第二版",
		"深度解析与知识库检索",
	)

	// "内容策略" 命中 2 行（远小于 coarseLimit）
	got := applyNames(t, db, newIndex(), "内容策略")
	if len(got) != 2 {
		t.Fatalf("got %v, want 2 行", got)
	}
	for _, name := range got {
		if !strings.Contains(name, "内容策略") {
			t.Fatalf("精筛没生效，混进了不含查询串的行：%q", name)
		}
	}
}

// ---- 实例级状态 ----

// ready 的缓存必须挂在**实例**上，不能是包级变量。
//
// 理由（见 Index 注释）：测试里每个用例一个内存库，
// 包级缓存会让第一个用例探测到的「有索引」泄漏给后续用例 ——
// 哪怕它们根本没有那张表。生产里跨库同理。
func TestReadyIsPerInstanceNotGlobal(t *testing.T) {
	withIndex := newSearchDB(t)
	seed(t, withIndex, "内容策略复盘")

	withoutIndex := newSearchDB(t)
	seed(t, withoutIndex, "内容策略复盘")
	if err := withoutIndex.Exec(`DROP TABLE docs_fts`).Error; err != nil {
		t.Fatalf("drop: %v", err)
	}

	idxA := newIndex() // 对着有索引的库
	idxB := newIndex() // 对着没索引的库

	// 先让 A 探测到「有索引」
	if !idxA.ready(context.Background(), withIndex) {
		t.Fatal("A 应当探测到索引")
	}
	// B 必须独立判定为「没有」——若状态是全局的，这里会错误地返回 true
	if idxB.ready(context.Background(), withoutIndex) {
		t.Fatal("B 不该继承 A 的探测结果（状态泄漏成全局了）")
	}

	// 两个实例的查询结果都仍然正确
	for _, tc := range []struct {
		name string
		db   *gorm.DB
		idx  *Index
	}{{"有索引", withIndex, idxA}, {"无索引", withoutIndex, idxB}} {
		t.Run(tc.name, func(t *testing.T) {
			got := applyNames(t, tc.db, tc.idx, "内容策略")
			if len(got) != 1 {
				t.Fatalf("got %v, want 1 行", got)
			}
		})
	}
}

// ---- 索引跟着写入走 ----

// 触发器让 FTS 与实际数据同步。若触发器坏了，粗筛集合会与真实数据脱节：
// 新增的行粗筛看不到 → 结果丢失；删除的行还在 → 浪费扫描（但不错）。
//
// 前者是数据丢失，必须测。
func TestCoarseFilterFollowsWrites(t *testing.T) {
	db := newSearchDB(t)
	idx := newIndex()
	seed(t, db, "旧的内容策略笔记")

	if got := applyNames(t, db, idx, "内容策略"); len(got) != 1 {
		t.Fatalf("初始应命中 1 行，实际 %v", got)
	}

	// 新增 → 粗筛必须能看到
	if err := db.Exec(`INSERT INTO docs (name) VALUES ('新的内容策略文档')`).Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	if got := applyNames(t, db, idx, "内容策略"); len(got) != 2 {
		t.Fatalf("新增行没进粗筛，被静默丢掉：%v", got)
	}

	// 改名 → 旧名不该再命中
	if err := db.Exec(`UPDATE docs SET name = '改名之后' WHERE name = '新的内容策略文档'`).Error; err != nil {
		t.Fatalf("update: %v", err)
	}
	if got := applyNames(t, db, idx, "内容策略"); len(got) != 1 {
		t.Fatalf("改名后旧名仍命中（au 触发器没生效）：%v", got)
	}

	// 删除 → 不该再命中
	if err := db.Exec(`DELETE FROM docs WHERE name = '改名之后'`).Error; err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got := applyNames(t, db, idx, "改名之后"); len(got) != 0 {
		t.Fatalf("删除后仍命中（ad 触发器没生效）：%v", got)
	}
}

// ---- 多列 ----

// 多列时任一列命中即可（OR 语义），与前端「一个搜索框搜全部字段」对齐。
// 粗筛侧 FTS 表把多列合成一行，任一列含查询词就会命中。
func TestApplyMatchesAnyColumn(t *testing.T) {
	db := newSearchDB(t)
	if err := db.Exec(`CREATE TABLE multi (rowid INTEGER PRIMARY KEY, name TEXT, descr TEXT)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	for _, s := range []string{
		`CREATE VIRTUAL TABLE multi_fts USING fts5(name, descr, content='multi', content_rowid='rowid', tokenize='trigram')`,
		`CREATE TRIGGER multi_ai AFTER INSERT ON multi BEGIN
			INSERT INTO multi_fts (rowid, name, descr) VALUES (new.rowid, new.name, new.descr);
		END`,
	} {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("schema: %v", err)
		}
	}
	for _, r := range [][2]string{
		{"命中的名字", "无关描述"},
		{"无关名字", "命中的描述内容"},
		{"都不含", "也不含"},
	} {
		if err := db.Exec(`INSERT INTO multi (name, descr) VALUES (?,?)`, r[0], r[1]).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	idx := &Index{Table: "multi", FTSTable: "multi_fts", Columns: []string{"name", "descr"}}

	var got []string
	if err := idx.Apply(context.Background(), db, db.Table("multi"), "命中的").
		Order("name").Pluck("name", &got).Error; err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("两列各命中一行，期望 2 行，实际 %v", got)
	}
}

// 粗筛查询**出错**时必须退回纯 LIKE。
//
// 真实场景：FTS 表存在但结构不对（半建成的迁移、手工改过库）、
// 或驱动对某条 MATCH 语法报错。此时正确性仍要保 ——
// 「索引坏了」不该等于「搜索坏了」。
func TestApplyFallsBackWhenCoarseQueryErrors(t *testing.T) {
	db := newSearchDB(t)
	seed(t, db, "Q1 内容策略复盘", "深度解析与知识库检索")

	// 把 FTS 虚表换成同名普通表：HasTable 仍然为真（ready 探测通过），
	// 但 MATCH 会报错 —— 正好覆盖出错分支。
	if err := db.Exec(`DROP TABLE docs_fts`).Error; err != nil {
		t.Fatalf("drop: %v", err)
	}
	if err := db.Exec(`CREATE TABLE docs_fts (rowid INTEGER, name TEXT)`).Error; err != nil {
		t.Fatalf("create fake: %v", err)
	}

	idx := newIndex()
	for _, q := range []string{"内容策略", "深度解析", "策略"} {
		got := applyNames(t, db, idx, q)
		want := likeOnlyNames(t, db, q)
		if len(got) != len(want) {
			t.Fatalf("q=%q: 粗筛出错后丢结果，got %v, want %v", q, got, want)
		}
	}
}
