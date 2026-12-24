package identity

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/mailang/mailang-server/internal/platform/dbhelper"
	"github.com/mailang/mailang-server/internal/platform/reqscope"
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
//
// 若本请求已经解析过身份（HTTP 中间件写入），直接复用——
// 身份对单个请求是恒定的，重复解析只是浪费一次查询。
//
// 注意：中间件的解析器装的就是**整行 User**，
// 所以这里命中缓存时**零查询**，而不是「查 id 再查行」两次。
func (s *Service) DefaultUser(ctx context.Context) (*User, error) {
	// 本请求已经解析过身份就直接复用。
	if ident, ok := reqscope.IdentityOf(ctx); ok {
		if u, ok := ident.User.(*User); ok && u != nil {
			return u, nil
		}
	}
	return s.LookupUser(ctx)
}

// LookupUser 直接查库取当前用户，**不看请求作用域**。
//
// 它存在的唯一原因是避免**递归**：
// 请求作用域里的解析器要查库，它的实现必须绕开 DefaultUser
// （DefaultUser 会回头问作用域 → 解析器 → 自己 → 死锁）。
//
// 所以分工是：
//   - LookupUser：只查库，永不查作用域（解析器用它）
//   - DefaultUser：先问作用域，再回落查库（业务代码用它）
func (s *Service) LookupUser(ctx context.Context) (*User, error) {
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

// CurrentUserID 返回当前请求者的用户 id。
//
// P0 是单用户模型：所有请求都由同一个用户发起（全局共享令牌）。
// 将来接入多用户时，只需把 ctx 里携带的用户解析出来，
// 本模块的调用方（各 handler）不需要任何改动。
func (s *Service) CurrentUserID(ctx context.Context) (string, error) {
	u, err := s.DefaultUser(ctx)
	if err != nil {
		return "", err
	}
	return u.ID, nil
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
	// 旧状态快照：算「哪些列真的变了」时要用。
	before := *u
	if in.Nickname != nil {
		u.Nickname = *in.Nickname
	}
	if in.Avatar != nil {
		u.Avatar = *in.Avatar
	}
	if in.Locale != nil {
		u.Locale = *in.Locale
	}
	// 只写真正要改的列，不用 Save(整行)。
	//
	// 单用户模型下并发风险低，但整行写回会把 username / email 等
	// 从别处读来的陈旧值也写一遍——将来接多用户时这就是坑。
	changed, err := dbhelper.ChangedColumns(s.db, &User{}, before, u)
	if err != nil {
		return UserDTO{}, apperr.Wrap(err, "compute changed columns")
	}
	if len(changed) > 0 {
		if err := s.db.WithContext(ctx).Model(&User{}).Where("id = ?", u.ID).
			Updates(changed).Error; err != nil {
			return UserDTO{}, apperr.Wrap(err, "update user")
		}
	}
	if err := s.db.WithContext(ctx).First(u, "id = ?", u.ID).Error; err != nil {
		return UserDTO{}, apperr.Wrap(err, "reload user")
	}
	return toDTO(u), nil
}
