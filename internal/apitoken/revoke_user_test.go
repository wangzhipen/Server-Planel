package apitoken

import (
	"context"
	"testing"
)

type memoryKV struct{ data map[string]string }

func (m *memoryKV) Get(_ context.Context, key string) (string, bool, error) {
	v, ok := m.data[key]
	return v, ok, nil
}
func (m *memoryKV) SetMany(_ context.Context, values map[string]string) error {
	for k, v := range values {
		m.data[k] = v
	}
	return nil
}

func TestRevokeByUserRemovesOnlyTargetUsersTokens(t *testing.T) {
	svc := &Service{Store: &memoryKV{data: map[string]string{}}}
	ctx := context.Background()
	_, secretA1, err := svc.Create(ctx, "u1", "alice", "a1", true, 30)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = svc.Create(ctx, "u1", "alice", "a2", false, 30)
	if err != nil {
		t.Fatal(err)
	}
	_, secretB, err := svc.Create(ctx, "u2", "bob", "b1", true, 30)
	if err != nil {
		t.Fatal(err)
	}

	removed, err := svc.RevokeByUser(ctx, "u1")
	if err != nil || removed != 2 {
		t.Fatalf("expected 2 removed, got %d err=%v", removed, err)
	}
	if _, err := svc.Verify(ctx, secretA1); err == nil {
		t.Fatal("expected revoked user token to fail verification")
	}
	if _, err := svc.Verify(ctx, secretB); err != nil {
		t.Fatalf("expected other user's token to remain valid, got %v", err)
	}
}
