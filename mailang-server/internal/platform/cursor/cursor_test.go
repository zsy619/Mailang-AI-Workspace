package cursor

import (
	"strings"
	"testing"
	"time"
)

// 这个包是分页正确性的核心：游标错了不会报错，只会**静默**地
// 漏行或重复行。所以下面每条断言都对应一个真实会出问题的点。

// EncodeTime 的输出必须与数据库里的存储格式**逐字节同构**，
// 因为 SQLite 把 datetime 存成文本，`updated_at < ?` 是字符串比较。
// 两边格式不一致，比较就没有意义。
func TestEncodeTimeMatchesStoredFormat(t *testing.T) {
	// 带 +08:00 的时间：编码后必须是 UTC + 空格分隔 + 显式偏移
	loc := time.FixedZone("CST", 8*3600)
	in := time.Date(2026, 12, 24, 15, 41, 46, 142829000, loc)

	got := EncodeTime(in)
	want := "2026-12-24 07:41:46.142829+00:00"
	if got != want {
		t.Fatalf("EncodeTime = %q, want %q", got, want)
	}

	// 关键细节：不能用 T 分隔、不能带 Z
	if strings.Contains(got, "T") {
		t.Fatalf("不能用 T 分隔，实际 %q", got)
	}
	if strings.HasSuffix(got, "Z") {
		t.Fatalf("偏移必须显式写成 +00:00，不能是 Z，实际 %q", got)
	}
}

// 驱动写 time.Time 时会去掉小数秒的尾随零（.572070000 → ".57207"）。
// Go 的 ".999999999" 布局有同样的行为，所以两边能对上。
// 若这里行为不一致，游标与库里同一时刻的文本不相等 → 翻页漏行。
func TestEncodeTimeTrimsTrailingZeros(t *testing.T) {
	cases := []struct {
		name string
		in   time.Time
		want string
	}{
		{
			name: "整秒不带小数",
			in:   time.Date(2026, 12, 24, 7, 42, 16, 0, time.UTC),
			want: "2026-12-24 07:42:16+00:00",
		},
		{
			name: "毫秒（尾随零被去掉）",
			in:   time.Date(2026, 12, 24, 7, 42, 16, 500000000, time.UTC),
			want: "2026-12-24 07:42:16.5+00:00",
		},
		{
			name: "微秒",
			in:   time.Date(2026, 12, 24, 7, 42, 16, 572070000, time.UTC),
			want: "2026-12-24 07:42:16.57207+00:00",
		},
		{
			name: "纳秒",
			in:   time.Date(2026, 12, 24, 7, 42, 16, 572073123, time.UTC),
			want: "2026-12-24 07:42:16.572073123+00:00",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := EncodeTime(c.in); got != c.want {
				t.Fatalf("EncodeTime = %q, want %q", got, c.want)
			}
		})
	}
}

