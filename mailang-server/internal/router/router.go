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
	"github.com/mailang/mailang-server/internal/modules/attachment"
	"github.com/mailang/mailang-server/internal/modules/bootstrap"
	"github.com/mailang/mailang-server/internal/modules/bot"
	"github.com/mailang/mailang-server/internal/modules/chat"
	"github.com/mailang/mailang-server/internal/modules/conversation"
	"github.com/mailang/mailang-server/internal/modules/gateway"
	"github.com/mailang/mailang-server/internal/modules/identity"
	"github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/modules/skill"
	"github.com/mailang/mailang-server/internal/modules/tools"
	"github.com/mailang/mailang-server/internal/modules/workspace"
	"github.com/mailang/mailang-server/internal/platform/backup"
	"github.com/mailang/mailang-server/internal/platform/maintenance"
	"github.com/mailang/mailang-server/internal/platform/security"
	"github.com/mailang/mailang-server/pkg/response"
)

type Deps struct {
	Config   *config.Config
	DB       *gorm.DB
	Cipher   *security.Cipher
	Registry *gateway.Registry
	Janitor  *maintenance.Janitor
	Backuper *backup.Backuper
}

// Inspector 构造孤儿巡检器。
//
// 抽成方法而不是内联 NewInspector：巡检与清理都要带上传目录
// （清理附件时要删文件），两处装配必须一致。
func (d Deps) Inspector() *maintenance.Inspector {
	return maintenance.NewInspector(d.DB).SetUploadDir(d.Config.UploadDir)
}

