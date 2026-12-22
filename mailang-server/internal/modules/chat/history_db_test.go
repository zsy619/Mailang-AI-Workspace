package chat

import (
	"context"
	"testing"

	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
)

// A leftover streaming row must never be replayed to the model as context.
func TestHistoryExcludesStreamingMessages(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	_, donePart, err := f.convs.CreateMessage(ctx, f.conv.ID, "", "user", "completed", "")
	if err != nil {
		t.Fatalf("create user message: %v", err)
	}
	if err := f.convs.UpdatePart(ctx, donePart.ID, "已完成的问题"); err != nil {
		t.Fatalf("fill user message: %v", err)
	}

	// a crash leftover
	stale, stalePart, err := f.convs.CreateMessage(ctx, f.conv.ID, "", "assistant", "streaming", "麦浪演示模型")
	if err != nil {
		t.Fatalf("create streaming message: %v", err)
	}

	history, err := f.convs.History(ctx, f.conv.ID, 20)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	for _, m := range history {
		if m.Role == "assistant" {
			t.Fatalf("streaming message leaked into history: %+v", m)
		}
	}
	if err := f.convs.UpdatePart(ctx, stalePart.ID, "半截回答"); err != nil {
		t.Fatalf("fill stale message: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("expected only the completed user message, got %d", len(history))
	}
	_ = stale
}

// Deleting a Bot must not blank out its history: the conversation keeps a
// snapshot of the name and avatar.
func TestSoftDeletedBotKeepsConversationSnapshot(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	bot, err := f.svc.bots.Get(ctx, f.conv.BotID)
	if err != nil {
		t.Fatalf("load bot: %v", err)
	}

	conv, err := f.convs.Create(ctx, f.wsID, "user-x", convmod.CreateInput{BotID: bot.ID})
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	if conv.BotName != bot.Name {
		t.Fatalf("snapshot not taken at creation: %q vs %q", conv.BotName, bot.Name)
	}

	if err := f.svc.bots.Delete(ctx, bot.ID); err != nil {
		t.Fatalf("delete bot: %v", err)
	}

	if _, err := f.svc.bots.Get(ctx, bot.ID); err == nil {
		t.Fatal("soft-deleted bot must not be loadable")
	}

	dto, err := f.convs.GetDTO(ctx, conv.ID)
	if err != nil {
		t.Fatalf("GetDTO: %v", err)
	}
	if dto.BotName != bot.Name {
		t.Fatalf("history lost the bot name after delete: %q", dto.BotName)
	}
	if dto.BotAvatar != bot.Avatar {
		t.Fatalf("history lost the bot avatar after delete: %q", dto.BotAvatar)
	}
}
