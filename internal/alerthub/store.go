package alerthub

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"github.com/dapenginfo/server-panel-v4/internal/dbtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Store keeps the alert list and the silences.
type Store interface {
	Active(ctx context.Context, source, key string) (Event, bool, error)
	SaveEvent(ctx context.Context, event Event) error
	GetEvent(ctx context.Context, id string) (Event, error)
	ListEvents(ctx context.Context, filter Filter) ([]Event, int, error)
	PurgeEvents(ctx context.Context, resolvedBefore, noticeBefore time.Time) (int, error)
	ListSilences(ctx context.Context) ([]Silence, error)
	SaveSilence(ctx context.Context, silence Silence) error
	DeleteSilence(ctx context.Context, id string) error
}

// ---- memory ----

type memoryStore struct {
	mu       sync.Mutex
	events   map[string]Event
	silences map[string]Silence
}

func NewMemoryStore() Store {
	return &memoryStore{events: map[string]Event{}, silences: map[string]Silence{}}
}

func (m *memoryStore) Active(_ context.Context, source, key string) (Event, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, event := range m.events {
		if event.Source == source && event.Key == key && event.State != Resolved {
			return event, true, nil
		}
	}
	return Event{}, false, nil
}

func (m *memoryStore) SaveEvent(_ context.Context, event Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events[event.ID] = event
	return nil
}

func (m *memoryStore) GetEvent(_ context.Context, id string) (Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	event, ok := m.events[id]
	if !ok {
		return Event{}, ErrNotFound
	}
	return event, nil
}

func (f Filter) keep(event Event) bool {
	if f.Source != "" && event.Source != f.Source {
		return false
	}
	if f.State != "" && event.State != f.State {
		return false
	}
	if f.Level != "" && event.Level != f.Level {
		return false
	}
	if f.HostID != "" && event.HostID != f.HostID {
		return false
	}
	if f.IncidentID != "" && event.IncidentID != f.IncidentID {
		return false
	}
	if f.TopLevel && event.IncidentID != "" {
		return false
	}
	if q := strings.ToLower(strings.TrimSpace(f.Query)); q != "" && !strings.Contains(strings.ToLower(event.Title+" "+event.Text), q) {
		return false
	}
	return true
}

func page(items []Event, filter Filter) ([]Event, int) {
	total := len(items)
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	} else if limit > 5000 {
		limit = 5000
	}
	if filter.Offset >= total {
		return []Event{}, total
	}
	end := min(total, filter.Offset+limit)
	return items[filter.Offset:end], total
}

func (m *memoryStore) ListEvents(_ context.Context, filter Filter) ([]Event, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	items := []Event{}
	for _, event := range m.events {
		if filter.keep(event) {
			items = append(items, event)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].LastAt.After(items[j].LastAt) })
	result, total := page(items, filter)
	return result, total, nil
}

func (m *memoryStore) PurgeEvents(_ context.Context, resolvedBefore, noticeBefore time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	removed := 0
	for id, event := range m.events {
		if (event.State == Resolved && event.LastAt.Before(resolvedBefore)) || (event.State == Notice && event.LastAt.Before(noticeBefore)) {
			delete(m.events, id)
			removed++
		}
	}
	return removed, nil
}

func (m *memoryStore) ListSilences(context.Context) ([]Silence, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	items := make([]Silence, 0, len(m.silences))
	for _, silence := range m.silences {
		items = append(items, silence)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.Before(items[j].CreatedAt) })
	return items, nil
}

func (m *memoryStore) SaveSilence(_ context.Context, silence Silence) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.silences[silence.ID] = silence
	return nil
}

func (m *memoryStore) DeleteSilence(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.silences[id]; !ok {
		return ErrNotFound
	}
	delete(m.silences, id)
	return nil
}

// ---- PostgreSQL (tables in postgres_schema.sql) ----

type sqlStore struct{ db *sql.DB }

// NewPostgresStore also adds the columns newer than the table (idempotent;
// the upgrade's schema step adds them too).
func NewPostgresStore(db *sql.DB) Store {
	if db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, column := range []string{"incident_id", "remediation", "escalated"} {
			if _, err := db.ExecContext(ctx, `ALTER TABLE alert_hub_events ADD COLUMN IF NOT EXISTS `+column+` text NOT NULL DEFAULT ''`); err != nil {
				log.Printf("alert hub: add column %s: %v", column, err)
			}
		}
	}
	return &sqlStore{db: db}
}

