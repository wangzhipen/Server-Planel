package apitoken

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type memoryStore struct {
	mu     sync.Mutex
	values map[string]string
}

func (m *memoryStore) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	return value, ok, nil
}

func (m *memoryStore) SetMany(_ context.Context, values map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, value := range values {
		m.values[key] = value
	}
	return nil
}

func TestTokenLifecycle(t *testing.T) {
	store := &memoryStore{values: map[string]string{}}
	now := time.Date(2026, 10, 26, 10, 0, 0, 0, time.UTC)
	service := &Service{Store: store, Now: func() time.Time { return now }}
	ctx := context.Background()
	token, secret, err := service.Create(ctx, "u1", "alice", "backup script", true, 30)
	if err != nil || !strings.HasPrefix(secret, Prefix) || token.Hash != "" || !token.ReadOnly || !strings.HasPrefix(secret, token.Hint) {
		t.Fatalf("token=%+v secret=%q err=%v", token, secret, err)
	}
	if strings.Contains(store.values[settingsKey], secret) {
		t.Fatal("the secret itself was stored")
	}
	verified, err := service.Verify(ctx, secret)
	if err != nil || verified.UserID != "u1" || verified.LastUsedAt == nil {
		t.Fatalf("verify=%+v err=%v", verified, err)
	}
	if _, err := service.Verify(ctx, secret+"x"); !errors.Is(err, ErrDenied) {
		t.Fatalf("wrong secret: %v", err)
	}
	if mine, _ := service.List(ctx, "u2", false); len(mine) != 0 {
		t.Fatalf("other user sees %+v", mine)
	}
	if err := service.Delete(ctx, token.ID, "u2", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other user deleted: %v", err)
	}
	now = now.Add(31 * 24 * time.Hour)
	if _, err := service.Verify(ctx, secret); !errors.Is(err, ErrDenied) {
		t.Fatalf("expired token accepted: %v", err)
	}
	if err := service.Delete(ctx, token.ID, "u1", false); err != nil {
		t.Fatal(err)
	}
	if all, _ := service.List(ctx, "", true); len(all) != 0 {
		t.Fatalf("left %+v", all)
	}
}
