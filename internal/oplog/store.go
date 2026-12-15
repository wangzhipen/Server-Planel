// Package oplog keeps hosts' operational logs (log audit design LA3):
// service, file, container and access logs the panel asked an Agent to ship.
// Lines go into hourly segment files under one folder (gzip-compressed with a
// word filter once closed); the database holds only the segment index, the
// sources and the website attack counts. Retention and a disk cap delete
// whole segments, oldest first.
package oplog

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Levels a line can have.
const (
	LevelDebug   = "debug"
	LevelInfo    = "info"
	LevelWarning = "warning"
	LevelError   = "error"
)

// Defaults and limits.
const (
	DefaultRetentionDays = 14
	MaxRetentionDays     = 90
	DefaultCapBytes      = 10 << 30
	MinCapBytes          = 1 << 30
	MaxCapBytes          = 500 << 30
	// maxSegmentBytes closes a segment early when one hour is this large.
	maxSegmentBytes = 64 << 20
	maxBatch        = 500
	maxMessage      = 8 << 10
	// freeShare is the part of the free disk the logs may use at most.
	freeShare = 0.2
)

// ErrInvalid is a request the store refuses.
var ErrInvalid = errors.New("operational log request is invalid")

// ErrNotFound is a line or segment that no longer exists.
var ErrNotFound = errors.New("operational log line not found")

// Source is one operational log a host ships, with how it is doing.
type Source struct {
	HostID      string    `json:"hostId"`
	Kind        string    `json:"kind"`
	Target      string    `json:"target"`
	Epoch       string    `json:"-"`
	LastSeq     int64     `json:"-"`
	LastAt      time.Time `json:"lastAt,omitempty"`
	Mode        string    `json:"mode,omitempty"`
	Error       string    `json:"error,omitempty"`
	Dropped     int64     `json:"dropped"`
	BufferBytes int64     `json:"bufferBytes"`
	Gaps        int64     `json:"gaps"`
	Lines       int64     `json:"lines"`
	CreatedAt   time.Time `json:"createdAt"`
}

// Name is the source name the Agent ships under.
func (s Source) Name() string { return s.Kind + ":" + s.Target }

// Segment is one file of lines of one source.
type Segment struct {
	ID        string
	HostID    string
	Source    string
	File      string // relative to the store folder
	Hour      string // yyyymmddhh (UTC) the segment was opened in
	FromAt    time.Time
	ToAt      time.Time
	Lines     int64
	Bytes     int64 // raw bytes of the lines
	DiskBytes int64 // what the files take now
	Errors    int64
	Warnings  int64
	Closed    bool
}

// Settings are the retention and the disk cap.
type Settings struct {
	RetentionDays int   `json:"retentionDays"`
	CapBytes      int64 `json:"capBytes"`
}

