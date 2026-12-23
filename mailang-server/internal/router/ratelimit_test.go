package router

import (
	"context"
	"net/http"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	hertzconfig "github.com/cloudwego/hertz/pkg/common/config"
	"github.com/cloudwego/hertz/pkg/protocol"
	"github.com/cloudwego/hertz/pkg/route"

	"github.com/mailang/mailang-server/internal/platform/ratelimit"
)

// F-04：生成接口必须比普通接口更严，因为它直接消耗供应商额度。
func TestRateLimitSeparatesGenerationFromGeneral(t *testing.T) {
	general, generation := newLimiters()

	engine := route.NewEngine(hertzconfig.NewOptions(nil))
	engine.Use(rateLimit(general, generation))
	engine.GET("/api/v1/bots", func(_ context.Context, c *app.RequestContext) {
		c.String(http.StatusOK, "ok")
	})
	engine.POST("/api/v1/conversations/x/messages/stream", func(_ context.Context, c *app.RequestContext) {
		c.String(http.StatusOK, "ok")
	})

	call := func(method, path string) int {
		ctx := engine.NewContext()
		req := protocol.NewRequest(method, path, nil)
		req.Header.Set("X-Forwarded-For", "203.0.113.9")
		req.CopyTo(&ctx.Request)
		engine.ServeHTTP(context.Background(), ctx)
		return ctx.Response.StatusCode()
	}

	// 普通接口突发 40：前 40 次应放行
	for i := 0; i < 40; i++ {
		if got := call(http.MethodGet, "/api/v1/bots"); got != http.StatusOK {
			t.Fatalf("request %d on general endpoint = %d", i+1, got)
		}
	}
	if got := call(http.MethodGet, "/api/v1/bots"); got != http.StatusTooManyRequests {
		t.Fatalf("general endpoint should throttle after burst, got %d", got)
	}

	// 生成接口突发 8：第 9 次应被限
	for i := 0; i < 8; i++ {
		if got := call(http.MethodPost, "/api/v1/conversations/x/messages/stream"); got != http.StatusOK {
			t.Fatalf("generation request %d = %d", i+1, got)
		}
	}
	if got := call(http.MethodPost, "/api/v1/conversations/x/messages/stream"); got != http.StatusTooManyRequests {
		t.Fatalf("generation endpoint should throttle after burst of 8, got %d", got)
	}
}

func TestRateLimitReturnsRetryAfter(t *testing.T) {
	general := ratelimit.New(1, 60)
	generation := ratelimit.New(1, 60)

	engine := route.NewEngine(hertzconfig.NewOptions(nil))
	engine.Use(rateLimit(general, generation))
	engine.GET("/api/v1/bots", func(_ context.Context, c *app.RequestContext) {
		c.String(http.StatusOK, "ok")
	})

	call := func() *app.RequestContext {
		ctx := engine.NewContext()
		req := protocol.NewRequest(http.MethodGet, "/api/v1/bots", nil)
		req.Header.Set("X-Forwarded-For", "198.51.100.7")
		req.CopyTo(&ctx.Request)
		engine.ServeHTTP(context.Background(), ctx)
		return ctx
	}

	if got := call().Response.StatusCode(); got != http.StatusOK {
		t.Fatalf("first request = %d", got)
	}

	blocked := call()
	if got := blocked.Response.StatusCode(); got != http.StatusTooManyRequests {
		t.Fatalf("second request = %d, want 429", got)
	}
	if got := string(blocked.Response.Header.Peek("Retry-After")); got == "" || got == "0" {
		t.Fatalf("429 must include a usable Retry-After, got %q", got)
	}

	// 不同客户端不受影响
	other := engine.NewContext()
	req := protocol.NewRequest(http.MethodGet, "/api/v1/bots", nil)
	req.Header.Set("X-Forwarded-For", "198.51.100.8")
	req.CopyTo(&other.Request)
	engine.ServeHTTP(context.Background(), other)
	if got := other.Response.StatusCode(); got != http.StatusOK {
		t.Fatalf("a different client should not be throttled, got %d", got)
	}
}

func TestClientKeyUsesForwardedFor(t *testing.T) {
	engine := route.NewEngine(hertzconfig.NewOptions(nil))
	engine.GET("/k", func(_ context.Context, c *app.RequestContext) {
		c.String(http.StatusOK, clientKey(c))
	})

	ctx := engine.NewContext()
	req := protocol.NewRequest(http.MethodGet, "/k", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.5, 10.0.0.1")
	req.CopyTo(&ctx.Request)
	engine.ServeHTTP(context.Background(), ctx)

	if got := string(ctx.Response.Body()); got != "203.0.113.5" {
		t.Fatalf("client key = %q, want the first hop of X-Forwarded-For", got)
	}
}
