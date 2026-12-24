// Package skill 管理可复用的能力单元。
//
// 「可执行」在这里有明确边界：
//
//	kind=prompt —— 注入指令到系统提示词。安全、可测、无副作用。
//	kind=tool   —— 把一个只读工具暴露给 Bot（可用来收窄默认提供的工具集）。
//
// 刻意**不支持** kind=script：执行脚本需要沙箱与白名单，那是独立的安全工程。
// 在没有沙箱时给模型「跑命令」的能力，等于把宿主机交出去——宁可少一个能力，
// 也不要一个看起来很强、实则危险的开关。
package skill

import (
	"context"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/route"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/mailang/mailang-server/internal/modules/workspace"
	"github.com/mailang/mailang-server/pkg/apperr"
	"github.com/mailang/mailang-server/pkg/response"
)

const (
	KindPrompt = "prompt"
	KindTool   = "tool"
)

type Skill struct {
	ID string `gorm:"type:varchar(36);primaryKey"`
	// WorkspaceID 隔离工作空间：Skill 是用户自己写的能力单元，
	// 不能跨空间可见。空值视为「历史内置 Skill」，迁移 10 会回填。
	WorkspaceID string `gorm:"type:varchar(36);index"`
	Name        string `gorm:"type:varchar(64);not null"`
	Description string `gorm:"type:varchar(255)"`
	Icon        string `gorm:"type:varchar(32)"`
	Category    string `gorm:"type:varchar(32)"`
	Kind        string `gorm:"type:varchar(16);default:prompt"`
	// Instruction 是 kind=prompt 时注入系统提示词的内容。
	Instruction string `gorm:"type:text"`
	// ToolName 是 kind=tool 时对应的工具名（必须存在于工具注册表）。
	ToolName string `gorm:"type:varchar(64)"`
	// Builtin 标记内置 Skill：内置可以改，但不可删。
	// 删了会让新空间失去引导能力，用户也无从恢复。
	Builtin bool `gorm:"default:false"`
	Enabled bool `gorm:"default:true"`
	// DeletedAt 让删除变成可恢复：Gorm 自动把带值行从普通查询里过滤掉，
	// 用户误删一个 Skill 时还能从回收站找回来。
	//
	// 刻意比会话简单：Skill 没有消息历史，软删除只藏起这一行。
	DeletedAt gorm.DeletedAt `gorm:"index"`
	CreatedAt time.Time      `gorm:"autoCreateTime"`
	UpdatedAt time.Time      `gorm:"autoUpdateTime"`
}

func (Skill) TableName() string { return "ai_skill" }

// BotSkill 是 Bot 与 Skill 的绑定关系。
type BotSkill struct {
	ID        string    `gorm:"type:varchar(36);primaryKey"`
	BotID     string    `gorm:"type:varchar(36);uniqueIndex:idx_bot_skill,priority:1"`
	SkillID   string    `gorm:"type:varchar(36);uniqueIndex:idx_bot_skill,priority:2"`
	Enabled   bool      `gorm:"default:true"`
	CreatedAt time.Time `gorm:"autoCreateTime"`
}

func (BotSkill) TableName() string { return "ai_bot_skill" }

type DTO struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspace_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Category    string `json:"category"`
	Kind        string `json:"kind"`
	Instruction string `json:"instruction"`
	ToolName    string `json:"tool_name"`
	Enabled     bool   `json:"enabled"`
	Builtin     bool   `json:"builtin"`
	// DeletedAt 只在回收站列表里非空。
	DeletedAt *string `json:"deleted_at,omitempty"`
}

func toDTO(s *Skill) DTO {
	dto := DTO{
		ID: s.ID, WorkspaceID: s.WorkspaceID, Name: s.Name, Description: s.Description, Icon: s.Icon,
		Category: s.Category, Kind: normalizeKind(s.Kind), Instruction: s.Instruction,
		ToolName: s.ToolName, Enabled: s.Enabled, Builtin: s.Builtin,
	}
	if s.DeletedAt.Valid {
		deleted := s.DeletedAt.Time.UTC().Format(time.RFC3339)
		dto.DeletedAt = &deleted
	}
	return dto
}

