// Package app is the composition root: config → database → gateway → router.
package app

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mailang/mailang-server/internal/config"
	"github.com/mailang/mailang-server/internal/modules/gateway"
	"github.com/mailang/mailang-server/internal/platform/database"
	"github.com/mailang/mailang-server/internal/platform/security"
	"github.com/mailang/mailang-server/internal/router"
)

func Run() error {
	cfg := config.Load()

	// 安全配置在连接数据库之前校验：配置不对就一步也不往下走。
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("配置校验失败: %w\n（本地开发请使用 MAILANG_ENV=dev；生产部署见 .env.example）", err)
	}
	if cfg.IsProduction() {
		log.Printf("[mailang] 生产模式安全自检通过：%s", cfg.Describe())
	}

	cipher, err := security.NewCipher(cfg.SecretKey)
	if err != nil {
		return fmt.Errorf("init cipher: %w", err)
	}

	db, err := database.Open(cfg)
	if err != nil {
		return err
	}
	if err := database.Seed(db); err != nil {
		return fmt.Errorf("seed: %w", err)
	}
	if err := database.EnsureCatalog(db); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}

	// Anything left mid-generation by a crash becomes failed, so it neither
	// lingers as "生成中" nor pollutes the next prompt.
	if n, err := database.ReconcileInterrupted(db, 2*time.Minute); err != nil {
		log.Printf("[mailang] 对账中断消息失败: %v", err)
	} else if n > 0 {
		log.Printf("[mailang] 已对账 %d 条中断消息 → failed", n)
	}

	registry := gateway.NewRegistry()
	registry.Register(gateway.NewMockProvider())
	registry.Register(gateway.NewOpenAIProvider())
	registry.Register(gateway.NewAnthropicProvider())

	h := router.New(router.Deps{Config: cfg, DB: db, Cipher: cipher, Registry: registry})

	log.Printf("[mailang] 麦浪 AI Workspace · listening on %s (db=%s, env=%s)", cfg.HTTPAddr, cfg.DBDriver, cfg.Env)

	// Run the server in the background so signals can trigger a graceful drain
	// instead of hard-cutting in-flight SSE responses and DB writes.
	done := make(chan struct{})
	go func() {
		h.Spin()
		close(done)
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
	}

	log.Printf("[mailang] 收到退出信号，开始优雅关闭（最多等待 20s）…")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := h.Shutdown(shutdownCtx); err != nil {
		log.Printf("[mailang] 优雅关闭未完成: %v", err)
	}
	<-done
	log.Printf("[mailang] 已退出")
	return nil
}
