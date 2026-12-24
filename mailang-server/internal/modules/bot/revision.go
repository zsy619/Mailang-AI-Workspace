package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/google/uuid"

	"github.com/mailang/mailang-server/pkg/apperr"
)

// Revision 是一条 Bot 配置快照。
//
// 为什么要它：Bot 的 system_prompt 是整个平台里最需要版本化的东西。
// 改坏了要能退回去——但 `UPDATE` 是覆盖式的，改完就没痕迹了。
//
// 语义（重要）：
//   - 每次「变更后」拍一张快照，所以表里最新的一条 = 当前的配置。
//   - 回滚到 vN 时，先把 vN 的内容写回 Bot，再拍一张新快照。
//     因此回滚本身也是可撤销的（回滚前的状态留在新快照里）。
type Revision struct {
	ID          string `gorm:"type:varchar(36);primaryKey"`
	BotID       string `gorm:"type:varchar(36);index;uniqueIndex:idx_bot_revision,priority:1"`
	WorkspaceID string `gorm:"type:varchar(36);index"`
	Version     int    `gorm:"index;uniqueIndex:idx_bot_revision,priority:2"`
	// Payload 是 JSON 快照，见 Snapshot。
	Payload   string `gorm:"type:text"`
	Summary   string `gorm:"type:varchar(255)"`
	CreatedBy string `gorm:"type:varchar(36)"`
	CreatedAt time.Time
}

func (Revision) TableName() string { return "ai_bot_revision" }

// Snapshot 是被快照下来的 Bot 配置。
//
// 它是 Bot 自身字段的一个子集 + Skill 绑定：
// 绑定关系存在另一张表里，但用户心智里「这个 Bot 配置成什么样」是一件事，
// 回滚时漏掉绑定会留下一个「提示词退回去了、技能没退回去」的半吊子状态。
type Snapshot struct {
	Name               string   `json:"name"`
	Avatar             string   `json:"avatar"`
	Description        string   `json:"description"`
	SystemPrompt       string   `json:"system_prompt"`
	ModelConfigID      string   `json:"model_config_id"`
	ImageModelConfigID string   `json:"image_model_config_id"`
	VideoModelConfigID string   `json:"video_model_config_id"`
	Temperature        float64  `json:"temperature"`
	MaxTokens          int      `json:"max_tokens"`
	WelcomeMessage     string   `json:"welcome_message"`
	AllowTools         bool     `json:"allow_tools"`
	RequireReview      bool     `json:"require_review"`
	Tags               []string `json:"tags"`
	SkillIDs           []string `json:"skill_ids"`
}

// RevisionDTO 是版本列表里的一条。
//
// 不带 payload：快照可能很大（system_prompt 动辄上千字），
// 列表页只需要元信息；要看内容请单独 GET 一条。
type RevisionDTO struct {
	ID         string   `json:"id"`
	BotID      string   `json:"bot_id"`
	Version    int      `json:"version"`
	Summary    string   `json:"summary"`
	Changed    []string `json:"changed"`
	CreatedBy  string   `json:"created_by"`
	CreatedAt  string   `json:"created_at"`
	SkillCount int      `json:"skill_count"`
	// Current 为 true 表示这条就是当前生效的配置。
	Current bool `json:"current"`
}

// RevisionDetail 带上完整快照，供「看看这一版长什么样」与回滚预览。
type RevisionDetail struct {
	RevisionDTO
	Payload Snapshot `json:"payload"`
}

// SkillBinder 是 Bot 模块需要的 Skill 能力。
//
// 刻意用接口而不是直接依赖 skill 包：bot 只关心「这个 Bot 绑了哪些 Skill」
// 与「把绑定改成这样」两件事，不该知道 Skill 表长什么样。
//
// *skill.Service 天然满足这个接口。
type SkillBinder interface {
	BotSkillIDs(ctx context.Context, botID string) ([]string, error)
	// SetBotSkillsTx 用给定的事务写绑定。
	//
	// 必须是「同事务」而不是新开一个：SQLite 下一个写事务持有锁时，
	// 另一个连接再开事务写同一张表就会 database is locked。
	SetBotSkillsTx(ctx context.Context, tx *gorm.DB, workspaceID, botID string, skillIDs []string) error
	// ExistingSkillIDs 过滤掉已不存在的 Skill，用于回滚时避免绑定到空对象。
	ExistingSkillIDs(ctx context.Context, workspaceID string, skillIDs []string) ([]string, error)
}

