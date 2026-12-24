package bot_test

import (
	"testing"
	"time"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
)

func TestBindTimeDirectly(t *testing.T) {
	_, db, wsID := newPageFixture(t, 10)

	// 1) 驱动把 time.Time 参数绑定成什么字符串？
	var bound string
	if err := db.Raw(`SELECT ?`, time.Date(2026, 12, 24, 7, 35, 33, 943691000, time.UTC)).
		Scan(&bound).Error; err != nil {
		t.Fatal(err)
	}
	t.Logf("time.Time param bound as = %q", bound)

	// 2) 存储的格式
	var stored string
	db.Raw(`SELECT updated_at FROM ai_bot WHERE workspace_id = ? LIMIT 1`, wsID).Scan(&stored)
	t.Logf("stored format            = %q", stored)

	// 3) 用 time.Time 参数做行值比较
	var n int
	ts := time.Date(2026, 12, 24, 7, 35, 33, 943691000, time.UTC)
	db.Raw(`SELECT count(*) FROM ai_bot WHERE workspace_id = ? AND (updated_at, id) < (?, ?)`,
		wsID, ts, "bot-0035").Scan(&n)
	t.Logf("rows with time.Time param = %d (want 5: bot-0000..0004)", n)

	// 4) Update 写入的格式 vs Create 写入的格式
	local := time.Now().UTC()
	if err := db.Model(&botmod.Bot{}).Where("workspace_id = ?", wsID).
		Update("updated_at", local).Error; err != nil {
		t.Fatal(err)
	}
	var afterUpdate string
	db.Raw(`SELECT updated_at FROM ai_bot WHERE workspace_id = ? LIMIT 1`, wsID).Scan(&afterUpdate)
	t.Logf("after Update(...)         = %q", afterUpdate)

	if err := db.Create(&botmod.Bot{
		ID: "probe", WorkspaceID: wsID, Name: "probe",
		CreatedAt: local, UpdatedAt: local,
	}).Error; err != nil {
		t.Fatal(err)
	}
	var afterCreate string
	db.Raw(`SELECT updated_at FROM ai_bot WHERE id = ?`, "probe").Scan(&afterCreate)
	t.Logf("after Create(...)         = %q", afterCreate)
}