type Service struct {
	db *gorm.DB
	// bots 用于确认 Bot 归属；可为 nil（此时不做归属校验）。
	bots BotResolver
	// allowedTools 是当前可用的工具名清单，用于校验工具型 Skill。
	allowedTools []string
}

func NewService(db *gorm.DB) *Service { return &Service{db: db} }

// List 返回指定工作空间的 Skill。
//
// workspaceID 为空时返回全部（仅供内部/种子场景使用），
// 正常接口一律传当前工作空间 id。
func (s *Service) List(ctx context.Context, workspaceID string) ([]DTO, error) {
	var items []Skill
	query := s.db.WithContext(ctx)
	if workspaceID != "" {
		query = query.Where("workspace_id = ?", workspaceID)
	}
	if err := query.Order("category asc, name asc").Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "list skills")
	}
	out := make([]DTO, 0, len(items))
	for i := range items {
		out = append(out, toDTO(&items[i]))
	}
	return out, nil
}

// BoundToBot 返回某个 Bot 已绑定的 Skill（含指令与工具名）。
//
// 注意：这里用裸 SQL 查，Gorm 的软删除过滤**不会**自动生效，
// 所以必须自己写上 s.deleted_at IS NULL。
// 忘了这一句的后果：移入回收站的 Skill 仍会被注入到系统提示词里，
// 用户在 Skill 列表里看不到它，却仍在影响模型行为。
func (s *Service) BoundToBot(ctx context.Context, botID string) ([]Skill, error) {
	var skills []Skill
	err := s.db.WithContext(ctx).Table("ai_skill AS s").
		Select("s.*").
		Joins("JOIN ai_bot_skill AS bs ON bs.skill_id = s.id").
		Where("bs.bot_id = ? AND bs.enabled = ? AND s.enabled = ?", botID, true, true).
		Where("s.deleted_at IS NULL").
		Order("s.category asc, s.name asc").
		Scan(&skills).Error
	if err != nil {
		return nil, apperr.Wrap(err, "load bot skills")
	}
	return skills, nil
}

// PromptInstructions 汇总 kind=prompt 的指令，按顺序拼成一段。
func PromptInstructions(skills []Skill) string {
	var parts []string
	for _, s := range skills {
		if normalizeKind(s.Kind) != KindPrompt {
			continue
		}
		text := strings.TrimSpace(s.Instruction)
		if text == "" {
			continue
		}
		parts = append(parts, "【"+s.Name+"】"+text)
	}
	return strings.Join(parts, "\n")
}

// ToolNames 返回 kind=tool 的 Skill 对应的工具名。
func ToolNames(skills []Skill) []string {
	out := make([]string, 0, len(skills))
	for _, s := range skills {
		if normalizeKind(s.Kind) == KindTool && strings.TrimSpace(s.ToolName) != "" {
			out = append(out, strings.TrimSpace(s.ToolName))
		}
	}
	return out
}

func normalizeKind(kind string) string {
	if strings.EqualFold(strings.TrimSpace(kind), KindTool) {
		return KindTool
	}
	return KindPrompt
}

// SetBotSkills 用给定集合覆盖某 Bot 的绑定关系。
//
// workspaceID 为空时不做空间校验（仅测试与内部调用）；
// 正常接口必须传，否则可以把别的工作空间的 Skill 绑到自己的 Bot 上。
func (s *Service) SetBotSkills(ctx context.Context, workspaceID, botID string, skillIDs []string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return s.SetBotSkillsTx(ctx, tx, workspaceID, botID, skillIDs)
	})
}

// SetBotSkillsTx 在给定事务里写绑定。
//
// 为什么必须有这个「同事务」版本：SQLite 下一个写事务持有锁时，
// 另开一个连接写同一张表会直接 database is locked。
// Bot 回滚要同时改 Bot 行与绑定表，两者必须在同一个事务里。
func (s *Service) SetBotSkillsTx(ctx context.Context, tx *gorm.DB, workspaceID, botID string, skillIDs []string) error {
	if err := tx.Where("bot_id = ?", botID).Delete(&BotSkill{}).Error; err != nil {
		return err
	}
	seen := map[string]struct{}{}
	for _, id := range skillIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}

		query := tx.Model(&Skill{}).Where("id = ?", id)
		if workspaceID != "" {
			query = query.Where("workspace_id = ?", workspaceID)
		}
		var exists int64
		if err := query.Count(&exists).Error; err != nil {
			return err
		}
		if exists == 0 {
			return apperr.BadRequest("skill not found: " + id)
		}
		if err := tx.Create(&BotSkill{ID: uuid.NewString(), BotID: botID, SkillID: id, Enabled: true}).Error; err != nil {
			return err
		}
	}
	return nil
}

