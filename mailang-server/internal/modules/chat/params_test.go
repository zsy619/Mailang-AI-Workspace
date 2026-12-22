package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/mailang/mailang-server/internal/modules/gateway"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
)

// recordingProvider captures the resolved generation parameters so tests can
// assert which layer actually won (model config vs Bot).
type recordingProvider struct {
	maxTokens   int
	temperature float64
}

func (p *recordingProvider) Protocol() string { return "recording" }
func (p *recordingProvider) Name() string     { return "Recording" }

func (p *recordingProvider) ChatStream(_ context.Context, cfg gateway.ProviderConfig, _ *gateway.ChatRequest) (<-chan gateway.StreamEvent, error) {
	p.maxTokens = cfg.MaxTokens
	p.temperature = cfg.Temperature
	out := make(chan gateway.StreamEvent, 2)
	out <- gateway.StreamEvent{Type: gateway.EventContentDelta, Text: "ok"}
	out <- gateway.StreamEvent{Type: gateway.EventDone}
	close(out)
	return out, nil
}

func (p *recordingProvider) Chat(context.Context, gateway.ProviderConfig, *gateway.ChatRequest) (string, gateway.Usage, error) {
	return "ok", gateway.Usage{}, nil
}

// max_tokens 属于模型配置：Bot 里的同名字段不能再覆盖它，否则
// 「设置 → 模型」改值永远不生效。
func TestMaxTokensComesFromModelConfigNotBot(t *testing.T) {
	f := newFixture(t)

	rec := &recordingProvider{}
	f.svc.reg.Register(rec)

	provider := &modelmod.Provider{ID: uuid.NewString(), Name: "录制供应商", Protocol: "recording"}
	model := &modelmod.Model{
		ID: uuid.NewString(), ProviderID: provider.ID,
		ModelCode: "rec-model", DisplayName: "Rec Model", Capabilities: "streaming",
	}
	cfg := &modelmod.ModelConfig{
		ID: uuid.NewString(), WorkspaceID: f.wsID, ProviderID: provider.ID, ModelID: model.ID,
		ModelCode: model.ModelCode, DisplayName: model.DisplayName,
		Temperature: 0.2, MaxTokens: 777, Enabled: true,
	}
	for _, row := range []any{provider, model, cfg} {
		if err := f.db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	if err := f.svc.Stream(
		context.Background(),
		f.conv.ID,
		StreamInput{Content: "参数来源检查", ModelConfigID: cfg.ID},
		func(string, any) error { return nil },
	); err != nil {
		t.Fatalf("Stream: %v", err)
	}

	if rec.maxTokens != 777 {
		t.Fatalf("max_tokens = %d, want 777 from the model config (Bot must not override)", rec.maxTokens)
	}
	// temperature 属于「人格」：Bot 一旦显式设置就以 Bot 为准，模型配置只是兜底。
	if rec.temperature != 0.5 {
		t.Fatalf("temperature = %v, want the Bot value 0.5", rec.temperature)
	}
}

func TestContentValidation(t *testing.T) {
	if err := validateContent("", false); err == nil {
		t.Fatal("empty content must be rejected")
	}
	if err := validateContent("   ", false); err == nil {
		t.Fatal("whitespace-only content must be rejected")
	}
	if err := validateContent(strings.Repeat("字", maxContentRunes+1), false); err == nil {
		t.Fatal("oversized content must be rejected")
	}
	if err := validateContent(strings.Repeat("字", 100), false); err != nil {
		t.Fatalf("normal content rejected: %v", err)
	}
	// 重新生成允许空 content：服务端复用上一条用户消息。
	if err := validateContent("", true); err != nil {
		t.Fatalf("regenerate with empty content rejected: %v", err)
	}
}
