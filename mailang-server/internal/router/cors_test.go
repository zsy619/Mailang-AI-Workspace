package router

import (
	"context"
	"net/http"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	hertzconfig "github.com/cloudwego/hertz/pkg/common/config"
	"github.com/cloudwego/hertz/pkg/protocol"
	"github.com/cloudwego/hertz/pkg/route"

	"github.com/mailang/mailang-server/internal/config"
)

// serve 用 Hertz 自己的 engine + RequestContext 发一次请求。
// 不用 httptest：Hertz 的 ServeHTTP 签名是 (context.Context, *app.RequestContext)。
func serve(t *testing.T, cfg *config.Config, token, method, path, origin string) *app.RequestContext {
	t.Helper()

	engine := route.NewEngine(hertzconfig.NewOptions(nil))
	if cfg != nil {
		engine.Use(cors(cfg))
	}
	if token != "" {
		engine.Use(bearerAuth(token))
	}
	engine.GET("/ping", func(_ context.Context, c *app.RequestContext) {
		c.String(http.StatusOK, "pong")
	})
	engine.GET("/secret", func(_ context.Context, c *app.RequestContext) {
		c.String(http.StatusOK, "ok")
	})

	ctx := engine.NewContext()
	req := protocol.NewRequest(method, path, nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	req.CopyTo(&ctx.Request)
	engine.ServeHTTP(context.Background(), ctx)
	return ctx
}

// 反射任意 Origin 同时开启凭据是典型的 CSRF 面。
// 未配置白名单（开发模式）时允许跨域，但绝不能发 Allow-Credentials。
func TestCORSWithoutAllowlistNeverSendsCredentials(t *testing.T) {
	ctx := serve(t, &config.Config{Env: "dev"}, "", http.MethodGet, "/ping", "https://evil.example")

	if got := string(ctx.Response.Header.Peek("Access-Control-Allow-Origin")); got != "*" {
		t.Fatalf("dev mode should allow any origin with *, got %q", got)
	}
	if got := string(ctx.Response.Header.Peek("Access-Control-Allow-Credentials")); got != "" {
		t.Fatalf("credentials must not be granted without an allowlist, got %q", got)
	}
}

func TestCORSWithAllowlistOnlyEchoesWhitelistedOrigin(t *testing.T) {
	cfg := &config.Config{Env: "prod", AllowedOrigins: []string{"https://mailang.example.com"}}

	allowed := serve(t, cfg, "", http.MethodGet, "/ping", "https://mailang.example.com")
	if got := string(allowed.Response.Header.Peek("Access-Control-Allow-Origin")); got != "https://mailang.example.com" {
		t.Fatalf("whitelisted origin should be echoed, got %q", got)
	}
	if got := string(allowed.Response.Header.Peek("Access-Control-Allow-Credentials")); got != "true" {
		t.Fatalf("whitelisted origin should get credentials, got %q", got)
	}

	denied := serve(t, cfg, "", http.MethodGet, "/ping", "https://evil.example")
	if got := string(denied.Response.Header.Peek("Access-Control-Allow-Origin")); got != "" {
		t.Fatalf("non-whitelisted origin must get no CORS header, got %q", got)
	}
	if got := string(denied.Response.Header.Peek("Access-Control-Allow-Credentials")); got != "" {
		t.Fatalf("non-whitelisted origin must not get credentials, got %q", got)
	}
}

func TestBearerAuthRejectsWrongToken(t *testing.T) {
	const token = "0123456789abcdef0123"

	cases := []struct {
		name   string
		header string
		want   int
	}{
		{"correct", "Bearer " + token, http.StatusOK},
		{"wrong", "Bearer 9999999999999999999", http.StatusUnauthorized},
		{"prefix only", "Bearer 0123456789abcdef012", http.StatusUnauthorized},
		{"no scheme", token, http.StatusUnauthorized},
		{"missing", "", http.StatusUnauthorized},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engine := route.NewEngine(hertzconfig.NewOptions(nil))
			engine.Use(bearerAuth(token))
			engine.GET("/secret", func(_ context.Context, c *app.RequestContext) {
				c.String(http.StatusOK, "ok")
			})

			ctx := engine.NewContext()
			req := protocol.NewRequest(http.MethodGet, "/secret", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			req.CopyTo(&ctx.Request)
			engine.ServeHTTP(context.Background(), ctx)

			if got := ctx.Response.StatusCode(); got != tc.want {
				t.Fatalf("status = %d, want %d", got, tc.want)
			}
		})
	}
}

// F-08：安全响应头必须在所有响应上出现，且不依赖 nginx。
func TestSecurityHeadersPresent(t *testing.T) {
	engine := route.NewEngine(hertzconfig.NewOptions(nil))
	engine.Use(securityHeaders())
	engine.GET("/ping", func(_ context.Context, c *app.RequestContext) {
		c.String(http.StatusOK, "pong")
	})

	ctx := engine.NewContext()
	req := protocol.NewRequest(http.MethodGet, "/ping", nil)
	req.CopyTo(&ctx.Request)
	engine.ServeHTTP(context.Background(), ctx)

	want := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "SAMEORIGIN",
		"Referrer-Policy":        "strict-origin-when-cross-origin",
	}
	for header, value := range want {
		if got := string(ctx.Response.Header.Peek(header)); got != value {
			t.Fatalf("%s = %q, want %q", header, got, value)
		}
	}
	if got := string(ctx.Response.Header.Peek("Permissions-Policy")); got == "" {
		t.Fatal("Permissions-Policy should be set")
	}
}
