package ai

import (
	"context"
	"errors"
	"strings"
)

// Going back to a message (DA7): every user message is a checkpoint, the
// moment it was saved. Going back takes the conversation's file changes made
// since then out of the workspaces (the changes are put back from their
// snapshots, by the caller in aitools), or cuts the conversation from that
// message on, or both. The runs keep their history; only the transcript is cut.

var (
	ErrCheckpointNotFound = errorText("找不到这条消息，可能已经被回退掉了")
	ErrNotUserMessage     = errorText("只能回到用户发的消息")
)

// MessageCheckpoint is where a user message put the conversation.
type MessageCheckpoint struct {
	Message Message
	// At is the message's stored time; changes and messages from then on
	// come after the checkpoint.
	At string
}

// ConversationCheckpoint finds the user message to go back to, by its id or
// by the request that sent it.
func (s *Service) ConversationCheckpoint(ctx context.Context, userID, conversationID, messageID, requestID string) (MessageCheckpoint, error) {
	if s == nil || s.db == nil {
		return MessageCheckpoint{}, ErrUnavailable
	}
	messageID = strings.TrimSpace(messageID)
	if messageID == "" && strings.TrimSpace(requestID) != "" {
		messageID = requestMessageID(userID, conversationID, strings.TrimSpace(requestID), "user")
	}
	if messageID == "" {
		return MessageCheckpoint{}, ErrInvalid
	}
	message, err := getMessageByID(ctx, s.db, userID, conversationID, messageID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return MessageCheckpoint{}, err
		}
		return MessageCheckpoint{}, ErrCheckpointNotFound
	}
	if message.Role != "user" {
		return MessageCheckpoint{}, ErrNotUserMessage
	}
	var at string
	if err := s.db.QueryRowContext(ctx, `SELECT created_at FROM ai_messages WHERE id=? AND conversation_id=?`, messageID, conversationID).Scan(&at); err != nil {
		return MessageCheckpoint{}, ErrCheckpointNotFound
	}
	return MessageCheckpoint{Message: message, At: at}, nil
}

// ConversationBusy: a run of this conversation is still going.
func (s *Service) ConversationBusy(userID, conversationID string) bool {
	s.runs.mu.Lock()
	defer s.runs.mu.Unlock()
	for _, run := range s.runs.items {
		run.mu.Lock()
		running := !run.done
		run.mu.Unlock()
		if running && run.userID == userID && run.conversationID == conversationID {
			return true
		}
	}
	return false
}

// ChangesSince are the conversation's file changes (not yet undone) made at
// or after the checkpoint, by workspace.
func (s *Service) ChangesSince(ctx context.Context, userID, conversationID string, point MessageCheckpoint) (map[string][]string, error) {
	if !s.extensions() {
		return nil, ErrUnavailable
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.workspace_id FROM ai_ws_changes c JOIN ai_runs r ON r.id = c.run_id WHERE r.conversation_id=? AND r.user_id=? AND c.user_id=? AND c.reverted=0 AND c.created_at>=? ORDER BY c.created_at`, conversationID, userID, userID, point.At)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var id, workspaceID string
		if err := rows.Scan(&id, &workspaceID); err != nil {
			return nil, err
		}
		out[workspaceID] = append(out[workspaceID], id)
	}
	return out, rows.Err()
}

// DiscardStagedSince drops the conversation's edits staged since the
// checkpoint: going back to a message takes them away too.
func (s *Service) DiscardStagedSince(ctx context.Context, userID, conversationID string, point MessageCheckpoint) (int, error) {
	if !s.extensions() {
		return 0, nil
	}
	return s.discardStagedSince(ctx, userID, conversationID, point.At)
}

// CutConversation removes the checkpoint's message and everything after it
// from the transcript, and the summary that may have covered them.
func (s *Service) CutConversation(ctx context.Context, userID, conversationID string, point MessageCheckpoint) (int, error) {
	if s == nil || s.db == nil {
		return 0, ErrUnavailable
	}
	if _, err := getConversation(ctx, s.db, userID, conversationID); err != nil {
		return 0, ErrNotFound
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM ai_messages WHERE conversation_id=? AND created_at>=?`, conversationID, point.At)
	if err != nil {
		return 0, err
	}
	removed, _ := result.RowsAffected()
	_, _ = s.db.ExecContext(ctx, `DELETE FROM ai_conversation_summaries WHERE user_id=? AND conversation_id=?`, userID, conversationID)
	return int(removed), nil
}
