package conversation

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func reviewTestService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	svc, db := softDeleteDB(t)
	return svc, db
}

func seedAssistantMessage(t *testing.T, svc *Service, db *gorm.DB, conv *Conversation, status string) *Message {
	t.Helper()
	msg := &Message{
		ID: uuid.NewString(), ConversationID: conv.ID, Role: "assistant",
		Status: status, ModelName: "麦浪演示模型", TotalTokens: 120,
		ReviewStatus: ReviewPending,
	}
	if err := db.Create(msg).Error; err != nil {
		t.Fatalf("create message: %v", err)
	}
	if err := db.Create(&MessagePart{
		ID: uuid.NewString(), MessageID: msg.ID, PartType: "text",
		Content: "这是一段待审核的回答内容，包含足够长的文本用于摘要。",
	}).Error; err != nil {
		t.Fatalf("create part: %v", err)
	}
	return msg
}

// 验收是独立事实：生成成功 ≠ 已被采纳。
func TestSetReviewRecordsAcceptance(t *testing.T) {
	svc, db := reviewTestService(t)
	ctx := context.Background()
	conv := seedConversation(t, svc, db, "ws-1")
	msg := seedAssistantMessage(t, svc, db, conv, "completed")

	dto, err := svc.SetReview(ctx, msg.ID, ReviewAccepted, "user-1", "")
	if err != nil {
		t.Fatalf("SetReview: %v", err)
	}
	if dto.ReviewStatus != ReviewAccepted {
		t.Fatalf("review status = %q", dto.ReviewStatus)
	}
	if dto.ReviewedAt == nil {
		t.Fatal("reviewed_at must be recorded")
	}
	// 生成状态不受审核影响
	if dto.Status != "completed" {
		t.Fatalf("message status changed by review: %q", dto.Status)
	}

	var stored Message
	if err := db.First(&stored, "id = ?", msg.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if stored.ReviewedBy != "user-1" {
		t.Fatalf("reviewer not recorded: %q", stored.ReviewedBy)
	}
}

func TestSetReviewRejectsInvalidStatus(t *testing.T) {
	svc, db := reviewTestService(t)
	ctx := context.Background()
	conv := seedConversation(t, svc, db, "ws-1")
	msg := seedAssistantMessage(t, svc, db, conv, "completed")

	for _, bad := range []string{"", "approved", "acceptedd", "pending", "done"} {
		if _, err := svc.SetReview(ctx, msg.ID, bad, "u", ""); err == nil {
			t.Fatalf("status %q should be rejected", bad)
		}
	}
}

// 只有助手回答能审核；用户消息不该进入验收流程。
func TestSetReviewRejectsUserMessage(t *testing.T) {
	svc, db := reviewTestService(t)
	ctx := context.Background()
	conv := seedConversation(t, svc, db, "ws-1")

	user := &Message{ID: uuid.NewString(), ConversationID: conv.ID, Role: "user", Status: "completed", ReviewStatus: ReviewNone}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.SetReview(ctx, user.ID, ReviewAccepted, "u", ""); err == nil {
		t.Fatal("user message must not be reviewable")
	}
}

// 生成中/失败的回答不能被验收——还没产出的东西谈不上采纳。
func TestSetReviewRejectsUnfinished(t *testing.T) {
	svc, db := reviewTestService(t)
	ctx := context.Background()
	conv := seedConversation(t, svc, db, "ws-1")

	for _, status := range []string{"streaming", "pending", "failed"} {
		msg := seedAssistantMessage(t, svc, db, conv, status)
		if _, err := svc.SetReview(ctx, msg.ID, ReviewAccepted, "u", ""); err == nil {
			t.Fatalf("message with status %q must not be reviewable", status)
		}
	}
}

// 已停止的回答可以验收：内容确实部分产出，人可以选择接受。
func TestSetReviewAllowsCancelled(t *testing.T) {
	svc, db := reviewTestService(t)
	conv := seedConversation(t, svc, db, "ws-1")
	msg := seedAssistantMessage(t, svc, db, conv, "cancelled")

	if _, err := svc.SetReview(context.Background(), msg.ID, ReviewAccepted, "u", ""); err != nil {
		t.Fatalf("cancelled answer should be reviewable: %v", err)
	}
}

func TestSetReviewUnknownMessage(t *testing.T) {
	svc, _ := reviewTestService(t)
	if _, err := svc.SetReview(context.Background(), "nope", ReviewAccepted, "u", ""); err == nil {
		t.Fatal("unknown message must fail")
	}
}

// 收件箱只收本空间、未删除会话的待审核回答，且摘要不含 markdown 记号。
func TestListPendingReviewsScopeAndExcerpt(t *testing.T) {
	svc, db := reviewTestService(t)
	ctx := context.Background()

	convA := seedConversation(t, svc, db, "ws-1")
	msgA := seedAssistantMessage(t, svc, db, convA, "completed")

	// 另一个空间
	convB := seedConversation(t, svc, db, "ws-2")
	seedAssistantMessage(t, svc, db, convB, "completed")

	// 已审核的不该出现
	convC := seedConversation(t, svc, db, "ws-1")
	msgC := seedAssistantMessage(t, svc, db, convC, "completed")
	if _, err := svc.SetReview(ctx, msgC.ID, ReviewAccepted, "u", ""); err != nil {
		t.Fatalf("review: %v", err)
	}

	items, err := svc.ListPendingReviews(ctx, "ws-1", 20)
	if err != nil {
		t.Fatalf("ListPendingReviews: %v", err)
	}
	if len(items) != 1 || items[0].MessageID != msgA.ID {
		t.Fatalf("unexpected pending set: %+v", items)
	}
	if items[0].ConversationTitle == "" || items[0].BotName == "" {
		t.Fatalf("inbox item missing context: %+v", items[0])
	}
	if strings.Contains(items[0].Excerpt, "**") || items[0].Excerpt == "" {
		t.Fatalf("excerpt should be plain text, got %q", items[0].Excerpt)
	}

	// 删除会话后，它的待审核项也应从收件箱消失
	if err := svc.Delete(ctx, convA.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	items, err = svc.ListPendingReviews(ctx, "ws-1", 20)
	if err != nil {
		t.Fatalf("ListPendingReviews after delete: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("trashed conversation still in inbox: %+v", items)
	}
}

func TestCountPendingReviews(t *testing.T) {
	svc, db := reviewTestService(t)
	ctx := context.Background()
	conv := seedConversation(t, svc, db, "ws-1")
	seedAssistantMessage(t, svc, db, conv, "completed")
	seedAssistantMessage(t, svc, db, conv, "completed")

	n, err := svc.CountPendingReviews(ctx, "ws-1")
	if err != nil {
		t.Fatalf("CountPendingReviews: %v", err)
	}
	if n != 2 {
		t.Fatalf("count = %d, want 2", n)
	}
	if n2, _ := svc.CountPendingReviews(ctx, "ws-other"); n2 != 0 {
		t.Fatalf("other workspace count = %d", n2)
	}
}

// 驳回原因要能存下来，供回溯「当时为什么不要」。
func TestSetReviewPersistsNote(t *testing.T) {
	svc, db := reviewTestService(t)
	ctx := context.Background()
	conv := seedConversation(t, svc, db, "ws-1")
	msg := seedAssistantMessage(t, svc, db, conv, "completed")

	dto, err := svc.SetReview(ctx, msg.ID, ReviewRejected, "u", "数据来源缺失，结论下得太满")
	if err != nil {
		t.Fatalf("SetReview: %v", err)
	}
	if dto.ReviewStatus != ReviewRejected {
		t.Fatalf("status = %q", dto.ReviewStatus)
	}
	if dto.ReviewNote != "数据来源缺失，结论下得太满" {
		t.Fatalf("note = %q", dto.ReviewNote)
	}

	var stored Message
	if err := db.First(&stored, "id = ?", msg.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if stored.ReviewNote == "" {
		t.Fatal("note not persisted")
	}
}

// 采纳不需要理由：即使传了 note 也要被清空，避免语义含混。
func TestAcceptClearsNote(t *testing.T) {
	svc, db := reviewTestService(t)
	ctx := context.Background()
	conv := seedConversation(t, svc, db, "ws-1")
	msg := seedAssistantMessage(t, svc, db, conv, "completed")

	dto, err := svc.SetReview(ctx, msg.ID, ReviewAccepted, "u", "这段本来想写的理由")
	if err != nil {
		t.Fatalf("SetReview: %v", err)
	}
	if dto.ReviewNote != "" {
		t.Fatalf("accepted review must not keep a note, got %q", dto.ReviewNote)
	}
}

// 原因长度要有限制，避免把整篇文章塞进备注。
func TestReviewNoteLengthLimit(t *testing.T) {
	svc, db := reviewTestService(t)
	ctx := context.Background()
	conv := seedConversation(t, svc, db, "ws-1")
	msg := seedAssistantMessage(t, svc, db, conv, "completed")

	long := strings.Repeat("字", maxReviewNoteRunes+1)
	if _, err := svc.SetReview(ctx, msg.ID, ReviewRejected, "u", long); err == nil {
		t.Fatal("oversized note must be rejected")
	}

	// 边界内可以
	ok := strings.Repeat("字", maxReviewNoteRunes)
	if _, err := svc.SetReview(ctx, msg.ID, ReviewRejected, "u", ok); err != nil {
		t.Fatalf("note at the limit should pass: %v", err)
	}
}

// 空白 note 按空处理，不写入空格。
func TestReviewNoteTrimmed(t *testing.T) {
	svc, db := reviewTestService(t)
	ctx := context.Background()
	conv := seedConversation(t, svc, db, "ws-1")
	msg := seedAssistantMessage(t, svc, db, conv, "completed")

	dto, err := svc.SetReview(ctx, msg.ID, ReviewRejected, "u", "   ")
	if err != nil {
		t.Fatalf("SetReview: %v", err)
	}
	if dto.ReviewNote != "" {
		t.Fatalf("whitespace note should be empty, got %q", dto.ReviewNote)
	}
}
