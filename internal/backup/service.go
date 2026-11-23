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
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/postgres"
	"github.com/google/uuid"
	sqlite "modernc.org/sqlite"
)

var (
	ErrUnavailable = errors.New("backup center is unavailable")
	ErrInvalid     = errors.New("backup request is invalid")
	ErrNotFound    = errors.New("backup does not exist")
	ErrChecksum    = errors.New("backup checksum mismatch")
)

type Store interface {
	Create(context.Context, Record) error
	Delete(context.Context, string) error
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
	// DatabaseURL enables PostgreSQL custom-format dumps/restores. When set,
	// database backups never copy a SQLite file or call VACUUM INTO.
	DatabaseURL string
	Now         func() time.Time
}

func NewService(store Store, directory string, sources map[Kind]string) *Service {
	return &Service{Store: store, Directory: directory, Sources: sources, Now: time.Now}
}

func NewPostgresService(store Store, directory, databaseURL string) *Service {
	return &Service{Store: store, Directory: directory, DatabaseURL: strings.TrimSpace(databaseURL), Now: time.Now}
}

func (s *Service) Create(ctx context.Context, kind Kind) (Record, error) {
	if s == nil || s.Store == nil || strings.TrimSpace(s.Directory) == "" {
		return Record{}, ErrUnavailable
	}
	if !validKind(kind) {
		return Record{}, ErrInvalid
	}
	if err := os.MkdirAll(s.Directory, 0o750); err != nil {
		return Record{}, err
	}
	now := s.Now().UTC()
	id := uuid.NewString()
	name := fmt.Sprintf("%s-%s-%s.bak", kind, now.Format("20060102T150405Z"), id)
	destination := filepath.Join(s.Directory, name)
	if kind == Database && s.DatabaseURL != "" {
		metadata, err := postgres.RunDump(ctx, s.DatabaseURL, postgres.BackupOptions{Output: destination, SchemaVersion: postgres.CurrentSchemaVersion})
		if err != nil {
			return Record{}, err
		}
		record := Record{ID: id, Kind: string(kind), Name: name, Path: destination, SHA256: metadata.SHA256, Size: metadata.Size, CreatedAt: now}
		if err := s.Store.Create(ctx, record); err != nil {
			_ = os.Remove(destination)
			return Record{}, err
		}
		return record, nil
	}
	source := s.Sources[kind]
	if source == "" {
		return Record{}, ErrInvalid
	}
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
	persisted := false
	defer func() {
		if !persisted {
			_ = os.Remove(destination)
		}
	}()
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
	persisted = true
	return record, nil
}

func (s *Service) List(ctx context.Context, limit int) ([]Record, error) {
	if s == nil || s.Store == nil {
		return nil, ErrUnavailable
	}
	return s.Store.List(ctx, limit)
}

// RunPolicy creates at most one backup for a policy period and then enforces
// the policy retention count. The period check is based on persisted backup
// records, so restarts cannot create duplicate daily/weekly backups.
func (s *Service) RunPolicy(ctx context.Context, policy Policy, now time.Time) (Record, bool, error) {
	if s == nil || s.Store == nil {
		return Record{}, false, ErrUnavailable
	}
	if err := ValidatePolicy(policy); err != nil {
		return Record{}, false, err
	}
	if !policy.Enabled {
		return Record{}, false, nil
	}
	periodStart := policyPeriodStart(policy.Frequency, now.UTC())
	records, err := s.Store.List(ctx, 1000)
	if err != nil {
		return Record{}, false, err
	}
	for _, item := range records {
		if item.Kind == string(policy.Kind) && !item.CreatedAt.Before(periodStart) {
			return Record{}, false, nil
		}
	}
	created, err := s.Create(ctx, policy.Kind)
	if err != nil {
		return Record{}, false, err
	}
	if err := s.Prune(ctx, policy.Kind, policy.Retention); err != nil {
		return Record{}, false, err
	}
	return created, true, nil
}

