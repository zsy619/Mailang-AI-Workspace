package database

import (
	"time"

	"gorm.io/gorm"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
)

// EnsureCatalog backfills category fields and registers built-in image/video
// models on existing databases. It never overwrites user-created configs.
func EnsureCatalog(db *gorm.DB) error {
	now := time.Now().UTC()
	if err := db.Model(&modelmod.Provider{}).Where("id IN ?", []string{MockProviderID, OpenAIProviderID, DeepSeekProviderID, AnthropicProviderID}).Update("builtin", true).Error; err != nil {
		return err
	}
	if err := db.Model(&modelmod.Model{}).Where("category = '' OR category IS NULL").Update("category", modelmod.CategoryChat).Error; err != nil {
		return err
	}
	if err := db.Model(&modelmod.ModelConfig{}).Where("category = '' OR category IS NULL").Update("category", modelmod.CategoryChat).Error; err != nil {
		return err
	}

	extras := []modelmod.Model{
		{ID: MockImageModelID, ProviderID: MockProviderID, ModelCode: "mailang-demo-image", DisplayName: "麦浪演示图像", Category: modelmod.CategoryImage},
		{ID: MockVideoModelID, ProviderID: MockProviderID, ModelCode: "mailang-demo-video", DisplayName: "麦浪演示视频", Category: modelmod.CategoryVideo},
		{ID: DallE3ModelID, ProviderID: OpenAIProviderID, ModelCode: "dall-e-3", DisplayName: "DALL·E 3", Category: modelmod.CategoryImage},
	}
	for i := range extras {
		var n int64
		if err := db.Model(&modelmod.Model{}).Where("id = ? OR (provider_id = ? AND model_code = ?)", extras[i].ID, extras[i].ProviderID, extras[i].ModelCode).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		var providerCount int64
		if err := db.Model(&modelmod.Provider{}).Where("id = ?", extras[i].ProviderID).Count(&providerCount).Error; err != nil {
			return err
		}
		if providerCount == 0 {
			continue
		}
		extras[i].CreatedAt = now
		extras[i].UpdatedAt = now
		if err := db.Create(&extras[i]).Error; err != nil {
			return err
		}
	}

	var wsCount int64
	if err := db.Table("sys_workspace").Count(&wsCount).Error; err != nil {
		return err
	}
	if wsCount == 0 {
		return nil
	}

	if err := ensureMediaConfig(db, DefaultImageConfigID, MockImageModelID, "mailang-demo-image", "麦浪演示图像", modelmod.CategoryImage, now); err != nil {
		return err
	}
	if err := ensureMediaConfig(db, DefaultVideoConfigID, MockVideoModelID, "mailang-demo-video", "麦浪演示视频", modelmod.CategoryVideo, now); err != nil {
		return err
	}

	var imageCfg modelmod.ModelConfig
	_ = db.Where("workspace_id = ? AND category = ? AND enabled = ?", DefaultWSID, modelmod.CategoryImage, true).Order("is_default desc").First(&imageCfg).Error
	var videoCfg modelmod.ModelConfig
	_ = db.Where("workspace_id = ? AND category = ? AND enabled = ?", DefaultWSID, modelmod.CategoryVideo, true).Order("is_default desc").First(&videoCfg).Error
	if imageCfg.ID != "" {
		_ = db.Model(&botmod.Bot{}).Where("workspace_id = ? AND (image_model_config_id = '' OR image_model_config_id IS NULL)", DefaultWSID).Update("image_model_config_id", imageCfg.ID).Error
	}
	if videoCfg.ID != "" {
		_ = db.Model(&botmod.Bot{}).Where("workspace_id = ? AND (video_model_config_id = '' OR video_model_config_id IS NULL)", DefaultWSID).Update("video_model_config_id", videoCfg.ID).Error
	}
	return nil
}

func ensureMediaConfig(db *gorm.DB, id, modelID, code, name, category string, now time.Time) error {
	var n int64
	if err := db.Model(&modelmod.ModelConfig{}).Where("workspace_id = ? AND category = ?", DefaultWSID, category).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	cfg := modelmod.ModelConfig{
		ID: id, WorkspaceID: DefaultWSID, ProviderID: MockProviderID, ModelID: modelID,
		ModelCode: code, DisplayName: name, Category: category, IsDefault: true, Enabled: true,
		CreatedAt: now, UpdatedAt: now,
	}
	return db.Create(&cfg).Error
}
