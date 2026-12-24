package database

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
)

// seedBotRevision 给种子 Bot 拍一张初始版本快照。
//
// 与迁移 11 里的 seedRevision 是两回事：
//   - 迁移 11 的回填处理**已有** Bot（升级场景）
//   - 这里的处理**新建**的种子 Bot（全新库场景）
//
// 迁移跑在 Seed 之前，所以全新库上的种子 Bot 拿不到迁移的回填。
// 不在这里补一张的话，用户会看到「3 个 Bot，但一个版本都没有」。
func seedBotRevision(tx *gorm.DB, b *botmod.Bot) error {
	var n int64
	if err := tx.Model(&botmod.Revision{}).Where("bot_id = ?", b.ID).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	snap := botmod.Snapshot{
		Name:               b.Name,
		Avatar:             b.Avatar,
		Description:        b.Description,
		SystemPrompt:       b.SystemPrompt,
		ModelConfigID:      b.ModelConfigID,
		ImageModelConfigID: b.ImageModelConfigID,
		VideoModelConfigID: b.VideoModelConfigID,
		Temperature:        b.Temperature,
		MaxTokens:          b.MaxTokens,
		WelcomeMessage:     b.WelcomeMessage,
		AllowTools:         b.AllowTools,
		RequireReview:      b.RequireReview,
		Tags:               splitTags(b.Tags),
		SkillIDs:           []string{},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	row := &botmod.Revision{
		ID:          uuid.NewString(),
		BotID:       b.ID,
		WorkspaceID: b.WorkspaceID,
		Version:     1,
		Payload:     string(raw),
		Summary:     "创建 Bot",
		CreatedAt:   b.CreatedAt,
	}
	if row.CreatedAt.IsZero() {
		row.CreatedAt = time.Now().UTC()
	}
	return tx.Create(row).Error
}
