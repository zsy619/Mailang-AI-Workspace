// Package cursor 提供列表接口的**游标分页**。
//
// 为什么不用 OFFSET：OFFSET N 要**扫过**前 N 行再丢掉。
// 翻到第 100 页时，第 100 页的成本与第 1 页相同 —— 成本随页码线性增长。
// 游标分页用「我上次看到哪一行」作为起点，**成本与页码无关**。
//
// 为什么不用页码：用户不关心页码，他们点「加载更多」。
//
// ## 游标的形状
//
// 游标是「排序键 + 稳定 tiebreaker」的编码：
//
//	Bot:  (updated_at DESC, id DESC)                          →  "<RFC3339Nano>|<id>"
//	会话: (pinned DESC, 排序时间 DESC, id DESC)                →  "<0|1>|<RFC3339Nano>|<id>"
//
// 之所以要 `id` 这个 tiebreaker：排序键**不唯一**时，
// 同一个游标之后的「下一批」边界是模糊的 ——
// 两条同键的行可能被分到两页里，或都漏掉。
// 加一个唯一的 tiebreaker，边界就是确定的。
//
// 这也是索引必须包含 `id` 的原因：实测
//
//	索引 (ws, updated_at DESC)          → USE TEMP B-TREE FOR RIGHT PART OF ORDER BY
//	索引 (ws, updated_at DESC, id DESC)  → 覆盖索引，全程无临时 B 树
//
// ## 编码格式
//
// 用「base64(JSON)」。理由：
//   - 时间戳里有冒号、点、连字符，直接拼进 URL 需要额外转义
//   - JSON 能自然容纳多个字段与类型
//   - base64 让它对 URL 安全（不需要 percent-encode）
//
// 代价：游标不可读。替代方案是「明文 + urlencode」，但那样
// 时间戳里的 `+`（时区偏移）会被解码成空格——这是个经典的坑。
// 不可读是可接受的：游标是给机器用的，不是给人看的。
package cursor

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// SortLayout 是**写进 SQL 比较**的时间戳格式。
//
// ## 这个格式是实测定下来的，不是猜的
//
// glebarez/sqlite（modernc 驱动）把 time.Time 绑定成参数时，
// 用的就是这种格式：
//
//	"2026-12-24 07:42:16.57207+00:00"   ← 空格分隔 + 显式偏移
//
// 实测：无论列是 AutoMigrate 建的 datetime，还是手工建的 datetime，
// 驱动写出的文本**都是这个格式**；而且**小数秒位数随实际精度变化**
// （.572070000 → ".57207" 去掉尾随零；.032878000 → ".032878"）。
// Go 的 ".999999999" 布局恰好有同样的行为（去掉尾随零）。
//
// 而**库里的历史数据**是同一个格式（生产库实测：ai_bot 是 +08:00，
// ai_conversation 是 +00:00 —— 分隔符相同，只是偏移不同）。
//
// ## 关键：偏移量必须归一化
//
// '+08:00' 与 '+00:00' 的**字典序**不同（'+' 相同，然后 '0' vs '0'，
// 再 '8' vs '0' → "+08:00" > "+00:00"），
// 所以同一列里混着两种偏移时，字符串比较**不等价于时间比较**：
// 一行 12:00+08:00（= 04:00Z）与一行 05:00+00:00 会被排错。
//
// 迁移 18 把所有时间戳归一化成 UTC（+00:00），就是为了消除这个。
//
// ## 为什么比较时用这个格式
//
// SQLite 把 datetime 列存成**文本** → `updated_at < ?` 是**字符串比较**。
// 两边必须**逐字节同构**，比较才有意义。
// 所以游标里存这个格式的文本，查询时**原样绑定**（不转 time.Time，
// 否则驱动会把精度截断到毫秒）。
const SortLayout = "2006-01-02 15:04:05.999999999-07:00"

// EncodeTime 把时间编码成游标里的时间字段。
//
// 编码结果与库里的存储格式**同构**（空格分隔 + 偏移）—— 这是比较能正确工作的前提。
func EncodeTime(t time.Time) string {
	return t.UTC().Format(SortLayout)
}

// DecodeTime 解出游标里的时间字段。
//
// 接受多种布局：归一化后的形式、RFC3339Nano、RFC3339、
// 以及带 T 分隔的常见变体。
//
// 为什么要多试几种：游标可能来自**旧版本**（那时用了别的布局），
// 也可能来自人工构造。解不出来就当没有游标（从头开始），
// 而不是让整个列表接口报错。
func DecodeTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("cursor: empty timestamp")
	}
	for _, layout := range []string{
		SortLayout,
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02T15:04:05.999999999Z07:00",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("cursor: bad timestamp %q", s)
}

// SortKeyOf 取出「用于继续比较」的那一段文本。
//
// 它**不是** time.Time，而是**原样的文本** —— 因为 SQLite 比的是字符串。
//
// ## 这个类型转换是本包最关键的一处细节
//
// 若把 time.Time 直接作为 SQL 参数绑定，驱动会把它格式化成
// "2026-12-24 07:42:16.572+00:00" —— 注意**毫秒被截断**
// （实测：571077 微秒变成了 571 毫秒）。
//
// 这不是格式问题，是**精度损失**：游标指向的那一行如果比游标新
// （比如同一毫秒内的另一行），比较就会把它排除掉或重复取到。
//
// 所以：比较时**原样绑定文本**，不转 time.Time。
// PG 侧是真正的 timestamptz 比较，这种格式也能被正确解析。
func SortKeyOf(t time.Time) string {
	return t.UTC().Format(SortLayout)
}

// payload 是游标的内部结构。
type payload struct {
	// V 是排序键的编码值（时间戳文本、置顶标志等）。
	V []string `json:"v"`
}

// Encode 把若干个排序键字段编码成一个游标字符串。
//
// 字段顺序必须与查询的排序顺序**完全一致**——
// 游标的意义就是「告诉数据库我从哪个位置继续」。
func Encode(fields ...string) string {
	if len(fields) == 0 {
		return ""
	}
	raw, err := json.Marshal(payload{V: fields})
	if err != nil {
		// payload 里只有字符串，Marshal 不会失败。真失败了也不能 panic：
		// 游标只是个优化提示，退化成「从头开始」是可接受的降级。
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// Decode 解析游标，返回排序键字段。
//
// 游标非法时返回错误 —— 调用方应当**从头开始**（把非法游标当作没有游标），
// 而不是报错：游标是客户端传来的，可能被篡改或来自旧版本。
func Decode(cursor string) ([]string, error) {
	if strings.TrimSpace(cursor) == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return nil, fmt.Errorf("cursor: not valid base64: %w", err)
	}
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("cursor: not valid payload: %w", err)
	}
	return p.V, nil
}