// Store keeps operational logs. Dir is its folder; DB the panel database.
type Store struct {
	DB  *sql.DB
	Dir string
	Now func() time.Time
	// Access hears the access log lines of each stored batch (detection
	// rules, LA4); it is called after the store is unlocked.
	Access func(hostID string, records []AccessRecord)
	// Held says a legal hold covers a segment: neither retention nor the disk
	// cap removes it (LA5).
	Held func(Segment) bool
	// Keep postpones removing an expired segment (it waits to be archived, or
	// was imported back for a while); the disk cap still removes it.
	Keep func(Segment) bool
	// Shipped hears every stored line (the export to SIEMs, LA5); it is
	// called after the store is unlocked and must not block.
	Shipped func(hostID string, lines []ShippedLine)

	mu    sync.Mutex
	ready bool
	open  map[string]*openSegment // host|source
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

var schema = []string{
	`CREATE TABLE IF NOT EXISTS log_ops_sources (host_id TEXT NOT NULL, source TEXT NOT NULL, kind TEXT NOT NULL, target TEXT NOT NULL, epoch TEXT NOT NULL DEFAULT '', last_seq BIGINT NOT NULL DEFAULT 0, last_at TEXT NOT NULL DEFAULT '', mode TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '', dropped BIGINT NOT NULL DEFAULT 0, buffer_bytes BIGINT NOT NULL DEFAULT 0, gaps BIGINT NOT NULL DEFAULT 0, lines BIGINT NOT NULL DEFAULT 0, created_at TEXT NOT NULL, PRIMARY KEY (host_id, source))`,
	`CREATE TABLE IF NOT EXISTS log_segments (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, source TEXT NOT NULL, file TEXT NOT NULL, hour TEXT NOT NULL, from_at TEXT NOT NULL, to_at TEXT NOT NULL, lines BIGINT NOT NULL DEFAULT 0, bytes BIGINT NOT NULL DEFAULT 0, disk_bytes BIGINT NOT NULL DEFAULT 0, errors BIGINT NOT NULL DEFAULT 0, warnings BIGINT NOT NULL DEFAULT 0, closed INTEGER NOT NULL DEFAULT 0)`,
	`CREATE INDEX IF NOT EXISTS log_segments_to ON log_segments(to_at)`,
	`CREATE INDEX IF NOT EXISTS log_segments_host_source ON log_segments(host_id, source, to_at)`,
	`CREATE TABLE IF NOT EXISTS log_attack_stats (host_id TEXT NOT NULL, day TEXT NOT NULL, client TEXT NOT NULL, requests BIGINT NOT NULL DEFAULT 0, not_found BIGINT NOT NULL DEFAULT 0, server_errors BIGINT NOT NULL DEFAULT 0, signatures TEXT NOT NULL DEFAULT '{}', paths TEXT NOT NULL DEFAULT '[]', first_at TEXT NOT NULL, last_at TEXT NOT NULL, PRIMARY KEY (host_id, day, client))`,
	`CREATE INDEX IF NOT EXISTS log_attack_stats_day ON log_attack_stats(day)`,
	`CREATE TABLE IF NOT EXISTS log_ops_settings (id INTEGER PRIMARY KEY, retention_days INTEGER NOT NULL, cap_bytes BIGINT NOT NULL, updated_at TEXT NOT NULL)`,
}

func (s *Store) ensureLocked(ctx context.Context) error {
	if s.ready {
		return nil
	}
	if s.DB == nil || s.Dir == "" {
		return errors.New("operational logs are unavailable")
	}
	for _, statement := range schema {
		if _, err := s.DB.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	if s.open == nil {
		s.open = map[string]*openSegment{}
	}
	s.ready = true
	return nil
}

const stampLayout = "2006-01-02T15:04:05.000000000Z"

func stamp(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(stampLayout)
}

func parseStamp(text string) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, text)
	return at.UTC()
}

// --- settings ---

// Settings returns the retention and cap, with defaults.
func (s *Store) Settings(ctx context.Context) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settingsLocked(ctx)
}

func (s *Store) settingsLocked(ctx context.Context) (Settings, error) {
	out := Settings{RetentionDays: DefaultRetentionDays, CapBytes: DefaultCapBytes}
	if err := s.ensureLocked(ctx); err != nil {
		return out, err
	}
	err := s.DB.QueryRowContext(ctx, `SELECT retention_days, cap_bytes FROM log_ops_settings WHERE id = 1`).Scan(&out.RetentionDays, &out.CapBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return Settings{RetentionDays: DefaultRetentionDays, CapBytes: DefaultCapBytes}, nil
	}
	return out, err
}

// SaveSettings stores new settings after checking their range.
func (s *Store) SaveSettings(ctx context.Context, settings Settings) error {
	if settings.RetentionDays < 1 || settings.RetentionDays > MaxRetentionDays || settings.CapBytes < MinCapBytes || settings.CapBytes > MaxCapBytes {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return err
	}
	now := stamp(s.now())
	result, err := s.DB.ExecContext(ctx, `UPDATE log_ops_settings SET retention_days = ?, cap_bytes = ?, updated_at = ? WHERE id = 1`, settings.RetentionDays, settings.CapBytes, now)
	if err != nil {
		return err
	}
	if rows, _ := result.RowsAffected(); rows == 0 {
		_, err = s.DB.ExecContext(ctx, `INSERT INTO log_ops_settings (id, retention_days, cap_bytes, updated_at) VALUES (1, ?, ?, ?)`, settings.RetentionDays, settings.CapBytes, now)
	}
	return err
}

// --- sources ---

const sourceColumns = `host_id, source, kind, target, epoch, last_seq, last_at, mode, error, dropped, buffer_bytes, gaps, lines, created_at`