const eventColumns = `id,source,key,level,title,text,host_id,state,count,first_at,last_at,resolved_at,notified_at,silenced,suppressed,ack_by,ack_at,incident_id,remediation,escalated`

func scanEvent(row interface{ Scan(...any) error }) (Event, error) {
	var event Event
	var resolved, notified, acked dbtime.Time
	var remediation, escalated string
	if err := row.Scan(&event.ID, &event.Source, &event.Key, &event.Level, &event.Title, &event.Text, &event.HostID, &event.State, &event.Count, dbtime.Into{Target: &event.FirstAt}, dbtime.Into{Target: &event.LastAt}, &resolved, &notified, &event.Silenced, &event.Suppressed, &event.AckBy, &acked, &event.IncidentID, &remediation, &escalated); err != nil {
		return Event{}, err
	}
	event.EscalatedAt, event.EscalationLevel = parseEscalated(escalated)
	if remediation != "" {
		var value Remediation
		if json.Unmarshal([]byte(remediation), &value) == nil {
			event.Remediation = &value
		}
	}
	event.ResolvedAt, event.NotifiedAt, event.AckAt = resolved.Ptr(), notified.Ptr(), acked.Ptr()
	return event, nil
}

// escalatedText stores the last escalation time, prefixed by the level from
// the second level on ("2 <time>"); a bare time is level 1, as before.
func escalatedText(value *time.Time, level int) string {
	if value == nil {
		return ""
	}
	if level > 1 {
		return strconv.Itoa(level) + " " + value.UTC().Format(time.RFC3339Nano)
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func parseEscalated(text string) (*time.Time, int) {
	level := 1
	if prefix, rest, ok := strings.Cut(text, " "); ok {
		if n, err := strconv.Atoi(prefix); err == nil && n > 1 {
			level, text = n, rest
		}
	}
	at, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return nil, 0
	}
	return &at, level
}

func remediationText(value *Remediation) string {
	if value == nil {
		return ""
	}
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func timePtr(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	out := value.Time
	return &out
}

func nullTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC()
}

func (s *sqlStore) Active(ctx context.Context, source, key string) (Event, bool, error) {
	event, err := scanEvent(s.db.QueryRowContext(ctx, `SELECT `+eventColumns+` FROM alert_hub_events WHERE source=$1 AND key=$2 AND state<>'resolved' ORDER BY last_at DESC LIMIT 1`, source, key))
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, false, nil
	}
	return event, err == nil, err
}

func (s *sqlStore) SaveEvent(ctx context.Context, e Event) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO alert_hub_events(`+eventColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)
ON CONFLICT(id) DO UPDATE SET level=EXCLUDED.level, title=EXCLUDED.title, text=EXCLUDED.text, host_id=EXCLUDED.host_id, state=EXCLUDED.state, count=EXCLUDED.count, last_at=EXCLUDED.last_at, resolved_at=EXCLUDED.resolved_at, notified_at=EXCLUDED.notified_at, silenced=EXCLUDED.silenced, suppressed=EXCLUDED.suppressed, ack_by=EXCLUDED.ack_by, ack_at=EXCLUDED.ack_at, incident_id=EXCLUDED.incident_id, remediation=EXCLUDED.remediation, escalated=EXCLUDED.escalated`,
		e.ID, e.Source, e.Key, e.Level, e.Title, e.Text, e.HostID, e.State, e.Count, e.FirstAt.UTC(), e.LastAt.UTC(), nullTime(e.ResolvedAt), nullTime(e.NotifiedAt), e.Silenced, e.Suppressed, e.AckBy, nullTime(e.AckAt), e.IncidentID, remediationText(e.Remediation), escalatedText(e.EscalatedAt, e.EscalationLevel))
	return err
}

