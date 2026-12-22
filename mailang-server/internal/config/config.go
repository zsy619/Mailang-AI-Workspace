// Package config loads runtime configuration from environment variables,
// optionally seeded by a .env file at the repository root.
package config

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	Env       string
	HTTPAddr  string
	AuthToken string
	DBDriver  string
	DBDSN     string
	SecretKey string
}

// Load reads .env (if present) then resolves configuration.
func Load() *Config {
	loadDotEnv(".env")
	loadDotEnv("../.env")

	cfg := &Config{
		Env:       env("MAILANG_ENV", "dev"),
		HTTPAddr:  env("MAILANG_HTTP_ADDR", ":8787"),
		AuthToken: env("MAILANG_AUTH_TOKEN", ""),
		DBDriver:  strings.ToLower(env("MAILANG_DB_DRIVER", "sqlite")),
		DBDSN:     env("MAILANG_DB_DSN", "./data/mailang.db"),
		SecretKey: env("MAILANG_SECRET_KEY", "mailang-dev-secret-key-change-me-32b"),
	}
	if cfg.DBDriver == "postgres" || cfg.DBDriver == "postgresql" {
		cfg.DBDriver = "postgres"
	} else {
		cfg.DBDriver = "sqlite"
	}
	return cfg
}

func env(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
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