// **本包最要紧的不变量**：字符串字典序必须与时间先后一致。
//
// 全部 16 个分页查询都靠 `updated_at < ?` 这种字符串比较来决定
// 「从哪继续」。字典序一旦与时间序不一致，翻页就会漏行或重复。
//
// 历史上这里出过问题：库里混着 +08:00 与 +00:00 两种偏移，
// 而 "+08:00" > "+00:00"（字典序），导致 12:00+08:00（=04:00Z）
// 被排在 05:00+00:00 之后 —— 顺序完全错乱。迁移 18 归一化到 UTC
// 就是为了消除这个。
func TestLexicographicOrderMatchesChronologicalOrder(t *testing.T) {
	// 故意跨越：秒进位、小数位数变化。
	//
	// 注意：同一下刻的不同时区表示必须**单独**测（见下方），
	// 混进这个递增序列里会让「严格递增」的前提不成立。
	times := []time.Time{
		time.Date(2026, 12, 24, 7, 41, 46, 0, time.UTC),
		time.Date(2026, 12, 24, 7, 41, 46, 5000000, time.UTC),
		time.Date(2026, 12, 24, 7, 41, 46, 500000000, time.UTC),
		time.Date(2026, 12, 24, 7, 41, 46, 572070000, time.UTC),
		time.Date(2026, 12, 24, 7, 41, 46, 572073123, time.UTC),
		time.Date(2026, 12, 24, 7, 41, 47, 0, time.UTC),
		time.Date(2026, 12, 24, 7, 41, 47, 1, time.UTC),
		time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC),
	}

	for i := 1; i < len(times); i++ {
		prev, cur := times[i-1], times[i]
		prevKey, curKey := EncodeTime(prev), EncodeTime(cur)

		if !prev.Before(cur) {
			t.Fatalf("测试数据顺序错了：times[%d] 不早于 times[%d]", i-1, i)
		}
		if !(prevKey < curKey) {
			t.Fatalf(
				"字典序与时间序不一致：\n  %v → %q\n  %v → %q\n%q 应当小于 %q",
				prev, prevKey, cur, curKey, prevKey, curKey,
			)
		}
	}

	// 同一时刻的两种时区表示，编码结果必须逐字节相同
	a := EncodeTime(time.Date(2026, 12, 24, 15, 41, 47, 0, time.FixedZone("CST", 8*3600)))
	b := EncodeTime(time.Date(2026, 12, 24, 7, 41, 47, 0, time.UTC))
	if a != b {
		t.Fatalf("同一时刻归一化后应相同：%q vs %q", a, b)
	}

	// 三个时区表示同一时刻，字典序也必须相同
	c := EncodeTime(time.Date(2026, 12, 24, 2, 41, 47, 0, time.FixedZone("EST", -5*3600)))
	if c != a {
		t.Fatalf("EST 表示应归一化成相同文本：%q vs %q", c, a)
	}
}

// 精度不能丢。
//
// 若把 time.Time 直接当 SQL 参数绑定，驱动会截断到毫秒
// （实测 571077 微秒 → 571 毫秒）。这不是格式问题而是精度损失：
// 游标指向那一行之后，同一毫秒内的其他行会被漏掉或重复取到。
//
// 所以比较时绑定的是**文本**，且文本必须保留全部精度。
func TestSortKeyPreservesSubMillisecondPrecision(t *testing.T) {
	// 两个时间只差 77 微秒（同一毫秒内）
	a := time.Date(2026, 12, 24, 7, 42, 16, 571077000, time.UTC)
	b := time.Date(2026, 12, 24, 7, 42, 16, 571154000, time.UTC)

	ka, kb := SortKeyOf(a), SortKeyOf(b)
	if ka == kb {
		t.Fatalf("两个相差 77µs 的时间编码后相同（精度被截断）：%q", ka)
	}
	if !(ka < kb) {
		t.Fatalf("微秒级差异没体现在字典序里：%q vs %q", ka, kb)
	}
}

// SortKeyOf 与 EncodeTime 必须产出同一个东西。
//
// 两者分别用于「编码游标」和「绑进 SQL 比较」，
// 一旦不一致，游标指向的位置与查询比较的位置就会错开。
func TestSortKeyOfEqualsEncodeTime(t *testing.T) {
	samples := []time.Time{
		time.Date(2026, 12, 24, 7, 42, 16, 0, time.UTC),
		time.Date(2026, 12, 24, 7, 42, 16, 572070000, time.UTC),
		time.Date(2026, 12, 24, 15, 42, 16, 572070000, time.FixedZone("CST", 8*3600)),
	}
	for _, s := range samples {
		if a, b := EncodeTime(s), SortKeyOf(s); a != b {
			t.Fatalf("不一致：EncodeTime=%q SortKeyOf=%q", a, b)
		}
	}
}

