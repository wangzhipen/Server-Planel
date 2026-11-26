package auditseal

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/oplog"
)

// Archiver copies operational log segments to an offsite target before
// retention removes them, keeping their hash, and brings them back for a
// while when someone needs to search them again. Archived files are
// encrypted with a key derived from the panel key.
type Archiver struct {
	DB     *sql.DB
	Key    []byte
	Now    func() time.Time
	Logs   *oplog.Store
	Remote Remote
	// Settings reads whether archiving is on and where to.
	Settings func(ctx context.Context) ArchiveSettings

	mu    sync.Mutex
	ready bool
}

// ArchiveSettings turn archiving on.
type ArchiveSettings struct {
	Enabled  bool   `json:"enabled"`
	TargetID string `json:"targetId"`
	// ImportDays is how long an imported segment stays searchable.
	ImportDays int `json:"importDays"`
}

// Archived is one archived segment.
type Archived struct {
	SegmentID   string     `json:"segmentId"`
	HostID      string     `json:"hostId"`
	Source      string     `json:"source"`
	FromAt      time.Time  `json:"from"`
	ToAt        time.Time  `json:"to"`
	Lines       int64      `json:"lines"`
	Bytes       int64      `json:"bytes"`
	SHA256      string     `json:"sha256"`
	TargetID    string     `json:"targetId"`
	RemoteKey   string     `json:"remoteKey"`
	ArchivedAt  time.Time  `json:"archivedAt"`
	ImportedAt  *time.Time `json:"importedAt,omitempty"`
	ImportUntil *time.Time `json:"importUntil,omitempty"`
	hour        string
}

var archiveSchema = []string{
	`CREATE TABLE IF NOT EXISTS audit_archive (segment_id TEXT PRIMARY KEY, host_id TEXT NOT NULL, source TEXT NOT NULL, hour TEXT NOT NULL DEFAULT '', from_at TEXT NOT NULL, to_at TEXT NOT NULL, lines BIGINT NOT NULL DEFAULT 0, bytes BIGINT NOT NULL DEFAULT 0, sha256 TEXT NOT NULL, target_id TEXT NOT NULL, remote_key TEXT NOT NULL, archived_at TEXT NOT NULL, imported_at TEXT NOT NULL DEFAULT '', import_until TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE IF NOT EXISTS audit_archive_failures (segment_id TEXT PRIMARY KEY, attempts INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '', at TEXT NOT NULL)`,
}

// DefaultImportDays is how long an imported segment stays.
const DefaultImportDays = 7

// maxAttempts: after this many failed uploads an expiring segment is no
// longer kept back for the archive.
const maxAttempts = 12

var ErrArchiveOff = errors.New("log archiving is off")

func (a *Archiver) now() time.Time {
	if a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}

func (a *Archiver) ensure(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ready {
		return nil
	}
	if a.DB == nil {
		return ErrUnavailable
	}
	for _, statement := range archiveSchema {
		if _, err := a.DB.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	a.ready = true
	return nil
}

func (a *Archiver) settings(ctx context.Context) ArchiveSettings {
	if a.Settings == nil {
		return ArchiveSettings{}
	}
	out := a.Settings(ctx)
	if out.ImportDays <= 0 {
		out.ImportDays = DefaultImportDays
	}
	return out
}

// archiveKey derives the file key from the panel key.
func archiveKey(key []byte) []byte {
	sum := sha256.Sum256(append([]byte("server-panel/audit-archive/1\x00"), key...))
	return sum[:]
}

func seal(key, plain []byte) ([]byte, error) {
	block, err := aes.NewCipher(archiveKey(key))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plain, []byte("audit-archive")), nil
}

func open(key, packed []byte) ([]byte, error) {
	block, err := aes.NewCipher(archiveKey(key))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(packed) < gcm.NonceSize() {
		return nil, errors.New("the archived file is damaged")
	}
	return gcm.Open(nil, packed[:gcm.NonceSize()], packed[gcm.NonceSize():], []byte("audit-archive"))
}

func remoteKey(row oplog.Segment) string {
	safe := func(text string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
				return r
			}
			return '_'
		}, text)
	}
	return "audit-archive/" + safe(row.HostID) + "/" + safe(row.Source) + "/" + row.Hour + "-" + safe(row.ID) + ".jsonl.gz.enc"
}

const archiveColumns = `segment_id, host_id, source, hour, from_at, to_at, lines, bytes, sha256, target_id, remote_key, archived_at, imported_at, import_until`

