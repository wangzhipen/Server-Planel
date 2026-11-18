// Package auditholds keeps legal holds (冻结删除, log audit design LA5): a
// time range on some hosts, or on every host, whose audit events, operational
// log segments, recordings and recovery points no retention removes until
// the hold is released. Open investigations hold their range and hosts the
// same way, without a separate record.
package auditholds

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Hold is one legal hold.
type Hold struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Reason string `json:"reason,omitempty"`
	// HostIDs are the hosts it covers; empty covers every host and the
	// panel's own records.
	HostIDs []string  `json:"hostIds"`
	From    time.Time `json:"from"`
	// To is zero for a hold without an end.
	To          time.Time  `json:"to,omitempty"`
	CreatedBy   string     `json:"createdBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	ReleasedAt  *time.Time `json:"releasedAt,omitempty"`
	ReleasedBy  string     `json:"releasedBy,omitempty"`
	ReleaseNote string     `json:"releaseNote,omitempty"`
	// Investigation is set on the hold an open investigation makes; it ends
	// when the investigation is closed.
	Investigation string `json:"investigation,omitempty"`
}

// Active says whether the hold still keeps data.
func (h Hold) Active() bool { return h.ReleasedAt == nil }

// Input creates a hold.
type Input struct {
	Name    string    `json:"name"`
	Reason  string    `json:"reason"`
	HostIDs []string  `json:"hostIds"`
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
}

var (
	ErrInvalid  = errors.New("legal hold is invalid")
	ErrNotFound = errors.New("legal hold not found")
)

const (
	maxName     = 120
	maxReason   = 2000
	maxHosts    = 50
	stampLayout = "2006-01-02T15:04:05.000000000Z"
	cacheFor    = time.Minute
)

// Store keeps holds in the panel database.
type Store struct {
	DB  *sql.DB
	Now func() time.Time
	// Cases lists the holds open investigations make.
	Cases func(ctx context.Context) ([]Hold, error)

	mu       sync.Mutex
	ready    bool
	cache    *Set
	cachedAt time.Time
}

var schema = []string{
	`CREATE TABLE IF NOT EXISTS audit_holds (id TEXT PRIMARY KEY, name TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '', host_ids TEXT NOT NULL DEFAULT '[]', from_at TEXT NOT NULL, to_at TEXT NOT NULL DEFAULT '', created_by TEXT NOT NULL, created_at TEXT NOT NULL, released_at TEXT NOT NULL DEFAULT '', released_by TEXT NOT NULL DEFAULT '', release_note TEXT NOT NULL DEFAULT '')`,
}

func stamp(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(stampLayout)
}

func parseStamp(text string) time.Time {
	at, err := time.Parse(stampLayout, text)
	if err != nil {
		return time.Time{}
	}
	return at
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Store) ensureLocked(ctx context.Context) error {
	if s.ready {
		return nil
	}
	if s.DB == nil {
		return errors.New("legal holds are unavailable")
	}
	for _, statement := range schema {
		if _, err := s.DB.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	s.ready = true
	return nil
}

func clean(text string, limit int) string {
	text = strings.ToValidUTF8(strings.TrimSpace(text), "")
	if len(text) > limit {
		text = strings.ToValidUTF8(text[:limit], "")
	}
	return text
}

const columns = `id, name, reason, host_ids, from_at, to_at, created_by, created_at, released_at, released_by, release_note`

func scan(row interface{ Scan(...any) error }) (Hold, error) {
	var item Hold
	var hostIDs, from, to, created, released string
	if err := row.Scan(&item.ID, &item.Name, &item.Reason, &hostIDs, &from, &to, &item.CreatedBy, &created, &released, &item.ReleasedBy, &item.ReleaseNote); err != nil {
		return item, err
	}
	item.HostIDs = []string{}
	_ = json.Unmarshal([]byte(hostIDs), &item.HostIDs)
	item.From, item.To, item.CreatedAt = parseStamp(from), parseStamp(to), parseStamp(created)
	if at := parseStamp(released); !at.IsZero() {
		item.ReleasedAt = &at
	}
	return item, nil
}

// Create starts a hold.
func (s *Store) Create(ctx context.Context, input Input, by string) (Hold, error) {
	name := clean(input.Name, maxName)
	if name == "" || input.From.IsZero() || (!input.To.IsZero() && !input.To.After(input.From)) || len(input.HostIDs) > maxHosts {
		return Hold{}, ErrInvalid
	}
	hostIDs := []string{}
	seen := map[string]bool{}
	for _, id := range input.HostIDs {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			hostIDs = append(hostIDs, id)
		}
	}
	sort.Strings(hostIDs)
	item := Hold{ID: uuid.NewString(), Name: name, Reason: clean(input.Reason, maxReason), HostIDs: hostIDs, From: input.From.UTC(), To: input.To.UTC(), CreatedBy: by, CreatedAt: s.now()}
	if input.To.IsZero() {
		item.To = time.Time{}
	}
	raw, _ := json.Marshal(item.HostIDs)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return Hold{}, err
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO audit_holds (`+columns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		item.ID, item.Name, item.Reason, string(raw), stamp(item.From), stamp(item.To), item.CreatedBy, stamp(item.CreatedAt), "", "", ""); err != nil {
		return Hold{}, err
	}
	s.cache = nil
	return item, nil
}

