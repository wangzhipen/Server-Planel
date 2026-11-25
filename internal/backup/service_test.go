package backup

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type memoryStore struct{ items map[string]Record }

func (s *memoryStore) Create(_ context.Context, item Record) error {
	if s.items == nil {
		s.items = map[string]Record{}
	}
	s.items[item.ID] = item
	return nil
}
func (s *memoryStore) Delete(_ context.Context, id string) error {
	delete(s.items, id)
	return nil
}
func (s *memoryStore) Get(_ context.Context, id string) (Record, error) {
	item, ok := s.items[id]
	if !ok {
		return Record{}, ErrNotFound
	}
	return item, nil
}
func (s *memoryStore) List(context.Context, int) ([]Record, error) {
	out := []Record{}
	for _, item := range s.items {
		out = append(out, item)
	}
	return out, nil
}
func TestCreateBackupUsesServerOwnedSourceAndChecksum(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "panel.db")
	if err := os.WriteFile(source, []byte("panel"), 0600); err != nil {
		t.Fatal(err)
	}
	store := &memoryStore{}
	service := NewService(store, filepath.Join(root, "backups"), map[Kind]string{Database: source})
	item, err := service.Create(context.Background(), Database)
	if err != nil {
		t.Fatal(err)
	}
	if item.SHA256 == "" || item.Size != 5 {
		t.Fatalf("bad record: %+v", item)
	}
	if err := os.WriteFile(item.Path, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Restore(context.Background(), item.ID); err != ErrChecksum {
		t.Fatalf("tampered backup restore error = %v, want %v", err, ErrChecksum)
	}
	contents, err := os.ReadFile(source)
	if err != nil || string(contents) != "panel" {
		t.Fatalf("source changed after checksum failure: %q, %v", contents, err)
	}
}

func TestRunPolicyIsIdempotentAndPrunesRetention(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "panel.db")
	if err := os.WriteFile(source, []byte("panel"), 0600); err != nil {
		t.Fatal(err)
	}
	store := &memoryStore{}
	service := NewService(store, filepath.Join(root, "backups"), map[Kind]string{Database: source})
	service.Now = func() time.Time { return time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC) }
	policy := Policy{ID: "daily", Name: "daily", Kind: Database, Frequency: Daily, Retention: 1, Storage: Local, Enabled: true}
	first, created, err := service.RunPolicy(context.Background(), policy, service.Now())
	if err != nil || !created {
		t.Fatalf("first policy run created=%v err=%v", created, err)
	}
	if _, created, err = service.RunPolicy(context.Background(), policy, service.Now().Add(2*time.Hour)); err != nil || created {
		t.Fatalf("same-period policy run created=%v err=%v", created, err)
	}
	service.Now = func() time.Time { return time.Date(2026, 8, 25, 12, 0, 0, 0, time.UTC) }
	second, created, err := service.RunPolicy(context.Background(), policy, service.Now())
	if err != nil || !created {
		t.Fatalf("next-period policy run created=%v err=%v", created, err)
	}
	if first.ID == second.ID {
		t.Fatal("policy runs reused backup id")
	}
	records, err := store.List(context.Background(), 10)
	if err != nil || len(records) != 1 || records[0].ID != second.ID {
		t.Fatalf("retention records=%+v err=%v", records, err)
	}
	if _, err := os.Stat(first.Path); !os.IsNotExist(err) {
		t.Fatalf("old backup still exists, stat err=%v", err)
	}
}

func sha256Hex(value []byte) string {
	sum := sha256.Sum256(value)
	return fmt.Sprintf("%x", sum[:])
}
