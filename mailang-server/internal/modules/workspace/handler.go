package workspace

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/route"

	"github.com/mailang/mailang-server/internal/modules/identity"
	"github.com/mailang/mailang-server/pkg/response"
)

type Handler struct {
	svc   *Service
	users *identity.Service
	bots  Counter
	convs Counter
}

func NewHandler(svc *Service, users *identity.Service, bots, convs Counter) *Handler {
	return &Handler{svc: svc, users: users, bots: bots, convs: convs}
}

func (h *Handler) Register(g *route.RouterGroup) {
	g.GET("/session", h.session)
	g.GET("/workspaces", h.list)
	g.POST("/workspaces", h.create)
	g.GET("/spaces/:id", h.get)
}

// session is the single bootstrap call the frontend makes on load.
func (h *Handler) session(ctx context.Context, c *app.RequestContext) {
	user, err := h.users.GetDTO(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
	ws, err := h.svc.Default(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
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
	response.Created(c, h.svc.ToDTO(ctx, ws, h.bots, h.convs))
}

func (h *Handler) get(ctx context.Context, c *app.RequestContext) {
	ws, err := h.svc.Get(ctx, c.Param("id"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, h.svc.ToDTO(ctx, ws, h.bots, h.convs))
}
