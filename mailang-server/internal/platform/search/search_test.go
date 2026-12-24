package search

import "testing"

// LIKE 模式必须转义通配符。
//
// 真实问题：用户搜 `100%` 时，未转义会让它变成「以 100 开头」，
// 搜出完全无关的东西。这不只是注入面，是可用性问题。
func TestLikePatternEscapesWildcards(t *testing.T) {
	cases := []struct{ in, want string }{
		{"abc", "%abc%"},
		{"100%", `%100\%%`},
		{"a_b", `%a\_b%`},
		{`a\b`, `%a\\b%`},
		{"  spaced  ", "%spaced%"},
	}
	for _, c := range cases {
		if got := LikePattern(c.in); got != c.want {
			t.Errorf("LikePattern(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// 不足 3 个字符时不能用 trigram 粗筛。
//
// 实测：trigram 按 3 字符窗口切，"麦浪"（2 字）一个都命中不了。
// 若强行用，结果集会被索引**缩小到空** —— 那是数据丢失，不是优化。
func TestFTSPhraseRejectsShortQueries(t *testing.T) {
	for _, q := range []string{"", "a", "ab", "麦", "麦浪"} {
		if _, ok := FTSPhrase(q); ok {
			t.Errorf("FTSPhrase(%q) should be unusable for trigram", q)
		}
	}
	for _, q := range []string{"abc", "麦浪x", "深度解析"} {
		if _, ok := FTSPhrase(q); !ok {
			t.Errorf("FTSPhrase(%q) should be usable", q)
		}
	}
}

// 查询串必须包成短语，否则 FTS5 会把 `-` `*` `OR` 当语法。
//
// 真实差异：用户搜 `foo-bar` 时，不包引号会变成
// 「含 foo」或「不含 bar」之类的语法，与 LIKE 的子串语义完全不同。
func TestFTSPhraseQuotesSpecialSyntax(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"foo-bar", `"foo-bar"`},
		{`a"b"c`, `"a""b""c"`},
		// FTS5 的布尔运算符：必须以短语形式出现，否则会被当语法。
		// 用 "AND"（3 字）而不是 "OR"（2 字）—— 2 字本来就进不了 trigram 粗筛。
		{"AND", `"AND"`},
		{"abc*", `"abc*"`},
	}
	for _, c := range cases {
		got, ok := FTSPhrase(c.in)
		if !ok {
			t.Errorf("FTSPhrase(%q) unexpectedly unusable", c.in)
			continue
		}
		if got != c.want {
			t.Errorf("FTSPhrase(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// 多词：只用长度够的词做粗筛（放宽，不收紧）。
func TestFTSPhraseUsesOnlyUsableWords(t *testing.T) {
	got, ok := FTSPhrase("AI 深度解析")
	if !ok {
		t.Fatal("expected usable")
	}
	if got != `"深度解析"` {
		t.Fatalf("got %q, want only the long word", got)
	}
}
