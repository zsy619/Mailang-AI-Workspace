// Package config loads runtime configuration from environment variables,
// optionally seeded by a .env file at the repository root.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// DefaultSecretKey 是开发环境兜底密钥。生产环境绝不允许使用它：
// 一旦沿用，所有供应商 API Key 都等于用公开字符串加密。
const DefaultSecretKey = "mailang-dev-secret-key-change-me-32b"

// DevAuthToken 是 dev 模式下「零配置可跑」的固定令牌。
//
// 它是公开的，只用于本地开发；生产模式会拒绝任何短于 16 字符的 token，
// 并且 F-06 明确禁止沿用占位密钥 —— 所以它不会成为生产后门。
const DevAuthToken = "mailang-dev-token"

// placeholderSecrets 是历史遗留的占位值，与 DefaultSecretKey 一并拒绝。
var placeholderSecrets = map[string]struct{}{
	DefaultSecretKey: {},
	"please-change-this-secret-in-production": {},
	"changeme": {},
	"secret":   {},
}

type Config struct {
	Env            string
	HTTPAddr       string
	AuthToken      string
	DBDriver       string
	DBDSN          string
	SecretKey      string
	AllowedOrigins []string
	// RateLimit 取值 on/off：压测或基准测试可关。
	RateLimit string
	// TrashRetentionDays 是回收站保留天数；<=0 表示不自动清理回收站。
	TrashRetentionDays int
	// BackupIntervalHours 是进程内定时备份间隔；<=0 表示关闭定时备份。
	BackupIntervalHours int
	BackupDir           string
	BackupKeep          int
	// BackupPassphrase 是备份文件加密口令。
	//
	// 空 = 备份不加密。生产环境会拒绝启动（见 Validate）——
	// 备份里是全部对话明文，不加密等于把数据摊开。
	BackupPassphrase string
	// UploadDir 是附件落盘目录。
	//
	// 附件不在数据库里（会撑大消息表），所以**备份要单独带上这个目录**。
	UploadDir string
}

// IsProduction 判断是否处于需要强安全约束的环境。
func (c *Config) IsProduction() bool {
	switch strings.ToLower(strings.TrimSpace(c.Env)) {
	case "prod", "production":
		return true
	default:
		return false
	}
}

// RequireAuth 决定某个环境是否强制鉴权。
//
// dev 模式不再等于「不设防」：未显式设置 MAILANG_AUTH_TOKEN 时会回落到
// DevAuthToken，因此本机暴露在局域网时也不会变成全量开放接口。
// 可用 MAILANG_DEV_AUTH=off 显式关闭（仅当你在完全可信的环境里调试）。
func (c *Config) RequireAuth() bool {
	if c.IsProduction() {
		return true
	}
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("MAILANG_DEV_AUTH")), "off")
}

// EffectiveToken 返回真正用于校验的 token。
func (c *Config) EffectiveToken() string {
	if token := strings.TrimSpace(c.AuthToken); token != "" {
		return token
	}
	if c.IsProduction() {
		return ""
	}
	return DevAuthToken
}

// Load reads .env (if present) then resolves configuration.
func Load() *Config {
	loadDotEnv(".env")
	loadDotEnv("../.env")

	cfg := &Config{
		Env:                 env("MAILANG_ENV", "dev"),
		HTTPAddr:            env("MAILANG_HTTP_ADDR", ":8787"),
		AuthToken:           env("MAILANG_AUTH_TOKEN", ""),
		DBDriver:            strings.ToLower(env("MAILANG_DB_DRIVER", "sqlite")),
		DBDSN:               env("MAILANG_DB_DSN", "./data/mailang.db"),
		SecretKey:           env("MAILANG_SECRET_KEY", DefaultSecretKey),
		TrashRetentionDays:  envInt("MAILANG_TRASH_RETENTION_DAYS", 30),
		BackupIntervalHours: envInt("MAILANG_BACKUP_INTERVAL_HOURS", 24),
		BackupDir:           env("MAILANG_BACKUP_DIR", "../backups"),
		BackupKeep:          envInt("MAILANG_BACKUP_KEEP", 7),
		BackupPassphrase:    env("MAILANG_BACKUP_PASSPHRASE", ""),
		UploadDir:           env("MAILANG_UPLOAD_DIR", "./data/uploads"),
		AllowedOrigins:      splitList(env("MAILANG_ALLOWED_ORIGINS", "")),
		RateLimit:           env("MAILANG_RATE_LIMIT", "on"),
	}
	if cfg.DBDriver == "postgres" || cfg.DBDriver == "postgresql" {
		cfg.DBDriver = "postgres"
	} else {
		cfg.DBDriver = "sqlite"
	}
	return cfg
}

