package skill

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/mailang/mailang-server/internal/platform/dbhelper"
	"github.com/mailang/mailang-server/pkg/apperr"
)

// BotResolver 用来确认 Bot 归属的工作空间。
//
// 定义成接口而不是直接依赖 bot 包：skill 模块只需要「这个 Bot 属于哪个空间」
// 这一个事实，绑得越紧，改动面越大。
type BotResolver interface {
	WorkspaceIDOf(ctx context.Context, botID string) (string, error)
}

// Input 是 Skill 的写入载荷。
//
// Enabled 用指针：nil 表示「不改动」，false 表示「显式停用」。
// 用 bool 的话更新接口无法区分「没传」和「传了 false」。
type Input struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Category    string `json:"category"`
	Kind        string `json:"kind"`
	Instruction string `json:"instruction"`
	ToolName    string `json:"tool_name"`
	Enabled     *bool  `json:"enabled"`
}

// Validate 校验输入。allowedTools 为空表示「未接入工具注册表」，此时不校验工具名。
func (in Input) Validate(allowedTools []string) error {
	if strings.TrimSpace(in.Name) == "" {
		return apperr.BadRequest("Skill 名称必填")
	}
	if len([]rune(in.Name)) > 64 {
		return apperr.BadRequest("Skill 名称不能超过 64 个字")
	}
	switch normalizeKind(in.Kind) {
	case KindPrompt:
		if strings.TrimSpace(in.Instruction) == "" {
			return apperr.BadRequest("指令型 Skill 必须填写指令内容")
		}
	case KindTool:
		tool := strings.TrimSpace(in.ToolName)
		if tool == "" {
			return apperr.BadRequest("工具型 Skill 必须选择工具")
		}
		if len(allowedTools) > 0 && !containsString(allowedTools, tool) {
			return apperr.BadRequest("未知工具：" + tool)
		}
	}
	return nil
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// Create 新建一个 Skill。
func (s *Service) Create(ctx context.Context, workspaceID string, in Input) (DTO, error) {
	if err := in.Validate(s.allowedTools); err != nil {
		return DTO{}, err
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	row := &Skill{
		ID:          uuid.NewString(),
		WorkspaceID: workspaceID,
		Name:        strings.TrimSpace(in.Name),
		Description: strings.TrimSpace(in.Description),
		Icon:        strings.TrimSpace(in.Icon),
		Category:    strings.TrimSpace(in.Category),
		Kind:        normalizeKind(in.Kind),
		Instruction: in.Instruction,
		ToolName:    strings.TrimSpace(in.ToolName),
		Enabled:     enabled,
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return DTO{}, apperr.Wrap(err, "create skill")
	}
	return toDTO(row), nil
}

// Update 更新 Skill。字段一律按「传了就改」处理。
func (s *Service) Update(ctx context.Context, workspaceID, id string, in Input) (DTO, error) {
	row, err := s.get(ctx, workspaceID, id)
	if err != nil {
		return DTO{}, err
	}
	if err := in.Validate(s.allowedTools); err != nil {
		return DTO{}, err
	}
	// 旧状态快照：算「哪些列真的变了」时要用。
	before := *row
	if name := strings.TrimSpace(in.Name); name != "" {
		row.Name = name
	}
	row.Description = strings.TrimSpace(in.Description)
	row.Icon = strings.TrimSpace(in.Icon)
	row.Category = strings.TrimSpace(in.Category)
	row.Kind = normalizeKind(in.Kind)
	row.Instruction = in.Instruction
	row.ToolName = strings.TrimSpace(in.ToolName)
	if in.Enabled != nil {
		row.Enabled = *in.Enabled
	}
	// 只写真正要改的列，不用 Save(整行)。
	//
	// ai_skill 有第二个写者：EnsureSeedInstructions 会单独更新 instruction。
	// 如果这里整行写回，用户改个名称就会把刚补上的指令内容盖回空。
	changed, err := dbhelper.ChangedColumns(s.db, &Skill{}, before, row)
	if err != nil {
		return DTO{}, apperr.Wrap(err, "compute changed columns")
	}
	if len(changed) > 0 {
		if err := s.db.WithContext(ctx).Model(&Skill{}).Where("id = ?", row.ID).
			Updates(changed).Error; err != nil {
			return DTO{}, apperr.Wrap(err, "update skill")
		}
	}
	// 重新读一次，让返回的 DTO 带上数据库里的最终值。
	if err := s.db.WithContext(ctx).First(row, "id = ?", row.ID).Error; err != nil {
		return DTO{}, apperr.Wrap(err, "reload skill")
	}
	return toDTO(row), nil
}

// Delete 删除 Skill，同时清掉 Bot 绑定。
//
// 实现移到 trash.go：删除改成「移入回收站（软删除）」，
// 彻底删除要再走一步 Purge，避免误删无法找回。

// Get 返回单个 Skill 的 DTO。
func (s *Service) Get(ctx context.Context, workspaceID, id string) (DTO, error) {
	row, err := s.get(ctx, workspaceID, id)
	if err != nil {
		return DTO{}, err
	}
	return toDTO(row), nil
}

// get 取一行并校验工作空间归属。跨空间的 Skill 一律当作不存在。
//
// 已软删除的 Skill 在普通查询里看不到（Gorm 自动过滤），
// 所以这里找不到就是找不到——回收站走 ListDeleted 单独查。
func (s *Service) get(ctx context.Context, workspaceID, id string) (*Skill, error) {
	var row Skill
	if err := s.db.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, apperr.NotFound("skill not found")
		}
		return nil, apperr.Wrap(err, "load skill")
	}
	if row.WorkspaceID != workspaceID {
		return nil, apperr.NotFound("skill not found")
	}
	return &row, nil
}

// SetBotResolver 注入 Bot 归属查询。
func (s *Service) SetBotResolver(r BotResolver) { s.bots = r }

// SetAllowedTools 注入当前可用的工具名，用于校验工具型 Skill。
func (s *Service) SetAllowedTools(names []string) { s.allowedTools = names }

// AllowedTools 返回当前可用的工具名（供 UI 下拉）。
func (s *Service) AllowedTools() []string { return s.allowedTools }