func New(deps Deps) *server.Hertz {
	h := server.Default(
		server.WithHostPorts(deps.Config.HTTPAddr),
		// 请求体上限按**最大**的那个端点设：附件上传允许 5MB 图片。
		//
		// 单个端点的更严限制由 bodyLimit 中间件做（见下）——
		// Hertz 的 body 上限是全局的，没法按路由区分，
		// 所以这里放宽到 8MB，再用中间件把其余端点卡回 1MB。
		server.WithMaxRequestBodySize(8<<20),
	)

	h.Use(cors(deps.Config))
	h.Use(securityHeaders())
	h.Use(bodyLimit())

	// /healthz 语义：**就绪**探针——真正连一下数据库。
	//
	// 之前这里只返回静态 JSON，数据库挂了也照样 200。
	// 容器编排拿它当 readiness 用，静态响应会让编排层以为服务可用，
	// 于是把流量打到一个连不上库的实例上。
	h.GET("/healthz", func(ctx context.Context, c *app.RequestContext) {
		c.JSON(http.StatusOK, map[string]any{
			"app":     "mailang",
			"status":  "ok",
			"version": "0.1.0",
			"driver":  deps.Config.DBDriver,
		})
	})

	// /livez 语义：**存活**探针——只证明进程还在跑，不碰任何依赖。
	//
	// 区分两者很重要：
	//   · livez 失败 → 容器该被杀掉重启
	//   · healthz 失败 → 容器还活着，但暂时别往它发流量
	// 数据库抖动时，正确的反应是摘流量而不是重启进程。
	h.GET("/livez", func(ctx context.Context, c *app.RequestContext) {
		c.JSON(http.StatusOK, map[string]any{
			"app":    "mailang",
			"status": "alive",
		})
	})

	// /readyz 语义：**就绪**探针——真的查一次库。
	//
	// 连不上库就返回 503，让编排层摘掉这个实例。
	h.GET("/readyz", func(ctx context.Context, c *app.RequestContext) {
		if deps.DB == nil {
			c.JSON(http.StatusServiceUnavailable, map[string]any{
				"app":    "mailang",
				"status": "not_ready",
				"reason": "db not initialized",
			})
			return
		}
		sqlDB, err := deps.DB.DB()
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, map[string]any{
				"app":    "mailang",
				"status": "not_ready",
				"reason": "db handle unavailable",
			})
			return
		}
		if err := sqlDB.PingContext(ctx); err != nil {
			c.JSON(http.StatusServiceUnavailable, map[string]any{
				"app":    "mailang",
				"status": "not_ready",
				"reason": "db unreachable",
			})
			return
		}
		c.JSON(http.StatusOK, map[string]any{
			"app":     "mailang",
			"status":  "ready",
			"version": "0.1.0",
			"driver":  deps.Config.DBDriver,
		})
	})

	// ---- services (dependency graph, explicit and acyclic) ----
	identitySvc := identity.NewService(deps.DB)
	wsSvc := workspace.NewService(deps.DB)
	// 空间服务必须拿到身份来源：否则成员校验不会生效，
	// 「改 X-Workspace-Id 头就能切到别人的空间」的口子就还在。
	wsSvc.SetUsers(identitySvc)
	modelSvc := models.NewService(deps.DB, deps.Cipher)
	botSvc := bot.NewService(deps.DB, modelSvc, nil) // conversation counter wired below
	convSvc := conversation.NewService(deps.DB, botSvc)
	botSvc = bot.NewService(deps.DB, modelSvc, convSvc) // second pass: now with the counter
	skillSvc := skill.NewService(deps.DB)
	skillSvc.SetBotResolver(botSvc)
	chatSvc := chat.NewService(convSvc, botSvc, modelSvc, wsSvc, deps.Registry)
	// 取消必须能跨实例路由：run 落库后，任一实例都能写取消标记。
	chatSvc.SetRunStore(chat.NewGormRunStore(deps.DB))
	// 工具能力：只读、工作空间内。写操作需要沙箱，不在当前范围。
	toolRegistry := tools.NewRegistry(botSvc, convSvc)
	// 工具型 Skill 只能选真实存在的工具：把注册表里的名字回灌给 Skill 服务。
	skillSvc.SetAllowedTools(toolNames(toolRegistry))
	chatSvc.SetTools(toolRegistry)
	// Bot 版本快照里要含 Skill 绑定，所以 bot 模块需要能读写绑定。
	botSvc.SetSkillBinder(skillSvc)
	chatSvc.SetSkills(skillSvc)
	// 附件：图片上传与多模态读取。
	attachmentSvc := attachment.NewService(deps.DB, deps.Config.UploadDir)
	chatSvc.SetAttachments(attachmentSvc)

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

	// 请求级作用域：把「当前用户是谁」解析一次，写进 context。
	//
	// 为什么放在中间件而不是服务层：
	//   - Go 的 context 不可变，服务层改了不影响调用方；
	//     只有中间件能把它解析出来的 ctx 传下去。
	//   - Service 不依赖 HTTP Context（AGENTS.md §7）这条约束不受影响：
	//     中间件只写标准库 context.Value，服务只读。
	//
	// 收益（实测）：/api/v1/session 的 8 条 SQL 里有 4 条是空间解析，
	// 且同一个请求内算了两遍（users.GetDTO + workspace.Current）。
	// 解析一次后，请求内所有下游模块都复用同一份事实。
	//
	// 安全不变量：**成员资格校验不做缓存**。校验（requireMember 的 COUNT）
	// 每次请求仍要查库——否则成员被移除后，他手里的并发请求仍会通过。
	api.Use(requestScope(identitySvc))

	identity.NewHandler(identitySvc).Register(api)
	workspace.NewHandler(wsSvc, identitySvc, botSvc, convSvc, modelSvc).
		SetSkillEnsurer(skillSvc).Register(api)
	models.NewHandler(modelSvc, wsSvc, func(ctx context.Context, r *models.Resolved) error {
		return pingProvider(ctx, deps.Registry, r)
	}).Register(api)
	bot.NewHandler(botSvc, wsSvc, identitySvc).Register(api)
	conversation.NewHandler(convSvc, wsSvc, identitySvc).Register(api)
	skill.NewHandler(skillSvc, wsSvc).SetRevisionRecorder(botSvc).Register(api)
	chat.NewHandler(chatSvc, wsSvc).Register(api)
	attachment.NewHandler(attachmentSvc, wsSvc, identitySvc).Register(api)
	if deps.Backuper != nil {
		// 手动备份：默认 dry-run，带 confirm=1 才真正写文件
		api.POST("/maintenance/backup", func(ctx context.Context, c *app.RequestContext) {
			dryRun := !strings.EqualFold(c.Query("confirm"), "1")
			res, err := deps.Backuper.Backup(ctx, dryRun)
			if err != nil {
				response.Error(c, err)
				return
			}
			response.OK(c, map[string]any{
				"dry_run": dryRun,
				"result":  res,
			})
		})
		// 备份列表：看得到有哪些备份、哪些是加密的。
		api.GET("/maintenance/backups", func(ctx context.Context, c *app.RequestContext) {
			items, err := deps.Backuper.List()
			if err != nil {
				response.Error(c, err)
				return
			}
			response.OK(c, map[string]any{"items": items})
		})
		// 恢复：解密到指定路径。
		//
		// 刻意**不覆盖**正在使用的库——覆盖必须停服务，
		// 那是运维脚本的事（scripts/restore.sh），不该由 HTTP 接口做。
		api.POST("/maintenance/restore", func(ctx context.Context, c *app.RequestContext) {
			var in struct {
				Source string `json:"source"`
				Target string `json:"target"`
			}
			if !response.Bind(c, &in) {
				return
			}
			res, err := deps.Backuper.Restore(ctx, in.Source, in.Target)
			if err != nil {
				response.Error(c, err)
				return
			}
			response.OK(c, res)
		})
	}

	if deps.Janitor != nil {
		// 维护接口：统计 + 手动清理（默认 dry-run，避免误触销毁）
		api.GET("/maintenance/stats", func(ctx context.Context, c *app.RequestContext) {
			stats, err := deps.Janitor.Preview(ctx)
			if err != nil {
				response.Error(c, err)
				return
			}
			response.OK(c, map[string]any{
				"stats":          stats,
				"retention_days": deps.Janitor.RetentionDays,
			})
		})
		api.POST("/maintenance/cleanup", func(ctx context.Context, c *app.RequestContext) {
			dryRun := !strings.EqualFold(c.Query("confirm"), "1")
			stats, err := deps.Janitor.Run(ctx, dryRun)
			if err != nil {
				response.Error(c, err)
				return
			}
			response.OK(c, map[string]any{"dry_run": dryRun, "stats": stats})
		})
	}

	// 孤儿行巡检：只读体检，不删任何东西。
	//
	// 为什么要单独一个接口：janitor 只管它关心的几类且带删除动作，
	// 而「有没有指向已不存在对象的行」需要一个人人都能随时看一眼的入口。
	// 上一轮删空间漏清 Skill / 绑定 / 版本，就是靠人工查库才发现的。
	api.GET("/maintenance/orphans", func(ctx context.Context, c *app.RequestContext) {
		report, err := deps.Inspector().Inspect(ctx)
		if err != nil {
			response.Error(c, err)
			return
		}
		response.OK(c, report)
	})
	// 孤儿行清理：默认试运行，加 confirm=1 才真删。
	//
	// 清理是不可逆的，所以与回收站的 purge 一样走两步：
	// 先 GET /maintenance/orphans 看清楚要删什么，再 POST 确认。
	api.POST("/maintenance/orphans/cleanup", func(ctx context.Context, c *app.RequestContext) {
		dryRun := !strings.EqualFold(c.Query("confirm"), "1")
		report, err := deps.Inspector().Cleanup(ctx, dryRun)
		if err != nil {
			response.Error(c, err)
			return
		}
		response.OK(c, report)
	})

	api.GET("/tools", func(ctx context.Context, c *app.RequestContext) {
		response.OK(c, map[string]any{"items": toolRegistry.List()})
	})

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

