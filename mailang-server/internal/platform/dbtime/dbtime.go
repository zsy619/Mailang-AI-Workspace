// Package dbtime 提供**数据库时间戳的统一约定**。
//
// 它是一个**叶子包**（不依赖任何模块），因为三方都要用它：
//   - platform/database：给 Gorm 配 NowFunc
//   - 各模块的测试夹具：让测试里的库与生产库行为一致
//   - platform/cursor：游标里的时间戳格式
//
// ## 为什么单独成包
//
// 它原本在 platform/database 里，但那样各模块的测试就得 import
// database —— 而 database 依赖各模块（迁移里要 AutoMigrate 那些模型），
// 于是形成**测试期的 import 循环**。
//
// ## 约定：所有自动时间戳用 UTC
//
// Gorm 的默认 NowFunc 是 time.Now().Local()（本地时区）。
// 实测后果：同一条写入路径产出的时间戳文本**偏移量取决于进程时区**：
//
//	Create（显式 time.Time）： "2026-12-24 07:53:31.547479+00:00"
//	Update（autoUpdateTime）： "2026-12-24 15:53:31.548512+08:00"  ← Local
//
// 而 SQLite 把 datetime 存成**文本** → `updated_at < ?` 是字符串比较。
// 同一列里混着两种偏移时，字符串序**不等价于**时间序
// （"+08:00" > "+00:00"），排序与游标翻页都会错。
//
// 统一成 UTC 后，偏移恒为 +00:00，字符串序 == 时间序。
// 这与 AGENTS.md「时间统一 UTC」是同一条约束。
package dbtime

import "time"

// Layout 是时间戳的**存储格式**。
//
// 实测 glebarez/sqlite（modernc 驱动）把 time.Time 绑定成参数时，
// 用的就是这个格式：空格分隔 + 显式偏移。
// 小数秒用 .999999999（可选）—— 驱动的实际位数随精度变化
// （五位、六位都有），Go 的这个布局有完全相同的行为：去掉尾随零。
//
// 归一化迁移（版本 18）与游标编码都必须用这个格式，
// 否则同一列里会混进多种文本表示，字符串比较随之失效。
const Layout = "2006-01-02 15:04:05.999999999-07:00"

// Now 是 Gorm 的 NowFunc：所有自动时间戳都用 UTC。
//
// 用法：gorm.Config{NowFunc: dbtime.Now}
func Now() time.Time { return time.Now().UTC() }

// Format 把时间格式化成存储格式（UTC）。
func Format(t time.Time) string {
	return t.UTC().Format(Layout)
}

// Parse 解析时间戳文本。
//
// 接受多种布局：存储格式、RFC3339Nano、RFC3339 等 ——
// 历史数据可能来自不同驱动版本或人工导入。
//
// 解析不出来时返回错误：调用方应当**保持原样**（宁可这一行不归一化，
// 也不要把它改错）。
func Parse(s string) (time.Time, error) {
	for _, layout := range []string{
		Layout,
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02T15:04:05.999999999-07:00",
		"2006-01-02T15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, errBadTime
}

type timeError string

func (e timeError) Error() string { return string(e) }

const errBadTime = timeError("dbtime: 无法解析时间戳")