// SetSkillBinder 注入 Skill 能力（可为空，为空时快照不含 Skill 绑定）。
func (s *Service) SetSkillBinder(b SkillBinder) { s.skills = b }

// ActorProvider 提供「谁改的」。可为空，为空时记录为空字符串。
type ActorProvider interface {
	ActorID(ctx context.Context) string
}

// SetActorProvider 注入操作者来源。
func (s *Service) SetActorProvider(a ActorProvider) { s.actor = a }

func (s *Service) actorID(ctx context.Context) string {
	if s.actor == nil {
		return ""
	}
	return s.actor.ActorID(ctx)
}

// snapshotOf 读取某个 Bot 当前的完整状态（含 Skill 绑定）。
func (s *Service) snapshotOf(ctx context.Context, b *Bot) (Snapshot, error) {
	snap := s.snapshotFromBot(ctx, b, nil)
	if s.skills == nil {
		return snap, nil
	}
	ids, err := s.skills.BotSkillIDs(ctx, b.ID)
	if err != nil {
		// 读不到绑定不该阻断保存：配置本身还是要存住的。
		return snap, nil
	}
	if len(ids) > 0 {
		snap.SkillIDs = ids
	}
	return snap, nil
}

// snapshotFromBot 组装快照，skillIDs 为 nil 时不读绑定。
func (s *Service) snapshotFromBot(ctx context.Context, b *Bot, skillIDs []string) Snapshot {
	tags := splitTags(b.Tags)
	if tags == nil {
		tags = []string{}
	}
	ids := skillIDs
	if ids == nil {
		ids = []string{}
	}
	return Snapshot{
		Name:               b.Name,
		Avatar:             b.Avatar,
		Description:        b.Description,
		SystemPrompt:       b.SystemPrompt,
		ModelConfigID:      b.ModelConfigID,
		ImageModelConfigID: b.ImageModelConfigID,
		VideoModelConfigID: b.VideoModelConfigID,
		Temperature:        b.Temperature,
		MaxTokens:          b.MaxTokens,
		WelcomeMessage:     b.WelcomeMessage,
		AllowTools:         b.AllowTools,
		RequireReview:      b.RequireReview,
		Tags:               tags,
		SkillIDs:           ids,
	}
}

// RecordBotRevision 为某个 Bot 记一条版本快照。
//
// 供其他模块（当前是 skill 的绑定变更）在修改 Bot 相关配置后调用。
func (s *Service) RecordBotRevision(ctx context.Context, workspaceID, botID, summary string) error {
	b, err := s.Get(ctx, botID)
	if err != nil {
		return err
	}
	if workspaceID != "" && b.WorkspaceID != workspaceID {
		return apperr.NotFound("bot not found")
	}
	snap, err := s.snapshotOf(ctx, b)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return s.writeRevision(ctx, tx, b, snap, summary)
	})
}

// writeRevision 在事务内写一条版本记录。version 由当前最大值 +1 得出。
func (s *Service) writeRevision(ctx context.Context, tx *gorm.DB, b *Bot, snap Snapshot, summary string) error {
	var maxVersion int
	if err := tx.Model(&Revision{}).
		Where("bot_id = ?", b.ID).
		Select("COALESCE(MAX(version), 0)").Scan(&maxVersion).Error; err != nil {
		return err
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return apperr.Wrap(err, "marshal bot snapshot")
	}
	row := &Revision{
		ID:          uuid.NewString(),
		BotID:       b.ID,
		WorkspaceID: b.WorkspaceID,
		Version:     maxVersion + 1,
		Payload:     string(raw),
		Summary:     strings.TrimSpace(summary),
		CreatedBy:   s.actorID(ctx),
		CreatedAt:   time.Now().UTC(),
	}
	return tx.Create(row).Error
}

// ListRevisions 列出某个 Bot 的版本历史（新版本在前）。
func (s *Service) ListRevisions(ctx context.Context, workspaceID, botID string) ([]RevisionDTO, error) {
	b, err := s.Get(ctx, botID)
	if err != nil {
		return nil, err
	}
	if workspaceID != "" && b.WorkspaceID != workspaceID {
		return nil, apperr.NotFound("bot not found")
	}
	var rows []Revision
	if err := s.db.WithContext(ctx).
		Where("bot_id = ?", botID).
		Order("version desc").
		Find(&rows).Error; err != nil {
		return nil, apperr.Wrap(err, "list bot revisions")
	}

	snaps := make([]Snapshot, len(rows))
	for i := range rows {
		_ = json.Unmarshal([]byte(rows[i].Payload), &snaps[i])
	}

	// rows 按 version 降序，所以 rows[i+1] 是比 rows[i] 更旧的一版。
	//
	// 每条快照记的是「变更后」的状态，所以第 N 版的变更内容 =
	// 第 N 版与第 N-1 版的差异。最新的一版没有 N+1，所以留空。
	out := make([]RevisionDTO, 0, len(rows))
	for i := range rows {
		dto := s.toRevisionDTO(&rows[i], snaps[i])
		if i < len(rows)-1 {
			dto.Changed = changedFields(snaps[i+1], snaps[i])
		} else {
			dto.Changed = []string{}
		}
		if i == 0 {
			dto.Current = true
		}
		out = append(out, dto)
	}
	return out, nil
}

