package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/platform/security"
)

func newRegistry(t *testing.T) (*Registry, *convmod.Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/t.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(
		&modelmod.Provider{}, &modelmod.Model{}, &modelmod.ModelConfig{},
		&botmod.Bot{}, &botmod.Revision{}, &convmod.Conversation{}, &convmod.Message{}, &convmod.MessagePart{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cipher, _ := security.NewCipher("test")
	configs := modelmod.NewService(db, cipher)
	bots := botmod.NewService(db, configs, nil)
	convs := convmod.NewService(db, bots)
	bots = botmod.NewService(db, configs, convs)

	return NewRegistry(bots, convs), convs, db
}

func seedBotAndConversation(t *testing.T, db *gorm.DB, convs *convmod.Service, ws, title string) *convmod.Conversation {
	t.Helper()
	b := &botmod.Bot{ID: uuid.NewString(), WorkspaceID: ws, Name: "技术分析专家", Avatar: "🧠", Description: "代码审查"}
	if err := db.Create(b).Error; err != nil {
		t.Fatalf("create bot: %v", err)
	}
	conv, err := convs.Create(context.Background(), ws, "u1", convmod.CreateInput{BotID: b.ID, Title: title})
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	msg, part, err := convs.CreateMessage(context.Background(), conv.ID, "", "user", "completed", "")
	if err != nil {
		t.Fatalf("create message: %v", err)
	}
	if err := convs.UpdatePart(context.Background(), part.ID, "这里提到了 Kubernetes 部署"); err != nil {
		t.Fatalf("fill: %v", err)
	}
	_ = msg
	return &convmod.Conversation{ID: conv.ID, WorkspaceID: ws}
}

// 工具清单必须稳定且包含四个只读工具。
func TestRegistryListsReadOnlyTools(t *testing.T) {
	reg, _, _ := newRegistry(t)
	items := reg.List()
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, item.Name)
		if len(item.Parameters) == 0 || !json.Valid(item.Parameters) {
			t.Fatalf("tool %s has invalid schema: %s", item.Name, item.Parameters)
		}
	}
	want := []string{"current_time", "get_conversation_messages", "list_bots", "search_conversations"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("tools = %v, want %v", names, want)
	}
}

func TestExecuteListBots(t *testing.T) {
	reg, convs, db := newRegistry(t)
	ws := "ws-1"
	seedBotAndConversation(t, db, convs, ws, "任意会话")

	res := reg.Execute(context.Background(), ws, Call{Name: "list_bots", Arguments: "{}"})
	if !res.OK {
		t.Fatalf("failed: %s", res.Err)
	}
	if !strings.Contains(res.Content, "技术分析专家") {
		t.Fatalf("bot not listed: %s", res.Content)
	}
}

func TestExecuteSearchConversations(t *testing.T) {
	reg, convs, db := newRegistry(t)
	ws := "ws-1"
	seedBotAndConversation(t, db, convs, ws, "Kubernetes 部署笔记")

	res := reg.Execute(context.Background(), ws, Call{Name: "search_conversations", Arguments: `{"query":"Kubernetes"}`})
	if !res.OK {
		t.Fatalf("failed: %s", res.Err)
	}
	if !strings.Contains(res.Content, "Kubernetes 部署笔记") {
		t.Fatalf("conversation not found: %s", res.Content)
	}
	if !strings.Contains(res.Content, "id=") {
		t.Fatalf("result should expose id for follow-up: %s", res.Content)
	}

	// 搜不到时给明确结论，而不是空串
	empty := reg.Execute(context.Background(), ws, Call{Name: "search_conversations", Arguments: `{"query":"不存在的词"}`})
	if !empty.OK || !strings.Contains(empty.Content, "没有") {
		t.Fatalf("empty search should explain itself: %+v", empty)
	}
}

// 越界读取必须被拒绝：工具是最容易被诱导去读别人数据的入口。
func TestExecuteRejectsCrossWorkspaceConversation(t *testing.T) {
	reg, convs, db := newRegistry(t)
	other := seedBotAndConversation(t, db, convs, "ws-other", "别人的会话")

	res := reg.Execute(context.Background(), "ws-1", Call{
		Name:      "get_conversation_messages",
		Arguments: `{"conversation_id":"` + other.ID + `"}`,
	})
	if res.OK {
		t.Fatal("cross-workspace read must be rejected")
	}
	if !strings.Contains(res.Err, "不属于当前工作空间") {
		t.Fatalf("unexpected error: %s", res.Err)
	}
}

func TestExecuteGetMessagesWithinWorkspace(t *testing.T) {
	reg, convs, db := newRegistry(t)
	ws := "ws-1"
	conv := seedBotAndConversation(t, db, convs, ws, "本空间会话")

	res := reg.Execute(context.Background(), ws, Call{
		Name:      "get_conversation_messages",
		Arguments: `{"conversation_id":"` + conv.ID + `"}`,
	})
	if !res.OK {
		t.Fatalf("failed: %s", res.Err)
	}
	if !strings.Contains(res.Content, "Kubernetes") {
		t.Fatalf("message content missing: %s", res.Content)
	}
}

func TestExecuteCurrentTime(t *testing.T) {
	reg, _, _ := newRegistry(t)
	res := reg.Execute(context.Background(), "ws-1", Call{Name: "current_time"})
	if !res.OK || res.Content == "" {
		t.Fatalf("current_time failed: %+v", res)
	}
}

// 未知工具要返回可用清单，让模型能自我纠正。
func TestExecuteUnknownTool(t *testing.T) {
	reg, _, _ := newRegistry(t)
	res := reg.Execute(context.Background(), "ws-1", Call{Name: "rm_rf", Arguments: "{}"})
	if res.OK {
		t.Fatal("unknown tool must fail")
	}
	if !strings.Contains(res.Err, "list_bots") {
		t.Fatalf("error should list available tools: %s", res.Err)
	}
}

func TestExecuteBadArguments(t *testing.T) {
	reg, _, _ := newRegistry(t)
	res := reg.Execute(context.Background(), "ws-1", Call{Name: "search_conversations", Arguments: "not-json"})
	if res.OK {
		t.Fatal("invalid json must fail")
	}
	// 空查询同样拒绝
	res = reg.Execute(context.Background(), "ws-1", Call{Name: "search_conversations", Arguments: `{"query":""}`})
	if res.OK {
		t.Fatal("empty query must fail")
	}
}

// 结果必须有长度上限：工具输出直接进 prompt。
func TestResultIsClipped(t *testing.T) {
	reg, _, _ := newRegistry(t)
	reg.maxResultRunes = 10
	long := strings.Repeat("字", 100)
	clipped := reg.clip(long)
	if len([]rune(clipped)) > 30 {
		t.Fatalf("clip failed: %d runes", len([]rune(clipped)))
	}
	if !strings.Contains(clipped, "已截断") {
		t.Fatalf("clip should say it truncated: %s", clipped)
	}
}
