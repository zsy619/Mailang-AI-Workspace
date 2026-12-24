package models

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"github.com/mailang/mailang-server/internal/platform/security"
)

func priceTestService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/p.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&Provider{}, &Model{}, &ModelConfig{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cipher, err := security.NewCipher("test-secret")
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	return NewService(db, cipher), db
}

// 早期创建的配置可能没有 model_id。此时必须按 model_code 回退，
// 否则拿不到上下文窗口与单价：成本恒为 0，裁剪也会退化成默认值。
func TestResolveFallsBackToModelCodeWhenModelIDMissing(t *testing.T) {
	svc, db := priceTestService(t)

	provider := &Provider{ID: uuid.NewString(), Name: "OpenAI 兼容", Protocol: "openai"}
	model := &Model{
		ID: uuid.NewString(), ProviderID: provider.ID,
		ModelCode: "qwen-plus", DisplayName: "Qwen Plus",
		ContextWindow: 131072, Capabilities: "streaming",
		PriceInput: 0.8, PriceOutput: 2.0,
	}
	cfg := &ModelConfig{
		ID: uuid.NewString(), WorkspaceID: "ws", ProviderID: provider.ID,
		ModelID:   "", // 故意留空
		ModelCode: "qwen-plus", DisplayName: "Qwen Plus",
		Temperature: 0.7, MaxTokens: 4096, Enabled: true,
	}
	for _, row := range []any{provider, model, cfg} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	resolved, err := svc.Resolve(context.Background(), "ws", cfg.ID)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.ContextWindow != 131072 {
		t.Fatalf("context window = %d, want 131072 from model_code fallback", resolved.ContextWindow)
	}
	if resolved.PriceInput != 0.8 || resolved.PriceOutput != 2.0 {
		t.Fatalf("price = %v/%v, want 0.8/2.0", resolved.PriceInput, resolved.PriceOutput)
	}

	// 回退生效后，成本必须能算出来。
	if cost := resolved.CostMicros(1_000_000, 0); cost != 800_000 {
		t.Fatalf("cost = %d, want 800000", cost)
	}
}

// 有 model_id 时按 id 取，不应被 code 回退覆盖。
func TestResolvePrefersModelID(t *testing.T) {
	svc, db := priceTestService(t)

	provider := &Provider{ID: uuid.NewString(), Name: "P", Protocol: "openai"}
	byID := &Model{
		ID: uuid.NewString(), ProviderID: provider.ID,
		ModelCode: "shared-code", DisplayName: "By ID",
		ContextWindow: 9999, PriceInput: 5, PriceOutput: 10,
	}
	cfg := &ModelConfig{
		ID: uuid.NewString(), WorkspaceID: "ws", ProviderID: provider.ID,
		ModelID: byID.ID, ModelCode: "shared-code", DisplayName: "By ID",
		Enabled: true, MaxTokens: 1024,
	}
	for _, row := range []any{provider, byID, cfg} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	resolved, err := svc.Resolve(context.Background(), "ws", cfg.ID)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.ContextWindow != 9999 || resolved.PriceInput != 5 {
		t.Fatalf("resolve should use model_id, got window=%d price=%v", resolved.ContextWindow, resolved.PriceInput)
	}
}
