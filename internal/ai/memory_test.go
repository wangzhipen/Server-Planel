package ai

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestMemoryStoreScopesRowsAndRejectsSecrets(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewMemoryStore(db)
	now := time.Date(2026, 9, 19, 0, 0, 0, 0, time.UTC)
	store.Now = func() time.Time { return now }
	entry, err := store.Put(context.Background(), MemoryEntry{UserID: "u1", Scope: MemoryHost, HostID: "h1", Key: "preferred_window", Value: "night", Confidence: .8})
	if err != nil || entry.ID == "" {
		t.Fatalf("put = %#v, %v", entry, err)
	}
	if _, err = store.Put(context.Background(), MemoryEntry{UserID: "u1", Scope: MemoryUser, Key: "api_key", Value: "sk-secret"}); !errors.Is(err, ErrMemorySensitive) {
		t.Fatalf("sensitive memory error = %v", err)
	}
	items, err := store.List(context.Background(), "u1", MemoryHost, "h1", 10)
	if err != nil || len(items) != 1 || items[0].Value != "night" {
		t.Fatalf("list = %#v, %v", items, err)
	}
	if err := store.Delete(context.Background(), "u1", entry.ID); err != nil {
		t.Fatal(err)
	}
	items, err = store.List(context.Background(), "u1", MemoryHost, "h1", 10)
	if err != nil || len(items) != 0 {
		t.Fatalf("deleted list = %#v, %v", items, err)
	}
}

func TestMemoryRetrieveDoesNotLeakHostOrConversationScope(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewMemoryStore(db)
	entries := []MemoryEntry{
		{UserID: "u1", Scope: MemoryHost, HostID: "h1", Key: "host", Value: "one"},
		{UserID: "u1", Scope: MemoryHost, HostID: "h2", Key: "host", Value: "two"},
		{UserID: "u1", Scope: MemoryTask, TaskID: "task-1", Key: "task", Value: "one"},
		{UserID: "u1", Scope: MemoryTask, TaskID: "task-2", Key: "task", Value: "two"},
		{UserID: "u1", Scope: MemoryProject, ProjectID: "project-1", Key: "project", Value: "one"},
		{UserID: "u1", Scope: MemoryProject, ProjectID: "project-2", Key: "project", Value: "two"},
		{UserID: "u1", Scope: MemoryConversation, ScopeID: "c1", Key: "conversation", Value: "one"},
		{UserID: "u1", Scope: MemoryConversation, ScopeID: "c2", Key: "conversation", Value: "two"},
	}
	for _, entry := range entries {
		if _, putErr := store.Put(context.Background(), entry); putErr != nil {
			t.Fatal(putErr)
		}
	}
	items, err := store.Retrieve(context.Background(), MemoryQuery{UserID: "u1", HostID: "h1", ConversationID: "c1", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.HostID == "h2" || item.Scope == MemoryTask || item.Scope == MemoryProject || item.Scope == MemoryConversation && item.ScopeID != "c1" {
			t.Fatalf("cross-scope memory leaked: %#v", item)
		}
	}
	items, err = store.Retrieve(context.Background(), MemoryQuery{UserID: "u1", HostID: "h1", TaskID: "task-1", ProjectID: "project-1", ConversationID: "c1", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.Scope == MemoryTask && item.TaskID != "task-1" || item.Scope == MemoryProject && item.ProjectID != "project-1" {
			t.Fatalf("target scope memory leaked: %#v", item)
		}
	}
}

func TestOrdinaryQuestionIsNotMemoryDegradation(t *testing.T) {
	_, err := ExtractExplicitMemory("u1", "h1", "What is the CPU load?", time.Now())
	if !errors.Is(err, ErrMemoryNotExplicit) {
		t.Fatalf("ordinary question: %v", err)
	}
	_, err = ExtractExplicitMemory("u1", "h1", "remember", time.Now())
	if !errors.Is(err, ErrMemoryInvalid) {
		t.Fatalf("invalid explicit instruction: %v", err)
	}
}
