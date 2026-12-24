package database

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/mailang/mailang-server/internal/platform/dbtime"
)

// 时间戳归一化：把一个列里的所有值统一成 RFC3339Nano 的 UTC 形式。
//
// ## 为什么归一化
//
// SQLite 把 datetime 存成**文本**，所以 `updated_at < ?` 是**字符串比较**。
// 同一列里混着两种文本格式时（见迁移 18 的注释），字符串比较的结果
// 不再反映真实时间顺序。
//
// ## 为什么在 Go 侧做（而不是 SQL 的 strftime）
//
// SQLite 的 strftime('%Y-%m-%dT%H:%M:%f', …, 'utc') 给的是**固定 3 位小数**，
// 而驱动写的是**变长**小数（实测 5 位 / 6 位 / 9 位都有）。
// 两者不逐字节相同 → 归一化后又变成第三种格式，问题没解决。
//
// 在 Go 侧做：解析成 time.Time → 用 Go 自己的 RFC3339Nano 格式化 → 写回。
// 产出的格式与驱动**完全一致**。
//
// ## 解析要宽容
//
// 库里可能有这些写法（历史数据来自不同的驱动版本 / 手工导入）：
//
//	"2026-12-23 19:41:46.142829+08:00"
//	"2026-12-24T07:42:16.57207Z"
//	"2026-12-24 07:42:16.57207+00:00"
//	"2026-12-24 07:42:16"
//
// 解析失败时**保持原样**（不写回）：宁可不归一化，也不要把数据改坏。
// 这是「坏备份比没备份更危险」的同一条原则：宁可不动，不可改错。
func normalizeColumn(ctx context.Context, tx *gorm.DB, table, column string) error {
	type row struct {
		ID    string
		Value string
	}
	// 用 SQLite 的 datetime() 筛选：它能识别多种格式。
	// 但它产出的格式不对，所以只拿它当「哪些行需要处理」的判据。
	var rows []row
	if err := tx.WithContext(ctx).
		Table(table).
		Select("id, " + column + " AS value").
		Where("datetime(" + column + ") IS NOT NULL").
		Find(&rows).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}

	changed := 0
	for _, r := range rows {
		if strings.TrimSpace(r.Value) == "" {
			continue
		}
		normalized, ok := normalizeTimestamp(r.Value)
		if !ok || normalized == r.Value {
			continue
		}
		if err := tx.WithContext(ctx).Table(table).
			Where("id = ?", r.ID).
			Update(column, normalized).Error; err != nil {
			return err
		}
		changed++
	}
	if changed > 0 {
		// 用日志而非静默：数据被改写了，运维应该知道。
		fmt.Printf("[mailang] 归一化 %s.%s：%d 行\n", table, column, changed)
	}
	return nil
}

// normalizeTimestamp 把一个时间戳文本归一化成 **UTC 的驱动原生格式**。
//
// 目标格式是 "2006-01-02 15:04:05.999999999+00:00"
// （空格分隔 + 显式偏移，小数秒去掉尾随零）。
//
// ## 为什么归一化（这是实测出来的真实隐患）
//
// **同一条写入路径**（Gorm 的 autoUpdateTime）写出的文本，
// 取决于**进程本地时区**：
//
//	Create（显式 time.Time）： "2026-12-24 07:53:31.547479+00:00"
//	Update（autoUpdateTime）： "2026-12-24 15:53:31.548512+08:00"
//
// 也就是说：**同一个列里会混着两种偏移**。
// 而 SQLite 把 datetime 存成文本 → 字符串比较 →
// '+08:00' 与 '+00:00' 的字典序不同（"+08:00" > "+00:00"），
// 所以「按 updated_at 排序」在混用时**不等价于按时间排序**：
// 一行 15:53+08:00（= 07:53Z）会被排在 07:53+00:00 的行**后面**，
// 尽管它们是同一时刻。
//
// 归一化成 UTC（+00:00）之后，同列里所有文本的偏移一致，
// 字符串比较恢复等价于时间比较。
//
// ## 为什么目标是「驱动原生格式」而不是 RFC3339Nano
//
// 实测驱动写出的就是空格分隔 + 显式偏移。
// 归一化成别的格式（比如 RFC3339Nano 的 T…Z）只是把「一种混用」
// 换成「另一种混用」（新行是 T…Z、老行是空格分隔）。
// 所以目标必须是驱动自己的格式。
//
// 解析失败时返回 ok=false —— 调用方保持原样。
func normalizeTimestamp(value string) (string, bool) {
	v := strings.TrimSpace(value)
	t, err := dbtime.Parse(v)
	if err != nil {
		return value, false
	}
	return dbtime.Format(t), true
}

// isTimestampColumn 判断一个列名是不是时间戳列。
//
// 靠列名而不是列类型：SQLite 的 datetime 列在 PRAGMA 里报的是
// "datetime" 或 "timestamp"，但 Gorm 建表时不同版本给的类型声明不一致，
// 用名字判断更稳，也更保守（只处理明确是时间戳的列）。
func isTimestampColumn(name string) bool {
	n := strings.ToLower(name)
	switch n {
	case "created_at", "updated_at", "deleted_at", "reviewed_at",
		"started_at", "finished_at", "applied_at", "last_message_at":
		return true
	}
	return false
}
