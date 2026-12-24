package database

import (
	"gorm.io/gorm"

	skillmod "github.com/mailang/mailang-server/internal/modules/skill"
)

// seedSkillInstructions 是内置 Skill 的实际内容。
//
// 之前它们只有名字，等于空壳；现在这些指令会在 Bot 启用该 Skill 时
// 真正注入系统提示词。
var seedSkillInstructions = map[string]string{
	"代码分析": "审查代码时按顺序输出：能直接运行的问题、可读性问题、潜在风险。每条给出具体位置与改法，不要泛泛而谈。",
	"架构评审": "评审架构时先说结论（可行/需调整/不建议），再列依赖方向、边界划分与扩展点三方面的具体问题。",
	"竞品调研": "调研竞品时按功能、定价、目标用户、差异化四项对比；没有证据的猜测要标注为假设。",
	"需求拆解": "拆解需求时输出可执行任务列表，每项包含完成标准与验证方式；避免出现“优化体验”这类无法验收的描述。",
	"文案润色": "润色时保留原意与事实，删除冗余修饰，统一语气，并在末尾用一行说明主要改动。",
	"翻译校对": "翻译时保持术语一致，专有名词与代码不译；输出译文后列出不确定的术语。",
}

// EnsureSkillInstructions 给内置 Skill 补指令（只填空值，不覆盖用户修改）。
func EnsureSkillInstructions(db *gorm.DB) (int64, error) {
	return skillmod.EnsureSeedInstructions(db, seedSkillInstructions)
}
