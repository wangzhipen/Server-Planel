package ai

import (
	"context"
	"testing"
	"time"
)

func TestConversationScopeSwitchPreservesHistoryAndSupportsAllHosts(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	c, err := s.CreateConversation(ctx, "u1", "fixture", "h1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMessage(ctx, "u1", c.ID, Message{Role: "user", Content: "original question", HostID: "h1", CreatedAt: time.Now().UTC().Add(-time.Second)}); err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"h2", ""} {
		updated, err := s.PatchConversation(ctx, "u1", c.ID, "", &host, "fixture host")
		if err != nil {
			t.Fatal(err)
		}
		if updated.ID != c.ID || updated.DefaultHostID != host {
			t.Fatal("conversation replaced or scope not saved")
		}
		if err := s.validateConversationHost(ctx, "u1", c.ID, host); err != nil {
			t.Fatal(err)
		}
	}
	messages, err := s.Messages(ctx, "u1", c.ID, 20, 0)
	if err != nil || len(messages) != 3 || messages[0].Content != "original question" {
		t.Fatal("history lost", err)
	}
	target := "h2"
	if _, err := s.PatchConversation(ctx, "other", c.ID, "", &target, "fixture"); err != ErrNotFound {
		t.Fatal("another user changed scope", err)
	}
	if _, err := s.UpdateConversation(ctx, "u1", c.ID, "renamed", ""); err != nil {
		t.Fatal(err)
	}
	current, _ := s.GetConversation(ctx, "u1", c.ID)
	if current.DefaultHostID != "" || current.Title != "renamed" {
		t.Fatal("rename changed host")
	}
}
func TestScopeSwitchDoesNotResumePreviousHostChecklist(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	c, err := s.CreateConversation(ctx, "u1", "fixture", "h1")
	if err != nil {
		t.Fatal(err)
	}
	content := `{"toolName":"` + todoToolName + `","result":{"items":[{"title":"old host task","status":"pending"}]}}`
	if _, _, err := s.addMessageOnce(ctx, "u1", c.ID, Message{Role: "tool", Content: content, HostID: "h1"}); err != nil {
		t.Fatal(err)
	}
	request := ChatRequest{ConversationID: c.ID, Messages: []ChatMessage{{Role: "user", Content: "继续"}}}
	if len(s.restoreTodos(ctx, "u1", request)) != 1 {
		t.Fatal("fixture did not restore checklist")
	}
	host := "h2"
	if _, err := s.PatchConversation(ctx, "u1", c.ID, "", &host, "fixture"); err != nil {
		t.Fatal(err)
	}
	if len(s.restoreTodos(ctx, "u1", request)) != 0 {
		t.Fatal("old host checklist crossed scope boundary")
	}
}
