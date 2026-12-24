package workspace

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/google/uuid"

	"github.com/mailang/mailang-server/internal/platform/dbhelper"
	"github.com/mailang/mailang-server/internal/platform/reqscope"
	"github.com/mailang/mailang-server/pkg/apperr"
)

type DTO struct {
	ID                string      `json:"id"`
	Name              string      `json:"name"`
	Description       string      `json:"description"`
	OwnerID           string      `json:"owner_id"`
	BotCount          int64       `json:"bot_count"`
	ConversationCount int64       `json:"conversation_count"`
	MemberCount       int64       `json:"member_count"`
	Members           []MemberDTO `json:"members,omitempty"`
	CreatedAt         string      `json:"created_at"`
	UpdatedAt         string      `json:"updated_at"`
}

type MemberDTO struct {
	ID     string `json:"id"`
	UserID string `json:"user_id"`
	Role   string `json:"role"`
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
}

// Counter is satisfied by the bot and conversation services, which keeps this
// module free of any dependency on them (no import cycles, no cross-module
// repository access).
type Counter interface {
	CountByWorkspace(ctx context.Context, workspaceID string) (int64, error)
}

// BatchCounter 是可选的批量能力：实现后列表接口不再逐个空间查计数。
type BatchCounter interface {
	CountsByWorkspace(ctx context.Context, workspaceIDs []string) (map[string]int64, error)
}

// UserResolver 提供当前请求者的身份。
//
// 用接口而不是直接依赖 identity 包：workspace 模块只需要「当前用户是谁」
// 这一个事实，不应该跟身份模块的具体实现耦合。
type UserResolver interface {
	CurrentUserID(ctx context.Context) (string, error)
}

type Service struct {
	db *gorm.DB
	// users 提供当前请求者身份。为 nil 时不做成员校验（仅测试与内部调用）。
	users UserResolver
}

func NewService(db *gorm.DB) *Service { return &Service{db: db} }

// SetUsers 注入身份来源。生产装配必须调用，否则成员校验不会生效。
func (s *Service) SetUsers(u UserResolver) *Service {
	s.users = u
	return s
}

// CurrentUserID 返回当前请求者 id。
//
// 若本请求已经解析过身份（HTTP 中间件写入），直接复用——
// 身份对单个请求是恒定的，重复解析只是浪费一次查询。
//
// 注意：这里**不**把结果写回 context。Go 的 context 是不可变的，
// 子函数拿到的 ctx 副本改了不会影响调用方。
// 真正写回 context 的地方是 HTTP 中间件（router 层）：
// 它解析一次，往下传的就是带身份的 ctx。
func (s *Service) CurrentUserID(ctx context.Context) (string, error) {
	// 本请求已经解析过身份就直接复用。
	if ident, ok := reqscope.IdentityOf(ctx); ok && ident.UserID != "" {
		return ident.UserID, nil
	}
	if s.users == nil {
		return "", apperr.Internal("身份模块未接入，无法校验工作空间权限")
	}
	return s.users.CurrentUserID(ctx)
}

func (s *Service) Default(ctx context.Context) (*Workspace, error) {
	var w Workspace
	if err := s.db.WithContext(ctx).Order("created_at asc").First(&w).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, apperr.NotFound("workspace not found")
		}
		return nil, apperr.Wrap(err, "load workspace")
	}
	return &w, nil
}

// Resolve returns the requested workspace, or the oldest one when id is empty.
func (s *Service) Resolve(ctx context.Context, id string) (*Workspace, error) {
	if strings.TrimSpace(id) == "" {
		return s.Default(ctx)
	}
	return s.Get(ctx, strings.TrimSpace(id))
}

func (s *Service) Get(ctx context.Context, id string) (*Workspace, error) {
	var w Workspace
	if err := s.db.WithContext(ctx).First(&w, "id = ?", id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, apperr.NotFound("workspace not found")
		}
		return nil, apperr.Wrap(err, "load workspace")
	}
	return &w, nil
}

// ResolveForUser 解析请求的工作空间，并校验请求者是不是它的成员。
//
// 这是「跨空间访问」的唯一入口：请求头里的 X-Workspace-Id 只能切到
// 请求者有权访问的空间。id 为空时返回请求者可访问的最早空间。
func (s *Service) ResolveForUser(ctx context.Context, id, userID string) (*Workspace, error) {
	if strings.TrimSpace(id) == "" {
		return s.DefaultForUser(ctx, userID)
	}
	ws, err := s.Get(ctx, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	if err := s.requireMember(ctx, ws, userID); err != nil {
		return nil, err
	}
	return ws, nil
}

// DefaultForUser 返回请求者可访问的最早空间。没有可访问空间时 404。
func (s *Service) DefaultForUser(ctx context.Context, userID string) (*Workspace, error) {
	items, err := s.ListForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, apperr.NotFound("workspace not found")
	}
	return &items[0], nil
}

