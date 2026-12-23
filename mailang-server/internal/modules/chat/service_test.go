package chat

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
	"github.com/mailang/mailang-server/internal/modules/gateway"
	idmod "github.com/mailang/mailang-server/internal/modules/identity"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	wsmod "github.com/mailang/mailang-server/internal/modules/workspace"
	"github.com/mailang/mailang-server/internal/platform/security"
)

type fixture struct {
	svc         *Service
	convs       *convmod.Service
	conv        *convmod.Conversation
	wsID        string
	badConfigID string
	db          *gorm.DB
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/test.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&idmod.User{}, &wsmod.Workspace{}, &wsmod.Member{},
		&modelmod.Provider{}, &modelmod.Model{}, &modelmod.ModelConfig{},
		&botmod.Bot{}, &convmod.Conversation{}, &convmod.Message{}, &convmod.MessagePart{},
		&Run{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	cipher, err := security.NewCipher("test-secret-key")
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}

	user := &idmod.User{ID: uuid.NewString(), Username: "tester", Nickname: "测试", Avatar: "测"}
	ws := &wsmod.Workspace{ID: uuid.NewString(), Name: "测试空间", OwnerID: user.ID}
	provider := &modelmod.Provider{ID: uuid.NewString(), Name: "演示", Protocol: "mock"}
	model := &modelmod.Model{
		ID: uuid.NewString(), ProviderID: provider.ID,
		ModelCode: "mailang-demo", DisplayName: "麦浪演示模型", Capabilities: "streaming",
	}
	cfg := &modelmod.ModelConfig{
		ID: uuid.NewString(), WorkspaceID: ws.ID, ProviderID: provider.ID, ModelID: model.ID,
		ModelCode: model.ModelCode, DisplayName: model.DisplayName,
		Temperature: 0.5, MaxTokens: 2048, IsDefault: true, Enabled: true,
	}
	b := &botmod.Bot{
		ID: uuid.NewString(), WorkspaceID: ws.ID, Name: "测试 Bot", Avatar: "🧪",
		SystemPrompt: "你是一个测试助手", ModelConfigID: cfg.ID, Temperature: 0.5, MaxTokens: 2048,
	}
	conv := &convmod.Conversation{ID: uuid.NewString(), WorkspaceID: ws.ID, BotID: b.ID, UserID: user.ID, Title: "新对话"}

	// Second config deliberately points at a dead endpoint with an encrypted key,
	// so the real OpenAI adapter's failure path can be exercised.
	badProvider := &modelmod.Provider{ID: uuid.NewString(), Name: "坏供应商", Protocol: "openai"}
	badModel := &modelmod.Model{
		ID: uuid.NewString(), ProviderID: badProvider.ID,
		ModelCode: "gpt-test", DisplayName: "Bad Model", Capabilities: "streaming",
	}
	sealed, err := cipher.Encrypt("test-key")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	badCfg := &modelmod.ModelConfig{
		ID: uuid.NewString(), WorkspaceID: ws.ID, ProviderID: badProvider.ID, ModelID: badModel.ID,
		ModelCode: "gpt-test", DisplayName: "Bad Model",
		BaseURL: "http://127.0.0.1:1/v1", APIKeyCiphertext: sealed, APIKeyHint: "test…",
		Temperature: 0.2, MaxTokens: 128, Enabled: true,
	}

	for _, row := range []any{user, ws, provider, model, cfg, b, conv, badProvider, badModel, badCfg} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	configs := modelmod.NewService(db, cipher)
	bots := botmod.NewService(db, configs, nil)
	convs := convmod.NewService(db, bots)
	bots = botmod.NewService(db, configs, convs)
	wsSvc := wsmod.NewService(db)

	reg := gateway.NewRegistry()
	reg.Register(gateway.NewMockProvider())
	reg.Register(gateway.NewOpenAIProvider())

	return &fixture{
		svc:         NewService(convs, bots, configs, wsSvc, reg),
		convs:       convs,
		conv:        conv,
		wsID:        ws.ID,
		badConfigID: badCfg.ID,
		db:          db,
	}
}

