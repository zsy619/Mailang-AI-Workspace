package bot_test

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	skillmod "github.com/mailang/mailang-server/internal/modules/skill"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"github.com/mailang/mailang-server/internal/platform/security"
)

func newRevisionFixture(t *testing.T) (*botmod.Service, *skillmod.Service, *gorm.DB, string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/rev.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&modelmod.Provider{}, &modelmod.Model{}, &modelmod.ModelConfig{},
		&botmod.Bot{}, &botmod.Revision{},
		&skillmod.Skill{}, &skillmod.BotSkill{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cipher, _ := security.NewCipher("test-secret")
	configs := modelmod.NewService(db, cipher)
	bots := botmod.NewService(db, configs, nil)
	skills := skillmod.NewService(db)
	bots.SetSkillBinder(skills)

	wsID := uuid.NewString()
	provider := &modelmod.Provider{ID: uuid.NewString(), Name: "演示", Protocol: "mock"}
	model := &modelmod.Model{
		ID: uuid.NewString(), ProviderID: provider.ID,
		ModelCode: "mailang-demo", DisplayName: "演示模型", Capabilities: "streaming",
	}
	cfg := &modelmod.ModelConfig{
		ID: uuid.NewString(), WorkspaceID: wsID, ProviderID: provider.ID, ModelID: model.ID,
		ModelCode: model.ModelCode, DisplayName: model.DisplayName, Enabled: true,
		Temperature: 0.7, MaxTokens: 4096, IsDefault: true,
	}
	for _, row := range []any{provider, model, cfg} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	return bots, skills, db, wsID
}

func seedBot(t *testing.T, bots *botmod.Service, wsID string) string {
	t.Helper()
	dto, err := bots.Create(context.Background(), wsID, botmod.Input{
		Name:         "原始 Bot",
		SystemPrompt: strPtr("第一版提示词"),
	})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	return dto.ID
}

// 创建时就应该有 v1 快照，否则老 Bot 升级后版本历史是空的。
func TestCreateRecordsInitialRevision(t *testing.T) {
	bots, _, _, wsID := newRevisionFixture(t)
	botID := seedBot(t, bots, wsID)

	items, err := bots.ListRevisions(context.Background(), wsID, botID)
	if err != nil {
		t.Fatalf("ListRevisions: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("revisions = %d, want 1", len(items))
	}
	if items[0].Version != 1 {
		t.Fatalf("version = %d, want 1", items[0].Version)
	}
	if !items[0].Current {
		t.Fatal("the only revision must be marked current")
	}
	if items[0].Summary != "创建 Bot" {
		t.Fatalf("summary = %q", items[0].Summary)
	}
}

// 每次修改都要产生一个新版本，且快照记的是「变更后」的状态。
func TestUpdateRecordsNewRevision(t *testing.T) {
	bots, _, _, wsID := newRevisionFixture(t)
	botID := seedBot(t, bots, wsID)
	ctx := context.Background()

	if _, err := bots.Update(ctx, botID, botmod.Input{
		Name:         "改过的 Bot",
		SystemPrompt: strPtr("第二版提示词"),
	}); err != nil {
		t.Fatalf("update: %v", err)
	}

	items, err := bots.ListRevisions(ctx, wsID, botID)
	if err != nil {
		t.Fatalf("ListRevisions: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("revisions = %d, want 2", len(items))
	}
	// 最新在前
	if items[0].Version != 2 || items[1].Version != 1 {
		t.Fatalf("order = %d,%d", items[0].Version, items[1].Version)
	}
	if !items[0].Current || items[1].Current {
		t.Fatalf("current flags wrong: %v %v", items[0].Current, items[1].Current)
	}

	// v2 的快照必须是改后的内容，不是改前的。
	detail, err := bots.GetRevision(ctx, wsID, botID, 2)
	if err != nil {
		t.Fatalf("GetRevision: %v", err)
	}
	if detail.Payload.SystemPrompt != "第二版提示词" {
		t.Fatalf("v2 prompt = %q", detail.Payload.SystemPrompt)
	}
	if detail.Payload.Name != "改过的 Bot" {
		t.Fatalf("v2 name = %q", detail.Payload.Name)
	}

	// v1 保留原始内容
	v1, err := bots.GetRevision(ctx, wsID, botID, 1)
	if err != nil {
		t.Fatalf("GetRevision v1: %v", err)
	}
	if v1.Payload.SystemPrompt != "第一版提示词" {
		t.Fatalf("v1 prompt = %q", v1.Payload.SystemPrompt)
	}
	if v1.Payload.Name != "原始 Bot" {
		t.Fatalf("v1 name = %q", v1.Payload.Name)
	}

	// 变更摘要要说明改了什么
	if !strings.Contains(items[0].Summary, "系统提示词") {
		t.Fatalf("summary = %q, should mention the prompt", items[0].Summary)
	}
}

// 回滚要真的把配置写回去，并产生一条新版本（回滚本身可撤销）。
func TestRestoreWritesBackAndRecordsRevision(t *testing.T) {
	bots, _, _, wsID := newRevisionFixture(t)
	botID := seedBot(t, bots, wsID)
	ctx := context.Background()

	if _, err := bots.Update(ctx, botID, botmod.Input{
		Name:         "改坏的 Bot",
		SystemPrompt: strPtr("写坏的提示词"),
	}); err != nil {
		t.Fatalf("update: %v", err)
	}

	dto, err := bots.Restore(ctx, wsID, botID, 1)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if dto.Name != "原始 Bot" {
		t.Fatalf("restored name = %q", dto.Name)
	}
	if dto.SystemPrompt != "第一版提示词" {
		t.Fatalf("restored prompt = %q", dto.SystemPrompt)
	}

	items, err := bots.ListRevisions(ctx, wsID, botID)
	if err != nil {
		t.Fatalf("ListRevisions: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("revisions = %d, want 3 (restore creates one)", len(items))
	}
	if items[0].Version != 3 {
		t.Fatalf("latest version = %d, want 3", items[0].Version)
	}
	if !strings.Contains(items[0].Summary, "回滚到 v1") {
		t.Fatalf("summary = %q", items[0].Summary)
	}
	if !items[0].Current {
		t.Fatal("the rollback revision must be current")
	}
}

// 回滚错了还能再退回去：回滚到 v1 之后再回滚到 v2，
// 应该能拿回「写坏的提示词」。
func TestRestoreIsReversible(t *testing.T) {
	bots, _, _, wsID := newRevisionFixture(t)
	botID := seedBot(t, bots, wsID)
	ctx := context.Background()

	if _, err := bots.Update(ctx, botID, botmod.Input{
		SystemPrompt: strPtr("第二版提示词"),
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := bots.Restore(ctx, wsID, botID, 1); err != nil {
		t.Fatalf("restore v1: %v", err)
	}
	// v2 仍然是「第二版提示词」
	dto, err := bots.Restore(ctx, wsID, botID, 2)
	if err != nil {
		t.Fatalf("restore v2: %v", err)
	}
	if dto.SystemPrompt != "第二版提示词" {
		t.Fatalf("prompt = %q, want 第二版提示词", dto.SystemPrompt)
	}
}

// Skill 绑定也是 Bot 配置的一部分：回滚要把它一起退回去。
func TestRestoreAlsoRollsBackSkillBindings(t *testing.T) {
	bots, skills, db, wsID := newRevisionFixture(t)
	botID := seedBot(t, bots, wsID)
	ctx := context.Background()

	skill := &skillmod.Skill{
		ID: uuid.NewString(), WorkspaceID: wsID, Name: "测试技能",
		Kind: skillmod.KindPrompt, Instruction: "先给结论", Enabled: true,
	}
	if err := db.Create(skill).Error; err != nil {
		t.Fatalf("create skill: %v", err)
	}
	if err := skills.SetBotSkills(ctx, wsID, botID, []string{skill.ID}); err != nil {
		t.Fatalf("bind: %v", err)
	}
	// 绑定变更也要记一个版本，否则回滚退不回绑定。
	if err := bots.RecordBotRevision(ctx, wsID, botID, "调整 Skill 绑定"); err != nil {
		t.Fatalf("record revision: %v", err)
	}

	// 解除绑定并记版本
	if err := skills.SetBotSkills(ctx, wsID, botID, nil); err != nil {
		t.Fatalf("unbind: %v", err)
	}
	if err := bots.RecordBotRevision(ctx, wsID, botID, "调整 Skill 绑定"); err != nil {
		t.Fatalf("record revision 2: %v", err)
	}

	ids, err := skills.BotSkillIDs(ctx, botID)
	if err != nil {
		t.Fatalf("BotSkillIDs: %v", err)
	}
	if len(ids) != 0 {
		t.Fatalf("expected no bindings, got %v", ids)
	}

	// 回滚到有绑定的那个版本
	items, err := bots.ListRevisions(ctx, wsID, botID)
	if err != nil {
		t.Fatalf("ListRevisions: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("revisions = %d, want 3", len(items))
	}
	if _, err := bots.Restore(ctx, wsID, botID, 2); err != nil {
		t.Fatalf("restore: %v", err)
	}

	ids, err = skills.BotSkillIDs(ctx, botID)
	if err != nil {
		t.Fatalf("BotSkillIDs after restore: %v", err)
	}
	if len(ids) != 1 || ids[0] != skill.ID {
		t.Fatalf("bindings after restore = %v, want [%s]", ids, skill.ID)
	}
}

// 被删掉的 Skill 不能被回滚绑回来（绑了也查不到，只留脏数据）。
func TestRestoreSkipsDeletedSkills(t *testing.T) {
	bots, skills, db, wsID := newRevisionFixture(t)
	botID := seedBot(t, bots, wsID)
	ctx := context.Background()

	skill := &skillmod.Skill{
		ID: uuid.NewString(), WorkspaceID: wsID, Name: "会被删掉的技能",
		Kind: skillmod.KindPrompt, Instruction: "x", Enabled: true,
	}
	if err := db.Create(skill).Error; err != nil {
		t.Fatalf("create skill: %v", err)
	}
	if err := skills.SetBotSkills(ctx, wsID, botID, []string{skill.ID}); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err := bots.RecordBotRevision(ctx, wsID, botID, "调整 Skill 绑定"); err != nil {
		t.Fatalf("record: %v", err)
	}

	// 删掉这个 Skill
	if err := db.Delete(&skillmod.Skill{}, "id = ?", skill.ID).Error; err != nil {
		t.Fatalf("delete skill: %v", err)
	}

	if _, err := bots.Restore(ctx, wsID, botID, 2); err != nil {
		t.Fatalf("restore must not fail on a deleted skill: %v", err)
	}
	ids, err := skills.BotSkillIDs(ctx, botID)
	if err != nil {
		t.Fatalf("BotSkillIDs: %v", err)
	}
	if len(ids) != 0 {
		t.Fatalf("deleted skill must not be re-bound, got %v", ids)
	}
}

// 跨空间的 Bot 不能读版本、不能回滚。
func TestRevisionsAreWorkspaceScoped(t *testing.T) {
	bots, _, _, wsID := newRevisionFixture(t)
	botID := seedBot(t, bots, wsID)
	ctx := context.Background()

	if _, err := bots.ListRevisions(ctx, "other-ws", botID); err == nil {
		t.Fatal("cross-workspace list must fail")
	}
	if _, err := bots.GetRevision(ctx, "other-ws", botID, 1); err == nil {
		t.Fatal("cross-workspace get must fail")
	}
	if _, err := bots.Restore(ctx, "other-ws", botID, 1); err == nil {
		t.Fatal("cross-workspace restore must fail")
	}
}

// 回滚不存在的版本要报错，不是静默成功。
func TestRestoreUnknownVersionFails(t *testing.T) {
	bots, _, _, wsID := newRevisionFixture(t)
	botID := seedBot(t, bots, wsID)

	if _, err := bots.Restore(context.Background(), wsID, botID, 99); err == nil {
		t.Fatal("unknown version must be rejected")
	}
}

// 什么都没改就不该生成新版本：否则每次点「保存」都会多一条垃圾记录。
func TestNoOpUpdateDoesNotCreateRevision(t *testing.T) {
	bots, _, _, wsID := newRevisionFixture(t)
	botID := seedBot(t, bots, wsID)
	ctx := context.Background()

	before, err := bots.GetDTO(ctx, botID)
	if err != nil {
		t.Fatalf("GetDTO: %v", err)
	}
	// 提交完全相同的配置
	if _, err := bots.Update(ctx, botID, botmod.Input{
		Name:           before.Name,
		Description:    strPtr(before.Description),
		SystemPrompt:   strPtr(before.SystemPrompt),
		Temperature:    &before.Temperature,
		MaxTokens:      &before.MaxTokens,
		WelcomeMessage: strPtr(before.WelcomeMessage),
		Tags:           before.Tags,
	}); err != nil {
		t.Fatalf("update: %v", err)
	}

	items, err := bots.ListRevisions(ctx, wsID, botID)
	if err != nil {
		t.Fatalf("ListRevisions: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("revisions = %d, want 1 (no-op must not add one)", len(items))
	}
}

// 真有改动时必须生成新版本。
func TestRealUpdateStillCreatesRevision(t *testing.T) {
	bots, _, _, wsID := newRevisionFixture(t)
	botID := seedBot(t, bots, wsID)
	ctx := context.Background()

	if _, err := bots.Update(ctx, botID, botmod.Input{
		SystemPrompt: strPtr("换了个提示词"),
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	items, err := bots.ListRevisions(ctx, wsID, botID)
	if err != nil {
		t.Fatalf("ListRevisions: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("revisions = %d, want 2", len(items))
	}
}

// 删除 Bot 时，关联的绑定与版本历史必须一起清掉。
//
// 留着它们会变成看不见的孤儿行：功能上不影响（查不到就是查不到），
// 但会让统计失真，且数据无限堆积。
func TestDeleteBotRemovesBindingsAndRevisions(t *testing.T) {
	bots, skills, db, wsID := newRevisionFixture(t)
	ctx := context.Background()

	botID := seedBot(t, bots, wsID)
	skill := &skillmod.Skill{
		ID: uuid.NewString(), WorkspaceID: wsID, Name: "要绑的技能",
		Kind: skillmod.KindPrompt, Instruction: "x", Enabled: true,
	}
	if err := db.Create(skill).Error; err != nil {
		t.Fatalf("create skill: %v", err)
	}
	if err := skills.SetBotSkills(ctx, wsID, botID, []string{skill.ID}); err != nil {
		t.Fatalf("bind: %v", err)
	}

	var revCount int64
	if err := db.Model(&botmod.Revision{}).Where("bot_id = ?", botID).Count(&revCount).Error; err != nil {
		t.Fatalf("count revisions: %v", err)
	}
	if revCount == 0 {
		t.Fatal("expected at least one revision before delete")
	}

	if err := bots.Delete(ctx, botID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	var n int64
	if err := db.Model(&skillmod.BotSkill{}).Where("bot_id = ?", botID).Count(&n).Error; err != nil {
		t.Fatalf("count bindings: %v", err)
	}
	if n != 0 {
		t.Fatalf("bindings left = %d, want 0", n)
	}
	if err := db.Model(&botmod.Revision{}).Where("bot_id = ?", botID).Count(&n).Error; err != nil {
		t.Fatalf("count revisions: %v", err)
	}
	if n != 0 {
		t.Fatalf("revisions left = %d, want 0", n)
	}

	// Skill 本身要留着（它属于空间，不是 Bot）。
	var skillCount int64
	if err := db.Model(&skillmod.Skill{}).Where("id = ?", skill.ID).Count(&skillCount).Error; err != nil {
		t.Fatalf("count skill: %v", err)
	}
	if skillCount != 1 {
		t.Fatalf("skill was deleted along with the bot")
	}
}
