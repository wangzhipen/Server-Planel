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
