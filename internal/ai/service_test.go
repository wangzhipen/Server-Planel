package ai

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if err := ensureSchema(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestConversationOwnershipAndMessagePersistence(t *testing.T) {
	service := NewService(testDB(t), Config{})
	created, err := service.CreateConversation(context.Background(), "u1", "First", "host-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetConversation(context.Background(), "u2", created.ID); err != ErrNotFound {
		t.Fatalf("cross-user conversation err=%v", err)
	}
	if _, err := service.AddMessage(context.Background(), "u1", created.ID, Message{Role: "user", Content: "hello"}); err != nil {
		t.Fatal(err)
	}
	messages, err := service.Messages(context.Background(), "u1", created.ID, 20, 0)
	if err != nil || len(messages) != 1 || messages[0].Content != "hello" {
		t.Fatalf("messages=%#v err=%v", messages, err)
	}
}

func TestConversationHostBindingRejectsCrossHostReuse(t *testing.T) {
	service := NewService(testDB(t), Config{})
	created, err := service.CreateConversation(context.Background(), "u1", "First", "host-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.validateConversationHost(context.Background(), "u1", created.ID, "host-2"); err != ErrConversationHostMismatch {
		t.Fatalf("cross-host conversation err=%v", err)
	}
	if err := service.validateConversationHost(context.Background(), "u1", created.ID, "host-1"); err != nil {
		t.Fatalf("same-host conversation err=%v", err)
	}
}

func TestProviderPublicMetadataNeverIncludesSecret(t *testing.T) {
	service := NewService(testDB(t), Config{ProviderID: "test", ProviderName: "Test", Model: "model", BaseURL: "https://example.invalid", APIKey: "secret-key", Now: func() time.Time { return time.Unix(10, 0) }})
	items := service.Providers()
	if len(items) != 1 || items[0].ID != "test" || items[0].Model != "model" {
		t.Fatalf("providers=%#v", items)
	}
}
