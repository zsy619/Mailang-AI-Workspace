package conversation

import (
	"context"
	"strconv"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/route"

	"github.com/mailang/mailang-server/internal/modules/identity"
	"github.com/mailang/mailang-server/internal/modules/workspace"
	"github.com/mailang/mailang-server/pkg/response"
)

type Handler struct {
	svc   *Service
	ws    *workspace.Service
	users *identity.Service
}

func NewHandler(svc *Service, ws *workspace.Service, users *identity.Service) *Handler {
	return &Handler{svc: svc, ws: ws, users: users}
}

func (h *Handler) Register(g *route.RouterGroup) {
	g.GET("/conversations", h.list)
	g.POST("/conversations", h.create)
	g.GET("/conversations/:id", h.get)
	g.PATCH("/conversations/:id", h.update)
	g.DELETE("/conversations/:id", h.delete)
	g.GET("/conversations/:id/messages", h.messages)
}

func (h *Handler) list(ctx context.Context, c *app.RequestContext) {
	ws, err := h.ws.Default(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	items, err := h.svc.List(ctx, ws.ID, c.Query("bot_id"), c.Query("q"), limit)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"items": items, "next_cursor": nil})
}

func (h *Handler) create(ctx context.Context, c *app.RequestContext) {
	var in CreateInput
	if !response.Bind(c, &in) {
		return
	}
	ws, err := h.ws.Default(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
	user, err := h.users.DefaultUser(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
	dto, err := h.svc.Create(ctx, ws.ID, user.ID, in)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Created(c, dto)
}

func (h *Handler) get(ctx context.Context, c *app.RequestContext) {
	dto, err := h.svc.GetDTO(ctx, c.Param("id"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, dto)
}

func (h *Handler) update(ctx context.Context, c *app.RequestContext) {
	var in UpdateInput
	if !response.Bind(c, &in) {
		return
	}
	dto, err := h.svc.Update(ctx, c.Param("id"), in)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, dto)
}

func (h *Handler) delete(ctx context.Context, c *app.RequestContext) {
	if err := h.svc.Delete(ctx, c.Param("id")); err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"deleted": true})
}

func (h *Handler) messages(ctx context.Context, c *app.RequestContext) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	items, hasMore, err := h.svc.Messages(ctx, c.Param("id"), c.Query("before"), limit)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"items": items, "has_more": hasMore})
}
