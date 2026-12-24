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
// 驱动不支持 —— 一律退回纯 LIKE。
//
// ## 分库差异（必须分开实现，不能硬塞同一句 SQL）
//
//	SQLite：FTS5 + tokenize='trigram'，用 MATCH 粗筛
//	PostgreSQL：pg_trgm + GIN 索引，**LIKE 本身**就能吃到索引，不需要改 SQL
//
// 这与 roadmap 那条「不把 Anthropic 协议塞进 OpenAI 兼容层」是同一原则。
package search

import (
	"strings"
)

// MinTrigramRunes 是 trigram 粗筛的最小查询长度。
//
// trigram 按 3 个**字符**切窗口，所以查询串少于 3 个字符时
// 索引里没有任何词条能匹配 —— 用了也是白用，反而多一次子查询。
const MinTrigramRunes = 3

// LikePattern 把用户输入转成 `LIKE` 的模式串。
//
// 必须转义 `%` `_` `\`：否则用户输入 `100%` 会变成通配符，
// 搜出完全无关的东西（这是一个真实的可用性问题，不只是安全问题）。
//
// 用 `\` 作转义符，调用方需要在 SQL 里写 `ESCAPE '\'`。
func LikePattern(q string) string {
	return "%" + escapeLike(strings.TrimSpace(q)) + "%"
}

func escapeLike(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		switch r {
		case '\\', '%', '_':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// FTSPhrase 把用户输入转成 FTS5 的**短语**查询串。
//
// 第二个返回值表示「能否用 trigram 粗筛」：长度不足 MinTrigramRunes 时返回 false。
//
// 为什么要包成带引号的短语：
//   - 不包引号时，FTS5 会把 `-`、`*`、`OR`、`NEAR` 当语法解析
//     → 用户搜 `foo-bar` 会变成「不含 foo 且含 bar」，与 LIKE 语义完全不同
//   - 包成短语后，整个串是一个连续的词条序列，与子串语义对齐
//
// 内部的双引号必须**成对转义**（FTS5 的规则：`"` → `""`）。
func FTSPhrase(q string) (string, bool) {
	q = strings.TrimSpace(q)
	if len([]rune(q)) < MinTrigramRunes {
		return "", false
	}
	// 先按空白切成多个词：每个词都必须出现（AND），
	// 与「整串子串匹配」并不完全等价 —— 所以最终仍要靠 LIKE 精筛。
	// 这里粗筛放宽一点（AND 各词）比收紧安全：
	// 放宽只多扫一些行，收紧会漏结果。
	fields := strings.Fields(q)
	if len(fields) == 0 {
		return "", false
	}
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		if len([]rune(f)) < MinTrigramRunes {
			// 有一个词太短就没法用它做粗筛。
			// 整串长度够但单词不够时（如 "AI 麦"），
			// 保留长词做粗筛仍然有效 —— 只要**至少一个**词可用。
			continue
		}
		parts = append(parts, `"`+strings.ReplaceAll(f, `"`, `""`)+`"`)
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, " AND "), true
}
