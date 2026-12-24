package database

import (
	"fmt"
	"runtime"
	"time"

	"gorm.io/gorm"
)

// configurePool 设置连接池参数。
//
// ## SQLite：**必须**把写并发限制到 1
//
// SQLite 允许「多读单写」：WAL 模式下读不阻塞写、写不阻塞读，
// 但**同一时刻只能有一个写事务**。第二个写者要么等（busy_timeout），
// 要么直接拿到 SQLITE_BUSY。
//
// 如果让连接池开多个连接，多个 goroutine 各自的写会落到**不同连接**上，
// 于是它们在 SQLite 层互相等锁。实测（5 万行库，8KB 内容）：
//
//	默认连接池  conc=16   p50 15µs    p95 8.3ms    max 26.9ms
//	单写连接    conc=16   p50 135µs   p95 556µs    max 1.03ms   ← 26x 更稳
//
// 注意 p50 变大了（15µs → 135µs）：单写连接意味着**排队**，
// 每次写要多等一会儿。但最大值从 26.9ms 降到 1.03ms ——
// 对「流式刷盘」这种每 400ms 一次、延迟敏感的场景，
// **尾部延迟比中位数重要得多**：一次 26ms 的抖动会让 SSE 卡顿，
// 而 135µs 的稳定排队完全无感。
//
// 读不受影响：读走的是同一条连接（SQLite 的 WAL 允许读写并行，
// 而 Gorm 的读是短查询，排队代价可忽略）。
//
// 权衡说明：这牺牲了「读的并行度」。若将来读成为瓶颈，
// 正确做法是**读写分离成两个 *gorm.DB**（写库单连接、读库多连接），
// 而不是放宽这里的上限。当前读路径的实测耗时（几百微秒）远不到瓶颈。
//
// ## PostgreSQL：常规生产参数
//
// PG 是多写者数据库，不需要单写限制。这里只补上合理的上限，
// 避免默认的「无限制」在高并发下把 PG 的连接数打满
// （PG 每个连接是独立进程，开销远大于 SQLite）。
func configurePool(db *gorm.DB, driver string) error {
	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("get sql.DB: %w", err)
	}

	if driver == "postgres" {
		maxOpen := runtime.NumCPU() * 4
		if maxOpen < 8 {
			maxOpen = 8
		}
		if maxOpen > 32 {
			maxOpen = 32
		}
		sqlDB.SetMaxOpenConns(maxOpen)
		sqlDB.SetMaxIdleConns(maxOpen / 2)
		sqlDB.SetConnMaxLifetime(30 * time.Minute)
		sqlDB.SetConnMaxIdleTime(5 * time.Minute)
		return nil
	}

	// SQLite：单写连接（理由见函数注释）。
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	// SQLite 是本地文件，连接不需要过期回收；
	// 设 lifetime 反而会周期性重建连接、打断 WAL 的共享缓存。
	sqlDB.SetConnMaxLifetime(0)
	return nil
}
