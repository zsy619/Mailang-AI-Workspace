package bot

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"github.com/mailang/mailang-server/internal/platform/security"
)

// sqlRecorder 收集执行过的 SQL（用于断言「粗筛探测真的发生了」）。
type sqlRecorder struct {
	mu    sync.Mutex
	stmts []string
}

func (r *sqlRecorder) Printf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	r.mu.Lock()
	r.stmts = append(r.stmts, msg)
	r.mu.Unlock()
}

func (r *sqlRecorder) has(substr string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.stmts {
		if strings.Contains(s, substr) {
			return true
		}
	}
	return false
}

func (r *sqlRecorder) reset() {
	r.mu.Lock()
	r.stmts = nil
	r.mu.Unlock()
}

// 这条测试证明「粗筛真的被查询了」。
//
// 为什么需要单独一条：另一组「结果与纯 LIKE 一致」的测试
// 在**粗筛完全失效**时也会通过（退回 LIKE 结果相同）。
// 那组测试保证「不会更差」，但不保证「真的更快」。
//
// 注意：粗筛现在是**独立的一条探测查询**（先取 rowid 集合，
// 再在主查询里用 `rowid IN (...)`）。所以不能靠主查询的
// EXPLAIN 计划判断 —— 要看「有没有发过那条 MATCH 查询」。
func TestSearchIssuesFTSProbe(t *testing.T) {
	rec := &sqlRecorder{}
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/probe.db"), &gorm.Config{
		Logger:  logger.New(rec, logger.Config{LogLevel: logger.Info, Colorful: false}),
		NowFunc: dbtime.Now,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&Bot{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Exec(`CREATE VIRTUAL TABLE ai_bot_fts USING fts5(
		name, description, tags, content='ai_bot', content_rowid='rowid', tokenize='trigram')`).Error; err != nil {
		t.Skipf("当前 SQLite 不支持 FTS5 trigram（%v），搜索退回 LIKE，功能正常", err)
	}

	cipher, _ := security.NewCipher("test-secret")
	svc := NewService(db, modelmod.NewService(db, cipher), nil)
	wsID := uuid.NewString()
	for i := 0; i < 20; i++ {
		if err := db.Create(&Bot{
			ID: uuid.NewString(), WorkspaceID: wsID,
			Name: "机器人管家", Description: "深度解析日志",
			Avatar: "🤖", Temperature: 0.7, MaxTokens: 4096,
		}).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	// 触发器只覆盖「建表之后」的写入；这 20 行确实是建表之后插的，
	// 但再 rebuild 一次保证索引确定完整。
	if err := db.Exec(`INSERT INTO ai_bot_fts(ai_bot_fts) VALUES('rebuild')`).Error; err != nil {
		t.Fatalf("rebuild: %v", err)
	}

	ctx := context.Background()
	rec.reset()
	page, err := svc.ListPage(ctx, wsID, "机器人", 5, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Items) == 0 {
		t.Fatal("expected results")
	}
	if !rec.has("ai_bot_fts") {
		t.Fatalf("no FTS probe query was issued — 粗筛没生效\nSQL:\n%s", strings.Join(rec.stmts, "\n"))
	}
}

// 短查询（< 3 字符）必须**不**查 FTS —— 用了会得到空结果。
func TestSearchShortQuerySkipsFTS(t *testing.T) {
	rec := &sqlRecorder{}
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/short.db"), &gorm.Config{
		Logger:  logger.New(rec, logger.Config{LogLevel: logger.Info, Colorful: false}),
		NowFunc: dbtime.Now,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&Bot{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	_ = db.Exec(`CREATE VIRTUAL TABLE IF NOT EXISTS ai_bot_fts USING fts5(
		name, description, tags, content='ai_bot', content_rowid='rowid', tokenize='trigram')`)

	cipher, _ := security.NewCipher("test-secret")
	svc := NewService(db, modelmod.NewService(db, cipher), nil)
	wsID := uuid.NewString()
	for _, name := range []string{"麦浪 助手", "别的 Bot"} {
		if err := db.Create(&Bot{
			ID: uuid.NewString(), WorkspaceID: wsID, Name: name,
			Avatar: "🤖", Temperature: 0.7, MaxTokens: 4096,
		}).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	ctx := context.Background()
	rec.reset()
	page, err := svc.ListPage(ctx, wsID, "麦浪", 10, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if rec.has("ai_bot_fts") {
		t.Fatal("2-char query must not touch FTS (trigram would match nothing)")
	}
	if len(page.Items) != 1 || page.Items[0].Name != "麦浪 助手" {
		t.Fatalf("2-char search got %v, want [麦浪 助手]", page.Items)
	}
}
