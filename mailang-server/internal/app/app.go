// Package app is the composition root: config → database → gateway → router.
package app

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mailang/mailang-server/internal/config"
	"github.com/mailang/mailang-server/internal/modules/gateway"
	"github.com/mailang/mailang-server/internal/platform/backup"
	"github.com/mailang/mailang-server/internal/platform/database"
	"github.com/mailang/mailang-server/internal/platform/maintenance"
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

	if n, err := database.EnsureSkillInstructions(db); err != nil {
		log.Printf("[mailang] 补全 Skill 指令失败: %v", err)
	} else if n > 0 {
		log.Printf("[mailang] 已为 %d 个内置 Skill 补上指令", n)
	}

	if n, err := database.BackfillModelPrices(db); err != nil {
		log.Printf("[mailang] 补全模型参考价失败: %v", err)
	} else if n > 0 {
		log.Printf("[mailang] 已为 %d 个内置模型补上参考单价", n)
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

	// 数据清洁：启动时先跑一次，之后每 6 小时一次；回收站默认保留 30 天。
	janitor := maintenance.New(db, cfg.TrashRetentionDays)
	janitorCtx, stopJanitor := context.WithCancel(context.Background())
	defer stopJanitor() // 任何退出路径都要释放，避免 context 泄漏
	stopJanitorNow := janitor.Start(janitorCtx)

	// 定时备份：SQLite 用进程内 VACUUM INTO；PostgreSQL 会明确提示改用脚本。
	backupInterval := time.Duration(cfg.BackupIntervalHours) * time.Hour
	backuper := backup.New(db, cfg.DBDriver, cfg.DBDSN, cfg.BackupDir, cfg.BackupKeep, backupInterval)
	// 附件一起备份：只备份 .db 的话，恢复后历史图片会 404。
	backuper.SetUploadsDir(cfg.UploadDir)
	// 备份加密：备份文件里是全部对话明文。
	//
	// 开发环境没配口令时备份仍是明文（会打日志提醒），
	// 生产环境已经在 config.Validate 里直接拒绝启动。
	if strings.TrimSpace(cfg.BackupPassphrase) != "" {
		fileCipher, err := security.NewFileCipher(cfg.BackupPassphrase)
		if err != nil {
			return fmt.Errorf("init backup cipher: %w", err)
		}
		backuper.SetCipher(fileCipher)
	} else {
		log.Printf("[mailang] 警告：未设置 MAILANG_BACKUP_PASSPHRASE，备份文件为明文（含全部对话内容）")
	}
	backupCtx, stopBackup := context.WithCancel(context.Background())
	defer stopBackup()
	stopBackupNow := backuper.Start(backupCtx)

	h := router.New(router.Deps{
		Config: cfg, DB: db, Cipher: cipher, Registry: registry, Janitor: janitor, Backuper: backuper,
	})

	if !backuper.Supported() {
		log.Printf("[mailang] 定时备份未启用（驱动 %s），请用 scripts/backup.sh + 宿主定时任务", cfg.DBDriver)
	} else if backupInterval > 0 {
		log.Printf("[mailang] 定时备份每 %d 小时一次 → %s（保留 %d 份）", cfg.BackupIntervalHours, cfg.BackupDir, cfg.BackupKeep)
	} else {
		log.Printf("[mailang] 定时备份已关闭（MAILANG_BACKUP_INTERVAL_HOURS=0）")
	}
	if cfg.TrashRetentionDays > 0 {
		log.Printf("[mailang] 回收站保留 %d 天，超期自动清理", cfg.TrashRetentionDays)
	} else {
		log.Printf("[mailang] 回收站保留期清理已关闭（MAILANG_TRASH_RETENTION_DAYS=0）")
	}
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

	stopJanitorNow()
	stopJanitor()
	stopBackupNow()
	stopBackup()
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
