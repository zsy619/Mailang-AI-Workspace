package database

import (
	"context"
	"testing"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
)

// 全新库上的种子 Bot 必须有 v1 快照。
//
// 为什么这是回归点：迁移 11 的回填跑在 Seed 之前，
// 那时种子 Bot 还不存在，于是拿不到回填。
// 结果是「全新库用户看到 3 个 Bot，但一个版本都没有」——
// 点开版本历史是空的，回滚也没得可回。
//
// 这个测试锁住「Seed 阶段自己补快照」这条路径。
func TestSeedCreatesBotRevisions(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/seed_rev.db")

	// 全新库：先跑迁移，再跑种子。
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := Seed(db); err != nil {
		t.Fatalf("seed: %v", err)
	}

	var bots []botmod.Bot
	if err := db.Find(&bots).Error; err != nil {
		t.Fatalf("load bots: %v", err)
	}
	if len(bots) == 0 {
		t.Fatal("seed created no bots")
	}
	for i := range bots {
		var n int64
		if err := db.Model(&botmod.Revision{}).
			Where("bot_id = ?", bots[i].ID).Count(&n).Error; err != nil {
			t.Fatalf("count revisions for %s: %v", bots[i].ID, err)
		}
		if n == 0 {
			t.Fatalf("seeded bot %q has no revision snapshot", bots[i].Name)
		}
	}

	// 快照内容必须与 Bot 实际内容一致（不是空壳）。
	botsSvc := botmod.NewService(db, nil, nil)
	detail, err := botsSvc.GetRevision(context.Background(), DefaultWSID, bots[0].ID, 1)
	if err != nil {
		t.Fatalf("GetRevision: %v", err)
	}
	if detail.Payload.Name != bots[0].Name {
		t.Fatalf("snapshot name = %q, want %q", detail.Payload.Name, bots[0].Name)
	}
	if detail.Payload.SystemPrompt != bots[0].SystemPrompt {
		t.Fatalf("snapshot prompt = %q, want %q", detail.Payload.SystemPrompt, bots[0].SystemPrompt)
	}
	if detail.Payload.Temperature != bots[0].Temperature {
		t.Fatalf("snapshot temperature = %v, want %v", detail.Payload.Temperature, bots[0].Temperature)
	}
}

// 种子只能跑一次：重复调用不能重复建 Bot，也不能重复拍版本。
func TestSeedIsIdempotent(t *testing.T) {
	db := openTestDB(t, t.TempDir()+"/seed_idem.db")
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := Seed(db); err != nil {
		t.Fatalf("seed: %v", err)
	}
	var botCount, revCount int64
	if err := db.Model(&botmod.Bot{}).Count(&botCount).Error; err != nil {
		t.Fatalf("count bots: %v", err)
	}
	if err := db.Model(&botmod.Revision{}).Count(&revCount).Error; err != nil {
		t.Fatalf("count revisions: %v", err)
	}

	if err := Seed(db); err != nil {
		t.Fatalf("second seed: %v", err)
	}
	var botCount2, revCount2 int64
	if err := db.Model(&botmod.Bot{}).Count(&botCount2).Error; err != nil {
		t.Fatalf("count bots: %v", err)
	}
	if err := db.Model(&botmod.Revision{}).Count(&revCount2).Error; err != nil {
		t.Fatalf("count revisions: %v", err)
	}
	if botCount2 != botCount {
		t.Fatalf("bots = %d, want %d (seed must be idempotent)", botCount2, botCount)
	}
	if revCount2 != revCount {
		t.Fatalf("revisions = %d, want %d (seed must be idempotent)", revCount2, revCount)
	}
}
