package backup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

var (
	ErrUnavailable = errors.New("backup center is unavailable")
	ErrInvalid     = errors.New("backup request is invalid")
	ErrNotFound    = errors.New("backup does not exist")
	ErrChecksum    = errors.New("backup checksum mismatch")
)

type Store interface {
	Create(context.Context, Record) error
	Get(context.Context, string) (Record, error)
	List(context.Context, int) ([]Record, error)
}

type Service struct {
	Store     Store
	Directory string
	Sources   map[Kind]string
	// Database enables a transaction-consistent SQLite snapshot and integrity
	// validation. Other source kinds continue to use their configured files.
	Database *sql.DB
	Now      func() time.Time
}

func NewService(store Store, directory string, sources map[Kind]string) *Service {
	return &Service{Store: store, Directory: directory, Sources: sources, Now: time.Now}
}

func (s *Service) Create(ctx context.Context, kind Kind) (Record, error) {
	if s == nil || s.Store == nil || strings.TrimSpace(s.Directory) == "" {
		return Record{}, ErrUnavailable
	}
	source := s.Sources[kind]
	if source == "" || !validKind(kind) {
		return Record{}, ErrInvalid
	}
	if err := os.MkdirAll(s.Directory, 0o750); err != nil {
		return Record{}, err
	}
	now := s.Now().UTC()
	id := uuid.NewString()
	name := fmt.Sprintf("%s-%s-%s.bak", kind, now.Format("20060102T150405Z"), id)
	destination := filepath.Join(s.Directory, name)
	input, cleanup, err := s.openSource(ctx, kind, source, destination)
	if err != nil {
		return Record{}, err
	}
	defer cleanup()
	defer input.Close()
	output, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Record{}, err
	}
	hash := sha256.New()
	size, copyErr := io.Copy(io.MultiWriter(output, hash), input)
	syncErr := output.Sync()
	closeErr := output.Close()
	if copyErr != nil {
		return Record{}, copyErr
	}
	if syncErr != nil {
		return Record{}, syncErr
	}
	if closeErr != nil {
		return Record{}, closeErr
	}
	record := Record{ID: id, Kind: string(kind), Name: name, Path: destination, SHA256: fmt.Sprintf("%x", hash.Sum(nil)), Size: size, CreatedAt: now}
	if err := s.Store.Create(ctx, record); err != nil {
		return Record{}, err
	}
	return record, nil
}

func (s *Service) List(ctx context.Context, limit int) ([]Record, error) {
	if s == nil || s.Store == nil {
		return nil, ErrUnavailable
	}
	return s.Store.List(ctx, limit)
}

// Restore atomically replaces the configured source for the backup kind. The
// destination is server-owned and never supplied by a browser request.
func (s *Service) Restore(ctx context.Context, id string) (Record, error) {
	if s == nil || s.Store == nil {
		return Record{}, ErrUnavailable
	}
	record, err := s.Store.Get(ctx, id)
	if err != nil {
		return Record{}, ErrNotFound
	}
	source := s.Sources[Kind(record.Kind)]
	if source == "" {
		return Record{}, ErrInvalid
	}
	input, err := os.Open(record.Path)
	if err != nil {
		return Record{}, err
	}
	defer input.Close()
	temp := source + ".restore-" + uuid.NewString()
	defer os.Remove(temp)
	output, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Record{}, err
	}
	hash := sha256.New()
	if _, err = io.Copy(io.MultiWriter(output, hash), input); err != nil {
		_ = output.Close()
		return Record{}, err
	}
	if err = output.Sync(); err != nil {
		_ = output.Close()
		return Record{}, err
	}
	if err = output.Close(); err != nil {
		return Record{}, err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != strings.ToLower(strings.TrimSpace(record.SHA256)) {
		return Record{}, ErrChecksum
	}
	if Kind(record.Kind) == Database && s.Database != nil {
		if err := validateSQLiteSnapshot(temp); err != nil {
			return Record{}, err
		}
		// Checkpoint pending WAL frames before swapping the validated snapshot.
		// The current file is untouched until checksum and integrity validation
		// have both succeeded; a failed rename therefore preserves live data.
		if _, err := s.Database.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			return Record{}, err
		}
	}
	if err = os.Rename(temp, source); err != nil {
		return Record{}, err
	}
	return record, nil
}

func (s *Service) openSource(ctx context.Context, kind Kind, source, destination string) (io.ReadCloser, func(), error) {
	if kind != Database || s.Database == nil {
		input, err := os.Open(source)
		return input, func() {}, err
	}
	snapshot := destination + ".snapshot-" + uuid.NewString()
	if _, err := s.Database.ExecContext(ctx, "VACUUM INTO ?", snapshot); err != nil {
		return nil, func() {}, err
	}
	input, err := os.Open(snapshot)
	if err != nil {
		_ = os.Remove(snapshot)
		return nil, func() {}, err
	}
	return input, func() { _ = os.Remove(snapshot) }, nil
}

func validateSQLiteSnapshot(path string) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil {
		return err
	}
	if !strings.EqualFold(strings.TrimSpace(result), "ok") {
		return fmt.Errorf("sqlite integrity check failed: %s", result)
	}
	return nil
}

func validKind(kind Kind) bool {
	return kind == Database || kind == Configuration || kind == AgentConfig
}
