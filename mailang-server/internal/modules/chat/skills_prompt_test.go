package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	"github.com/mailang/mailang-server/internal/modules/gateway"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/modules/skill"
	"github.com/mailang/mailang-server/internal/modules/tools"
)

// promptCaptureProvider 记录模型实际收到的系统提示词与工具声明。
type promptCaptureProvider struct {
	systemPrompt string
	toolNames    []string
}

func (p *promptCaptureProvider) Protocol() string { return "capture" }
func (p *promptCaptureProvider) Name() string     { return "Capture" }

func (p *promptCaptureProvider) ChatStream(_ context.Context, _ gateway.ProviderConfig, req *gateway.ChatRequest) (<-chan gateway.StreamEvent, error) {
	p.systemPrompt = req.SystemPrompt
	p.toolNames = nil
	for _, tool := range req.Tools {
		p.toolNames = append(p.toolNames, tool.Name)
	}
	out := make(chan gateway.StreamEvent, 2)
	go func() {
		defer close(out)
		out <- gateway.StreamEvent{Type: gateway.EventContentDelta, Text: "ok"}
		out <- gateway.StreamEvent{Type: gateway.EventDone}
	}()
	return out, nil
}

func (p *promptCaptureProvider) Chat(context.Context, gateway.ProviderConfig, *gateway.ChatRequest) (string, gateway.Usage, error) {
	return "ok", gateway.Usage{}, nil
}

func newSkillFixture(t *testing.T) (*fixture, *promptCaptureProvider, *skill.Service) {
	t.Helper()
	f := newFixture(t)
	provider := &promptCaptureProvider{}
	f.svc.reg.Register(provider)
	f.svc.SetTools(tools.NewRegistry(f.svc.bots, f.convs))
	f.svc.SetSkills(skill.NewService(f.db))
	// chat 的测试库没有 skill 表，这里补建（生产由迁移 9 建）
	if err := f.db.AutoMigrate(&skill.Skill{}, &skill.BotSkill{}); err != nil {
		t.Fatalf("migrate skill tables: %v", err)
	}

	// 让请求走 capture provider
	prov := &modelmod.Provider{ID: uuid.NewString(), Name: "capture", Protocol: "capture"}
	model := &modelmod.Model{
		ID: uuid.NewString(), ProviderID: prov.ID,
		ModelCode: "capture", DisplayName: "capture", Capabilities: "streaming",
	}
	cfg := &modelmod.ModelConfig{
		ID: uuid.NewString(), WorkspaceID: f.wsID, ProviderID: prov.ID, ModelID: model.ID,
		ModelCode: "capture", DisplayName: "capture", Enabled: true, Temperature: 0.5, MaxTokens: 512,
	}
	for _, row := range []any{prov, model, cfg} {
		if err := f.db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	if err := f.db.Model(&botmod.Bot{}).Where("id = ?", f.conv.BotID).
		Update("model_config_id", cfg.ID).Error; err != nil {
		t.Fatalf("rebind: %v", err)
	}

	return f, provider, skill.NewService(f.db)
}

// 绑定的 prompt 型 Skill 必须真的进入系统提示词。
func TestBoundPromptSkillReachesSystemPrompt(t *testing.T) {
	f, provider, skills := newSkillFixture(t)
	ctx := context.Background()

	s := &skill.Skill{
		ID: uuid.NewString(), Name: "代码分析", Kind: skill.KindPrompt, WorkspaceID: f.wsID,
		Instruction: "审查代码时先给结论，再给改法。", Enabled: true,
	}
	if err := f.db.Create(s).Error; err != nil {
		t.Fatalf("create skill: %v", err)
	}
	if err := skills.SetBotSkills(ctx, f.wsID, f.conv.BotID, []string{s.ID}); err != nil {
		t.Fatalf("bind: %v", err)
	}

	if err := f.svc.Stream(ctx, f.conv.ID, StreamInput{Content: "看段代码"},
		func(string, any) error { return nil }); err != nil {
		t.Fatalf("Stream: %v", err)
	}

	if !strings.Contains(provider.systemPrompt, "【代码分析】") {
		t.Fatalf("skill instruction not injected: %q", provider.systemPrompt)
	}
	if !strings.Contains(provider.systemPrompt, "审查代码时先给结论") {
		t.Fatalf("instruction text missing: %q", provider.systemPrompt)
	}
	// 原有提示词不能被丢掉
	if !strings.Contains(provider.systemPrompt, "测试助手") {
		t.Fatalf("original system prompt lost: %q", provider.systemPrompt)
	}
}

// 没绑定时提示词保持原样，不出现空标题。
func TestUnboundSkillLeavesPromptClean(t *testing.T) {
	f, provider, _ := newSkillFixture(t)
	ctx := context.Background()

	if err := f.svc.Stream(ctx, f.conv.ID, StreamInput{Content: "随便问问"},
		func(string, any) error { return nil }); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if strings.Contains(provider.systemPrompt, "已启用 Skill") {
		t.Fatalf("unexpected skill block: %q", provider.systemPrompt)
	}
}

// tool 型 Skill 用来收窄工具集：只暴露被绑定的那几个。
func TestToolSkillNarrowsToolSet(t *testing.T) {
	f, provider, skills := newSkillFixture(t)
	ctx := context.Background()

	// 先打开 allow_tools
	allow := true
	if _, err := f.svc.bots.Update(ctx, f.conv.BotID, botmod.Input{AllowTools: &allow}); err != nil {
		t.Fatalf("enable tools: %v", err)
	}

	s := &skill.Skill{
		ID: uuid.NewString(), Name: "只查会话", Kind: skill.KindTool, WorkspaceID: f.wsID,
		ToolName: "search_conversations", Enabled: true,
	}
	if err := f.db.Create(s).Error; err != nil {
		t.Fatalf("create skill: %v", err)
	}
	if err := skills.SetBotSkills(ctx, f.wsID, f.conv.BotID, []string{s.ID}); err != nil {
		t.Fatalf("bind: %v", err)
	}

	if err := f.svc.Stream(ctx, f.conv.ID, StreamInput{Content: "查一下"},
		func(string, any) error { return nil }); err != nil {
		t.Fatalf("Stream: %v", err)
	}

	if len(provider.toolNames) != 1 || provider.toolNames[0] != "search_conversations" {
		t.Fatalf("tool set not narrowed: %v", provider.toolNames)
	}
}

// 没有任何 tool 型 Skill 时，保持「提供全部只读工具」的原行为。
func TestNoToolSkillKeepsAllTools(t *testing.T) {
	f, provider, _ := newSkillFixture(t)
	ctx := context.Background()

	allow := true
	if _, err := f.svc.bots.Update(ctx, f.conv.BotID, botmod.Input{AllowTools: &allow}); err != nil {
		t.Fatalf("enable tools: %v", err)
	}

	if err := f.svc.Stream(ctx, f.conv.ID, StreamInput{Content: "查一下"},
		func(string, any) error { return nil }); err != nil {
		t.Fatalf("Stream: %v", err)
	}

	if len(provider.toolNames) != 4 {
		t.Fatalf("expected all 4 read-only tools, got %v", provider.toolNames)
	}
}
