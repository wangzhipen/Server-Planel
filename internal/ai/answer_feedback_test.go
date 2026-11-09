package ai

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAnswerFeedback(t *testing.T) {
	service, _ := newTestService(t)
	ctx := context.Background()
	if !service.extensions() {
		t.Fatal("the SQLite constructor sets up the extension tables")
	}
	conversation, err := service.CreateConversation(ctx, "u1", "nginx 很慢", "")
	if err != nil {
		t.Fatal(err)
	}
	answerID := requestMessageID("u1", conversation.ID, "req-1", "assistant")
	if _, _, err := service.addMessageOnce(ctx, "u1", conversation.ID, Message{ID: requestMessageID("u1", conversation.ID, "req-1", "user"), Role: "user", Content: "为什么慢"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.addMessageOnce(ctx, "u1", conversation.ID, Message{ID: answerID, Role: "assistant", Content: "因为……", Model: "m1"}); err != nil {
		t.Fatal(err)
	}

	// The answer of a turn just run is found by its request ID.
	item, err := service.SetAnswerFeedback(ctx, "u1", conversation.ID, "", "req-1", "down", "  没看日志  ")
	if err != nil || item.MessageID != answerID || item.Note != "没看日志" || item.Model != "m1" {
		t.Fatalf("rate by request: %+v %v", item, err)
	}
	ratings, err := service.ConversationFeedback(ctx, "u1", conversation.ID)
	if err != nil || ratings[answerID] != "down" {
		t.Fatalf("ratings: %v %v", ratings, err)
	}
	// Changing the rating replaces it; a helpful one keeps no note.
	if item, err = service.SetAnswerFeedback(ctx, "u1", conversation.ID, answerID, "", "up", "ignored"); err != nil || item.Note != "" {
		t.Fatalf("re-rate: %+v %v", item, err)
	}
	stats, err := service.AnswerFeedbackStats(ctx, "u1", time.Now().Add(-time.Hour))
	if err != nil || stats.Up != 1 || stats.Down != 0 || len(stats.Models) != 1 || stats.Models[0].Model != "m1" {
		t.Fatalf("stats: %+v %v", stats, err)
	}

	// Questions, other people's conversations and odd ratings are refused.
	if _, err := service.SetAnswerFeedback(ctx, "u1", conversation.ID, requestMessageID("u1", conversation.ID, "req-1", "user"), "", "up", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rating a question: %v", err)
	}
	if _, err := service.SetAnswerFeedback(ctx, "u2", conversation.ID, answerID, "", "up", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("someone else's answer: %v", err)
	}
	if _, err := service.SetAnswerFeedback(ctx, "u1", conversation.ID, answerID, "", "meh", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("odd rating: %v", err)
	}

	// An empty rating takes it back.
	if _, err := service.SetAnswerFeedback(ctx, "u1", conversation.ID, answerID, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if ratings, _ := service.ConversationFeedback(ctx, "u1", conversation.ID); len(ratings) != 0 {
		t.Fatalf("taken back: %v", ratings)
	}
}
