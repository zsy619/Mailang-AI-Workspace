package bot

import (
	"context"

	"gorm.io/gorm"

	"github.com/mailang/mailang-server/internal/platform/search"
)

// botSearch 是 Bot 列表的搜索索引配置。
//
// 两阶段的实现（粗筛 + 精筛、何时退回纯 LIKE）在 platform/search 里，
// 这里只声明「搜哪张表、搜哪几列」。会话列表用同一套机制，
// 只是换成 ai_conversation / title。
var botSearch = &search.Index{
	Table:    "ai_bot",
	FTSTable: "ai_bot_fts",
	Columns:  []string{"name", "description", "tags"},
}

// applySearch 把搜索条件加到查询上。
//
// 具体策略见 platform/search 的包注释。这里只是一层薄封装：
// 让 bot 模块不需要知道 FTS 表的形状。
func (s *Service) applySearch(ctx context.Context, query *gorm.DB, q string) *gorm.DB {
	return botSearch.Apply(ctx, s.db, query, q)
}
