package fileops

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

// stampLayout is fixed-width UTC, so stored times sort as text in any database.
const stampLayout = "2006-01-02T15:04:05.000000000Z"

func newID() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

// Version is a file's content as it was before an edit was saved.
type Version struct {
	ID        string    `json:"id"`
	HostID    string    `json:"hostId"`
	Path      string    `json:"path"`
	Size      int       `json:"size"`
	Username  string    `json:"username"`
	CreatedAt time.Time `json:"createdAt"`
	Content   string    `json:"content,omitempty"`
}

const (
	// MaxVersionBytes matches the editor's limit.
	MaxVersionBytes   = 256 << 10
	versionsPerFile   = 20
	versionsRetention = 90 * 24 * time.Hour
)

// VersionStore keeps earlier contents of edited files (table file_versions).
type VersionStore struct {
	db    *sql.DB
	once  sync.Once
	ready error
	now   func() time.Time
}

func NewVersionStore(db *sql.DB) *VersionStore { return &VersionStore{db: db, now: time.Now} }

func (s *VersionStore) ensure(ctx context.Context) error {
	if s == nil || s.db == nil {
		return errors.New("file versions are unavailable")
	}
	s.once.Do(func() {
		_, s.ready = s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS file_versions (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, path TEXT NOT NULL, size INTEGER NOT NULL, digest TEXT NOT NULL, content TEXT NOT NULL, username TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL)`)
		if s.ready == nil {
			_, s.ready = s.db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS file_versions_file ON file_versions (host_id, path, created_at)`)
		}
	})
	return s.ready
}

// Save keeps content as the newest version of a file, unless it equals the
// newest one already kept. It returns the version and whether it is new.
func (s *VersionStore) Save(ctx context.Context, hostID, path, content, username string) (Version, bool, error) {
	if len(content) > MaxVersionBytes {
		return Version{}, false, fmt.Errorf("%w: files over 256 KiB are not versioned", ErrInvalid)
	}
	if err := s.ensure(ctx); err != nil {
		return Version{}, false, err
	}
	sum := sha256.Sum256([]byte(content))
	digest := hex.EncodeToString(sum[:])
	var latest Version
	var latestDigest, stamp string
	err := s.db.QueryRowContext(ctx, `SELECT id,size,digest,username,created_at FROM file_versions WHERE host_id=? AND path=? ORDER BY created_at DESC, id DESC LIMIT 1`, hostID, path).Scan(&latest.ID, &latest.Size, &latestDigest, &latest.Username, &stamp)
	if err == nil && latestDigest == digest {
		latest.HostID, latest.Path = hostID, path
		latest.CreatedAt, _ = time.Parse(time.RFC3339Nano, stamp)
		return latest, false, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Version{}, false, err
	}
	now := s.now().UTC()
	// Saves within one clock tick would tie, and the newest-first order
	// (and so which version trimming drops) would then follow the random ID.
	if previous, parseErr := time.Parse(time.RFC3339Nano, stamp); err == nil && parseErr == nil && !now.After(previous) {
		now = previous.Add(time.Microsecond)
	}
	version := Version{ID: newID(), HostID: hostID, Path: path, Size: len(content), Username: username, CreatedAt: now}
	if _, err = s.db.ExecContext(ctx, `INSERT INTO file_versions (id,host_id,path,size,digest,content,username,created_at) VALUES (?,?,?,?,?,?,?,?)`, version.ID, hostID, path, version.Size, digest, content, username, now.UTC().Format(stampLayout)); err != nil {
		return Version{}, false, err
	}
	s.trim(ctx, hostID, path, now)
	return version, true, nil
}

// trim keeps the newest versions of a file and drops old ones everywhere.
func (s *VersionStore) trim(ctx context.Context, hostID, path string, now time.Time) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM file_versions WHERE host_id=? AND path=? ORDER BY created_at DESC, id DESC`, hostID, path)
	if err != nil {
		return
	}
	stale := []string{}
	for index := 0; rows.Next(); index++ {
		var id string
		if rows.Scan(&id) == nil && index >= versionsPerFile {
			stale = append(stale, id)
		}
	}
	_ = rows.Close()
	for _, id := range stale {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM file_versions WHERE id=?`, id)
	}
	_, _ = s.db.ExecContext(ctx, `DELETE FROM file_versions WHERE created_at < ?`, now.UTC().Add(-versionsRetention).Format(stampLayout))
}

