package chat

import (
	"context"
	"strings"
	"testing"
)

// A provider failure must not lose the run: the client gets an `error` event,
// the assistant message is persisted as failed with the reason, and the stream
// still closes cleanly (message_complete → done).
func TestStreamProviderFailureMarksMessageFailed(t *testing.T) {
	f := newFixture(t)

	var (
		sawError    bool
		errorMsg    string
		finalStatus string
		sawDone     bool
		order       []string
	)

	err := f.svc.Stream(
		context.Background(),
		f.conv.ID,
		StreamInput{Content: "触发一次供应商故障", ModelConfigID: f.badConfigID},
		func(event string, payload any) error {
			order = append(order, event)
			switch event {
			case "error":
				sawError = true
				if m, ok := payload.(map[string]any); ok {
					errorMsg, _ = m["message"].(string)
				}
			case "message_complete":
				if m, ok := payload.(map[string]any); ok {
					finalStatus, _ = m["status"].(string)
				}
			case "done":
				sawDone = true
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("Stream returned a transport error instead of a failed run: %v", err)
	}

	if !sawError {
		t.Fatalf("expected an error event, got sequence %v", order)
	}
	if strings.TrimSpace(errorMsg) == "" {
		t.Fatal("error event must carry a human readable message")
	}
	if finalStatus != "failed" {
		t.Fatalf("message status = %q, want failed", finalStatus)
	}
	if !sawDone {
		t.Fatalf("stream must still terminate with done, got %v", order)
	}

	// The user message must survive a failed generation.
	msgs, _, err := f.convs.Messages(context.Background(), f.conv.ID, "", 20)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected user+assistant messages, got %d", len(msgs))
	}
	if msgs[0].Role != "user" || msgs[0].Status != "completed" {
		t.Fatalf("user message should be intact: %+v", msgs[0])
	}

	assistant := msgs[len(msgs)-1]
	if assistant.Status != "failed" {
		t.Fatalf("persisted status = %q, want failed", assistant.Status)
	}
	if assistant.Error == nil || *assistant.Error == "" {
		t.Fatal("failure reason must be persisted on the message")
	}
}

// The model override must actually change which provider serves the run.
func TestStreamModelOverrideChoosesThatConfig(t *testing.T) {
	f := newFixture(t)

	var modelName string
	if err := f.svc.Stream(
		context.Background(),
		f.conv.ID,
		StreamInput{Content: "验证模型覆盖", ModelConfigID: f.badConfigID},
		func(event string, payload any) error {
			if event == "run_started" {
				if p, ok := payload.(runStartedPayload); ok && p.AssistantMessage != nil {
					modelName = p.AssistantMessage.ModelName
				}
			}
			return nil
		},
	); err != nil {
		t.Fatalf("Stream: %v", err)
	}

	if modelName != "Bad Model" {
		t.Fatalf("assistant model = %q, want the overridden config's display name", modelName)
	}
}
