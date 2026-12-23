package workspace

import (
	"context"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/route"

	"github.com/mailang/mailang-server/internal/modules/identity"
	"github.com/mailang/mailang-server/pkg/response"
)

const HeaderID = "X-Workspace-Id"

type DefaultsEnsurer interface {
	EnsureWorkspaceDefaults(ctx context.Context, workspaceID string) error
}

type Handler struct {
	svc      *Service
	users    *identity.Service
	bots     Counter
	convs    Counter
	defaults DefaultsEnsurer
}

func NewHandler(svc *Service, users *identity.Service, bots, convs Counter, defaults DefaultsEnsurer) *Handler {
	return &Handler{svc: svc, users: users, bots: bots, convs: convs, defaults: defaults}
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

func Current(ctx context.Context, c *app.RequestContext, svc *Service) (*Workspace, error) {
	return svc.Resolve(ctx, RequestedID(c))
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
	_ = h.svc.EnsureOwnerMember(ctx, ws.ID, user.ID)
	response.OK(c, map[string]any{
		"user":      user,
		"workspace": h.svc.ToDTO(ctx, ws, h.bots, h.convs),
	})
}

func (h *Handler) list(ctx context.Context, c *app.RequestContext) {
	items, err := h.svc.List(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
	out := make([]DTO, 0, len(items))
	for i := range items {
		out = append(out, h.svc.ToDTO(ctx, &items[i], h.bots, h.convs))
	}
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
	response.Created(c, h.detailDTO(ctx, ws))
}

func (h *Handler) get(ctx context.Context, c *app.RequestContext) {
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
	ws, err := h.svc.Update(ctx, c.Param("id"), in)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, h.detailDTO(ctx, ws))
}

func (h *Handler) delete(ctx context.Context, c *app.RequestContext) {
	if err := h.svc.Delete(ctx, c.Param("id")); err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"deleted": true})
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
