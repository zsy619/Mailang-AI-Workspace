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
// RFC3339 满足这个条件（`2006-01-02T15:04:05.999999999Z07:00` 变长，
// 但同一时区内定长；我们统一用 UTC + 固定精度）。
const TimeLayout = "2006-01-02T15:04:05.000000000Z"

// EncodeTime 把时间编码成游标里的时间字段。
func EncodeTime(t time.Time) string {
	return t.UTC().Format(TimeLayout)
}

// DecodeTime 解出游标里的时间字段。
func DecodeTime(s string) (time.Time, error) {
	t, err := time.Parse(TimeLayout, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("cursor: bad timestamp %q: %w", s, err)
	}
	return t, nil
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
