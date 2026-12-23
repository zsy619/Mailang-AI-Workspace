package config

import "testing"

func prod() *Config {
	return &Config{
		Env:            "prod",
		AuthToken:      "0123456789abcdef0123",
		SecretKey:      "a-real-random-secret-key",
		AllowedOrigins: []string{"https://mailang.example.com"},
	}
}

func TestValidateAcceptsProperProductionConfig(t *testing.T) {
	if err := prod().Validate(); err != nil {
		t.Fatalf("valid prod config rejected: %v", err)
	}
}

func TestValidateRejectsEmptyAuthToken(t *testing.T) {
	cfg := prod()
	cfg.AuthToken = ""
	if err := cfg.Validate(); err == nil {
		t.Fatal("prod without auth token must fail to start (all endpoints would be open)")
	}
}

func TestValidateRejectsShortAuthToken(t *testing.T) {
	cfg := prod()
	cfg.AuthToken = "short"
	if err := cfg.Validate(); err == nil {
		t.Fatal("short auth token must be rejected")
	}
}

func TestValidateRejectsDefaultSecretKey(t *testing.T) {
	for _, secret := range []string{DefaultSecretKey, "please-change-this-secret-in-production"} {
		cfg := prod()
		cfg.SecretKey = secret
		if err := cfg.Validate(); err == nil {
			t.Fatalf("placeholder secret %q must be rejected in prod", secret)
		}
	}
}

func TestValidateRejectsWildcardOrigins(t *testing.T) {
	cfg := prod()
	cfg.AllowedOrigins = []string{"*"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("wildcard origin must be rejected in prod")
	}
}

func TestValidateSkipsNonProduction(t *testing.T) {
	cfg := &Config{Env: "dev", SecretKey: DefaultSecretKey}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("dev must stay zero-config friendly: %v", err)
	}
	cfg.Env = "production"
	if err := cfg.Validate(); err == nil {
		t.Fatal("production should be treated as prod")
	}
}

func TestOriginAllowed(t *testing.T) {
	unrestricted := &Config{}
	if !unrestricted.OriginAllowed("https://anything.example") {
		t.Fatal("empty allowlist means unrestricted (dev)")
	}

	restricted := prod()
	if !restricted.OriginAllowed("https://mailang.example.com") {
		t.Fatal("whitelisted origin should pass")
	}
	if !restricted.OriginAllowed("https://MAILANG.example.com") {
		t.Fatal("origin match should be case-insensitive on host")
	}
	if restricted.OriginAllowed("https://evil.example.com") {
		t.Fatal("non-whitelisted origin must be rejected")
	}
}

// dev 模式不再等于不设防：未显式配置 token 时回落到固定开发令牌。
func TestDevModeRequiresAuthByDefault(t *testing.T) {
	t.Setenv("MAILANG_DEV_AUTH", "")

	cfg := &Config{Env: "dev"}
	if !cfg.RequireAuth() {
		t.Fatal("dev must require auth by default")
	}
	if got := cfg.EffectiveToken(); got != DevAuthToken {
		t.Fatalf("effective token = %q, want the dev fallback", got)
	}

	cfg.AuthToken = "explicit-token-value"
	if got := cfg.EffectiveToken(); got != "explicit-token-value" {
		t.Fatalf("explicit token must win, got %q", got)
	}
}

func TestDevAuthCanBeDisabledExplicitly(t *testing.T) {
	t.Setenv("MAILANG_DEV_AUTH", "off")

	cfg := &Config{Env: "dev"}
	if cfg.RequireAuth() {
		t.Fatal("MAILANG_DEV_AUTH=off must disable auth in dev")
	}
}

func TestProductionNeverFallsBackToDevToken(t *testing.T) {
	cfg := &Config{Env: "prod"}
	if !cfg.RequireAuth() {
		t.Fatal("prod must always require auth")
	}
	if got := cfg.EffectiveToken(); got != "" {
		t.Fatalf("prod must not fall back to the dev token, got %q", got)
	}
}
