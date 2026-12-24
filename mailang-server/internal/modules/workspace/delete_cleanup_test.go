package workspace_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	skillmod "github.com/mailang/mailang-server/internal/modules/skill"
	wsmod "github.com/mailang/mailang-server/internal/modules/workspace"
)

// 删除工作空间后，不能留下任何孤儿行。
//
// 真实事故：2026-12-23 功能盘点时实测发现，
// workspace.Delete 只清 ai_bot / ai_conversation / ai_message /
// ai_message_part / ai_model_config，漏了：
//
//	ai_skill        —— 空间的 Skill 变成看不见的孤儿行
//	ai_bot_skill    —— 绑定指向已删 Skill
//	ai_bot_revision —— 版本历史变成孤儿行
//
// 这个测试逐表断言「删完之后一张都不剩」。
func TestDeleteWorkspaceLeavesNoOrphans(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	svc := wsmod.NewService(db)

	owner := uuid.NewString()
	keep, err := svc.Create(ctx, owner, wsmod.CreateInput{Name: "保留空间"})
	if err != nil {
		t.Fatalf("create keep: %v", err)
	}
	drop, err := svc.Create(ctx, owner, wsmod.CreateInput{Name: "待删空间"})
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}

	// 在待删空间里造出各类数据。
	botID := uuid.NewString()
	if err := db.Create(&botmod.Bot{
		ID: botID, WorkspaceID: drop.ID, Name: "待删 Bot",
		Temperature: 0.7, MaxTokens: 4096,
	}).Error; err != nil {
		t.Fatalf("create bot: %v", err)
	}
	// 版本历史
	if err := db.Create(&botmod.Revision{
		ID: uuid.NewString(), BotID: botID, WorkspaceID: drop.ID,
		Version: 1, Payload: `{}`, Summary: "v1",
	}).Error; err != nil {
		t.Fatalf("create revision: %v", err)
	}
	// Skill 与绑定
	skillID := uuid.NewString()
	if err := db.Create(&skillmod.Skill{
		ID: skillID, WorkspaceID: drop.ID, Name: "待删 Skill",
		Kind: skillmod.KindPrompt, Instruction: "x", Enabled: true,
	}).Error; err != nil {
		t.Fatalf("create skill: %v", err)
	}
	if err := db.Create(&skillmod.BotSkill{
		ID: uuid.NewString(), BotID: botID, SkillID: skillID, Enabled: true,
	}).Error; err != nil {
		t.Fatalf("create bot_skill: %v", err)
	}
	// 会话与消息
	convID := uuid.NewString()
	if err := db.Create(&convmod.Conversation{
		ID: convID, WorkspaceID: drop.ID, BotID: botID, UserID: owner,
		Title: "待删会话",
	}).Error; err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	msgID := uuid.NewString()
	if err := db.Create(&convmod.Message{
		ID: msgID, ConversationID: convID, Role: "user", Status: "completed",
	}).Error; err != nil {
		t.Fatalf("create message: %v", err)
	}
	if err := db.Create(&convmod.MessagePart{
		ID: uuid.NewString(), MessageID: msgID, PartType: "text", Content: "hi", SortOrder: 0,
	}).Error; err != nil {
		t.Fatalf("create part: %v", err)
	}
	// 模型配置
	if err := db.Create(&modelmod.ModelConfig{
		ID: uuid.NewString(), WorkspaceID: drop.ID, ModelCode: "x", DisplayName: "x", Enabled: true,
	}).Error; err != nil {
		t.Fatalf("create config: %v", err)
	}

	// 保留空间里也造一点数据，确保清理不会误伤。
	keepBotID := uuid.NewString()
	if err := db.Create(&botmod.Bot{
		ID: keepBotID, WorkspaceID: keep.ID, Name: "保留 Bot",
		Temperature: 0.7, MaxTokens: 4096,
	}).Error; err != nil {
		t.Fatalf("create keep bot: %v", err)
	}
	keepSkillID := uuid.NewString()
	if err := db.Create(&skillmod.Skill{
		ID: keepSkillID, WorkspaceID: keep.ID, Name: "保留 Skill",
		Kind: skillmod.KindPrompt, Instruction: "x", Enabled: true,
	}).Error; err != nil {
		t.Fatalf("create keep skill: %v", err)
	}
	if err := db.Create(&skillmod.BotSkill{
		ID: uuid.NewString(), BotID: keepBotID, SkillID: keepSkillID, Enabled: true,
	}).Error; err != nil {
		t.Fatalf("create keep bot_skill: %v", err)
	}
	if err := db.Create(&botmod.Revision{
		ID: uuid.NewString(), BotID: keepBotID, WorkspaceID: keep.ID,
		Version: 1, Payload: `{}`, Summary: "v1",
	}).Error; err != nil {
		t.Fatalf("create keep revision: %v", err)
	}

	// 执行删除
	if err := svc.Delete(ctx, drop.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	// 逐表断言：待删空间的数据一张都不剩
	assertZero := func(table string, query string, args ...any) {
		t.Helper()
		var n int64
		if err := db.Table(table).Where(query, args...).Count(&n).Error; err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if n != 0 {
			t.Fatalf("%s still has %d rows for the deleted workspace", table, n)
		}
	}
	assertZero("ai_bot", "workspace_id = ?", drop.ID)
	assertZero("ai_bot_revision", "workspace_id = ?", drop.ID)
	assertZero("ai_bot_revision", "bot_id = ?", botID)
	assertZero("ai_skill", "workspace_id = ?", drop.ID)
	assertZero("ai_bot_skill", "bot_id = ?", botID)
	assertZero("ai_bot_skill", "skill_id = ?", skillID)
	assertZero("ai_conversation", "workspace_id = ?", drop.ID)
	assertZero("ai_message", "id = ?", msgID)
	assertZero("ai_message_part", "message_id = ?", msgID)
	assertZero("ai_model_config", "workspace_id = ?", drop.ID)
	assertZero("sys_workspace_member", "workspace_id = ?", drop.ID)

	// 保留空间的数据必须完好
	assertPresent := func(table string, query string, args ...any) {
		t.Helper()
		var n int64
		if err := db.Table(table).Where(query, args...).Count(&n).Error; err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if n == 0 {
			t.Fatalf("%s lost a row that should have been kept", table)
		}
	}
	assertPresent("ai_bot", "id = ?", keepBotID)
	assertPresent("ai_bot_revision", "bot_id = ?", keepBotID)
	assertPresent("ai_skill", "id = ?", keepSkillID)
	assertPresent("ai_bot_skill", "skill_id = ?", keepSkillID)
}

