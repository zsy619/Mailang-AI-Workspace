// Package maintenance 的孤儿巡检。
//
// 孤儿行 = 指向一个已经不存在的东西的行。
// 它们不会报错、不会让接口失败，只是安静地占着空间、让统计失真：
// 「3 个 Bot」实际是 5 行里只有 3 个还在用。
//
// 为什么需要单独一个巡检接口：
//
//   - janitor 只处理它关心的几类（孤儿 run、僵尸消息、过期回收站），
//     而且带删除动作——不适合当日常体检工具。
//   - 上一轮实测发现删空间漏清 ai_skill / ai_bot_skill / ai_bot_revision，
//     就是靠人工查库才发现的。这类问题需要一个「看一眼就知道」的入口。
//
// 所以这里只读不写：巡检的结果给人看，要不要清由人决定。
package maintenance

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"gorm.io/gorm"
)

// OrphanReport 是一次巡检的结果。
//
// 每项都是「行数」，不是「实体数」：一张表可能一行都没有，
// 也可能有很多行指向同一个不存在的父对象。
type OrphanReport struct {
	// 按表列出的孤儿行数。
	Items []OrphanItem `json:"items"`
	// Total 是所有项的合计。
	Total int64 `json:"total"`
	// Clean 为真表示没有发现任何孤儿行。
	Clean bool `json:"clean"`
}

// OrphanItem 是一张表的巡检结果。
type OrphanItem struct {
	// Table 是表名。
	Table string `json:"table"`
	// Desc 说明这一项在查什么。
	Desc string `json:"desc"`
	// Count 是孤儿行数。
	Count int64 `json:"count"`
	// Query 是复现这条统计的 SQL（只读）。
	Query string `json:"query"`
}

// Inspector 巡检数据库里的孤儿行。
//
// 它只知道表名与关联列，不依赖任何业务模块——
// 这样巡检逻辑不会因为模块重构而失效，也不会引入包依赖。
type Inspector struct {
	db *gorm.DB
	// uploadDir 是附件落盘目录。为空时清理**只删数据库行、不删文件**。
	uploadDir string
}

func NewInspector(db *gorm.DB) *Inspector {
	return &Inspector{db: db}
}

// SetUploadDir 让清理任务也能删掉附件的磁盘文件。
//
// 不设的话只删行——文件会留在盘上成为「数据库看不见的孤儿」。
func (i *Inspector) SetUploadDir(dir string) *Inspector {
	i.uploadDir = dir
	return i
}

// orphanCheck 描述一条孤儿检查规则。
type orphanCheck struct {
	table string
	desc  string
	// query 必须返回单列 count。
	query string
	// optional 为真的表在老部署里可能不存在，跳过而不是报错。
	optional bool
}

