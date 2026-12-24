package chat

import (
	"context"
	"strings"

	"github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/pkg/apperr"
)

// Check resolves everything a run needs without writing anything, so the HTTP
// layer can still answer with a proper JSON error before opening the SSE stream.
func (s *Service) Check(ctx context.Context, convID string, in StreamInput) error {
	conv, err := s.convs.Get(ctx, convID)
	if err != nil {
		return err
	}
	if err := s.ensureConversationWorkspace(ctx, conv.WorkspaceID); err != nil {
		return err
	}
	b, err := s.bots.Get(ctx, conv.BotID)
	if err != nil {
		return err
	}
	allowEmpty := in.RegenerateMessageID != "" || len(in.AttachmentIDs) > 0
	if err := validateAttachments(in.AttachmentIDs); err != nil {
		return err
	}
	if err := validateContent(in.Content, allowEmpty); err != nil {
		return err
	}
	configID := pickChatConfigID(in.ModelConfigID, conv.ModelConfigID, b.ModelConfigID)
	resolved, err := s.configs.Resolve(ctx, conv.WorkspaceID, configID)
	if err != nil {
		return err
	}
	if models.NormalizeCategory(resolved.Category) != models.CategoryChat {
		return apperr.BadRequest("对话只能使用「模型」分类的配置")
	}
	// 能力位校验：给不支持视觉的模型发图，必须在**开流之前**拦住。
	//
	// 不拦的后果：图片照样塞进请求，由供应商报一个
	// 「image_url is not supported by this model」之类的英文错误。
	// 用户看到的是一句莫名其妙的话，而且已经等了上传时间。
	if err := requireVision(resolved, in.AttachmentIDs); err != nil {
		return err
	}
	return nil
}

// requireVision 校验「带图的消息」用的是支持视觉的模型。
//
// 无图时直接放行——文本模型照常能用。
func requireVision(resolved *models.Resolved, attachmentIDs []string) error {
	if len(attachmentIDs) == 0 {
		return nil
	}
	if resolved.Capabilities.Vision {
		return nil
	}
	name := strings.TrimSpace(resolved.DisplayName)
	if name == "" {
		name = resolved.ModelCode
	}
	return apperr.BadRequest("模型「" + name + "」不支持读图。" +
		"请换一个支持视觉的模型（模型设置里带「视觉」标记的那些），或去掉图片后再发送。")
}

func (s *Service) ensureConversationWorkspace(ctx context.Context, workspaceID string) error {
	requested := WorkspaceIDFrom(ctx)
	if requested == "" {
		return nil
	}
	if requested != workspaceID {
		return apperr.NotFound("conversation not found")
	}
	return nil
}

type workspaceCtxKey struct{}

func WithWorkspaceID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, workspaceCtxKey{}, id)
}

func WorkspaceIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(workspaceCtxKey{}).(string)
	return id
}

func pickChatConfigID(ids ...string) string {
	for _, id := range ids {
		if strings.TrimSpace(id) != "" {
			return id
		}
	}
	return ""
}
