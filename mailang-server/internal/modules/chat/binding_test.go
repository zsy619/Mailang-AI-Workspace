package chat

import (
	"encoding/json"
	"testing"
)

// The SSE handler binds JSON by struct tags. Field names like ModelConfigID do
// not match "model_config_id", so a missing tag silently ignores the client's
// model override — the run then falls back to the Bot's default model.
func TestStreamInputBindsSnakeCaseJSON(t *testing.T) {
	raw := []byte(`{"content":"hi","model_config_id":"cfg-123","regenerate_message_id":"msg-9"}`)

	var in StreamInput
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if in.Content != "hi" {
		t.Fatalf("content = %q", in.Content)
	}
	if in.ModelConfigID != "cfg-123" {
		t.Fatalf("model_config_id not bound, got %q", in.ModelConfigID)
	}
	if in.RegenerateMessageID != "msg-9" {
		t.Fatalf("regenerate_message_id not bound, got %q", in.RegenerateMessageID)
	}
}
