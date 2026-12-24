// Package bootstrap serves the aggregate first-paint payload.
//
// The sidebar used to fire /bots, /contacts and /conversations on every
// navigation, plus /session and /model-configs on load. One aggregate call
// removes that waterfall, and it lets the client render the whole shell from a
// single response instead of a chain of dependent requests.
package bootstrap

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/route"

	"github.com/mailang/mailang-server/internal/modules/bot"
	"github.com/mailang/mailang-server/internal/modules/conversation"
	"github.com/mailang/mailang-server/internal/modules/identity"
	"github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/modules/skill"
	"github.com/mailang/mailang-server/internal/modules/workspace"
	"github.com/mailang/mailang-server/pkg/response"
)

type Deps struct {
	Users      *identity.Service
	Workspaces *workspace.Service
	Bots       *bot.Service
	Convs      *conversation.Service
	Configs    *models.Service
	Skills     *skill.Service
	Version    string
}

type stats struct {
	Bots          int `json:"bots"`
	Conversations int `json:"conversations"`
	ModelConfigs  int `json:"model_configs"`
	Skills        int `json:"skills"`
}

type payload struct {
	User          identity.UserDTO   `json:"user"`
	Workspace     workspace.DTO      `json:"workspace"`
	Bots          []bot.DTO          `json:"bots"`
	Contacts      []bot.Contact      `json:"contacts"`
	Conversations []conversation.DTO `json:"conversations"`
	ModelConfigs  []models.ConfigDTO `json:"model_configs"`
	Skills        []skill.DTO        `json:"skills"`
	Stats         stats              `json:"stats"`
	Version       string             `json:"version"`
}

type Handler struct {
	deps *Deps
}

func NewHandler(deps *Deps) *Handler { return &Handler{deps: deps} }

func (h *Handler) Register(g *route.RouterGroup) {
	g.GET("/bootstrap", h.get)
}

func (h *Handler) get(ctx context.Context, c *app.RequestContext) {
	user, err := h.deps.Users.GetDTO(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
	ws, err := workspace.Current(ctx, c, h.deps.Workspaces)
	if err != nil {
		response.Error(c, err)
		return
	}

	wsDTO := h.deps.Workspaces.ToDTO(ctx, ws, h.deps.Bots, h.deps.Convs)

	// 各目录互相独立：任一失败都降级为空列表，不让首屏整体挂掉。
	bots, err := h.deps.Bots.List(ctx, ws.ID, "", 50)
	if err != nil {
		bots = []bot.DTO{}
	}
	convs, err := h.deps.Convs.List(ctx, ws.ID, "", "", 30)
	if err != nil {
		convs = []conversation.DTO{}
	}
	configs, err := h.deps.Configs.Configs(ctx, ws.ID)
	if err != nil {
		configs = []models.ConfigDTO{}
	}
	skills, err := h.deps.Skills.List(ctx, ws.ID)
	if err != nil {
		skills = []skill.DTO{}
	}

	contacts := make([]bot.Contact, 0, len(bots)+1)
	contacts = append(contacts, bot.Contact{
		ID:       user.ID,
		Kind:     "user",
		Name:     user.Nickname,
		Avatar:   user.Avatar,
		Status:   "online",
		Subtitle: "空间所有者",
	})
	for i := range bots {
		id := bots[i].ID
		contacts = append(contacts, bot.Contact{
			ID:       bots[i].ID,
			Kind:     "bot",
			Name:     bots[i].Name,
			Avatar:   bots[i].Avatar,
			Status:   "online",
			Subtitle: bots[i].ModelDisplayName,
			BotID:    &id,
		})
	}

	response.OK(c, payload{
		User:          user,
		Workspace:     wsDTO,
		Bots:          bots,
		Contacts:      contacts,
		Conversations: convs,
		ModelConfigs:  configs,
		Skills:        skills,
		Stats: stats{
			Bots:          len(bots),
			Conversations: len(convs),
			ModelConfigs:  len(configs),
			Skills:        len(skills),
		},
		Version: h.deps.Version,
	})
}
