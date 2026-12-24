package conversation

import (
	"context"

	"gorm.io/gorm"

	"github.com/mailang/mailang-server/internal/platform/search"
)

// conversationSearch 是会话列表的搜索索引配置。
//
// 与 Bot 列表用同一套两阶段机制（见 platform/search），
// 只是搜的表与列不同：会话只搜 title。
//
// 为什么不搜 last_message_preview：那是「最近一条消息的前 80 字」，
// 语义上不是会话的标题，搜它会让「搜什么得到什么」变得不可预测。
// 之前前端在客户端过滤时搜过它，但那只覆盖「已加载的那一页」——
// 现在改成服务端，就一并收敛到 title。
var conversationSearch = &search.Index{
	Table:    "ai_conversation",
	FTSTable: "ai_conversation_fts",
	Columns:  []string{"title"},
}

// applySearch 把搜索条件加到查询上。
func (s *Service) applySearch(ctx context.Context, query *gorm.DB, q string) *gorm.DB {
	return conversationSearch.Apply(ctx, s.db, query, q)
}
