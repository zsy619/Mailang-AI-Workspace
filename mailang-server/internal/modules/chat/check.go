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
	if err := validateContent(in.Content, in.RegenerateMessageID != ""); err != nil {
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
	return nil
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
