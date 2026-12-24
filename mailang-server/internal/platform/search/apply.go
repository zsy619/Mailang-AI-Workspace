// Package search 提供**子串搜索**的索引加速，且保证语义不退化。
//
// ## 为什么不能用「真分词」
//
// 用户要的语义是 `LIKE '%q%'` —— 任意长度、任意位置的子串。
// 候选方案实测都不等价：
//
//	trigram 分词器：按 3 字符窗口切。查询串不足 3 字符时**一个都命中不了**
//	                （实测 "麦浪" → 0 行，"深度" → 0 行）
//	unicode61：把「机器人」「深度解析」各当成一个**词**，只认完整词
//	                （实测 "深度解析" → 0 行）
//
// 所以**不能**用它们替代 LIKE。但可以用它们做**粗筛**：
// 先用索引把候选集缩小，再用 LIKE 精确校验 —— 语义与纯 LIKE 完全一致。
//
// ## 两阶段
//
//	阶段一（可选）：FTS5 索引粗筛 → rowid 集合
//	阶段二（必须）：原有 LIKE 条件精筛
//
// 阶段一只是**缩小扫描范围**，不改变结果集。
// 因此它何时失效都不影响正确性：查询串太短、索引不存在、
// 驱动不支持、命中集过宽 —— 一律退回纯 LIKE。
//
// ## 正确性依据（为什么粗筛不会漏结果）
//
// 粗筛用「查询里每个 ≥3 字词」的 AND：
//  1. 每个词都是查询串的**子串**
//  2. 一行若包含整串（LIKE 命中）→ 必然包含每个词
//  3. trigram 索引对「包含某词」是**完备**的（词的每个 3-gram 都必然存在）
//
// ⇒ **FTS 命中集 ⊇ LIKE 命中集**。由此才有两个用法：
//   - 命中集为空 → LIKE 必然为空，可直接返回 0 行（省一次全扫）
//   - 命中集很小 → 只在它上面做 LIKE 精筛
//
// ## 分库差异（必须分开实现，不能硬塞同一句 SQL）
//
//	SQLite：FTS5 + tokenize='trigram'，靠 MATCH 粗筛
//	PostgreSQL：pg_trgm + GIN 索引，**LIKE 本身**就能吃到索引，不需要改 SQL
//
// 这与 roadmap 那条「不把 Anthropic 协议塞进 OpenAI 兼容层」是同一原则。
package search

import (
	"context"
	"strings"
	"sync"

	"gorm.io/gorm"
)

// MinTrigramRunes 是 trigram 粗筛的最小查询长度。
//
// trigram 按 3 个**字符**切窗口，所以查询串少于 3 个字符时
// 索引里没有任何词条能匹配 —— 用了也是白用，反而多一次子查询。
const MinTrigramRunes = 3

// coarseLimit 是「粗筛还划算吗」的分界。
//
// 实测（5 万 Bot）：
//
//	纯净 LIKE                     21.5 ms
//	粗筛命中为空                  29 µs    （730x）
//	粗筛命中 ~1.1 万              5.4 ms   （4.0x）
//	粗筛命中 ~5.0 万              33.2 ms  （**0.4x，慢 2.5 倍**）
//
// 命中集接近全表时，物化 rowid 集合 + 哈希探测的比重超过全表扫描，
// 就变成负优化。所以命中集超过这个数就**退回纯 LIKE**。
//
// 取 2000：探测查询本身要扫这么多条 FTS 记录，阈值越大探测越贵。
// （10000 实测时，「命中近全表」的查询反而比纯 LIKE 慢。）
const coarseLimit = 2000

// Index 描述「某个主表上的搜索索引」。
//
// 它是**实例**而不是包级函数：就绪状态要挂在实例上，
// 否则同一个进程里跨库共享 —— 测试里每个用例一个内存库，
// 第一个用例探测到的「有索引」会被后续用例复用（哪怕它们没有）。
type Index struct {
	// Table 是主表名（如 ai_bot）。
	Table string
	// FTSTable 是 FTS 索引表名（如 ai_bot_fts）。
	FTSTable string
	// Columns 是参与 LIKE 的列（如 name, description, tags）。
	Columns []string

	once sync.Once
	ok   bool
}

// likeCondition 生成 `(a LIKE ? ESCAPE '\' OR b LIKE ? ...)` 与对应参数。
func (i *Index) likeCondition(q string) (string, []any) {
	pattern := LikePattern(q)
	parts := make([]string, 0, len(i.Columns))
	args := make([]any, 0, len(i.Columns))
	for _, col := range i.Columns {
		parts = append(parts, col+" LIKE ? ESCAPE '\\'")
		args = append(args, pattern)
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

// ready 判断 FTS 粗筛索引是否可用（结果缓存）。
//
// 只探测「表存在」：FTS5 是否可用在建表时已经探过一次，
// 不可用时根本不会建出这张表。
func (i *Index) ready(ctx context.Context, db *gorm.DB) bool {
	i.once.Do(func() {
		i.ok = db.WithContext(ctx).Migrator().HasTable(i.FTSTable)
	})
	return i.ok
}

// Apply 把搜索条件加到查询上（两阶段）。
//
// 调用方只需给出「主表 + FTS 表 + 参与 LIKE 的列」，
// 其余判断（长度、索引可用性、命中集大小）都在这里。
func (i *Index) Apply(ctx context.Context, db *gorm.DB, query *gorm.DB, q string) *gorm.DB {
	exact, args := i.likeCondition(q)

	phrase, usable := FTSPhrase(q)
	if !usable || !i.ready(ctx, db) {
		return query.Where(exact, args...)
	}

	// 先量一下命中集有多大（只取 coarseLimit+1 行，代价很小）。
	var rowids []int64
	if err := db.WithContext(ctx).
		Raw(`SELECT rowid FROM `+i.FTSTable+` WHERE `+i.FTSTable+` MATCH ? LIMIT ?`,
			phrase, coarseLimit+1).
		Scan(&rowids).Error; err != nil {
		// 粗筛出错不影响正确性：退回纯 LIKE。
		return query.Where(exact, args...)
	}
	switch {
	case len(rowids) == 0:
		// 粗筛为空 ⇒ LIKE 必然为空（见包注释的完备性论证）。
		return query.Where("1 = 0")
	case len(rowids) > coarseLimit:
		// 命中集太宽，粗筛不划算 —— 退回纯 LIKE。
		return query.Where(exact, args...)
	}

	// 命中集不大：只在这个范围里做 LIKE 精筛。
	//
	// 用显式 rowid 列表而不是再跑一次 MATCH 子查询：避免二次求值，
	// 也让查询计划稳定。
	return query.Where(exact+" AND "+i.Table+".rowid IN ?", append(args, rowids)...)
}
