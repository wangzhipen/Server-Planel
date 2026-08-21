package backup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

type memoryStore struct{ items map[string]Record }

func (s *memoryStore) Create(_ context.Context, item Record) error {
	if s.items == nil {
		s.items = map[string]Record{}
	}
	s.items[item.ID] = item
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
