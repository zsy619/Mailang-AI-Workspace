package chat

import (
	"github.com/mailang/mailang-server/internal/modules/conversation"
)

// EstimateTokens is a deliberately conservative heuristic: CJK runs about one
// token per character, latin about four characters per token. Over-estimating
// makes us trim a little early, which is far safer than overflowing the model's
// context window and getting a hard 400 mid-conversation.
func EstimateTokens(text string) int {
	cjk, latin := 0, 0
	for _, r := range text {
		if r >= 0x2E80 {
			cjk++
		} else {
			latin++
		}
	}
	return cjk + latin/3 + 1
}

// TokenBudget reserves room for the answer and prompt overhead, then caps the
// history at 60% of the model window.
func TokenBudget(contextWindow, maxOutputTokens int) int {
	if contextWindow <= 0 {
		contextWindow = 32768
	}
	budget := contextWindow*3/5 - maxOutputTokens - 512
	if min := contextWindow / 4; budget < min {
		budget = min
	}
	if budget < 1024 {
		budget = 1024
	}
	return budget
}

// TrimHistory keeps the newest messages that fit the budget. The final user
// message (the question being answered) is always kept, even if it alone is
// larger than the budget — truncating the actual question would be worse.
func TrimHistory(msgs []conversation.PromptMessage, budget int) []conversation.PromptMessage {
	if len(msgs) == 0 {
		return msgs
	}
	if budget <= 0 {
		budget = 8192
	}

	kept := make([]conversation.PromptMessage, 0, len(msgs))
	total := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		cost := EstimateTokens(msgs[i].Content) + 4
		if len(kept) > 0 && total+cost > budget {
			break
		}
		kept = append(kept, msgs[i])
		total += cost
	}

	// restore chronological order
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}

	// never start with an orphan assistant turn
	trimmed := kept
	for len(trimmed) > 0 && trimmed[0].Role != "user" {
		trimmed = trimmed[1:]
	}
	if len(trimmed) == 0 {
		// Degenerate budget: still return something rather than an empty prompt.
		return kept[len(kept)-1:]
	}
	return trimmed
}