func scanSource(rows interface{ Scan(...any) error }) (Source, error) {
	var item Source
	var name, lastAt, createdAt string
	err := rows.Scan(&item.HostID, &name, &item.Kind, &item.Target, &item.Epoch, &item.LastSeq, &lastAt, &item.Mode, &item.Error, &item.Dropped, &item.BufferBytes, &item.Gaps, &item.Lines, &createdAt)
	item.LastAt, item.CreatedAt = parseStamp(lastAt), parseStamp(createdAt)
	return item, err
}

func (s *Store) sourcesLocked(ctx context.Context, hostID string) ([]Source, error) {
	query, args := `SELECT `+sourceColumns+` FROM log_ops_sources`, []any{}
	if hostID != "" {
		query, args = query+` WHERE host_id = ?`, append(args, hostID)
	}
	rows, err := s.DB.QueryContext(ctx, query+` ORDER BY host_id, created_at, source`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		item, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Sources lists a host's sources (every host's when hostID is empty).
func (s *Store) Sources(ctx context.Context, hostID string) ([]Source, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return nil, err
	}
	return s.sourcesLocked(ctx, hostID)
}

// SetSources replaces the list of sources a host ships. Sources that stay
// keep their state; stored lines of removed sources age out normally.
func (s *Store) SetSources(ctx context.Context, hostID string, wanted []Source) ([]Source, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return nil, err
	}
	current, err := s.sourcesLocked(ctx, hostID)
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	now := stamp(s.now())
	for _, item := range wanted {
		name := item.Name()
		if keep[name] {
			continue
		}
		keep[name] = true
		exists := false
		for _, have := range current {
			exists = exists || have.Name() == name
		}
		if !exists {
			if _, err := s.DB.ExecContext(ctx, `INSERT INTO log_ops_sources (host_id, source, kind, target, created_at) VALUES (?, ?, ?, ?, ?)`, hostID, name, item.Kind, item.Target, now); err != nil {
				return nil, err
			}
		}
	}
	for _, have := range current {
		if !keep[have.Name()] && !PanelKind(have.Kind) {
			if _, err := s.DB.ExecContext(ctx, `DELETE FROM log_ops_sources WHERE host_id = ? AND source = ?`, hostID, have.Name()); err != nil {
				return nil, err
			}
			s.closeLocked(ctx, hostID+"|"+have.Name())
		}
	}
	return s.sourcesLocked(ctx, hostID)
}

func (s *Store) saveSourceLocked(ctx context.Context, item Source) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE log_ops_sources SET epoch = ?, last_seq = ?, last_at = ?, mode = ?, error = ?, dropped = ?, buffer_bytes = ?, gaps = ?, lines = ? WHERE host_id = ? AND source = ?`,
		item.Epoch, item.LastSeq, stamp(item.LastAt), item.Mode, item.Error, item.Dropped, item.BufferBytes, item.Gaps, item.Lines, item.HostID, item.Name())
	return err
}

// --- segment index ---

const segmentColumns = `id, host_id, source, file, hour, from_at, to_at, lines, bytes, disk_bytes, errors, warnings, closed`

func scanSegment(rows interface{ Scan(...any) error }) (Segment, error) {
	var item Segment
	var from, to string
	var closed int
	err := rows.Scan(&item.ID, &item.HostID, &item.Source, &item.File, &item.Hour, &from, &to, &item.Lines, &item.Bytes, &item.DiskBytes, &item.Errors, &item.Warnings, &closed)
	item.FromAt, item.ToAt, item.Closed = parseStamp(from), parseStamp(to), closed == 1
	return item, err
}

func (s *Store) insertSegmentLocked(ctx context.Context, item Segment) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO log_segments (`+segmentColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		item.ID, item.HostID, item.Source, item.File, item.Hour, stamp(item.FromAt), stamp(item.ToAt), item.Lines, item.Bytes, item.DiskBytes, item.Errors, item.Warnings, boolInt(item.Closed))
	return err
}

