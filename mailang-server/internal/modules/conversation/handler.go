package conversation

import (
	"context"
	"strconv"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/route"

	"github.com/mailang/mailang-server/internal/modules/identity"
	"github.com/mailang/mailang-server/internal/modules/workspace"
	"github.com/mailang/mailang-server/pkg/apperr"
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
	g.POST("/conversations/:id/restore", h.restore)
	g.DELETE("/conversations/:id/purge", h.purge)
	g.GET("/conversations/deleted", h.listDeleted)
	// 清空回收站。静态段 deleted 优先于 :id，需在加载时确认路由不冲突。
	g.DELETE("/conversations/deleted", h.purgeAll)
	g.GET("/conversations/:id/messages", h.messages)
	g.POST("/messages/:id/review", h.review)
	g.GET("/reviews/pending", h.pendingReviews)
}

func (h *Handler) workspaceID(ctx context.Context, c *app.RequestContext) (string, error) {
	ws, err := workspace.Current(ctx, c, h.ws)
	if err != nil {
		return "", err
	}
	return ws.ID, nil
}

func (h *Handler) requireConversation(ctx context.Context, c *app.RequestContext, id string) (DTO, error) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		return DTO{}, err
	}
	dto, err := h.svc.GetDTO(ctx, id)
	if err != nil {
		return DTO{}, err
	}
	if dto.WorkspaceID != wsID {
		return DTO{}, apperr.NotFound("conversation not found")
	}
	return dto, nil
}

func (h *Handler) list(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	page, err := h.svc.ListPage(ctx, wsID, c.Query("bot_id"), c.Query("q"), limit, c.Query("cursor"))
	if err != nil {
		response.Error(c, err)
		return
	}
	// next_cursor 现在是**真的游标**（以前恒为 null）。
	response.OK(c, page)
}

func (h *Handler) create(ctx context.Context, c *app.RequestContext) {
	var in CreateInput
	if !response.Bind(c, &in) {
		return
	}
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	user, err := h.users.DefaultUser(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
	dto, err := h.svc.Create(ctx, wsID, user.ID, in)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Created(c, dto)
}

func (h *Handler) get(ctx context.Context, c *app.RequestContext) {
	dto, err := h.requireConversation(ctx, c, c.Param("id"))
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
	if _, err := h.requireConversation(ctx, c, c.Param("id")); err != nil {
		response.Error(c, err)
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
	if _, err := h.requireConversation(ctx, c, c.Param("id")); err != nil {
		response.Error(c, err)
		return
	}
	if err := h.svc.Delete(ctx, c.Param("id")); err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"deleted": true})
}

func (h *Handler) restore(ctx context.Context, c *app.RequestContext) {
	dto, err := h.svc.Restore(ctx, c.Param("id"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, dto)
}

func (h *Handler) purgeAll(ctx context.Context, c *app.RequestContext) {
	ws, err := h.ws.Default(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
	n, err := h.svc.PurgeAll(ctx, ws.ID)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"purged": n})
}

func (h *Handler) purge(ctx context.Context, c *app.RequestContext) {
	if err := h.svc.Purge(ctx, c.Param("id")); err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"purged": true})
}

func (h *Handler) listDeleted(ctx context.Context, c *app.RequestContext) {
	ws, err := h.ws.Default(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	items, err := h.svc.ListDeleted(ctx, ws.ID, limit)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"items": items})
}

type reviewInput struct {
	Status string `json:"status"`
	Note   string `json:"note"`
}

func (h *Handler) review(ctx context.Context, c *app.RequestContext) {
	var in reviewInput
	if !response.Bind(c, &in) {
		return
	}
	reviewer := ""
	if user, err := h.users.DefaultUser(ctx); err == nil {
		reviewer = user.ID
	}
	dto, err := h.svc.SetReview(ctx, c.Param("id"), in.Status, reviewer, in.Note)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, dto)
}

func (h *Handler) pendingReviews(ctx context.Context, c *app.RequestContext) {
	ws, err := h.ws.Default(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	items, err := h.svc.ListPendingReviews(ctx, ws.ID, limit)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"items": items, "count": len(items)})
}

func (h *Handler) messages(ctx context.Context, c *app.RequestContext) {
	if _, err := h.requireConversation(ctx, c, c.Param("id")); err != nil {
		response.Error(c, err)
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	items, hasMore, err := h.svc.Messages(ctx, c.Param("id"), c.Query("before"), limit)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"items": items, "has_more": hasMore})
}
