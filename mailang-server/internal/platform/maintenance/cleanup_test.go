package maintenance

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// 清理必须真的删掉孤儿行，且只删孤儿行。
func TestCleanupRemovesOrphansOnly(t *testing.T) {
	db := orphanDB(t)
	ctx := context.Background()

	ws := uuid.NewString()
	bot := uuid.NewString()
	conv := uuid.NewString()
	msg := uuid.NewString()
	skill := uuid.NewString()

	exec(t, db, `INSERT INTO sys_workspace (id, name) VALUES (?, '空间')`, ws)
	exec(t, db, `INSERT INTO ai_bot (id, workspace_id, name) VALUES (?, ?, 'Bot')`, bot, ws)
	exec(t, db, `INSERT INTO ai_conversation (id, workspace_id, bot_id, title) VALUES (?, ?, ?, '会话')`, conv, ws, bot)
	exec(t, db, `INSERT INTO ai_message (id, conversation_id, role, status) VALUES (?, ?, 'user', 'completed')`, msg, conv)
	exec(t, db, `INSERT INTO ai_skill (id, workspace_id, name) VALUES (?, ?, 'Skill')`, skill, ws)
	exec(t, db, `INSERT INTO ai_bot_skill (id, bot_id, skill_id, enabled) VALUES (?, ?, ?, 1)`, uuid.NewString(), bot, skill)

	// 孤儿行。
	orphanBot := uuid.NewString()
	exec(t, db, `INSERT INTO ai_bot (id, workspace_id, name) VALUES (?, 'gone-ws', '孤儿Bot')`, orphanBot)
	exec(t, db, `INSERT INTO ai_skill (id, workspace_id, name) VALUES (?, 'gone-ws', '孤儿Skill')`, uuid.NewString())
	exec(t, db, `INSERT INTO ai_bot_skill (id, bot_id, skill_id, enabled) VALUES (?, 'gone-bot', ?, 1)`, uuid.NewString(), skill)

	report, err := NewInspector(db).Cleanup(ctx, false)
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if report.Total == 0 {
		t.Fatalf("expected orphans to be cleaned, got %+v", report)
	}
	if report.DryRun {
		t.Fatal("dry_run should be false")
	}

	// 孤儿行没了。
	var bots int64
	db.Table("ai_bot").Where("id = ?", orphanBot).Count(&bots)
	if bots != 0 {
		t.Fatalf("orphan bot survived cleanup")
	}
	// 在用的还在。
	bots = 0
	db.Table("ai_bot").Where("id = ?", bot).Count(&bots)
	if bots != 1 {
		t.Fatalf("live bot was deleted")
	}
	// 指向孤儿 Bot 的绑定也被清了。
	var binds int64
	db.Table("ai_bot_skill").Where("bot_id = ?", "gone-bot").Count(&binds)
	if binds != 0 {
		t.Fatalf("orphan binding survived cleanup")
	}
	// 在用的绑定还在。
	binds = 0
	db.Table("ai_bot_skill").Where("bot_id = ?", bot).Count(&binds)
	if binds != 1 {
		t.Fatalf("live binding was deleted")
	}
	// 在用的 Skill 还在。
	var skills int64
	db.Table("ai_skill").Where("id = ?", skill).Count(&skills)
	if skills != 1 {
		t.Fatalf("live skill was deleted")
	}
}

// 试运行只统计，不删任何东西。
func TestCleanupDryRunChangesNothing(t *testing.T) {
	db := orphanDB(t)
	ctx := context.Background()

	exec(t, db, `INSERT INTO ai_bot (id, workspace_id, name) VALUES (?, 'gone-ws', '孤儿Bot')`, uuid.NewString())

	before := countRows(t, db)
	report, err := NewInspector(db).Cleanup(ctx, true)
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if report.Total == 0 {
		t.Fatalf("expected dry run to report orphans, got %+v", report)
	}
	if !report.DryRun {
		t.Fatal("dry_run should be true")
	}
	after := countRows(t, db)
	if before != after {
		t.Fatalf("dry run deleted something: %d before, %d after", before, after)
	}
}

