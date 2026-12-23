// Package router wires transports to module handlers. Handlers stay thin: all
// business rules live in the module services.
package router

import (
	"context"
	"crypto/subtle"
	"fmt"
	"net/http"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
	"gorm.io/gorm"

	"github.com/mailang/mailang-server/internal/config"
	"github.com/mailang/mailang-server/internal/modules/bootstrap"
	"github.com/mailang/mailang-server/internal/modules/bot"
	"github.com/mailang/mailang-server/internal/modules/chat"
	"github.com/mailang/mailang-server/internal/modules/conversation"
	"github.com/mailang/mailang-server/internal/modules/gateway"
	"github.com/mailang/mailang-server/internal/modules/identity"
	"github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/modules/skill"
	"github.com/mailang/mailang-server/internal/modules/workspace"
	"github.com/mailang/mailang-server/internal/platform/security"
)

type Deps struct {
	Config   *config.Config
	DB       *gorm.DB
	Cipher   *security.Cipher
	Registry *gateway.Registry
}

func New(deps Deps) *server.Hertz {
	h := server.Default(
		server.WithHostPorts(deps.Config.HTTPAddr),
		// 请求体上限 1MB：没有它，一条超大消息就能把内存与数据库拖死。
		server.WithMaxRequestBodySize(1<<20),
	)

	h.Use(cors(deps.Config))
	h.Use(securityHeaders())

	h.GET("/healthz", func(ctx context.Context, c *app.RequestContext) {
		c.JSON(http.StatusOK, map[string]any{
			"app":     "mailang",
			"status":  "ok",
			"version": "0.1.0",
			"driver":  deps.Config.DBDriver,
		})
	})

	// ---- services (dependency graph, explicit and acyclic) ----
	identitySvc := identity.NewService(deps.DB)
	wsSvc := workspace.NewService(deps.DB)
	modelSvc := models.NewService(deps.DB, deps.Cipher)
	botSvc := bot.NewService(deps.DB, modelSvc, nil) // conversation counter wired below
	convSvc := conversation.NewService(deps.DB, botSvc)
	botSvc = bot.NewService(deps.DB, modelSvc, convSvc) // second pass: now with the counter
	skillSvc := skill.NewService(deps.DB)
	chatSvc := chat.NewService(convSvc, botSvc, modelSvc, wsSvc, deps.Registry)
	// 取消必须能跨实例路由：run 落库后，任一实例都能写取消标记。
	chatSvc.SetRunStore(chat.NewGormRunStore(deps.DB))

	api := h.Group("/api/v1")
	// F-04 限流：生成接口单独一档（直接消耗供应商额度，最贵）。
	// 用 MAILANG_RATE_LIMIT=off 可在压测或基准测试时关闭。
	if !strings.EqualFold(deps.Config.RateLimit, "off") {
		general, generation := newLimiters()
		api.Use(rateLimit(general, generation))
	}

	// dev 模式同样强制鉴权（未显式配置时回落到固定开发令牌），
	// 避免本机服务暴露到局域网后变成全量开放接口。
	if token := deps.Config.EffectiveToken(); deps.Config.RequireAuth() && token != "" {
		api.Use(bearerAuth(token))
	}

	identity.NewHandler(identitySvc).Register(api)
	workspace.NewHandler(wsSvc, identitySvc, botSvc, convSvc, modelSvc).Register(api)
	models.NewHandler(modelSvc, wsSvc, func(ctx context.Context, r *models.Resolved) error {
		return pingProvider(ctx, deps.Registry, r)
	}).Register(api)
	bot.NewHandler(botSvc, wsSvc, identitySvc).Register(api)
	conversation.NewHandler(convSvc, wsSvc, identitySvc).Register(api)
	skill.NewHandler(skillSvc).Register(api)
	chat.NewHandler(chatSvc, wsSvc).Register(api)
	bootstrap.NewHandler(&bootstrap.Deps{
		Users:      identitySvc,
		Workspaces: wsSvc,
		Bots:       botSvc,
		Convs:      convSvc,
		Configs:    modelSvc,
		Skills:     skillSvc,
		Version:    "0.1.0",
	}).Register(api)

	return h
}

