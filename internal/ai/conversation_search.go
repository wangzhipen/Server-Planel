package ai

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"
)

// SearchConversations finds the person's conversations whose title or
// question and answer text contain query (case-insensitive), newest first,
// each with a short piece of the text that matched.
func (s *Service) SearchConversations(ctx context.Context, userID, query string, limit int) ([]Conversation, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	query = strings.TrimSpace(query)
	if utf8.RuneCountInString(query) < 2 || len(query) > 200 {
		return nil, ErrInvalid
	}
	if limit < 1 || limit > 50 {
		limit = 30
	}
	pattern := "%" + likeEscape(strings.ToLower(query)) + "%"
	rows, err := s.db.QueryContext(ctx, `SELECT c.id,c.title,c.default_host_id,c.created_at,c.updated_at FROM ai_conversations c
WHERE c.user_id=? AND (LOWER(c.title) LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM ai_messages m WHERE m.conversation_id=c.id AND m.role IN ('user','assistant') AND LOWER(m.content) LIKE ? ESCAPE '\'))
ORDER BY c.updated_at DESC, c.id DESC LIMIT ?`, userID, pattern, pattern, limit)
	if err != nil {
		return nil, err
	}
	items := []Conversation{}
	for rows.Next() {
		var item Conversation
		var created, updated string
		if err := rows.Scan(&item.ID, &item.Title, &item.DefaultHostID, &created, &updated); err != nil {
			rows.Close()
			return nil, err
		}
		item.UserID = userID
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		items = append(items, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for index := range items {
		if strings.Contains(strings.ToLower(items[index].Title), strings.ToLower(query)) {
			continue
		}
		var content string
		if s.db.QueryRowContext(ctx, `SELECT content FROM ai_messages WHERE conversation_id=? AND role IN ('user','assistant') AND LOWER(content) LIKE ? ESCAPE '\' ORDER BY created_at DESC LIMIT 1`, items[index].ID, pattern).Scan(&content) == nil {
			items[index].Match = matchSnippet(content, query, 40)
		}
	}
	return items, nil
}

// likeEscape makes text match literally inside a LIKE pattern.
func likeEscape(text string) string {
	return strings.NewReplacer(`\`, `\`, `%`, `\%`, `_`, `\_`).Replace(text)
}

// matchSnippet is the text around the first match, about width runes on
// each side, on one line.
func matchSnippet(content, query string, width int) string {
	runes := []rune(strings.Join(strings.Fields(content), " "))
	lower := []rune(strings.ToLower(string(runes)))
	needle := []rune(strings.ToLower(strings.TrimSpace(query)))
	at := -1
	for index := 0; index+len(needle) <= len(lower); index++ {
		if string(lower[index:index+len(needle)]) == string(needle) {
			at = index
			break
		}
	}
	if at < 0 {
		at = 0
	}
	start, end := max(0, at-width), min(len(runes), at+len(needle)+width)
	out := string(runes[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(runes) {
		out += "…"
	}
	return out
}
