package maintenance

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/mailang/mailang-server/internal/modules/attachment"
)

// attachmentDB 建一张带 ai_attachment 的库。
//
// 复用 orphanDB 的表结构，再补上附件表与它依赖的 message_part。
func attachmentDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := orphanDB(t)
	stmts := []string{
		// orphanDB 的 ai_message_part 是简化版（只有 id/message_id/content），
		// 附件关联判定需要 part_type，这里补上。
		`ALTER TABLE ai_message_part ADD COLUMN part_type TEXT DEFAULT 'text'`,
		`CREATE TABLE ai_attachment (
			id TEXT PRIMARY KEY,
			workspace_id TEXT,
			user_id TEXT,
			filename TEXT,
			mime TEXT,
			size_bytes INTEGER,
			sha256 TEXT,
			width INTEGER,
			height INTEGER,
			ext TEXT,
			created_at DATETIME
		)`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec: %v", err)
		}
	}
	return db
}

// 未被引用且上传超过 24 小时的附件要被判定为孤儿。
//
// 时间门槛是关键：刚上传、还没点发送的附件不该被删。
func TestInspectorFindsOrphanAttachments(t *testing.T) {
	db := attachmentDB(t)
	ctx := context.Background()

	ws := uuid.NewString()
	exec(t, db, `INSERT INTO sys_workspace (id, name) VALUES (?, '空间')`, ws)

	old := uuid.NewString()
	recent := uuid.NewString()
	used := uuid.NewString()
	// 旧孤儿：两天前上传，没有消息引用。
	exec(t, db, `INSERT INTO ai_attachment (id, workspace_id, ext, created_at) VALUES (?, ?, '.png', datetime('now','-2 day'))`, old, ws)
	// 新上传，还没发送：不该算孤儿。
	exec(t, db, `INSERT INTO ai_attachment (id, workspace_id, ext, created_at) VALUES (?, ?, '.png', datetime('now'))`, recent, ws)
	// 被消息引用：不是孤儿。
	exec(t, db, `INSERT INTO ai_attachment (id, workspace_id, ext, created_at) VALUES (?, ?, '.png', datetime('now','-2 day'))`, used, ws)
	conv := uuid.NewString()
	exec(t, db, `INSERT INTO ai_conversation (id, workspace_id, bot_id, title) VALUES (?, ?, 'b', 'c')`, conv, ws)
	msg := uuid.NewString()
	exec(t, db, `INSERT INTO ai_message (id, conversation_id, role, status) VALUES (?, ?, 'user', 'completed')`, msg, conv)
	exec(t, db, `INSERT INTO ai_message_part (id, message_id, part_type, content) VALUES (?, ?, 'image', ?)`, uuid.NewString(), msg, used)

	report, err := NewInspector(db).Inspect(ctx)
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	var found int64
	for _, item := range report.Items {
		if item.Table == "ai_attachment" && item.Desc == "附件没有被任何消息引用（上传后未发送，或所属会话已彻底删除）" {
			found += item.Count
		}
	}
	if found != 1 {
		t.Fatalf("orphan attachments = %d, want 1（只有两天前那个未被引用的）", found)
	}
}

// 清理要连磁盘文件一起删。
func TestCleanupRemovesOrphanAttachmentFiles(t *testing.T) {
	db := attachmentDB(t)
	ctx := context.Background()
	dir := t.TempDir()

	ws := uuid.NewString()
	exec(t, db, `INSERT INTO sys_workspace (id, name) VALUES (?, '空间')`, ws)

	old := uuid.NewString()
	path := attachment.PathFor(dir, old, ".png")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("fake image"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	exec(t, db, `INSERT INTO ai_attachment (id, workspace_id, ext, created_at) VALUES (?, ?, '.png', datetime('now','-2 day'))`, old, ws)

	if _, err := NewInspector(db).SetUploadDir(dir).Cleanup(ctx, false); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}

	// 行没了。
	var n int64
	db.Table("ai_attachment").Where("id = ?", old).Count(&n)
	if n != 0 {
		t.Fatalf("attachment row survived cleanup")
	}
	// 文件也没了——只删行会留下占磁盘的孤儿文件。
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("attachment file survived cleanup: %v", err)
	}
}

// 新上传的附件不能被清理误删。
func TestCleanupKeepsFreshAttachments(t *testing.T) {
	db := attachmentDB(t)
	ctx := context.Background()

	ws := uuid.NewString()
	exec(t, db, `INSERT INTO sys_workspace (id, name) VALUES (?, '空间')`, ws)
	fresh := uuid.NewString()
	// 刚上传：用户可能正在打字，还没点发送。
	exec(t, db, `INSERT INTO ai_attachment (id, workspace_id, ext, created_at) VALUES (?, ?, '.png', datetime('now'))`, fresh, ws)

	if _, err := NewInspector(db).Cleanup(ctx, false); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	var n int64
	db.Table("ai_attachment").Where("id = ?", fresh).Count(&n)
	if n != 1 {
		t.Fatalf("fresh attachment was deleted (user hadn't sent yet)")
	}
}
