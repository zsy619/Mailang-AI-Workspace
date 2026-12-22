package skill

import (
	"context"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/route"
	"gorm.io/gorm"

	"github.com/mailang/mailang-server/pkg/apperr"
	"github.com/mailang/mailang-server/pkg/response"
)

type Skill struct {
	ID          string    `gorm:"type:varchar(36);primaryKey"`
	Name        string    `gorm:"type:varchar(64);not null"`
	Description string    `gorm:"type:varchar(255)"`
	Icon        string    `gorm:"type:varchar(32)"`
	Category    string    `gorm:"type:varchar(32)"`
	Enabled     bool      `gorm:"default:true"`
	CreatedAt   time.Time `gorm:"autoCreateTime"`
	UpdatedAt   time.Time `gorm:"autoUpdateTime"`
}

func (Skill) TableName() string { return "ai_skill" }

type DTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Category    string `json:"category"`
	Enabled     bool   `json:"enabled"`
}

type Service struct {
	db *gorm.DB
}

func NewService(db *gorm.DB) *Service { return &Service{db: db} }

func (s *Service) List(ctx context.Context) ([]DTO, error) {
	var items []Skill
	if err := s.db.WithContext(ctx).Order("category asc, name asc").Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "list skills")
	}
	out := make([]DTO, 0, len(items))
	for _, it := range items {
		out = append(out, DTO{ID: it.ID, Name: it.Name, Description: it.Description, Icon: it.Icon, Category: it.Category, Enabled: it.Enabled})
	}
	return out, nil
}

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func (h *Handler) Register(g *route.RouterGroup) {
	g.GET("/skills", h.list)
}

func (h *Handler) list(ctx context.Context, c *app.RequestContext) {
	items, err := h.svc.List(ctx)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.OK(c, items)
}