// List returns a file's versions, newest first, without their content.
func (s *VersionStore) List(ctx context.Context, hostID, path string) ([]Version, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,size,username,created_at FROM file_versions WHERE host_id=? AND path=? ORDER BY created_at DESC, id DESC`, hostID, path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Version{}
	for rows.Next() {
		item := Version{HostID: hostID, Path: path}
		var stamp string
		if err = rows.Scan(&item.ID, &item.Size, &item.Username, &stamp); err != nil {
			return nil, err
		}
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, stamp)
		out = append(out, item)
	}
	return out, rows.Err()
}

// Get returns one version of a host's file with its content.
func (s *VersionStore) Get(ctx context.Context, hostID, id string) (Version, error) {
	if err := s.ensure(ctx); err != nil {
		return Version{}, err
	}
	item := Version{ID: id, HostID: hostID}
	var stamp string
	err := s.db.QueryRowContext(ctx, `SELECT path,size,username,created_at,content FROM file_versions WHERE id=? AND host_id=?`, id, hostID).Scan(&item.Path, &item.Size, &item.Username, &stamp, &item.Content)
	if errors.Is(err, sql.ErrNoRows) {
		return Version{}, ErrNotFound
	}
	if err != nil {
		return Version{}, err
	}
	item.CreatedAt, _ = time.Parse(time.RFC3339Nano, stamp)
	return item, nil
}

// TrashItem is a path in a host's recycle bin.
type TrashItem struct {
	ID        string    `json:"id"`
	HostID    string    `json:"hostId"`
	Original  string    `json:"original"`
	TrashPath string    `json:"trashPath"`
	IsDir     bool      `json:"isDir"`
	Size      int64     `json:"size"`
	Username  string    `json:"username"`
	DeletedAt time.Time `json:"deletedAt"`
	// UserID is who deleted it (not shown).
	UserID string `json:"-"`
	// Unprotected: deleted without a recovery point (too large; the name
	// was typed to confirm).
	Unprotected bool `json:"unprotected,omitempty"`
	// RecoveryPointID is the recovery point the path became.
	RecoveryPointID string `json:"recoveryPointId,omitempty"`
}

// Book records what each host's recycle bin holds: the TrashStore, or the
// panel's unified recycle bin (recovery points).
type Book interface {
	Add(ctx context.Context, item TrashItem) error
	List(ctx context.Context, hostID string) ([]TrashItem, error)
	Get(ctx context.Context, hostID, id string) (TrashItem, error)
	Remove(ctx context.Context, id string) error
}

// TrashRetention is how long the recycle bin keeps a path.
const TrashRetention = 7 * 24 * time.Hour

// TrashStore records what each host's recycle bin holds (table file_trash).
type TrashStore struct {
	db    *sql.DB
	once  sync.Once
	ready error
}

func NewTrashStore(db *sql.DB) *TrashStore { return &TrashStore{db: db} }

func (s *TrashStore) ensure(ctx context.Context) error {
	if s == nil || s.db == nil {
		return errors.New("the recycle bin is unavailable")
	}
	s.once.Do(func() {
		_, s.ready = s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS file_trash (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, original TEXT NOT NULL, trash_path TEXT NOT NULL, is_dir INTEGER NOT NULL DEFAULT 0, size INTEGER NOT NULL DEFAULT 0, username TEXT NOT NULL DEFAULT '', deleted_at TEXT NOT NULL)`)
	})
	return s.ready
}

func (s *TrashStore) Add(ctx context.Context, item TrashItem) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	dir := 0
	if item.IsDir {
		dir = 1
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO file_trash (id,host_id,original,trash_path,is_dir,size,username,deleted_at) VALUES (?,?,?,?,?,?,?,?)`, item.ID, item.HostID, item.Original, item.TrashPath, dir, item.Size, item.Username, item.DeletedAt.UTC().Format(stampLayout))
	return err
}

// List returns a host's recycle bin, newest first; an empty hostID lists
// every host's.
func (s *TrashStore) List(ctx context.Context, hostID string) ([]TrashItem, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	query, args := `SELECT id,host_id,original,trash_path,is_dir,size,username,deleted_at FROM file_trash ORDER BY deleted_at DESC, id DESC`, []any{}
	if hostID != "" {
		query, args = `SELECT id,host_id,original,trash_path,is_dir,size,username,deleted_at FROM file_trash WHERE host_id=? ORDER BY deleted_at DESC, id DESC`, []any{hostID}
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TrashItem{}
	for rows.Next() {
		var item TrashItem
		var dir int
		var stamp string
		if err = rows.Scan(&item.ID, &item.HostID, &item.Original, &item.TrashPath, &dir, &item.Size, &item.Username, &stamp); err != nil {
			return nil, err
		}
		item.IsDir = dir == 1
		item.DeletedAt, _ = time.Parse(time.RFC3339Nano, stamp)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *TrashStore) Get(ctx context.Context, hostID, id string) (TrashItem, error) {
	items, err := s.List(ctx, hostID)
	if err != nil {
		return TrashItem{}, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}
	return TrashItem{}, ErrNotFound
}

func (s *TrashStore) Remove(ctx context.Context, id string) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM file_trash WHERE id=?`, id)
	return err
}
