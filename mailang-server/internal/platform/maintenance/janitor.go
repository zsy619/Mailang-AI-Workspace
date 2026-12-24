// Package maintenance 负责周期性的数据清洁。
//
// 这里做三件事，按「越不可逆越保守」排序：
//  1. 孤儿 run：指向已不存在会话的运行记录。没有任何用户内容，随时可清。
//  2. 僵尸消息：崩溃后卡在 streaming/pending 的记录，回收为 failed。保留内容。
//  3. 过期回收站：软删除超过保留期的会话，连同消息一起销毁。**不可逆**。
//
// 第 3 项默认 30 天，且可以用 MAILANG_TRASH_RETENTION_DAYS=0 彻底关闭。
// 每次执行都会打印实际影响行数，避免「悄悄删了东西」。
package maintenance

import (
	"context"
	"fmt"
	"log"
	"time"

	"gorm.io/gorm"
)

type Stats struct {
	OrphanRuns     int64 `json:"orphan_runs"`
	ZombieMessages int64 `json:"zombie_messages"`
	ExpiredTrash   int64 `json:"expired_trash"`
	PurgedMessages int64 `json:"purged_messages"`
	PurgedParts    int64 `json:"purged_parts"`
	PurgedRuns     int64 `json:"purged_runs"`
	// ExpiredSkillTrash 是过期的 Skill 回收站条目数。
	ExpiredSkillTrash int64 `json:"expired_skill_trash"`
	// PurgedSkills 是被彻底销毁的 Skill 数。
	PurgedSkills int64 `json:"purged_skills"`
}

func (s Stats) Empty() bool {
	return s.OrphanRuns == 0 && s.ZombieMessages == 0 && s.ExpiredTrash == 0 && s.ExpiredSkillTrash == 0
}

func (s Stats) String() string {
	return fmt.Sprintf(
		"孤儿 run=%d，僵尸消息=%d，过期回收站=%d（连带消息=%d/part=%d/run=%d），过期 Skill 回收站=%d（销毁 Skill=%d）",
		s.OrphanRuns, s.ZombieMessages, s.ExpiredTrash, s.PurgedMessages, s.PurgedParts, s.PurgedRuns,
		s.ExpiredSkillTrash, s.PurgedSkills,
	)
}

type Janitor struct {
	db *gorm.DB
	// RetentionDays <= 0 表示不清理回收站（只做前两项）。
	RetentionDays int
	// ZombieAfter 是判定「僵尸消息」的静默时长。
	ZombieAfter time.Duration
	// Interval 是后台巡检间隔。
	Interval time.Duration
}

func New(db *gorm.DB, retentionDays int) *Janitor {
	return &Janitor{
		db:            db,
		RetentionDays: retentionDays,
		ZombieAfter:   2 * time.Minute,
		Interval:      6 * time.Hour,
	}
}

// Preview 只统计会被处理的数量，不做任何修改。
func (j *Janitor) Preview(ctx context.Context) (Stats, error) {
	return j.collect(ctx, time.Now().UTC())
}

// Run 执行清理。dryRun 为真时等价于 Preview。
func (j *Janitor) Run(ctx context.Context, dryRun bool) (Stats, error) {
	now := time.Now().UTC()
	if dryRun {
		return j.collect(ctx, now)
	}

	// 1) 孤儿 run：不涉及用户内容，直接删。
	res := j.db.WithContext(ctx).Exec(
		`DELETE FROM ai_run WHERE conversation_id NOT IN (SELECT id FROM ai_conversation)`,
	)
	if res.Error != nil {
		return Stats{}, fmt.Errorf("delete orphan runs: %w", res.Error)
	}
	stats := Stats{OrphanRuns: res.RowsAffected}

	// 2) 僵尸消息：保留内容，只改状态。
	if j.ZombieAfter > 0 {
		cutoff := now.Add(-j.ZombieAfter)
		zres := j.db.WithContext(ctx).Exec(
			`UPDATE ai_message
			   SET status = 'failed', error = '服务重启，生成已中断', updated_at = ?
			 WHERE status IN ('streaming','pending') AND updated_at < ?`,
			now, cutoff,
		)
		if zres.Error != nil {
			return stats, fmt.Errorf("reconcile zombie messages: %w", zres.Error)
		}
		stats.ZombieMessages = zres.RowsAffected
	}

	// 3) 过期回收站：不可逆，默认 30 天，可用 0 关闭。
	//
	// 会话与 Skill 共用同一个保留期（MAILANG_TRASH_RETENTION_DAYS）：
	// 两者都是「误删可恢复」的用户数据，保留多久应该一致。
	if j.RetentionDays <= 0 {
		return stats, nil
	}
	cutoff := now.AddDate(0, 0, -j.RetentionDays)

	var ids []string
	if err := j.db.WithContext(ctx).Raw(
		`SELECT id FROM ai_conversation WHERE deleted_at IS NOT NULL AND deleted_at < ?`, cutoff,
	).Scan(&ids).Error; err != nil {
		return stats, fmt.Errorf("list expired trash: %w", err)
	}
	if len(ids) > 0 {
		err := j.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			parts := tx.Exec(
				`DELETE FROM ai_message_part WHERE message_id IN (SELECT id FROM ai_message WHERE conversation_id IN ?)`, ids,
			)
			if parts.Error != nil {
				return parts.Error
			}
			msgs := tx.Exec(`DELETE FROM ai_message WHERE conversation_id IN ?`, ids)
			if msgs.Error != nil {
				return msgs.Error
			}
			runs := tx.Exec(`DELETE FROM ai_run WHERE conversation_id IN ?`, ids)
			if runs.Error != nil {
				return runs.Error
			}
			conv := tx.Exec(`DELETE FROM ai_conversation WHERE id IN ?`, ids)
			if conv.Error != nil {
				return conv.Error
			}
			stats.PurgedParts = parts.RowsAffected
			stats.PurgedMessages = msgs.RowsAffected
			stats.PurgedRuns = runs.RowsAffected
			return nil
		})
		if err != nil {
			return stats, fmt.Errorf("purge expired trash: %w", err)
		}
		stats.ExpiredTrash = int64(len(ids))
	}

	// 4) 过期的 Skill 回收站：同样不可逆。
	//
	// Skill 不带消息历史，但要连同 Bot 绑定一起清——
	// 留着绑定行的话，它会指向一个不存在的 Skill，
	// 绑定查询会静默少一条，用户看不出「为什么刚绑的 Skill 不见了」。
	skillStats, err := j.purgeExpiredSkills(ctx, cutoff)
	if err != nil {
		return stats, err
	}
	stats.ExpiredSkillTrash = skillStats.expired
	stats.PurgedSkills = skillStats.purged
	return stats, nil
}