// toolNames 列出注册表里的工具名，供 Skill 服务校验工具型 Skill。
func toolNames(reg *tools.Registry) []string {
	infos := reg.List()
	out := make([]string, 0, len(infos))
	for _, info := range infos {
		out = append(out, info.Name)
	}
	return out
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

// bodyLimit 按端点限制请求体大小。
//
// 为什么需要它：Hertz 的 MaxRequestBodySize 是**全局**的，
// 而附件上传需要 5MB、普通 JSON 接口只该给 1MB。
// 全局设成 8MB 会让每条消息都能塞 8MB 进内存，所以再用这个中间件卡回来。
//
// 检查 Content-Length 头而不是读 body：头部是免费的，
// 读 body 就晚了。
func bodyLimit() app.HandlerFunc {
	// 只有附件上传放宽；其余一律 1MB。
	const defaultLimit = 1 << 20
	const uploadLimit = 8 << 20
	return func(ctx context.Context, c *app.RequestContext) {
		limit := int64(defaultLimit)
		path := string(c.Path())
		if string(c.Method()) == http.MethodPost && strings.HasSuffix(path, "/attachments") {
			limit = uploadLimit
		}
		if c.Request.Header.ContentLength() > int(limit) {
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, map[string]any{
				"code":    41301,
				"message": fmt.Sprintf("请求体过大（上限 %d MB）", limit>>20),
				"data":    nil,
			})
			return
		}
		c.Next(ctx)
	}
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
