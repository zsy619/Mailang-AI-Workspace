// Package maintenance 的孤儿清理。
//
// 巡检（inspector.go）只读；这里负责真的把它们清掉。
//
// **默认是 dry-run**：清理是不可逆的，必须显式确认才动手。
// 接口形态与会话回收站的 purge 一致——
// 「先看一眼，再确认销毁」两步走。
//
// ## 清理顺序与传递闭包
//
// 先删子行（绑定、版本快照），再删父行（Bot、Skill）。
// 反过来会留下新的孤儿。
//
// 但光有顺序还不够：**「父行会被删」这件事必须算进子行的孤儿判定里**。
//
// 例：有个 Bot 指向一个已删除的空间（它是孤儿），
// 而有条绑定指向这个 Bot。
//   - 只按顺序删：先删绑定（此时 Bot 还在 → 绑定不算孤儿 → 没删），
//     再删 Bot → 绑定变成了新孤儿。
//   - 正确做法：判定绑定为孤儿时，要看它的 Bot **是否会被删**，
//     也就是 Bot 的空间是否也不存在。
//
// 所以这里的判定是**传递闭包**：父行会被删 → 指向它的子行也是孤儿。
package maintenance

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"gorm.io/gorm"

	"github.com/mailang/mailang-server/internal/modules/attachment"
)

// CleanupReport 是一次清理的结果。
type CleanupReport struct {
	// Items 是每一项实际清理掉的行数。
	Items []CleanupItem `json:"items"`
	// Total 是所有项的合计。
	Total int64 `json:"total"`
	// DryRun 为真表示只统计没删除。
	DryRun bool `json:"dry_run"`
}

// CleanupItem 是一张表的清理结果。
type CleanupItem struct {
	Table string `json:"table"`
	Desc  string `json:"desc"`
	// Count 是被删除（或将被删除）的行数。
	Count int64 `json:"count"`
}

// 孤儿判定片段。
//
// 用表名限定（而不是别名）：DELETE 语句里别名不合法。
const (
	// botGone：Bot 不存在。
	botGone = `NOT EXISTS (SELECT 1 FROM ai_bot b WHERE b.id = %s.bot_id)`
	// botWillBeDeleted：Bot 存在，但它的空间不存在 → Bot 会被清理删掉。
	botWillBeDeleted = `EXISTS (SELECT 1 FROM ai_bot b WHERE b.id = %s.bot_id
		AND NOT EXISTS (SELECT 1 FROM sys_workspace w WHERE w.id = b.workspace_id))`
	// skillGone：Skill 不存在。
	skillGone = `NOT EXISTS (SELECT 1 FROM ai_skill s WHERE s.id = %s.skill_id)`
	// skillWillBeDeleted：Skill 存在，但它的空间不存在 → Skill 会被清理删掉。
	skillWillBeDeleted = `EXISTS (SELECT 1 FROM ai_skill s WHERE s.id = %s.skill_id
		AND NOT EXISTS (SELECT 1 FROM sys_workspace w WHERE w.id = s.workspace_id))`
	// workspaceGone：行自己指向的工作空间不存在。
	workspaceGone = `%s.workspace_id IS NOT NULL AND %s.workspace_id <> ''
		AND NOT EXISTS (SELECT 1 FROM sys_workspace w WHERE w.id = %s.workspace_id)`
)

// cleanupRule 描述一条清理规则。
type cleanupRule struct {
	table string
	desc  string
	// check 返回这条规则下的孤儿行数。
	check func(ctx context.Context, db *gorm.DB) (int64, error)
	// purge 删除这些行。dryRun 时不调用。
	purge func(ctx context.Context, db *gorm.DB) (int64, error)
}

// Cleanup 清理孤儿行。
//
// dryRun 为真时只统计，不删除任何东西。
func (i *Inspector) Cleanup(ctx context.Context, dryRun bool) (CleanupReport, error) {
	report := CleanupReport{Items: []CleanupItem{}, DryRun: dryRun}

	for _, rule := range i.cleanupRules() {
		// 表不存在就跳过。
		//
		// 不能只靠「哪些表一定存在」的清单：每张表在老部署里都可能是后来才加的。
		// 直接问数据库更可靠。
		if !i.db.WithContext(ctx).Migrator().HasTable(rule.table) {
			continue
		}
		count, err := rule.check(ctx, i.db)
		if err != nil {
			return report, fmt.Errorf("check %s: %w", rule.table, err)
		}
		if count == 0 {
			continue
		}
		if !dryRun {
			deleted, err := rule.purge(ctx, i.db)
			if err != nil {
				return report, fmt.Errorf("purge %s: %w", rule.table, err)
			}
			count = deleted
		}
		report.Items = append(report.Items, CleanupItem{
			Table: rule.table,
			Desc:  rule.desc,
			Count: count,
		})
		report.Total += count
	}
	return report, nil
}