// pingProvider is the connectivity test: one tiny completion through the same
// gateway every chat run uses.
func pingProvider(ctx context.Context, reg *gateway.Registry, r *models.Resolved) error {
	if models.NormalizeCategory(r.Category) != models.CategoryChat {
		return pingMediaProvider(ctx, r)
	}
	p, err := reg.Get(r.Protocol)
	if err != nil {
		return err
	}
	_, _, err = p.Chat(ctx, gateway.ProviderConfig{
		BaseURL:     r.BaseURL,
		APIKey:      r.APIKey,
		ModelCode:   r.ModelCode,
		Temperature: 0,
		MaxTokens:   16,
	}, &gateway.ChatRequest{
		Messages: []gateway.Message{{Role: "user", Content: "ping"}},
	})
	return err
}

func pingMediaProvider(ctx context.Context, r *models.Resolved) error {
	if r.Protocol == "mock" {
		return nil
	}
	if strings.TrimSpace(r.APIKey) == "" {
		return fmt.Errorf("尚未配置 API Key")
	}
	base := strings.TrimRight(r.BaseURL, "/")
	if base == "" {
		return fmt.Errorf("缺少 Base URL")
	}
	url := base + "/models"
	if r.Protocol == "anthropic" && !strings.HasSuffix(base, "/v1") {
		url = base + "/v1/models"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if r.Protocol == "anthropic" {
		req.Header.Set("x-api-key", r.APIKey)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+r.APIKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("供应商返回 %d", resp.StatusCode)
	}
	return nil
}

func cors(cfg *config.Config) app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		origin := string(c.GetHeader("Origin"))
		restricted := len(cfg.AllowedOrigins) > 0
		allowed := origin != "" && cfg.OriginAllowed(origin)

		switch {
		case restricted && allowed:
			c.Response.Header.Set("Access-Control-Allow-Origin", origin)
			c.Response.Header.Set("Vary", "Origin")
			// 凭据只对显式白名单内的来源开放。
			c.Response.Header.Set("Access-Control-Allow-Credentials", "true")
		case restricted:
			// 来源不在白名单：不发任何 CORS 头，由浏览器同源策略拦截。
		case origin != "":
			// 开发模式（未配白名单）：允许跨域，但绝不发凭据——
			// 反射 Origin + 凭据是典型的 CSRF 面，且此时没有实际收益。
			c.Response.Header.Set("Access-Control-Allow-Origin", "*")
			c.Response.Header.Set("Vary", "Origin")
		}

		// 只有白名单内的来源才可能真正发起跨域请求，因此 Methods/Headers 也只对它有意义。
		if restricted && !allowed {
			// 不发任何 CORS 头，由浏览器同源策略拦截。
			if string(c.Method()) == http.MethodOptions {
				c.AbortWithStatus(http.StatusForbidden)
				return
			}
			c.Next(ctx)
			return
		}

		c.Response.Header.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		c.Response.Header.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Accept, X-Workspace-Id")
		c.Response.Header.Set("Access-Control-Max-Age", "86400")
		if string(c.Method()) == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next(ctx)
	}
}

// securityHeaders 给所有响应补齐基础安全头（F-08）。
//
// 放在后端而不是只放在 nginx：开发态（Vite 直连）与任何自建反代都能拿到这些头，
// 不依赖部署拓扑。nginx 侧对静态资源另有配置，API 路径不再重复添加以免出现双头。
func securityHeaders() app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		// 注意：不能写 h := c.Response.Header —— ResponseHeader 是值类型，
		// 那样 Set 会写到副本上，响应里一个头都不会出现（已由测试柱住）。
		c.Response.Header.Set("X-Content-Type-Options", "nosniff")
		c.Response.Header.Set("X-Frame-Options", "SAMEORIGIN")
		c.Response.Header.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Response.Header.Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		c.Next(ctx)
	}
}

// bearerAuth 校验 Authorization: Bearer <token>。
// 常量时间比较，避免按字节泄露 token 前缀。
func bearerAuth(token string) app.HandlerFunc {
	want := []byte(token)
	return func(ctx context.Context, c *app.RequestContext) {
		header := string(c.GetHeader("Authorization"))
		got := strings.TrimPrefix(header, "Bearer ")
		if !strings.HasPrefix(header, "Bearer ") || subtle.ConstantTimeCompare([]byte(got), want) != 1 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, map[string]any{
				"code": 40101, "message": "unauthorized", "data": nil,
			})
			return
		}
		c.Next(ctx)
	}
}
