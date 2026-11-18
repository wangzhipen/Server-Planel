// Package auditcase keeps investigations (log audit design 7.4, LA4): a
// name, notes, the hosts and time range in question and the events added
// to it from the audit timeline. An investigation exports as a signed
// evidence package (ZIP with a SHA-256 manifest) that can be checked later.
// It is a marker and a bundle, not a ticket system.
package auditcase

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Investigation is one investigation.
type Investigation struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Note      string    `json:"note"`
	HostIDs   []string  `json:"hostIds"`
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// ClosedAt is set once the investigation is closed (it can be reopened).
	ClosedAt *time.Time `json:"closedAt,omitempty"`
	Items    []Item     `json:"items,omitempty"`
	// ItemCount is filled on listings.
	ItemCount int `json:"itemCount"`
}

// Layers an item can come from.
const (
	LayerPanel   = "panel"   // a panel operation (audit event)
	LayerHost    = "host"    // a host event
	LayerFinding = "finding" // a detection rule hit
	LayerLog     = "log"     // an operational log line
)

var layers = map[string]bool{LayerPanel: true, LayerHost: true, LayerFinding: true, LayerLog: true}

// Item is one event added to an investigation.
type Item struct {
	ID      string    `json:"id"`
	Layer   string    `json:"layer"`
	RefID   string    `json:"refId"`
	HostID  string    `json:"hostId,omitempty"`
	At      time.Time `json:"at"`
	Summary string    `json:"summary"`
	Note    string    `json:"note,omitempty"`
	AddedBy string    `json:"addedBy"`
	AddedAt time.Time `json:"addedAt"`
}

// Limits.
const (
	maxName     = 120
	maxNote     = 4000
	maxSummary  = 400
	maxHosts    = 50
	maxItems    = 2000
	maxRange    = 366 * 24 * time.Hour
	stampLayout = "2006-01-02T15:04:05.000000000Z"
)

var (
	ErrInvalid  = errors.New("investigation is invalid")
	ErrNotFound = errors.New("investigation not found")
)

// Store keeps investigations in the panel database.
type Store struct {
	DB  *sql.DB
	Now func() time.Time

	mu    sync.Mutex
	ready bool
}

var schema = []string{
	`CREATE TABLE IF NOT EXISTS audit_investigations (id TEXT PRIMARY KEY, name TEXT NOT NULL, note TEXT NOT NULL DEFAULT '', host_ids TEXT NOT NULL DEFAULT '[]', from_at TEXT NOT NULL, to_at TEXT NOT NULL, created_by TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL, closed_at TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE IF NOT EXISTS audit_investigation_items (id TEXT PRIMARY KEY, investigation_id TEXT NOT NULL, layer TEXT NOT NULL, ref_id TEXT NOT NULL, host_id TEXT NOT NULL DEFAULT '', at TEXT NOT NULL, summary TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '', added_by TEXT NOT NULL, added_at TEXT NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS audit_investigation_items_case ON audit_investigation_items(investigation_id, at)`,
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
		return errors.New("investigations are unavailable")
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

// Input is what a person sets on an investigation.
type Input struct {
	Name    string    `json:"name"`
	Note    string    `json:"note"`
	HostIDs []string  `json:"hostIds"`
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	// Closed closes (true) or reopens (false) it on an update; nil leaves it.
	Closed *bool `json:"closed,omitempty"`
}

func (in Input) check() (Input, error) {
	in.Name, in.Note = clean(in.Name, maxName), clean(in.Note, maxNote)
	hosts := []string{}
	seen := map[string]bool{}
	for _, id := range in.HostIDs {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			hosts = append(hosts, id)
		}
	}
	in.HostIDs = hosts
	if in.Name == "" || len(in.HostIDs) > maxHosts || in.From.IsZero() || in.To.IsZero() || !in.To.After(in.From) || in.To.Sub(in.From) > maxRange {
		return in, ErrInvalid
	}
	in.From, in.To = in.From.UTC(), in.To.UTC()
	return in, nil
}

