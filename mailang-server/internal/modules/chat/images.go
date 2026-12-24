package chat

import (
	"context"
	"encoding/base64"
	"log"

	"github.com/mailang/mailang-server/internal/modules/gateway"
	"github.com/mailang/mailang-server/pkg/apperr"
)

// errTooManyAttachments 是附件超限时的错误。
var errTooManyAttachments = apperr.BadRequest("单条消息最多带 4 张图片")

// loadImages 把附件 id 读成 gateway.Image。
//
// 只在组装模型请求时调用——历史裁剪之后再读，
// 被砍掉的消息不会产生任何文件 IO。
//
// **读不到的图片直接跳过**，不阻断整次生成：
// 一条历史消息的图片文件被删掉了（清理、迁移事故），
// 不该让用户从此发不出消息。
func (s *Service) loadImages(ctx context.Context, workspaceID string, ids []string) []gateway.Image {
	if s.attachments == nil || len(ids) == 0 {
		return nil
	}
	out := make([]gateway.Image, 0, len(ids))
	for _, id := range ids {
		data, mime, err := s.attachments.ReadAttachment(ctx, workspaceID, id)
		if err != nil {
			log.Printf("[mailang] 读取图片附件失败（%s），已跳过: %v", id, err)
			continue
		}
		out = append(out, gateway.Image{
			MIME: mime,
			Data: base64.StdEncoding.EncodeToString(data),
		})
	}
	return out
}

// validateAttachments 校验附件数量与形状。
//
// 数量上限在 API 层就挡住，而不是等到拼请求时才发现——
// 那时用户已经等了上传的时间。
func validateAttachments(ids []string) error {
	seen := make(map[string]struct{}, len(ids))
	count := 0
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		count++
	}
	if count > maxAttachments {
		return errTooManyAttachments
	}
	return nil
}
