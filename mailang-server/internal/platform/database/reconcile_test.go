package database

import (
	"testing"
	"time"

	"github.com/google/uuid"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
)

func TestReconcileInterruptedMarksStaleMessagesFailed(t *testing.T) {
	db := testDB(t)

	stale := &convmod.Message{
		ID:             uuid.NewString(),
		ConversationID: uuid.NewString(),
		Role:           "assistant",
		Status:         "streaming",
	}
	recent := &convmod.Message{
		ID:             uuid.NewString(),
		ConversationID: stale.ConversationID,
		Role:           "assistant",
		Status:         "streaming",
	}
	for _, row := range []any{stale, recent} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("create message: %v", err)
		}
	}

	// Backdate one row past the stale window (UpdateColumn skips autoUpdateTime).
	if err := db.Model(&convmod.Message{}).Where("id = ?", stale.ID).
		UpdateColumn("updated_at", time.Now().UTC().Add(-10*time.Minute)).Error; err != nil {
		t.Fatalf("backdate: %v", err)
	}

	n, err := ReconcileInterrupted(db, time.Minute)
	if err != nil {
		t.Fatalf("ReconcileInterrupted: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected exactly 1 reconciled message, got %d", n)
	}

	var after convmod.Message
	if err := db.First(&after, "id = ?", stale.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if after.Status != "failed" {
		t.Fatalf("stale status = %q, want failed", after.Status)
	}
	if after.Error == "" {
		t.Fatal("reconciled message should explain why it failed")
	}

	// A run that is still legitimately in flight must be left alone.
	var live convmod.Message
	if err := db.First(&live, "id = ?", recent.ID).Error; err != nil {
		t.Fatalf("reload recent: %v", err)
	}
	if live.Status != "streaming" {
		t.Fatalf("in-flight message was clobbered: %q", live.Status)
	}
}