// Validate 在生产环境下拒绝「看起来能跑、实际等于不设防」的配置。
//
// 这里刻意选择启动即失败，而不是打一条警告后继续：
// 一个用默认密钥跑在公网上的实例，和一个数据泄露的实例，区别只是有没有人提醒。
func (c *Config) Validate() error {
	if !c.IsProduction() {
		return nil
	}

	if strings.TrimSpace(c.AuthToken) == "" {
		return errors.New("生产环境必须设置 MAILANG_AUTH_TOKEN（当前为空，所有接口将完全开放）")
	}
	if len(strings.TrimSpace(c.AuthToken)) < 16 {
		return errors.New("MAILANG_AUTH_TOKEN 至少需要 16 个字符")
	}

	if _, placeholder := placeholderSecrets[strings.TrimSpace(c.SecretKey)]; placeholder {
		return errors.New("生产环境不能使用仓库自带的默认 MAILANG_SECRET_KEY，否则 API Key 等同明文存储")
	}
	if len(strings.TrimSpace(c.SecretKey)) < 16 {
		return errors.New("MAILANG_SECRET_KEY 至少需要 16 个字符")
	}

	// 备份加密：备份文件里是全部对话明文。
	// 生产环境不允许明文备份——这跟 API Key 明文存储是同一类问题。
	if strings.TrimSpace(c.BackupPassphrase) == "" {
		return errors.New("生产环境必须设置 MAILANG_BACKUP_PASSPHRASE（备份文件里是全部对话明文）")
	}
	if len(strings.TrimSpace(c.BackupPassphrase)) < 16 {
		return errors.New("MAILANG_BACKUP_PASSPHRASE 至少需要 16 个字符")
	}

	// Bearer 鉴权一旦开启，cookie 凭据就不再必要；此时允许任意 Origin 反射是
	// 一个没有收益的 CSRF 面。生产要求显式白名单。
	for _, origin := range c.AllowedOrigins {
		if origin == "*" {
			return errors.New("生产环境 MAILANG_ALLOWED_ORIGINS 不能包含 *，请列出具体来源")
		}
	}

	return nil
}

// OriginAllowed 决定是否回显某个 Origin。空列表表示未配置白名单（仅开发用）。
func (c *Config) OriginAllowed(origin string) bool {
	if len(c.AllowedOrigins) == 0 {
		return true
	}
	for _, allowed := range c.AllowedOrigins {
		if strings.EqualFold(allowed, origin) {
			return true
		}
	}
	return false
}

// envInt 解析整数环境变量；非法值回落到默认值而不是崩掉。
func envInt(key string, fallback int) int {
	raw, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return fallback
	}
	return value
}

func env(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}

func splitList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// Describe 打印关键安全配置的自检结果（不含密钥本身），便于部署时确认。
func (c *Config) Describe() string {
	auth := "未启用"
	if c.RequireAuth() {
		if strings.TrimSpace(c.AuthToken) == "" {
			auth = "已启用（dev 默认令牌）"
		} else {
			auth = "已启用"
		}
	}
	origins := "未限制（仅开发）"
	if len(c.AllowedOrigins) > 0 {
		origins = fmt.Sprintf("%d 个来源", len(c.AllowedOrigins))
	}
	return fmt.Sprintf("env=%s auth=%s cors=%s", c.Env, auth, origins)
}

// loadDotEnv is a deliberately tiny dotenv reader: KEY=VALUE, # comments.
// Existing environment variables always win.
func loadDotEnv(path string) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		return
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		_ = os.Setenv(key, value)
	}
}