// RequireMember 校验请求者能否访问指定工作空间。
//
// 判定依据：工作空间 OwnerID 命中，或 sys_workspace_member 里存在该用户的成员行。
// 两者都不满足则 403。
func (s *Service) RequireMember(ctx context.Context, workspaceID, userID string) error {
	ws, err := s.Get(ctx, workspaceID)
	if err != nil {
		return err
	}
	return s.requireMember(ctx, ws, userID)
}

func (s *Service) requireMember(ctx context.Context, ws *Workspace, userID string) error {
	if strings.TrimSpace(userID) == "" {
		return apperr.Forbidden("无权访问该工作空间")
	}
	// 空间所有者天然有权访问，不依赖成员行是否存在：
	// 老库或人工改过的数据可能缺成员行，但所有权是硬事实。
	if ws.OwnerID != "" && ws.OwnerID == userID {
		return nil
	}
	var n int64
	err := s.db.WithContext(ctx).Model(&Member{}).
		Where("workspace_id = ? AND user_id = ?", ws.ID, userID).
		Count(&n).Error
	if err != nil {
		return apperr.Wrap(err, "count workspace member")
	}
	if n == 0 {
		return apperr.Forbidden("无权访问该工作空间")
	}
	return nil
}

// ListForUser 只返回请求者是所有者或成员的工作空间。
func (s *Service) ListForUser(ctx context.Context, userID string) ([]Workspace, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, apperr.Forbidden("无权访问工作空间列表")
	}
	memberOf := s.db.WithContext(ctx).Model(&Member{}).
		Select("workspace_id").Where("user_id = ?", userID)
	var items []Workspace
	err := s.db.WithContext(ctx).
		Where("owner_id = ?", userID).
		Or("id IN (?)", memberOf).
		Order("created_at asc").
		Find(&items).Error
	if err != nil {
		return nil, apperr.Wrap(err, "list accessible workspaces")
	}
	return items, nil
}

func (s *Service) List(ctx context.Context) ([]Workspace, error) {
	var items []Workspace
	if err := s.db.WithContext(ctx).Order("created_at asc").Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "list workspaces")
	}
	return items, nil
}

// ToDTO 仍按单个工作空间统计（共 3 次 COUNT）。列表场景请改用 ToDTOs，
// 否则 N 个空间会产生 3N 次查询（/session 与 /spaces 每次导航都会触发）。
func (s *Service) ToDTO(ctx context.Context, w *Workspace, bots, conversations Counter) DTO {
	dto := baseDTO(w)
	if bots != nil {
		dto.BotCount, _ = bots.CountByWorkspace(ctx, w.ID)
	}
	if conversations != nil {
		dto.ConversationCount, _ = conversations.CountByWorkspace(ctx, w.ID)
	}
	dto.MemberCount, _ = s.CountMembers(ctx, w.ID)
	return dto
}

// baseDTO 不触发任何查询。
func baseDTO(w *Workspace) DTO {
	return DTO{
		ID:          w.ID,
		Name:        w.Name,
		Description: w.Description,
		OwnerID:     w.OwnerID,
		CreatedAt:   w.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:   w.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

// Stats 汇总单个空间的计数。
type Stats struct {
	Bots          int64
	Conversations int64
	Members       int64
}

// ToDTOs 批量富化：Bot 数、会话数、成员数各只用一条 GROUP BY。
//
// 原来每个空间 3 次 COUNT；列表页 N 个空间就是 3N 次。
func (s *Service) ToDTOs(ctx context.Context, items []Workspace, bots, conversations Counter) []DTO {
	out := make([]DTO, 0, len(items))
	if len(items) == 0 {
		return out
	}

	ids := make([]string, 0, len(items))
	for i := range items {
		ids = append(ids, items[i].ID)
	}

	stats := make(map[string]Stats, len(items))
	if bots != nil {
		if m, ok := bots.(BatchCounter); ok {
			if counts, err := m.CountsByWorkspace(ctx, ids); err == nil {
				for id, n := range counts {
					st := stats[id]
					st.Bots = n
					stats[id] = st
				}
			}
		}
	}
	if conversations != nil {
		if m, ok := conversations.(BatchCounter); ok {
			if counts, err := m.CountsByWorkspace(ctx, ids); err == nil {
				for id, n := range counts {
					st := stats[id]
					st.Conversations = n
					stats[id] = st
				}
			}
		}
	}
	if counts, err := s.countMembersByWorkspace(ctx, ids); err == nil {
		for id, n := range counts {
			st := stats[id]
			st.Members = n
			stats[id] = st
		}
	}

	for i := range items {
		dto := baseDTO(&items[i])
		st := stats[items[i].ID]
		dto.BotCount = st.Bots
		dto.ConversationCount = st.Conversations
		dto.MemberCount = st.Members
		out = append(out, dto)
	}
	return out
}

func (s *Service) countMembersByWorkspace(ctx context.Context, ids []string) (map[string]int64, error) {
	out := make(map[string]int64, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		WorkspaceID string
		Total       int64
	}
	if err := s.db.WithContext(ctx).Model(&Member{}).
		Select("workspace_id, COUNT(*) AS total").
		Where("workspace_id IN ?", ids).
		Group("workspace_id").
		Scan(&rows).Error; err != nil {
		return nil, apperr.Wrap(err, "count workspace members")
	}
	for _, r := range rows {
		out[r.WorkspaceID] = r.Total
	}
	return out, nil
}

func (s *Service) CountMembers(ctx context.Context, workspaceID string) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&Member{}).Where("workspace_id = ?", workspaceID).Count(&n).Error
	return n, err
}

