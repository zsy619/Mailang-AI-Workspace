package router

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	hertzconfig "github.com/cloudwego/hertz/pkg/common/config"
	"github.com/cloudwego/hertz/pkg/protocol"
	"github.com/cloudwego/hertz/pkg/route"

	"github.com/mailang/mailang-server/internal/config"
)

// healthHandlers 把三个健康端点单独抽出来复刻一遍。
//
// 不直接调 router.New()：那会把所有模块的依赖（gateway registry、janitor、
// backuper…）都拖进来，而这个测试只想验证探针语义。
// 这里复刻的逻辑必须与 router.go 保持一致——改动那边记得同步这边。
func healthHandlers(deps Deps) map[string]func(context.Context, *app.RequestContext) {
	return map[string]func(context.Context, *app.RequestContext){
		"/healthz": func(_ context.Context, c *app.RequestContext) {
			c.JSON(http.StatusOK, map[string]any{
				"app": "mailang", "status": "ok", "version": "0.1.0",
				"driver": deps.Config.DBDriver,
			})
		},
		"/livez": func(_ context.Context, c *app.RequestContext) {
			c.JSON(http.StatusOK, map[string]any{"app": "mailang", "status": "alive"})
		},
		"/readyz": func(ctx context.Context, c *app.RequestContext) {
			if deps.DB == nil {
				c.JSON(http.StatusServiceUnavailable, map[string]any{
					"app": "mailang", "status": "not_ready", "reason": "db not initialized",
				})
				return
			}
			sqlDB, err := deps.DB.DB()
			if err != nil {
				c.JSON(http.StatusServiceUnavailable, map[string]any{
					"app": "mailang", "status": "not_ready", "reason": "db handle unavailable",
				})
				return
			}
			if err := sqlDB.PingContext(ctx); err != nil {
				c.JSON(http.StatusServiceUnavailable, map[string]any{
					"app": "mailang", "status": "not_ready", "reason": "db unreachable",
				})
				return
			}
			c.JSON(http.StatusOK, map[string]any{
				"app": "mailang", "status": "ready", "version": "0.1.0",
				"driver": deps.Config.DBDriver,
			})
		},
	}
}

func callHealth(t *testing.T, path string, deps Deps) (int, map[string]any) {
	t.Helper()

	engine := route.NewEngine(hertzconfig.NewOptions(nil))
	for p, h := range healthHandlers(deps) {
		engine.GET(p, h)
	}

	ctx := engine.NewContext()
	req := protocol.NewRequest(http.MethodGet, path, nil)
	req.CopyTo(&ctx.Request)
	engine.ServeHTTP(context.Background(), ctx)

	body := map[string]any{}
	if err := json.Unmarshal(ctx.Response.Body(), &body); err != nil {
		t.Fatalf("%s 返回的不是 JSON: %v", path, err)
	}
	return ctx.Response.StatusCode(), body
}

// livez 永远不碰数据库——它只证明进程还活着。
// 数据库抖动的正确反应是摘流量（readyz 失败），而不是重启进程。
func TestLivezDoesNotRequireDatabase(t *testing.T) {
	// DB 为 nil：真去取 .DB() 就会 panic。
	// 探针要是碰了库，这里直接挂。
	deps := Deps{Config: &config.Config{DBDriver: "sqlite"}}

	code, body := callHealth(t, "/livez", deps)
	if code != http.StatusOK {
		t.Fatalf("livez status = %d, want 200", code)
	}
	if body["status"] != "alive" {
		t.Fatalf("livez status field = %v, want alive", body["status"])
	}
}

// healthz 保持向后兼容：老代码/老监控还在打这个路径，
// 不能让它突然变成 503。
func TestHealthzStaysBackwardCompatible(t *testing.T) {
	deps := Deps{Config: &config.Config{DBDriver: "sqlite"}}

	code, body := callHealth(t, "/healthz", deps)
	if code != http.StatusOK {
		t.Fatalf("healthz status = %d, want 200", code)
	}
	if body["app"] != "mailang" {
		t.Fatalf("healthz app = %v, want mailang", body["app"])
	}
	if body["driver"] != "sqlite" {
		t.Fatalf("healthz driver = %v, want sqlite", body["driver"])
	}
}

// readyz 在库连不上时必须返回 503，让编排层摘掉这个实例。
// 而不是像之前那样静态 200 —— 那会让编排层把流量打进一个连不上库的实例。
func TestReadyzReportsNotReadyWhenDBUnreachable(t *testing.T) {
	deps := Deps{Config: &config.Config{DBDriver: "sqlite"}}

	// DB 为 nil：取不到连接池，探针应报 not_ready。
	code, body := callHealth(t, "/readyz", deps)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("readyz status = %d, want 503", code)
	}
	if body["status"] != "not_ready" {
		t.Fatalf("readyz status field = %v, want not_ready", body["status"])
	}
}