func (s *sqlStore) GetEvent(ctx context.Context, id string) (Event, error) {
	event, err := scanEvent(s.db.QueryRowContext(ctx, `SELECT `+eventColumns+` FROM alert_hub_events WHERE id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	return event, err
}

func (s *sqlStore) ListEvents(ctx context.Context, filter Filter) ([]Event, int, error) {
	where, args := []string{}, []any{}
	add := func(clause string, value any) {
		args = append(args, value)
		where = append(where, strings.ReplaceAll(clause, "?", "$"+strconv.Itoa(len(args))))
	}
	if filter.Source != "" {
		add("source=?", filter.Source)
	}
	if filter.State != "" {
		add("state=?", filter.State)
	}
	if filter.Level != "" {
		add("level=?", filter.Level)
	}
	if filter.HostID != "" {
		add("host_id=?", filter.HostID)
	}
	if filter.IncidentID != "" {
		add("incident_id=?", filter.IncidentID)
	}
	if filter.TopLevel {
		where = append(where, "incident_id=''")
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		// Both placeholders become the same $n.
		add("(title ILIKE ? OR text ILIKE ?)", "%"+strings.NewReplacer("%", `\%`, "_", `\_`).Replace(q)+"%")
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM alert_hub_events`+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	} else if limit > 5000 {
		limit = 5000
	}
	args = append(args, limit, max(filter.Offset, 0))
	rows, err := s.db.QueryContext(ctx, `SELECT `+eventColumns+` FROM alert_hub_events`+clause+` ORDER BY last_at DESC LIMIT $`+strconv.Itoa(len(args)-1)+` OFFSET $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []Event{}
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, event)
	}
	return items, total, rows.Err()
}

func (s *sqlStore) PurgeEvents(ctx context.Context, resolvedBefore, noticeBefore time.Time) (int, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM alert_hub_events WHERE (state='resolved' AND last_at < $1) OR (state='info' AND last_at < $2)`, resolvedBefore.UTC(), noticeBefore.UTC())
	if err != nil {
		return 0, err
	}
	removed, _ := result.RowsAffected()
	return int(removed), nil
}

type silenceDoc struct {
	Sources []string `json:"sources,omitempty"`
	HostIDs []string `json:"hostIds,omitempty"`
	Match   string   `json:"match,omitempty"`
	Windows []Window `json:"windows,omitempty"`
	Kind    string   `json:"kind,omitempty"`
}

func (s *sqlStore) ListSilences(ctx context.Context) ([]Silence, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,spec,starts_at,ends_at,enabled,created_by,created_at,updated_at FROM alert_hub_silences ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Silence{}
	for rows.Next() {
		var silence Silence
		var spec string
		var starts, ends dbtime.Time
		if err := rows.Scan(&silence.ID, &silence.Name, &spec, &starts, &ends, &silence.Enabled, &silence.CreatedBy, dbtime.Into{Target: &silence.CreatedAt}, dbtime.Into{Target: &silence.UpdatedAt}); err != nil {
			return nil, err
		}
		var doc silenceDoc
		_ = json.Unmarshal([]byte(spec), &doc)
		silence.Sources, silence.HostIDs, silence.Match, silence.Windows, silence.Kind = doc.Sources, doc.HostIDs, doc.Match, doc.Windows, doc.Kind
		silence.StartsAt, silence.EndsAt = starts.Ptr(), ends.Ptr()
		items = append(items, silence)
	}
	return items, rows.Err()
}

func (s *sqlStore) SaveSilence(ctx context.Context, silence Silence) error {
	spec, err := json.Marshal(silenceDoc{Sources: silence.Sources, HostIDs: silence.HostIDs, Match: silence.Match, Windows: silence.Windows, Kind: silence.Kind})
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO alert_hub_silences(id,name,spec,starts_at,ends_at,enabled,created_by,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name, spec=EXCLUDED.spec, starts_at=EXCLUDED.starts_at, ends_at=EXCLUDED.ends_at, enabled=EXCLUDED.enabled, updated_at=EXCLUDED.updated_at`,
		silence.ID, silence.Name, string(spec), nullTime(silence.StartsAt), nullTime(silence.EndsAt), silence.Enabled, silence.CreatedBy, silence.CreatedAt.UTC(), silence.UpdatedAt.UTC())
	return err
}

func (s *sqlStore) DeleteSilence(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM alert_hub_silences WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return ErrNotFound
	}
	return nil
}
