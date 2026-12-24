package conversation

import (
	"context"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func softDeleteDB(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/sd.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&Conversation{}, &Message{}, &MessagePart{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewService(db, nil), db
}

func seedConversation(t *testing.T, svc *Service, db *gorm.DB, wsID string) *Conversation {
	t.Helper()
	conv := &Conversation{
		ID: uuid.NewString(), WorkspaceID: wsID, BotID: "bot-1",
		BotName: "技术分析专家", BotAvatar: "🧠", UserID: "u1", Title: "待删除的会话",
	}
	if err := db.Create(conv).Error; err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	msg := &Message{ID: uuid.NewString(), ConversationID: conv.ID, Role: "user", Status: "completed"}
	if err := db.Create(msg).Error; err != nil {
		t.Fatalf("create message: %v", err)
	}
	part := &MessagePart{ID: uuid.NewString(), MessageID: msg.ID, PartType: "text", Content: "重要内容"}
	if err := db.Create(part).Error; err != nil {
		t.Fatalf("create part: %v", err)
	}
	return conv
}

// 删除必须是可恢复的：会话消失，但消息与 part 原样保留。
func TestDeleteIsRecoverable(t *testing.T) {
	svc, db := softDeleteDB(t)
	ctx := context.Background()
	ws := "ws-1"
	conv := seedConversation(t, svc, db, ws)

	if err := svc.Delete(ctx, conv.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	// 1) 普通查询看不到
	if _, err := svc.Get(ctx, conv.ID); err == nil {
		t.Fatal("deleted conversation must be hidden from normal queries")
	}
	list, err := svc.List(ctx, ws, "", "", 10)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("deleted conversation still in list: %+v", list)
	}

	// 2) 数据还在（消息未被级联删除）
	var msgCount int64
	if err := db.Model(&Message{}).Where("conversation_id = ?", conv.ID).Count(&msgCount).Error; err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if msgCount != 1 {
		t.Fatalf("messages were cascade-deleted: %d", msgCount)
	}
	var part MessagePart
	if err := db.First(&part, "content = ?", "重要内容").Error; err != nil {
		t.Fatalf("part lost on delete: %v", err)
	}

	// 3) 回收站能看到
	deleted, err := svc.ListDeleted(ctx, ws, 10)
	if err != nil {
		t.Fatalf("ListDeleted: %v", err)
	}
	if len(deleted) != 1 || deleted[0].ID != conv.ID {
		t.Fatalf("recycle bin content wrong: %+v", deleted)
	}
	if deleted[0].DeletedAt == nil {
		t.Fatal("deleted_at should be reported in the recycle bin")
	}
	// 回收站里的消息数必须是真实的：显示 0 会让人误以为历史已被清空。
	if deleted[0].MessageCount != 1 {
		t.Fatalf("recycle bin message_count = %d, want 1", deleted[0].MessageCount)
	}

	// 4) 恢复后可见，且历史完整
	restored, err := svc.Restore(ctx, conv.ID)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored.ID != conv.ID {
		t.Fatalf("restored wrong conversation: %s", restored.ID)
	}
	if restored.BotName != "技术分析专家" {
		t.Fatalf("snapshot lost after restore: %q", restored.BotName)
	}

	msgs, _, err := svc.Messages(ctx, conv.ID, "", 10)
	if err != nil {
		t.Fatalf("Messages after restore: %v", err)
	}
	if len(msgs) != 1 || len(msgs[0].Parts) != 1 || msgs[0].Parts[0].Content != "重要内容" {
		t.Fatalf("history incomplete after restore: %+v", msgs)
	}

	after, err := svc.ListDeleted(ctx, ws, 10)
	if err != nil {
		t.Fatalf("ListDeleted after restore: %v", err)
	}
	if len(after) != 0 {
		t.Fatalf("restored conversation still in recycle bin: %+v", after)
	}
}

// 恢复一个没被删除（或不存在）的会话要明确报错，而不是静默成功。
func TestRestoreRejectsNonDeleted(t *testing.T) {
	svc, db := softDeleteDB(t)
	ctx := context.Background()
	conv := seedConversation(t, svc, db, "ws-1")

	if _, err := svc.Restore(ctx, conv.ID); err == nil {
		t.Fatal("restoring a live conversation must fail")
	}
	if _, err := svc.Restore(ctx, uuid.NewString()); err == nil {
		t.Fatal("restoring an unknown id must fail")
	}
}

// 删除两次不应互相影响；第二次应因为“已删除”而找不到。
func TestDeleteTwiceIsIdempotentButHidden(t *testing.T) {
	svc, db := softDeleteDB(t)
	ctx := context.Background()
	conv := seedConversation(t, svc, db, "ws-1")

	if err := svc.Delete(ctx, conv.ID); err != nil {
		t.Fatalf("first Delete: %v", err)
	}
	if err := svc.Delete(ctx, conv.ID); err == nil {
		t.Fatal("deleting an already-deleted conversation should return not found")
	}
}