const columns = `id, name, note, host_ids, from_at, to_at, created_by, created_at, updated_at, closed_at`

func scan(row interface{ Scan(...any) error }) (Investigation, error) {
	var out Investigation
	var hosts, from, to, created, updated, closed string
	if err := row.Scan(&out.ID, &out.Name, &out.Note, &hosts, &from, &to, &out.CreatedBy, &created, &updated, &closed); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, ErrNotFound
		}
		return out, err
	}
	out.HostIDs = []string{}
	_ = json.Unmarshal([]byte(hosts), &out.HostIDs)
	out.From, out.To, out.CreatedAt, out.UpdatedAt = parseStamp(from), parseStamp(to), parseStamp(created), parseStamp(updated)
	if at := parseStamp(closed); !at.IsZero() {
		out.ClosedAt = &at
	}
	return out, nil
}

// Create starts an investigation.
func (s *Store) Create(ctx context.Context, input Input, by string) (Investigation, error) {
	input, err := input.check()
	if err != nil {
		return Investigation{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return Investigation{}, err
	}
	now := s.now()
	item := Investigation{ID: uuid.NewString(), Name: input.Name, Note: input.Note, HostIDs: input.HostIDs, From: input.From, To: input.To, CreatedBy: by, CreatedAt: now, UpdatedAt: now, Items: []Item{}}
	hosts, _ := json.Marshal(item.HostIDs)
	_, err = s.DB.ExecContext(ctx, `INSERT INTO audit_investigations (`+columns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, item.ID, item.Name, item.Note, string(hosts), stamp(item.From), stamp(item.To), by, stamp(now), stamp(now), "")
	return item, err
}

// Update changes an investigation's name, notes, hosts, range or state.
func (s *Store) Update(ctx context.Context, id string, input Input) (Investigation, error) {
	input, err := input.check()
	if err != nil {
		return Investigation{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return Investigation{}, err
	}
	current, err := scan(s.DB.QueryRowContext(ctx, `SELECT `+columns+` FROM audit_investigations WHERE id = ?`, id))
	if err != nil {
		return Investigation{}, err
	}
	closed := ""
	if current.ClosedAt != nil {
		closed = stamp(*current.ClosedAt)
	}
	if input.Closed != nil {
		closed = ""
		if *input.Closed {
			closed = stamp(s.now())
		}
	}
	hosts, _ := json.Marshal(input.HostIDs)
	if _, err = s.DB.ExecContext(ctx, `UPDATE audit_investigations SET name = ?, note = ?, host_ids = ?, from_at = ?, to_at = ?, updated_at = ?, closed_at = ? WHERE id = ?`,
		input.Name, input.Note, string(hosts), stamp(input.From), stamp(input.To), stamp(s.now()), closed, id); err != nil {
		return Investigation{}, err
	}
	return s.getLocked(ctx, id)
}

func (s *Store) getLocked(ctx context.Context, id string) (Investigation, error) {
	item, err := scan(s.DB.QueryRowContext(ctx, `SELECT `+columns+` FROM audit_investigations WHERE id = ?`, id))
	if err != nil {
		return item, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, layer, ref_id, host_id, at, summary, note, added_by, added_at FROM audit_investigation_items WHERE investigation_id = ? ORDER BY at, added_at`, id)
	if err != nil {
		return item, err
	}
	defer rows.Close()
	item.Items = []Item{}
	for rows.Next() {
		var entry Item
		var at, added string
		if err := rows.Scan(&entry.ID, &entry.Layer, &entry.RefID, &entry.HostID, &at, &entry.Summary, &entry.Note, &entry.AddedBy, &added); err != nil {
			return item, err
		}
		entry.At, entry.AddedAt = parseStamp(at), parseStamp(added)
		item.Items = append(item.Items, entry)
	}
	item.ItemCount = len(item.Items)
	return item, rows.Err()
}

// Get returns an investigation with its items.
func (s *Store) Get(ctx context.Context, id string) (Investigation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return Investigation{}, err
	}
	return s.getLocked(ctx, id)
}

// List returns investigations, open ones first, newest first.
func (s *Store) List(ctx context.Context) ([]Investigation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+columns+` FROM audit_investigations ORDER BY CASE WHEN closed_at = '' THEN 0 ELSE 1 END, updated_at DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	out := []Investigation{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	counts := map[string]int{}
	countRows, err := s.DB.QueryContext(ctx, `SELECT investigation_id, COUNT(*) FROM audit_investigation_items GROUP BY investigation_id`)
	if err != nil {
		return nil, err
	}
	defer countRows.Close()
	for countRows.Next() {
		var id string
		var count int
		if err := countRows.Scan(&id, &count); err != nil {
			return nil, err
		}
		counts[id] = count
	}
	for i := range out {
		out[i].ItemCount = counts[out[i].ID]
	}
	return out, countRows.Err()
}

// AddItems adds events to an investigation (one already in it is kept).
// The investigation's range and hosts grow to cover them.
func (s *Store) AddItems(ctx context.Context, id string, items []Item, by string) (Investigation, error) {
	if len(items) == 0 || len(items) > 200 {
		return Investigation{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return Investigation{}, err
	}
	current, err := s.getLocked(ctx, id)
	if err != nil {
		return current, err
	}
	if len(current.Items)+len(items) > maxItems {
		return current, ErrInvalid
	}
	have := map[string]bool{}
	for _, item := range current.Items {
		have[item.Layer+"|"+item.RefID] = true
	}
	hosts := map[string]bool{}
	for _, hostID := range current.HostIDs {
		hosts[hostID] = true
	}
	from, to := current.From, current.To
	now := s.now()
	for _, item := range items {
		item.RefID = clean(item.RefID, 200)
		if !layers[item.Layer] || item.RefID == "" || item.At.IsZero() {
			return current, ErrInvalid
		}
		if have[item.Layer+"|"+item.RefID] {
			continue
		}
		have[item.Layer+"|"+item.RefID] = true
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO audit_investigation_items (id, investigation_id, layer, ref_id, host_id, at, summary, note, added_by, added_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			uuid.NewString(), id, item.Layer, item.RefID, clean(item.HostID, 80), stamp(item.At), clean(item.Summary, maxSummary), clean(item.Note, maxNote), by, stamp(now)); err != nil {
			return current, err
		}
		if item.HostID != "" && !hosts[item.HostID] && len(hosts) < maxHosts {
			hosts[item.HostID] = true
			current.HostIDs = append(current.HostIDs, item.HostID)
		}
		if item.At.Before(from) {
			from = item.At.Add(-time.Minute)
		}
		if item.At.After(to) {
			to = item.At.Add(time.Minute)
		}
	}
	hostRaw, _ := json.Marshal(current.HostIDs)
	if _, err := s.DB.ExecContext(ctx, `UPDATE audit_investigations SET host_ids = ?, from_at = ?, to_at = ?, updated_at = ? WHERE id = ?`, string(hostRaw), stamp(from), stamp(to), stamp(now), id); err != nil {
		return current, err
	}
	return s.getLocked(ctx, id)
}

// RemoveItem takes an event out of an investigation.
func (s *Store) RemoveItem(ctx context.Context, id, itemID string) (Investigation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return Investigation{}, err
	}
	result, err := s.DB.ExecContext(ctx, `DELETE FROM audit_investigation_items WHERE investigation_id = ? AND id = ?`, id, itemID)
	if err != nil {
		return Investigation{}, err
	}
	if rows, _ := result.RowsAffected(); rows == 0 {
		return Investigation{}, ErrNotFound
	}
	_, _ = s.DB.ExecContext(ctx, `UPDATE audit_investigations SET updated_at = ? WHERE id = ?`, stamp(s.now()), id)
	return s.getLocked(ctx, id)
}