// 清理完必须不再有孤儿：这是「清理真的有效」的判据。
func TestCleanupLeavesNoOrphans(t *testing.T) {
	db := orphanDB(t)
	ctx := context.Background()

	ws := uuid.NewString()
	bot := uuid.NewString()
	conv := uuid.NewString()
	msg := uuid.NewString()
	skill := uuid.NewString()

	exec(t, db, `INSERT INTO sys_workspace (id, name) VALUES (?, '空间')`, ws)
	exec(t, db, `INSERT INTO ai_bot (id, workspace_id, name) VALUES (?, ?, 'Bot')`, bot, ws)
	exec(t, db, `INSERT INTO ai_conversation (id, workspace_id, bot_id, title) VALUES (?, ?, ?, '会话')`, conv, ws, bot)
	exec(t, db, `INSERT INTO ai_message (id, conversation_id, role, status) VALUES (?, ?, 'user', 'completed')`, msg, conv)
	exec(t, db, `INSERT INTO ai_skill (id, workspace_id, name) VALUES (?, ?, 'Skill')`, skill, ws)
	exec(t, db, `INSERT INTO ai_bot_skill (id, bot_id, skill_id, enabled) VALUES (?, ?, ?, 1)`, uuid.NewString(), bot, skill)

	// 每类都造孤儿。
	exec(t, db, `INSERT INTO ai_bot (id, workspace_id, name) VALUES (?, 'gone-ws', '孤儿Bot')`, uuid.NewString())
	exec(t, db, `INSERT INTO ai_skill (id, workspace_id, name) VALUES (?, 'gone-ws', '孤儿Skill')`, uuid.NewString())
	exec(t, db, `INSERT INTO ai_bot_revision (id, bot_id, workspace_id, version) VALUES (?, 'gone-bot', ?, 1)`, uuid.NewString(), ws)
	exec(t, db, `INSERT INTO ai_message (id, conversation_id, role, status) VALUES (?, 'gone-conv', 'user', 'completed')`, uuid.NewString())
	exec(t, db, `INSERT INTO ai_message_part (id, message_id, content) VALUES (?, 'gone-msg', '孤儿片段')`, uuid.NewString())
	exec(t, db, `INSERT INTO ai_run (id, conversation_id, status) VALUES (?, 'gone-conv', 'completed')`, uuid.NewString())
	exec(t, db, `INSERT INTO ai_bot_skill (id, bot_id, skill_id, enabled) VALUES (?, 'gone-bot', ?, 1)`, uuid.NewString(), skill)

	if _, err := NewInspector(db).Cleanup(ctx, false); err != nil {
		t.Fatalf("cleanup: %v", err)
	}

	report, err := NewInspector(db).Inspect(ctx)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if !report.Clean {
		t.Fatalf("orphans remain after cleanup: %+v", report.Items)
	}
}

