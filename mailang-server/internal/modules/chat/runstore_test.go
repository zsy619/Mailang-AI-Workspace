package chat

import (
	"context"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func runStoreTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/run.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&Run{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// run 不只是取消通道：收尾后要能回答「哪个模型、花了多少、为什么失败」。
func TestRunStorePersistsObservability(t *testing.T) {
	db := runStoreTestDB(t)
	store := NewGormRunStore(db)
	ctx := context.Background()

	runID := uuid.NewString()
	if err := store.Start(ctx, &Run{
		ID:             runID,
		ConversationID: "conv-1",
		MessageID:      "msg-1",
		Status:         RunRunning,
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	started, err := store.Get(ctx, runID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if started.Status != RunRunning {
		t.Fatalf("status = %q, want running", started.Status)
	}
	if started.FinishedAt != nil {
		t.Fatal("finished_at must stay null while running")
	}

	if err := store.Finish(ctx, runID, RunFailed, RunSummary{
		ModelName:        "DeepSeek V3.2",
		PromptTokens:     120,
		CompletionTokens: 340,
		TotalTokens:      460,
		CostMicros:       2960,
		Error:            "模型服务返回 400：余额不足",
	}); err != nil {
		t.Fatalf("Finish: %v", err)
	}

	done, err := store.Get(ctx, runID)
	if err != nil {
		t.Fatalf("Get after finish: %v", err)
	}
	if done.Status != RunFailed {
		t.Fatalf("status = %q, want failed", done.Status)
	}
	if done.ModelName != "DeepSeek V3.2" {
		t.Fatalf("model = %q", done.ModelName)
	}
	if done.TotalTokens != 460 || done.PromptTokens != 120 || done.CompletionTokens != 340 {
		t.Fatalf("tokens = %d/%d/%d", done.PromptTokens, done.CompletionTokens, done.TotalTokens)
	}
	if done.CostMicros != 2960 {
		t.Fatalf("cost = %d, want 2960", done.CostMicros)
	}
	if !strings.Contains(done.Error, "余额不足") {
		t.Fatalf("error not persisted: %q", done.Error)
	}
	if done.FinishedAt == nil {
		t.Fatal("finished_at must be set after finish")
	}
}

// 取消时没有 token，空 summary 不能把已有数据清零。
func TestRunStoreFinishKeepsDataWhenSummaryEmpty(t *testing.T) {
	db := runStoreTestDB(t)
	store := NewGormRunStore(db)
	ctx := context.Background()

	runID := uuid.NewString()
	if err := store.Start(ctx, &Run{ID: runID, ConversationID: "c", Status: RunRunning}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := store.Finish(ctx, runID, RunCompleted, RunSummary{
		ModelName: "M", TotalTokens: 100, CostMicros: 500,
	}); err != nil {
		t.Fatalf("Finish 1: %v", err)
	}
	// 第二次收尾（模拟取消后重复写）不带数据
	if err := store.Finish(ctx, runID, RunCancelled, RunSummary{}); err != nil {
		t.Fatalf("Finish 2: %v", err)
	}

	run, err := store.Get(ctx, runID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if run.Status != RunCancelled {
		t.Fatalf("status = %q, want cancelled", run.Status)
	}
	if run.TotalTokens != 100 || run.CostMicros != 500 {
		t.Fatalf("summary wiped by empty patch: tokens=%d cost=%d", run.TotalTokens, run.CostMicros)
	}
	if run.ModelName != "M" {
		t.Fatalf("model name wiped: %q", run.ModelName)
	}
}

func TestRunStoreListsByConversationNewestFirst(t *testing.T) {
	db := runStoreTestDB(t)
	store := NewGormRunStore(db)
	ctx := context.Background()

	conv := "conv-list"
	other := "conv-other"
	ids := []string{}
	for i := 0; i < 3; i++ {
		id := uuid.NewString()
		ids = append(ids, id)
		if err := store.Start(ctx, &Run{ID: id, ConversationID: conv, Status: RunRunning}); err != nil {
			t.Fatalf("Start: %v", err)
		}
		// 拉开时间，避免同秒排序不确定
		if err := db.Model(&Run{}).Where("id = ?", id).
			UpdateColumn("created_at", time.Now().UTC().Add(time.Duration(i)*time.Second)).Error; err != nil {
			t.Fatalf("backdate: %v", err)
		}
	}
	if err := store.Start(ctx, &Run{ID: uuid.NewString(), ConversationID: other, Status: RunRunning}); err != nil {
		t.Fatalf("Start other: %v", err)
	}

	runs, err := store.ListByConversation(ctx, conv, 10)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(runs) != 3 {
		t.Fatalf("expected 3 runs, got %d", len(runs))
	}
	if runs[0].ID != ids[2] {
		t.Fatalf("newest first violated: first=%s want=%s", runs[0].ID, ids[2])
	}
	for _, r := range runs {
		if r.ConversationID != conv {
			t.Fatalf("leaked run from another conversation: %+v", r)
		}
	}
}

func TestRunDTODuration(t *testing.T) {
	started := time.Now().UTC()
	finished := started.Add(1500 * time.Millisecond)
	run := &Run{
		ID: "r", Status: RunCompleted, StartedAt: started, FinishedAt: &finished,
		TotalTokens: 10, CostMicros: 42,
	}
	dto := toRunDTO(run)
	if dto.DurationMS != 1500 {
		t.Fatalf("duration = %d, want 1500", dto.DurationMS)
	}
	if dto.FinishedAt == nil {
		t.Fatal("finished_at should be present")
	}

	running := toRunDTO(&Run{ID: "r2", Status: RunRunning, StartedAt: started})
	if running.FinishedAt != nil || running.DurationMS != 0 {
		t.Fatalf("running run should have no finish data: %+v", running)
	}
}