func (s *Service) ListMembers(ctx context.Context, workspaceID string) ([]Member, error) {
	var items []Member
	if err := s.db.WithContext(ctx).Where("workspace_id = ?", workspaceID).Order("created_at asc").Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "list workspace members")
	}
	return items, nil
}

// EnsureOwnerMember 在缺失时补齐「空间所有者」的成员行。
//
// 它**不是**授权动作：只有当 userID 确实是该空间的 OwnerID 时才会写成员行。
// 之前这个函数会把任意用户写进任意空间的成员表（只要请求头指过去），
// 等于绕过了成员校验。现在它只做「修复缺失的所有者成员行」。
func (s *Service) EnsureOwnerMember(ctx context.Context, workspaceID, userID string) error {
	ws, err := s.Get(ctx, workspaceID)
	if err != nil {
		return err
	}
	if ws.OwnerID == "" || ws.OwnerID != userID {
		// 不是所有者，就不应该自动入组。
		return nil
	}
	var n int64
	if err := s.db.WithContext(ctx).Model(&Member{}).Where("workspace_id = ? AND user_id = ?", workspaceID, userID).Count(&n).Error; err != nil {
		return apperr.Wrap(err, "count workspace member")
	}
	if n > 0 {
		return nil
	}
	member := &Member{ID: uuid.NewString(), WorkspaceID: workspaceID, UserID: userID, Role: "owner"}
	if err := s.db.WithContext(ctx).Create(member).Error; err != nil {
		return apperr.Wrap(err, "create workspace member")
	}
	return nil
}

type CreateInput struct {
	Name        string `json:"name" vd:"len($)>0"`
	Description string `json:"description"`
}

func (s *Service) Create(ctx context.Context, ownerID string, in CreateInput) (*Workspace, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, apperr.BadRequest("空间名称必填")
	}
	if len([]rune(name)) > 64 {
		return nil, apperr.BadRequest("空间名称不能超过 64 个字")
	}
	w := &Workspace{ID: uuid.NewString(), Name: name, Description: strings.TrimSpace(in.Description), OwnerID: ownerID}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(w).Error; err != nil {
			return err
		}
		member := &Member{ID: uuid.NewString(), WorkspaceID: w.ID, UserID: ownerID, Role: "owner"}
		return tx.Create(member).Error
	}); err != nil {
		return nil, apperr.Wrap(err, "create workspace")
	}
	return w, nil
}

type UpdateInput struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

func (s *Service) Update(ctx context.Context, id string, in UpdateInput) (*Workspace, error) {
	w, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	// 旧状态快照：算「哪些列真的变了」时要用。
	before := *w
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return nil, apperr.BadRequest("空间名称不能为空")
		}
		if len([]rune(name)) > 64 {
			return nil, apperr.BadRequest("空间名称不能超过 64 个字")
		}
		w.Name = name
	}
	if in.Description != nil {
		w.Description = strings.TrimSpace(*in.Description)
	}
	// 只写真正要改的列，不用 Save(整行)。
	//
	// owner_id 不该被普通更新碰：它是「谁是所有者」的硬事实，
	// 整行写回会把从别处读来的陈旧 owner_id 也写一遍。
	changed, err := dbhelper.ChangedColumns(s.db, &Workspace{}, before, w)
	if err != nil {
		return nil, apperr.Wrap(err, "compute changed columns")
	}
	if len(changed) > 0 {
		if err := s.db.WithContext(ctx).Model(&Workspace{}).Where("id = ?", w.ID).
			Updates(changed).Error; err != nil {
			return nil, apperr.Wrap(err, "update workspace")
		}
	}
	if err := s.db.WithContext(ctx).First(w, "id = ?", w.ID).Error; err != nil {
		return nil, apperr.Wrap(err, "reload workspace")
	}
	return w, nil
}

