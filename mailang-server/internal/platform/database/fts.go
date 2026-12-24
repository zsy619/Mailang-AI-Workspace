package database

import (
	"fmt"

	"gorm.io/gorm"
)

// ftsSpec 描述一张「FTS5 外部内容表 + 同步触发器」的配置。
//
// 抽成结构体是因为 Bot 与会话要用**完全相同**的机制：
// 只有「主表 / FTS 表 / 参与搜索的列」不同。
// 复制一份 DDL 意味着两处都可能漏触发器 —— 那种错误很难在测试里发现
// （索引过期时搜索只是「搜不到新数据」，不报错）。
type ftsSpec struct {
	// Table 主表名（如 ai_bot）。
	Table string
	// FTSTable FTS 索引表名（如 ai_bot_fts）。
	FTSTable string
	// Columns 参与全文索引的列。
	Columns []string
}

// sqliteFTSAvailable 探测当前 SQLite 构建是否支持 FTS5 与 trigram 分词器。
//
// 实测 modernc.org/sqlite 3.41.2 两者都有，但不同构建可能没有
// （例如某些精简版或 CI 里的替代驱动）。没有时不能硬建表：
// 那会让迁移失败、服务起不来，而搜索退回 LIKE 是**可接受降级**。
func sqliteFTSAvailable(tx *gorm.DB) bool {
	err := tx.Exec(`CREATE VIRTUAL TABLE IF NOT EXISTS _fts_probe USING fts5(x, tokenize='trigram')`).Error
	if err != nil {
		fmt.Printf("[mailang] 跳过搜索索引：当前 SQLite 不支持 FTS5 trigram（%v）；搜索将退回 LIKE\n", err)
		return false
	}
	_ = tx.Exec(`DROP TABLE IF EXISTS _fts_probe`).Error
	return true
}

// createSQLiteFTS 建 FTS5（trigram）外部内容表与三个同步触发器。
//
// ## 为什么用 external content 表
//
// `content='<主表>'` 让 FTS 表**只存索引**、不复制正文：
// 正文仍在主表里，FTS 表通过 rowid 指过去。
// 这样不会把几万条 Bot 的提示词 / 会话标题再存一份。
//
// ## 为什么需要三个触发器
//
// 外部内容表**不会自动同步**。漏掉任何一个，索引就变成过期快照：
//   - 缺 INSERT → 新建的搜不到
//   - 缺 UPDATE → 改名后还是旧名（会话软删除也是 UPDATE）
//   - 缺 DELETE → 删掉的还能搜出来
//
// UPDATE 必须用「先 delete 再 insert」，直接 UPDATE 会让索引与正文不一致。
//
// ## 为什么首次填充用 'rebuild'
//
// 这是外部内容表的陷阱，实测踩过：
//
//	INSERT INTO fts(rowid, ...) SELECT rowid, ... FROM main
//	WHERE rowid NOT IN (SELECT rowid FROM fts)
//
// 对 FTS 表做**普通 SELECT** 时，FTS5 会去**内容表**读列值 ——
// 所以 `SELECT rowid FROM fts` 返回的是主表的**全部 rowid**，
// 不是「已建索引的 rowid」。于是 `NOT IN` 恒为假 → 一行都没插 →
// **索引是空的** → 搜索永远返回 0 条。
//
// 'rebuild' 是 FTS5 为此提供的标准命令：从内容表重建整个索引。
//
// ## 为什么失败不算致命
//
// 建表失败只意味着「没有索引」，搜索退回纯 LIKE —— 功能不缺，只是慢。
// 不该因此让整个服务起不来，所以吞掉错误并打日志。
func createSQLiteFTS(tx *gorm.DB, spec ftsSpec) error {
	if !sqliteFTSAvailable(tx) {
		return nil
	}

	cols := joinColumns(spec.Columns)
	newCols := prefixed("new.", spec.Columns)
	oldCols := prefixed("old.", spec.Columns)

	stmts := []string{
		fmt.Sprintf(`CREATE VIRTUAL TABLE IF NOT EXISTS %s USING fts5(
			%s,
			content='%s', content_rowid='rowid',
			tokenize='trigram'
		)`, spec.FTSTable, cols, spec.Table),
		fmt.Sprintf(`INSERT INTO %s (%s) VALUES ('rebuild')`, spec.FTSTable, spec.FTSTable),
		fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS %s_ai AFTER INSERT ON %s BEGIN
			INSERT INTO %s (rowid, %s) VALUES (new.rowid, %s);
		END`, spec.FTSTable, spec.Table, spec.FTSTable, cols, newCols),
		fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS %s_ad AFTER DELETE ON %s BEGIN
			INSERT INTO %s (%s, rowid, %s) VALUES ('delete', old.rowid, %s);
		END`, spec.FTSTable, spec.Table, spec.FTSTable, spec.FTSTable, cols, oldCols),
		fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS %s_au AFTER UPDATE ON %s BEGIN
			INSERT INTO %s (%s, rowid, %s) VALUES ('delete', old.rowid, %s);
			INSERT INTO %s (rowid, %s) VALUES (new.rowid, %s);
		END`, spec.FTSTable, spec.Table, spec.FTSTable, spec.FTSTable, cols, oldCols,
			spec.FTSTable, cols, newCols),
	}
	for _, stmt := range stmts {
		if err := tx.Exec(stmt).Error; err != nil {
			fmt.Printf("[mailang] 搜索索引建立失败（%s，搜索将退回 LIKE）：%v\n", spec.FTSTable, err)
			return nil
		}
	}
	return nil
}

// joinColumns 把列名拼成 `a, b, c`。
func joinColumns(cols []string) string {
	out := ""
	for i, c := range cols {
		if i > 0 {
			out += ", "
		}
		out += c
	}
	return out
}

// prefixed 给每个列名加前缀（`new.` / `old.`），用于触发器里的 INSERT。
func prefixed(prefix string, cols []string) string {
	out := ""
	for i, c := range cols {
		if i > 0 {
			out += ", "
		}
		out += prefix + c
	}
	return out
}
