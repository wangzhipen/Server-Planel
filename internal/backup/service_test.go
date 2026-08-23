package backup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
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

func TestDatabaseBackupUsesConsistentSQLiteSnapshot(t *testing.T) {
	root := t.TempDir()
	databasePath := filepath.Join(root, "panel.db")
	db, err := sql.Open("sqlite", databasePath+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE records (id INTEGER PRIMARY KEY, value TEXT); INSERT INTO records(value) VALUES ('committed');`); err != nil {
		t.Fatal(err)
	}
	service := NewService(&memoryStore{}, filepath.Join(root, "backups"), map[Kind]string{Database: databasePath})
	service.Database = db
	item, err := service.Create(context.Background(), Database)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := sql.Open("sqlite", item.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	var value string
	if err := snapshot.QueryRow("SELECT value FROM records WHERE id=1").Scan(&value); err != nil || value != "committed" {
		t.Fatalf("snapshot value=%q err=%v", value, err)
	}
}

func TestRestoreRejectsInvalidSQLiteBeforeReplacingCurrentData(t *testing.T) {
	root := t.TempDir()
	databasePath := filepath.Join(root, "panel.db")
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE records (value TEXT); INSERT INTO records(value) VALUES ('current');`); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(root, "invalid.bak")
	if err := os.WriteFile(backupPath, []byte("not a sqlite database"), 0600); err != nil {
		t.Fatal(err)
	}
	store := &memoryStore{items: map[string]Record{"bad": {ID: "bad", Kind: string(Database), Path: backupPath, SHA256: sha256Hex([]byte("not a sqlite database"))}}}
	service := NewService(store, filepath.Join(root, "backups"), map[Kind]string{Database: databasePath})
	service.Database = db
	if _, err := service.Restore(context.Background(), "bad"); err == nil {
		t.Fatal("invalid sqlite restore unexpectedly succeeded")
	}
	var value string
	if err := db.QueryRow("SELECT value FROM records LIMIT 1").Scan(&value); err != nil || value != "current" {
		t.Fatalf("current database changed after failed restore: value=%q err=%v", value, err)
	}
}

func TestRestoreSQLiteSnapshotUpdatesLiveDatabase(t *testing.T) {
	root := t.TempDir()
	databasePath := filepath.Join(root, "panel.db")
	db, err := sql.Open("sqlite", databasePath+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE records (value TEXT); INSERT INTO records(value) VALUES ('current');`); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(root, "restore.bak")
	source, err := sql.Open("sqlite", backupPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.Exec(`CREATE TABLE records (value TEXT); INSERT INTO records(value) VALUES ('restored');`); err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	store := &memoryStore{items: map[string]Record{"restore": {ID: "restore", Kind: string(Database), Path: backupPath, SHA256: sha256Hex(contents)}}}
	service := NewService(store, filepath.Join(root, "backups"), map[Kind]string{Database: databasePath})
	service.Database = db
	if _, err := service.Restore(context.Background(), "restore"); err != nil {
		t.Fatal(err)
	}
	var value string
	if err := db.QueryRow("SELECT value FROM records LIMIT 1").Scan(&value); err != nil || value != "restored" {
		t.Fatalf("live database value=%q err=%v", value, err)
	}
}

func TestRestoreSQLiteSnapshotRetainsBackupHistoryRecord(t *testing.T) {
	root := t.TempDir()
	databasePath := filepath.Join(root, "panel.db")
	db, err := sql.Open("sqlite", databasePath+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE records (value TEXT); INSERT INTO records(value) VALUES ('current'); CREATE TABLE backups (id TEXT PRIMARY KEY,kind TEXT,name TEXT,path TEXT,sha256 TEXT,size INTEGER,created_at TEXT);`); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(root, "restore-history.bak")
	source, err := sql.Open("sqlite", backupPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.Exec(`CREATE TABLE records (value TEXT); INSERT INTO records(value) VALUES ('restored'); CREATE TABLE backups (id TEXT PRIMARY KEY,kind TEXT,name TEXT,path TEXT,sha256 TEXT,size INTEGER,created_at TEXT);`); err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	record := Record{ID: "restore-history", Kind: string(Database), Name: "restore-history.bak", Path: backupPath, SHA256: sha256Hex(contents), Size: int64(len(contents))}
	store := NewSQLiteStore(db)
	if err := store.Create(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	service := NewService(store, filepath.Join(root, "backups"), map[Kind]string{Database: databasePath})
	service.Database = db
	if _, err := service.Restore(context.Background(), record.ID); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM backups WHERE id=?`, record.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("backup history count=%d err=%v", count, err)
	}
}

func sha256Hex(value []byte) string {
	sum := sha256.Sum256(value)
	return fmt.Sprintf("%x", sum[:])
}
