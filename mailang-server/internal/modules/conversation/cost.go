package conversation

import "gorm.io/gorm"

// conversationCosts returns total cost per conversation in one query, so list and
// detail views never turn into an N+1.
func conversationCosts(db *gorm.DB, conversationIDs []string) (map[string]int64, error) {
	out := make(map[string]int64, len(conversationIDs))
	if len(conversationIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		ConversationID string
		Total          int64
	}
	err := db.Model(&Message{}).
		Select("conversation_id, COALESCE(SUM(cost_micros), 0) AS total").
		Where("conversation_id IN ?", conversationIDs).
		Group("conversation_id").
		Scan(&rows).Error
	if err != nil {
		return out, err
	}
	for _, row := range rows {
		out[row.ConversationID] = row.Total
	}
	return out, nil
}
