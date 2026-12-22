package chat

import (
	"context"
	"strings"
	"testing"
)

// What the client receives over SSE and what lands in the database must be the
// same text. This is the invariant that "no dropped deltas" protects.
func TestPersistedTextMatchesStreamedDeltas(t *testing.T) {
	f := newFixture(t)

	var streamed strings.Builder
	deltas := 0

	err := f.svc.Stream(
		context.Background(),
		f.conv.ID,
		StreamInput{Content: "一致性检查"},
		func(event string, payload any) error {
			if event != "content_delta" {
				return nil
			}
			m, ok := payload.(map[string]any)
			if !ok {
				return nil
			}
			text, _ := m["text"].(string)
			streamed.WriteString(text)
			deltas++
			return nil
		},
	)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if deltas < 10 {
		t.Fatalf("expected incremental deltas, got %d", deltas)
	}

	msgs, _, err := f.convs.Messages(context.Background(), f.conv.ID, "", 10)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	assistant := msgs[len(msgs)-1]
	var stored strings.Builder
	for _, p := range assistant.Parts {
		if p.PartType == "text" {
			stored.WriteString(p.Content)
		}
	}

	if streamed.String() != stored.String() {
		t.Fatalf(
			"streamed (%d chars) != persisted (%d chars)\nstreamed tail: %q\nstored tail: %q",
			len(streamed.String()), len(stored.String()),
			tail(streamed.String(), 40), tail(stored.String(), 40),
		)
	}
}

func tail(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[len(runes)-n:])
}