// cleanupRules 返回全部清理规则。
//
// 顺序：子表（绑定、版本快照、消息片段、消息、运行记录）先删，
// 父表（Skill、Bot、模型配置）后删。
func (i *Inspector) cleanupRules() []cleanupRule {
	// 绑定是孤儿：Bot 不存在，或 Bot 会被删；Skill 不存在，或 Skill 会被删。
	bindOrphan := fmt.Sprintf(
		"(%s OR %s) OR (%s OR %s)",
		fmt.Sprintf(botGone, "ai_bot_skill"),
		fmt.Sprintf(botWillBeDeleted, "ai_bot_skill"),
		fmt.Sprintf(skillGone, "ai_bot_skill"),
		fmt.Sprintf(skillWillBeDeleted, "ai_bot_skill"),
	)
	// 版本快照是孤儿：Bot 不存在，或 Bot 会被删。
	revisionOrphan := fmt.Sprintf(
		"(%s OR %s)",
		fmt.Sprintf(botGone, "ai_bot_revision"),
		fmt.Sprintf(botWillBeDeleted, "ai_bot_revision"),
	)
	// 消息片段：消息不存在。
	partOrphan := `NOT EXISTS (SELECT 1 FROM ai_message m WHERE m.id = ai_message_part.message_id)`
	// 消息：会话不存在。
	msgOrphan := `NOT EXISTS (SELECT 1 FROM ai_conversation c WHERE c.id = ai_message.conversation_id)`
	// 附件：没被任何消息引用，且上传超过 24 小时。
	//
	// 时间门槛很重要：用户刚上传、还没点发送的附件不该被当成孤儿删掉。
	orphanAttachment := `NOT EXISTS (SELECT 1 FROM ai_message_part p
	                       WHERE p.part_type = 'image' AND p.content = ai_attachment.id)
	                     AND ai_attachment.created_at < datetime('now', '-1 day')`
	// 运行记录：会话不存在。
	runOrphan := `NOT EXISTS (SELECT 1 FROM ai_conversation c WHERE c.id = ai_run.conversation_id)`

	return []cleanupRule{
		// ---- 子表 ----
		{
			table: "ai_bot_skill",
			desc:  "绑定指向的 Bot 或 Skill 不存在（或它们即将被清理）",
			check: countWhere(i.db, "ai_bot_skill", bindOrphan),
			purge: deleteWhere(i.db, "ai_bot_skill", bindOrphan),
		},
		{
			table: "ai_bot_revision",
			desc:  "版本快照指向的 Bot 不存在（或它即将被清理）",
			check: countWhere(i.db, "ai_bot_revision", revisionOrphan),
			purge: deleteWhere(i.db, "ai_bot_revision", revisionOrphan),
		},
		{
			table: "ai_message_part",
			desc:  "消息片段指向的消息不存在",
			check: countWhere(i.db, "ai_message_part", partOrphan),
			purge: deleteWhere(i.db, "ai_message_part", partOrphan),
		},
		{
			table: "ai_message",
			desc:  "消息指向的会话不存在",
			check: countWhere(i.db, "ai_message", msgOrphan),
			purge: deleteWhere(i.db, "ai_message", msgOrphan),
		},
		{
			table: "ai_run",
			desc:  "运行记录指向的会话不存在",
			check: countWhere(i.db, "ai_run", runOrphan),
			purge: deleteWhere(i.db, "ai_run", runOrphan),
		},

		// ---- 父表 ----
		{
			table: "ai_skill",
			desc:  "Skill 指向的工作空间不存在",
			check: countWhere(i.db, "ai_skill", fmt.Sprintf(workspaceGone, "ai_skill", "ai_skill", "ai_skill")),
			purge: deleteWhere(i.db, "ai_skill", fmt.Sprintf(workspaceGone, "ai_skill", "ai_skill", "ai_skill")),
		},
		{
			table: "ai_bot",
			desc:  "Bot 指向的工作空间不存在",
			check: countWhere(i.db, "ai_bot", fmt.Sprintf(workspaceGone, "ai_bot", "ai_bot", "ai_bot")),
			purge: deleteWhere(i.db, "ai_bot", fmt.Sprintf(workspaceGone, "ai_bot", "ai_bot", "ai_bot")),
		},
		{
			table: "ai_model_config",
			desc:  "模型配置指向的工作空间不存在",
			check: countWhere(i.db, "ai_model_config", fmt.Sprintf(workspaceGone, "ai_model_config", "ai_model_config", "ai_model_config")),
			purge: deleteWhere(i.db, "ai_model_config", fmt.Sprintf(workspaceGone, "ai_model_config", "ai_model_config", "ai_model_config")),
		},
		{
			table: "ai_attachment",
			desc:  "附件没有被任何消息引用（上传超过 24 小时）",
			// 用同一个条件统计与删除，避免「统计说 3 个、只删掉 2 个」。
			check: countWhere(i.db, "ai_attachment", orphanAttachment),
			purge: i.purgeOrphanAttachments(orphanAttachment),
		},
	}
}