// GetRevision 返回某个版本的完整快照。
func (s *Service) GetRevision(ctx context.Context, workspaceID, botID string, version int) (RevisionDetail, error) {
	row, err := s.findRevision(ctx, workspaceID, botID, version)
	if err != nil {
		return RevisionDetail{}, err
	}
	detail := RevisionDetail{RevisionDTO: s.toRevisionDTO(row, Snapshot{})}
	if err := json.Unmarshal([]byte(row.Payload), &detail.Payload); err != nil {
		return RevisionDetail{}, apperr.Wrap(err, "decode bot snapshot")
	}
	return detail, nil
}

func (s *Service) findRevision(ctx context.Context, workspaceID, botID string, version int) (*Revision, error) {
	var row Revision
	if err := s.db.WithContext(ctx).First(&row, "bot_id = ? AND version = ?", botID, version).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, apperr.NotFound("revision not found")
		}
		return nil, apperr.Wrap(err, "load bot revision")
	}
	if workspaceID != "" && row.WorkspaceID != workspaceID {
		return nil, apperr.NotFound("revision not found")
	}
	return &row, nil
}

// Restore 把某个版本的配置写回 Bot。
//
// 语义：回滚本身也会产生一条新版本，所以「回滚错了」还能再退回去。
func (s *Service) Restore(ctx context.Context, workspaceID, botID string, version int) (DTO, error) {
	b, err := s.Get(ctx, botID)
	if err != nil {
		return DTO{}, err
	}
	if workspaceID != "" && b.WorkspaceID != workspaceID {
		return DTO{}, apperr.NotFound("bot not found")
	}
	row, err := s.findRevision(ctx, workspaceID, botID, version)
	if err != nil {
		return DTO{}, err
	}
	var snap Snapshot
	if err := json.Unmarshal([]byte(row.Payload), &snap); err != nil {
		return DTO{}, apperr.Wrap(err, "decode bot snapshot")
	}

	// 被删掉的 Skill 不能绑回来：绑了也查不到，只会让绑定表里留下脏数据。
	skillIDs := snap.SkillIDs
	if s.skills != nil && len(skillIDs) > 0 {
		existing, err := s.skills.ExistingSkillIDs(ctx, b.WorkspaceID, skillIDs)
		if err != nil {
			return DTO{}, err
		}
		skillIDs = existing
	}

	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.applySnapshot(ctx, tx, b, snap); err != nil {
			return err
		}
		if s.skills != nil {
			// 绑定表也在同一个事务里写：SQLite 下另开连接写同一批数据会锁死。
			if err := s.skills.SetBotSkillsTx(ctx, tx, b.WorkspaceID, botID, skillIDs); err != nil {
				return err
			}
		}
		summary := fmt.Sprintf("回滚到 v%d", row.Version)
		return s.writeRevision(ctx, tx, b, s.snapshotFromBot(ctx, b, skillIDs), summary)
	}); err != nil {
		return DTO{}, err
	}

	return s.toDTO(ctx, b), nil
}

