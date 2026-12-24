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
//	Bot:        (updated_at DESC, id DESC)  →  "<RFC3339>|<id>"
//	会话:       (pinned DESC, 排序时间 DESC) →  "<0|1>|<RFC3339>|<id>"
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
// 用「竖线 + base64(JSON)」。理由：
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

// TimeLayout 是游标里时间戳的编码格式。
//
// 必须是**排序友好**的：定长、字典序与时间序一致。
//
// 为什么不自己定一个固定精度（如 .000000000）：
// 数据库里存的时间戳精度是**不确定的** —— Gorm 写 time.Time 时
// 按实际精度存（实测 "2026-12-24T07:33:48.89939Z"，5 位小数），
// 而另一些行可能是 3 位或 9 位。
// 定长布局解析不了变长精度 → 游标失效 → 翻页时静默从头开始。
// 所以用 RFC3339Nano：**能解析任意精度**，且字典序仍然正确。
const TimeLayout = time.RFC3339Nano

// SortLayout 是**写进 SQL 比较**的时间戳格式。
//
// ## 为什么需要它（这是一个实测出来的坑）
//
// SQLite 把 datetime 列存成**文本**，所以 `updated_at < ?` 是**字符串比较**，
// 不是时间比较。而同一时刻的两种写法：
//
//	库里存的： "2026-12-24T07:36:52.571077Z"     ← Gorm 写入的格式
//	驱动绑定的："2026-12-24 07:36:52.571077+00:00" ← time.Time 参数绑定的格式
//
// **字符串比较下这两个不等价**：
// 'T' (0x54) > ' ' (0x20)，所以库里那行**永远大于**绑定的参数
// → 游标条件恒不成立 → 翻页时静默返回空 → 用户看到「加载更多」没反应。
//
// 解决办法：**比较时两边都用同一种文本**。
// 游标里存的是 SortLayout 格式的文本，查询时把它**原样**作为字符串绑定
// （不转成 time.Time，否则驱动又会用它的格式）。
//
// PG 不受影响：那里是真正的 timestamptz 类型比较。
// 但用同一套格式也无害 —— PG 能把这种格式解析成 timestamptz。
const SortLayout = "2006-01-02 15:04:05.999999999"

// EncodeTime 把时间编码成游标里的时间字段（SortLayout 格式）。
//
// 编码成 SortLayout 而不是 RFC3339Nano，是为了让游标里的文本
// **与库里的文本同构** —— 比较时可以直接原样绑定。
func EncodeTime(t time.Time) string {
	return t.UTC().Format(SortLayout)
}

// DecodeTime 解出游标里的时间字段。
//
// 接受多种布局：SortLayout、RFC3339Nano（含任意精度的小数秒）、RFC3339、
// 以及 Gorm/SQLite 实际写出的格式。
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
		"2006-01-02T15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999-07:00",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("cursor: bad timestamp %q", s)
}

// SortText 把时间转成**可直接作为 SQL 字符串参数**的文本。
//
// 它是 EncodeTime 的同义函数，但语义不同：
// EncodeTime 是「编码进游标」，SortText 是「拿去和库里的文本比较」。
// 两者必须产出**逐字节相同**的文本。
func SortText(t time.Time) string {
	return t.UTC().Format(SortLayout)
}

// payload 是游标的内部结构。
type payload struct {
	// V 是排序键的编码值（时间戳字符串、置顶标志等）。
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
