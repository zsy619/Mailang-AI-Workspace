package chat

import (
	"context"
)

// Check resolves everything a run needs without writing anything, so the HTTP
// layer can still answer with a proper JSON error before opening the SSE stream.
func (s *Service) Check(ctx context.Context, convID string, in StreamInput) error {
	conv, err := s.convs.Get(ctx, convID)
	if err != nil {
		return err
	}
	b, err := s.bots.Get(ctx, conv.BotID)
	if err != nil {
		return err
	}
	if err := validateContent(in.Content, in.RegenerateMessageID != ""); err != nil {
		return err
	}
	configID := in.ModelConfigID
	if configID == "" {
		configID = b.ModelConfigID
	}
	if _, err := s.configs.Resolve(ctx, conv.WorkspaceID, configID); err != nil {
		return err
	}
	return nil
}
