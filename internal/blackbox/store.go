package blackbox

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"time"
)

// KeepPerHost is how many segments the panel keeps for one host.
const KeepPerHost = 20

// Meta describes a stored segment without its readings.
type Meta struct {
	ID        string    `json:"id"`
	HostID    string    `json:"hostId"`
	Reason    string    `json:"reason"`
	Detail    string    `json:"detail,omitempty"`
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	Points    int       `json:"points"`
	Size      int       `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
}

// SealRequest asks an Agent to seal the window around At.
type SealRequest struct {
	Reason string    `json:"reason"`
	Detail string    `json:"detail,omitempty"`
	At     time.Time `json:"at"`
}

var ErrNotFound = errors.New("black box segment not found")

// Store keeps the segments the Agents upload and the seal requests waiting
// for an Agent to pick them up. Readings are kept gzip-compressed.
type Store struct {
	db    *sql.DB
	mu    sync.Mutex
	ready bool
	Now   func() time.Time
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Store) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	if s.db == nil {
		return errors.New("black box store is unavailable")
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS blackbox_segments (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, reason TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '', from_at TEXT NOT NULL, to_at TEXT NOT NULL, points INTEGER NOT NULL DEFAULT 0, size INTEGER NOT NULL DEFAULT 0, data TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS blackbox_segments_host ON blackbox_segments(host_id, to_at)`,
		`CREATE TABLE IF NOT EXISTS blackbox_requests (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, reason TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '', at TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS blackbox_requests_host ON blackbox_requests(host_id)`,
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	s.ready = true
	return nil
}

func newID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func stamp(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }

func parseStamp(value string) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, value)
	return at
}

// Save stores a checked segment and drops the host's oldest beyond
// KeepPerHost.
func (s *Store) Save(ctx context.Context, hostID string, segment Segment) (Meta, error) {
	if err := segment.Check(); err != nil {
		return Meta{}, err
	}
	if err := s.ensure(ctx); err != nil {
		return Meta{}, err
	}
	raw, err := json.Marshal(segment)
	if err != nil {
		return Meta{}, err
	}
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	if _, err := writer.Write(raw); err != nil {
		return Meta{}, err
	}
	if err := writer.Close(); err != nil {
		return Meta{}, err
	}
	meta := Meta{ID: newID(), HostID: hostID, Reason: segment.Reason, Detail: segment.Detail, From: segment.From.UTC(), To: segment.To.UTC(), Points: len(segment.Points), Size: packed.Len(), CreatedAt: s.now()}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO blackbox_segments (id, host_id, reason, detail, from_at, to_at, points, size, data, created_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		meta.ID, hostID, meta.Reason, meta.Detail, stamp(meta.From), stamp(meta.To), meta.Points, meta.Size, base64.StdEncoding.EncodeToString(packed.Bytes()), stamp(meta.CreatedAt)); err != nil {
		return Meta{}, err
	}
	list, err := s.List(ctx, hostID)
	if err == nil && len(list) > KeepPerHost {
		for _, old := range list[KeepPerHost:] {
			_, _ = s.db.ExecContext(ctx, `DELETE FROM blackbox_segments WHERE id=?`, old.ID)
		}
	}
	return meta, nil
}

