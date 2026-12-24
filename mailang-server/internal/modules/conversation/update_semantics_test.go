package conversation_test

import (
	"context"
	"log"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/mailang/mailang-server/internal/modules/bot"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
)

func openConvDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/conv.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&convmod.Conversation{}, &convmod.Message{}, &convmod.MessagePart{},
		&bot.Bot{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// 会话更新不能把别处的改动覆盖回去。
//
// 真实场景：发消息时 TouchConversation 会更新 last_message_preview /
// last_message_at（以及自动标题），用户同时在改 pinned / title。
// 如果 Update 用 Save(整行) 写回，就会出现「丢失更新」：
// 后写的一方把对方刚写的值盖回去。
//
// 典型表现：侧栏摘要刚更新成新内容，用户改一下置顶，
// 摘要又变回旧内容。
//
// 断言方式：抓下 Update 实际发出的 SQL，检查它**只写请求的列**。
// 这比模拟并发更直接：整行 Save 必然带上 last_message_preview。
func TestUpdateOnlyWritesRequestedColumns(t *testing.T) {
	db := openConvDB(t)
	ctx := context.Background()
	svc := convmod.NewService(db, nil)

	conv := &convmod.Conversation{
		ID:                 uuid.NewString(),
		WorkspaceID:        "ws-a",
		BotID:              "bot-1",
		BotName:            "Bot",
		UserID:             "user-1",
		Title:              "初始标题",
		ModelConfigID:      "cfg-1",
		LastMessagePreview: "旧摘要",
	}
	if err := db.Create(conv).Error; err != nil {
		t.Fatalf("seed conversation: %v", err)
	}

	// 抓 SQL：只在更新期间记录。
	var captured []string
	logger := logger.New(log.New(&writerFunc{fn: func(s string) { captured = append(captured, s) }}, "", 0), logger.Config{
		LogLevel: logger.Info,
	})
	db.Logger = logger

	if _, err := svc.Update(ctx, conv.ID, convmod.UpdateInput{Pinned: boolPtr(true)}); err != nil {
		t.Fatalf("update pinned: %v", err)
	}

	var updateSQL string
	for _, line := range captured {
		if strings.Contains(line, "UPDATE") && strings.Contains(line, "ai_conversation") {
			updateSQL = line
		}
	}
	if updateSQL == "" {
		t.Fatalf("no UPDATE statement captured; got %v", captured)
	}
	// 只改 pinned，就不该碰到预览与标题。
	for _, forbidden := range []string{"last_message_preview", "last_message_at", "`title`"} {
		if strings.Contains(updateSQL, forbidden) {
			t.Fatalf("UPDATE touched %s, which it was not asked to change: %s", forbidden, updateSQL)
		}
	}
	if !strings.Contains(updateSQL, "pinned") {
		t.Fatalf("UPDATE did not touch pinned: %s", updateSQL)
	}
}

// 模拟真实交错：读出来之后、写回去之前，另一处改了预览。
//
// 这条直接复现丢失更新：旧实现 Save(整行) 会把预览写回旧值；
// 新实现只写被请求的列，预览不受影响。
func TestUpdateDoesNotOverwriteConcurrentFields(t *testing.T) {
	db := openConvDB(t)
	ctx := context.Background()
	svc := convmod.NewService(db, nil)

	conv := &convmod.Conversation{
		ID:                 uuid.NewString(),
		WorkspaceID:        "ws-a",
		BotID:              "bot-1",
		BotName:            "Bot",
		UserID:             "user-1",
		Title:              "初始标题",
		LastMessagePreview: "旧摘要",
	}
	if err := db.Create(conv).Error; err != nil {
		t.Fatalf("seed conversation: %v", err)
	}

	// 另一个请求（发消息）更新了预览。
	if err := db.Model(&convmod.Conversation{}).Where("id = ?", conv.ID).
		Update("last_message_preview", "新消息摘要").Error; err != nil {
		t.Fatalf("touch preview: %v", err)
	}

	// 现在调 Update（只改 pinned）。
	// 旧实现：Get 拿到旧对象 → 整行 Save → 预览被写回「旧摘要」。
	// 新实现：只 UPDATE pinned 这一列 → 预览保持「新消息摘要」。
	if _, err := svc.Update(ctx, conv.ID, convmod.UpdateInput{Pinned: boolPtr(true)}); err != nil {
		t.Fatalf("update pinned: %v", err)
	}

	var row convmod.Conversation
	if err := db.First(&row, "id = ?", conv.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.LastMessagePreview != "新消息摘要" {
		t.Fatalf("preview lost: %q", row.LastMessagePreview)
	}
	if !row.Pinned {
		t.Fatal("pinned was not applied")
	}
}

// 未传的字段一律不动。
func TestUpdateOnlyTouchesProvidedFields(t *testing.T) {
	db := openConvDB(t)
	ctx := context.Background()
	svc := convmod.NewService(db, nil)

	conv := &convmod.Conversation{
		ID:            uuid.NewString(),
		WorkspaceID:   "ws-a",
		BotID:         "bot-1",
		Title:         "原标题",
		ModelConfigID: "cfg-1",
		Pinned:        true,
	}
	if err := db.Create(conv).Error; err != nil {
		t.Fatalf("seed conversation: %v", err)
	}

	// 只改标题。
	dto, err := svc.Update(ctx, conv.ID, convmod.UpdateInput{Title: strPtr("新标题")})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if dto.Title != "新标题" {
		t.Fatalf("title = %q", dto.Title)
	}
	if dto.ModelConfigID != "cfg-1" {
		t.Fatalf("model_config_id should be untouched, got %q", dto.ModelConfigID)
	}
	if !dto.Pinned {
		t.Fatal("pinned should be untouched")
	}
}

// 显式传空串 = 清空（模型配置这类字段允许空）。
func TestUpdateExplicitEmptyClearsField(t *testing.T) {
	db := openConvDB(t)
	ctx := context.Background()
	svc := convmod.NewService(db, nil)

	conv := &convmod.Conversation{
		ID:            uuid.NewString(),
		WorkspaceID:   "ws-a",
		BotID:         "bot-1",
		Title:         "标题",
		ModelConfigID: "cfg-1",
	}
	if err := db.Create(conv).Error; err != nil {
		t.Fatalf("seed conversation: %v", err)
	}

	dto, err := svc.Update(ctx, conv.ID, convmod.UpdateInput{ModelConfigID: strPtr("")})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if dto.ModelConfigID != "" {
		t.Fatalf("model_config_id should be cleared, got %q", dto.ModelConfigID)
	}
	if dto.Title != "标题" {
		t.Fatalf("title should be untouched, got %q", dto.Title)
	}
}

// 空标题必须被拒绝：会话列表靠标题区分，空标题会让侧栏出现一排无名项。
func TestUpdateRejectsEmptyTitle(t *testing.T) {
	db := openConvDB(t)
	ctx := context.Background()
	svc := convmod.NewService(db, nil)

	conv := &convmod.Conversation{
		ID: uuid.NewString(), WorkspaceID: "ws-a", BotID: "bot-1", Title: "原标题",
	}
	if err := db.Create(conv).Error; err != nil {
		t.Fatalf("seed conversation: %v", err)
	}

	if _, err := svc.Update(ctx, conv.ID, convmod.UpdateInput{Title: strPtr("   ")}); err == nil {
		t.Fatal("empty title must be rejected")
	}
	// 原值不受影响。
	var row convmod.Conversation
	if err := db.First(&row, "id = ?", conv.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.Title != "原标题" {
		t.Fatalf("title changed to %q", row.Title)
	}
}

// 什么都没传时不应写库，也不应报错。
func TestUpdateWithNoFieldsIsNoop(t *testing.T) {
	db := openConvDB(t)
	ctx := context.Background()
	svc := convmod.NewService(db, nil)

	conv := &convmod.Conversation{
		ID: uuid.NewString(), WorkspaceID: "ws-a", BotID: "bot-1", Title: "标题",
	}
	if err := db.Create(conv).Error; err != nil {
		t.Fatalf("seed conversation: %v", err)
	}
	before := conv.UpdatedAt

	dto, err := svc.Update(ctx, conv.ID, convmod.UpdateInput{})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if dto.Title != "标题" {
		t.Fatalf("title = %q", dto.Title)
	}
	var row convmod.Conversation
	if err := db.First(&row, "id = ?", conv.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !row.UpdatedAt.Equal(before) {
		t.Fatalf("row was written despite no fields provided")
	}
}

// writerFunc 把 logger 输出收集到切片。
type writerFunc struct{ fn func(string) }

func (w *writerFunc) Write(p []byte) (int, error) {
	w.fn(string(p))
	return len(p), nil
}

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }
