package models

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/route"

	"github.com/mailang/mailang-server/internal/modules/workspace"
	"github.com/mailang/mailang-server/pkg/apperr"
	"github.com/mailang/mailang-server/pkg/response"
)

type Handler struct {
	svc  *Service
	ws   *workspace.Service
	ping func(ctx context.Context, r *Resolved) error
}

func NewHandler(svc *Service, ws *workspace.Service, ping func(ctx context.Context, r *Resolved) error) *Handler {
	return &Handler{svc: svc, ws: ws, ping: ping}
}

func (h *Handler) Register(g *route.RouterGroup) {
	g.GET("/providers", h.providers)
	g.POST("/providers", h.createProvider)
	g.PUT("/providers/:id", h.updateProvider)
	g.DELETE("/providers/:id", h.deleteProvider)
	g.GET("/models", h.models)
	g.PATCH("/models/:id", h.updateModelPrice)
	g.GET("/model-configs", h.listConfigs)
	g.POST("/model-configs", h.createConfig)
	g.PUT("/model-configs/:id", h.updateConfig)
	g.DELETE("/model-configs/:id", h.deleteConfig)
	g.POST("/model-configs/:id/test", h.testConfig)
}

func (h *Handler) workspaceID(ctx context.Context, c *app.RequestContext) (string, error) {
	ws, err := workspace.Current(ctx, c, h.ws)
	if err != nil {
		return "", err
	}
	return ws.ID, nil
}

func (h *Handler) providers(ctx context.Context, c *app.RequestContext) {
	items, err := h.svc.Providers(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, items)
}

func (h *Handler) createProvider(ctx context.Context, c *app.RequestContext) {
	var in ProviderInput
	if !response.Bind(c, &in) {
		return
	}
	dto, err := h.svc.CreateProvider(ctx, in)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Created(c, dto)
}

func (h *Handler) updateProvider(ctx context.Context, c *app.RequestContext) {
	var in ProviderInput
	if !response.Bind(c, &in) {
		return
	}
	dto, err := h.svc.UpdateProvider(ctx, c.Param("id"), in)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, dto)
}

func (h *Handler) deleteProvider(ctx context.Context, c *app.RequestContext) {
	if err := h.svc.DeleteProvider(ctx, c.Param("id")); err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"deleted": true})
}

func (h *Handler) models(ctx context.Context, c *app.RequestContext) {
	items, err := h.svc.Models(ctx, c.Query("provider_id"), c.Query("category"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, items)
}

func (h *Handler) updateModelPrice(ctx context.Context, c *app.RequestContext) {
	var in PriceInput
	if !response.Bind(c, &in) {
		return
	}
	dto, err := h.svc.UpdateModelPrice(ctx, c.Param("id"), in)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, dto)
}

func (h *Handler) listConfigs(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	items, err := h.svc.Configs(ctx, wsID)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, items)
}

func (h *Handler) createConfig(ctx context.Context, c *app.RequestContext) {
	var in ConfigInput
	if !response.Bind(c, &in) {
		return
	}
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	dto, err := h.svc.CreateConfig(ctx, wsID, in)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Created(c, dto)
}

func (h *Handler) updateConfig(ctx context.Context, c *app.RequestContext) {
	var in ConfigInput
	if !response.Bind(c, &in) {
		return
	}
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	dto, err := h.svc.UpdateConfig(ctx, wsID, c.Param("id"), in)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, dto)
}

func (h *Handler) deleteConfig(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	if err := h.svc.DeleteConfig(ctx, wsID, c.Param("id")); err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"deleted": true})
}

func (h *Handler) testConfig(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	if h.ping == nil {
		response.Error(c, apperr.Internal("gateway not wired"))
		return
	}
	ok, latency, message, err := h.svc.Test(ctx, wsID, c.Param("id"), h.ping)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"ok": ok, "latency_ms": latency, "message": message})
}
