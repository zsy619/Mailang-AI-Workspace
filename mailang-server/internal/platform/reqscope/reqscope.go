// Package reqscope 承载「本请求已经解析过的事实」。
//
// 它是一个**叶子包**（不依赖任何模块），因为三方都要用它：
//   - router（HTTP 中间件）：解析一次，写入
//   - identity：读用户 id
//   - workspace：读工作空间 id
//
// 为什么单独成包而不是放进 workspace：
// workspace 已经依赖 identity（handler 里用 identity.Service），
// 而 identity 也要读作用域 → 放进 workspace 会形成 import 循环。
//
// ## 设计约束
//
//   - 只缓存「身份」与「空间选择」，**不缓存成员资格校验结果**。
//     授权判定（requireMember 的 COUNT）每次请求仍要查库——
//     否则一个成员被移除后，他手里的并发请求仍会通过校验。
//   - Service 层不依赖 HTTP Context（AGENTS.md §7）：
//     这里只依赖标准库 context.Value，由 HTTP 中间件写入。
package reqscope

import (
	"context"
)

type key struct{}

// Scope 是本请求已解析的身份与空间。
type Scope struct {
	// UserID 是当前请求者。空串表示「还没解析」。
	UserID string
	// WorkspaceID 是本请求选中的工作空间。
	WorkspaceID string
	// HasWorkspace 区分「显式选了一个空间」与「还没解析」。
	HasWorkspace bool
}

// With 把作用域放进 context。
func With(ctx context.Context, s Scope) context.Context {
	return context.WithValue(ctx, key{}, s)
}

// From 读取本请求已解析的事实。
//
// 不存在时返回零值与 false —— 调用方据此决定是否要查库。
func From(ctx context.Context) (Scope, bool) {
	s, ok := ctx.Value(key{}).(Scope)
	return s, ok
}

// WithUserID 只写入用户 id（空间稍后解析）。
func WithUserID(ctx context.Context, userID string) context.Context {
	s, _ := From(ctx)
	s.UserID = userID
	return With(ctx, s)
}

// WithWorkspace 把已解析的工作空间 id 放进 context。
func WithWorkspace(ctx context.Context, workspaceID string) context.Context {
	s, _ := From(ctx)
	s.WorkspaceID = workspaceID
	s.HasWorkspace = true
	return With(ctx, s)
}

// CachedUserID 返回本请求已解析的用户 id。
//
// 第二个返回值是「是否真的解析过」——空串的 user id 不合法，
// 所以空串本身就代表没解析。
func CachedUserID(ctx context.Context) (string, bool) {
	s, ok := From(ctx)
	if !ok || s.UserID == "" {
		return "", false
	}
	return s.UserID, true
}

// CachedWorkspaceID 返回本请求已解析的工作空间 id。
func CachedWorkspaceID(ctx context.Context) (string, bool) {
	s, ok := From(ctx)
	if !ok || !s.HasWorkspace {
		return "", false
	}
	return s.WorkspaceID, true
}
