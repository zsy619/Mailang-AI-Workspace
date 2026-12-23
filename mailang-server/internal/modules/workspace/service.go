package workspace

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/google/uuid"

	"github.com/mailang/mailang-server/pkg/apperr"
)

type DTO struct {
	ID                string      `json:"id"`
	Name              string      `json:"name"`
	Description       string      `json:"description"`
	OwnerID           string      `json:"owner_id"`
	BotCount          int64       `json:"bot_count"`
	ConversationCount int64       `json:"conversation_count"`
	MemberCount       int64       `json:"member_count"`
	Members           []MemberDTO `json:"members,omitempty"`
	CreatedAt         string      `json:"created_at"`
	UpdatedAt         string      `json:"updated_at"`
}

type MemberDTO struct {
	ID     string `json:"id"`
	UserID string `json:"user_id"`
	Role   string `json:"role"`
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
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

// Resolve returns the requested workspace, or the oldest one when id is empty.
func (s *Service) Resolve(ctx context.Context, id string) (*Workspace, error) {
	if strings.TrimSpace(id) == "" {
		return s.Default(ctx)
	}
	return s.Get(ctx, strings.TrimSpace(id))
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
		UpdatedAt:   w.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if bots != nil {
		dto.BotCount, _ = bots.CountByWorkspace(ctx, w.ID)
	}
	if conversations != nil {
		dto.ConversationCount, _ = conversations.CountByWorkspace(ctx, w.ID)
	}
	dto.MemberCount, _ = s.CountMembers(ctx, w.ID)
	return dto
}

func (s *Service) CountMembers(ctx context.Context, workspaceID string) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&Member{}).Where("workspace_id = ?", workspaceID).Count(&n).Error
	return n, err
}

func (s *Service) ListMembers(ctx context.Context, workspaceID string) ([]Member, error) {
	var items []Member
	if err := s.db.WithContext(ctx).Where("workspace_id = ?", workspaceID).Order("created_at asc").Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "list workspace members")
	}
	return items, nil
}

func (s *Service) EnsureOwnerMember(ctx context.Context, workspaceID, userID string) error {
	var n int64
	if err := s.db.WithContext(ctx).Model(&Member{}).Where("workspace_id = ? AND user_id = ?", workspaceID, userID).Count(&n).Error; err != nil {
		return apperr.Wrap(err, "count workspace member")
	}
	if n > 0 {
		return nil
	}
	member := &Member{ID: uuid.NewString(), WorkspaceID: workspaceID, UserID: userID, Role: "owner"}
	if err := s.db.WithContext(ctx).Create(member).Error; err != nil {
		return apperr.Wrap(err, "create workspace member")
	}
	return nil
}

type CreateInput struct {
	Name        string `json:"name" vd:"len($)>0"`
	Description string `json:"description"`
}

func (s *Service) Create(ctx context.Context, ownerID string, in CreateInput) (*Workspace, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, apperr.BadRequest("空间名称必填")
	}
	if len([]rune(name)) > 64 {
		return nil, apperr.BadRequest("空间名称不能超过 64 个字")
	}
	w := &Workspace{ID: uuid.NewString(), Name: name, Description: strings.TrimSpace(in.Description), OwnerID: ownerID}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(w).Error; err != nil {
			return err
		}
		member := &Member{ID: uuid.NewString(), WorkspaceID: w.ID, UserID: ownerID, Role: "owner"}
		return tx.Create(member).Error
	}); err != nil {
		return nil, apperr.Wrap(err, "create workspace")
	}
	return w, nil
}

type UpdateInput struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

func (s *Service) Update(ctx context.Context, id string, in UpdateInput) (*Workspace, error) {
	w, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return nil, apperr.BadRequest("空间名称不能为空")
		}
		if len([]rune(name)) > 64 {
			return nil, apperr.BadRequest("空间名称不能超过 64 个字")
		}
		w.Name = name
	}
	if in.Description != nil {
		w.Description = strings.TrimSpace(*in.Description)
	}
	if err := s.db.WithContext(ctx).Save(w).Error; err != nil {
		return nil, apperr.Wrap(err, "update workspace")
	}
	return w, nil
}

func (s *Service) Delete(ctx context.Context, id string) error {
	if _, err := s.Get(ctx, id); err != nil {
		return err
	}
	var n int64
	if err := s.db.WithContext(ctx).Model(&Workspace{}).Count(&n).Error; err != nil {
		return apperr.Wrap(err, "count workspaces")
	}
	if n <= 1 {
		return apperr.BadRequest("至少保留一个工作空间")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var convIDs []string
		if err := tx.Table("ai_conversation").Where("workspace_id = ?", id).Pluck("id", &convIDs).Error; err != nil {
			return err
		}
		if len(convIDs) > 0 {
			var msgIDs []string
			if err := tx.Table("ai_message").Where("conversation_id IN ?", convIDs).Pluck("id", &msgIDs).Error; err != nil {
				return err
			}
			if len(msgIDs) > 0 {
				if err := tx.Table("ai_message_part").Where("message_id IN ?", msgIDs).Delete(nil).Error; err != nil {
					return err
				}
			}
			if err := tx.Table("ai_message").Where("conversation_id IN ?", convIDs).Delete(nil).Error; err != nil {
				return err
			}
			if err := tx.Table("ai_conversation").Where("workspace_id = ?", id).Delete(nil).Error; err != nil {
				return err
			}
		}
		if err := tx.Unscoped().Table("ai_bot").Where("workspace_id = ?", id).Delete(nil).Error; err != nil {
			return err
		}
		if err := tx.Table("ai_model_config").Where("workspace_id = ?", id).Delete(nil).Error; err != nil {
			return err
		}
		if err := tx.Where("workspace_id = ?", id).Delete(&Member{}).Error; err != nil {
			return err
		}
		return tx.Delete(&Workspace{}, "id = ?", id).Error
	})
}