// ExistingSkillIDs 过滤出确实存在（且属于该空间的）Skill id。
//
// 回滚历史版本时用它：当时的 Skill 可能已经被删了，
// 绑回去只会让绑定表里指向不存在的行。
func (s *Service) ExistingSkillIDs(ctx context.Context, workspaceID string, skillIDs []string) ([]string, error) {
	if len(skillIDs) == 0 {
		return []string{}, nil
	}
	query := s.db.WithContext(ctx).Model(&Skill{}).Where("id IN ?", skillIDs)
	if workspaceID != "" {
		query = query.Where("workspace_id = ?", workspaceID)
	}
	var ids []string
	if err := query.Pluck("id", &ids).Error; err != nil {
		return nil, apperr.Wrap(err, "filter existing skills")
	}
	// 保持调用方给定的顺序，让绑定顺序稳定。
	order := make(map[string]int, len(skillIDs))
	for i, id := range skillIDs {
		order[id] = i
	}
	sort.Slice(ids, func(i, j int) bool { return order[ids[i]] < order[ids[j]] })
	return ids, nil
}

// BotWorkspaceID 返回某个 Bot 所属的工作空间 id。
//
// 未接入 Bot 解析器时返回空串（调用方自行决定如何处理）。
func (s *Service) BotWorkspaceID(ctx context.Context, botID string) (string, error) {
	if s.bots == nil {
		return "", apperr.Internal("Bot 归属解析器未接入")
	}
	return s.bots.WorkspaceIDOf(ctx, botID)
}

func (s *Service) BotSkillIDs(ctx context.Context, botID string) ([]string, error) {
	var ids []string
	err := s.db.WithContext(ctx).Model(&BotSkill{}).
		Where("bot_id = ? AND enabled = ?", botID, true).
		Pluck("skill_id", &ids).Error
	if err != nil {
		return nil, apperr.Wrap(err, "list bot skill ids")
	}
	return ids, nil
}

// EnsureSeedInstructions 给内置 Skill 补上指令文本。
//
// 只填空值：用户改过的不会被覆盖。老库升级后这些 Skill 立刻「有内容」，
// 而不是只有一个名字的空壳。
func EnsureSeedInstructions(db *gorm.DB, instructions map[string]string) (int64, error) {
	var updated int64
	for name, text := range instructions {
		res := db.Model(&Skill{}).
			Where("name = ? AND (instruction IS NULL OR instruction = '')", name).
			Update("instruction", text)
		if res.Error != nil {
			return updated, res.Error
		}
		updated += res.RowsAffected
	}
	return updated, nil
}

type Handler struct {
	svc *Service
	ws  *workspace.Service
	// revisions 用于在 Skill 绑定变更后给 Bot 记一个版本。
	// 可为空（测试或未接入时）。
	revisions RevisionRecorder
}

// RevisionRecorder 是 skill 模块需要的版本记录能力。
//
// 用接口避免 skill → bot 的包依赖（bot 依赖 skill，反向就成环了）。
type RevisionRecorder interface {
	RecordBotRevision(ctx context.Context, workspaceID, botID, summary string) error
}

// SetRevisionRecorder 注入版本记录器。
func (h *Handler) SetRevisionRecorder(r RevisionRecorder) *Handler {
	h.revisions = r
	return h
}

// NewHandler 绑定 Skill 服务与工作空间服务。
//
// 工作空间服务是必需的：Skill 必须按空间隔离，
// 没有它就只能把所有空间的 Skill 混在一起暴露给前端。
func NewHandler(svc *Service, ws *workspace.Service) *Handler {
	return &Handler{svc: svc, ws: ws}
}

// workspaceID 取当前工作空间 id。
//
// 取不到时**必须**报错，不能退化成空串：
// 空串在 Skill 服务里表示「不做空间隔离」，会把所有空间的 Skill 吐出来。
// 之前这里吞掉错误，等于给跨空间读取开了一个后门。
func (h *Handler) workspaceID(ctx context.Context, c *app.RequestContext) (string, error) {
	if h.ws == nil {
		return "", apperr.Internal("工作空间服务未接入")
	}
	ws, err := workspace.Current(ctx, c, h.ws)
	if err != nil {
		return "", err
	}
	return ws.ID, nil
}