// 传递闭包：父行会被删时，指向它的子行也必须被清。
//
// 这是本轮最容易漏的一处。
//
// 场景：Bot 指向一个已删除的空间（它是孤儿），
// 而有条绑定指向这个 Bot。
//   - 只按顺序删：先删绑定（此时 Bot 还在 → 绑定不算孤儿 → 没删），
//     再删 Bot → 绑定变成了新孤儿。清理完还是脏的。
//   - 传递闭包：判定绑定为孤儿时看「Bot 是否会被删」→ 一起清掉。
//
// 这条测试锁住这个语义：清理完之后必须干净。
func TestCleanupRemovesChildrenOfDoomedParents(t *testing.T) {
	db := orphanDB(t)
	ctx := context.Background()

	// 一个孤儿 Bot（空间不存在），加上两个指向它的绑定。
	orphanBot := uuid.NewString()
	skill := uuid.NewString()
	exec(t, db, `INSERT INTO sys_workspace (id, name) VALUES (?, '空间')`, uuid.NewString())
	exec(t, db, `INSERT INTO ai_skill (id, workspace_id, name) VALUES (?, 'ws-1', 'Skill')`, skill)
	exec(t, db, `INSERT INTO ai_bot (id, workspace_id, name) VALUES (?, 'gone-ws', '孤儿Bot')`, orphanBot)
	exec(t, db, `INSERT INTO ai_bot_skill (id, bot_id, skill_id, enabled) VALUES (?, ?, ?, 1)`, uuid.NewString(), orphanBot, skill)
	exec(t, db, `INSERT INTO ai_bot_skill (id, bot_id, skill_id, enabled) VALUES (?, ?, ?, 1)`, uuid.NewString(), orphanBot, skill)
	// 版本快照也指向它。
	exec(t, db, `INSERT INTO ai_bot_revision (id, bot_id, workspace_id, version) VALUES (?, ?, 'ws-1', 1)`, uuid.NewString(), orphanBot)

	if _, err := NewInspector(db).Cleanup(ctx, false); err != nil {
		t.Fatalf("cleanup: %v", err)
	}

	// 绑定必须没了（它们指向会被删的 Bot）。
	var binds int64
	db.Table("ai_bot_skill").Count(&binds)
	if binds != 0 {
		t.Fatalf("bindings to doomed bot survived: %d", binds)
	}
	// 版本快照也没了。
	var revs int64
	db.Table("ai_bot_revision").Count(&revs)
	if revs != 0 {
		t.Fatalf("revisions to doomed bot survived: %d", revs)
	}
	// 清理完必须干净。
	report, err := NewInspector(db).Inspect(ctx)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if !report.Clean {
		t.Fatalf("cleanup created new orphans: %+v", report.Items)
	}
}

// 子表必须先删：先删父行会制造新的孤儿。
//
// 这条测试锁住执行顺序——如果哪天把 ai_bot 的清理排到 ai_bot_skill 前面，
// 绑定行就会变成新的孤儿。
func TestCleanupDeletesChildrenBeforeParents(t *testing.T) {
	db := orphanDB(t)
	ctx := context.Background()

	// 一个孤儿 Bot，且有绑定指向它。
	orphanBot := uuid.NewString()
	skill := uuid.NewString()
	exec(t, db, `INSERT INTO sys_workspace (id, name) VALUES (?, '空间')`, uuid.NewString())
	exec(t, db, `INSERT INTO ai_skill (id, workspace_id, name) VALUES (?, 'ws-1', 'Skill')`, skill)
	exec(t, db, `INSERT INTO ai_bot (id, workspace_id, name) VALUES (?, 'gone-ws', '孤儿Bot')`, orphanBot)
	exec(t, db, `INSERT INTO ai_bot_skill (id, bot_id, skill_id, enabled) VALUES (?, ?, ?, 1)`, uuid.NewString(), orphanBot, skill)

	if _, err := NewInspector(db).Cleanup(ctx, false); err != nil {
		t.Fatalf("cleanup: %v", err)
	}

	// 绑定行必须没了（它指向已删的 Bot，本来就是孤儿）。
	var binds int64
	db.Table("ai_bot_skill").Count(&binds)
	if binds != 0 {
		t.Fatalf("binding to deleted bot survived: %d", binds)
	}
	// 再巡检一遍必须干净。
	report, err := NewInspector(db).Inspect(ctx)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if !report.Clean {
		t.Fatalf("cleanup created new orphans: %+v", report.Items)
	}
}

// 可选表缺失时清理不能失败。
func TestCleanupToleratesMissingOptionalTables(t *testing.T) {
	db := janitorDB(t) // 只有最基础的几张表，没有 ai_skill / ai_bot_skill 等
	report, err := NewInspector(db).Cleanup(context.Background(), false)
	if err != nil {
		t.Fatalf("cleanup must not fail on missing optional tables: %v", err)
	}
	if report.Total != 0 {
		t.Fatalf("expected nothing to clean, got %+v", report)
	}
}
