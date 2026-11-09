package ai

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
)

// Answer ratings: the person who asked marks an answer helpful or not, with
// an optional note on what was wrong. The ratings show which models and
// which kinds of question go badly, on the usage page.

func init() {
	extensionTables = append(extensionTables,
		`CREATE TABLE IF NOT EXISTS ai_answer_feedback (message_id TEXT PRIMARY KEY, user_id TEXT NOT NULL, conversation_id TEXT NOT NULL, rating TEXT NOT NULL, note TEXT NOT NULL, model TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS ai_answer_feedback_user ON ai_answer_feedback (user_id, created_at)`,
	)
}

// AnswerFeedback is one rating of one answer.
type AnswerFeedback struct {
	MessageID      string    `json:"messageId"`
	ConversationID string    `json:"conversationId"`
	Rating         string    `json:"rating"` // up | down
	Note           string    `json:"note,omitempty"`
	Model          string    `json:"model,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
	// Title is the conversation's, filled in by the stats.
	Title string `json:"title,omitempty"`
}

// ModelFeedback counts one model's ratings.
type ModelFeedback struct {
	Model string `json:"model"`
	Up    int    `json:"up"`
	Down  int    `json:"down"`
}

// FeedbackStats sums up a person's ratings since a time.
type FeedbackStats struct {
	Up     int              `json:"up"`
	Down   int              `json:"down"`
	Models []ModelFeedback  `json:"models"`
	Recent []AnswerFeedback `json:"recent"`
}

// answerMessageID is the stored answer being rated: a message ID from a
// loaded conversation, or the answer of a turn just run, by its request ID.
func answerMessageID(userID, conversationID, messageID, requestID string) string {
	if messageID = strings.TrimSpace(messageID); messageID != "" {
		return messageID
	}
	if requestID = strings.TrimSpace(requestID); requestID != "" {
		return requestMessageID(userID, conversationID, requestID, "assistant")
	}
	return ""
}

// SetAnswerFeedback rates one of the person's own answers; an empty rating
// takes the rating back.
func (s *Service) SetAnswerFeedback(ctx context.Context, userID, conversationID, messageID, requestID, rating, note string) (AnswerFeedback, error) {
	if !s.extensions() {
		return AnswerFeedback{}, ErrUnavailable
	}
	if rating != "up" && rating != "down" && rating != "" {
		return AnswerFeedback{}, ErrInvalid
	}
	id := answerMessageID(userID, conversationID, messageID, requestID)
	if id == "" || conversationID == "" {
		return AnswerFeedback{}, ErrInvalid
	}
	message, err := getMessageByID(ctx, s.db, userID, conversationID, id)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, ErrNotFound) {
		return AnswerFeedback{}, ErrNotFound
	}
	if err != nil {
		return AnswerFeedback{}, err
	}
	if message.Role != "assistant" {
		return AnswerFeedback{}, ErrInvalid
	}
	if rating == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM ai_answer_feedback WHERE message_id=? AND user_id=?`, id, userID)
		return AnswerFeedback{MessageID: id, ConversationID: conversationID}, err
	}
	item := AnswerFeedback{MessageID: id, ConversationID: conversationID, Rating: rating, Model: message.Model, CreatedAt: time.Now().UTC()}
	if rating == "down" {
		item.Note = clipRunes(strings.TrimSpace(note), 500)
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO ai_answer_feedback (message_id,user_id,conversation_id,rating,note,model,created_at) VALUES (?,?,?,?,?,?,?) ON CONFLICT (message_id) DO UPDATE SET rating=excluded.rating,note=excluded.note,model=excluded.model,created_at=excluded.created_at`,
		item.MessageID, userID, item.ConversationID, item.Rating, item.Note, item.Model, item.CreatedAt.Format(time.RFC3339Nano))
	return item, err
}

// ConversationFeedback is the ratings in one of the person's conversations, by message.
func (s *Service) ConversationFeedback(ctx context.Context, userID, conversationID string) (map[string]string, error) {
	out := map[string]string{}
	if !s.extensions() {
		return out, nil
	}
	if _, err := getConversation(ctx, s.db, userID, conversationID); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT message_id,rating FROM ai_answer_feedback WHERE user_id=? AND conversation_id=?`, userID, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, rating string
		if err := rows.Scan(&id, &rating); err != nil {
			return nil, err
		}
		out[id] = rating
	}
	return out, rows.Err()
}

// AnswerFeedbackStats sums the person's ratings since a time, with the
// latest unhelpful answers to look into.
func (s *Service) AnswerFeedbackStats(ctx context.Context, userID string, since time.Time) (FeedbackStats, error) {
	stats := FeedbackStats{Models: []ModelFeedback{}, Recent: []AnswerFeedback{}}
	if !s.extensions() {
		return stats, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT f.message_id,f.conversation_id,f.rating,f.note,f.model,f.created_at,COALESCE(c.title,'') FROM ai_answer_feedback f LEFT JOIN ai_conversations c ON c.id=f.conversation_id WHERE f.user_id=? AND f.created_at>=? ORDER BY f.created_at DESC`, userID, since.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return stats, err
	}
	defer rows.Close()
	models := map[string]*ModelFeedback{}
	for rows.Next() {
		var item AnswerFeedback
		var created string
		if err := rows.Scan(&item.MessageID, &item.ConversationID, &item.Rating, &item.Note, &item.Model, &created, &item.Title); err != nil {
			return stats, err
		}
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		model := models[item.Model]
		if model == nil {
			model = &ModelFeedback{Model: item.Model}
			models[item.Model] = model
		}
		if item.Rating == "up" {
			stats.Up++
			model.Up++
		} else {
			stats.Down++
			model.Down++
			if len(stats.Recent) < 20 {
				stats.Recent = append(stats.Recent, item)
			}
		}
	}
	for _, model := range models {
		stats.Models = append(stats.Models, *model)
	}
	sort.Slice(stats.Models, func(i, j int) bool {
		a, b := stats.Models[i], stats.Models[j]
		return a.Up+a.Down > b.Up+b.Down || a.Up+a.Down == b.Up+b.Down && a.Model < b.Model
	})
	return stats, rows.Err()
}