// applySnapshot 把快照写回 Bot 行。
//
// 模型配置可能已经被删了或被禁用了：那种情况下保留当前值，
// 而不是让整个回滚失败——用户想退的是提示词，不是模型。
func (s *Service) applySnapshot(ctx context.Context, tx *gorm.DB, b *Bot, snap Snapshot) error {
	if snap.Name != "" {
		b.Name = snap.Name
	}
	b.Avatar = snap.Avatar
	b.Description = snap.Description
	b.SystemPrompt = snap.SystemPrompt
	b.Temperature = snap.Temperature
	b.MaxTokens = snap.MaxTokens
	b.WelcomeMessage = snap.WelcomeMessage
	b.AllowTools = snap.AllowTools
	b.RequireReview = snap.RequireReview
	b.Tags = strings.Join(snap.Tags, ",")

	if s.configs != nil {
		if cfg, err := s.configs.RequireConfig(ctx, b.WorkspaceID, snap.ModelConfigID, "chat"); err == nil && cfg != nil {
			b.ModelConfigID = snap.ModelConfigID
		}
		if cfg, err := s.configs.RequireConfig(ctx, b.WorkspaceID, snap.ImageModelConfigID, "image"); err == nil && cfg != nil {
			b.ImageModelConfigID = snap.ImageModelConfigID
		}
		if cfg, err := s.configs.RequireConfig(ctx, b.WorkspaceID, snap.VideoModelConfigID, "video"); err == nil && cfg != nil {
			b.VideoModelConfigID = snap.VideoModelConfigID
		}
	} else {
		b.ModelConfigID = snap.ModelConfigID
		b.ImageModelConfigID = snap.ImageModelConfigID
		b.VideoModelConfigID = snap.VideoModelConfigID
	}
	// 回滚是「把整个配置换回快照」，所以这里写的是**全部可配置列**，
	// 而不是只写变化的列——快照里没提到的字段也要退回去。
	//
	// 但仍然不写 id / workspace_id / created_at：
	// 它们不是配置的一部分，回滚不该动它们
	//（workspace_id 更是数据隔离的依据，绝不能被覆盖）。
	updates := map[string]any{
		"name":                  b.Name,
		"avatar":                b.Avatar,
		"description":           b.Description,
		"system_prompt":         b.SystemPrompt,
		"model_config_id":       b.ModelConfigID,
		"image_model_config_id": b.ImageModelConfigID,
		"video_model_config_id": b.VideoModelConfigID,
		"temperature":           b.Temperature,
		"max_tokens":            b.MaxTokens,
		"welcome_message":       b.WelcomeMessage,
		"allow_tools":           b.AllowTools,
		"require_review":        b.RequireReview,
		"tags":                  b.Tags,
	}
	return tx.Model(&Bot{}).Where("id = ?", b.ID).Updates(updates).Error
}

// describeChange 用变更字段生成一句话摘要。
//
// 摘要里不带上全部字段：system_prompt 可能上千字，
// 放进 varchar(255) 的 summary 会被截断。
func describeChange(before, after Snapshot) string {
	fields := changedFields(before, after)
	if len(fields) == 0 {
		return "保存（无变化）"
	}
	if len(fields) > 3 {
		return "修改了 " + strings.Join(fields[:3], "、") + " 等 " + strconv.Itoa(len(fields)) + " 项"
	}
	return "修改了 " + strings.Join(fields, "、")
}

// changedFields 比较两份快照，返回发生变化的字段中文名。
func changedFields(a, b Snapshot) []string {
	out := []string{}
	add := func(name string, changed bool) {
		if changed {
			out = append(out, name)
		}
	}
	add("名称", a.Name != b.Name)
	add("头像", a.Avatar != b.Avatar)
	add("简介", a.Description != b.Description)
	add("系统提示词", a.SystemPrompt != b.SystemPrompt)
	add("对话模型", a.ModelConfigID != b.ModelConfigID)
	add("图像模型", a.ImageModelConfigID != b.ImageModelConfigID)
	add("视频模型", a.VideoModelConfigID != b.VideoModelConfigID)
	add("Temperature", a.Temperature != b.Temperature)
	add("最大输出", a.MaxTokens != b.MaxTokens)
	add("欢迎语", a.WelcomeMessage != b.WelcomeMessage)
	add("允许工具调用", a.AllowTools != b.AllowTools)
	add("需要人工验收", a.RequireReview != b.RequireReview)
	add("标签", !sameStrings(a.Tags, b.Tags))
	add("Skill 绑定", !sameStrings(a.SkillIDs, b.SkillIDs))
	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := make(map[string]int, len(a))
	for _, item := range a {
		set[item]++
	}
	for _, item := range b {
		set[item]--
		if set[item] < 0 {
			return false
		}
	}
	return true
}

func (s *Service) toRevisionDTO(row *Revision, snap Snapshot) RevisionDTO {
	return RevisionDTO{
		ID:         row.ID,
		BotID:      row.BotID,
		Version:    row.Version,
		Summary:    row.Summary,
		Changed:    []string{},
		CreatedBy:  row.CreatedBy,
		CreatedAt:  row.CreatedAt.UTC().Format(time.RFC3339),
		SkillCount: len(snap.SkillIDs),
	}
}
