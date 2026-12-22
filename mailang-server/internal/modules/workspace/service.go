package workspace

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/google/uuid"

	"github.com/mailang/mailang-server/pkg/apperr"
)

type DTO struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Description       string `json:"description"`
	OwnerID           string `json:"owner_id"`
	BotCount          int64  `json:"bot_count"`
	ConversationCount int64  `json:"conversation_count"`
	CreatedAt         string `json:"created_at"`
}

// Counter is satisfied by the bot and conversation services, which keeps this
// module free of any dependency on them (no import cycles, no cross-module
// repository access).
type Counter interface {
	CountByWorkspace(ctx context.Context, workspaceID string) (int64, error)
}

type Service struct {
	db *gorm.DB
}

func NewService(db *gorm.DB) *Service { return &Service{db: db} }

func (s *Service) Default(ctx context.Context) (*Workspace, error) {
	var w Workspace
	if err := s.db.WithContext(ctx).Order("created_at asc").First(&w).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, apperr.NotFound("workspace not found")
		}
		return nil, apperr.Wrap(err, "load workspace")
	}
	return &w, nil
}

func (s *Service) Get(ctx context.Context, id string) (*Workspace, error) {
	var w Workspace
	if err := s.db.WithContext(ctx).First(&w, "id = ?", id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, apperr.NotFound("workspace not found")
		}
		return nil, apperr.Wrap(err, "load workspace")
	}
	return &w, nil
}

func (s *Service) List(ctx context.Context) ([]Workspace, error) {
	var items []Workspace
	if err := s.db.WithContext(ctx).Order("created_at asc").Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "list workspaces")
	}
	return items, nil
}

func (s *Service) ToDTO(ctx context.Context, w *Workspace, bots, conversations Counter) DTO {
	dto := DTO{
		ID:          w.ID,
		Name:        w.Name,
		Description: w.Description,
		OwnerID:     w.OwnerID,
		CreatedAt:   w.CreatedAt.UTC().Format(time.RFC3339),
	}
	if bots != nil {
		dto.BotCount, _ = bots.CountByWorkspace(ctx, w.ID)
	}
	if conversations != nil {
		dto.ConversationCount, _ = conversations.CountByWorkspace(ctx, w.ID)
	}
	return dto
}

type CreateInput struct {
	Name        string `json:"name" vd:"len($)>0"`
	Description string `json:"description"`
}

func (s *Service) Create(ctx context.Context, ownerID string, in CreateInput) (*Workspace, error) {
	w := &Workspace{ID: uuid.NewString(), Name: in.Name, Description: in.Description, OwnerID: ownerID}
	if err := s.db.WithContext(ctx).Create(w).Error; err != nil {
		return nil, apperr.Wrap(err, "create workspace")
	}
	return w, nil
}
