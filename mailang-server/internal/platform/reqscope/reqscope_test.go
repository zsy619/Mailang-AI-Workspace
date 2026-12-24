package reqscope

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// 解析器必须**惰性**：构造时不执行 fn。
//
// 为什么重要：如果中间件在进入时就查库，
// 那么不需要身份的端点也会付出一次查询。
func TestResolverIsLazy(t *testing.T) {
	calls := 0
	r := NewResolver(func(ctx context.Context) (any, error) {
		calls++
		return "u1", nil
	})
	if calls != 0 {
		t.Fatalf("resolver executed %d times at construction, want 0", calls)
	}
	if _, ok := r.Value(context.Background()); !ok {
		t.Fatal("expected a value")
	}
	if calls != 1 {
		t.Fatalf("resolver executed %d times, want 1", calls)
	}
}

// 同一个请求内多次调用只查一次。
func TestResolverMemoizes(t *testing.T) {
	calls := 0
	r := NewResolver(func(ctx context.Context) (any, error) {
		calls++
		return "u1", nil
	})
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		v, ok := r.Value(ctx)
		if !ok || v != "u1" {
			t.Fatalf("call %d: got (%v, %v)", i, v, ok)
		}
	}
	if calls != 1 {
		t.Fatalf("resolver executed %d times, want 1", calls)
	}
}

// 并发调用只执行一次 fn（sync.Once 保证）。
func TestResolverIsConcurrencySafe(t *testing.T) {
	calls := 0
	var mu sync.Mutex
	r := NewResolver(func(ctx context.Context) (any, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return "u1", nil
	})
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.Value(ctx)
		}()
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("resolver executed %d times, want 1", calls)
	}
}

// 解析失败会被记住：同一个请求内不再重试。
func TestResolverCachesError(t *testing.T) {
	calls := 0
	wantErr := errors.New("boom")
	r := NewResolver(func(ctx context.Context) (any, error) {
		calls++
		return nil, wantErr
	})
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, ok := r.Value(ctx); ok {
			t.Fatalf("call %d: expected failure", i)
		}
	}
	if calls != 1 {
		t.Fatalf("resolver executed %d times, want 1 (error must be cached)", calls)
	}
}

// 零值 Resolver 不能 panic。
func TestNilResolverIsSafe(t *testing.T) {
	var r *Resolver
	if _, ok := r.Value(context.Background()); ok {
		t.Fatal("nil resolver must not yield a value")
	}
	empty := &Resolver{}
	if _, ok := empty.Value(context.Background()); ok {
		t.Fatal("resolver without fn must not yield a value")
	}
}

// Lookup 的类型断言失败时返回 false，而不是 panic。
func TestLookupRejectsWrongType(t *testing.T) {
	ctx := WithResolver(context.Background(), NewResolver(func(ctx context.Context) (any, error) {
		return "not-an-identity", nil
	}))
	if _, ok := Lookup[Identity](ctx); ok {
		t.Fatal("Lookup must reject a payload of the wrong type")
	}
	ident, ok := IdentityOf(ctx)
	if ok || ident.UserID != "" {
		t.Fatal("IdentityOf must fail on a wrong payload type")
	}
}

// IdentityOf 能读出 UserID 与整行 User。
func TestIdentityOf(t *testing.T) {
	type user struct{ ID string }
	u := &user{ID: "u1"}
	ctx := WithResolver(context.Background(), NewResolver(func(ctx context.Context) (any, error) {
		return Identity{UserID: "u1", User: u}, nil
	}))
	ident, ok := IdentityOf(ctx)
	if !ok {
		t.Fatal("expected identity")
	}
	if ident.UserID != "u1" {
		t.Fatalf("UserID = %q", ident.UserID)
	}
	if ident.User != u {
		t.Fatal("User payload was not preserved")
	}
}

// 没有解析器时 IdentityOf 返回 false（调用方自己回落）。
func TestIdentityOfWithoutResolver(t *testing.T) {
	if _, ok := IdentityOf(context.Background()); ok {
		t.Fatal("expected no identity without a resolver")
	}
}
