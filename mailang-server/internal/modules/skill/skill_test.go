package skill

import (
	"context"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newSkillDB(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/s.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&Skill{}, &BotSkill{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewService(db), db
}

func seedSkill(t *testing.T, db *gorm.DB, name, kind, instruction, tool string) *Skill {
	t.Helper()
	s := &Skill{
		ID: uuid.NewString(), Name: name, Kind: kind,
		Instruction: instruction, ToolName: tool, Enabled: true, Category: "测试",
	}
	if err := db.Create(s).Error; err != nil {
		t.Fatalf("create skill: %v", err)
	}
	return s
}

// 只有 kind=prompt 的指令会被注入，且按名称加上标题便于模型区分。
func TestPromptInstructionsOnlyIncludesPromptKind(t *testing.T) {
	_, db := newSkillDB(t)
	prompt := seedSkill(t, db, "代码分析", KindPrompt, "先给结论", "")
	seedSkill(t, db, "查工具", KindTool, "这段不该进提示词", "list_bots")

	out := PromptInstructions([]Skill{*prompt, {Name: "查工具", Kind: KindTool, Instruction: "这段不该进提示词"}})
	if !strings.Contains(out, "【代码分析】先给结论") {
		t.Fatalf("prompt instruction missing: %q", out)
	}
	if strings.Contains(out, "不该进提示词") {
		t.Fatalf("tool skill leaked into prompt: %q", out)
	}
}

func TestPromptInstructionsSkipsEmpty(t *testing.T) {
	out := PromptInstructions([]Skill{
		{Name: "空", Kind: KindPrompt, Instruction: "   "},
	})
	if out != "" {
		t.Fatalf("empty instruction should produce nothing, got %q", out)
	}
}

func TestToolNamesOnlyFromToolKind(t *testing.T) {
	names := ToolNames([]Skill{
		{Name: "a", Kind: KindTool, ToolName: "list_bots"},
		{Name: "b", Kind: KindTool, ToolName: " "},
		{Name: "c", Kind: KindPrompt, ToolName: "search_conversations"},
	})
	if len(names) != 1 || names[0] != "list_bots" {
		t.Fatalf("tool names = %v", names)
	}
}

func TestSetBotSkillsReplacesAndDedupes(t *testing.T) {
	svc, db := newSkillDB(t)
	ctx := context.Background()
	botID := uuid.NewString()

	a := seedSkill(t, db, "A", KindPrompt, "a", "")
	b := seedSkill(t, db, "B", KindTool, "", "list_bots")

	if err := svc.SetBotSkills(ctx, "", botID, []string{a.ID, b.ID, a.ID, ""}); err != nil {
		t.Fatalf("SetBotSkills: %v", err)
	}
	ids, err := svc.BotSkillIDs(ctx, botID)
	if err != nil {
		t.Fatalf("BotSkillIDs: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("ids = %v, want 2 (deduped)", ids)
	}

	// 覆盖：只留 b
	if err := svc.SetBotSkills(ctx, "", botID, []string{b.ID}); err != nil {
		t.Fatalf("replace: %v", err)
	}
	ids, _ = svc.BotSkillIDs(ctx, botID)
	if len(ids) != 1 || ids[0] != b.ID {
		t.Fatalf("replace failed: %v", ids)
	}
}

func TestSetBotSkillsRejectsUnknown(t *testing.T) {
	svc, _ := newSkillDB(t)
	if err := svc.SetBotSkills(context.Background(), "", uuid.NewString(), []string{"nope"}); err == nil {
		t.Fatal("unknown skill must be rejected")
	}
}

// 只返回启用中的 Skill，且必须属于该 Bot。
func TestBoundToBotFilters(t *testing.T) {
	svc, db := newSkillDB(t)
	ctx := context.Background()
	botA, botB := uuid.NewString(), uuid.NewString()

	active := seedSkill(t, db, "启用", KindPrompt, "x", "")
	disabled := seedSkill(t, db, "禁用", KindPrompt, "y", "")
	if err := db.Model(&Skill{}).Where("id = ?", disabled.ID).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable: %v", err)
	}

	if err := svc.SetBotSkills(ctx, "", botA, []string{active.ID, disabled.ID}); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err := svc.SetBotSkills(ctx, "", botB, []string{disabled.ID}); err != nil {
		t.Fatalf("bind b: %v", err)
	}

	got, err := svc.BoundToBot(ctx, botA)
	if err != nil {
		t.Fatalf("BoundToBot: %v", err)
	}
	if len(got) != 1 || got[0].Name != "启用" {
		t.Fatalf("expected only the enabled skill, got %+v", got)
	}
}

// 老库里的空壳 Skill 应该被补上指令，但用户改过的不覆盖。
func TestEnsureSeedInstructionsOnlyFillsEmpty(t *testing.T) {
	_, db := newSkillDB(t)

	empty := seedSkill(t, db, "代码分析", KindPrompt, "", "")
	edited := seedSkill(t, db, "文案润色", KindPrompt, "我自己写的", "")

	n, err := EnsureSeedInstructions(db, map[string]string{
		"代码分析": "内置指令",
		"文案润色": "内置指令",
	})
	if err != nil {
		t.Fatalf("EnsureSeedInstructions: %v", err)
	}
	if n != 1 {
		t.Fatalf("updated = %d, want 1", n)
	}

	// 注意：不能复用同一个结构体连续 First —— Gorm 会把已存在的主键也当条件，
	// 第二次查询会又查回第一条，让断言产生假失败。
	var filled Skill
	if err := db.First(&filled, "id = ?", empty.ID).Error; err != nil {
		t.Fatalf("reload filled: %v", err)
	}
	if filled.Instruction != "内置指令" {
		t.Fatalf("empty skill not filled: %q", filled.Instruction)
	}

	var kept Skill
	if err := db.First(&kept, "id = ?", edited.ID).Error; err != nil {
		t.Fatalf("reload kept: %v", err)
	}
	if kept.Instruction != "我自己写的" {
		t.Fatalf("user edit was overwritten: %q", kept.Instruction)
	}
}

// 未知 kind 归一化为 prompt，避免脏数据让 Skill 变成隐形。
func TestNormalizeKind(t *testing.T) {
	if normalizeKind("") != KindPrompt || normalizeKind("script") != KindPrompt {
		t.Fatal("unknown kinds must fall back to prompt")
	}
	if normalizeKind(" TOOL ") != KindTool {
		t.Fatal("tool kind should be normalized")
	}
}
