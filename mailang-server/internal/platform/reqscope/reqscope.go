// Package reqscope 承载「本请求已经解析过的事实」。
//
// 它是一个**叶子包**（不依赖任何模块），因为三方都要用它：
//   - router（HTTP 中间件）：装一次解析器
//   - identity：解析「当前用户是谁」
//   - workspace：读「当前用户是谁」
//
// ## 为什么是「惰性解析器」而不是「中间件直接查库」
//
// 如果中间件在进入时就把用户查出来写进 context，那么
// **每个请求都会多一次查询**——包括那些根本不关心身份的端点。
//
// 惰性解析器把这件事变成：
//   - 需要身份时才查库（首次调用时）
//   - 同一个请求内多次调用只查一次（解析器自己记忆）
//   - 不用身份的端点一次都不查
//
// 实测 /api/v1/session 原本要查两次身份
// （users.GetDTO 一次 + workspace.Current 一次），现在一次。
//
// ## 为什么载荷是 Identity 而不是 *identity.User
//
// workspace 模块**刻意不依赖 identity**（它只声明一个 UserResolver
// 接口）。若 reqscope 暴露 *identity.User，workspace 就得 import identity，
// 那条「不耦合」的边界就破了。
//
// 所以载荷是一个**叶子包自己定义的结构**：UserID 是字符串（谁都能读），
// User 放的是整行数据（只有 identity 会断言它）。
//
// ## 安全不变量（必须守住）
//
// 本包**只缓存「你是谁」**，不缓存「你能不能访问某个空间」。
// 成员资格校验（workspace 的 COUNT）每次请求仍要查库——
// 否则一个成员被移除后，他手里已经在飞的并发请求仍会通过校验。
package reqscope

import (
	"context"
	"sync"
)

// Identity 是本请求解析出的身份。
type Identity struct {
	// UserID 是当前请求者 id。空串表示「还没解析」。
	UserID string
	// User 是整行用户数据（identity 包会断言成 *identity.User）。
	// 其他模块不要用它——那会形成对 identity 的耦合。
	User any
}

// Resolver 惰性解析一个值，并记住结果。
//
// 零值不可用：用 NewResolver 构造。
type Resolver struct {
	once sync.Once
	fn   func(ctx context.Context) (any, error)
	val  any
	err  error
}

// NewResolver 造一个解析器。fn 在首次调用时执行。
func NewResolver(fn func(ctx context.Context) (any, error)) *Resolver {
	return &Resolver{fn: fn}
}

// Value 返回解析结果。
//
// 首次调用执行 fn；之后直接返回记忆的结果。
// fn 返回错误时，错误也会被记住（同一个请求内不再重试）。
func (r *Resolver) Value(ctx context.Context) (any, bool) {
	if r == nil {
		return nil, false
	}
	r.once.Do(func() {
		if r.fn == nil {
			r.err = errNoResolver
			return
		}
		r.val, r.err = r.fn(ctx)
	})
	if r.err != nil {
		return nil, false
	}
	return r.val, true
}

type resolverError string

func (e resolverError) Error() string { return string(e) }

const errNoResolver = resolverError("请求作用域解析器未接入")

type key struct{}

// WithResolver 把解析器放进 context。
func WithResolver(ctx context.Context, r *Resolver) context.Context {
	return context.WithValue(ctx, key{}, r)
}

// ResolverFrom 读取本请求的解析器。
//
// 不存在时返回 nil —— 调用方据此决定是否回落到自己的实现。
func ResolverFrom(ctx context.Context) *Resolver {
	r, _ := ctx.Value(key{}).(*Resolver)
	return r
}

// Lookup 取出本请求已解析的值，并断言成期望类型。
//
// 解析器不存在、解析失败、类型不符时都返回 false —— 调用方自己回落。
func Lookup[T any](ctx context.Context) (T, bool) {
	var zero T
	r := ResolverFrom(ctx)
	if r == nil {
		return zero, false
	}
	v, ok := r.Value(ctx)
	if !ok {
		return zero, false
	}
	typed, ok := v.(T)
	if !ok {
		return zero, false
	}
	return typed, true
}

// IdentityOf 取出本请求已解析的身份。
func IdentityOf(ctx context.Context) (Identity, bool) {
	return Lookup[Identity](ctx)
}