// List is a host's segments, newest first.
func (s *Store) List(ctx context.Context, hostID string) ([]Meta, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, host_id, reason, detail, from_at, to_at, points, size, created_at FROM blackbox_segments WHERE host_id=? ORDER BY to_at DESC, id`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Meta{}
	for rows.Next() {
		var meta Meta
		var from, to, created string
		if err := rows.Scan(&meta.ID, &meta.HostID, &meta.Reason, &meta.Detail, &from, &to, &meta.Points, &meta.Size, &created); err != nil {
			return nil, err
		}
		meta.From, meta.To, meta.CreatedAt = parseStamp(from), parseStamp(to), parseStamp(created)
		out = append(out, meta)
	}
	return out, rows.Err()
}

// Get reads one segment of a host with its readings.
func (s *Store) Get(ctx context.Context, hostID, id string) (Meta, Segment, error) {
	if err := s.ensure(ctx); err != nil {
		return Meta{}, Segment{}, err
	}
	var meta Meta
	var from, to, created, data string
	err := s.db.QueryRowContext(ctx, `SELECT id, host_id, reason, detail, from_at, to_at, points, size, created_at, data FROM blackbox_segments WHERE host_id=? AND id=?`, hostID, id).
		Scan(&meta.ID, &meta.HostID, &meta.Reason, &meta.Detail, &from, &to, &meta.Points, &meta.Size, &created, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return Meta{}, Segment{}, ErrNotFound
	}
	if err != nil {
		return Meta{}, Segment{}, err
	}
	meta.From, meta.To, meta.CreatedAt = parseStamp(from), parseStamp(to), parseStamp(created)
	packed, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return meta, Segment{}, err
	}
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return meta, Segment{}, err
	}
	defer reader.Close()
	raw, err := io.ReadAll(io.LimitReader(reader, 8<<20))
	if err != nil {
		return meta, Segment{}, err
	}
	var segment Segment
	if err := json.Unmarshal(raw, &segment); err != nil {
		return meta, Segment{}, err
	}
	return meta, segment, nil
}

// Covering is the newest segment of a host whose window holds at.
func (s *Store) Covering(ctx context.Context, hostID string, at time.Time) (Meta, bool, error) {
	list, err := s.List(ctx, hostID)
	if err != nil {
		return Meta{}, false, err
	}
	for _, meta := range list {
		if !at.Before(meta.From) && !at.After(meta.To) {
			return meta, true, nil
		}
	}
	return Meta{}, false, nil
}

// RequestSeal queues a seal for the host's Agent. A request close to one
// already waiting (within After) is not queued again: the Agent extends
// its window anyway.
func (s *Store) RequestSeal(ctx context.Context, hostID string, request SealRequest) error {
	if !ValidReason(request.Reason) {
		return ErrInvalid
	}
	if err := s.ensure(ctx); err != nil {
		return err
	}
	if runes := []rune(request.Detail); len(runes) > 200 {
		request.Detail = string(runes[:200])
	}
	waiting, err := s.requests(ctx, hostID)
	if err != nil {
		return err
	}
	for _, item := range waiting {
		if gap := request.At.Sub(item.At); gap >= -After && gap <= After {
			return nil
		}
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO blackbox_requests (id, host_id, reason, detail, at, created_at) VALUES (?,?,?,?,?,?)`, newID(), hostID, request.Reason, request.Detail, stamp(request.At), stamp(s.now()))
	return err
}

func (s *Store) requests(ctx context.Context, hostID string) ([]SealRequest, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT reason, detail, at FROM blackbox_requests WHERE host_id=? ORDER BY at`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SealRequest{}
	for rows.Next() {
		var request SealRequest
		var at string
		if err := rows.Scan(&request.Reason, &request.Detail, &at); err != nil {
			return nil, err
		}
		request.At = parseStamp(at)
		out = append(out, request)
	}
	return out, rows.Err()
}

// TakeRequests hands the waiting requests to the host's Agent and forgets
// them. Requests older than an hour are dropped: the Agent no longer has
// those readings.
func (s *Store) TakeRequests(ctx context.Context, hostID string) ([]SealRequest, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id, reason, detail, at FROM blackbox_requests WHERE host_id=? ORDER BY at`, hostID)
	if err != nil {
		return nil, err
	}
	type pendingReq struct {
		id  string
		req SealRequest
	}
	var list []pendingReq
	for rows.Next() {
		var item pendingReq
		var at string
		if err := rows.Scan(&item.id, &item.req.Reason, &item.req.Detail, &at); err != nil {
			rows.Close()
			return nil, err
		}
		item.req.At = parseStamp(at)
		list = append(list, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(list) == 0 {
		return []SealRequest{}, nil
	}
	placeholders := make([]string, len(list))
	args := make([]any, len(list))
	for i, item := range list {
		placeholders[i] = "?"
		args[i] = item.id
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM blackbox_requests WHERE id IN (`+strings.Join(placeholders, ",")+`)`, args...); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	fresh := []SealRequest{}
	for _, item := range list {
		if s.now().Sub(item.req.At) <= time.Hour {
			fresh = append(fresh, item.req)
		}
	}
	return fresh, nil
}

// Forget removes a deleted host's segments and requests.
func (s *Store) Forget(ctx context.Context, hostID string) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM blackbox_segments WHERE host_id=?`, hostID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM blackbox_requests WHERE host_id=?`, hostID)
	return err
}
