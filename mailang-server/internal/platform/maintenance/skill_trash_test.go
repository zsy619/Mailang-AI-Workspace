package maintenance

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// skill 是巡检/清理用的最小模型。
type skill struct {
	ID          string `gorm:"type:varchar(36);primaryKey"`
	WorkspaceID string `gorm:"type:varchar(36)"`
	Name        string `gorm:"type:varchar(64)"`
	DeletedAt   *time.Time
}

func (skill) TableName() string { return "ai_skill" }

type botSkill struct {
	ID      string `gorm:"type:varchar(36);primaryKey"`
	BotID   string `gorm:"type:varchar(36)"`
	SkillID string `gorm:"type:varchar(36)"`
}

func (botSkill) TableName() string { return "ai_bot_skill" }

// skillJanitorDB 建一个带 ai_skill / ai_bot_skill 的库。
func skillJanitorDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := janitorDB(t)
	if err := db.AutoMigrate(&skill{}, &botSkill{}); err != nil {
		t.Fatalf("migrate skills: %v", err)
	}
	return db
}

// 过期回收站的 Skill 被销毁，在用与近期的保留。
func TestJanitorPurgesOnlyExpiredSkillTrash(t *testing.T) {
	db := skillJanitorDB(t)
	ctx := context.Background()

	old := time.Now().UTC().AddDate(0, 0, -40)
	recent := time.Now().UTC().AddDate(0, 0, -3)

	live := &skill{ID: uuid.NewString(), WorkspaceID: "ws", Name: "在用"}
	oldSkill := &skill{ID: uuid.NewString(), WorkspaceID: "ws", Name: "40天前删的", DeletedAt: &old}
	recentSkill := &skill{ID: uuid.NewString(), WorkspaceID: "ws", Name: "3天前删的", DeletedAt: &recent}
	for _, s := range []*skill{live, oldSkill, recentSkill} {
		mustCreate(t, db, s)
	}
	// 过期 Skill 还有绑定：销毁时必须一并清掉。
	mustCreate(t, db, &botSkill{ID: uuid.NewString(), BotID: "bot-1", SkillID: oldSkill.ID})

	j := New(db, 30)
	stats, err := j.Run(ctx, false)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if stats.ExpiredSkillTrash != 1 {
		t.Fatalf("expired skill trash = %d, want 1", stats.ExpiredSkillTrash)
	}
	if stats.PurgedSkills != 1 {
		t.Fatalf("purged skills = %d, want 1", stats.PurgedSkills)
	}

	var remaining int64
	db.Model(&skill{}).Count(&remaining)
	if remaining != 2 {
		t.Fatalf("remaining skills = %d, want 2 (live + recent trash)", remaining)
	}
	// 绑定行也要清：指向已删 Skill 的绑定会让绑定查询静默少一条。
	var bindings int64
	db.Model(&botSkill{}).Count(&bindings)
	if bindings != 0 {
		t.Fatalf("bindings left = %d, want 0", bindings)
	}
	// 近期回收站的还在。
	var kept skill
	if err := db.First(&kept, "id = ?", recentSkill.ID).Error; err != nil {
		t.Fatalf("recent trashed skill was destroyed: %v", err)
	}
}

// Preview（dry-run）不能真的删。
func TestJanitorPreviewCountsSkillTrashWithoutDeleting(t *testing.T) {
	db := skillJanitorDB(t)
	ctx := context.Background()

	old := time.Now().UTC().AddDate(0, 0, -40)
	mustCreate(t, db, &skill{ID: uuid.NewString(), WorkspaceID: "ws", Name: "旧的", DeletedAt: &old})

	j := New(db, 30)
	stats, err := j.Preview(ctx)
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if stats.ExpiredSkillTrash != 1 {
		t.Fatalf("preview count = %d, want 1", stats.ExpiredSkillTrash)
	}
	var remaining int64
	db.Model(&skill{}).Count(&remaining)
	if remaining != 1 {
		t.Fatalf("preview deleted something: %d left", remaining)
	}
}

// 保留期为 0 时不清理 Skill 回收站。
func TestJanitorRetentionZeroKeepsSkillTrash(t *testing.T) {
	db := skillJanitorDB(t)
	ctx := context.Background()

	old := time.Now().UTC().AddDate(0, 0, -400)
	mustCreate(t, db, &skill{ID: uuid.NewString(), WorkspaceID: "ws", Name: "很久以前删的", DeletedAt: &old})

	j := New(db, 0)
	stats, err := j.Run(ctx, false)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if stats.ExpiredSkillTrash != 0 {
		t.Fatalf("expired skill trash = %d, want 0 when retention disabled", stats.ExpiredSkillTrash)
	}
	var remaining int64
	db.Model(&skill{}).Count(&remaining)
	if remaining != 1 {
		t.Fatalf("skill was purged despite retention=0: %d left", remaining)
	}
}

// 老部署没有 ai_skill 表时，清理不能因此失败。
func TestJanitorToleratesMissingSkillTable(t *testing.T) {
	db := janitorDB(t) // 没有 ai_skill 表
	ctx := context.Background()

	j := New(db, 30)
	if _, err := j.Run(ctx, false); err != nil {
		t.Fatalf("Run must not fail without ai_skill: %v", err)
	}
	stats, err := j.Preview(ctx)
	if err != nil {
		t.Fatalf("Preview must not fail without ai_skill: %v", err)
	}
	if stats.ExpiredSkillTrash != 0 {
		t.Fatalf("expired skill trash = %d, want 0", stats.ExpiredSkillTrash)
	}
}
