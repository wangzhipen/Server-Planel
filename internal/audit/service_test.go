package audit

import (
	"context"
	"errors"
	"testing"
)

type memoryStore struct{ events []Event }

func (m *memoryStore) Record(_ context.Context, event Event) error {
	m.events = append(m.events, event)
	return nil
}
func (m *memoryStore) List(_ context.Context, _ Filter) ([]Event, error) {
	return append([]Event(nil), m.events...), nil
}

func TestServiceRejectsSecretsAndStoresSafeEvents(t *testing.T) {
	store := &memoryStore{}
	service := NewService(store)
	if err := service.Record(context.Background(), Event{UserID: "u", Action: "login", Outcome: "success", Message: "token=secret"}); !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf("secret audit event = %v", err)
	}
	if err := service.Record(context.Background(), Event{UserID: "u", Username: "admin", Role: "admin", Action: "host.create", HostID: "host-1", Target: "Linux", Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	items, err := service.List(context.Background(), Filter{Limit: 10})
	if err != nil || len(items) != 1 || items[0].Action != "host.create" || items[0].CreatedAt.IsZero() {
		t.Fatalf("audit events = %#v, %v", items, err)
	}
}
