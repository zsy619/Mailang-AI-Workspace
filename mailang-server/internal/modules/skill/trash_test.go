package skill

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/mailang/mailang-server/pkg/apperr"
)

func statusOf(err error) int {
	var appErr *apperr.Error
	if errors.As(err, &appErr) {
		return appErr.Status
	}
	return 0
}

// 删除 Skill 后它必须从普通列表里消失，但还能从回收站找回来。
func TestDeleteMovesToTrashAndRestoreBringsBack(t *testing.T) {
	svc, db := newSkillDB(t)
	ctx := context.Background()

	dto, err := svc.Create(ctx, "ws-a", Input{Name: "写作", Kind: KindPrompt, Instruction: "先给结论"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if err := svc.Delete(ctx, "ws-a", dto.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	// 普通列表里看不到了。
	items, err := svc.List(ctx, "ws-a")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("deleted skill still visible: %+v", items)
	}
	// 直接取也取不到。
	if _, err := svc.Get(ctx, "ws-a", dto.ID); statusOf(err) != 404 {
		t.Fatalf("expected 404 for deleted skill, got %v", err)
	}
	// 回收站里能看到。
	trashed, err := svc.ListDeleted(ctx, "ws-a", 30)
	if err != nil {
		t.Fatalf("list deleted: %v", err)
	}
	if len(trashed) != 1 || trashed[0].ID != dto.ID {
		t.Fatalf("skill not in trash: %+v", trashed)
	}
	if trashed[0].DeletedAt == nil {
		t.Fatal("deleted_at should be set in trash listing")
	}

	// 恢复。
	restored, err := svc.Restore(ctx, "ws-a", dto.ID)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if restored.ID != dto.ID {
		t.Fatalf("restored wrong skill: %+v", restored)
	}
	items, err = svc.List(ctx, "ws-a")
	if err != nil || len(items) != 1 {
		t.Fatalf("restored skill not visible: %+v %v", items, err)
	}
	// 回收站空了。
	trashed, err = svc.ListDeleted(ctx, "ws-a", 30)
	if err != nil || len(trashed) != 0 {
		t.Fatalf("trash should be empty: %+v %v", trashed, err)
	}
	_ = db
}

// 移入回收站的 Skill 不能继续影响 Bot 的提示词。
//
// 这条最关键——BoundToBot 用的是裸 SQL，Gorm 的软删除过滤不生效，
// 忘了加 deleted_at IS NULL 的话，回收站里的 Skill 仍会被注入提示词。
func TestTrashedSkillIsNotInjectedIntoBotPrompt(t *testing.T) {
	svc, db := newSkillDB(t)
	ctx := context.Background()

	dto, err := svc.Create(ctx, "ws-a", Input{Name: "写作", Kind: KindPrompt, Instruction: "机密指令"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	botID := uuid.NewString()
	if err := db.Create(&BotSkill{ID: uuid.NewString(), BotID: botID, SkillID: dto.ID, Enabled: true}).Error; err != nil {
		t.Fatalf("bind: %v", err)
	}

	// 删除前：能绑上。
	bound, err := svc.BoundToBot(ctx, botID)
	if err != nil || len(bound) != 1 {
		t.Fatalf("expected bound skill, got %+v %v", bound, err)
	}

	if err := svc.Delete(ctx, "ws-a", dto.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	// 删除后：不能再绑上（裸 SQL 软删除过滤的回归柱）。
	bound, err = svc.BoundToBot(ctx, botID)
	if err != nil {
		t.Fatalf("bound: %v", err)
	}
	if len(bound) != 0 {
		t.Fatalf("trashed skill still bound to bot: %+v", bound)
	}
	// 绑定行保留：恢复后能原样回来，用户不用挨个 Bot 重新勾选。
	var n int64
	if err := db.Model(&BotSkill{}).Where("skill_id = ?", dto.ID).Count(&n).Error; err != nil {
		t.Fatalf("count bindings: %v", err)
	}
	if n != 1 {
		t.Fatalf("binding row should survive soft delete, got %d", n)
	}
}

// 指向回收站 Skill 的残行不能被注入提示词。
//
// 这条针对的是 BoundToBot 的裸 SQL：Gorm 的软删除过滤对它不生效。
// 正常路径下 Delete 会同时断掉绑定，所以残行不会凭空出现；
// 但只要出现一条（比如历史数据、并发写入、手工改库），
// 那条 Skill 就会继续影响模型行为，而用户在列表里根本看不到它。
//
// 所以过滤条件必须自己写，不能依赖 Delete 时清理绑定。
func TestStaleBindingToTrashedSkillIsNotInjected(t *testing.T) {
	svc, db := newSkillDB(t)
	ctx := context.Background()

	dto, err := svc.Create(ctx, "ws-a", Input{Name: "写作", Kind: KindPrompt, Instruction: "机密指令"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	botID := uuid.NewString()

	// 软删除 Skill，但故意留下一条指向它的绑定残行。
	if err := db.Delete(&Skill{}, "id = ?", dto.ID).Error; err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	if err := db.Create(&BotSkill{ID: uuid.NewString(), BotID: botID, SkillID: dto.ID, Enabled: true}).Error; err != nil {
		t.Fatalf("create stale binding: %v", err)
	}

	bound, err := svc.BoundToBot(ctx, botID)
	if err != nil {
		t.Fatalf("bound: %v", err)
	}
	if len(bound) != 0 {
		t.Fatalf("trashed skill injected via stale binding: %+v", bound)
	}
}

// 反过来：恢复后的 Skill 应该重新能绑定、也能被注入。
//
// 语义：软删除是「藏起来」，绑定行保留；恢复后一切如初。
func TestRestoredSkillCanBeBoundAgain(t *testing.T) {
	svc, db := newSkillDB(t)
	ctx := context.Background()

	dto, err := svc.Create(ctx, "ws-a", Input{Name: "写作", Kind: KindPrompt, Instruction: "机密指令"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	botID := uuid.NewString()
	if err := db.Create(&BotSkill{ID: uuid.NewString(), BotID: botID, SkillID: dto.ID, Enabled: true}).Error; err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err := svc.Delete(ctx, "ws-a", dto.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := svc.Restore(ctx, "ws-a", dto.ID); err != nil {
		t.Fatalf("restore: %v", err)
	}

	bound, err := svc.BoundToBot(ctx, botID)
	if err != nil {
		t.Fatalf("bound: %v", err)
	}
	if len(bound) != 1 {
		t.Fatalf("restored skill should be bindable: %+v", bound)
	}
}

// 彻底删除必须先经过软删除这一步（与会话一致）。
func TestPurgeRequiresTrashedState(t *testing.T) {
	svc, _ := newSkillDB(t)
	ctx := context.Background()

	dto, err := svc.Create(ctx, "ws-a", Input{Name: "写作", Kind: KindPrompt, Instruction: "x"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// 没删就想彻底删：拒绝。
	if err := svc.Purge(ctx, "ws-a", dto.ID); statusOf(err) != 409 {
		t.Fatalf("expected 409, got %v", err)
	}
	if err := svc.Delete(ctx, "ws-a", dto.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	// 删过之后：允许。
	if err := svc.Purge(ctx, "ws-a", dto.ID); err != nil {
		t.Fatalf("purge: %v", err)
	}
	trashed, err := svc.ListDeleted(ctx, "ws-a", 30)
	if err != nil || len(trashed) != 0 {
		t.Fatalf("trash should be empty after purge: %+v %v", trashed, err)
	}
	// 彻底删除后彻底没了（含 Unscoped 查询）。
	var n int64
	if err := svc.db.Unscoped().Model(&Skill{}).Where("id = ?", dto.ID).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Fatalf("purged skill still in table")
	}
}

// 跨空间操作必须被拒：不能恢复别的空间的 Skill。
func TestTrashOperationsAreWorkspaceScoped(t *testing.T) {
	svc, _ := newSkillDB(t)
	ctx := context.Background()

	dto, err := svc.Create(ctx, "ws-a", Input{Name: "写作", Kind: KindPrompt, Instruction: "x"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := svc.Delete(ctx, "ws-a", dto.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	// ws-b 看不到 ws-a 的回收站。
	trashed, err := svc.ListDeleted(ctx, "ws-b", 30)
	if err != nil || len(trashed) != 0 {
		t.Fatalf("cross-workspace trash leak: %+v %v", trashed, err)
	}
	// ws-b 不能恢复 ws-a 的 Skill。
	if _, err := svc.Restore(ctx, "ws-b", dto.ID); statusOf(err) != 404 {
		t.Fatalf("expected 404 for cross-workspace restore, got %v", err)
	}
	// ws-b 不能彻底删除 ws-a 的 Skill。
	if err := svc.Purge(ctx, "ws-b", dto.ID); statusOf(err) != 404 {
		t.Fatalf("expected 404 for cross-workspace purge, got %v", err)
	}
	// ws-b 不能清空 ws-a 的回收站。
	purged, err := svc.PurgeAll(ctx, "ws-b")
	if err != nil || purged != 0 {
		t.Fatalf("cross-workspace purge all: %d %v", purged, err)
	}
	// 原件还在。
	trashed, err = svc.ListDeleted(ctx, "ws-a", 30)
	if err != nil || len(trashed) != 1 {
		t.Fatalf("skill should survive: %+v %v", trashed, err)
	}
}

// 清空回收站只销毁已软删除的，在用的不受影响。
func TestPurgeAllOnlyRemovesTrashed(t *testing.T) {
	svc, _ := newSkillDB(t)
	ctx := context.Background()

	keep, err := svc.Create(ctx, "ws-a", Input{Name: "在用", Kind: KindPrompt, Instruction: "x"})
	if err != nil {
		t.Fatalf("create keep: %v", err)
	}
	gone, err := svc.Create(ctx, "ws-a", Input{Name: "已删", Kind: KindPrompt, Instruction: "x"})
	if err != nil {
		t.Fatalf("create gone: %v", err)
	}
	if err := svc.Delete(ctx, "ws-a", gone.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	purged, err := svc.PurgeAll(ctx, "ws-a")
	if err != nil || purged != 1 {
		t.Fatalf("purge all: %d %v", purged, err)
	}
	items, err := svc.List(ctx, "ws-a")
	if err != nil || len(items) != 1 || items[0].ID != keep.ID {
		t.Fatalf("live skill must survive: %+v %v", items, err)
	}
}

// 内置 Skill 不可删（但可以停用）。
func TestBuiltinSkillCannotBeDeleted(t *testing.T) {
	svc, db := newSkillDB(t)
	ctx := context.Background()

	row := &Skill{
		ID: uuid.NewString(), WorkspaceID: "ws-a", Name: "代码分析",
		Kind: KindPrompt, Instruction: "x", Enabled: true, Builtin: true,
	}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := svc.Delete(ctx, "ws-a", row.ID); statusOf(err) != 400 {
		t.Fatalf("expected 400 for builtin delete, got %v", err)
	}
}

// 用户删掉内置 Skill（测试用：绕过内置保护直接软删除）后，
// EnsureWorkspaceSkills 不能把它又建一遍——否则回收站永远清不干净。
func TestEnsureWorkspaceSkillsDoesNotResurrectTrashedBuiltin(t *testing.T) {
	_, db := newSkillDB(t)

	created, err := EnsureWorkspaceSkills(db, "ws-a")
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if created != int64(len(Builtins())) {
		t.Fatalf("expected %d builtins, got %d", len(Builtins()), created)
	}

	// 软删除一个内置 Skill（模拟内置保护被绕过）。
	var target Skill
	if err := db.Where("workspace_id = ? AND name = ?", "ws-a", Builtins()[0].Name).First(&target).Error; err != nil {
		t.Fatalf("find builtin: %v", err)
	}
	if err := db.Delete(&Skill{}, "id = ?", target.ID).Error; err != nil {
		t.Fatalf("soft delete builtin: %v", err)
	}

	// 再跑一次补齐：不该复活。
	created, err = EnsureWorkspaceSkills(db, "ws-a")
	if err != nil {
		t.Fatalf("ensure again: %v", err)
	}
	if created != 0 {
		t.Fatalf("trashed builtin was resurrected (%d rows created)", created)
	}
	var n int64
	if err := db.Model(&Skill{}).Where("workspace_id = ? AND name = ?", "ws-a", Builtins()[0].Name).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Fatalf("trashed builtin visible in normal query")
	}
}

// 回收站计数用于 UI 角标。
func TestTrashedCount(t *testing.T) {
	svc, _ := newSkillDB(t)
	ctx := context.Background()

	dto, err := svc.Create(ctx, "ws-a", Input{Name: "写作", Kind: KindPrompt, Instruction: "x"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	n, err := svc.TrashedCount(ctx, "ws-a")
	if err != nil || n != 0 {
		t.Fatalf("expected 0, got %d %v", n, err)
	}
	if err := svc.Delete(ctx, "ws-a", dto.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	n, err = svc.TrashedCount(ctx, "ws-a")
	if err != nil || n != 1 {
		t.Fatalf("expected 1, got %d %v", n, err)
	}
}
