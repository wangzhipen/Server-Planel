package license

import (
	"context"
	"testing"
	"time"
)

type memoryStore struct{ item License }

func (s *memoryStore) Get(context.Context) (License, error)       { return s.item, nil }
func (s *memoryStore) Save(_ context.Context, item License) error { s.item = item; return nil }
func TestLicenseValidation(t *testing.T) {
	store := &memoryStore{item: License{Version: "v4.1", ExpiresAt: time.Now().Add(time.Hour), MaxAgents: 2, MaxUsers: 3}}
	service := NewService(store)
	if err := service.Validate(context.Background(), 2, 3); err != nil {
		t.Fatal(err)
	}
	if err := service.Validate(context.Background(), 3, 3); err != ErrLimit {
		t.Fatal(err)
	}
}