func scanArchived(row interface{ Scan(...any) error }) (Archived, error) {
	var item Archived
	var from, to, archived, imported, until string
	if err := row.Scan(&item.SegmentID, &item.HostID, &item.Source, &item.hour, &from, &to, &item.Lines, &item.Bytes, &item.SHA256, &item.TargetID, &item.RemoteKey, &archived, &imported, &until); err != nil {
		return item, err
	}
	item.FromAt, item.ToAt, item.ArchivedAt = parseStamp(from), parseStamp(to), parseStamp(archived)
	if at := parseStamp(imported); !at.IsZero() {
		item.ImportedAt = &at
	}
	if at := parseStamp(until); !at.IsZero() {
		item.ImportUntil = &at
	}
	return item, nil
}

func (a *Archiver) archived(ctx context.Context, id string) (Archived, bool, error) {
	item, err := scanArchived(a.DB.QueryRowContext(ctx, `SELECT `+archiveColumns+` FROM audit_archive WHERE segment_id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return item, false, nil
	}
	return item, err == nil, err
}

// Keep tells the log store to leave an expired segment: it waits to be
// archived, or was imported back and is still wanted.
func (a *Archiver) Keep(row oplog.Segment) bool {
	if a == nil || a.DB == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if a.ensure(ctx) != nil {
		return false
	}
	item, found, err := a.archived(ctx, row.ID)
	if err != nil {
		return true // unsure: keep it for the next pass
	}
	if found {
		return item.ImportUntil != nil && item.ImportUntil.After(a.now())
	}
	if !a.settings(ctx).Enabled {
		return false
	}
	var attempts int
	_ = a.DB.QueryRowContext(ctx, `SELECT attempts FROM audit_archive_failures WHERE segment_id = ?`, row.ID).Scan(&attempts)
	return attempts < maxAttempts
}

// Pass archives the segments retention removes within a day.
func (a *Archiver) Pass(ctx context.Context) (int, error) {
	if a == nil || a.Logs == nil || a.Remote == nil {
		return 0, nil
	}
	settings := a.settings(ctx)
	if !settings.Enabled || settings.TargetID == "" {
		return 0, nil
	}
	if err := a.ensure(ctx); err != nil {
		return 0, err
	}
	rows, err := a.Logs.Expiring(ctx, 24*time.Hour)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, row := range rows {
		if ctx.Err() != nil {
			break
		}
		if _, found, err := a.archived(ctx, row.ID); err != nil || found {
			continue
		}
		if err := a.archiveOne(ctx, settings.TargetID, row); err != nil {
			a.fail(ctx, row.ID, err)
			continue
		}
		count++
	}
	return count, nil
}

func (a *Archiver) fail(ctx context.Context, id string, cause error) {
	text := cause.Error()
	if len(text) > 300 {
		text = text[:300]
	}
	result, err := a.DB.ExecContext(ctx, `UPDATE audit_archive_failures SET attempts = attempts + 1, error = ?, at = ? WHERE segment_id = ?`, text, stamp(a.now()), id)
	if err == nil {
		if changed, _ := result.RowsAffected(); changed == 0 {
			_, _ = a.DB.ExecContext(ctx, `INSERT INTO audit_archive_failures (segment_id, attempts, error, at) VALUES (?, 1, ?, ?)`, id, text, stamp(a.now()))
		}
	}
	log.Printf("log archive of segment %s: %v", id, cause)
}

func (a *Archiver) archiveOne(ctx context.Context, targetID string, row oplog.Segment) error {
	if len(a.Key) == 0 {
		return ErrUnavailable
	}
	reader, current, err := a.Logs.OpenSegment(ctx, row.ID)
	if err != nil {
		return err
	}
	plain, err := io.ReadAll(io.LimitReader(reader, 256<<20))
	reader.Close()
	if err != nil {
		return err
	}
	sum := sha256.Sum256(plain)
	packed, err := seal(a.Key, plain)
	if err != nil {
		return err
	}
	key := remoteKey(current)
	if err = a.Remote.Put(ctx, targetID, key, bytes.NewReader(packed)); err != nil {
		return err
	}
	_, err = a.DB.ExecContext(ctx, `INSERT INTO audit_archive (`+archiveColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		current.ID, current.HostID, current.Source, current.Hour, stamp(current.FromAt), stamp(current.ToAt), current.Lines, current.Bytes, hex.EncodeToString(sum[:]), targetID, key, stamp(a.now()), "", "")
	if err == nil {
		_, _ = a.DB.ExecContext(ctx, `DELETE FROM audit_archive_failures WHERE segment_id = ?`, current.ID)
	}
	return err
}

// ArchiveFilter narrows the archive listing.
type ArchiveFilter struct {
	HostID   string
	From, To time.Time
	Limit    int
}

// List returns archived segments, newest first.
func (a *Archiver) List(ctx context.Context, filter ArchiveFilter) ([]Archived, error) {
	if err := a.ensure(ctx); err != nil {
		return nil, err
	}
	clauses, args := []string{"1 = 1"}, []any{}
	if filter.HostID != "" {
		clauses, args = append(clauses, "host_id = ?"), append(args, filter.HostID)
	}
	if !filter.From.IsZero() {
		clauses, args = append(clauses, "to_at >= ?"), append(args, stamp(filter.From))
	}
	if !filter.To.IsZero() {
		clauses, args = append(clauses, "from_at <= ?"), append(args, stamp(filter.To))
	}
	if filter.Limit <= 0 || filter.Limit > 500 {
		filter.Limit = 200
	}
	args = append(args, filter.Limit)
	rows, err := a.DB.QueryContext(ctx, `SELECT `+archiveColumns+` FROM audit_archive WHERE `+strings.Join(clauses, " AND ")+` ORDER BY from_at DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Archived{}
	for rows.Next() {
		item, err := scanArchived(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Failures counts segments whose archive keeps failing.
func (a *Archiver) Failures(ctx context.Context) (int, string) {
	if a == nil || a.ensure(ctx) != nil {
		return 0, ""
	}
	var count int
	var last sql.NullString
	_ = a.DB.QueryRowContext(ctx, `SELECT COUNT(*), MAX(error) FROM audit_archive_failures`).Scan(&count, &last)
	return count, last.String
}

// ErrArchiveDamaged: the file brought back does not hash as archived.
var ErrArchiveDamaged = errors.New("the archived segment does not match its recorded hash")

// Import brings an archived segment back into the log store for a while.
func (a *Archiver) Import(ctx context.Context, segmentID string) (Archived, error) {
	if a == nil || a.Logs == nil || a.Remote == nil {
		return Archived{}, ErrArchiveOff
	}
	if err := a.ensure(ctx); err != nil {
		return Archived{}, err
	}
	item, found, err := a.archived(ctx, segmentID)
	if err != nil {
		return item, err
	}
	if !found {
		return item, ErrNotFound
	}
	settings := a.settings(ctx)
	until := a.now().AddDate(0, 0, settings.ImportDays)
	present, err := a.Logs.HasSegment(ctx, segmentID)
	if err != nil {
		return item, err
	}
	if !present {
		if len(a.Key) == 0 {
			return item, ErrUnavailable
		}
		reader, err := a.Remote.Get(ctx, item.TargetID, item.RemoteKey)
		if err != nil {
			return item, fmt.Errorf("the archive target cannot be read: %w", err)
		}
		packed, err := io.ReadAll(io.LimitReader(reader, 1<<30))
		reader.Close()
		if err != nil {
			return item, err
		}
		plain, err := open(a.Key, packed)
		if err != nil {
			return item, ErrArchiveDamaged
		}
		if sum := sha256.Sum256(plain); hex.EncodeToString(sum[:]) != item.SHA256 {
			return item, ErrArchiveDamaged
		}
		row := oplog.Segment{ID: item.SegmentID, HostID: item.HostID, Source: item.Source, Hour: item.hour, FromAt: item.FromAt, ToAt: item.ToAt, Lines: item.Lines, Bytes: item.Bytes}
		if err = a.Logs.ImportSegment(ctx, row, plain); err != nil {
			return item, err
		}
	}
	now := a.now()
	if _, err = a.DB.ExecContext(ctx, `UPDATE audit_archive SET imported_at = ?, import_until = ? WHERE segment_id = ?`, stamp(now), stamp(until), segmentID); err != nil {
		return item, err
	}
	item.ImportedAt, item.ImportUntil = &now, &until
	return item, nil
}

// Run archives once an hour.
func (a *Archiver) Run(ctx context.Context) {
	timer := time.NewTimer(5 * time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if count, err := a.Pass(ctx); err != nil && ctx.Err() == nil {
			log.Printf("log archive: %v", err)
		} else if count > 0 {
			log.Printf("log archive: %d segments archived", count)
		}
		timer.Reset(time.Hour)
	}
}
