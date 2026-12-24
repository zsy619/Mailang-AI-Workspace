package skill

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func newSkillDBIn(t *testing.T, workspaceID string) (*Service, *gorm.DB) {
	t.Helper()
	svc, db := newSkillDB(t)
	if workspaceID != "" {
		if err := db.Model(&Skill{}).Where("1 = 1").Update("workspace_id", workspaceID).Error; err != nil {
			t.Fatalf("backfill workspace: %v", err)
		}
	}
	return svc, db
}

// 创建的 Skill 必须落在指定工作空间，别的空间看不到。
func TestCreateScopesToWorkspace(t *testing.T) {
	svc, db := newSkillDBIn(t, "ws-a")
	ctx := context.Background()

	dto, err := svc.Create(ctx, "ws-a", Input{Name: "写作", Kind: KindPrompt, Instruction: "先给结论"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if dto.WorkspaceID != "ws-a" {
		t.Fatalf("workspace = %q, want ws-a", dto.WorkspaceID)
	}

	items, err := svc.List(ctx, "ws-a")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("ws-a sees %d skills, want 1", len(items))
	}

	items, err = svc.List(ctx, "ws-b")
	if err != nil {
		t.Fatalf("List ws-b: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("ws-b sees %d skills, want 0", len(items))
	}

	// 跨空间读取按不存在处理。
	if _, err := svc.Get(ctx, "ws-b", dto.ID); err == nil {
		t.Fatal("cross-workspace read must fail")
	}

	var row Skill
	if err := db.First(&row, "id = ?", dto.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.WorkspaceID != "ws-a" {
		t.Fatalf("stored workspace = %q", row.WorkspaceID)
	}
}

// 指令型必须有指令内容；工具型必须有工具名。
func TestCreateValidatesKind(t *testing.T) {
	svc, _ := newSkillDB(t)
	ctx := context.Background()

	if _, err := svc.Create(ctx, "ws", Input{Name: "空指令", Kind: KindPrompt}); err == nil {
		t.Fatal("prompt skill without instruction must be rejected")
	}
	if _, err := svc.Create(ctx, "ws", Input{Name: "无工具", Kind: KindTool}); err == nil {
		t.Fatal("tool skill without tool must be rejected")
	}
	if _, err := svc.Create(ctx, "ws", Input{Name: "", Kind: KindPrompt, Instruction: "x"}); err == nil {
		t.Fatal("empty name must be rejected")
	}
}

// 工具名必须在注册表里，否则前端可以凭空造一个工具名。
func TestCreateRejectsUnknownTool(t *testing.T) {
	svc, _ := newSkillDB(t)
	svc.SetAllowedTools([]string{"list_bots", "current_time"})
	ctx := context.Background()

	if _, err := svc.Create(ctx, "ws", Input{Name: "坏工具", Kind: KindTool, ToolName: "rm_rf"}); err == nil {
		t.Fatal("unknown tool must be rejected")
	}
	dto, err := svc.Create(ctx, "ws", Input{Name: "好工具", Kind: KindTool, ToolName: "current_time"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if dto.ToolName != "current_time" {
		t.Fatalf("tool = %q", dto.ToolName)
	}
}

// 更新：字段按「传了就改」，enabled 用指针区分「没传」与「显式 false」。
func TestUpdateAppliesFields(t *testing.T) {
	svc, _ := newSkillDBIn(t, "ws-a")
	ctx := context.Background()

	created, err := svc.Create(ctx, "ws-a", Input{Name: "旧名", Kind: KindPrompt, Instruction: "旧指令"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	updated, err := svc.Update(ctx, "ws-a", created.ID, Input{Name: "新名", Kind: KindPrompt, Instruction: "新指令"})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Name != "新名" || updated.Instruction != "新指令" {
		t.Fatalf("updated = %+v", updated)
	}
	if !updated.Enabled {
		t.Fatal("enabled must stay true when not provided")
	}

	off := false
	updated, err = svc.Update(ctx, "ws-a", created.ID, Input{Name: "新名", Kind: KindPrompt, Instruction: "新指令", Enabled: &off})
	if err != nil {
		t.Fatalf("Update disabled: %v", err)
	}
	if updated.Enabled {
		t.Fatal("enabled=false must be applied")
	}
}

// 跨空间更新/删除必须失败。
func TestUpdateAndDeleteAreWorkspaceScoped(t *testing.T) {
	svc, _ := newSkillDBIn(t, "ws-a")
	ctx := context.Background()

	created, err := svc.Create(ctx, "ws-a", Input{Name: "A", Kind: KindPrompt, Instruction: "x"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.Update(ctx, "ws-b", created.ID, Input{Name: "B", Kind: KindPrompt, Instruction: "y"}); err == nil {
		t.Fatal("cross-workspace update must fail")
	}
	if err := svc.Delete(ctx, "ws-b", created.ID); err == nil {
		t.Fatal("cross-workspace delete must fail")
	}
	if _, err := svc.Get(ctx, "ws-a", created.ID); err != nil {
		t.Fatalf("skill must survive cross-workspace delete attempt: %v", err)
	}
}

// 删除 Skill 时绑定**不能**被注入到 Bot，但绑定行保留以便恢复。
//
// 语义（2026-12-23 起）：删除改成软删除（进回收站）。
// 绑定行保留 → 恢复后一切如初，用户不用挨个 Bot 重新勾选；
// BoundToBot 会过滤已删除的 Skill → 它不再影响提示词。
// 真正断开绑定发生在 Purge（彻底删除）。
func TestTrashedSkillKeepsBindingsButIsNotInjected(t *testing.T) {
	svc, db := newSkillDBIn(t, "ws-a")
	ctx := context.Background()
	botID := uuid.NewString()

	created, err := svc.Create(ctx, "ws-a", Input{Name: "待删", Kind: KindPrompt, Instruction: "x"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.SetBotSkills(ctx, "ws-a", botID, []string{created.ID}); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err := svc.Delete(ctx, "ws-a", created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	// 绑定行保留。
	var n int64
	if err := db.Model(&BotSkill{}).Where("skill_id = ?", created.ID).Count(&n).Error; err != nil {
		t.Fatalf("count bindings: %v", err)
	}
	if n != 1 {
		t.Fatalf("bindings should survive soft delete, got %d", n)
	}
	// 但不能再被注入提示词。
	bound, err := svc.BoundToBot(ctx, botID)
	if err != nil {
		t.Fatalf("BoundToBot: %v", err)
	}
	if len(bound) != 0 {
		t.Fatalf("trashed skill must not be injected: %+v", bound)
	}
	// 彻底删除才真正断绑定。
	if err := svc.Purge(ctx, "ws-a", created.ID); err != nil {
		t.Fatalf("Purge: %v", err)
	}
	if err := db.Model(&BotSkill{}).Where("skill_id = ?", created.ID).Count(&n).Error; err != nil {
		t.Fatalf("count bindings: %v", err)
	}
	if n != 0 {
		t.Fatalf("bindings left after purge = %d, want 0", n)
	}
}

// 绑定时不能引用别的空间的 Skill。
func TestSetBotSkillsRejectsCrossWorkspaceSkill(t *testing.T) {
	svc, _ := newSkillDB(t)
	ctx := context.Background()

	other, err := svc.Create(ctx, "ws-b", Input{Name: "别的空间", Kind: KindPrompt, Instruction: "x"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.SetBotSkills(ctx, "ws-a", uuid.NewString(), []string{other.ID}); err == nil {
		t.Fatal("binding a foreign skill must be rejected")
	}
}

// 内置 Skill 会自动补齐到新空间，且不覆盖用户改过的内容。
func TestEnsureWorkspaceSkillsIsIdempotent(t *testing.T) {
	svc, db := newSkillDB(t)
	ctx := context.Background()

	created, err := EnsureWorkspaceSkills(db, "ws-new")
	if err != nil {
		t.Fatalf("EnsureWorkspaceSkills: %v", err)
	}
	if created == 0 {
		t.Fatal("expected builtin skills to be created")
	}

	// 用户改了其中一个的指令。
	var target Skill
	if err := db.Where("workspace_id = ? AND name = ?", "ws-new", "代码分析").First(&target).Error; err != nil {
		t.Fatalf("load builtin: %v", err)
	}
	if err := db.Model(&Skill{}).Where("id = ?", target.ID).
		Update("instruction", "我的版本").Error; err != nil {
		t.Fatalf("edit: %v", err)
	}

	again, err := EnsureWorkspaceSkills(db, "ws-new")
	if err != nil {
		t.Fatalf("EnsureWorkspaceSkills again: %v", err)
	}
	if again != 0 {
		t.Fatalf("second run created %d, want 0", again)
	}
	var reloaded Skill
	if err := db.First(&reloaded, "id = ?", target.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.Instruction != "我的版本" {
		t.Fatalf("user edit was overwritten: %q", reloaded.Instruction)
	}
	if !reloaded.Builtin {
		t.Fatal("builtin flag must be set")
	}

	items, err := svc.List(ctx, "ws-new")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != len(Builtins()) {
		t.Fatalf("skills = %d, want %d", len(items), len(Builtins()))
	}
}