// DecodeTime 要能吃下多种布局。
//
// 原因：游标可能来自旧版本（那时用 RFC3339）、也可能来自人工构造。
// 解不出来就当没有游标（从头开始），而不是让列表接口报错。
func TestDecodeTimeAcceptsLegacyLayouts(t *testing.T) {
	want := time.Date(2026, 12, 24, 7, 42, 16, 572070000, time.UTC)

	cases := []struct {
		name string
		in   string
		want time.Time
	}{
		{"归一化格式", "2026-12-24 07:42:16.57207+00:00", want},
		{"带 T 与偏移", "2026-12-24T07:42:16.57207+00:00", want},
		{"RFC3339Nano", "2026-12-24T07:42:16.57207Z", want},
		// RFC3339 不含小数秒，解出来就是整秒——这是布局本身的语义，不是 bug
		{"RFC3339（无小数秒）", "2026-12-24T07:42:16Z",
			time.Date(2026, 12, 24, 7, 42, 16, 0, time.UTC)},
		{"空格 + Z", "2026-12-24 07:42:16.57207Z", want},
		{"首尾空白", "  2026-12-24T07:42:16.57207Z\n", want},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := DecodeTime(c.in)
			if err != nil {
				t.Fatalf("DecodeTime(%q) 报错：%v", c.in, err)
			}
			if !got.Equal(c.want) {
				t.Fatalf("DecodeTime(%q) = %v, want %v", c.in, got, c.want)
			}
		})
	}

	// 非 UTC 输入要归一化到 UTC
	got, err := DecodeTime("2026-12-24 15:42:16.57207+08:00")
	if err != nil {
		t.Fatalf("DecodeTime 报错：%v", err)
	}
	if got.Location() != time.UTC {
		t.Fatalf("解码结果应归一化到 UTC，实际 location=%v", got.Location())
	}
	if !got.Equal(want) {
		t.Fatalf("时区换算错了：%v, want %v", got, want)
	}
}

// 解不出来必须报错（而不是返回零值 + nil）。
// 调用方据此判断「当作没有游标，从头开始」。
func TestDecodeTimeRejectsGarbage(t *testing.T) {
	for _, in := range []string{
		"",
		"   ",
		"not-a-time",
		"2026-13-45 99:99:99+00:00",
		"1700000000", // Unix 秒，不支持
	} {
		if _, err := DecodeTime(in); err == nil {
			t.Fatalf("DecodeTime(%q) 应当报错，实际返回 nil error", in)
		}
	}
}

// Encode → Decode 往返必须保序、保值。
//
// 字段顺序就是排序顺序，错一个位置游标就指向错误的行。
func TestEncodeDecodeRoundTrip(t *testing.T) {
	cases := []struct {
		name   string
		fields []string
	}{
		{"Bot 游标（时间 + id）", []string{"2026-12-24 07:42:16.57207+00:00", "bot-0136"}},
		{"会话游标（置顶 + 时间 + id）", []string{"1", "2026-12-24 07:42:16.57207+00:00", "conv-9f2a"}},
		{"字段里有特殊字符", []string{"2026-12-24T07:42:16Z", "id|with|pipes", "中文 id"}},
		{"单个字段", []string{"only-one"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			enc := Encode(c.fields...)
			if enc == "" {
				t.Fatal("Encode 返回空串")
			}

			got, err := Decode(enc)
			if err != nil {
				t.Fatalf("Decode 报错：%v", err)
			}
			if len(got) != len(c.fields) {
				t.Fatalf("字段数 = %d, want %d（%v）", len(got), len(c.fields), got)
			}
			for i := range c.fields {
				if got[i] != c.fields[i] {
					t.Fatalf("字段[%d] = %q, want %q", i, got[i], c.fields[i])
				}
			}
		})
	}
}

// 游标要能安全地放进 URL 查询串。
//
// 这正是选 base64(JSON) 而不是「明文拼装」的原因：
// 明文里时间戳的 `+`（时区偏移）在 URL 解码时会被变成空格。
func TestEncodedCursorIsURLSafe(t *testing.T) {
	enc := Encode("2026-12-24 07:42:16.57207+00:00", "bot-0136")

	for _, bad := range []string{"+", "/", "=", " ", "&", "?", "#", "%"} {
		if strings.Contains(enc, bad) {
			t.Fatalf("游标含需要转义的字符 %q：%q", bad, enc)
		}
	}

	// 解回来要还原原始字段（含 `+`）
	got, err := Decode(enc)
	if err != nil {
		t.Fatalf("Decode 报错：%v", err)
	}
	if got[0] != "2026-12-24 07:42:16.57207+00:00" {
		t.Fatalf("`+` 没被正确还原：%q", got[0])
	}
}