// purgeOrphanAttachments 删掉孤儿附件的**行与文件**。
//
// 只删行会留下无人引用的文件，一直占着磁盘——
// 那是另一种孤儿（数据库看不见的那种）。
//
// 文件删不掉不算失败：行删掉之后，文件顶多占点空间，
// 而让整次清理因此失败会让别的孤儿也清不掉。
func (i *Inspector) purgeOrphanAttachments(condition string) func(ctx context.Context, db *gorm.DB) (int64, error) {
	return func(ctx context.Context, db *gorm.DB) (int64, error) {
		// 先取 id 与后缀，删完行就取不到了。
		var rows []struct {
			ID  string
			Ext string
		}
		listSQL := fmt.Sprintf(`SELECT id, ext FROM ai_attachment WHERE %s`, condition)
		if err := db.WithContext(ctx).Raw(listSQL).Scan(&rows).Error; err != nil {
			return 0, err
		}
		if len(rows) == 0 {
			return 0, nil
		}

		deleteSQL := fmt.Sprintf(`DELETE FROM ai_attachment WHERE %s`, condition)
		res := db.WithContext(ctx).Exec(deleteSQL)
		if res.Error != nil {
			return 0, res.Error
		}

		if i.uploadDir != "" {
			for _, r := range rows {
				_ = os.Remove(attachment.PathFor(i.uploadDir, r.ID, r.Ext))
			}
		}
		return res.RowsAffected, nil
	}
}

// countWhere 统计满足条件的行数。
func countWhere(_ *gorm.DB, table, condition string) func(ctx context.Context, db *gorm.DB) (int64, error) {
	return func(ctx context.Context, db *gorm.DB) (int64, error) {
		var n int64
		query := fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE %s`, table, condition)
		if err := db.WithContext(ctx).Raw(query).Scan(&n).Error; err != nil {
			return 0, err
		}
		return n, nil
	}
}

// deleteWhere 删除满足条件的行。
func deleteWhere(_ *gorm.DB, table, condition string) func(ctx context.Context, db *gorm.DB) (int64, error) {
	return func(ctx context.Context, db *gorm.DB) (int64, error) {
		query := fmt.Sprintf(`DELETE FROM %s WHERE %s`, table, condition)
		res := db.WithContext(ctx).Exec(query)
		if res.Error != nil {
			return 0, res.Error
		}
		return res.RowsAffected, nil
	}
}

// Summary 返回一行文字摘要，适合写进日志。
func (r CleanupReport) Summary() string {
	if r.Total == 0 {
		return "孤儿清理：没有需要清理的行"
	}
	parts := make([]string, 0, len(r.Items))
	for _, item := range r.Items {
		parts = append(parts, fmt.Sprintf("%s（%s）=%d", item.Table, item.Desc, item.Count))
	}
	sort.Strings(parts)
	prefix := "孤儿清理"
	if r.DryRun {
		prefix = "孤儿清理（试运行）"
	}
	return fmt.Sprintf("%s：共 %d 行 — %s", prefix, r.Total, strings.Join(parts, "；"))
}
