package conversation

import (
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func costTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/cost.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&Conversation{}, &Message{}, &MessagePart{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// 会话总成本要一次聚合拿到，且只覆盖请求到的会话——不能靠逐行 SUM。
func TestConversationCostsAggregatesPerConversation(t *testing.T) {
	db := costTestDB(t)
	convA, convB, convC := uuid.NewString(), uuid.NewString(), uuid.NewString()

	seed := []Message{
		{ID: uuid.NewString(), ConversationID: convA, Role: "assistant", CostMicros: 1200},
		{ID: uuid.NewString(), ConversationID: convA, Role: "assistant", CostMicros: 800},
		{ID: uuid.NewString(), ConversationID: convB, Role: "assistant", CostMicros: 500},
		{ID: uuid.NewString(), ConversationID: convC, Role: "assistant", CostMicros: 999},
	}
	for i := range seed {
		if err := db.Create(&seed[i]).Error; err != nil {
			t.Fatalf("seed message: %v", err)
		}
	}

	got, err := conversationCosts(db, []string{convA, convB})
	if err != nil {
		t.Fatalf("conversationCosts: %v", err)
	}
	if got[convA] != 2000 {
		t.Fatalf("convA cost = %d, want 2000", got[convA])
	}
	if got[convB] != 500 {
		t.Fatalf("convB cost = %d, want 500", got[convB])
	}
	if _, ok := got[convC]; ok {
		t.Fatal("conversation not requested must not be aggregated")
	}
}

func TestConversationCostsEmptyAndUnknown(t *testing.T) {
	db := costTestDB(t)

	if got, err := conversationCosts(db, nil); err != nil || len(got) != 0 {
		t.Fatalf("nil ids should return empty map, got %v err=%v", got, err)
	}

	got, err := conversationCosts(db, []string{uuid.NewString()})
	if err != nil {
		t.Fatalf("unknown id: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("unknown conversation should have no row, got %v", got)
	}
}

// 没有成本列的历史消息应视为 0，而不是报错。
func TestConversationCostsTreatsNullAsZero(t *testing.T) {
	db := costTestDB(t)
	conv := uuid.NewString()
	if err := db.Create(&Message{ID: uuid.NewString(), ConversationID: conv, Role: "assistant"}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	got, err := conversationCosts(db, []string{conv})
	if err != nil {
		t.Fatalf("conversationCosts: %v", err)
	}
	if got[conv] != 0 {
		t.Fatalf("cost = %d, want 0", got[conv])
	}
}