// 删除空间时，指向别的空间的 Skill 绑定不能被误删。
func TestDeleteWorkspaceKeepsOtherWorkspaceBindings(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	svc := wsmod.NewService(db)

	owner := uuid.NewString()
	keep, err := svc.Create(ctx, owner, wsmod.CreateInput{Name: "保留空间"})
	if err != nil {
		t.Fatalf("create keep: %v", err)
	}
	drop, err := svc.Create(ctx, owner, wsmod.CreateInput{Name: "待删空间"})
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}

	// 保留空间的 Bot 与 Skill，绑定关系必须活下来。
	keepBotID := uuid.NewString()
	if err := db.Create(&botmod.Bot{
		ID: keepBotID, WorkspaceID: keep.ID, Name: "保留 Bot",
		Temperature: 0.7, MaxTokens: 4096,
	}).Error; err != nil {
		t.Fatalf("create keep bot: %v", err)
	}
	keepSkillID := uuid.NewString()
	if err := db.Create(&skillmod.Skill{
		ID: keepSkillID, WorkspaceID: keep.ID, Name: "保留 Skill",
		Kind: skillmod.KindPrompt, Instruction: "x", Enabled: true,
	}).Error; err != nil {
		t.Fatalf("create keep skill: %v", err)
	}
	bindID := uuid.NewString()
	if err := db.Create(&skillmod.BotSkill{
		ID: bindID, BotID: keepBotID, SkillID: keepSkillID, Enabled: true,
	}).Error; err != nil {
		t.Fatalf("create keep bind: %v", err)
	}

	// 待删空间里也放一个 Bot
	dropBotID := uuid.NewString()
	if err := db.Create(&botmod.Bot{
		ID: dropBotID, WorkspaceID: drop.ID, Name: "待删 Bot",
		Temperature: 0.7, MaxTokens: 4096,
	}).Error; err != nil {
		t.Fatalf("create drop bot: %v", err)
	}

	if err := svc.Delete(ctx, drop.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	var bind skillmod.BotSkill
	if err := db.First(&bind, "id = ?", bindID).Error; err != nil {
		t.Fatalf("keep binding was deleted: %v", err)
	}
	var n int64
	if err := db.Model(&skillmod.BotSkill{}).Where("bot_id = ?", dropBotID).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Fatalf("dropped bot still has %d bindings", n)
	}
}

// 最后一个空间不能删。
func TestDeleteRefusesLastWorkspace(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	svc := wsmod.NewService(db)

	owner := uuid.NewString()
	ws, err := svc.Create(ctx, owner, wsmod.CreateInput{Name: "唯一空间"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := svc.Delete(ctx, ws.ID); err == nil {
		t.Fatal("deleting the last workspace must be rejected")
	}
}

var _ = gorm.ErrRecordNotFound
