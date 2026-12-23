package identity

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/mailang/mailang-server/pkg/apperr"
)

type UserDTO struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	Nickname  string `json:"nickname"`
	Email     string `json:"email"`
	Avatar    string `json:"avatar"`
	Locale    string `json:"locale"`
	CreatedAt string `json:"created_at"`
}

func toDTO(u *User) UserDTO {
	return UserDTO{
		ID:        u.ID,
		Username:  u.Username,
		Nickname:  u.Nickname,
		Email:     u.Email,
		Avatar:    u.Avatar,
		Locale:    u.Locale,
		CreatedAt: u.CreatedAt.UTC().Format(time.RFC3339),
	}
}

type Service struct {
	db *gorm.DB
}

func NewService(db *gorm.DB) *Service { return &Service{db: db} }

// DefaultUser returns the single workspace owner, creating nothing: seeding
// guarantees it exists on first boot.
func (s *Service) DefaultUser(ctx context.Context) (*User, error) {
	var u User
	err := s.db.WithContext(ctx).Order("created_at asc").First(&u).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, apperr.NotFound("user not found")
		}
		return nil, apperr.Wrap(err, "load user")
	}
	return &u, nil
}

func (s *Service) GetDTO(ctx context.Context) (UserDTO, error) {
	u, err := s.DefaultUser(ctx)
	if err != nil {
		return UserDTO{}, err
	}
	return toDTO(u), nil
}

func (s *Service) GetByID(ctx context.Context, id string) (*User, error) {
	var u User
	if err := s.db.WithContext(ctx).First(&u, "id = ?", id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, apperr.NotFound("user not found")
		}
		return nil, apperr.Wrap(err, "load user")
	}
	return &u, nil
}

type UpdateUserInput struct {
	Nickname *string `json:"nickname"`
	Avatar   *string `json:"avatar"`
	Locale   *string `json:"locale"`
}

func (s *Service) Update(ctx context.Context, in UpdateUserInput) (UserDTO, error) {
	u, err := s.DefaultUser(ctx)
	if err != nil {
		return UserDTO{}, err
	}
	if in.Nickname != nil {
		u.Nickname = *in.Nickname
	}
	if in.Avatar != nil {
		u.Avatar = *in.Avatar
	}
	if in.Locale != nil {
		u.Locale = *in.Locale
	}
	if err := s.db.WithContext(ctx).Save(u).Error; err != nil {
		return UserDTO{}, apperr.Wrap(err, "update user")
	}
	return toDTO(u), nil
}
