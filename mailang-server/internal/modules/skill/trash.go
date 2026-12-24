package skill

import (
	"context"
	"strings"

	"gorm.io/gorm"

	"github.com/mailang/mailang-server/pkg/apperr"
)

// Delete 把 Skill 移入回收站（软删除）。
//
// 为什么不直接删：Skill 常被多个 Bot 绑定，一次手滑就会让
// 多个 Bot 同时失去这个能力，而且没法找回。移入回收站后还能恢复。
//
// 绑定关系**保留**：软删除只是「藏起来」，
// BoundToBot 会过滤掉已删除的 Skill，所以它不再影响提示词；
// 恢复后绑定原样回来，用户不用挨个 Bot 重新勾选。
// 彻底删除（Purge）时才真正断开绑定。
//
// 内置 Skill 不可删除：删了新空间就失去引导能力，用户也无从恢复。
func (s *Service) Delete(ctx context.Context, workspaceID, id string) error {
	row, err := s.get(ctx, workspaceID, id)
	if err != nil {
		return err
	}
	// 内置 Skill 可改不可删。
	if row.Builtin {
		return apperr.BadRequest("内置 Skill 不可删除，可以停用")
	}
	if err := s.db.WithContext(ctx).Delete(&Skill{}, "id = ?", row.ID).Error; err != nil {
		return apperr.Wrap(err, "delete skill")
	}
	return nil
}

// Restore 从回收站恢复一个 Skill。
//
// 绑定关系原样回来：软删除时没有断绑定，所以恢复后一切如初。
func (s *Service) Restore(ctx context.Context, workspaceID, id string) (DTO, error) {
	res := s.db.WithContext(ctx).Unscoped().Model(&Skill{}).
		Where("id = ? AND workspace_id = ? AND deleted_at IS NOT NULL", id, workspaceID).
		Update("deleted_at", nil)
	if res.Error != nil {
		return DTO{}, apperr.Wrap(res.Error, "restore skill")
	}
	if res.RowsAffected == 0 {
		// 要么不存在，要么本来就没删，要么属于别的空间。
		return DTO{}, apperr.NotFound("skill not found or not deleted")
	}
	return s.Get(ctx, workspaceID, id)
}

// Purge 彻底删除一个已在回收站里的 Skill。
//
// 刻意要求「先软删除」才能调用：删除因此变成两步——
// 误点一次只进回收站（可恢复），确认要销毁才走 purge。
func (s *Service) Purge(ctx context.Context, workspaceID, id string) error {
	var row Skill
	if err := s.db.WithContext(ctx).Unscoped().First(&row, "id = ?", id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return apperr.NotFound("skill not found")
		}
		return apperr.Wrap(err, "load skill")
	}
	if row.WorkspaceID != workspaceID {
		return apperr.NotFound("skill not found")
	}
	if !row.DeletedAt.Valid {
		return apperr.Conflict("请先删除 Skill（移入回收站）再彻底删除")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 软删除时绑定已经断了，这里再清一次是为了兜住
		// 「先绑后删」顺序异常留下的残行。
		if err := tx.Where("skill_id = ?", row.ID).Delete(&BotSkill{}).Error; err != nil {
			return err
		}
		return tx.Unscoped().Delete(&Skill{}, "id = ?", row.ID).Error
	})
}

// PurgeAll 清空一个工作空间的 Skill 回收站，返回实际销毁的数量。
//
// 与 Purge 相同的两步约束：只处理已软删除的 Skill，绝不碰在用数据。
func (s *Service) PurgeAll(ctx context.Context, workspaceID string) (int, error) {
	var ids []string
	if err := s.db.WithContext(ctx).Unscoped().Model(&Skill{}).
		Where("workspace_id = ? AND deleted_at IS NOT NULL", workspaceID).
		Pluck("id", &ids).Error; err != nil {
		return 0, apperr.Wrap(err, "list trashed skills")
	}
	if len(ids) == 0 {
		return 0, nil
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("skill_id IN ?", ids).Delete(&BotSkill{}).Error; err != nil {
			return err
		}
		return tx.Unscoped().Where("id IN ?", ids).Delete(&Skill{}).Error
	})
	if err != nil {
		return 0, apperr.Wrap(err, "purge skill trash")
	}
	return len(ids), nil
}

// ListDeleted 返回回收站内容（已软删除的 Skill），最新删除在前。
func (s *Service) ListDeleted(ctx context.Context, workspaceID string, limit int) ([]DTO, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var items []Skill
	if err := s.db.WithContext(ctx).Unscoped().
		Where("workspace_id = ? AND deleted_at IS NOT NULL", workspaceID).
		Order("deleted_at desc").Limit(limit).Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "list deleted skills")
	}
	out := make([]DTO, 0, len(items))
	for i := range items {
		out = append(out, toDTO(&items[i]))
	}
	return out, nil
}

// TrashedCount 返回回收站里的 Skill 数量（用于 UI 显示角标）。
func (s *Service) TrashedCount(ctx context.Context, workspaceID string) (int64, error) {
	if strings.TrimSpace(workspaceID) == "" {
		return 0, nil
	}
	var n int64
	err := s.db.WithContext(ctx).Unscoped().Model(&Skill{}).
		Where("workspace_id = ? AND deleted_at IS NOT NULL", workspaceID).
		Count(&n).Error
	if err != nil {
		return 0, apperr.Wrap(err, "count trashed skills")
	}
	return n, nil
}
