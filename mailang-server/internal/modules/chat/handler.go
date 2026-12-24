package chat

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/route"
	"github.com/hertz-contrib/sse"

	"github.com/mailang/mailang-server/internal/modules/workspace"
	"github.com/mailang/mailang-server/pkg/apperr"
	"github.com/mailang/mailang-server/pkg/response"
)

type Handler struct {
	svc *Service
	ws  *workspace.Service
}

func NewHandler(svc *Service, ws *workspace.Service) *Handler {
	return &Handler{svc: svc, ws: ws}
}

func (h *Handler) withWorkspace(ctx context.Context, c *app.RequestContext) (context.Context, error) {
	if h.ws == nil {
		return ctx, nil
	}
	ws, err := workspace.Current(ctx, c, h.ws)
	if err != nil {
		return ctx, err
	}
	return WithWorkspaceID(ctx, ws.ID), nil
}

func (h *Handler) Register(g *route.RouterGroup) {
	// The stream endpoint lives under conversations but is owned by chat: the
	// conversation module must stay free of AI concerns.
	g.POST("/conversations/:id/messages/stream", h.stream)
	g.POST("/conversations/:id/messages", h.send)
	g.POST("/runs/:id/cancel", h.cancel)
	g.GET("/runs/:id", h.getRun)
	g.GET("/conversations/:id/runs", h.listRuns)
}

func (h *Handler) stream(ctx context.Context, c *app.RequestContext) {
	var in StreamInput
	if !response.Bind(c, &in) {
		return
	}
	convID := c.Param("id")
	ctx, err := h.withWorkspace(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}

	// Validate before switching to SSE so real 4xx errors keep their JSON shape.
	if err := h.svc.Check(ctx, convID, in); err != nil {
		response.Error(c, err)
		return
	}

	stream := sse.NewStream(c)
	emit := func(event string, payload any) error {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		return stream.Publish(&sse.Event{Event: event, Data: data})
	}

	if err := h.svc.Stream(ctx, convID, in, emit); err != nil {
		_ = emit("error", map[string]any{"code": "run_error", "message": err.Error()})
		_ = emit("done", map[string]any{})
	}
}

func (h *Handler) send(ctx context.Context, c *app.RequestContext) {
	var in StreamInput
	if !response.Bind(c, &in) {
		return
	}
	ctx, err := h.withWorkspace(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	userMsg, assistantMsg, err := h.svc.NonStream(ctx, c.Param("id"), in)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{
		"user_message":      userMsg,
		"assistant_message": assistantMsg,
	})
}

func (h *Handler) getRun(ctx context.Context, c *app.RequestContext) {
	store, ok := h.svc.RunStore()
	if !ok {
		response.Error(c, apperr.BadRequest("运行记录未启用"))
		return
	}
	run, err := store.Get(ctx, c.Param("id"))
	if err != nil {
		response.Error(c, apperr.NotFound("run not found"))
		return
	}
	response.OK(c, toRunDTO(run))
}

func (h *Handler) listRuns(ctx context.Context, c *app.RequestContext) {
	store, ok := h.svc.RunStore()
	if !ok {
		response.Error(c, apperr.BadRequest("运行记录未启用"))
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	runs, err := store.ListByConversation(ctx, c.Param("id"), limit)
	if err != nil {
		response.Error(c, err)
		return
	}
	out := make([]RunDTO, 0, len(runs))
	for i := range runs {
		out = append(out, toRunDTO(&runs[i]))
	}
	response.OK(c, map[string]any{"items": out})
}

func (h *Handler) cancel(ctx context.Context, c *app.RequestContext) {
	runID := c.Param("id")
	if runID == "" {
		response.Fail(c, 400, 40001, "run id required")
		return
	}
	response.OK(c, map[string]any{"cancelled": h.svc.Cancel(ctx, runID)})
}