// checks 是全部巡检规则。
//
// 顺序按「父 → 子」排列，方便读报告时从上往下看。
func (i *Inspector) checks() []orphanCheck {
	return []orphanCheck{
		{
			table: "ai_bot",
			desc:  "Bot 指向的工作空间不存在",
			query: `SELECT COUNT(*) FROM ai_bot b
			        WHERE b.workspace_id IS NOT NULL AND b.workspace_id <> ''
			          AND NOT EXISTS (SELECT 1 FROM sys_workspace w WHERE w.id = b.workspace_id)`,
		},
		{
			table: "ai_conversation",
			desc:  "会话指向的工作空间不存在",
			query: `SELECT COUNT(*) FROM ai_conversation c
			        WHERE c.workspace_id IS NOT NULL AND c.workspace_id <> ''
			          AND NOT EXISTS (SELECT 1 FROM sys_workspace w WHERE w.id = c.workspace_id)`,
		},
		{
			table: "ai_conversation",
			desc:  "会话指向的 Bot 不存在",
			query: `SELECT COUNT(*) FROM ai_conversation c
			        WHERE c.bot_id IS NOT NULL AND c.bot_id <> ''
			          AND NOT EXISTS (SELECT 1 FROM ai_bot b WHERE b.id = c.bot_id)`,
		},
		{
			table: "ai_message",
			desc:  "消息指向的会话不存在",
			query: `SELECT COUNT(*) FROM ai_message m
			        WHERE NOT EXISTS (SELECT 1 FROM ai_conversation c WHERE c.id = m.conversation_id)`,
		},
		{
			table: "ai_message_part",
			desc:  "消息片段指向的消息不存在",
			query: `SELECT COUNT(*) FROM ai_message_part p
			        WHERE NOT EXISTS (SELECT 1 FROM ai_message m WHERE m.id = p.message_id)`,
		},
		{
			table: "ai_run",
			desc:  "运行记录指向的会话不存在",
			query: `SELECT COUNT(*) FROM ai_run r
			        WHERE NOT EXISTS (SELECT 1 FROM ai_conversation c WHERE c.id = r.conversation_id)`,
			optional: true,
		},
		{
			table: "ai_skill",
			desc:  "Skill 指向的工作空间不存在",
			query: `SELECT COUNT(*) FROM ai_skill s
			        WHERE s.workspace_id IS NOT NULL AND s.workspace_id <> ''
			          AND NOT EXISTS (SELECT 1 FROM sys_workspace w WHERE w.id = s.workspace_id)`,
			optional: true,
		},
		{
			table: "ai_bot_skill",
			desc:  "绑定指向的 Bot 不存在",
			query: `SELECT COUNT(*) FROM ai_bot_skill bs
			        WHERE NOT EXISTS (SELECT 1 FROM ai_bot b WHERE b.id = bs.bot_id)`,
			optional: true,
		},
		{
			table: "ai_bot_skill",
			desc:  "绑定指向的 Skill 不存在",
			query: `SELECT COUNT(*) FROM ai_bot_skill bs
			        WHERE NOT EXISTS (SELECT 1 FROM ai_skill s WHERE s.id = bs.skill_id)`,
			optional: true,
		},
		{
			table: "ai_bot_revision",
			desc:  "版本快照指向的 Bot 不存在",
			query: `SELECT COUNT(*) FROM ai_bot_revision r
			        WHERE NOT EXISTS (SELECT 1 FROM ai_bot b WHERE b.id = r.bot_id)`,
			optional: true,
		},
		{
			table: "ai_bot_revision",
			desc:  "版本快照指向的工作空间不存在",
			query: `SELECT COUNT(*) FROM ai_bot_revision r
			        WHERE r.workspace_id IS NOT NULL AND r.workspace_id <> ''
			          AND NOT EXISTS (SELECT 1 FROM sys_workspace w WHERE w.id = r.workspace_id)`,
			optional: true,
		},
		{
			table: "ai_model_config",
			desc:  "模型配置指向的工作空间不存在",
			query: `SELECT COUNT(*) FROM ai_model_config m
			        WHERE m.workspace_id IS NOT NULL AND m.workspace_id <> ''
			          AND NOT EXISTS (SELECT 1 FROM sys_workspace w WHERE w.id = m.workspace_id)`,
		},
		{
			table: "ai_attachment",
			desc:  "附件没有被任何消息引用（上传后未发送，或所属会话已彻底删除）",
			// 只算上传超过 24 小时的：刚上传还没点发送的不算孤儿。
			query: `SELECT COUNT(*) FROM ai_attachment a
			        WHERE NOT EXISTS (SELECT 1 FROM ai_message_part p
			                          WHERE p.part_type = 'image' AND p.content = a.id)
			          AND a.created_at < datetime('now', '-1 day')`,
			optional: true,
		},
		{
			table: "ai_attachment",
			desc:  "附件指向的工作空间不存在",
			query: `SELECT COUNT(*) FROM ai_attachment a
			        WHERE a.workspace_id IS NOT NULL AND a.workspace_id <> ''
			          AND NOT EXISTS (SELECT 1 FROM sys_workspace w WHERE w.id = a.workspace_id)`,
			optional: true,
		},
	}
}

// Inspect 执行巡检，返回完整报告。
//
// 只读：不做任何删除。
func (i *Inspector) Inspect(ctx context.Context) (OrphanReport, error) {
	report := OrphanReport{Items: []OrphanItem{}}

	for _, check := range i.checks() {
		// 老部署可能没有这些表。缺表不是问题，跳过即可——
		// 不能因为一张可选表不存在就让整个巡检失败。
		if check.optional && !i.db.WithContext(ctx).Migrator().HasTable(check.table) {
			continue
		}
		var count int64
		if err := i.db.WithContext(ctx).Raw(check.query).Scan(&count).Error; err != nil {
			return report, fmt.Errorf("inspect %s: %w", check.table, err)
		}
		if count == 0 {
			// 干净的表不占报告篇幅。
			continue
		}
		report.Items = append(report.Items, OrphanItem{
			Table: check.table,
			Desc:  check.desc,
			Count: count,
			Query: strings.Join(strings.Fields(check.query), " "),
		})
		report.Total += count
	}
	report.Clean = report.Total == 0
	return report, nil
}

// Summary 返回一行文字摘要，适合写进日志。
func (r OrphanReport) Summary() string {
	if r.Clean {
		return "孤儿巡检：干净，0 条孤儿行"
	}
	parts := make([]string, 0, len(r.Items))
	for _, item := range r.Items {
		parts = append(parts, fmt.Sprintf("%s（%s）=%d", item.Table, item.Desc, item.Count))
	}
	sort.Strings(parts)
	return fmt.Sprintf("孤儿巡检：共 %d 条孤儿行 — %s", r.Total, strings.Join(parts, "；"))
}
