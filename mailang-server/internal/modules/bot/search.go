package bot

import (
	"context"
	"sync"

	"gorm.io/gorm"

	"github.com/mailang/mailang-server/internal/platform/search"
)

// searchIndexState 缓存「FTS 粗筛索引是否可用」。
//
// 为什么要缓存：每个列表请求都查一次 sqlite_master 是浪费。
// 为什么是 sync.Once 而不是启动时探测：
// 迁移可能在服务启动后才建表（多实例场景），
// 首次使用再探测更稳，且不需要在装配阶段加一个依赖。
//
// 为什么挂在 Service 上而不是包级变量：
// 包级变量在**同一个进程里跨库共享**——测试里每个用例一个内存库，
// 第一个用例探测到的「有索引」会被后续用例复用（哪怕它们没有索引）。
// 这会让「索引不可用时的行为」变得不可测。
type searchIndexState struct {
	once sync.Once
	ok   bool
}

// coarseLimit 是「粗筛还划算吗」的分界。
//
// 实测（5 万 Bot）：
//
//	纯净 LIKE                     21.5 ms
//	粗筛命中为空 / 很小            5.0 ms   （4.3x）
//	粗筛命中 ~1.1 万（"Bot 1"）    5.4 ms   （4.0x）
//	粗筛命中 ~5.0 万（"Huge 1"）  33.2 ms   （**0.4x，慢 2.5 倍**）
//
// 命中集接近全表时，物化 rowid 集合 + 逐行哈希探测的比重超过全表扫描，
// 就变成负优化。所以命中集超过这个数就**退回纯 LIKE**。
//
// 取 2000：探测查询本身要扫这么多条 FTS 记录，阈值越大探测越贵。
// 实测 10000 时，"命中近全表" 的查询反而比纯 LIKE 慢 0.8x
// —— 多出来的就是探测 1 万行 rowid 的开销。
// 2000 之下探测很快，而 2000 条候选集上的 LIKE 精筛仍然便宜。
const coarseLimit = 2000

// applySearch 把搜索条件加到查询上。
//
// ## 两阶段
//
//	阶段一（可选）：FTS5 索引粗筛 → 缩小候选集
//	阶段二（必须）：LIKE 精筛 → 保证语义与「纯 LIKE」完全一致
//
// ## 为什么不直接用 FTS 的 MATCH 当结果
//
// 实测两种分词器都不等价于子串：
//   - trigram：2 字查询一个都命中不了（"麦浪" → 0 行）
//   - unicode61：只认完整词（"深度解析" → 0 行）
//
// 若拿 MATCH 当最终结果，用户搜两个汉字就会得到空列表 ——
// 那是**数据丢失**，不是优化。所以 MATCH 只能用来缩小扫描范围。
//
// ## 为什么粗筛是安全的（结果一定不会少）
//
// 粗筛用的是「查询里每个 ≥3 字的词」的 AND：
//   - 每个词都是查询串的**子串**
//   - 一行若包含整串（LIKE 命中），必然包含每个词
//   - trigram 索引对「包含某词」是**完备**的（词的每个 3-gram 都必然存在）
//
// 所以 FTS 命中集 ⊇ LIKE 命中集。基于这个性质才能做两件事：
//  1. 命中集为空 → LIKE 结果必然为空，可以**直接返回 0 行**（省一次全扫）
//  2. 命中集很小 → 只在它上面做 LIKE 精筛
//
// ## 什么时候退回纯 LIKE
//
//   - 查询串太短（< 3 字符）：trigram 用不上
//   - 索引不存在 / FTS5 不可用：探测失败
//   - **命中集过大**：粗筛变成负优化（见 coarseLimit 的实测数据）
func (s *Service) applySearch(ctx context.Context, query *gorm.DB, q string) *gorm.DB {
	// 精确条件：始终加上。
	//
	// 用 ESCAPE '\' 让 LikePattern 的转义生效 ——
	// 否则用户搜 `100%` 会被当通配符，搜出无关结果。
	like := search.LikePattern(q)
	exact := "(name LIKE ? ESCAPE '\\' OR description LIKE ? ESCAPE '\\' OR tags LIKE ? ESCAPE '\\')"
	args := []any{like, like, like}

	phrase, usable := search.FTSPhrase(q)
	if !usable || !s.searchIndexReady(ctx) {
		return query.Where(exact, args...)
	}

	// 先量一下命中集有多大（只取 coarseLimit+1 行，代价很小）。
	var rowids []int64
	if err := s.db.WithContext(ctx).
		Raw(`SELECT rowid FROM ai_bot_fts WHERE ai_bot_fts MATCH ? LIMIT ?`, phrase, coarseLimit+1).
		Scan(&rowids).Error; err != nil {
		// 粗筛出错不影响正确性：退回纯 LIKE。
		return query.Where(exact, args...)
	}
	switch {
	case len(rowids) == 0:
		// 粗筛为空 ⇒ LIKE 也必然为空（见上面的完备性论证）。
		// 直接给一个恒假条件，省掉整表扫描。
		return query.Where("1 = 0")
	case len(rowids) > coarseLimit:
		// 命中集太宽，粗筛不划算 —— 退回纯 LIKE（实测可省 2.5 倍）。
		return query.Where(exact, args...)
	}

	// 命中集不大：只在这个范围里做 LIKE 精筛。
	//
	// 用显式 id 列表而不是再跑一次 MATCH 子查询：避免二次求值，
	// 也让查询计划稳定（小集合上 SQLite 会走 rowid 查找）。
	return query.Where(exact+" AND ai_bot.rowid IN ?", append(args, rowids)...)
}

// searchIndexReady 判断 FTS 粗筛索引是否可用（结果缓存）。
func (s *Service) searchIndexReady(ctx context.Context) bool {
	s.searchIdx.once.Do(func() {
		// 只探测「表存在」：FTS5 是否可用在迁移里已经探过一次，
		// 不可用时根本不会建出这张表。
		s.searchIdx.ok = s.db.WithContext(ctx).Migrator().HasTable("ai_bot_fts")
	})
	return s.searchIdx.ok
}
