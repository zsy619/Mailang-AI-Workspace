package maintenance

import (
	"context"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type conv struct {
	ID          string `gorm:"type:varchar(36);primaryKey"`
	WorkspaceID string `gorm:"type:varchar(36)"`
	Title       string `gorm:"type:varchar(255)"`
	DeletedAt   *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (conv) TableName() string { return "ai_conversation" }

type msg struct {
	ID             string `gorm:"type:varchar(36);primaryKey"`
	ConversationID string `gorm:"type:varchar(36)"`
	Status         string `gorm:"type:varchar(16)"`
	Error          string `gorm:"type:varchar(512)"`
	UpdatedAt      time.Time
}

func (msg) TableName() string { return "ai_message" }

type part struct {
	ID        string `gorm:"type:varchar(36);primaryKey"`
	MessageID string `gorm:"type:varchar(36)"`
	Content   string `gorm:"type:text"`
}

func (part) TableName() string { return "ai_message_part" }

type run struct {
	ID             string `gorm:"type:varchar(36);primaryKey"`
	ConversationID string `gorm:"type:varchar(36)"`
	Status         string `gorm:"type:varchar(16)"`
}

func (run) TableName() string { return "ai_run" }

func janitorDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/j.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&conv{}, &msg{}, &part{}, &run{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func mustCreate(t *testing.T, db *gorm.DB, row any) {
	t.Helper()
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("create %T: %v", row, err)
	}
}

// 孤儿 run 没有用户内容，任何情况下都该清掉。
func TestJanitorRemovesOrphanRuns(t *testing.T) {
	db := janitorDB(t)
	ctx := context.Background()

	live := &conv{ID: uuid.NewString(), WorkspaceID: "ws", Title: "在用"}
	mustCreate(t, db, live)
	mustCreate(t, db, &run{ID: "r-live", ConversationID: live.ID, Status: "completed"})
	mustCreate(t, db, &run{ID: "r-orphan", ConversationID: "gone-conv", Status: "completed"})

	j := New(db, 30)
	stats, err := j.Run(ctx, false)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if stats.OrphanRuns != 1 {
		t.Fatalf("orphan runs removed = %d, want 1", stats.OrphanRuns)
	}

	var remaining int64
	db.Model(&run{}).Count(&remaining)
	if remaining != 1 {
		t.Fatalf("remaining runs = %d, want 1 (only the live one)", remaining)
	}
	var kept run
	if err := db.First(&kept, "id = ?", "r-live").Error; err != nil {
		t.Fatalf("live run was deleted: %v", err)
	}
}

// 保留期：过期的回收站会话被销毁，未过期与在用的必须保留。
func TestJanitorPurgesOnlyExpiredTrash(t *testing.T) {
	db := janitorDB(t)
	ctx := context.Background()

	old := time.Now().UTC().AddDate(0, 0, -40)
	recent := time.Now().UTC().AddDate(0, 0, -3)

	liveConv := &conv{ID: uuid.NewString(), WorkspaceID: "ws", Title: "在用"}
	oldConv := &conv{ID: uuid.NewString(), WorkspaceID: "ws", Title: "40天前删的", DeletedAt: &old}
	recentConv := &conv{ID: uuid.NewString(), WorkspaceID: "ws", Title: "3天前删的", DeletedAt: &recent}
	for _, c := range []*conv{liveConv, oldConv, recentConv} {
		mustCreate(t, db, c)
	}

	// 过期会话带消息/part/run
	oldMsg := &msg{ID: uuid.NewString(), ConversationID: oldConv.ID, Status: "completed"}
	mustCreate(t, db, oldMsg)
	mustCreate(t, db, &part{ID: uuid.NewString(), MessageID: oldMsg.ID, Content: "该消失的内容"})
	mustCreate(t, db, &run{ID: "r-old", ConversationID: oldConv.ID, Status: "completed"})

	// 近期回收站会话也要保留内容
	recentMsg := &msg{ID: uuid.NewString(), ConversationID: recentConv.ID, Status: "completed"}
	mustCreate(t, db, recentMsg)
	mustCreate(t, db, &part{ID: uuid.NewString(), MessageID: recentMsg.ID, Content: "该保留的内容"})

	j := New(db, 30)
	stats, err := j.Run(ctx, false)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if stats.ExpiredTrash != 1 {
		t.Fatalf("expired trash = %d, want 1", stats.ExpiredTrash)
	}
	if stats.PurgedMessages != 1 || stats.PurgedParts != 1 || stats.PurgedRuns != 1 {
		t.Fatalf("cascade counts wrong: %+v", stats)
	}

	var convCount, msgCount, partCount int64
	db.Model(&conv{}).Count(&convCount)
	db.Model(&msg{}).Count(&msgCount)
	db.Model(&part{}).Count(&partCount)
	if convCount != 2 {
		t.Fatalf("conversations left = %d, want 2 (live + recent trash)", convCount)
	}
	if msgCount != 1 || partCount != 1 {
		t.Fatalf("recent trash content damaged: msgs=%d parts=%d", msgCount, partCount)
	}

	var keptPart part
	if err := db.First(&keptPart, "content = ?", "该保留的内容").Error; err != nil {
		t.Fatalf("recent trash part was removed: %v", err)
	}
}

// dry run 只能看不能改。
func TestJanitorDryRunChangesNothing(t *testing.T) {
	db := janitorDB(t)
	ctx := context.Background()

	old := time.Now().UTC().AddDate(0, 0, -60)
	c := &conv{ID: uuid.NewString(), WorkspaceID: "ws", Title: "很久以前删的", DeletedAt: &old}
	mustCreate(t, db, c)
	mustCreate(t, db, &run{ID: "r-orphan", ConversationID: "gone", Status: "completed"})

	j := New(db, 30)
	stats, err := j.Run(ctx, true)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if stats.ExpiredTrash != 1 || stats.OrphanRuns != 1 {
		t.Fatalf("dry run stats = %+v", stats)
	}

	var convCount, runCount int64
	db.Model(&conv{}).Count(&convCount)
	db.Model(&run{}).Count(&runCount)
	if convCount != 1 || runCount != 1 {
		t.Fatalf("dry run mutated data: convs=%d runs=%d", convCount, runCount)
	}
}

// 保留期为 0 时应关闭回收站清理，但孤儿 run 仍然清理。
func TestJanitorRetentionZeroDisablesTrashPurge(t *testing.T) {
	db := janitorDB(t)
	ctx := context.Background()

	old := time.Now().UTC().AddDate(0, 0, -365)
	mustCreate(t, db, &conv{ID: uuid.NewString(), WorkspaceID: "ws", DeletedAt: &old})
	mustCreate(t, db, &run{ID: "r-orphan", ConversationID: "gone", Status: "completed"})

	j := New(db, 0)
	stats, err := j.Run(ctx, false)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if stats.ExpiredTrash != 0 {
		t.Fatalf("trash purge should be disabled, got %d", stats.ExpiredTrash)
	}
	if stats.OrphanRuns != 1 {
		t.Fatalf("orphan cleanup should still run, got %d", stats.OrphanRuns)
	}
	var convCount int64
	db.Model(&conv{}).Count(&convCount)
	if convCount != 1 {
		t.Fatalf("conversation removed despite disabled retention: %d", convCount)
	}
}

// 僵尸消息：保留内容，状态回收为 failed。
func TestJanitorReclaimsZombieMessages(t *testing.T) {
	db := janitorDB(t)
	ctx := context.Background()

	stale := time.Now().UTC().Add(-10 * time.Minute)
	zombie := &msg{ID: uuid.NewString(), ConversationID: "c", Status: "streaming", UpdatedAt: stale}
	fresh := &msg{ID: uuid.NewString(), ConversationID: "c", Status: "streaming", UpdatedAt: time.Now().UTC()}
	done := &msg{ID: uuid.NewString(), ConversationID: "c", Status: "completed", UpdatedAt: stale}
	for _, m := range []*msg{zombie, fresh, done} {
		mustCreate(t, db, m)
	}

	j := New(db, 30)
	stats, err := j.Run(ctx, false)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if stats.ZombieMessages != 1 {
		t.Fatalf("zombie messages = %d, want 1", stats.ZombieMessages)
	}

	var reclaimed msg
	if err := db.First(&reclaimed, "id = ?", zombie.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reclaimed.Status != "failed" || reclaimed.Error == "" {
		t.Fatalf("zombie not reclaimed properly: %+v", reclaimed)
	}

	var stillStreaming msg
	db.First(&stillStreaming, "id = ?", fresh.ID)
	if stillStreaming.Status != "streaming" {
		t.Fatal("in-flight message was clobbered")
	}

	var untouched msg
	db.First(&untouched, "id = ?", done.ID)
	if untouched.Status != "completed" {
		t.Fatal("completed message was touched")
	}
}