func (s *Store) updateSegmentLocked(ctx context.Context, item Segment) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE log_segments SET file = ?, from_at = ?, to_at = ?, lines = ?, bytes = ?, disk_bytes = ?, errors = ?, warnings = ?, closed = ? WHERE id = ?`,
		item.File, stamp(item.FromAt), stamp(item.ToAt), item.Lines, item.Bytes, item.DiskBytes, item.Errors, item.Warnings, boolInt(item.Closed), item.ID)
	return err
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// segmentFilter picks segments for a search.
type segmentFilter struct {
	hosts   []string
	sources []string
	from    time.Time
	to      time.Time
	newest  bool
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

func (s *Store) segmentsLocked(ctx context.Context, filter segmentFilter) ([]Segment, error) {
	clauses, args := []string{}, []any{}
	if filter.hosts != nil {
		if len(filter.hosts) == 0 {
			return nil, nil
		}
		clauses = append(clauses, `host_id IN (`+placeholders(len(filter.hosts))+`)`)
		for _, id := range filter.hosts {
			args = append(args, id)
		}
	}
	if len(filter.sources) > 0 {
		clauses = append(clauses, `source IN (`+placeholders(len(filter.sources))+`)`)
		for _, name := range filter.sources {
			args = append(args, name)
		}
	}
	if !filter.from.IsZero() {
		clauses, args = append(clauses, `to_at >= ?`), append(args, stamp(filter.from))
	}
	if !filter.to.IsZero() {
		clauses, args = append(clauses, `from_at <= ?`), append(args, stamp(filter.to))
	}
	query := `SELECT ` + segmentColumns + ` FROM log_segments`
	if len(clauses) > 0 {
		query += ` WHERE ` + strings.Join(clauses, ` AND `)
	}
	if filter.newest {
		query += ` ORDER BY to_at DESC, id DESC`
	} else {
		query += ` ORDER BY to_at, id`
	}
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Segment{}
	for rows.Next() {
		item, err := scanSegment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) segmentLocked(ctx context.Context, id string) (Segment, error) {
	item, err := scanSegment(s.DB.QueryRowContext(ctx, `SELECT `+segmentColumns+` FROM log_segments WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return item, ErrNotFound
	}
	return item, err
}

// Usage is how much the stored logs take.
type Usage struct {
	Bytes     int64            `json:"bytes"`
	Lines     int64            `json:"lines"`
	Segments  int64            `json:"segments"`
	CapBytes  int64            `json:"capBytes"`
	FreeBytes int64            `json:"freeBytes"`
	PerHost   map[string]int64 `json:"perHost"`
	Oldest    time.Time        `json:"oldest,omitempty"`
}

// Usage sums the segment index.
func (s *Store) Usage(ctx context.Context) (Usage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.usageLocked(ctx)
}

func (s *Store) usageLocked(ctx context.Context) (Usage, error) {
	out := Usage{PerHost: map[string]int64{}}
	settings, err := s.settingsLocked(ctx)
	if err != nil {
		return out, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT host_id, COUNT(*), COALESCE(SUM(disk_bytes), 0), COALESCE(SUM(lines), 0), MIN(from_at) FROM log_segments GROUP BY host_id`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var host string
		var count, bytes, lines int64
		var oldest sql.NullString
		if err := rows.Scan(&host, &count, &bytes, &lines, &oldest); err != nil {
			return out, err
		}
		out.PerHost[host] = bytes
		out.Bytes += bytes
		out.Lines += lines
		out.Segments += count
		if at := parseStamp(oldest.String); !at.IsZero() && (out.Oldest.IsZero() || at.Before(out.Oldest)) {
			out.Oldest = at
		}
	}
	out.FreeBytes = freeBytes(s.Dir)
	out.CapBytes = effectiveCap(settings.CapBytes, out.FreeBytes, out.Bytes)
	return out, rows.Err()
}

// effectiveCap is the configured cap, or a fifth of the disk the logs could
// grow into (free space plus what they already take) when that is smaller.
func effectiveCap(configured, free, used int64) int64 {
	if free <= 0 {
		return configured
	}
	return min(configured, int64(float64(free+used)*freeShare))
}

// safeName keeps a path element to letters, digits, dots, dashes and
// underscores.
func safeName(text string) string {
	var b strings.Builder
	for _, r := range text {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	name := strings.Trim(b.String(), ".")
	if len(name) > 80 {
		name = name[:80]
	}
	if name == "" {
		name = "_"
	}
	return name
}

func (s *Store) abs(relative string) string {
	return filepath.Join(s.Dir, filepath.FromSlash(relative))
}

func itoa(value int64) string { return strconv.FormatInt(value, 10) }
