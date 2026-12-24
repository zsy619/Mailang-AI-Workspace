package bot_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
)

func sp(s string) *string { return &s }

// 部分更新不能清空未传的字段。
//
// 真实事故：2026-12-23 完整回归时，我用 PUT /bots/:id 只传了 {"name":"..."}，
// 结果 description / system_prompt / tags 全被清空。
// 当时靠 Bot 版本化的一键回滚救回来的。
//
// 这个测试锁住「未传 = 不动」这条语义。
func TestPartialUpdateDoesNotClearUnsetFields(t *testing.T) {
	bots, _, _, wsID := newRevisionFixture(t)
	ctx := context.Background()

	botID := seedBot(t, bots, wsID)
	// 先把描述、提示词、欢迎语、标签都设上。
	if _, err := bots.Update(ctx, botID, botmod.Input{
		Description:    sp("原始简介"),
		SystemPrompt:   sp("原始提示词"),
		WelcomeMessage: sp("原始欢迎语"),
		Tags:           []string{"研发", "架构"},
	}); err != nil {
		t.Fatalf("setup update: %v", err)
	}

	// 只改名字。
	dto, err := bots.Update(ctx, botID, botmod.Input{Name: "只改了名字"})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if dto.Name != "只改了名字" {
		t.Fatalf("name = %q", dto.Name)
	}
	if dto.Description != "原始简介" {
		t.Fatalf("description was cleared: %q", dto.Description)
	}
	if dto.SystemPrompt != "原始提示词" {
		t.Fatalf("system_prompt was cleared: %q", dto.SystemPrompt)
	}
	if dto.WelcomeMessage != "原始欢迎语" {
		t.Fatalf("welcome_message was cleared: %q", dto.WelcomeMessage)
	}
	if len(dto.Tags) != 2 {
		t.Fatalf("tags were cleared: %v", dto.Tags)
	}
}

// 显式传空串 = 清空该字段。
//
// 这是「未传不动」的另一半：用户确实想清空简介时，必须能清空。
func TestExplicitEmptyStringClearsField(t *testing.T) {
	bots, _, _, wsID := newRevisionFixture(t)
	ctx := context.Background()

	botID := seedBot(t, bots, wsID)
	if _, err := bots.Update(ctx, botID, botmod.Input{
		Description:    sp("要被清空的简介"),
		SystemPrompt:   sp("要被清空的提示词"),
		WelcomeMessage: sp("要被清空的欢迎语"),
		Tags:           []string{"研发"},
	}); err != nil {
		t.Fatalf("setup update: %v", err)
	}

	dto, err := bots.Update(ctx, botID, botmod.Input{
		Description:    sp(""),
		SystemPrompt:   sp(""),
		WelcomeMessage: sp(""),
		Tags:           []string{},
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if dto.Description != "" {
		t.Fatalf("description not cleared: %q", dto.Description)
	}
	if dto.SystemPrompt != "" {
		t.Fatalf("system_prompt not cleared: %q", dto.SystemPrompt)
	}
	if dto.WelcomeMessage != "" {
		t.Fatalf("welcome_message not cleared: %q", dto.WelcomeMessage)
	}
	if len(dto.Tags) != 0 {
		t.Fatalf("tags not cleared: %v", dto.Tags)
	}
}

// 空 body = 无变化，不报错，也不产生新版本。
func TestEmptyUpdateIsNoOp(t *testing.T) {
	bots, _, _, wsID := newRevisionFixture(t)
	ctx := context.Background()

	botID := seedBot(t, bots, wsID)
	before, err := bots.GetDTO(ctx, botID)
	if err != nil {
		t.Fatalf("GetDTO: %v", err)
	}

	if _, err := bots.Update(ctx, botID, botmod.Input{}); err != nil {
		t.Fatalf("empty update must not fail: %v", err)
	}
	after, err := bots.GetDTO(ctx, botID)
	if err != nil {
		t.Fatalf("GetDTO: %v", err)
	}
	if after.Name != before.Name || after.SystemPrompt != before.SystemPrompt ||
		after.Description != before.Description || after.WelcomeMessage != before.WelcomeMessage {
		t.Fatalf("empty update changed something: %+v -> %+v", before, after)
	}

	items, err := bots.ListRevisions(ctx, wsID, botID)
	if err != nil {
		t.Fatalf("ListRevisions: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("revisions = %d, want 1 (no-op must not add one)", len(items))
	}
}

// Avatar 为空时 Update 不改；显式传空串则清空。
func TestAvatarPartialUpdate(t *testing.T) {
	bots, _, _, wsID := newRevisionFixture(t)
	ctx := context.Background()

	botID := seedBot(t, bots, wsID)
	if _, err := bots.Update(ctx, botID, botmod.Input{Avatar: sp("🚀")}); err != nil {
		t.Fatalf("set avatar: %v", err)
	}

	dto, err := bots.Update(ctx, botID, botmod.Input{Name: "改名"})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if dto.Avatar != "🚀" {
		t.Fatalf("avatar changed: %q", dto.Avatar)
	}

	dto, err = bots.Update(ctx, botID, botmod.Input{Avatar: sp("")})
	if err != nil {
		t.Fatalf("clear avatar: %v", err)
	}
	if dto.Avatar != "" {
		t.Fatalf("avatar not cleared: %q", dto.Avatar)
	}
}

// Create 不带 name 必须报错（必填校验在 Service 层做）。
func TestCreateRequiresName(t *testing.T) {
	bots, _, _, wsID := newRevisionFixture(t)
	if _, err := bots.Create(context.Background(), wsID, botmod.Input{}); err == nil {
		t.Fatal("create without name must be rejected")
	}
}

// Update 时 name 为空 = 不改名字（不是报错，也不是清空）。
func TestUpdateWithoutNameKeepsName(t *testing.T) {
	bots, _, _, wsID := newRevisionFixture(t)
	ctx := context.Background()

	botID := seedBot(t, bots, wsID)
	dto, err := bots.Update(ctx, botID, botmod.Input{Description: sp("只改简介")})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if dto.Name != "原始 Bot" {
		t.Fatalf("name changed to %q", dto.Name)
	}
}

// Update 不存在的 Bot 必须报错。
func TestUpdateUnknownBotFails(t *testing.T) {
	bots, _, _, wsID := newRevisionFixture(t)
	if _, err := bots.Update(context.Background(), uuid.NewString(), botmod.Input{Name: "x"}); err == nil {
		t.Fatal("unknown bot must be rejected")
	}
	_ = wsID
}
