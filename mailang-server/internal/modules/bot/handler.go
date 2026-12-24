package bot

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

type Contact struct {
	ID       string  `json:"id"`
	Kind     string  `json:"kind"`
	Name     string  `json:"name"`
	Avatar   string  `json:"avatar"`
	Status   string  `json:"status"`
	Subtitle string  `json:"subtitle"`
	BotID    *string `json:"bot_id"`
}

type Handler struct {
	svc   *Service
	ws    *workspace.Service
	users *identity.Service
}

func NewHandler(svc *Service, ws *workspace.Service, users *identity.Service) *Handler {
	return &Handler{svc: svc, ws: ws, users: users}
}

func (h *Handler) Register(g *route.RouterGroup) {
	g.GET("/bots", h.list)
	g.POST("/bots", h.create)
	g.GET("/bots/:id", h.get)
	g.PUT("/bots/:id", h.update)
	g.DELETE("/bots/:id", h.delete)
	// 版本历史：静态段 /bots/:id/revisions 与 /bots/:id 不冲突。
	g.GET("/bots/:id/revisions", h.revisions)
	g.GET("/bots/:id/revisions/:version", h.revision)
	g.POST("/bots/:id/revisions/:version/restore", h.restore)
	g.GET("/contacts", h.contacts)
}

func (h *Handler) workspaceID(ctx context.Context, c *app.RequestContext) (string, error) {
	ws, err := workspace.Current(ctx, c, h.ws)
	if err != nil {
		return "", err
	}
	return ws.ID, nil
}

func (h *Handler) requireBot(ctx context.Context, c *app.RequestContext, id string) (DTO, error) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		return DTO{}, err
	}
	dto, err := h.svc.GetDTO(ctx, id)
	if err != nil {
		return DTO{}, err
	}
	if dto.WorkspaceID != wsID {
		return DTO{}, apperr.NotFound("bot not found")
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
	page, err := h.svc.ListPage(ctx, wsID, c.Query("q"), limit, c.Query("cursor"))
	if err != nil {
		response.Error(c, err)
		return
	}
	// next_cursor 现在是**真的游标**（以前恒为 null）。
	//
	// 前端用它做「加载更多」：把游标原样传回，服务端从上次的位置继续。
	response.OK(c, page)
}

func (h *Handler) create(ctx context.Context, c *app.RequestContext) {
	var in Input
	if !response.Bind(c, &in) {
		return
	}
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	dto, err := h.svc.Create(ctx, wsID, in)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Created(c, dto)
}

func (h *Handler) get(ctx context.Context, c *app.RequestContext) {
	dto, err := h.requireBot(ctx, c, c.Param("id"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, dto)
}

func (h *Handler) update(ctx context.Context, c *app.RequestContext) {
	var in Input
	if !response.Bind(c, &in) {
		return
	}
	if _, err := h.requireBot(ctx, c, c.Param("id")); err != nil {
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
	if _, err := h.requireBot(ctx, c, c.Param("id")); err != nil {
		response.Error(c, err)
		return
	}
	if err := h.svc.Delete(ctx, c.Param("id")); err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"deleted": true})
}

// revisions 列出 Bot 的版本历史。
func (h *Handler) revisions(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	items, err := h.svc.ListRevisions(ctx, wsID, c.Param("id"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, map[string]any{"items": items})
}

// revision 返回某个版本的完整快照。
func (h *Handler) revision(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	version, err := strconv.Atoi(c.Param("version"))
	if err != nil {
		response.Fail(c, 400, 40001, "invalid version")
		return
	}
	detail, err := h.svc.GetRevision(ctx, wsID, c.Param("id"), version)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, detail)
}

// restore 把某个版本的配置写回 Bot。
func (h *Handler) restore(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	version, err := strconv.Atoi(c.Param("version"))
	if err != nil {
		response.Fail(c, 400, 40001, "invalid version")
		return
	}
	dto, err := h.svc.Restore(ctx, wsID, c.Param("id"), version)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, dto)
}

// contacts powers the sidebar 「联系人」 group: the workspace owner plus bots.
func (h *Handler) contacts(ctx context.Context, c *app.RequestContext) {
	wsID, err := h.workspaceID(ctx, c)
	if err != nil {
		response.Error(c, err)
		return
	}
	bots, err := h.svc.List(ctx, wsID, "", 20)
	if err != nil {
		response.Error(c, err)
		return
	}
	out := make([]Contact, 0, len(bots)+1)
	if user, err := h.users.GetDTO(ctx); err == nil {
		out = append(out, Contact{
			ID:       user.ID,
			Kind:     "user",
			Name:     user.Nickname,
			Avatar:   user.Avatar,
			Status:   "online",
			Subtitle: "空间所有者",
		})
	}
	for _, b := range bots {
		id := b.ID
		out = append(out, Contact{
			ID:       b.ID,
			Kind:     "bot",
			Name:     b.Name,
			Avatar:   b.Avatar,
			Status:   "online",
			Subtitle: b.ModelDisplayName,
			BotID:    &id,
		})
	}
	response.OK(c, out)
}