func (h *Handler) Register(g *route.RouterGroup) {
	g.GET("/skills", h.list)
	g.POST("/skills", h.create)
	g.GET("/skills/:id", h.get)
	g.PUT("/skills/:id", h.update)
	g.DELETE("/skills/:id", h.delete)
	// 回收站。静态段 deleted 与 :id 共存——已在启动时实测确认路由不冲突。
	g.GET("/skills/deleted", h.listDeleted)
	g.POST("/skills/:id/restore", h.restore)
	g.DELETE("/skills/:id/purge", h.purge)
	g.DELETE("/skills/deleted", h.purgeAll)
	g.GET("/bots/:id/skills", h.botSkills)
	g.PUT("/bots/:id/skills", h.setBotSkills)
}

func (h *Handler) list(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	items, err := h.svc.List(ctx, wsID)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, items)
}

func (h *Handler) create(ctx context.Context, c *app.RequestContext) {
	var in Input
	if !response.Bind(c, &in) {
		return
	}
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	dto, err := h.svc.Create(ctx, wsID, in)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Created(c, dto)
}

func (h *Handler) get(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	dto, err := h.svc.Get(ctx, wsID, c.Param("id"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, dto)
}

func (h *Handler) update(ctx context.Context, c *app.RequestContext) {
	var in Input
	if !response.Bind(c, &in) {
		return
	}
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	dto, err := h.svc.Update(ctx, wsID, c.Param("id"), in)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, dto)
}

func (h *Handler) delete(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	if err := h.svc.Delete(ctx, wsID, c.Param("id")); err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"deleted": true})
}

// listDeleted 返回回收站里的 Skill。
func (h *Handler) listDeleted(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	limit := 30
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	items, err := h.svc.ListDeleted(ctx, wsID, limit)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, items)
}

// restore 从回收站恢复一个 Skill。
func (h *Handler) restore(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	dto, err := h.svc.Restore(ctx, wsID, c.Param("id"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, dto)
}

// purge 彻底删除一个已在回收站里的 Skill。
func (h *Handler) purge(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	if err := h.svc.Purge(ctx, wsID, c.Param("id")); err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"deleted": true})
}

// purgeAll 清空当前空间的 Skill 回收站。
func (h *Handler) purgeAll(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	purged, err := h.svc.PurgeAll(ctx, wsID)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"purged": purged})
}

func (h *Handler) botSkills(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	// Bot 必须属于当前空间：否则知道 bot id 就能读出别人空间的绑定关系。
	botWS, err := h.svc.BotWorkspaceID(ctx, c.Param("id"))
	if err != nil {
		response.Error(c, err)
		return
	}
	if botWS != wsID {
		response.Error(c, apperr.NotFound("bot not found"))
		return
	}
	ids, err := h.svc.BotSkillIDs(ctx, c.Param("id"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"skill_ids": ids})
}

type setSkillsInput struct {
	SkillIDs []string `json:"skill_ids"`
}

func (h *Handler) setBotSkills(ctx context.Context, c *app.RequestContext) {
	var in setSkillsInput
	if !response.Bind(c, &in) {
		return
	}
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	if err := h.svc.SetBotSkills(ctx, wsID, c.Param("id"), in.SkillIDs); err != nil {
		response.Error(c, err)
		return
	}
	// 绑定也是 Bot 配置的一部分：改了就该留下一个版本，
	// 否则「回滚」只能退提示词，退不了技能。
	if h.revisions != nil {
		if err := h.revisions.RecordBotRevision(ctx, wsID, c.Param("id"), "调整 Skill 绑定"); err != nil {
			// 快照失败不应该让绑定失败：绑定已经写进去了。
			// 但要留下痕迹，不能静默吞掉。
			log.Printf("[mailang] 记录 Bot Skill 绑定版本失败: %v", err)
		}
	}
	ids, _ := h.svc.BotSkillIDs(ctx, c.Param("id"))
	response.OK(c, map[string]any{"skill_ids": ids})
}
