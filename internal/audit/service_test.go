package audit

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

type memoryStore struct{ events []Event }

func (m *memoryStore) Record(_ context.Context, event Event) error {
	m.events = append(m.events, event)
	return nil
}

func TestSQLiteRetentionDryRunAndBoundedDelete(t *testing.T) {
	db, err := migration.Open(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewSQLiteStore(db.Database())
	service := NewService(store)
	old := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if err := service.Record(context.Background(), Event{ID: string(rune('a' + i)), UserID: "u", Action: "test", Outcome: "success", CreatedAt: old}); err != nil {
			t.Fatal(err)
		}
	}
	preview, err := service.Prune(context.Background(), 24*time.Hour, 2, true)
	if err != nil || preview.Candidates != 3 || preview.Deleted != 0 {
		t.Fatalf("preview=%+v err=%v", preview, err)
	}
	if preview.Oldest == nil || !preview.Oldest.Equal(old) {
		t.Fatalf("preview oldest=%v, want %v", preview.Oldest, old)
	}
	status := service.RetentionStatus()
	if status.Candidates != 3 || status.Deleted != 0 || status.LastRunAt.IsZero() {
		t.Fatalf("retention status after dry run=%+v", status)
	}
	result, err := service.Prune(context.Background(), 24*time.Hour, 2, false)
	if err != nil || result.Deleted != 2 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	items, err := service.List(context.Background(), Filter{Limit: 10})
	if err != nil || len(items) != 1 {
		t.Fatalf("remaining=%d err=%v", len(items), err)
	}
	status = service.RetentionStatus()
	if status.Deleted != 2 || status.Candidates != 3 || status.LastError != "" {
		t.Fatalf("retention status after delete=%+v", status)
	}
}
func (m *memoryStore) List(_ context.Context, _ Filter) ([]Event, error) {
	return append([]Event(nil), m.events...), nil
}

func TestServiceRedactsSecretsAndStoresEvents(t *testing.T) {
	store := &memoryStore{}
	service := NewService(store)
	if err := service.Record(context.Background(), Event{UserID: "u", Action: "login", Outcome: "success", Message: "token=abc123"}); err != nil {
		t.Fatalf("secret audit event = %v", err)
	}
	if got := store.events[0].Message; got != "token="+Placeholder {
		t.Fatalf("redacted message = %q", got)
	}
	store.events = nil
	if err := service.Record(context.Background(), Event{UserID: "u", Action: "login", Outcome: "nope"}); !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf("invalid outcome = %v", err)
	}
	if err := service.Record(context.Background(), Event{UserID: "u", Username: "admin", Role: "admin", Action: "host.create", HostID: "host-1", Target: "Linux", Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	if err := service.Record(context.Background(), Event{UserID: "u", Username: "admin", Role: "admin", Action: "mcp.tool.service.restart.planned", HostID: "host-1", Target: "service.restart", Outcome: "planned", Message: "MCP tool invocation planned; awaiting confirmation"}); err != nil {
		t.Fatalf("planned audit event = %v", err)
	}
	items, err := service.List(context.Background(), Filter{Limit: 10})
	if err != nil || len(items) != 2 || items[0].Action != "host.create" || items[0].CreatedAt.IsZero() {
		t.Fatalf("audit events = %#v, %v", items, err)
	}
}
