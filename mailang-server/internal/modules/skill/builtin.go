package skill

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/mailang/mailang-server/pkg/apperr"
)

// Builtin 是内置 Skill 的模板。
//
// 内置 Skill 属于「出厂能力」，用户可以改，但不能删——
// 删了会让新空间失去引导能力。
type Builtin struct {
	Name        string
	Description string
	Icon        string
	Category    string
	Instruction string
}

// Builtins 返回内置 Skill 模板列表（顺序稳定）。
func Builtins() []Builtin {
	return []Builtin{
		{
			Name:        "代码分析",
			Description: "静态审查代码质量与潜在缺陷",
			Icon:        "code",
			Category:    "研发",
			Instruction: "审查代码时按顺序输出：能直接运行的问题、可读性问题、潜在风险。每条给出具体位置与改法，不要泛泛而谈。",
		},
		{
			Name:        "架构评审",
			Description: "评估模块边界、依赖方向与可扩展性",
			Icon:        "layers",
			Category:    "研发",
			Instruction: "评审架构时先说结论（可行/需调整/不建议），再列依赖方向、边界划分与扩展点三方面的具体问题。",
		},
		{
			Name:        "竞品调研",
			Description: "汇总竞品功能与定价策略",
			Icon:        "search",
			Category:    "产品",
			Instruction: "调研竞品时按功能、定价、目标用户、差异化四项对比；没有证据的猜测要标注为假设。",
		},
		{
			Name:        "需求拆解",
			Description: "把模糊需求拆成可执行任务",
			Icon:        "list",
			Category:    "产品",
			Instruction: "拆解需求时输出可执行任务列表，每项包含完成标准与验证方式；避免出现“优化体验”这类无法验收的描述。",
		},
		{
			Name:        "文案润色",
			Description: "统一语气并删除冗余表达",
			Icon:        "pen",
			Category:    "写作",
			Instruction: "润色时保留原意与事实，删除冗余修饰，统一语气，并在末尾用一行说明主要改动。",
		},
		{
			Name:        "翻译校对",
			Description: "中英互译并保持术语一致",
			Icon:        "languages",
			Category:    "写作",
			Instruction: "翻译时保持术语一致，专有名词与代码不译；输出译文后列出不确定的术语。",
		},
	}
}

// EnsureWorkspaceSkills 给指定工作空间补齐内置 Skill。
//
// 幂等：已存在同名 Skill 的空间直接跳过（不覆盖用户改过的内容）。
//
// 用 Unscoped 查：软删除的内置 Skill 也算「已存在」，
// 否则用户删掉一个内置 Skill 后，下次调用本函数会把它又建一遍——
// 删了又活，回收站里的条目永远清不掉。
func EnsureWorkspaceSkills(db *gorm.DB, workspaceID string) (int64, error) {
	var created int64
	for _, tpl := range Builtins() {
		var n int64
		if err := db.Unscoped().Model(&Skill{}).
			Where("workspace_id = ? AND name = ?", workspaceID, tpl.Name).
			Count(&n).Error; err != nil {
			return created, err
		}
		if n > 0 {
			continue
		}
		row := &Skill{
			ID:          uuid.NewString(),
			WorkspaceID: workspaceID,
			Name:        tpl.Name,
			Description: tpl.Description,
			Icon:        tpl.Icon,
			Category:    tpl.Category,
			Kind:        KindPrompt,
			Instruction: tpl.Instruction,
			Builtin:     true,
			Enabled:     true,
		}
		if err := db.Create(row).Error; err != nil {
			return created, apperr.Wrap(err, "create builtin skill")
		}
		created++
	}
	return created, nil
}

// EnsureWorkspaceSkills 给指定工作空间补齐内置 Skill。
//
// 实现 workspace.SkillEnsurer 接口：新空间建好后立刻有可用的能力单元。
func (s *Service) EnsureWorkspaceSkills(ctx context.Context, workspaceID string) error {
	_, err := EnsureWorkspaceSkills(s.db.WithContext(ctx), workspaceID)
	return err
}

// IsBuiltinName 判断某个 Skill 名是否属于内置 Skill（内置不可删除）。
func IsBuiltinName(name string) bool {
	name = strings.TrimSpace(name)
	for _, tpl := range Builtins() {
		if tpl.Name == name {
			return true
		}
	}
	return false
}