// Release ends a hold; retention may remove what it kept from then on.
func (s *Store) Release(ctx context.Context, id, by, note string) (Hold, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return Hold{}, err
	}
	item, err := scan(s.DB.QueryRowContext(ctx, `SELECT `+columns+` FROM audit_holds WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Hold{}, ErrNotFound
	}
	if err != nil {
		return Hold{}, err
	}
	if !item.Active() {
		return item, nil
	}
	at := s.now()
	item.ReleasedAt, item.ReleasedBy, item.ReleaseNote = &at, by, clean(note, maxReason)
	if _, err := s.DB.ExecContext(ctx, `UPDATE audit_holds SET released_at = ?, released_by = ?, release_note = ? WHERE id = ?`, stamp(at), by, item.ReleaseNote, id); err != nil {
		return Hold{}, err
	}
	s.cache = nil
	return item, nil
}

// List returns the holds (released ones too when asked), with the holds of
// open investigations, active first, newest first.
func (s *Store) List(ctx context.Context, released bool) ([]Hold, error) {
	s.mu.Lock()
	if err := s.ensureLocked(ctx); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	query := `SELECT ` + columns + ` FROM audit_holds`
	if !released {
		query += ` WHERE released_at = ''`
	}
	rows, err := s.DB.QueryContext(ctx, query+` ORDER BY created_at DESC LIMIT 500`)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	out := []Hold{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			rows.Close()
			s.mu.Unlock()
			return nil, err
		}
		out = append(out, item)
	}
	rows.Close()
	s.mu.Unlock()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.Cases != nil {
		cases, err := s.Cases(ctx)
		if err != nil {
			return nil, err
		}
		out = append(cases, out...)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Active() != out[j].Active() {
			return out[i].Active()
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

// Set is a snapshot of the active holds.
type Set struct{ holds []Hold }

// Holds are the active holds in the snapshot.
func (s *Set) Holds() []Hold {
	if s == nil {
		return nil
	}
	return s.holds
}

func (h Hold) coversHost(hostID string) bool {
	if len(h.HostIDs) == 0 {
		return true
	}
	for _, id := range h.HostIDs {
		if id == hostID {
			return true
		}
	}
	return false
}

// Covers says an active hold covers part of [from, to] on a host ("" is the
// panel itself, which only holds on every host cover).
func (s *Set) Covers(hostID string, from, to time.Time) bool {
	if s == nil {
		return false
	}
	if to.IsZero() {
		to = from
	}
	for _, h := range s.holds {
		if !h.coversHost(hostID) {
			continue
		}
		if !h.From.After(to) && (h.To.IsZero() || !h.To.Before(from)) {
			return true
		}
	}
	return false
}

// EarliestFor is where the earliest active hold on a host starts (zero for
// none). Chained records are removed oldest first, so retention stops there.
func (s *Set) EarliestFor(hostID string) time.Time {
	var out time.Time
	if s == nil {
		return out
	}
	for _, h := range s.holds {
		if h.coversHost(hostID) && (out.IsZero() || h.From.Before(out)) {
			out = h.From
		}
	}
	return out
}

// Earliest is where the earliest active hold starts. Panel operations
// touch the held hosts too, so any hold keeps the panel chain from there.
func (s *Set) Earliest() time.Time {
	var out time.Time
	if s == nil {
		return out
	}
	for _, h := range s.holds {
		if out.IsZero() || h.From.Before(out) {
			out = h.From
		}
	}
	return out
}

// Snapshot returns the active holds, read at most once a minute. A failed
// read keeps the previous snapshot; with none, it holds everything rather
// than let retention remove held data.
func (s *Store) Snapshot(ctx context.Context) *Set {
	s.mu.Lock()
	if s.cache != nil && s.now().Sub(s.cachedAt) < cacheFor {
		cached := s.cache
		s.mu.Unlock()
		return cached
	}
	previous := s.cache
	s.mu.Unlock()
	holds, err := s.List(ctx, false)
	if err != nil {
		if previous != nil {
			return previous
		}
		return &Set{holds: []Hold{{ID: "unavailable", Name: "unavailable", From: time.Unix(0, 0).UTC()}}}
	}
	set := &Set{holds: holds}
	s.mu.Lock()
	s.cache, s.cachedAt = set, s.now()
	s.mu.Unlock()
	return set
}

// Forget drops the snapshot (an investigation changed).
func (s *Store) Forget() {
	s.mu.Lock()
	s.cache = nil
	s.mu.Unlock()
}
