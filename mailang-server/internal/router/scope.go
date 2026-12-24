package router

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"

	"github.com/mailang/mailang-server/internal/modules/identity"
	"github.com/mailang/mailang-server/internal/platform/reqscope"
)

// requestScope 给每个请求装一个**惰性**身份解析器。
//
// 为什么是惰性的：如果中间件在进入时就查库，
// 那么**每个请求都会多一次查询**——包括那些根本不关心身份的端点。
// 惰性解析器把这件事变成：
//   - 需要身份时才查库
//   - 同一个请求内多次调用只查一次
//   - 不用身份的端点一次都不查
//
// 实测 /api/v1/session 原本要查两次身份
// （users.GetDTO 一次 + workspace.Current 一次），现在一次。
//
// 载荷装的是**整行 User**：这样 identity 的 DefaultUser 与
// workspace 的 CurrentUserID 都能零查询命中，
// 而不是「先查 id、再查行」两次。
//
// ## 安全不变量（必须守住）
//
// 这里**只缓存身份**，不缓存成员资格校验结果。
// 校验（workspace.Service.requireMember 的 COUNT）每次请求仍要查库——
// 否则一个成员被移除后，他手里已经在飞的并发请求仍会通过校验。
// 缓存的是「你是谁」，不是「你能不能访问这个空间」。
func requestScope(users *identity.Service) app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		if users == nil {
			c.Next(ctx)
			return
		}
		resolver := reqscope.NewResolver(func(ctx context.Context) (any, error) {
			// 用 LookupUser（只查库）而不是 CurrentUser：
			// CurrentUser 会回头问作用域 → 解析器 → 自己 → 死锁。
			u, err := users.LookupUser(ctx)
			if err != nil {
				return nil, err
			}
			return reqscope.Identity{UserID: u.ID, User: u}, nil
		})
		c.Next(reqscope.WithResolver(ctx, resolver))
	}
}
