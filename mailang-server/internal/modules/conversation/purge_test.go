package conversation

import (
	"context"
	"testing"
)

// testRun 是 ai_run 的最小本地映射。
//
// 不能 import chat 包：chat 依赖 conversation，测试里反向引用会形成 import cycle。
// 这里只需要一行 run 来验证「purge 不留孤儿」。
type testRun struct {
	ID             string `gorm:"type:varchar(36);primaryKey"`
	ConversationID string `gorm:"type:varchar(36);index"`
	MessageID      string `gorm:"type:varchar(36)"`
	Status         string `gorm:"type:varchar(16)"`
}

func (testRun) TableName() string { return "ai_run" }

// 彻底删除必须真的清空：会话、消息、part、run 一条不留。
func TestPurgeRemovesEverything(t *testing.T) {
	svc, db := softDeleteDB(t)
	ctx := context.Background()
	conv := seedConversation(t, svc, db, "ws-1")

	// 造一条运行记录，验证 purge 不会留下孤儿
	if err := db.AutoMigrate(&testRun{}); err != nil {
		t.Fatalf("migrate ai_run: %v", err)
	}
	run := &testRun{ID: "run-1", ConversationID: conv.ID, MessageID: "m1", Status: "completed"}
	if err := db.Create(run).Error; err != nil {
		t.Fatalf("create run: %v", err)
	}

	if err := svc.Delete(ctx, conv.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := svc.Purge(ctx, conv.ID); err != nil {
		t.Fatalf("Purge: %v", err)
	}

	// 会话彻底消失（连 Unscoped 也查不到）
	var convCount int64
	if err := db.Unscoped().Model(&Conversation{}).Where("id = ?", conv.ID).Count(&convCount).Error; err != nil {
		t.Fatalf("count conversation: %v", err)
	}
	if convCount != 0 {
		t.Fatalf("conversation row survived purge: %d", convCount)
	}

	var msgCount int64
	if err := db.Unscoped().Model(&Message{}).Where("conversation_id = ?", conv.ID).Count(&msgCount).Error; err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if msgCount != 0 {
		t.Fatalf("messages survived purge: %d", msgCount)
	}

	var partCount int64
	if err := db.Unscoped().Model(&MessagePart{}).Where("content = ?", "重要内容").Count(&partCount).Error; err != nil {
		t.Fatalf("count parts: %v", err)
	}
	if partCount != 0 {
		t.Fatalf("parts survived purge: %d", partCount)
	}

	var runCount int64
	if err := db.Model(&testRun{}).Where("conversation_id = ?", conv.ID).Count(&runCount).Error; err != nil {
		t.Fatalf("count runs: %v", err)
	}
	if runCount != 0 {
		t.Fatalf("orphan runs survived purge: %d", runCount)
	}

	// 回收站里也不该再有
	deleted, err := svc.ListDeleted(ctx, "ws-1", 10)
	if err != nil {
		t.Fatalf("ListDeleted: %v", err)
	}
	if len(deleted) != 0 {
		t.Fatalf("purged conversation still in recycle bin: %+v", deleted)
	}
}

// 没进回收站就直接 purge 必须被拒绝：防止一步误删无法恢复。
func TestPurgeRejectsLiveConversation(t *testing.T) {
	svc, db := softDeleteDB(t)
	ctx := context.Background()
	conv := seedConversation(t, svc, db, "ws-1")

	if err := svc.Purge(ctx, conv.ID); err == nil {
		t.Fatal("purging a live conversation must be rejected")
	}

	// 数据必须完好
	msgs, _, err := svc.Messages(ctx, conv.ID, "", 10)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("live conversation damaged by rejected purge: %+v", msgs)
	}
}

func TestPurgeUnknownId(t *testing.T) {
	svc, _ := softDeleteDB(t)
	if err := svc.Purge(context.Background(), "no-such-id"); err == nil {
		t.Fatal("purging an unknown id must fail")
	}
}

// purge 之后再恢复必须失败——它已经不是「已删除」，而是不存在。
func TestPurgeMakesRestoreImpossible(t *testing.T) {
	svc, db := softDeleteDB(t)
	ctx := context.Background()
	conv := seedConversation(t, svc, db, "ws-1")

	if err := svc.Delete(ctx, conv.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := svc.Purge(ctx, conv.ID); err != nil {
		t.Fatalf("Purge: %v", err)
	}
	if _, err := svc.Restore(ctx, conv.ID); err == nil {
		t.Fatal("restoring a purged conversation must fail")
	}
}

// 清空回收站：只销毁已软删除的，在用会话必须毫发无损。
func TestPurgeAllOnlyTouchesTrash(t *testing.T) {
	svc, db := softDeleteDB(t)
	ctx := context.Background()
	if err := db.AutoMigrate(&testRun{}); err != nil {
		t.Fatalf("migrate ai_run: %v", err)
	}

	live := seedConversation(t, svc, db, "ws-1")
	trashA := seedConversation(t, svc, db, "ws-1")
	trashB := seedConversation(t, svc, db, "ws-1")
	otherWS := seedConversation(t, svc, db, "ws-2")

	for _, c := range []*Conversation{trashA, trashB, otherWS} {
		if err := svc.Delete(ctx, c.ID); err != nil {
			t.Fatalf("Delete %s: %v", c.ID, err)
		}
	}
	for _, id := range []string{trashA.ID, otherWS.ID} {
		if err := db.Create(&testRun{ID: "run-" + id, ConversationID: id, Status: "completed"}).Error; err != nil {
			t.Fatalf("create run: %v", err)
		}
	}

	n, err := svc.PurgeAll(ctx, "ws-1")
	if err != nil {
		t.Fatalf("PurgeAll: %v", err)
	}
	if n != 2 {
		t.Fatalf("purged %d conversations, want 2 (only this workspace)", n)
	}

	// 在用的必须还在，历史完整
	msgs, _, err := svc.Messages(ctx, live.ID, "", 10)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("live conversation damaged: %+v", msgs)
	}

	// 另一个工作空间的回收站不受影响
	left, err := svc.ListDeleted(ctx, "ws-2", 10)
	if err != nil {
		t.Fatalf("ListDeleted ws-2: %v", err)
	}
	if len(left) != 1 || left[0].ID != otherWS.ID {
		t.Fatalf("other workspace trash was touched: %+v", left)
	}

	// 被销毁的两条：连 run 都不留
	var runCount int64
	if err := db.Model(&testRun{}).Where("conversation_id IN ?", []string{trashA.ID, trashB.ID}).Count(&runCount).Error; err != nil {
		t.Fatalf("count runs: %v", err)
	}
	if runCount != 0 {
		t.Fatalf("orphan runs left after purge all: %d", runCount)
	}

	// 本工作空间回收站已空
	empty, err := svc.ListDeleted(ctx, "ws-1", 10)
	if err != nil {
		t.Fatalf("ListDeleted ws-1: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("trash not emptied: %+v", empty)
	}
}

func TestPurgeAllEmptyTrashIsNoop(t *testing.T) {
	svc, _ := softDeleteDB(t)
	n, err := svc.PurgeAll(context.Background(), "ws-empty")
	if err != nil {
		t.Fatalf("PurgeAll on empty trash: %v", err)
	}
	if n != 0 {
		t.Fatalf("purged %d, want 0", n)
	}
}
