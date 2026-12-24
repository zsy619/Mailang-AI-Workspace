package models

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// 改价要能落库，并只影响传入的字段。
func TestUpdateModelPricePersists(t *testing.T) {
	svc, db := priceTestService(t)
	ctx := context.Background()

	provider := &Provider{ID: uuid.NewString(), Name: "P", Protocol: "openai"}
	model := &Model{
		ID: uuid.NewString(), ProviderID: provider.ID,
		ModelCode: "custom-model", DisplayName: "自定义模型",
		ContextWindow: 8192, Capabilities: "streaming",
		PriceInput: 1.0, PriceOutput: 2.0,
	}
	for _, row := range []any{provider, model} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	in := 3.5
	out := 9.5
	dto, err := svc.UpdateModelPrice(ctx, model.ID, PriceInput{PriceInput: &in, PriceOutput: &out})
	if err != nil {
		t.Fatalf("UpdateModelPrice: %v", err)
	}
	if dto.PriceInput != 3.5 || dto.PriceOutput != 9.5 {
		t.Fatalf("dto prices = %v/%v", dto.PriceInput, dto.PriceOutput)
	}

	// 只改输入价，输出价不能被清零
	only := 5.0
	dto, err = svc.UpdateModelPrice(ctx, model.ID, PriceInput{PriceInput: &only})
	if err != nil {
		t.Fatalf("partial update: %v", err)
	}
	if dto.PriceInput != 5.0 {
		t.Fatalf("input price = %v", dto.PriceInput)
	}
	if dto.PriceOutput != 9.5 {
		t.Fatalf("output price should be untouched, got %v", dto.PriceOutput)
	}

	// 落库确认
	var stored Model
	if err := db.First(&stored, "id = ?", model.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if stored.PriceInput != 5.0 || stored.PriceOutput != 9.5 {
		t.Fatalf("stored prices = %v/%v", stored.PriceInput, stored.PriceOutput)
	}
}

// 负数与离谱值必须被拒绝，而不是写出错误账单。
func TestUpdateModelPriceValidation(t *testing.T) {
	svc, db := priceTestService(t)
	ctx := context.Background()

	provider := &Provider{ID: uuid.NewString(), Name: "P", Protocol: "openai"}
	model := &Model{
		ID: uuid.NewString(), ProviderID: provider.ID,
		ModelCode: "m", DisplayName: "m", PriceInput: 1, PriceOutput: 1,
	}
	for _, row := range []any{provider, model} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	negative := -1.0
	if _, err := svc.UpdateModelPrice(ctx, model.ID, PriceInput{PriceInput: &negative}); err == nil {
		t.Fatal("negative price must be rejected")
	}

	absurd := maxUnitPrice + 1
	if _, err := svc.UpdateModelPrice(ctx, model.ID, PriceInput{PriceOutput: &absurd}); err == nil {
		t.Fatal("absurd price must be rejected")
	}

	// 被拒绝后原值必须不变
	var stored Model
	if err := db.First(&stored, "id = ?", model.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if stored.PriceInput != 1 || stored.PriceOutput != 1 {
		t.Fatalf("rejected update mutated the row: %v/%v", stored.PriceInput, stored.PriceOutput)
	}
}

func TestUpdateModelPriceRequiresSomeField(t *testing.T) {
	svc, db := priceTestService(t)
	provider := &Provider{ID: uuid.NewString(), Name: "P", Protocol: "openai"}
	model := &Model{ID: uuid.NewString(), ProviderID: provider.ID, ModelCode: "m"}
	for _, row := range []any{provider, model} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	if _, err := svc.UpdateModelPrice(context.Background(), model.ID, PriceInput{}); err == nil {
		t.Fatal("empty patch must be rejected")
	}
}

func TestUpdateModelPriceUnknownModel(t *testing.T) {
	svc, _ := priceTestService(t)
	in := 1.0
	if _, err := svc.UpdateModelPrice(context.Background(), "no-such-model", PriceInput{PriceInput: &in}); err == nil {
		t.Fatal("unknown model must return not found")
	}
}

// 价格挂在模型上：同一模型被多个配置复用时，改一次全部生效。
func TestPriceChangeAffectsAllConfigsOfSameModel(t *testing.T) {
	svc, db := priceTestService(t)
	ctx := context.Background()

	provider := &Provider{ID: uuid.NewString(), Name: "P", Protocol: "openai"}
	model := &Model{
		ID: uuid.NewString(), ProviderID: provider.ID,
		ModelCode: "shared", DisplayName: "共享模型",
		ContextWindow: 8000, Capabilities: "streaming", PriceInput: 1, PriceOutput: 1,
	}
	cfgA := &ModelConfig{
		ID: uuid.NewString(), WorkspaceID: "ws", ProviderID: provider.ID, ModelID: model.ID,
		ModelCode: "shared", DisplayName: "A", Enabled: true, MaxTokens: 1024,
	}
	cfgB := &ModelConfig{
		ID: uuid.NewString(), WorkspaceID: "ws", ProviderID: provider.ID, ModelID: model.ID,
		ModelCode: "shared", DisplayName: "B", Enabled: true, MaxTokens: 1024,
	}
	for _, row := range []any{provider, model, cfgA, cfgB} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	newInput := 7.0
	if _, err := svc.UpdateModelPrice(ctx, model.ID, PriceInput{PriceInput: &newInput}); err != nil {
		t.Fatalf("UpdateModelPrice: %v", err)
	}

	for _, id := range []string{cfgA.ID, cfgB.ID} {
		resolved, err := svc.Resolve(ctx, "ws", id)
		if err != nil {
			t.Fatalf("Resolve %s: %v", id, err)
		}
		if resolved.PriceInput != 7.0 {
			t.Fatalf("config %s did not pick up the new price: %v", id, resolved.PriceInput)
		}
	}
}