// Prune removes only backup artifacts owned by this service and their durable
// metadata. Paths outside Directory are never deleted.
func (s *Service) Prune(ctx context.Context, kind Kind, retention int) error {
	if s == nil || s.Store == nil || !validKind(kind) || retention < 1 {
		return ErrInvalid
	}
	records, err := s.Store.List(ctx, 1000)
	if err != nil {
		return err
	}
	filtered := make([]Record, 0, len(records))
	for _, item := range records {
		if item.Kind == string(kind) {
			filtered = append(filtered, item)
		}
	}
	sort.SliceStable(filtered, func(i, j int) bool { return filtered[i].CreatedAt.After(filtered[j].CreatedAt) })
	if len(filtered) <= retention {
		return nil
	}
	for _, item := range filtered[retention:] {
		if err := s.removeOwnedFile(item.Path); err != nil {
			return err
		}
		if err := s.Store.Delete(ctx, item.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) removeOwnedFile(path string) error {
	root, err := filepath.Abs(s.Directory)
	if err != nil {
		return err
	}
	target, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("backup path is outside retention directory")
	}
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func policyPeriodStart(frequency Frequency, now time.Time) time.Time {
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if frequency == Weekly {
		daysSinceMonday := (int(start.Weekday()) + 6) % 7
		start = start.AddDate(0, 0, -daysSinceMonday)
	}
	return start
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
	if Kind(record.Kind) == Database && s.DatabaseURL != "" {
		if err := postgres.VerifyBackup(record.Path, record.SHA256, record.Size); err != nil {
			return Record{}, err
		}
		if err := postgres.RunRestore(ctx, s.DatabaseURL, record.Path); err != nil {
			return Record{}, err
		}
		// Re-persist the restored backup's own metadata row, which was written
		// after the dump was taken and therefore removed by the restore.
		_ = s.Store.Create(ctx, record)
		return record, nil
	}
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
		// Restore through SQLite's online backup API instead of renaming over an
		// open database file. This keeps existing *sql.DB handles valid on both
		// POSIX and Windows. A pre-restore snapshot provides rollback protection
		// if the online copy fails after it has started.
		rollback := source + ".pre-restore-" + uuid.NewString()
		if _, err := s.Database.ExecContext(ctx, "VACUUM INTO ?", rollback); err != nil {
			return Record{}, err
		}
		defer os.Remove(rollback)
		if err := restoreSQLiteDatabase(ctx, s.Database, temp); err != nil {
			if rollbackErr := restoreSQLiteDatabase(ctx, s.Database, rollback); rollbackErr != nil {
				return Record{}, fmt.Errorf("sqlite restore failed: %v; rollback failed: %w", err, rollbackErr)
			}
			return Record{}, err
		}
		// The snapshot is taken before the backup row is inserted. Re-create the
		// history record after restoring so a successful restore does not make the
		// backup disappear from the Backup Center.
		if err := s.Store.Create(ctx, record); err != nil {
			return Record{}, fmt.Errorf("record restored database backup: %w", err)
		}
		return record, nil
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

type sqliteRestorer interface {
	NewRestore(string) (*sqlite.Backup, error)
}

func restoreSQLiteDatabase(ctx context.Context, db *sql.DB, snapshot string) error {
	connection, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer connection.Close()
	return connection.Raw(func(driverConn any) error {
		restorer, ok := driverConn.(sqliteRestorer)
		if !ok {
			return errors.New("sqlite online restore is unavailable")
		}
		backup, err := restorer.NewRestore(filepath.ToSlash(snapshot))
		if err != nil {
			return err
		}
		for {
			more, stepErr := backup.Step(-1)
			if stepErr != nil {
				_ = backup.Finish()
				return stepErr
			}
			if !more {
				return backup.Finish()
			}
		}
	})
}

func validKind(kind Kind) bool {
	return kind == Database || kind == Configuration || kind == AgentConfig
}
