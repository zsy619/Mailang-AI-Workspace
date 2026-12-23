package chat

import (
	"context"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
	"testing"
)

// A-18：重新生成必须只作用于「本会话的最后一条 assistant 消息」。
//
// 原实现按 id 在最近 200 条里找，找到就删，不校验角色；传入 user 消息 id
// 会把用户的提问删掉，随后模型对着「没有问题」的上下文作答（数据丢失）。
func TestRegenerateRejectsUserMessage(t *testing.T) {
	f := newFixture(t)

	userMsg, _, err := f.convs.CreateMessage(context.Background(), f.conv.ID, "", "user", "completed", "")
	if err != nil {
		t.Fatalf("create user message: %v", err)
	}

	err = f.svc.Stream(
		context.Background(),
		f.conv.ID,
		StreamInput{RegenerateMessageID: userMsg.ID},
		func(string, any) error { return nil },
	)
	if err == nil {
		t.Fatal("regenerating a user message must be rejected")
	}

	// 用户提问必须还在。
	msgs, _, err := f.convs.Messages(context.Background(), f.conv.ID, "", 20)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	found := false
	for _, m := range msgs {
		if m.ID == userMsg.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("user message was deleted by an invalid regenerate request")
	}
}

// 跨会话的 message id 必须查不到，更不能被删除。
func TestRegenerateRejectsMessageFromAnotherConversation(t *testing.T) {
	f := newFixture(t)

	// 另建一个会话，并在其中放一条 assistant 消息。
	conv2, err := f.convs.Create(context.Background(), f.wsID, "user-2", convmod.CreateInput{BotID: f.conv.BotID})
	if err != nil {
		t.Fatalf("create second conversation: %v", err)
	}
	foreign, _, err := f.convs.CreateMessage(context.Background(), conv2.ID, "", "assistant", "completed", "")
	if err != nil {
		t.Fatalf("create foreign message: %v", err)
	}

	err = f.svc.Stream(
		context.Background(),
		f.conv.ID,
		StreamInput{RegenerateMessageID: foreign.ID},
		func(string, any) error { return nil },
	)
	if err == nil {
		t.Fatal("regenerating a message from another conversation must be rejected")
	}

	// 另一会话的消息必须完好。
	if _, err := f.convs.GetMessage(context.Background(), conv2.ID, foreign.ID); err != nil {
		t.Fatalf("foreign message was affected: %v", err)
	}
}

// 只允许重新生成最后一条回答：离线消息重生成会产生「回答后面还有回答」的断裂。
func TestRegenerateRejectsNonTailMessage(t *testing.T) {
	f := newFixture(t)

	// 造两条 assistant 消息，尝试重生成较早的那条。
	first, _, err := f.convs.CreateMessage(context.Background(), f.conv.ID, "", "assistant", "completed", "m")
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	if _, _, err := f.convs.CreateMessage(context.Background(), f.conv.ID, "", "assistant", "completed", "m"); err != nil {
		t.Fatalf("create second: %v", err)
	}

	err = f.svc.Stream(
		context.Background(),
		f.conv.ID,
		StreamInput{RegenerateMessageID: first.ID},
		func(string, any) error { return nil },
	)
	if err == nil {
		t.Fatal("regenerating a non-tail message must be rejected")
	}

	if _, err := f.convs.GetMessage(context.Background(), f.conv.ID, first.ID); err != nil {
		t.Fatalf("non-tail message should still exist: %v", err)
	}
}

// 正常路径：最后一条 assistant 消息可以被重新生成（旧的被替换）。
func TestRegenerateReplacesTailAssistantMessage(t *testing.T) {
	f := newFixture(t)

	if err := f.svc.Stream(context.Background(), f.conv.ID, StreamInput{Content: "第一问"}, func(string, any) error { return nil }); err != nil {
		t.Fatalf("first run: %v", err)
	}

	msgs, _, err := f.convs.Messages(context.Background(), f.conv.ID, "", 20)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected user+assistant, got %d", len(msgs))
	}
	tail := msgs[len(msgs)-1]
	if tail.Role != "assistant" {
		t.Fatalf("tail role = %q", tail.Role)
	}

	if err := f.svc.Stream(context.Background(), f.conv.ID, StreamInput{RegenerateMessageID: tail.ID}, func(string, any) error { return nil }); err != nil {
		t.Fatalf("regenerate: %v", err)
	}

	after, _, err := f.convs.Messages(context.Background(), f.conv.ID, "", 20)
	if err != nil {
		t.Fatalf("Messages after: %v", err)
	}
	// 线性历史：仍是一条提问 + 一条回答，旧回答被替换而非追加。
	if len(after) != 2 {
		t.Fatalf("expected 2 messages after regenerate, got %d", len(after))
	}
	if after[1].ID == tail.ID {
		t.Fatal("old assistant message should have been replaced")
	}
	if after[0].Role != "user" {
		t.Fatalf("user message should be preserved, got %q", after[0].Role)
	}
}
