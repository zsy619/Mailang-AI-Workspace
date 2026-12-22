package chat

import (
	"strings"
	"testing"

	"github.com/mailang/mailang-server/internal/modules/conversation"
)

func TestEstimateTokensCountsCJKHeavierThanLatin(t *testing.T) {
	cjk := EstimateTokens(strings.Repeat("麦", 100))
	latin := EstimateTokens(strings.Repeat("a", 100))
	if cjk <= latin {
		t.Fatalf("CJK should cost more: cjk=%d latin=%d", cjk, latin)
	}
	if latin > 40 {
		t.Fatalf("latin estimate too high: %d", latin)
	}
}

func TestTokenBudgetReservesOutputRoom(t *testing.T) {
	small := TokenBudget(8192, 4096)
	large := TokenBudget(200000, 4096)

	if small >= large {
		t.Fatalf("small window budget should be smaller: %d vs %d", small, large)
	}
	// must leave room for the answer plus prompt overhead
	if small+4096 > 8192 {
		t.Fatalf("budget %d leaves no room for a %d token answer", small, 4096)
	}
	if TokenBudget(0, 0) < 1024 {
		t.Fatal("unknown window should fall back to a sane budget")
	}
}

func TestTrimHistoryKeepsNewestWithinBudget(t *testing.T) {
	msgs := []conversation.PromptMessage{
		{Role: "user", Content: strings.Repeat("很长的历史问题", 500)},
		{Role: "assistant", Content: strings.Repeat("很长的历史回答", 500)},
		{Role: "user", Content: "最近的一个问题"},
		{Role: "assistant", Content: "最近的回答"},
		{Role: "user", Content: "当前问题"},
	}

	trimmed := TrimHistory(msgs, 200)

	if len(trimmed) == 0 {
		t.Fatal("must keep at least one message")
	}
	if last := trimmed[len(trimmed)-1]; last.Content != "当前问题" {
		t.Fatalf("latest question was dropped: %+v", last)
	}
	total := 0
	for _, m := range trimmed {
		total += EstimateTokens(m.Content)
	}
	if total > 260 {
		t.Fatalf("history still over budget: %d", total)
	}
}

func TestTrimHistoryKeepsOversizedQuestion(t *testing.T) {
	huge := strings.Repeat("极长的提问", 3000)
	trimmed := TrimHistory([]conversation.PromptMessage{{Role: "user", Content: huge}}, 100)

	if len(trimmed) != 1 || trimmed[0].Content != huge {
		t.Fatal("the actual question must never be dropped, even if oversized")
	}
}

func TestTrimHistoryDropsLeadingAssistant(t *testing.T) {
	msgs := []conversation.PromptMessage{
		{Role: "assistant", Content: "孤立回答"},
		{Role: "user", Content: "问题"},
		{Role: "assistant", Content: "回答"},
	}
	trimmed := TrimHistory(msgs, 1000)
	if len(trimmed) != 2 || trimmed[0].Role != "user" {
		t.Fatalf("a leading orphan assistant turn must be dropped: %+v", trimmed)
	}

	trimmed = TrimHistory(msgs, 14)
	if len(trimmed) == 0 {
		t.Fatal("unexpected empty result")
	}
	if trimmed[0].Role != "user" {
		t.Fatalf("history must not start with an orphan assistant message: %+v", trimmed)
	}

	// A pathologically small budget must still produce a non-empty prompt.
	if got := TrimHistory(msgs, 1); len(got) != 1 {
		t.Fatalf("degenerate budget should keep exactly the newest message: %+v", got)
	}
}
