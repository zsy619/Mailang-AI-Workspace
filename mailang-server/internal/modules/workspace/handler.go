package workspace

import (
	"context"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/route"

	"github.com/mailang/mailang-server/internal/modules/identity"
	"github.com/mailang/mailang-server/pkg/apperr"
	"github.com/mailang/mailang-server/pkg/response"
)

const HeaderID = "X-Workspace-Id"

type DefaultsEnsurer interface {
	EnsureWorkspaceDefaults(ctx context.Context, workspaceID string) error
}

// SkillEnsurer 为新工作空间补齐内置 Skill。
type SkillEnsurer interface {
	EnsureWorkspaceSkills(ctx context.Context, workspaceID string) error
}

type Handler struct {
	svc      *Service
	users    *identity.Service
	bots     Counter
	convs    Counter
	defaults DefaultsEnsurer
	skills   SkillEnsurer
}

func NewHandler(svc *Service, users *identity.Service, bots, convs Counter, defaults DefaultsEnsurer) *Handler {
	return &Handler{svc: svc, users: users, bots: bots, convs: convs, defaults: defaults}
}

// SetSkillEnsurer 注入内置 Skill 补齐器。
func (h *Handler) SetSkillEnsurer(s SkillEnsurer) *Handler {
	h.skills = s
	return h
}

func (h *Handler) Register(g *route.RouterGroup) {
	g.GET("/session", h.session)
	g.GET("/workspaces", h.list)
	g.POST("/workspaces", h.create)
	g.GET("/workspaces/:id", h.get)
	g.PATCH("/workspaces/:id", h.update)
	g.DELETE("/workspaces/:id", h.delete)
	g.GET("/spaces/:id", h.get)
	g.PATCH("/spaces/:id", h.update)
	g.DELETE("/spaces/:id", h.delete)
}

func RequestedID(c *app.RequestContext) string {
	if q := strings.TrimSpace(c.Query("workspace_id")); q != "" {
		return q
	}
	return strings.TrimSpace(string(c.GetHeader(HeaderID)))
}

// Current 解析请求当前使用的工作空间，并做成员校验。
//
// 这是全平台的空间入口：bot / chat / conversation / models / skill
// 五个模块的 handler 都走这里，所以在这里卡一次，
// 「改 X-Workspace-Id 头就能切到别的空间」的口子就堵住了。
//
// 未接入身份模块时（仅测试与内部调用）跳过校验。
func Current(ctx context.Context, c *app.RequestContext, svc *Service) (*Workspace, error) {
	id := RequestedID(c)
	if svc == nil {
		return nil, apperr.NotFound("workspace not found")
	}
	if svc.users == nil {
		return svc.Resolve(ctx, id)
	}
	userID, err := svc.CurrentUserID(ctx)
	if err != nil {
		return nil, err
	}
	return svc.ResolveForUser(ctx, id, userID)
}

// session is the single bootstrap call the frontend makes on load.
func (h *Handler) session(ctx context.Context, c *app.RequestContext) {
	user, err := h.users.GetDTO(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
	ws, err := Current(ctx, c, h.svc)
	if err != nil {
		response.Error(c, err)
		return
	}
	// 补齐所有者成员行（幂等）。非所有者不会被写入。
	_ = h.svc.EnsureOwnerMember(ctx, ws.ID, user.ID)
	response.OK(c, map[string]any{
		"user":      user,
		"workspace": h.svc.ToDTO(ctx, ws, h.bots, h.convs),
	})
}

func (h *Handler) list(ctx context.Context, c *app.RequestContext) {
	// 列表只返回请求者有权访问的空间：避免把别人的空间名泄露出去。
	var items []Workspace
	var err error
	if h.svc.users != nil {
		userID, uerr := h.svc.CurrentUserID(ctx)
		if uerr != nil {
			response.Error(c, uerr)
			return
		}
		items, err = h.svc.ListForUser(ctx, userID)
	} else {
		items, err = h.svc.List(ctx)
	}
	if err != nil {
		response.Error(c, err)
		return
	}
	out := h.svc.ToDTOs(ctx, items, h.bots, h.convs)
	response.OK(c, out)
}

func (h *Handler) create(ctx context.Context, c *app.RequestContext) {
	var in CreateInput
	if !response.Bind(c, &in) {
		return
	}
	user, err := h.users.DefaultUser(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
	ws, err := h.svc.Create(ctx, user.ID, in)
	if err != nil {
		response.Error(c, err)
		return
	}
	if h.defaults != nil {
		if err := h.defaults.EnsureWorkspaceDefaults(ctx, ws.ID); err != nil {
			response.Error(c, err)
			return
		}
	}
	if h.skills != nil {
		if err := h.skills.EnsureWorkspaceSkills(ctx, ws.ID); err != nil {
			response.Error(c, err)
			return
		}
	}
	response.Created(c, h.detailDTO(ctx, ws))
}

func (h *Handler) get(ctx context.Context, c *app.RequestContext) {
	// 带 id 的空间详情也要过成员校验：否则知道 id 就能看别人的空间。
	if h.svc.users != nil {
		userID, err := h.svc.CurrentUserID(ctx)
		if err != nil {
			response.Error(c, err)
			return
		}
		if err := h.svc.RequireMember(ctx, c.Param("id"), userID); err != nil {
			response.Error(c, err)
			return
		}
	}
	ws, err := h.svc.Get(ctx, c.Param("id"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, h.detailDTO(ctx, ws))
}

func (h *Handler) update(ctx context.Context, c *app.RequestContext) {
	var in UpdateInput
	if !response.Bind(c, &in) {
		return
	}
	if err := h.requireMember(ctx, c.Param("id")); err != nil {
		response.Error(c, err)
		return
	}
	ws, err := h.svc.Update(ctx, c.Param("id"), in)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, h.detailDTO(ctx, ws))
}

func (h *Handler) delete(ctx context.Context, c *app.RequestContext) {
	if err := h.requireMember(ctx, c.Param("id")); err != nil {
		response.Error(c, err)
		return
	}
	if err := h.svc.Delete(ctx, c.Param("id")); err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"deleted": true})
}

// requireMember 校验请求者对指定空间的访问权。
//
// 未接入身份模块时（仅测试与内部调用）跳过。
func (h *Handler) requireMember(ctx context.Context, workspaceID string) error {
	if h.svc == nil || h.svc.users == nil {
		return nil
	}
	userID, err := h.svc.CurrentUserID(ctx)
	if err != nil {
		return err
	}
	return h.svc.RequireMember(ctx, workspaceID, userID)
}

func (h *Handler) detailDTO(ctx context.Context, ws *Workspace) DTO {
	dto := h.svc.ToDTO(ctx, ws, h.bots, h.convs)
	members, err := h.svc.ListMembers(ctx, ws.ID)
	if err != nil {
		return dto
	}
	dto.Members = make([]MemberDTO, 0, len(members))
	for _, m := range members {
		item := MemberDTO{ID: m.ID, UserID: m.UserID, Role: m.Role}
		if user, err := h.users.GetByID(ctx, m.UserID); err == nil {
			item.Name = user.Nickname
			if item.Name == "" {
				item.Name = user.Username
			}
			item.Avatar = user.Avatar
		}
		dto.Members = append(dto.Members, item)
	}
	dto.MemberCount = int64(len(dto.Members))
	return dto
}
