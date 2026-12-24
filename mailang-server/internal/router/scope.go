package router

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"

	"github.com/mailang/mailang-server/internal/modules/identity"
	"github.com/mailang/mailang-server/internal/platform/reqscope"
)

// requestScope 把「当前请求者是谁」解析一次，写进 context。
//
// 为什么需要：每个受保护请求都要知道当前用户，而解析要查库
// （sys_user → sys_workspace_member → sys_workspace）。
// 实测 /api/v1/session 的 8 条 SQL 里有 4 条是这套解析，
// 且**同一个请求内算了两遍**（users.GetDTO 一次 + workspace.Current 一次）。
// /api/v1/bootstrap 同样算两遍。
//
// 身份对单个请求是恒定的，解析一次就够。
//
// ## 安全不变量（必须守住）
//
// 本中间件**只缓存身份**，不缓存成员资格校验结果。
// 校验（workspace.Service.requireMember 的 COUNT）每次请求仍然查库——
// 否则一个成员被移除后，他手里已经在飞的并发请求仍会通过校验。
// 缓存的是「你是谁」，不是「你能不能访问这个空间」。
//
// ## 失败处理
//
// 身份解析失败时**不**中止请求：把问题留给真正需要身份的 handler
// 去报（它们返回 401/403）。中间件强行中止会让不需要身份的端点
// 也一起挂掉。
func requestScope(users *identity.Service) app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		if users == nil {
			c.Next(ctx)
			return
		}
		userID, err := users.CurrentUserID(ctx)
		if err != nil {
			// 不写作用域：下游按「没解析出身份」处理。
			c.Next(ctx)
			return
		}
		c.Next(reqscope.WithUserID(ctx, userID))
	}
}
