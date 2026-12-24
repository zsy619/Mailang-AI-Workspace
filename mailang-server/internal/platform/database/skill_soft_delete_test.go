package database

import (
	"testing"

	"github.com/google/uuid"

	skillmod "github.com/mailang/mailang-server/internal/modules/skill"
)

// 迁移 12 给 ai_skill 加 deleted_at（Skill 回收站）。
//
// 老库里这张表没有这一列。升级后必须：
//   - 补上列
//   - 已有行不受影响（deleted_at 为空 = 在用）
//
// 漏掉任何一步，旧库升级后要么写不进去，要么所有 Skill 都「在回收站里」。
func TestMigrationAddsSkillDeletedAt(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/skill_soft_delete.db")

	// 造一个「迁移 12 之前」的状态：表在，但没有 deleted_at 列。
	if err := db.Exec(`CREATE TABLE ai_skill (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		description TEXT,
		icon TEXT,
		category TEXT,
		kind TEXT DEFAULT 'prompt',
		instruction TEXT,
		tool_name TEXT,
		workspace_id TEXT,
		enabled NUMERIC DEFAULT 1,
		builtin NUMERIC DEFAULT 0,
		created_at DATETIME,
		updated_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create legacy ai_skill: %v", err)
	}
	legacyID := uuid.NewString()
	if err := db.Exec(
		`INSERT INTO ai_skill (id, name, workspace_id, enabled) VALUES (?, '旧 Skill', 'ws-1', 1)`,
		legacyID,
	).Error; err != nil {
		t.Fatalf("seed legacy skill: %v", err)
	}

	// 确认升级前确实没有这一列。
	if db.Migrator().HasColumn(&skillmod.Skill{}, "deleted_at") {
		t.Fatal("legacy table should not have deleted_at yet")
	}

	// 跑迁移 12。
	found := false
	for _, m := range migrations() {
		if m.Version != 12 {
			continue
		}
		found = true
		if err := m.Up(db); err != nil {
			t.Fatalf("apply v12: %v", err)
		}
	}
	if !found {
		t.Fatal("migration 12 not found")
	}

	// 列必须在了。
	if !db.Migrator().HasColumn(&skillmod.Skill{}, "deleted_at") {
		t.Fatal("deleted_at column missing after migration")
	}

	// 已有行不受影响：在用状态（deleted_at 为空）。
	var row skillmod.Skill
	if err := db.First(&row, "id = ?", legacyID).Error; err != nil {
		t.Fatalf("load legacy skill: %v", err)
	}
	if row.DeletedAt.Valid {
		t.Fatal("legacy skill must not be marked as deleted")
	}
	if row.Name != "旧 Skill" {
		t.Fatalf("legacy skill corrupted: %+v", row)
	}

	// 新写入的行也必须可写（列类型与 Gorm 的软删除约定匹配）。
	newID := uuid.NewString()
	if err := db.Create(&skillmod.Skill{
		ID: newID, WorkspaceID: "ws-1", Name: "新 Skill", Kind: skillmod.KindPrompt,
		Instruction: "x", Enabled: true,
	}).Error; err != nil {
		t.Fatalf("create after migration: %v", err)
	}
	// 软删除它，再查：普通查询里应该查不到。
	if err := db.Delete(&skillmod.Skill{}, "id = ?", newID).Error; err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	var count int64
	if err := db.Model(&skillmod.Skill{}).Where("id = ?", newID).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("soft-deleted skill still visible in normal query: %d", count)
	}
	// Unscoped 能查到。
	if err := db.Unscoped().Model(&skillmod.Skill{}).Where("id = ?", newID).Count(&count).Error; err != nil {
		t.Fatalf("count unscoped: %v", err)
	}
	if count != 1 {
		t.Fatalf("soft-deleted skill should still exist in table: %d", count)
	}
}