func (s *Service) Delete(ctx context.Context, id string) error {
	if _, err := s.Get(ctx, id); err != nil {
		return err
	}
	var n int64
	if err := s.db.WithContext(ctx).Model(&Workspace{}).Count(&n).Error; err != nil {
		return apperr.Wrap(err, "count workspaces")
	}
	if n <= 1 {
		return apperr.BadRequest("至少保留一个工作空间")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var convIDs []string
		if err := tx.Table("ai_conversation").Where("workspace_id = ?", id).Pluck("id", &convIDs).Error; err != nil {
			return err
		}
		if len(convIDs) > 0 {
			var msgIDs []string
			if err := tx.Table("ai_message").Where("conversation_id IN ?", convIDs).Pluck("id", &msgIDs).Error; err != nil {
				return err
			}
			if len(msgIDs) > 0 {
				if err := tx.Table("ai_message_part").Where("message_id IN ?", msgIDs).Delete(nil).Error; err != nil {
					return err
				}
			}
			if err := tx.Table("ai_message").Where("conversation_id IN ?", convIDs).Delete(nil).Error; err != nil {
				return err
			}
			// ai_run 靠 conversation_id 关联，没有 workspace_id。
			// 不清的话会留下指向已删会话的孤儿 run。
			if err := deleteRunsForConversations(tx, convIDs); err != nil {
				return err
			}
			if err := tx.Table("ai_conversation").Where("workspace_id = ?", id).Delete(nil).Error; err != nil {
				return err
			}
		}

		// Bot 与它的 Skill 绑定、版本历史要一起清。
		//
		// 顺序很重要：先拿 Bot 的 id，再删绑定与版本，最后删 Bot。
		// 漏掉任何一张表都会留下看不见的孤儿行——
		// 用户看不到它们，但它们会一直占着空间并让统计失真。
		var botIDs []string
		if err := tx.Table("ai_bot").Where("workspace_id = ?", id).Pluck("id", &botIDs).Error; err != nil {
			return err
		}
		if len(botIDs) > 0 {
			// ai_bot_skill 与 ai_bot_revision 是可选表（早期部署没有）。
			if tx.Migrator().HasTable("ai_bot_skill") {
				if err := tx.Table("ai_bot_skill").Where("bot_id IN ?", botIDs).Delete(nil).Error; err != nil {
					return err
				}
			}
			if tx.Migrator().HasTable("ai_bot_revision") {
				if err := tx.Table("ai_bot_revision").Where("bot_id IN ?", botIDs).Delete(nil).Error; err != nil {
					return err
				}
			}
		}
		if err := tx.Unscoped().Table("ai_bot").Where("workspace_id = ?", id).Delete(nil).Error; err != nil {
			return err
		}
		// 版本历史也有 workspace_id 冗余列。
		// 上面按 bot_id 删过一次，这里再按 workspace_id 删一次，
		// 防止存在指向已删 Bot 的残留版本。
		if tx.Migrator().HasTable("ai_bot_revision") {
			if err := tx.Table("ai_bot_revision").Where("workspace_id = ?", id).Delete(nil).Error; err != nil {
				return err
			}
		}
		if err := tx.Table("ai_model_config").Where("workspace_id = ?", id).Delete(nil).Error; err != nil {
			return err
		}
		// Skill 是空间自己的资源：删空间就删 Skill。
		// 留着会变成看不见的孤儿行——它们不属于任何空间，却还在库里。
		if tx.Migrator().HasTable("ai_skill") {
			var skillIDs []string
			if err := tx.Table("ai_skill").Where("workspace_id = ?", id).Pluck("id", &skillIDs).Error; err != nil {
				return err
			}
			if len(skillIDs) > 0 && tx.Migrator().HasTable("ai_bot_skill") {
				// 绑定关系也要清：指向已删 Skill 的行只会让绑定查询静默少一条。
				if err := tx.Table("ai_bot_skill").Where("skill_id IN ?", skillIDs).Delete(nil).Error; err != nil {
					return err
				}
			}
			if err := tx.Table("ai_skill").Where("workspace_id = ?", id).Delete(nil).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("workspace_id = ?", id).Delete(&Member{}).Error; err != nil {
			return err
		}
		return tx.Delete(&Workspace{}, "id = ?", id).Error
	})
}

// deleteRunsForConversations 清理指定会话的运行记录。
//
// ai_run 表是可选能力（未启用运行记录的历史部署可能没有该表），
// 所以表不存在时静默跳过。
func deleteRunsForConversations(tx *gorm.DB, convIDs []string) error {
	if len(convIDs) == 0 {
		return nil
	}
	if !tx.Migrator().HasTable("ai_run") {
		return nil
	}
	return tx.Table("ai_run").Where("conversation_id IN ?", convIDs).Delete(nil).Error
}
