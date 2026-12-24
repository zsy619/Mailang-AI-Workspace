package bot_test

import (
	"context"
	"testing"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	"gorm.io/gorm"
)

func TestCurSearchDebug2(t *testing.T) {
	bots, db, wsID := newPageFixture(t, 40)
	ctx := context.Background()
	if err := db.Model(&botmod.Bot{}).Where("workspace_id = ?", wsID).
		Update("name", gorm.Expr("name || ' Odd'")).Error; err != nil {
		t.Fatal(err)
	}
	page, err := bots.ListPage(ctx, wsID, "Odd", 5, "")
	t.Logf("page1 items=%d err=%v cursor=%q", len(page.Items), err, page.NextCursor)
	for _, it := range page.Items {
		t.Logf("  %s", it.Name)
	}
	page2, err := bots.ListPage(ctx, wsID, "Odd", 5, page.NextCursor)
	t.Logf("page2 items=%d err=%v cursor=%q", len(page2.Items), err, page2.NextCursor)
	for _, it := range page2.Items {
		t.Logf("  %s", it.Name)
	}
	// 排序键的实际值
	var rows []struct {
		ID        string
		UpdatedAt string
	}
	db.Raw(`SELECT id, updated_at FROM ai_bot WHERE workspace_id = ? ORDER BY updated_at desc, id desc LIMIT 8`, wsID).Scan(&rows)
	for _, r := range rows {
		t.Logf("  row %s updated_at=%q", r.ID, r.UpdatedAt)
	}
}