// 空游标 = 没有游标 = 从头开始，不算错误。
func TestEmptyCursorMeansStart(t *testing.T) {
	if _, err := Decode(""); err != nil {
		t.Fatalf("空游标不该报错：%v", err)
	}
	if _, err := Decode("   "); err != nil {
		t.Fatalf("纯空白游标不该报错：%v", err)
	}
	if enc := Encode(); enc != "" {
		t.Fatalf("无字段时 Encode 应返回空串，实际 %q", enc)
	}
}

// 非法游标要报错（由调用方降级为「从头开始」），不能 panic。
//
// 游标是客户端传来的，可以被任意篡改。
func TestDecodeRejectsTamperedCursor(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{"不是 base64", "!!!not-base64!!!"},
		{"base64 但不是 JSON", "aGVsbG8gd29ybGQ"}, // "hello world"
		{"截断的游标", Encode("2026-12-24 07:42:16+00:00")[:8]},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Decode(c.in); err == nil {
				t.Fatalf("Decode(%q) 应当报错", c.in)
			}
		})
	}
}

// 结构合法但字段数不对的游标**不报错**，而是解出空字段。
//
// 这是一个真实的接口契约，不是疏忽：Decode 只负责「能不能解」，
// 「解出来的字段够不够用」是调用方的事。
//
// 调用方必须靠 len(fields) 守卫，否则越界访问会 panic。
// 当前两个调用方都做了（bot 要 2 个字段、conversation 要 3 个）。
func TestDecodeWrongShapeRequiresCallerLengthCheck(t *testing.T) {
	// {"x":1}：合法 JSON，但映射不到 payload.V
	fields, err := Decode("eyJ4IjoxfQ")
	if err != nil {
		// 若以后把实现改得更严（拒绝字段不匹配），这个分支也算对
		return
	}
	if len(fields) != 0 {
		t.Fatalf("期望 0 个字段，实际 %v", fields)
	}

	// 字段数不足时，调用方的长度守卫必须能把游标当作「没有」。
	// 这里模拟 bot 调用方的判断（len == 2）。
	const botCursorFields = 2
	if len(fields) == botCursorFields {
		t.Fatal("长度守卫失效：会拿空字段去拼 SQL，或越界 panic")
	}
}

// 完整链路：时间 → 编码游标 → 解析 → 取出用于比较的文本 → 再编码。
// 这条链路走完之后，比较用的文本必须与第一轮的编码值完全一致，
// 否则翻页会逐步漂移（每翻一页都偏一点）。
func TestPaginationKeyIsStableAcrossRounds(t *testing.T) {
	const id = "bot-0136"
	first := time.Date(2026, 12, 24, 7, 42, 16, 572073123, time.UTC)

	// 第一轮：编码游标
	enc1 := Encode(EncodeTime(first), id)

	// 第二轮：解析游标，取出时间与 id
	fields, err := Decode(enc1)
	if err != nil {
		t.Fatalf("Decode 报错：%v", err)
	}
	if len(fields) != 2 {
		t.Fatalf("字段数 = %d, want 2", len(fields))
	}
	tm, err := DecodeTime(fields[0])
	if err != nil {
		t.Fatalf("DecodeTime 报错：%v", err)
	}

	// 关键断言：解出来的时间不能再编码成别的东西
	enc2 := Encode(EncodeTime(tm), fields[1])
	if enc1 != enc2 {
		t.Fatalf("游标在两轮之间漂移了：\n  第一轮 %q\n  第二轮 %q", enc1, enc2)
	}

	// 比较用的排序键也必须与游标里的时间字段逐字节相同
	if SortKeyOf(tm) != fields[0] {
		t.Fatalf("排序键与游标时间字段不一致：%q vs %q", SortKeyOf(tm), fields[0])
	}
}