// skillPurgeStats 是 Skill 回收站清理的结果。
type skillPurgeStats struct {
	// expired 是被判定为过期的条目数。
	expired int64
	// purged 是真正销毁的条目数。
	purged int64
}

// purgeExpiredSkills 销毁过期（删除时间早于 cutoff）的 Skill 回收站条目。
//
// ai_skill / ai_bot_skill 是可选表（早期部署没有），表不存在时静默跳过。
func (j *Janitor) purgeExpiredSkills(ctx context.Context, cutoff time.Time) (skillPurgeStats, error) {
	var out skillPurgeStats
	if !j.db.WithContext(ctx).Migrator().HasTable("ai_skill") {
		return out, nil
	}

	var ids []string
	if err := j.db.WithContext(ctx).Raw(
		`SELECT id FROM ai_skill WHERE deleted_at IS NOT NULL AND deleted_at < ?`, cutoff,
	).Scan(&ids).Error; err != nil {
		return out, fmt.Errorf("list expired skill trash: %w", err)
	}
	out.expired = int64(len(ids))
	if len(ids) == 0 {
		return out, nil
	}

	err := j.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 绑定行要先清：它指向即将消失的 Skill。
		if tx.Migrator().HasTable("ai_bot_skill") {
			if err := tx.Exec(`DELETE FROM ai_bot_skill WHERE skill_id IN ?`, ids).Error; err != nil {
				return err
			}
		}
		// 用原始表名删，避开 Gorm 对软删除字段的隐式过滤。
		res := tx.Exec(`DELETE FROM ai_skill WHERE id IN ?`, ids)
		if res.Error != nil {
			return res.Error
		}
		out.purged = res.RowsAffected
		return nil
	})
	if err != nil {
		return out, fmt.Errorf("purge expired skill trash: %w", err)
	}
	return out, nil
}

// collect 是「只算不改」的实现，供 Preview 与 dryRun 共用。
func (j *Janitor) collect(ctx context.Context, now time.Time) (Stats, error) {
	var stats Stats

	if err := j.db.WithContext(ctx).Raw(
		`SELECT COUNT(*) FROM ai_run WHERE conversation_id NOT IN (SELECT id FROM ai_conversation)`,
	).Scan(&stats.OrphanRuns).Error; err != nil {
		return stats, err
	}

	if j.ZombieAfter > 0 {
		cutoff := now.Add(-j.ZombieAfter)
		if err := j.db.WithContext(ctx).Raw(
			`SELECT COUNT(*) FROM ai_message WHERE status IN ('streaming','pending') AND updated_at < ?`, cutoff,
		).Scan(&stats.ZombieMessages).Error; err != nil {
			return stats, err
		}
	}

	if j.RetentionDays > 0 {
		cutoff := now.AddDate(0, 0, -j.RetentionDays)
		if err := j.db.WithContext(ctx).Raw(
			`SELECT COUNT(*) FROM ai_conversation WHERE deleted_at IS NOT NULL AND deleted_at < ?`, cutoff,
		).Scan(&stats.ExpiredTrash).Error; err != nil {
			return stats, err
		}
		// Skill 回收站共用同一个保留期。
		// ai_skill 是可选表（早期部署没有），不存在时跳过。
		if j.db.WithContext(ctx).Migrator().HasTable("ai_skill") {
			if err := j.db.WithContext(ctx).Raw(
				`SELECT COUNT(*) FROM ai_skill WHERE deleted_at IS NOT NULL AND deleted_at < ?`, cutoff,
			).Scan(&stats.ExpiredSkillTrash).Error; err != nil {
				return stats, err
			}
		}
	}
	return stats, nil
}

// Start 启动后台巡检：启动时先跑一次，之后按 Interval 周期执行。
// 返回的函数用于停止（配合优雅退出）。
func (j *Janitor) Start(ctx context.Context) func() {
	done := make(chan struct{})
	go func() {
		// 启动即跑一次：崩溃残留的僵尸消息与孤儿 run 不该等到 6 小时后。
		j.runAndLog(ctx, "启动")

		ticker := time.NewTicker(j.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				j.runAndLog(ctx, "周期")
			}
		}
	}()

	var stopped bool
	return func() {
		if stopped {
			return
		}
		stopped = true
		close(done)
	}
}

func (j *Janitor) runAndLog(ctx context.Context, trigger string) {
	stats, err := j.Run(ctx, false)
	if err != nil {
		log.Printf("[mailang] 数据清洁失败（%s）: %v", trigger, err)
		return
	}
	if stats.Empty() {
		return
	}
	log.Printf("[mailang] 数据清洁完成（%s）: %s", trigger, stats.String())
}