func TestStreamRunsFullPipelineAndPersists(t *testing.T) {
	f := newFixture(t)

	var (
		events      []string
		deltas      int
		finalStatus string
	)

	err := f.svc.Stream(context.Background(), f.conv.ID, StreamInput{Content: "验证链路"}, func(event string, payload any) error {
		events = append(events, event)
		switch event {
		case "content_delta":
			deltas++
		case "message_complete":
			if m, ok := payload.(map[string]any); ok {
				finalStatus, _ = m["status"].(string)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	wantOrder := []string{"run_started", "message_start"}
	for i, want := range wantOrder {
		if i >= len(events) || events[i] != want {
			t.Fatalf("event %d = %q, want %q (all: %v)", i, safeIndex(events, i), want, events)
		}
	}
	if events[len(events)-1] != "done" {
		t.Fatalf("last event must be done, got %q", events[len(events)-1])
	}
	if deltas < 10 {
		t.Fatalf("expected many content deltas, got %d", deltas)
	}
	if finalStatus != "completed" {
		t.Fatalf("final status = %q, want completed", finalStatus)
	}

	msgs, _, err := f.convs.Messages(context.Background(), f.conv.ID, "", 20)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected 2 persisted messages, got %d", len(msgs))
	}
	if msgs[0].Role != "user" || msgs[0].Status != "completed" {
		t.Fatalf("user message not persisted correctly: %+v", msgs[0])
	}
	assistant := msgs[1]
	if assistant.Role != "assistant" || assistant.Status != "completed" {
		t.Fatalf("assistant message not finished correctly: %+v", assistant)
	}

	var textContent string
	var thinkingContent string
	for _, part := range assistant.Parts {
		switch part.PartType {
		case "text":
			textContent += part.Content
		case "thinking":
			thinkingContent += part.Content
		}
	}

	// Regression guard: streamed deltas must land in the text part only. A past
	// bug appended them to the thinking part, leaving the visible answer empty.
	if len(textContent) < 50 {
		t.Fatalf("assistant text part not persisted (len=%d, thinking=%d)", len(textContent), len(thinkingContent))
	}
	if strings.Contains(thinkingContent, "收到你的问题") {
		t.Fatalf("content deltas leaked into the thinking part: %q", thinkingContent)
	}
	if thinkingContent == "" {
		t.Fatal("thinking deltas should be persisted as a thinking part")
	}
	if assistant.TokenUsage == nil || assistant.TokenUsage.TotalTokens <= 0 {
		t.Fatalf("token usage not recorded: %+v", assistant.TokenUsage)
	}

	conv, err := f.convs.Get(context.Background(), f.conv.ID)
	if err != nil {
		t.Fatalf("Get conversation: %v", err)
	}
	if conv.Title == "新对话" {
		t.Fatal("conversation should be auto-titled from the first user message")
	}
}

func TestCancelStopsRunAndKeepsPartialContent(t *testing.T) {
	f := newFixture(t)

	runID := make(chan string, 1)
	done := make(chan error, 1)

	go func() {
		done <- f.svc.Stream(context.Background(), f.conv.ID, StreamInput{Content: "长一点的回答，方便中途取消"}, func(event string, payload any) error {
			if event == "run_started" {
				if m, ok := payload.(runStartedPayload); ok {
					select {
					case runID <- m.RunID:
					default:
					}
				}
			}
			return nil
		})
	}()

	var id string
	select {
	case id = <-runID:
	case <-time.After(5 * time.Second):
		t.Fatal("run did not start in time")
	}

	// Let a few deltas land, then cancel through the public API.
	time.Sleep(300 * time.Millisecond)
	if !f.svc.Cancel(context.Background(), id) {
		t.Fatal("Cancel should report true for an active run")
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Stream after cancel: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not stop after cancel")
	}

	msgs, _, err := f.convs.Messages(context.Background(), f.conv.ID, "", 20)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(msgs))
	}
	assistant := msgs[1]
	if assistant.Status != "cancelled" {
		t.Fatalf("status = %q, want cancelled", assistant.Status)
	}
	var partial string
	for _, part := range assistant.Parts {
		if part.PartType == "text" {
			partial += part.Content
		}
	}
	if partial == "" {
		t.Fatal("partial content must be preserved when cancelled")
	}
	if f.svc.Cancel(context.Background(), id) {
		t.Fatal("cancelling an unknown/finished run must report false")
	}
}

func safeIndex(items []string, i int) string {
	if i < len(items) {
		return items[i]
	}
	return "<missing>"
}
