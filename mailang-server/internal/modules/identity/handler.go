package identity

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/route"

	"github.com/mailang/mailang-server/pkg/response"
)

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func (h *Handler) Register(g *route.RouterGroup) {
	g.GET("/me", h.me)
	g.PATCH("/me", h.update)
}

func (h *Handler) me(ctx context.Context, c *app.RequestContext) {
	dto, err := h.svc.GetDTO(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, dto)
}

func (h *Handler) update(ctx context.Context, c *app.RequestContext) {
	var in UpdateUserInput
	if !response.Bind(c, &in) {
		return
	}
	dto, err := h.svc.Update(ctx, in)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, dto)
}
