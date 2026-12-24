package attachment

import (
	"context"
	"io"
	"net/http"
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
	g.POST("/attachments", h.upload)
	g.GET("/attachments/:id", h.serve)
}

// upload 接收 multipart 上传，保存一张图片。
//
// 用 multipart 而不是 base64 JSON：base64 会把体积撑大约 33%，
// 而图片本来就接近请求体上限。
func (h *Handler) upload(ctx context.Context, c *app.RequestContext) {
	ws, err := workspace.Current(ctx, c, h.ws)
	if err != nil {
		response.Error(c, err)
		return
	}
	userID := ""
	if h.users != nil {
		if u, uerr := h.users.CurrentUserID(ctx); uerr == nil {
			userID = u
		}
	}

	fileHeader, err := c.FormFile("file")
	if err != nil {
		response.Error(c, apperr.BadRequest("缺少文件（字段名应为 file）: "+err.Error()))
		return
	}
	// 先按声明的大小快速拒绝，避免把超大文件读进内存。
	if fileHeader.Size > MaxImageBytes {
		response.Error(c, apperr.BadRequest("图片不能超过 "+strconv.Itoa(MaxImageBytes>>20)+" MB"))
		return
	}
	f, err := fileHeader.Open()
	if err != nil {
		response.Error(c, apperr.Wrap(err, "open uploaded file"))
		return
	}
	defer f.Close()

	dto, err := h.svc.Save(ctx, ws.ID, userID, fileHeader.Filename, f)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Created(c, dto)
}

// serve 返回附件文件本体。
//
// 不做 HTTP 缓存协商（ETag / If-None-Match）：附件内容不可变（ID 是一次性的），
// 但加一层 Cache-Control 能让浏览器少读几次——图片在对话里会重复显示。
func (h *Handler) serve(ctx context.Context, c *app.RequestContext) {
	ws, err := workspace.Current(ctx, c, h.ws)
	if err != nil {
		response.Error(c, err)
		return
	}
	row, f, err := h.svc.Open(ctx, ws.ID, c.Param("id"))
	if err != nil {
		response.Error(c, err)
		return
	}
	defer f.Close()

	// Content-Type 用库里存的嗅探结果，不猜。
	c.Response.Header.Set("Content-Type", row.MIME)
	c.Response.Header.Set("Cache-Control", "private, max-age=86400, immutable")
	// 附件是同源的，但仍然显式声明不可执行，避免被当成 HTML 解析。
	c.Response.Header.Set("X-Content-Type-Options", "nosniff")
	// 下载时的展示文件名（用户可能用「在新标签页打开」保存）。
	if row.Filename != "" {
		c.Response.Header.Set("Content-Disposition", "inline; filename=\""+row.Filename+"\"")
	}
	c.SetStatusCode(http.StatusOK)
	_, _ = io.Copy(c.Response.BodyWriter(), f)
}
